use std::fs::{self, File, OpenOptions};
use std::io::{BufRead, BufReader, Seek, SeekFrom};
use std::os::unix::fs::MetadataExt;
use std::sync::Arc;
use std::time::Duration;

use anyhow::{Context, Result};
use notify::{EventKind, RecursiveMode, Watcher};
use tokio::sync::mpsc;
use tokio_util::sync::CancellationToken;
use tracing::{info, warn};

use crate::config::Config;
use crate::event::SyslogEvent;
use crate::parser::parse_syslog_line;
use crate::state::FilePosition;
use crate::status::{AgentPhase, SharedStatus};

fn open_at(path: &std::path::Path, pos: Option<&FilePosition>) -> Result<(File, FilePosition, u64)> {
    let f = OpenOptions::new().read(true).open(path)?;
    let meta = f.metadata()?;
    let same_file = pos
        .map(|p| p.device == meta.dev() && p.inode == meta.ino())
        .unwrap_or(false);
    let offset = match (pos, same_file) {
        (Some(p), true) if p.offset <= meta.len() => p.offset,
        _ => meta.len(),
    };
    Ok((
        f,
        FilePosition {
            device: meta.dev(),
            inode: meta.ino(),
            offset,
        },
        meta.len(),
    ))
}

pub async fn run_file(
    cfg: Arc<Config>,
    hostname: String,
    status: Arc<SharedStatus>,
    tx: mpsc::Sender<SyslogEvent>,
    cancel: CancellationToken,
) -> Result<()> {
    status
        .update(|s| {
            s.source = "file".into();
            s.state = AgentPhase::Running;
        })
        .await;

    let (notify_tx, mut notify_rx) = mpsc::channel::<()>(16);
    let mut watcher = notify::recommended_watcher(move |res: notify::Result<notify::Event>| {
        if let Ok(ev) = res {
            if matches!(ev.kind, EventKind::Modify(_) | EventKind::Create(_)) {
                let _ = notify_tx.try_send(());
            }
        }
    })
    .context("create fs watcher")?;
    if let Some(dir) = cfg.file_path.parent() {
        watcher.watch(dir, RecursiveMode::NonRecursive)?;
    }

    let mut current_pos = status.snapshot().await.file_position;

    loop {
        if cancel.is_cancelled() {
            return Ok(());
        }
        if !cfg.file_path.exists() {
            status.update(|s| {
                s.state = AgentPhase::Degraded;
                s.last_error = Some(format!("{} does not exist yet", cfg.file_path.display()));
            }).await;
            tokio::select! {
                _ = cancel.cancelled() => return Ok(()),
                _ = tokio::time::sleep(Duration::from_secs(2)) => {}
            }
            continue;
        }

        let (mut file, mut pos, _) = open_at(&cfg.file_path, current_pos.as_ref())?;
        info!(path = %cfg.file_path.display(), offset = pos.offset, "tailing file");
        status.update(|s| {
            s.state = AgentPhase::Running;
            s.last_error = None;
            s.cursor = Some(format!("{}:{}", pos.inode, pos.offset));
        }).await;
        let mut reader = BufReader::new(&mut file);

        loop {
            if cancel.is_cancelled() {
                return Ok(());
            }

            let mut line = String::new();
            match reader.read_line(&mut line) {
                Ok(0) => {
                    let meta = fs::metadata(&cfg.file_path)?;
                    if meta.ino() != pos.inode {
                        info!("log rotated, reopening");
                        break;
                    }
                    if meta.len() < pos.offset {
                        warn!("log truncated, rewinding");
                        reader.seek(SeekFrom::Start(0))?;
                        pos.offset = 0;
                        continue;
                    }
                    tokio::select! {
                        _ = cancel.cancelled() => return Ok(()),
                        _ = notify_rx.recv() => {}
                        _ = tokio::time::sleep(Duration::from_secs(1)) => {}
                    }
                    continue;
                }
                Ok(_) => {
                    if !line.ends_with('\n') {
                        let len = reader.stream_position()?;
                        let back = len.saturating_sub(line.len() as u64);
                        reader.seek(SeekFrom::Start(back))?;
                        tokio::select! {
                            _ = cancel.cancelled() => return Ok(()),
                            _ = notify_rx.recv() => {}
                            _ = tokio::time::sleep(Duration::from_millis(200)) => {}
                        }
                        continue;
                    }
                    pos.offset = reader.stream_position()?;
                    let trimmed = line.trim_end_matches(['\r', '\n']);
                    let cursor = format!("{}:{}", pos.inode, pos.offset);
                    let ev = parse_syslog_line(
                        trimmed,
                        &hostname,
                        &cursor,
                        jiff::Timestamp::now(),
                        cfg.max_message_bytes,
                    );
                    if tx.send(ev).await.is_err() {
                        return Ok(());
                    }
                    current_pos = Some(pos.clone());
                    status
                        .update(|s| {
                            s.cursor = Some(cursor);
                            s.file_position = current_pos.clone();
                        })
                        .await;
                }
                Err(e) => {
                    warn!(error = %e, "file read error");
                    break;
                }
            }
        }
    }
}
