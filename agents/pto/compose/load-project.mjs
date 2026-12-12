#!/usr/bin/env node
// Загрузка комплектов документов в ПТО-агент (test13):
//   1. запись pto_kit в compose (namespace pto);
//   2. оригиналы файлов → агент (MinIO, kits/{kitId}/originals/...);
//   3. манифест → POST /kits/{kitId}/processing (inzh.jobs + manifests в MinIO);
//   4. запись pto_kit обновляется (manifest, status=processing, started_at).
//
// Запуск:  node load-project.mjs [каталог-с-файлами]
// Env:     COMPOSE_API (default http://127.0.0.1:28088/api/compose),
//          PTO_AGENT  (default http://127.0.0.1:8101),
//          COMPOSE_DSN, AUTH_JWT_SECRET (иначе читается из docker-conf/test13/.env).
import { existsSync, readFileSync, readdirSync } from 'node:fs'
import { execFileSync } from 'node:child_process'
import { createHash, createHmac } from 'node:crypto'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { apiFactory, setOf } from './helpers.mjs'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const REPO = path.resolve(HERE, '..', '..', '..')

const COMPOSE_API = (process.env.COMPOSE_API || 'http://127.0.0.1:28088/api/compose').replace(/\/$/, '')
const AGENT = (process.env.PTO_AGENT || 'http://127.0.0.1:8101').replace(/\/$/, '')
const DSN = process.env.COMPOSE_DSN || 'postgres://postgres:Zse45rdx@127.0.0.1:5432/test13?sslmode=disable'
const NS_ID = process.env.PTO_NS_ID || '524042499974168577'
const MODULE_KIT = process.env.PTO_MODULE_KIT || '524042499974758401'
const OWNER_ID = process.env.PTO_OWNER_ID || '523803913431351297' // madnikulin50@gmail.com
const FILES_DIR = process.argv[2] || '/home/maxim/Загрузки/projects'
const JOB_SUFFIX = process.env.PTO_JOB_SUFFIX || '20261128-03'
const ONLY = process.env.PTO_ONLY || ''

// Комплекты этой загрузки: один объект = один комплект.
// xlsx не идёт в manifest.files (pilot_format_not_supported), но сохраняется
// в MinIO originals — воркер использует его как эталон для сверки ВОР.
const KITS = process.env.PTO_KITS_JSON
  ? JSON.parse(readFileSync(process.env.PTO_KITS_JSON, 'utf8'))
  : [
      {
        kitId: 'zhukovskogo-8s3',
        title: 'Жуковского 8с3 — ПД',
        discipline: 'ОКН',
        files: [
          'ПР_19-08)2026 ПД_Жуковского 8с3 (1)(1).pdf',
        ],
        comparisonFiles: [
          'ЛСР_1_+_ВОР_+_картограммы_ред_9_—_Жуковского_8с3_2_1.xlsx',
        ],
      },
      {
        kitId: 'rektorsky-domik-tverskaya-5a',
        title: 'Ректорский домик, Тверская 5А — КП',
        discipline: 'ОКН',
        files: ['КП_Ректорский_домик»_г_Москва_ул_Тверская_д_5А.pdf'],
      },
    ]

// --- каноническая форма (python json.dumps sort_keys, ensure_ascii=False) ---
function canon (v) {
  if (v === null || typeof v === 'boolean' || typeof v === 'number') return JSON.stringify(v)
  if (typeof v === 'string') return JSON.stringify(v)
  if (Array.isArray(v)) return '[' + v.map(canon).join(',') + ']'
  const keys = Object.keys(v).sort()
  return '{' + keys.map(k => JSON.stringify(k) + ':' + canon(v[k])).join(',') + '}'
}
const canonSha256 = v => createHash('sha256').update(canon(v), 'utf8').digest('hex')

// --- JWT для compose API (та же схема, что mint-test13.mjs) ---
function jwtSecret () {
  if (process.env.AUTH_JWT_SECRET) return process.env.AUTH_JWT_SECRET
  const envFile = path.join(REPO, 'docker-conf', 'test13', '.env')
  const line = readFileSync(envFile, 'utf8').split('\n').find(l => l.startsWith('AUTH_JWT_SECRET='))
  if (!line) throw new Error('AUTH_JWT_SECRET not found in env or ' + envFile)
  return line.slice('AUTH_JWT_SECRET='.length).trim()
}

function mintToken () {
  if (process.env.TOKEN) return process.env.TOKEN.trim()
  const secret = jwtSecret()
  const row = execFileSync('psql', [DSN, '-tA', '-c',
    "SELECT access || E'\\t' || rel_user || E'\\t' || COALESCE(rel_client::text,'0') FROM auth_oa2tokens WHERE expires_at > now() AND access <> '' ORDER BY created_at DESC LIMIT 1",
  ], { encoding: 'utf8' }).trim()
  const [jti, userID, clientID] = row.split('\t')
  const roles = execFileSync('psql', [DSN, '-tA', '-c',
    "SELECT string_agg(id::text, ',') FROM roles WHERE handle IN ('authenticated','super-admin') AND deleted_at IS NULL",
  ], { encoding: 'utf8' }).trim()
  const now = Math.floor(Date.now() / 1000)
  const payload = { jti, sub: String(userID), exp: now + 24 * 3600, iat: now, iss: 'cortezaproject.org', clientID: String(clientID || '0'), scope: 'profile api', roles: roles.split(',') }
  const b64 = o => Buffer.from(JSON.stringify(o)).toString('base64url')
  const data = b64({ alg: 'HS512', typ: 'JWT' }) + '.' + b64(payload)
  return data + '.' + createHmac('sha512', secret).update(data).digest('base64url')
}

// --- агент ---
// Имена файлов в выгрузках встречаются в NFD (и + combining breve) — матчим по NFC.
function resolveFile (dir, name) {
  const exact = path.join(dir, name)
  if (existsSync(exact)) return exact
  const want = name.normalize('NFC')
  const hit = readdirSync(dir).find(e => e.normalize('NFC') === want)
  if (!hit) throw new Error(`file not found in ${dir}: ${name}`)
  return path.join(dir, hit)
}

async function uploadFile (kitId, filePath) {
  const buf = readFileSync(filePath)
  const name = path.basename(filePath)
  const form = new FormData()
  form.append('file', new Blob([buf]), name)
  const res = await fetch(`${AGENT}/kits/${encodeURIComponent(kitId)}/files`, {
    method: 'POST',
    body: form,
    signal: AbortSignal.timeout(10 * 60 * 1000),
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error(`upload ${name} → ${res.status}: ${JSON.stringify(data)}`)
  console.log(`  uploaded ${name} (${data.size} b, sha256 ${String(data.sha256).slice(0, 12)}…)`)
  return data
}

async function postManifest (kitId, manifest) {
  const res = await fetch(`${AGENT}/kits/${encodeURIComponent(kitId)}/processing`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
    body: JSON.stringify({ manifest }),
    signal: AbortSignal.timeout(60000),
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error(`processing ${kitId} → ${res.status}: ${JSON.stringify(data)}`)
  return data
}

// --- манифест (пины — как threeManifest в internal/three/execution_test.go) ---
function buildManifest (kit, jobId, files) {
  const contract = JSON.parse(readFileSync(path.join(HERE, '..', 'assets', 'config', 'three-agent-contract.json'), 'utf8'))
  const bundle = JSON.parse(readFileSync(path.join(HERE, '..', 'assets', 'calculation_templates', 'INZH-FORMULAS-2026.10-27.1.json'), 'utf8'))
  return {
    version: 1,
    jobId,
    cabinetProtocol: 'INZH-THREE-AGENT-CABINET-2026.10-29.1',
    kit: { id: kit.kitId, discipline: kit.discipline, title: kit.title, projectId: kit.kitId },
    files: files.map((f, i) => ({ id: 'f' + (i + 1), path: f.path, size: f.size, sha256: f.sha256 })),
    methodology: {
      status: 'Для согласования',
      ruleSet: {
        version: contract.methodologyVersion,
        bundleSha256: contract.methodologySha256,
        ruleIds: contract.engineeringRules.map(r => r.id),
      },
    },
    threeAgentPolicy: { version: contract.version, contractSha256: canonSha256(contract), mode: 'quantities_only' },
    pageReadingPolicy: { version: 'INZH-PAGE-READING-2026.10-29.2', mode: 'source_bound_numbers' },
    batchProcessing: { version: 'INZH-PAGE-BATCHES-2026.12-05.1', pagesPerPart: 5, maxPages: 500, mode: 'semantic' },
    formulaInputsPolicy: { version: 'INZH-VERIFIED-FORMULA-INPUTS-2026.10-27.1', enabled: true },
    quantityOnlyPolicy: {
      version: 'INZH-QUANTITY-ONLY-2026.10-28.1', enabled: true, mode: 'quantities_only',
      prices: false, laborHours: false, technicalNorms: true, consumptionNorms: true,
    },
    calculationTemplates: { id: bundle.id, version: bundle.version, bundleSha256: bundle.bundleSha256, mode: bundle.mode },
    clarifications: [],
  }
}

// --- compose: запись pto_kit ---
function recordValue (rec, name) {
  const vals = rec.values || []
  if (Array.isArray(vals)) {
    const hit = vals.find(v => v.name === name)
    return hit ? hit.value : undefined
  }
  return vals[name]
}

async function ensureKitRecord (api, kit) {
  const list = setOf(await api('GET', `/namespace/${NS_ID}/module/${MODULE_KIT}/record/?limit=250`))
  const existing = list.find(r => recordValue(r, 'kit_id') === kit.kitId)
  if (existing) {
    console.log('  pto_kit record exists', existing.recordID)
    return existing.recordID
  }
  const rec = await api('POST', `/namespace/${NS_ID}/module/${MODULE_KIT}/record/`, {
    values: [
      { name: 'title', value: kit.title },
      { name: 'discipline', value: kit.discipline },
      { name: 'status', value: 'draft' },
      { name: 'kit_id', value: kit.kitId },
      { name: 'owner', value: OWNER_ID },
    ],
  })
  console.log('  pto_kit record created', rec.recordID)
  return rec.recordID
}

async function updateKitRecord (api, recordID, values) {
  // REST update валидирует required-поля по переданным values — шлём полный набор.
  const rec = await api('GET', `/namespace/${NS_ID}/module/${MODULE_KIT}/record/${recordID}`)
  const merged = new Map()
  for (const v of (Array.isArray(rec.values) ? rec.values : [])) merged.set(v.name, v.value)
  for (const [name, value] of Object.entries(values)) merged.set(name, String(value))
  await api('POST', `/namespace/${NS_ID}/module/${MODULE_KIT}/record/${recordID}`, {
    values: [...merged.entries()].map(([name, value]) => ({ name, value })),
  })
}

async function main () {
  const token = mintToken()
  const api = apiFactory(COMPOSE_API, token)
  console.log('compose:', COMPOSE_API, ' agent:', AGENT, ' dir:', FILES_DIR)

  for (const kit of KITS) {
    if (ONLY && kit.kitId !== ONLY) continue
    console.log(`\n=== ${kit.kitId} — ${kit.title}`)
    const recordID = await ensureKitRecord(api, kit)

    const uploaded = []
    for (const name of kit.files) {
      uploaded.push(await uploadFile(kit.kitId, resolveFile(FILES_DIR, name)))
    }
    for (const name of kit.comparisonFiles || []) {
      await uploadFile(kit.kitId, resolveFile(FILES_DIR, name))
    }

    const jobId = `${kit.kitId}-${JOB_SUFFIX}`
    const manifest = buildManifest(kit, jobId, uploaded)
    const res = await postManifest(kit.kitId, manifest)
    console.log(`  manifest ${res.manifestHash.slice(0, 12)}… queued=${res.queued} jobId=${res.jobId}`)

    await updateKitRecord(api, recordID, {
      manifest: JSON.stringify(manifest),
      status: 'processing',
      started_at: new Date().toISOString().replace(/\.\d{3}Z$/, 'Z'),
    })
    console.log('  pto_kit updated (status=processing)')
  }
  console.log('\nDone.')
}

main().catch(e => { console.error(e.message || e); process.exit(1) })
