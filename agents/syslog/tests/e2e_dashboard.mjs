#!/usr/bin/env node
// E2E dashboard check (quickstart §4.1, §4.5): report TOP-N limit/sort & filters.
import { apiFactory, makeApis, mintToken, setOf } from '../compose/helpers.mjs'

function assert (cond, msg) {
  if (!cond) throw new Error('ASSERT FAILED: ' + msg)
}

async function main () {
  const serverBase = (process.env.API_BASE || 'http://127.0.0.1:28089/api').replace(/\/$/, '')
  const token = await mintToken(serverBase.replace(/\/api$/, ''))
  const { composeApi } = makeApis(token)
  const ns = setOf(await composeApi('GET', '/namespace/?limit=100')).find(n => n.slug === 'syslog-analysis')
  const mod = setOf(await composeApi('GET', `/namespace/${ns.namespaceID}/module/?handle=syslog_events`))[0]
  const nsID = ns.namespaceID
  const moduleID = mod.moduleID

  const pages = setOf(await composeApi('GET', `/namespace/${nsID}/page/?limit=50`))
  for (const h of ['overview', 'events', 'anomalies']) {
    assert(pages.some(p => p.handle === h), `page ${h} must exist`)
  }

  const charts = setOf(await composeApi('GET', `/namespace/${nsID}/chart/?limit=50`))
  assert(charts.length >= 6, 'expected >=6 charts, got ' + charts.length)

  const top = await composeApi('GET', `/namespace/${nsID}/module/${moduleID}/record/report?dimensions=messageTemplate&filter=${encodeURIComponent('severity <= 3')}&limit=10&sort=${encodeURIComponent('count DESC')}`)
  const rows = top.set || top
  assert(Array.isArray(rows), 'report must return array')
  assert(rows.length <= 10, `TOP-N must return <=10 rows, got ${rows.length}`)
  for (let i = 1; i < rows.length; i++) {
    assert(Number(rows[i - 1].count) >= Number(rows[i].count), 'rows must be sorted by count DESC')
  }

  const filtered = await composeApi('GET', `/namespace/${nsID}/module/${moduleID}/record/report?dimensions=severityLabel&filter=${encodeURIComponent('severity <= 3 AND timestamp >= DATE_SUB(NOW(), INTERVAL 1 HOUR)')}`)
  for (const r of (filtered.set || filtered)) {
    assert(['emerg', 'alert', 'crit', 'err'].includes(r.dimension_0), 'filter severity <= 3 must exclude info/debug, got ' + r.dimension_0)
  }

  const empty = await composeApi('GET', `/namespace/${nsID}/module/${moduleID}/record/report?dimensions=messageTemplate&filter=${encodeURIComponent("message LIKE '%definitely-no-such-event-99999%'")}&limit=10&sort=${encodeURIComponent('count DESC')}`)
  assert((empty.set || empty).length === 0, 'empty filter must return 0 rows without error')

  console.log(`PASS US2: pages ok, ${charts.length} charts, TOP-N returned ${rows.length} rows sorted DESC, filters & empty state ok`)
}

main().catch(e => { console.error(e); process.exit(1) })
