#!/usr/bin/env node
import { applyClickHouseDDL } from './clickhouse-ddl.mjs'
import { buildDashboardDefs } from './dashboard.mjs'
import {
  ensureChart,
  ensureDalConnection,
  ensureModule,
  ensureNamespace,
  ensurePage,
  field,
  makeApis,
  mintToken,
  setOf,
} from './helpers.mjs'
import { anomaliesPage, eventsPage, overviewPage } from './pages.mjs'

const SYSLOG_FIELDS = [
  ['timestamp', 'DateTime', 'Timestamp'],
  ['hostname', 'String', 'Hostname'],
  ['severity', 'Number', 'Severity'],
  ['severityLabel', 'String', 'Severity label'],
  ['facility', 'String', 'Facility'],
  ['process', 'String', 'Process'],
  ['pid', 'Number', 'PID'],
  ['message', 'Text', 'Message'],
  ['messageTemplate', 'Text', 'Message template'],
  ['cursor', 'Text', 'Journal cursor'],
  ['raw', 'Text', 'Raw record'],
]

const WINDOW_RULES = [
  ['error_spike', 'count', 3],
  ['frequency_spike', 'count', 3],
  ['new_pattern', 'messageTemplate', 3],
  ['noisy_process', 'count', 3],
]

async function applySchemaAlterations (systemApi, resource, connectionID) {
  const res = await systemApi('GET', `/dal/schema/alterations/?resource=${encodeURIComponent(resource)}&limit=200`)
  const pending = setOf(res).filter(a => !a.completedAt && !a.dismissedAt && (!connectionID || String(a.connectionID) === String(connectionID)))
  if (!pending.length) return
  const ids = pending.map(a => String(a.alterationID))
  const qs = ids.map(id => `alterationID[]=${encodeURIComponent(id)}`).join('&')
  await systemApi('POST', `/dal/schema/alterations/apply?${qs}`)
  console.log(`applied ${ids.length} schema alterations`)
  const after = setOf(await systemApi('GET', `/dal/schema/alterations/?resource=${encodeURIComponent(resource)}&limit=200`))
    .filter(a => !a.completedAt && !a.dismissedAt && (!connectionID || String(a.connectionID) === String(connectionID)))
  if (after.length) {
    throw new Error(`schema alterations still pending: ${JSON.stringify(after.map(a => ({ id: a.alterationID, kind: a.kind, error: a.error })))}`)
  }
}

async function ensureWindowRules (base, token, nsID, moduleID) {
  const headers = { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json', Accept: 'application/json' }
  const listRes = await fetch(`${base}/namespace/${nsID}/anomaly/rule/?moduleID=${moduleID}&limit=100`, { headers })
  const listJson = await listRes.json()
  const existing = setOf(listJson.response || listJson)

  for (const [detector, fieldName, threshold] of WINDOW_RULES) {
    if (existing.some(r => r.detector === detector && r.field === fieldName)) {
      continue
    }
    const body = {
      moduleID: String(moduleID),
      field: fieldName,
      detector,
      threshold,
      enabled: true,
      params: JSON.stringify({ windowSec: 60, minSamples: 20, minCount: 10, minAbsDelta: 15, maxSubjects: 50 }),
    }
    const res = await fetch(`${base}/namespace/${nsID}/anomaly/rule/`, {
      method: 'POST',
      headers,
      body: JSON.stringify(body),
    })
    const json = await res.json()
    if (!res.ok || json.error) {
      throw new Error(`create rule ${detector} failed: ${JSON.stringify(json.error || json)}`)
    }
    console.log('created anomaly rule', detector)
  }
}

async function main () {
  const serverBase = (process.env.AUTH_API || process.env.API_BASE?.replace(/\/api\/?$/, '') || 'http://127.0.0.1:28089').replace(/\/$/, '')
  const token = await mintToken(serverBase)
  const { base, systemApi, composeApi } = makeApis(token)

  const chPassword = process.env.CLICKHOUSE_PASSWORD
  if (!chPassword) throw new Error('CLICKHOUSE_PASSWORD is required')

  applyClickHouseDDL({
    container: process.env.CLICKHOUSE_CONTAINER || 'test14-clickhouse-1',
    database: 'syslog',
    table: 'syslog_events',
    ttlDays: Number(process.env.CLICKHOUSE_TTL_DAYS || 30),
  })

  const chAddr = process.env.CLICKHOUSE_ADDR || 'clickhouse:9000'
  const dsn = `clickhouse://default:${encodeURIComponent(chPassword)}@${chAddr}/syslog?dial_timeout=5s&read_timeout=30s`
  const connectionID = await ensureDalConnection(systemApi, {
    handle: 'syslog-clickhouse',
    type: 'corteza::system:dal-connection',
    meta: { name: 'Syslog ClickHouse', ownership: 'syslog-analysis' },
    config: {
      dal: {
        type: 'corteza::dal:connection:dsn',
        params: { dsn },
        modelIdent: 'syslog_events',
        modelIdentCheck: [],
      },
      privacy: { sensitivityLevelID: '0' },
    },
  })

  const nsID = await ensureNamespace(composeApi, {
    name: 'Syslog Analysis',
    slug: 'syslog-analysis',
    meta: { description: 'Real-time system syslog analytics (Kafka → ClickHouse)' },
  })

  let runAsUserID = process.env.KAFKA_RUN_AS_USER_ID
  if (!runAsUserID) {
    const me = await systemApi('GET', '/users/?limit=5')
    const set = setOf(me)
    if (!set.length) throw new Error('Cannot determine admin user ID; set KAFKA_RUN_AS_USER_ID')
    runAsUserID = set.find(u => u.handle === 'admin')?.userID || set[0].userID
  }

  const moduleID = await ensureModule(composeApi, nsID, {
    name: 'Syslog Events',
    handle: 'syslog_events',
    config: {
      records: { readOnly: true },
      dal: {
        connectionID: String(connectionID),
        ident: 'syslog_events',
        systemFieldEncoding: {
          namespaceID: { omit: true },
          moduleID: { omit: true },
          meta: { omit: true },
          ownedBy: { omit: true },
          createdBy: { omit: true },
          updatedAt: { omit: true },
          updatedBy: { omit: true },
          deletedAt: { omit: true },
          deletedBy: { omit: true },
          revision: { omit: true },
        },
      },
      connector: {
        type: 'kafka',
        kafkaEnabled: true,
        kafkaBrokers: process.env.KAFKA_BROKERS || 'kafka:9092',
        kafkaTopic: process.env.SYSLOG_KAFKA_TOPIC || 'syslog.events',
        kafkaGroup: 'lowcode-syslog-analysis',
        kafkaRunAsUserID: String(runAsUserID),
        kafkaMaxAttempts: 3,
        kafkaDLQ: true,
        fieldMapping: SYSLOG_FIELDS.map(([name]) => ({ field: name, source: name })),
      },
    },
    fields: SYSLOG_FIELDS.map(([name, kind, label]) => field(name, kind, label)),
  })

  await applySchemaAlterations(systemApi, `corteza::compose:module/${nsID}/${moduleID}`, connectionID)

  const { charts } = buildDashboardDefs(moduleID)
  const chartIDs = {}
  for (const def of charts) {
    chartIDs[def.handle] = await ensureChart(composeApi, nsID, def)
  }

  await ensurePage(composeApi, nsID, overviewPage(moduleID, chartIDs))
  await ensurePage(composeApi, nsID, eventsPage(moduleID))
  await ensurePage(composeApi, nsID, anomaliesPage(moduleID))

  await ensureWindowRules(base, token, nsID, moduleID)

  const status = await composeApi('GET', `/namespace/${nsID}/module/${moduleID}/kafka-ingest/status`)
  console.log('kafka-ingest status:', JSON.stringify(status))
  if (status.state !== 'running') {
    throw new Error(`kafka-ingest is not running: ${status.lastError || status.state}`)
  }

  try {
    await composeApi('GET', `/namespace/${nsID}/module/${moduleID}/record/report?limit=1`)
  } catch (e) {
    if (String(e.message).includes('does not exist')) {
      throw new Error(
        `DAL model is not loaded on ${base} (${e.message}). ` +
        'Если провижининг запускался против другого процесса — перезапустите этот сервер с тем же SECRET_FIELD_KEY ' +
        'или повторите apply.mjs с API_BASE этого сервера.',
      )
    }
    throw e
  }

  console.log(JSON.stringify({ namespaceID: nsID, moduleID, connectionID }))
}

main().catch(e => {
  console.error(e.message || e)
  process.exit(1)
})
