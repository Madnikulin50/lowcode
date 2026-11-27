#!/usr/bin/env node
/**
 * Provision the Backup Verify Compose namespace (/ns/backup-verify).
 *
 *   node apply.mjs
 *   TOKEN=... BV_AGENT_URL=http://localhost:8090/api node apply.mjs
 *
 * Идемпотентно по handle; повторный apply не ломает ручную вёрстку страниц
 * (ensurePage обновляет layout primary целиком — кастомные блоки держите на
 * отдельных страницах).
 */
import { fileURLToPath } from 'node:url'
import { dirname, join } from 'node:path'
import { writeFileSync } from 'node:fs'

import {
  mintToken, detectBase, apiFactory, ensureNamespace, ensureModule, ensurePage,
  ensureRuleChain, createRecord, setOf,
} from '../../backup/compose/helpers.mjs'
import { moduleDefs } from './fields.mjs'
import { buildPages } from './pages.mjs'
import { buildRuleChains } from './chains.mjs'

const HERE = dirname(fileURLToPath(import.meta.url))

const NS_META = {
  subtitle: 'Независимая верификация резервных копий внешних систем',
  description: 'Veeam, Acronis, Rubrik, RuBackup, Tivoli и файловые хранилища: антивирус и детект шифровальщиков внутри копий, корректность документов и дампов БД, киберучения по восстановлению в изолированных песочницах.',
  prompt: 'Это пространство верификации резервных копий (Backup Verify). Модули: systems (подключения к системам РК), credentials (секреты — kind Secret/vault), protected_objects (объекты защиты), scenarios (сценарии проверок и учений), canaries (контрольные метки), checks (запуски проверок/учений), findings (находки), agents. Проверки идут через rule chains на backup-verify-агент; записи checks создают цепочки (А5), агент read-only.',
}

// Типовой каталог сценариев фазы 1 (зеркало DefaultScenarios агента, ТЗ §3.5).
const SCENARIO_SEED = [
  { handle: 'chk-documents', name: 'CHK-1 Документы файлового сервера', kind: 'check', applies_to: 'fileset,share,storage', params_json: '{"profile":"quick"}', success_criteria: 'verdict clean; канарейки ok', enabled: '1' },
  { handle: 'chk-pg-dump', name: 'CHK-2 PostgreSQL дамп', kind: 'drill', applies_to: 'database:postgres', params_json: '{"image":"postgres:16-alpine"}', success_criteria: 'pg_restore --list непуст', enabled: '1' },
  { handle: 'chk-mysql-dump', name: 'CHK-3 MySQL дамп', kind: 'drill', applies_to: 'database:mysql', params_json: '{"image":"mysql:8"}', success_criteria: 'replay ok, таблиц > 0', enabled: '1' },
  { handle: 'chk-system-files', name: 'CHK-6 Системные файлы Linux-хоста', kind: 'check', applies_to: 'host', params_json: '{"profile":"full"}', success_criteria: 'критичные пути на месте', enabled: '1' },
  { handle: 'drl-app-container', name: 'DRL-1 Приложение из файловой копии', kind: 'drill', applies_to: 'fileset,application', params_json: '{"image":"alpine:3","cmd":"test -d /d"}', success_criteria: 'healthcheck ok, RTO ≤ целевого', enabled: '1' },
  { handle: 'drl-db-replay', name: 'DRL-2 DB replay + контрольный запрос', kind: 'drill', applies_to: 'database', params_json: '{"image":"postgres:16-alpine"}', success_criteria: 'контрольный запрос ок', enabled: '1' },
]

async function seedScenarios (api, nsID, modules) {
  const existing = setOf(await api('GET', `/namespace/${nsID}/module/${modules.scenarios}/record/?limit=1`))
  if (existing.length) {
    console.log('scenarios already seeded, skip')
    return
  }
  for (const s of SCENARIO_SEED) {
    await createRecord(api, nsID, modules.scenarios, s)
  }
  console.log(`seeded ${SCENARIO_SEED.length} scenarios`)
}

async function main () {
  const token = await mintToken()
  const base = await detectBase(token)
  const api = apiFactory(base, token)
  const agentUrl = (process.env.BV_AGENT_URL || 'http://localhost:8090/api').replace(/\/$/, '')

  console.log('API', base)

  const nsID = await ensureNamespace(api, { name: 'Backup Verify', slug: 'backup-verify', meta: NS_META })

  const modules = {}
  for (const def of moduleDefs) {
    modules[def.handle] = await ensureModule(api, nsID, {
      name: def.name,
      handle: def.handle,
      fields: def.fields(modules),
      config: {},
    })
  }

  const pageIDs = {}
  for (const page of buildPages({ modules })) {
    pageIDs[page.handle] = await ensurePage(api, nsID, page)
  }

  for (const chain of buildRuleChains({ nsID, modules, agentUrl })) {
    await ensureRuleChain(api, chain)
  }

  try {
    await seedScenarios(api, nsID, modules)
  } catch (e) {
    console.warn('scenario seed skipped:', e.message)
  }

  const summary = {
    namespaceID: String(nsID),
    slug: 'backup-verify',
    api: base,
    modules: Object.fromEntries(Object.entries(modules).map(([k, v]) => [k, String(v)])),
    urls: {
      namespace: '/ns/backup-verify',
      dashboard: '/ns/backup-verify/pages',
    },
    agent: {
      flags: `--api=${base.replace(/\/compose$/, '').replace(/\/api$/, '')}`,
      listen: ':8090',
    },
  }
  writeFileSync(join(HERE, 'applied.json'), JSON.stringify(summary, null, 2))
  console.log('\nBackup Verify ready')
  console.log(JSON.stringify(summary, null, 2))
}

main().catch(err => {
  console.error(err)
  process.exit(1)
})
