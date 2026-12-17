import { execFileSync } from 'node:child_process'

export function setOf (res) {
  if (!res) return []
  if (Array.isArray(res)) return res
  return res.set || []
}

export function field (name, kind, label, extra = {}) {
  const { config, options, ...rest } = extra
  return {
    name,
    kind,
    label: label || name,
    options: { multi: false, ...options },
    config: {
      dal: { encodingStrategy: { plain: { ident: name } } },
      ...(config || {}),
    },
    ...rest,
  }
}

export function block (kind, options = {}, extra = {}) {
  return {
    kind,
    title: extra.title || '',
    description: extra.description || '',
    style: { border: { enabled: true }, ...extra.style },
    meta: { visibility: { expression: '', roles: [] } },
    options,
    xywh: extra.xywh || [0, 0, 12, 10],
  }
}

export function recordList (moduleID, options = {}, extra = {}) {
  const fields = (options.fields || []).map(f => (typeof f === 'string' ? { name: f } : f))
  return block('RecordList', {
    prefilter: '',
    presort: 'timestamp DESC',
    perPage: 50,
    refreshRate: 5,
    showRefresh: true,
    hideConfigureFieldsButton: false,
    ...options,
    moduleID: String(moduleID),
    fields,
  }, extra)
}

export function metricBlock (metrics = [], extra = {}) {
  return block('Metric', {
    metrics,
    refreshRate: 5,
    showRefresh: true,
    ...extra.options,
  }, extra)
}

export function withBlockIDs (blocks = []) {
  return blocks.map((b, i) => ({ ...b, blockID: String(b.blockID || i + 1) }))
}

export function layoutBlocks (pageBlocks = []) {
  return pageBlocks.map((b, i) => ({
    blockID: String(b.blockID || i + 1),
    xywh: b.xywh || [0, i * 10, 12, 10],
  }))
}

export function snowflakeJSON (obj) {
  return JSON.stringify(obj).replace(
    /"(namespaceID|moduleID)":"(\d{15,})"/g,
    '"$1":$2',
  )
}

function psql (dsn, sql) {
  const hostDsn = String(dsn || '').replace('host.docker.internal', '127.0.0.1')
  try {
    return execFileSync('psql', [hostDsn, '-At', '-c', sql], { encoding: 'utf8', timeout: 10000 }).trim()
  } catch {
    return ''
  }
}

export async function mintToken (authBase) {
  if (process.env.TOKEN) return process.env.TOKEN.trim()
  const base = authBase.replace(/\/$/, '')
  if (process.env.AGENT_SHARED_SECRET) {
    for (const p of ['/agents/enroll', '/api/agents/enroll']) {
      const res = await fetch(base + p, {
        method: 'POST',
        headers: { 'X-Agent-Secret': process.env.AGENT_SHARED_SECRET, Accept: 'application/json' },
        signal: AbortSignal.timeout(10000),
      }).catch(() => null)
      if (res?.ok) {
        const json = await res.json().catch(() => ({}))
        const tok = json.access_token || json.token || json.response?.token
        if (tok) return tok
      }
    }
  }
  const dsn = process.env.COMPOSE_DSN || process.env.DB_DSN
  if (!dsn) throw new Error('Set TOKEN (JWT admin test14) or COMPOSE_DSN/DB_DSN with a live session')
  const refresh = psql(dsn, "SELECT refresh FROM auth_oa2tokens WHERE expires_at > now() AND refresh <> '' ORDER BY created_at DESC LIMIT 1")
  if (!refresh) throw new Error('No live refresh token in auth_oa2tokens; log in to test14 UI once or set TOKEN')
  const res = await fetch(authBase.replace(/\/$/, '') + '/auth/oauth2/default-client', {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded', Accept: 'application/json' },
    body: new URLSearchParams({ refresh_token: refresh }),
    signal: AbortSignal.timeout(15000),
  })
  const json = await res.json().catch(() => ({}))
  if (!json.access_token) throw new Error('Refresh exchange failed: ' + JSON.stringify(json))
  return json.access_token
}

export function apiFactory (base, token) {
  return async function api (method, path, body, stringify = JSON.stringify) {
    const res = await fetch(base + path, {
      method,
      headers: {
        Authorization: 'Bearer ' + token,
        Accept: 'application/json',
        'Content-Type': 'application/json',
      },
      body: body !== undefined ? stringify(body) : undefined,
      signal: AbortSignal.timeout(60000),
    })
    const text = await res.text()
    let data
    try { data = JSON.parse(text) } catch { data = { raw: text } }
    if (!res.ok || data.error) {
      const err = data.error?.message || data.error || text.slice(0, 500)
      throw new Error(`${method} ${path} → ${res.status}: ${typeof err === 'string' ? err : JSON.stringify(err)}`)
    }
    return data.response !== undefined ? data.response : data
  }
}

export function makeApis (token) {
  const base = (process.env.API_BASE || `http://127.0.0.1:${process.env.HTTP_PORT || 28089}/api`).replace(/\/$/, '')
  return {
    base,
    systemApi: apiFactory(base + '/system', token),
    composeApi: apiFactory(base + '/compose', token),
  }
}

function stripDsnPassword (dsn = '') {
  return String(dsn).replace(/(\/\/[^:/@]+:)[^@]*(@)/, '$1***$2')
}

export async function ensureDalConnection (systemApi, def) {
  const list = setOf(await systemApi('GET', `/dal/connections/?handle=${encodeURIComponent(def.handle)}&limit=20`))
  const existing = list.find(c => c.handle === def.handle && !c.deletedAt)
  let conn
  if (!existing) {
    conn = await systemApi('POST', '/dal/connections/', def)
    console.log('created DAL connection', def.handle, conn.connectionID)
  } else {
    const current = await systemApi('GET', `/dal/connections/${existing.connectionID}`)
    const unchanged = !(current.issues || []).length &&
      current.config?.dal?.modelIdent === def.config?.dal?.modelIdent &&
      stripDsnPassword(current.config?.dal?.params?.dsn) === stripDsnPassword(def.config?.dal?.params?.dsn) &&
      process.env.FORCE_DAL_UPDATE !== '1'
    if (unchanged) {
      conn = current
      console.log('DAL connection', def.handle, 'unchanged', conn.connectionID)
    } else {
      conn = await systemApi('PUT', `/dal/connections/${existing.connectionID}`, {
        ...def,
        updatedAt: current.updatedAt,
      })
      console.log('updated DAL connection', def.handle, conn.connectionID)
    }
  }
  const check = await systemApi('GET', `/dal/connections/${conn.connectionID}`)
  if (Array.isArray(check.issues) && check.issues.length > 0) {
    throw new Error(`DAL connection ${def.handle} has issues: ${JSON.stringify(check.issues)}`)
  }
  return conn.connectionID
}

export async function ensureNamespace (api, { name, slug, meta = {} }) {
  const list = setOf(await api('GET', '/namespace/?limit=200'))
  const existing = list.find(n => !n.deletedAt && n.slug === slug)
  if (existing) {
    if (!existing.enabled) {
      await api('POST', `/namespace/${existing.namespaceID}`, {
        name, slug, enabled: true, meta: { ...(existing.meta || {}), ...meta }, updatedAt: existing.updatedAt,
      })
    }
    console.log('namespace', slug, 'exists', existing.namespaceID)
    return existing.namespaceID
  }
  const ns = await api('POST', '/namespace/', { name, slug, enabled: true, meta })
  console.log('created namespace', slug, ns.namespaceID)
  return ns.namespaceID
}

function mergeFields (existing, desired) {
  const byName = new Map((existing || []).map(f => [f.name, f]))
  return desired.map(f => {
    const old = byName.get(f.name)
    if (!old) return f
    return {
      ...old,
      ...f,
      fieldID: old.fieldID,
      options: { ...(old.options || {}), ...(f.options || {}) },
      config: {
        ...(old.config || {}),
        ...(f.config || {}),
        dal: { ...(old.config?.dal || {}), ...(f.config?.dal || {}) },
      },
    }
  })
}

export async function ensureModule (api, nsID, { name, handle, fields, config }) {
  const list = setOf(await api('GET', `/namespace/${nsID}/module/?handle=${encodeURIComponent(handle)}&limit=50`))
  const existing = list.find(m => m.handle === handle && !m.deletedAt)
  if (!existing) {
    const created = await api('POST', `/namespace/${nsID}/module/`, { name, handle, fields, meta: {}, config })
    console.log('created module', handle, created.moduleID)
    return created.moduleID
  }
  const full = await api('GET', `/namespace/${nsID}/module/${existing.moduleID}`)
  await api('POST', `/namespace/${nsID}/module/${existing.moduleID}`, {
    name,
    handle,
    fields: mergeFields(full.fields, fields),
    meta: full.meta || {},
    config: {
      ...(full.config || {}),
      ...config,
      dal: { ...(full.config?.dal || {}), ...(config?.dal || {}) },
    },
    updatedAt: full.updatedAt,
  })
  console.log('updated module', handle, existing.moduleID)
  return existing.moduleID
}

export async function ensureChart (api, nsID, def) {
  const list = setOf(await api('GET', `/namespace/${nsID}/chart/?handle=${encodeURIComponent(def.handle)}&limit=50`))
  const existing = list.find(c => c.handle === def.handle && !c.deletedAt)
  if (!existing) {
    const created = await api('POST', `/namespace/${nsID}/chart/`, def)
    console.log('created chart', def.handle, created.chartID)
    return created.chartID
  }
  await api('POST', `/namespace/${nsID}/chart/${existing.chartID}`, { ...def, updatedAt: existing.updatedAt })
  console.log('updated chart', def.handle, existing.chartID)
  return existing.chartID
}

export async function ensurePage (api, nsID, def) {
  const list = setOf(await api('GET', `/namespace/${nsID}/page/?handle=${encodeURIComponent(def.handle)}&limit=200`))
  const existing = list.find(p => p.handle === def.handle && !p.deletedAt)
  const pageDef = { ...def, blocks: withBlockIDs(def.blocks) }
  let page
  if (!existing) {
    page = await api('POST', `/namespace/${nsID}/page/`, pageDef)
    console.log('created page', def.handle, page.pageID)
  } else {
    page = await api('POST', `/namespace/${nsID}/page/${existing.pageID}`, { ...pageDef, updatedAt: existing.updatedAt })
    console.log('updated page', def.handle, existing.pageID)
  }
  const layouts = setOf(await api('GET', `/namespace/${nsID}/page/${page.pageID}/layout/?limit=20`))
  const primary = layouts.find(l => l.handle === 'primary' && !l.deletedAt)
  const layoutBody = {
    handle: 'primary',
    meta: { title: def.title },
    blocks: layoutBlocks(pageDef.blocks),
    config: {
      visibility: { expression: '', roles: [] },
      buttons: {
        new: { enabled: true }, edit: { enabled: true }, submit: { enabled: true },
        delete: { enabled: true }, clone: { enabled: true }, back: { enabled: true },
      },
      actions: [],
      useTitle: !!def.moduleID && String(def.moduleID) !== '0',
    },
  }
  if (!primary) {
    await api('POST', `/namespace/${nsID}/page/${page.pageID}/layout/`, layoutBody)
  } else {
    await api('POST', `/namespace/${nsID}/page/${page.pageID}/layout/${primary.pageLayoutID}`, { ...layoutBody, updatedAt: primary.updatedAt })
  }
  return page.pageID
}
