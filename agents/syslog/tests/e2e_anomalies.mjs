#!/usr/bin/env node
// E2E anomaly check (quickstart §4.4): burst -> single error_spike finding, idempotent re-scan.
import { execFileSync } from 'node:child_process'
import { apiFactory, makeApis, mintToken, setOf } from '../compose/helpers.mjs'

function assert (cond, msg) {
  if (!cond) throw new Error('ASSERT FAILED: ' + msg)
}

async function waitMinuteRollover () {
  const waitMs = 60000 - (Date.now() % 60000) + 4000
  console.log(`waiting ${Math.round(waitMs / 1000)}s for minute window to close...`)
  await new Promise(r => setTimeout(r, waitMs))
}

async function main () {
  const serverBase = (process.env.API_BASE || 'http://127.0.0.1:28089/api').replace(/\/$/, '')
  const token = await mintToken(serverBase.replace(/\/api$/, ''))
  const { base, composeApi } = makeApis(token)
  const anomalyApi = apiFactory(base, token)
  const ns = setOf(await composeApi('GET', '/namespace/?limit=100')).find(n => n.slug === 'syslog-analysis')
  const mod = setOf(await composeApi('GET', `/namespace/${ns.namespaceID}/module/?handle=syslog_events`))[0]
  const nsID = ns.namespaceID
  const moduleID = mod.moduleID

  // 1. Configure error_spike with minSamples=1 (updating params resets baseline)
  const rules = setOf(await anomalyApi('GET', `/namespace/${nsID}/anomaly/rule/?moduleID=${moduleID}&limit=50`))
  const spikeRule = rules.find(r => r.detector === 'error_spike')
  assert(spikeRule, 'error_spike rule must exist')
  await anomalyApi('POST', `/namespace/${nsID}/anomaly/rule/${spikeRule.ruleID}`, {
    detector: spikeRule.detector,
    threshold: 3,
    enabled: true,
    params: JSON.stringify({ windowSec: 60, minSamples: 1, minCount: 5, minAbsDelta: 10 }),
  })

  // 2. Baseline window: a couple of errors, close window, scan once
  for (let i = 0; i < 2; i++) execFileSync('logger', ['-p', 'user.err', `baseline-quiet-error ${i}`])
  await waitMinuteRollover()
  await anomalyApi('POST', `/namespace/${nsID}/anomaly/scan-window`, { moduleID: String(moduleID) })

  // 3. Burst window: 50 errors with a fresh template
  const marker = `burst-${Date.now()}`
  for (let i = 0; i < 50; i++) {
    execFileSync('logger', ['-p', 'user.err', `${marker} ${i}`])
  }
  await waitMinuteRollover()

  const stats = await anomalyApi('POST', `/namespace/${nsID}/anomaly/scan-window`, { moduleID: String(moduleID) })
  console.log('scan-window stats:', JSON.stringify(stats))

  const findings = setOf(await anomalyApi('GET', `/namespace/${nsID}/anomaly/?moduleID=${moduleID}&limit=100&sort=id DESC`))
  const spikes = findings.filter(f => f.explanation?.kind === 'error_spike' && f.status !== 'resolved')
  assert(spikes.length === 1, `expected exactly 1 active error_spike finding, got ${spikes.length}`)
  assert(Number(spikes[0].explanation.currentValue) >= 50, 'currentValue must be >= 50, got ' + spikes[0].explanation.currentValue)
  assert(spikes[0].explanation.sourceFilter.includes('severity <= 3'), 'sourceFilter must include severity <= 3')
  assert(Array.isArray(spikes[0].explanation.sampleRecordIDs) && spikes[0].explanation.sampleRecordIDs.length > 0, 'sampleRecordIDs required')

  // 4. Repeat scan on the same watermark must not duplicate
  await anomalyApi('POST', `/namespace/${nsID}/anomaly/scan-window`, { moduleID: String(moduleID) })
  const findings2 = setOf(await anomalyApi('GET', `/namespace/${nsID}/anomaly/?moduleID=${moduleID}&limit=100&sort=id DESC`))
  assert(findings2.filter(f => f.explanation?.kind === 'error_spike').length === 1, 'repeat scan must not duplicate finding')

  console.log(`PASS US3: single error_spike finding (current=${spikes[0].explanation.currentValue}, baseline=${spikes[0].explanation.baselineValue}), total findings=${findings.length}, idempotent re-scan ok`)
}

main().catch(e => { console.error(e); process.exit(1) })
