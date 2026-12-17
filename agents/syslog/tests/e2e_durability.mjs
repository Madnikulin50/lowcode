#!/usr/bin/env node
// SC-002 durability matrix: 1000 events (250 per scenario) across restarts of
// syslog-agent, server, kafka and clickhouse — zero silent loss.
import { execFileSync } from 'node:child_process'
import { makeApis, mintToken, setOf } from '../compose/helpers.mjs'

const composeFile = process.env.COMPOSE_FILE || new URL('../../../docker-conf/test14/docker-compose.yml', import.meta.url).pathname

function dc (...args) {
  return execFileSync('docker', ['compose', '-f', composeFile, ...args], { encoding: 'utf8' })
}

function assert (cond, msg) {
  if (!cond) throw new Error('ASSERT FAILED: ' + msg)
}

async function waitFor (fn, timeoutMs, label) {
  const start = Date.now()
  while (Date.now() - start < timeoutMs) {
    const v = await fn()
    if (v) return v
    await new Promise(r => setTimeout(r, 2000))
  }
  throw new Error('Timeout waiting for ' + label)
}

async function countMarker (composeApi, nsID, moduleID, marker) {
  const res = await composeApi('GET', `/namespace/${nsID}/module/${moduleID}/record/report?filter=${encodeURIComponent(`message LIKE '%${marker}%'`)}`)
  const rows = res.set || res
  return rows.length ? Number(rows[0].count) : 0
}

async function sendBatch (marker, from, to) {
  for (let i = from; i < to; i++) {
    execFileSync('logger', [`${marker}-${i}`])
  }
}

async function main () {
  const serverBase = (process.env.API_BASE || 'http://127.0.0.1:28089/api').replace(/\/$/, '')
  const token = await mintToken(serverBase.replace(/\/api$/, ''))
  const { composeApi } = makeApis(token)
  const ns = setOf(await composeApi('GET', '/namespace/?limit=100')).find(n => n.slug === 'syslog-analysis')
  const mod = setOf(await composeApi('GET', `/namespace/${ns.namespaceID}/module/?handle=syslog_events`))[0]
  const nsID = ns.namespaceID
  const moduleID = mod.moduleID
  const run = Date.now()
  let total = 0

  // 1. Agent restart: 250 before stop + 250 while stopped = 500? Split 125+125 per scenario (250 each)
  {
    const m = `dur-agent-${run}`
    await sendBatch(m, 0, 125)
    dc('stop', 'syslog-agent')
    await sendBatch(m, 125, 250)
    dc('start', 'syslog-agent')
    await waitFor(() => countMarker(composeApi, nsID, moduleID, m).then(c => c >= 250), 90000, 'agent restart batch')
    const c = await countMarker(composeApi, nsID, moduleID, m)
    console.log(`scenario agent-restart: ${c}/250`)
    total += c
  }

  // 2. Server restart (events generated while server is down must wait in Kafka)
  {
    const m = `dur-server-${run}`
    dc('stop', 'server')
    await sendBatch(m, 0, 250)
    dc('start', 'server')
    await waitFor(() => countMarker(composeApi, nsID, moduleID, m).then(c => c >= 250).catch(() => false), 120000, 'server restart batch')
    const c = await countMarker(composeApi, nsID, moduleID, m)
    console.log(`scenario server-restart: ${c}/250`)
    total += c
  }

  // 3. Kafka restart
  {
    const m = `dur-kafka-${run}`
    dc('stop', 'kafka')
    await sendBatch(m, 0, 250)
    dc('start', 'kafka')
    await waitFor(() => countMarker(composeApi, nsID, moduleID, m).then(c => c >= 250).catch(() => false), 120000, 'kafka restart batch')
    const c = await countMarker(composeApi, nsID, moduleID, m)
    console.log(`scenario kafka-restart: ${c}/250`)
    total += c
  }

  // 4. ClickHouse restart (kafka-ingest retries/DLQ must recover)
  {
    const m = `dur-ch-${run}`
    dc('stop', 'clickhouse')
    await sendBatch(m, 0, 250)
    dc('start', 'clickhouse')
    await waitFor(() => countMarker(composeApi, nsID, moduleID, m).then(c => c >= 250).catch(() => false), 120000, 'clickhouse restart batch')
    const c = await countMarker(composeApi, nsID, moduleID, m)
    console.log(`scenario clickhouse-restart: ${c}/250`)
    total += c
  }

  assert(total >= 1000, `expected >=1000 delivered events, got ${total}`)
  console.log(`PASS SC-002: ${total}/1000 events delivered across agent/server/kafka/clickhouse restarts`)
}

main().catch(e => { console.error(e); process.exit(1) })
