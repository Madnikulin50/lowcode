use std::fs;
use std::io::Write;
use std::path::PathBuf;

use anyhow::{Context, Result};
use serde::{Deserialize, Serialize};

use crate::parser::format_rfc3339_millis;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct FilePosition {
    pub device: u64,
    pub inode: u64,
    pub offset: u64,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct AgentState {
    pub version: u32,
    pub source: String,
    pub cursor: Option<String>,
    pub file_position: Option<FilePosition>,
    pub published_total: u64,
    pub updated_at: String,
}

impl Default for AgentState {
    fn default() -> Self {
        Self {
            version: 1,
            source: "journald".into(),
            cursor: None,
            file_position: None,
            published_total: 0,
            updated_at: format_rfc3339_millis(jiff::Timestamp::now()),
        }
    }
}

pub struct StateStore {
    path: PathBuf,
}

impl StateStore {
    pub fn new(path: PathBuf) -> Result<Self> {
        if let Some(dir) = path.parent() {
            fs::create_dir_all(dir)
                .with_context(|| format!("create state dir {}", dir.display()))?;
        }
        Ok(Self { path })
    }

    fn tmp_path(&self) -> PathBuf {
        let mut p = self.path.clone();
        let ext = p
            .extension()
            .map(|e| format!("{}.tmp", e.to_string_lossy()))
            .unwrap_or_else(|| "tmp".into());
        p.set_extension(ext);
        p
    }

    pub fn load(&self) -> Result<AgentState> {
        let tmp = self.tmp_path();
        if tmp.exists() {
            let _ = fs::remove_file(&tmp);
        }
        if !self.path.exists() {
            return Ok(AgentState::default());
        }
        let raw = fs::read_to_string(&self.path)
            .with_context(|| format!("read state {}", self.path.display()))?;
        let mut state: AgentState = serde_json::from_str(&raw)
            .with_context(|| format!("parse state {}", self.path.display()))?;
        state.version = 1;
        Ok(state)
    }

    pub fn save(&self, state: &AgentState) -> Result<()> {
        let tmp = self.tmp_path();
        let data = serde_json::to_vec_pretty(state)?;
        {
            let mut f = fs::File::create(&tmp)
                .with_context(|| format!("write {}", tmp.display()))?;
            f.write_all(&data)?;
            f.sync_all()?;
        }
        fs::rename(&tmp, &self.path)
            .with_context(|| format!("rename {} -> {}", tmp.display(), self.path.display()))?;
        if let Some(dir) = self.path.parent() {
            if let Ok(d) = fs::File::open(dir) {
                let _ = d.sync_all();
            }
        }
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::{SystemTime, UNIX_EPOCH};

    fn temp_state_path(name: &str) -> PathBuf {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        std::env::temp_dir().join(format!("syslog-agent-test-{name}-{}-{nanos}/state.json", std::process::id()))
    }

    #[test]
    fn first_run_returns_default_without_history_cursor() {
        let p = temp_state_path("default");
        let store = StateStore::new(p.clone()).unwrap();
        let s = store.load().unwrap();
        assert_eq!(s.version, 1);
        assert_eq!(s.source, "journald");
        assert_eq!(s.cursor, None);
        assert_eq!(s.published_total, 0);
        assert!(s.updated_at.ends_with('Z'));
        let _ = fs::remove_dir_all(p.parent().unwrap());
    }

    #[test]
    fn atomic_save_and_reload_preserves_cursor_and_file_position() {
        let p = temp_state_path("roundtrip");
        let store = StateStore::new(p.clone()).unwrap();
        let mut s = AgentState {
            source: "file".into(),
            cursor: Some("42:100".into()),
            file_position: Some(FilePosition { device: 8, inode: 42, offset: 100 }),
            published_total: 7,
            ..AgentState::default()
        };
        store.save(&s).unwrap();
        assert!(!store.tmp_path().exists());
        let loaded = store.load().unwrap();
        assert_eq!(loaded, s);

        s.cursor = Some("s=abc;i=99".into());
        s.source = "journald".into();
        s.published_total = 8;
        store.save(&s).unwrap();
        let loaded2 = store.load().unwrap();
        assert_eq!(loaded2.cursor.as_deref(), Some("s=abc;i=99"));
        assert_eq!(loaded2.published_total, 8);
        let _ = fs::remove_dir_all(p.parent().unwrap());
    }

    #[test]
    fn stale_tmp_is_ignored_and_corrupt_main_fails() {
        let p = temp_state_path("corrupt");
        let store = StateStore::new(p.clone()).unwrap();
        fs::write(store.tmp_path(), "{broken").unwrap();
        assert_eq!(store.load().unwrap().version, 1);
        assert!(!store.tmp_path().exists());

        fs::write(&p, "{not-json").unwrap();
        assert!(store.load().is_err());
        let _ = fs::remove_dir_all(p.parent().unwrap());
    }
}
