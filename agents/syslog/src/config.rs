use std::path::PathBuf;

use clap::{Parser, ValueEnum};

#[derive(Debug, Clone, Copy, PartialEq, Eq, ValueEnum)]
pub enum SourceMode {
    Auto,
    Journald,
    File,
}

#[derive(Debug, Clone, Parser)]
#[command(name = "syslog-agent", version, about = "System journal to Kafka forwarder")]
pub struct Config {
    #[arg(long, env = "SYSLOG_KAFKA_BROKERS", default_value = "localhost:9092")]
    pub kafka_brokers: String,

    #[arg(long, env = "SYSLOG_KAFKA_TOPIC", default_value = "syslog.events")]
    pub kafka_topic: String,

    #[arg(long, env = "SYSLOG_SOURCE", value_enum, default_value = "auto")]
    pub source: SourceMode,

    #[arg(long, env = "SYSLOG_FILE_PATH", default_value = "/var/log/syslog")]
    pub file_path: PathBuf,

    #[arg(long, env = "SYSLOG_STATE_PATH", default_value = "/data/state.json")]
    pub state_path: PathBuf,

    #[arg(long, env = "SYSLOG_LISTEN_ADDR", default_value = ":8091")]
    pub listen_addr: String,

    #[arg(long, env = "SYSLOG_HOSTNAME")]
    pub hostname: Option<String>,

    #[arg(long, env = "SYSLOG_QUEUE_SIZE", default_value_t = 1000)]
    pub queue_size: usize,

    #[arg(long, env = "SYSLOG_MAX_MESSAGE_BYTES", default_value_t = 32768)]
    pub max_message_bytes: usize,
}

impl Config {
    pub fn listen_socket_addr(&self) -> String {
        if let Some(port) = self.listen_addr.strip_prefix(':') {
            format!("0.0.0.0:{port}")
        } else {
            self.listen_addr.clone()
        }
    }
}
