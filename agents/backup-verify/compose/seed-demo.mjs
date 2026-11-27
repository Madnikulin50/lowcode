#!/usr/bin/env node
/**
 * Демо-данные пространства backup-verify (тестовая БД платформы).
 *
 *   COMPOSE_DSN="postgres://...@127.0.0.1:5432/test11?sslmode=disable" node seed-demo.mjs
 *
 * Идемпотентно: если система demo-storage уже есть — выходит.
 * Живые проверки по demo-хранилищу: BV_STORAGE_URI=<storage_uri из записи>
 * (демо-архивы лежат в var/bv-demo/root репозитория).
 */
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { dirname, join } from 'node:path'

import { mintToken, detectBase, apiFactory, createRecord, setOf } from '../../backup/compose/helpers.mjs'

const HERE = dirname(fileURLToPath(import.meta.url))
const applied = JSON.parse(readFileSync(join(HERE, 'applied.json'), 'utf8'))
const { namespaceID: nsID, modules } = applied

const DAYS_AGO = (n, hh = 8) => {
  const d = new Date(Date.now() - n * 24 * 3600 * 1000)
  d.setHours(hh, 5, 0, 0)
  return d.toISOString()
}

async function main () {
  const token = await mintToken()
  const base = await detectBase(token)
  const api = apiFactory(base, token)

  const existing = setOf(await api('GET', `/namespace/${nsID}/module/${modules.systems}/record/?limit=5`))
  if (existing.some(r => (r.values || []).some(v => v.name === 'handle' && v.value === 'demo-storage'))) {
    console.log('demo already seeded (system demo-storage exists), skip')
    return
  }

  // Сценарии (handles → recordID) для ссылок.
  const scenarioRows = setOf(await api('GET', `/namespace/${nsID}/module/${modules.scenarios}/record/?limit=50`))
  const scenario = {}
  for (const r of scenarioRows) {
    const h = (r.values || []).find(v => v.name === 'handle')
    if (h) scenario[h.value] = String(r.recordID || r.ID)
  }

  const cred = await createRecord(api, nsID, modules.credentials, {
    handle: 'demo-token', name: 'Демо-учётка (токен)', type: 'token',
  })

  const sysStorage = await createRecord(api, nsID, modules.systems, {
    handle: 'demo-storage', name: 'Демо-хранилище архивов', type: 'storage',
    access_mode: 'storage', storage_uri: '/home/maxim/work/lowcode/var/bv-demo/root', storage_format: 'auto',
    last_check_status: 'ok', last_check_at: DAYS_AGO(0, 7),
    notes: 'Локальный каталог с tar.gz-копиями: srv-docs.tar.gz (чистая) и mixed-state.tar.gz (проблемная). Живые проверки: BV_STORAGE_URI=<storage_uri>.',
  })
  const sysRubrik = await createRecord(api, nsID, modules.systems, {
    handle: 'rubrik-lab', name: 'Rubrik (лаборатория)', type: 'rubrik',
    access_mode: 'api', url: 'https://rubrik-lab.example',
    last_check_status: 'failed', last_check_at: DAYS_AGO(1, 9), last_check_error: 'Недоступен из демо-контура (нет маршрута)',
    notes: 'Показовая запись внешней системы РК.',
  })

  const objClean = await createRecord(api, nsID, modules.protected_objects, {
    system: String(sysStorage.recordID || sysStorage.ID), external_id: 'srv-docs.tar.gz',
    name: 'Файловый сервер /документы', kind: 'fileset', policy_name: 'nightly-tar',
    last_snapshot_id: 'srv-docs.tar.gz', last_snapshot_at: DAYS_AGO(0, 2),
    check_enabled: '1', check_cron: '0 8 * * *', check_profile: 'quick', check_scenario: scenario['chk-documents'] || '',
    drill_enabled: '1', drill_cron: '0 9 * * 1', drill_scenario: scenario['drl-app-container'] || '', target_rto_sec: '600',
    last_check_at: DAYS_AGO(0, 8), last_check_status: 'clean',
  })
  const objMixed = await createRecord(api, nsID, modules.protected_objects, {
    system: String(sysStorage.recordID || sysStorage.ID), external_id: 'mixed-state.tar.gz',
    name: 'Файловый сервер (подозрительная копия)', kind: 'fileset', policy_name: 'nightly-tar',
    last_snapshot_id: 'mixed-state.tar.gz', last_snapshot_at: DAYS_AGO(1, 2),
    check_enabled: '1', check_cron: '15 8 * * *', check_profile: 'full', check_scenario: scenario['chk-documents'] || '',
    last_check_at: DAYS_AGO(1, 8), last_check_status: 'encrypted',
  })
  const objVM = await createRecord(api, nsID, modules.protected_objects, {
    system: String(sysRubrik.recordID || sysRubrik.ID), external_id: 'vm-100',
    name: 'VM dc01 (Rubrik)', kind: 'vm', policy_name: 'rubrik-nightly',
    last_snapshot_id: 'snap-vm-100', last_snapshot_at: DAYS_AGO(0, 3),
    drill_enabled: '1', drill_cron: '0 10 * * 6', drill_scenario: scenario['drl-vm-vmware'] || '', target_rto_sec: '1800',
    last_check_at: DAYS_AGO(2, 10), last_check_status: 'clean',
  })

  const objCleanID = String(objClean.recordID || objClean.ID)
  const objMixedID = String(objMixed.recordID || objMixed.ID)
  const objVMID = String(objVM.recordID || objVM.ID)

  await createRecord(api, nsID, modules.canaries, {
    object: objCleanID, path: 'canary/flag.txt',
    expected_sha256: 'f7ac06a1098355ee597419bfb34ce9d6221c1d5df6fc817feaa34e5331a6eaf5',
    status: 'ok',
  })

  // История проверок (spread по дням для дашборда).
  const mkCheck = (vals) => createRecord(api, nsID, modules.checks, vals)
  const chk1 = await mkCheck({ object: objCleanID, scenario: scenario['chk-documents'] || '', kind: 'content', access_mode: 'storage', status: 'completed', verdict: 'clean', started_at: DAYS_AGO(1, 8), finished_at: DAYS_AGO(1, 8), duration_sec: '42', triggered_by: 'cron', files_total: '4', files_scanned: '4' })
  const chk2 = await mkCheck({ object: objCleanID, scenario: scenario['chk-documents'] || '', kind: 'content', access_mode: 'storage', status: 'completed', verdict: 'clean', started_at: DAYS_AGO(2, 8), finished_at: DAYS_AGO(2, 8), duration_sec: '39', triggered_by: 'cron', files_total: '4', files_scanned: '4' })
  const chk3 = await mkCheck({ object: objMixedID, scenario: scenario['chk-documents'] || '', kind: 'content', access_mode: 'storage', status: 'completed', verdict: 'encrypted', started_at: DAYS_AGO(1, 8), finished_at: DAYS_AGO(1, 8), duration_sec: '55', triggered_by: 'cron', files_total: '3', files_scanned: '3', files_encrypted: '1', files_corrupt: '1', files_suspicious: '1' })
  const chk4 = await mkCheck({ object: objMixedID, scenario: scenario['chk-documents'] || '', kind: 'content', access_mode: 'storage', status: 'failed', verdict: 'infected', started_at: DAYS_AGO(3, 8), finished_at: DAYS_AGO(3, 8), duration_sec: '61', triggered_by: 'manual', files_total: '3', files_scanned: '3', files_infected: '1', error: 'infected files found' })
  const chk5 = await mkCheck({ object: objCleanID, scenario: scenario['drl-app-container'] || '', kind: 'drill', access_mode: 'storage', status: 'completed', verdict: 'clean', started_at: DAYS_AGO(4, 9), finished_at: DAYS_AGO(4, 9), duration_sec: '128', rto_sec: '96', target_rto_sec: '600', drill_sandbox: 'container', drill_boot_ok: '1', triggered_by: 'manual' })
  const chk6 = await mkCheck({ object: objVMID, scenario: scenario['drl-vm-vmware'] || '', kind: 'drill', access_mode: 'api', status: 'failed', verdict: 'unknown', started_at: DAYS_AGO(2, 10), finished_at: DAYS_AGO(2, 10), duration_sec: '1800', rto_sec: '1800', target_rto_sec: '1800', drill_sandbox: 'qemu', drill_boot_ok: '0', error: 'qemu: marker not seen (KVM недоступен на стенде)', triggered_by: 'cron' })
  const chk7 = await mkCheck({ object: objCleanID, scenario: scenario['chk-documents'] || '', kind: 'canary', access_mode: 'storage', status: 'completed', verdict: 'clean', started_at: DAYS_AGO(0, 7), finished_at: DAYS_AGO(0, 7), duration_sec: '12', triggered_by: 'cron' })

  const rid = (r) => String(r.recordID || r.ID)
  const mkFinding = (vals) => createRecord(api, nsID, modules.findings, vals)
  await mkFinding({ check: rid(chk3), object: objMixedID, severity: 'high', category: 'ransomware', path: 'docs/sealed.docx', detail: 'entropy 8.00 bits/byte for document extension' })
  await mkFinding({ check: rid(chk3), object: objMixedID, severity: 'medium', category: 'corrupt', path: 'docs/broken.pdf', detail: 'missing %PDF signature' })
  await mkFinding({ check: rid(chk3), object: objMixedID, severity: 'low', category: 'suspicious', path: 'docs/broken.pdf', detail: 'magic bytes do not match extension' })
  await mkFinding({ check: rid(chk4), object: objMixedID, severity: 'critical', category: 'virus', path: 'docs/eicar.com', signature: 'Eicar-Test-Signature', detail: 'ClamAV: INFECTED', evidence: 'stream: Eicar-Test-Signature FOUND' })
  await mkFinding({ check: rid(chk6), object: objVMID, severity: 'low', category: 'rto_exceeded', path: 'vm-100', detail: 'RTO 1800s при целевом 1800s — на грани; маркер загрузки не получен' })
  await mkFinding({ check: rid(chk2), object: objCleanID, severity: 'high', category: 'canary_missing', path: 'canary/old-flag.txt', detail: 'метка устарела после ротации', acknowledged: '1' })
  await mkFinding({ check: rid(chk1), object: objCleanID, severity: 'medium', category: 'corrupt', path: 'docs/draft.docx', detail: 'обрыв архива при копировании (устарело)', acknowledged: '1' })

  console.log('demo seeded: 2 systems, 3 objects, 1 canary, 7 checks, 7 findings')
  console.log('demo storage uri: /home/maxim/work/lowcode/var/bv-demo/root')
}

main().catch(err => {
  console.error(err)
  process.exit(1)
})
