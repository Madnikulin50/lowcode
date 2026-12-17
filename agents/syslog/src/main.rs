mod config;
mod event;
mod file_tail;
mod journal;
mod parser;
mod producer;
mod state;
mod status;

use std::sync::Arc;
use std::time::{Duration, Instant};

use anyhow::{Context, Result};
use clap::Parser;
use tokio::sync::mpsc;
use tokio_util::sync::CancellationToken;
use tracing::{error, info, warn};
use tracing_subscriber::EnvFilter;

use crate::config::{Config, SourceMode};
use crate::parser::format_rfc3339_millis;
use crate::producer::KafkaProducer;
use crate::state::StateStore;
use crate::status::{AgentPhase, Counters, SharedStatus, StatusSnapshot};

#[tokio::main]
async fn main() -> Result<()> {
    let cfg = Config::parse();
    let filter = EnvFilter::try_from_default_env().unwrap_or_else(|_| EnvFilter::new("info"));
    tracing_subscriber::fmt().with_env_filter(filter).init();

    if let Err(e) = run(cfg).await {
        error!(error = %e, "fatal agent error");
        std::process::exit(1);
    }
    Ok(())
}

async fn run(cfg: Config) -> Result<()> {
    let cfg = Arc::new(cfg);
    let store = StateStore::new(cfg.state_path.clone())?;
    let saved = store.load()?;

    let hostname = cfg
        .hostname
        .clone()
        .filter(|h| !h.trim().is_empty())
        .or_else(|| std::env::var("HOSTNAME").ok().filter(|h| !h.trim().is_empty()))
        .unwrap_or_else(|| "unknown".into());

    let source = match cfg.source {
        SourceMode::Journald => "journald",
        SourceMode::File => "file",
        SourceMode::Auto => {
            if journal::journalctl_available() {
                "journald"
            } else {
                "file"
            }
        }
    }
    .to_string();

    let started = Instant::now();
    let status = SharedStatus::new(StatusSnapshot {
        state: AgentPhase::Starting,
        source: source.clone(),
        hostname: hostname.clone(),
        topic: cfg.kafka_topic.clone(),
        brokers: cfg.kafka_brokers.clone(),
        cursor: saved.cursor.clone(),
        file_position: saved.file_position.clone(),
        counters: Counters::default(),
        lag_events: 0,
        last_error: None,
        last_published_at: None,
        uptime_seconds: 0,
    });

    let listen = cfg.listen_socket_addr();
    let http_status = status.clone();
    tokio::spawn(async move {
        match tokio::net::TcpListener::bind(&listen).await {
            Ok(listener) => {
                if let Err(e) = axum::serve(listener, status::router(http_status)).await {
                    error!(error = %e, "status HTTP server failed");
                }
            }
            Err(e) => error!(error = %e, "status HTTP bind failed"),
        }
    });

    let producer = Arc::new(KafkaProducer::new(&cfg.kafka_brokers, &cfg.kafka_topic)?);
    let (tx, mut rx) = mpsc::channel::<event::SyslogEvent>(cfg.queue_size);
    let cancel = CancellationToken::new();

    let reader_handle = {
        let cfg = cfg.clone();
        let hostname = hostname.clone();
        let status = status.clone();
        let cancel = cancel.clone();
        let reader_source = source.clone();
        tokio::spawn(async move {
            let res = if reader_source == "journald" {
                journal::run_journald(cfg, hostname, status, tx, cancel).await
            } else {
                file_tail::run_file(cfg, hostname, status, tx, cancel).await
            };
            if let Err(e) = res {
                error!(error = %e, "journal reader stopped with error");
            }
        })
    };

    let mut current_cursor = saved.cursor.clone();
    let mut current_file_pos = saved.file_position.clone();
    let mut published_total = saved.published_total;

    loop {
        tokio::select! {
            _ = shutdown_signal() => {
                info!("shutdown signal received");
                break;
            }
            maybe_ev = rx.recv() => {
                let Some(ev) = maybe_ev else { break };
                status.update(|s| {
                    s.counters.read += 1;
                    s.lag_events = s.counters.read.saturating_sub(s.counters.published);
                }).await;

                let mut backoff = Duration::from_secs(1);
                loop {
                    match producer.send(&ev).await {
                        Ok(()) => {
                            published_total += 1;
                            let now = format_rfc3339_millis(jiff::Timestamp::now());
                            if !ev.cursor.is_empty() {
                                if source == "journald" {
                                    current_cursor = Some(ev.cursor.clone());
                                } else if let Some((ino, off)) = ev.cursor.split_once(':') {
                                    if let (Ok(inode), Ok(offset)) = (ino.parse(), off.parse()) {
                                        current_file_pos = status.snapshot().await.file_position.clone().or(Some(state::FilePosition {
                                            device: 0,
                                            inode,
                                            offset,
                                        }));
                                    }
                                }
                            }
                            let snap = status.snapshot().await;
                            let next_state = state::AgentState {
                                version: 1,
                                source: source.clone(),
                                cursor: current_cursor.clone(),
                                file_position: snap.file_position.clone().or(current_file_pos.clone()),
                                published_total,
                                updated_at: now.clone(),
                            };
                            if let Err(e) = store.save(&next_state) {
                                error!(error = %e, "failed to persist cursor");
                                status.update(|s| {
                                    s.state = AgentPhase::Error;
                                    s.last_error = Some(format!("state save: {e}"));
                                }).await;
                            }
                            status.update(|s| {
                                s.state = AgentPhase::Running;
                                s.counters.published += 1;
                                s.lag_events = s.counters.read.saturating_sub(s.counters.published);
                                s.cursor = next_state.cursor.clone();
                                s.file_position = next_state.file_position.clone();
                                s.last_error = None;
                                s.last_published_at = Some(now);
                                s.uptime_seconds = started.elapsed().as_secs();
                            }).await;
                            break;
                        }
                        Err(e) => {
                            warn!(error = %e, "publish failed, retrying");
                            status.update(|s| {
                                s.state = AgentPhase::Degraded;
                                s.counters.publish_errors += 1;
                                s.counters.retries += 1;
                                s.last_error = Some(e.to_string());
                            }).await;
                            tokio::select! {
                                _ = shutdown_signal() => {
                                    producer.flush(Duration::from_secs(10));
                                    return Ok(());
                                }
                                _ = tokio::time::sleep(backoff) => {}
                            }
                            backoff = (backoff * 2).min(Duration::from_secs(30));
                        }
                    }
                }
            }
        }
    }

    cancel.cancel();
    let _ = tokio::time::timeout(Duration::from_secs(5), reader_handle).await;
    producer.flush(Duration::from_secs(10));
    let final_state = state::AgentState {
        version: 1,
        source,
        cursor: current_cursor,
        file_position: status.snapshot().await.file_position,
        published_total,
        updated_at: format_rfc3339_millis(jiff::Timestamp::now()),
    };
    store.save(&final_state).context("final state save")?;
    status.update(|s| s.state = AgentPhase::Stopped).await;
    info!("agent stopped cleanly");
    Ok(())
}

async fn shutdown_signal() {
    let mut sigterm = tokio::signal::unix::signal(tokio::signal::unix::SignalKind::terminate())
        .expect("install SIGTERM handler");
    tokio::select! {
        _ = tokio::signal::ctrl_c() => {}
        _ = sigterm.recv() => {}
    }
}
