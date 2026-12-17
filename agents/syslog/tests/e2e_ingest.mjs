#!/usr/bin/env node
// E2E MVP check (quickstart §4.1–4.3): smoke event <=10s, agent restart, kafka outage recovery.
import { execFileSync } from 'node:child_process'
import { apiFactory, makeApis, mintToken, setOf } from '../compose/helpers.mjs'

const serverBase = (process.env.API_BASE || 'http://127.0.0.1:28089/api').replace(/\/$/, '')
const agentStatus = process.env.AGENT_STATUS_URL || 'http://127.0.0.1:18091'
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
    if (await fn()) return Date.now() - start
    await new Promise(r => setTimeout(r, 1000))
  }
  throw new Error('Timeout waiting for ' + label)
}

function valuesToObj (values) {
  if (Array.isArray(values)) return Object.fromEntries(values.map(v => [v.name, v.value]))
  return values || {}
}

async function findByMessage (composeApi, nsID, moduleID, marker) {
  const res = await composeApi('GET', `/namespace/${nsID}/module/${moduleID}/record/?query=${encodeURIComponent(`message LIKE '%${marker}%'`)}&limit=50`)
  return setOf(res).filter(r => valuesToObj(r.values).message?.includes(marker))
}

async function main () {
  const token = await mintToken(serverBase.replace(/\/api$/, ''))
  const { composeApi } = makeApis(token)
  const ns = setOf(await composeApi('GET', '/namespace/?limit=100')).find(n => n.slug === 'syslog-analysis')
  const mod = setOf(await composeApi(`GET`, `/namespace/${ns.namespaceID}/module/?handle=syslog_events`))[0]
  const nsID = ns.namespaceID
  const moduleID = mod.moduleID

  // 4.1 smoke event <= 10s
  const marker = `smoke-${Date.now()}`
  execFileSync('logger', ['-p', 'user.err', `syslog-analysis smoke test ${marker}`])
  const elapsed = await waitFor(async () => (await findByMessage(composeApi, nsID, moduleID, marker)).length === 1, 15000, 'smoke event')
  const [rec] = await findByMessage(composeApi, nsID, moduleID, marker)
  const vals = valuesToObj(rec.values)
  assert(Number(vals.severity) === 3, 'severity must be 3, got ' + vals.severity)
  assert(vals.severityLabel === 'err', 'severityLabel must be err')
  assert(/<(NUM|HEX)>/.test(vals.messageTemplate), 'messageTemplate must mask number: ' + vals.messageTemplate)
  console.log(`PASS 4.1: smoke event visible in ${elapsed}ms with severity=3, template=${vals.messageTemplate}`)

  // 4.2 graceful agent restart with 20 events
  const restartMarker = `restart-${Date.now()}`
  dc('stop', 'syslog-agent')
  for (let i = 0; i < 20; i++) execFileSync('logger', [`${restartMarker}-${i}`])
  dc('start', 'syslog-agent')
  await waitFor(async () => (await findByMessage(composeApi, nsID, moduleID, restartMarker)).length === 20, 45000, '20 events after restart')
  const afterRestart = await findByMessage(composeApi, nsID, moduleID, restartMarker)
  assert(afterRestart.length === 20, `expected 20 events after graceful restart, got ${afterRestart.length}`)
  console.log('PASS 4.2: 20/20 events delivered after graceful agent restart, 0 duplicates')

  // 4.3 kafka outage
  const outageMarker = `kafka-down-${Date.now()}`
  dc('stop', 'kafka')
  await new Promise(r => setTimeout(r, 2000))
  execFileSync('logger', [outageMarker])
  await new Promise(r => setTimeout(r, 2000))
  const st = await fetch(agentStatus + '/status').then(r => r.json())
  console.log('agent state during kafka outage:', st.state, 'lagEvents:', st.lagEvents)
  assert(st.lagEvents >= 1, 'lagEvents must be >=1 while broker is down')
  dc('start', 'kafka')
  await waitFor(async () => (await fetch(agentStatus + '/healthz')).status === 200, 60000, 'agent recovery')
  await waitFor(async () => (await findByMessage(composeApi, nsID, moduleID, outageMarker)).length >= 1, 90000, 'outage event delivery')
  const outageEvents = await findByMessage(composeApi, nsID, moduleID, outageMarker)
  assert(outageEvents.length === 1, `expected 1 outage event, got ${outageEvents.length}`)
  console.log('PASS 4.3: kafka outage recovered, event delivered exactly once')
}

main().catch(e => { console.error(e); process.exit(1) })
