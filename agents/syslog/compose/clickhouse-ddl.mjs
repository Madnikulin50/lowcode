import { execFileSync } from 'node:child_process'

export function applyClickHouseDDL ({ container = 'test14-clickhouse-1', database = 'syslog', table = 'syslog_events', ttlDays = 30 } = {}) {
  const ttl = Number(ttlDays) > 0 ? Number(ttlDays) : 30
  const sql = `
CREATE DATABASE IF NOT EXISTS ${database};
CREATE TABLE IF NOT EXISTS ${database}.${table} (
  id UInt64,
  created_at DateTime64(3, 'UTC') DEFAULT now64(3),
  timestamp DateTime64(3, 'UTC'),
  hostname String,
  severity Decimal(15, 3),
  severityLabel String,
  facility String,
  process String,
  pid Decimal(15, 3),
  message String,
  messageTemplate String,
  cursor String,
  raw String
) ENGINE = MergeTree
PARTITION BY toYYYYMM(timestamp)
ORDER BY (timestamp, hostname, process, id)
TTL timestamp + INTERVAL ${ttl} DAY;
ALTER TABLE ${database}.${table} MODIFY TTL timestamp + INTERVAL ${ttl} DAY;
`
  execFileSync('docker', [
    'exec', '-i', container,
    'clickhouse-client', '--multiquery',
    '--user', process.env.CLICKHOUSE_USER || 'default',
    '--password', process.env.CLICKHOUSE_PASSWORD || '',
  ], { input: sql, stdio: ['pipe', 'inherit', 'inherit'] })
  console.log(`ClickHouse DDL applied: ${database}.${table} (TTL ${ttl}d)`)
}
