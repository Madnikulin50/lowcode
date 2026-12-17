use serde::{Deserialize, Serialize};

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct SyslogEvent {
    pub timestamp: String,
    pub hostname: String,
    pub severity: u8,
    pub severity_label: String,
    pub facility: String,
    pub process: String,
    pub pid: u32,
    pub message: String,
    pub message_template: String,
    pub cursor: String,
    pub raw: String,
}
