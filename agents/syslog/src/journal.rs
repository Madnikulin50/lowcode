use std::process::Stdio;
use std::sync::Arc;
use std::time::Duration;

use anyhow::{Context, Result};
use tokio::io::{AsyncBufReadExt, BufReader};
use tokio::process::Command;
use tokio::sync::mpsc;
use tokio_util::sync::CancellationToken;
use tracing::{info, warn};

use crate::config::Config;
use crate::event::SyslogEvent;
use crate::parser::parse_journal_record;
use crate::status::SharedStatus;

pub fn journalctl_available() -> bool {
    std::process::Command::new("journalctl")
        .arg("--version")
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .status()
        .map(|s| s.success())
        .unwrap_or(false)
}

pub async fn run_journald(
    cfg: Arc<Config>,
    hostname: String,
    status: Arc<SharedStatus>,
    tx: mpsc::Sender<SyslogEvent>,
    cancel: CancellationToken,
) -> Result<()> {
    let mut backoff = Duration::from_secs(1);

    loop {
        if cancel.is_cancelled() {
            return Ok(());
        }

        let cursor = status.snapshot().await.cursor;
        let mut cmd = Command::new("journalctl");
        cmd.args([
            "--follow",
            "--no-pager",
            "--quiet",
            "--output=json",
            "--all",
            "--output-fields=MESSAGE,_HOSTNAME,PRIORITY,SYSLOG_FACILITY,SYSLOG_IDENTIFIER,_COMM,_PID",
        ]);
        match cursor.as_deref().filter(|c| !c.is_empty()) {
            Some(c) => {
                cmd.arg(format!("--after-cursor={c}"));
            }
            None => {
                cmd.args(["--lines=0"]);
            }
        }
        cmd.stdout(Stdio::piped()).stderr(Stdio::piped()).kill_on_drop(true);

        let mut child = match cmd.spawn() {
            Ok(c) => c,
            Err(e) => {
                warn!(error = %e, "failed to spawn journalctl");
                status
                    .update(|s| {
                        s.state = crate::status::AgentPhase::Error;
                        s.last_error = Some(format!("journalctl spawn: {e}"));
                    })
                    .await;
                tokio::select! {
                    _ = cancel.cancelled() => return Ok(()),
                    _ = tokio::time::sleep(backoff) => {}
                }
                backoff = (backoff * 2).min(Duration::from_secs(30));
                continue;
            }
        };

        info!("journalctl started");
        let stdout = child.stdout.take().context("journalctl stdout missing")?;
        let mut lines = BufReader::new(stdout).lines();

        loop {
            tokio::select! {
                _ = cancel.cancelled() => {
                    let _ = child.kill().await;
                    let _ = child.wait().await;
                    return Ok(());
                }
                line = lines.next_line() => {
                    match line {
                        Ok(Some(raw)) => {
                            if raw.trim().is_empty() {
                                continue;
                            }
                            backoff = Duration::from_secs(1);
                            match serde_json::from_str::<serde_json::Value>(&raw) {
                                Ok(v) => {
                                    let ev = parse_journal_record(&v, &hostname, cfg.max_message_bytes);
                                    if !ev.hostname.is_empty() && ev.hostname != hostname {
                                        status.update(|s| s.hostname = ev.hostname.clone()).await;
                                    }
                                    if tx.send(ev).await.is_err() {
                                        let _ = child.kill().await;
                                        return Ok(());
                                    }
                                }
                                Err(e) => {
                                    warn!(error = %e, "invalid journalctl JSON line");
                                    status.update(|s| s.counters.parse_errors += 1).await;
                                }
                            }
                        }
                        Ok(None) => {
                            warn!("journalctl stdout closed");
                            break;
                        }
                        Err(e) => {
                            warn!(error = %e, "journalctl read error");
                            break;
                        }
                    }
                }
            }
        }

        let _ = child.wait().await;
        if cancel.is_cancelled() {
            return Ok(());
        }
        tokio::select! {
            _ = cancel.cancelled() => return Ok(()),
            _ = tokio::time::sleep(backoff) => {}
        }
        backoff = (backoff * 2).min(Duration::from_secs(30));
    }
}
