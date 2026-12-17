use std::sync::Arc;

use axum::extract::State;
use axum::http::StatusCode;
use axum::response::IntoResponse;
use axum::routing::get;
use axum::{Json, Router};
use serde::Serialize;
use tokio::sync::RwLock;

use crate::state::FilePosition;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum AgentPhase {
    Starting,
    Running,
    Degraded,
    Error,
    Stopped,
}

#[derive(Debug, Clone, Default, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Counters {
    pub read: u64,
    pub published: u64,
    pub parse_errors: u64,
    pub publish_errors: u64,
    pub retries: u64,
}

#[derive(Debug, Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct StatusSnapshot {
    pub state: AgentPhase,
    pub source: String,
    pub hostname: String,
    pub topic: String,
    pub brokers: String,
    pub cursor: Option<String>,
    pub file_position: Option<FilePosition>,
    pub counters: Counters,
    pub lag_events: u64,
    pub last_error: Option<String>,
    pub last_published_at: Option<String>,
    pub uptime_seconds: u64,
}

pub struct SharedStatus {
    inner: RwLock<StatusSnapshot>,
}

impl SharedStatus {
    pub fn new(initial: StatusSnapshot) -> Arc<Self> {
        Arc::new(Self {
            inner: RwLock::new(initial),
        })
    }

    pub async fn snapshot(&self) -> StatusSnapshot {
        self.inner.read().await.clone()
    }

    pub async fn update<F: FnOnce(&mut StatusSnapshot)>(&self, f: F) {
        let mut guard = self.inner.write().await;
        f(&mut guard);
    }
}

async fn healthz(State(st): State<Arc<SharedStatus>>) -> impl IntoResponse {
    let snap = st.snapshot().await;
    match snap.state {
        AgentPhase::Error | AgentPhase::Stopped => (StatusCode::SERVICE_UNAVAILABLE, "error"),
        _ => (StatusCode::OK, "ok"),
    }
}

async fn status(State(st): State<Arc<SharedStatus>>) -> Json<StatusSnapshot> {
    Json(st.snapshot().await)
}

pub fn router(st: Arc<SharedStatus>) -> Router {
    Router::new()
        .route("/healthz", get(healthz))
        .route("/status", get(status))
        .with_state(st)
}
