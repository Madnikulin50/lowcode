use std::sync::LazyLock;

use jiff::Timestamp;
use regex::Regex;
use serde_json::Value;

use crate::event::SyslogEvent;

const TRUNCATED_SUFFIX: &str = "…[truncated]";
const MAX_TEMPLATE_BYTES: usize = 1024;
const MAX_RAW_BYTES: usize = 65536;
const MAX_PROCESS_BYTES: usize = 255;

static RE_UUID: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b").unwrap());
static RE_IP: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"\b\d{1,3}(?:\.\d{1,3}){3}\b").unwrap());
static RE_HEX: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"\b(?:0x[0-9a-fA-F]+|[0-9a-fA-F]{12,})\b").unwrap());
static RE_PATH: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"(?:/[A-Za-z0-9_.\-]+){2,}").unwrap());
static RE_NUM: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"\b\d+(?:\.\d+)?\b").unwrap());
static RE_SPACES: LazyLock<Regex> = LazyLock::new(|| Regex::new(r"\s+").unwrap());

static RE_RFC5424: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"^<(\d{1,3})>1\s+(\S+)\s+(\S+)\s+(\S+)(?:\s+(\d+)|\s+-)?\s+-\s+(.*)$").unwrap()
});
static RE_RFC3164: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"^([A-Z][a-z]{2}\s+\d{1,2}\s+\d{2}:\d{2}:\d{2})\s+(\S+)\s+([^\s:\[]+)(?:\[(\d+)\])?:\s*(.*)$").unwrap()
});

pub fn severity_label(priority: u8) -> &'static str {
    match priority {
        0 => "emerg",
        1 => "alert",
        2 => "crit",
        3 => "err",
        4 => "warning",
        5 => "notice",
        6 => "info",
        _ => "debug",
    }
}

pub fn facility_name(code: u32) -> String {
    match code {
        0 => "kern".into(),
        1 => "user".into(),
        2 => "mail".into(),
        3 => "daemon".into(),
        4 => "auth".into(),
        5 => "syslog".into(),
        6 => "lpr".into(),
        7 => "news".into(),
        8 => "uucp".into(),
        9 => "cron".into(),
        10 => "authpriv".into(),
        11 => "ftp".into(),
        12 => "ntp".into(),
        13 => "security".into(),
        14 => "console".into(),
        15 => "solaris-cron".into(),
        16..=23 => format!("local{}", code - 16),
        other => format!("f{other}"),
    }
}

pub fn truncate_utf8(s: &str, max_bytes: usize, suffix: &str) -> String {
    if s.len() <= max_bytes {
        return s.to_string();
    }
    if max_bytes <= suffix.len() {
        return suffix.chars().take(max_bytes).collect();
    }
    let target = max_bytes - suffix.len();
    let mut end = target.min(s.len());
    while end > 0 && !s.is_char_boundary(end) {
        end -= 1;
    }
    let mut out = String::with_capacity(end + suffix.len());
    out.push_str(&s[..end]);
    out.push_str(suffix);
    out
}

pub fn normalize_template(message: &str) -> String {
    let cut = truncate_utf8(message, MAX_TEMPLATE_BYTES, "");
    let s = RE_UUID.replace_all(&cut, "<UUID>");
    let s = RE_IP.replace_all(&s, "<IP>");
    let s = RE_HEX.replace_all(&s, "<HEX>");
    let s = RE_PATH.replace_all(&s, "<PATH>");
    let s = RE_NUM.replace_all(&s, "<NUM>");
    let s = RE_SPACES.replace_all(&s, " ");
    s.trim().to_string()
}

fn json_string(v: &Value, key: &str) -> Option<String> {
    match v.get(key) {
        Some(Value::String(s)) if !s.trim().is_empty() => Some(s.clone()),
        Some(Value::Number(n)) => Some(n.to_string()),
        _ => None,
    }
}

fn json_u64(v: &Value, key: &str) -> Option<u64> {
    match v.get(key) {
        Some(Value::String(s)) => s.trim().parse().ok(),
        Some(Value::Number(n)) => n.as_u64(),
        _ => None,
    }
}

fn json_message(v: &Value) -> String {
    match v.get("MESSAGE") {
        Some(Value::String(s)) => s.clone(),
        Some(Value::Array(bytes)) => {
            let raw: Vec<u8> = bytes.iter().filter_map(|b| b.as_u64().map(|n| n as u8)).collect();
            String::from_utf8_lossy(&raw).into_owned()
        }
        Some(other) => other.to_string(),
        None => String::new(),
    }
}

pub fn format_rfc3339_millis(ts: Timestamp) -> String {
    let millis = ts.subsec_millisecond();
    let dt = ts.to_zoned_datetime(jiff::tz::TimeZone::UTC).datetime();
    format!(
        "{:04}-{:02}-{:02}T{:02}:{:02}:{:02}.{:03}Z",
        dt.year(),
        dt.month() as u8,
        dt.day() as u8,
        dt.hour() as u8,
        dt.minute() as u8,
        dt.second() as u8,
        millis
    )
}

pub fn parse_journal_record(v: &Value, fallback_hostname: &str, max_msg_bytes: usize) -> SyslogEvent {
    let timestamp = json_u64(v, "__REALTIME_TIMESTAMP")
        .and_then(|us| i64::try_from(us).ok())
        .and_then(|us| Timestamp::from_microsecond(us).ok())
        .map(format_rfc3339_millis)
        .unwrap_or_else(|| format_rfc3339_millis(Timestamp::now()));

    let hostname = json_string(v, "_HOSTNAME").unwrap_or_else(|| fallback_hostname.to_string());
    let severity = json_u64(v, "PRIORITY").unwrap_or(6).min(7) as u8;
    let facility = json_u64(v, "SYSLOG_FACILITY")
        .map(|c| facility_name(c as u32))
        .unwrap_or_else(|| "unknown".into());
    let process = json_string(v, "SYSLOG_IDENTIFIER")
        .or_else(|| json_string(v, "_COMM"))
        .map(|p| truncate_utf8(&p, MAX_PROCESS_BYTES, ""))
        .filter(|p| !p.is_empty())
        .unwrap_or_else(|| "unknown".into());
    let pid = json_u64(v, "_PID").unwrap_or(0).min(u32::MAX as u64) as u32;
    let message = truncate_utf8(&json_message(v), max_msg_bytes, TRUNCATED_SUFFIX);
    let message_template = normalize_template(&message);
    let cursor = json_string(v, "__CURSOR").unwrap_or_default();
    let raw = truncate_utf8(&v.to_string(), MAX_RAW_BYTES, TRUNCATED_SUFFIX);

    SyslogEvent {
        timestamp,
        hostname,
        severity,
        severity_label: severity_label(severity).into(),
        facility,
        process,
        pid,
        message,
        message_template,
        cursor,
        raw,
    }
}

pub fn parse_syslog_line(
    line: &str,
    fallback_hostname: &str,
    cursor: &str,
    now: Timestamp,
    max_msg_bytes: usize,
) -> SyslogEvent {
    let timestamp = format_rfc3339_millis(now);
    let raw = truncate_utf8(line, MAX_RAW_BYTES, TRUNCATED_SUFFIX);

    if let Some(c) = RE_RFC5424.captures(line) {
        let pri: u8 = c[1].parse().unwrap_or(134);
        let sev = (pri & 7).min(7);
        let fac = facility_name((pri >> 3) as u32);
        let ts = c[2]
            .parse::<Timestamp>()
            .map(format_rfc3339_millis)
            .unwrap_or_else(|_| timestamp.clone());
        let hostname = if &c[3] == "-" { fallback_hostname.to_string() } else { c[3].to_string() };
        let process = if &c[4] == "-" { "unknown".into() } else { c[4].to_string() };
        let pid = c.get(5).and_then(|m| m.as_str().parse().ok()).unwrap_or(0);
        let message = truncate_utf8(&c[6], max_msg_bytes, TRUNCATED_SUFFIX);
        let message_template = normalize_template(&message);
        return SyslogEvent {
            timestamp: ts,
            hostname,
            severity: sev,
            severity_label: severity_label(sev).into(),
            facility: fac,
            process,
            pid,
            message,
            message_template,
            cursor: cursor.to_string(),
            raw,
        };
    }

    if let Some(c) = RE_RFC3164.captures(line) {
        let host = c[2].to_string();
        let process = c[3].to_string();
        let pid = c.get(4).and_then(|m| m.as_str().parse().ok()).unwrap_or(0);
        let message = truncate_utf8(&c[5], max_msg_bytes, TRUNCATED_SUFFIX);
        let message_template = normalize_template(&message);
        return SyslogEvent {
            timestamp,
            hostname: if host.is_empty() { fallback_hostname.to_string() } else { host },
            severity: 6,
            severity_label: severity_label(6).into(),
            facility: "file".into(),
            process,
            pid,
            message,
            message_template,
            cursor: cursor.to_string(),
            raw,
        };
    }

    let message = truncate_utf8(line, max_msg_bytes, TRUNCATED_SUFFIX);
    let message_template = normalize_template(&message);
    SyslogEvent {
        timestamp,
        hostname: fallback_hostname.to_string(),
        severity: 6,
        severity_label: severity_label(6).into(),
        facility: "file".into(),
        process: "unknown".into(),
        pid: 0,
        message,
        message_template,
        cursor: cursor.to_string(),
        raw,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn severity_labels_cover_0_to_7() {
        let expected = ["emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"];
        for (i, label) in expected.iter().enumerate() {
            assert_eq!(severity_label(i as u8), *label);
        }
        assert_eq!(severity_label(42), "debug");
    }

    #[test]
    fn facility_names() {
        assert_eq!(facility_name(0), "kern");
        assert_eq!(facility_name(3), "daemon");
        assert_eq!(facility_name(10), "authpriv");
        assert_eq!(facility_name(16), "local0");
        assert_eq!(facility_name(23), "local7");
        assert_eq!(facility_name(99), "f99");
    }

    #[test]
    fn journal_record_parses_string_and_numeric_fields() {
        let v = json!({
            "__CURSOR": "s=abc;i=42",
            "__REALTIME_TIMESTAMP": "1797339296789000",
            "_HOSTNAME": "maxim-pc",
            "PRIORITY": "3",
            "SYSLOG_FACILITY": "10",
            "SYSLOG_IDENTIFIER": "sshd",
            "_PID": "4210",
            "MESSAGE": "Failed password for root from 10.0.0.5 port 51234 ssh2"
        });
        let ev = parse_journal_record(&v, "fallback", 32768);
        assert_eq!(ev.timestamp, "2026-12-15T12:54:56.789Z");
        assert_eq!(ev.hostname, "maxim-pc");
        assert_eq!(ev.severity, 3);
        assert_eq!(ev.severity_label, "err");
        assert_eq!(ev.facility, "authpriv");
        assert_eq!(ev.process, "sshd");
        assert_eq!(ev.pid, 4210);
        assert_eq!(ev.cursor, "s=abc;i=42");
        assert_eq!(
            ev.message_template,
            "Failed password for root from <IP> port <NUM> ssh2"
        );
        assert!(ev.raw.contains("__CURSOR"));
    }

    #[test]
    fn journal_record_numeric_fields_and_binary_message() {
        let v = json!({
            "PRIORITY": 2,
            "SYSLOG_FACILITY": 0,
            "_COMM": "kernel",
            "MESSAGE": [104, 105, 255]
        });
        let ev = parse_journal_record(&v, "myhost", 32768);
        assert_eq!(ev.hostname, "myhost");
        assert_eq!(ev.severity, 2);
        assert_eq!(ev.severity_label, "crit");
        assert_eq!(ev.facility, "kern");
        assert_eq!(ev.process, "kernel");
        assert_eq!(ev.pid, 0);
        assert!(ev.message.starts_with("hi"));
    }

    #[test]
    fn missing_fields_have_safe_defaults() {
        let ev = parse_journal_record(&json!({}), "fallback", 32768);
        assert_eq!(ev.severity, 6);
        assert_eq!(ev.facility, "unknown");
        assert_eq!(ev.process, "unknown");
        assert_eq!(ev.pid, 0);
        assert_eq!(ev.hostname, "fallback");
    }

    #[test]
    fn template_normalization_masks_ids() {
        let t = normalize_template(
            "user 550e8400-e29b-41d4-a716-446655440000 from 192.168.1.10 via /var/log/auth.log code 0xdeadbeef pid 1234 hex abcdef0123456789",
        );
        assert_eq!(
            t,
            "user <UUID> from <IP> via <PATH> code <HEX> pid <NUM> hex <HEX>"
        );
    }

    #[test]
    fn utf8_truncation_adds_suffix_and_respects_limits() {
        let long = "я".repeat(30_000);
        let cut = truncate_utf8(&long, 32768, TRUNCATED_SUFFIX);
        assert!(cut.len() <= 32768);
        assert!(cut.ends_with(TRUNCATED_SUFFIX));
        assert!(cut.is_char_boundary(cut.len()));
    }

    #[test]
    fn unparsed_line_is_delivered_as_file_event() {
        let ev = parse_syslog_line(
            "not a standard syslog line 123",
            "myhost",
            "12:99",
            Timestamp::from_second(1_765_894_496).unwrap(),
            32768,
        );
        assert_eq!(ev.severity, 6);
        assert_eq!(ev.facility, "file");
        assert_eq!(ev.process, "unknown");
        assert_eq!(ev.message, "not a standard syslog line 123");
        assert_eq!(ev.cursor, "12:99");
    }

    #[test]
    fn rfc3164_and_rfc5424_lines() {
        let ev = parse_syslog_line(
            "Dec 15 12:00:01 maxim-pc cron[123]: job 42 done",
            "fallback",
            "1:10",
            Timestamp::from_second(1_765_894_496).unwrap(),
            32768,
        );
        assert_eq!(ev.hostname, "maxim-pc");
        assert_eq!(ev.process, "cron");
        assert_eq!(ev.pid, 123);
        assert_eq!(ev.message, "job 42 done");
        assert_eq!(ev.message_template, "job <NUM> done");

        let ev2 = parse_syslog_line(
            "<134>1 2026-12-15T12:00:01.123Z host app 77 - started",
            "fallback",
            "1:11",
            Timestamp::from_second(1_765_894_496).unwrap(),
            32768,
        );
        assert_eq!(ev2.severity, 6);
        assert_eq!(ev2.facility, "local0");
        assert_eq!(ev2.timestamp, "2026-12-15T12:00:01.123Z");
    }
}
