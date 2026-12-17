<template>
  <div class="card shadow-sm">
    <div class="card-header border-bottom d-flex align-items-center justify-content-between flex-wrap gap-2">
      <div>
        <h4 class="ae-section-title mb-0">{{ t('pool.title') }}</h4>
        <div v-if="status" class="text-muted small mt-1">
          {{ t('pool.summary', {
            healthy: status.healthyServers,
            enabled: status.enabledServers,
            inFlight: status.totalInFlight,
            calls: status.totals?.calls || 0,
            errors: status.totals?.errors || 0,
            failovers: status.totals?.failovers || 0,
          }) }}
        </div>
      </div>
      <div class="d-flex gap-2">
        <button type="button" class="btn btn-outline-secondary btn-sm" :disabled="loading" @click="refreshAll">
          <span v-if="loading" class="spinner-border spinner-border-sm me-1" />
          {{ t('pool.refresh') }}
        </button>
        <button type="button" class="btn btn-primary btn-sm" :disabled="!canManage" @click="openCreate">
          {{ t('pool.add') }}
        </button>
      </div>
    </div>

    <div class="card-body">
      <div v-if="error" class="alert alert-danger py-2">{{ error }}</div>
      <div v-if="notice" class="alert alert-success py-2">{{ notice }}</div>

      <div v-if="!servers.length && !loading" class="text-muted mb-3">
        {{ t('pool.empty') }}
      </div>

      <div v-if="servers.length" class="table-responsive mb-4">
        <table class="table table-sm align-middle">
          <thead>
            <tr>
              <th>{{ t('pool.columns.status') }}</th>
              <th>{{ t('pool.columns.server') }}</th>
              <th>{{ t('pool.columns.backend') }}</th>
              <th>{{ t('pool.columns.priority') }}</th>
              <th>{{ t('pool.columns.load') }}</th>
              <th>{{ t('pool.columns.models') }}</th>
              <th class="text-end">{{ t('pool.columns.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="srv in servers" :key="srv.id">
              <td>
                <span class="badge" :class="healthBadge(srv)">{{ t(`pool.health.${srv.health || 'unknown'}`) }}</span>
                <div v-if="srv.lastError" class="text-danger small mt-1" :title="srv.lastError">
                  {{ truncate(srv.lastError, 60) }}
                </div>
              </td>
              <td>
                <div class="fw-semibold">{{ srv.name }}</div>
                <div class="text-muted small"><code>{{ srv.handle }}</code> · {{ srv.url }}</div>
              </td>
              <td><span class="badge bg-light text-dark border">{{ srv.backend }}</span></td>
              <td>{{ srv.priority }}</td>
              <td>
                <span :class="{ 'fw-bold text-primary': liveInFlight(srv.id) > 0 }">
                  {{ liveInFlight(srv.id) }}{{ srv.maxInFlight ? ` / ${srv.maxInFlight}` : '' }}
                </span>
                <div class="text-muted small">
                  {{ t('pool.callsErrors', { calls: liveCalls(srv.id), errors: liveErrors(srv.id) }) }}
                </div>
              </td>
              <td>
                <div class="d-flex flex-wrap gap-1">
                  <button
                    v-for="m in srv.models"
                    :key="m.id"
                    type="button"
                    class="btn btn-sm btn-outline-secondary py-0 px-1"
                    :class="{ 'opacity-50': !m.enabled }"
                    :disabled="!canManage"
                    :title="t('pool.modelEditHint')"
                    @click="openModel(m, srv)"
                  >
                    {{ m.name }}
                    <span v-if="m.contextWindow" class="text-muted">({{ formatK(m.contextWindow) }})</span>
                    <span v-if="m.structured" class="badge bg-info text-dark ms-1">S</span>
                    <span v-if="m.tools" class="badge bg-secondary ms-1">T</span>
                    <span v-if="m.vision" class="badge bg-secondary ms-1">V</span>
                  </button>
                  <span v-if="!srv.models?.length" class="text-muted small">{{ t('pool.noModels') }}</span>
                  <button
                    type="button"
                    class="btn btn-sm btn-outline-secondary py-0 px-1"
                    :disabled="!canManage"
                    :title="t('pool.addModelHint')"
                    @click="addModelPrompt(srv)"
                  >+</button>
                </div>
              </td>
              <td class="text-end text-nowrap">
                <button type="button" class="btn btn-outline-secondary btn-sm" :disabled="busyId === srv.id" @click="testServer(srv)">
                  {{ t('pool.test') }}
                </button>
                <button type="button" class="btn btn-outline-primary btn-sm" :disabled="!canManage || busyId === srv.id" @click="openEdit(srv)">
                  {{ t('pool.edit') }}
                </button>
                <button type="button" class="btn btn-outline-danger btn-sm" :disabled="!canManage || busyId === srv.id" @click="removeServer(srv)">
                  {{ t('pool.remove') }}
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <div v-if="events.length">
        <h6 class="mb-2">{{ t('pool.events.title') }}</h6>
        <div class="table-responsive" style="max-height: 240px; overflow-y: auto;">
          <table class="table table-sm small mb-0">
            <thead>
              <tr>
                <th>{{ t('pool.events.time') }}</th>
                <th>{{ t('pool.events.model') }}</th>
                <th>{{ t('pool.events.server') }}</th>
                <th>{{ t('pool.events.attempt') }}</th>
                <th>{{ t('pool.events.outcome') }}</th>
                <th>{{ t('pool.events.duration') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(ev, idx) in events" :key="idx">
                <td class="text-nowrap">{{ formatTime(ev.timestamp) }}</td>
                <td>
                  {{ ev.modelRequested }}
                  <template v-if="ev.fallback"> → <strong>{{ ev.modelUsed }}</strong></template>
                </td>
                <td><code>{{ ev.serverHandle }}</code></td>
                <td>{{ ev.attempt }}</td>
                <td>
                  <span class="badge" :class="ev.outcome === 'ok' ? 'bg-success' : 'bg-danger'">
                    {{ ev.outcome === 'ok' ? t('pool.events.ok') : (ev.error || 'failed') }}
                  </span>
                </td>
                <td>{{ ev.durationMs }} ms</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>

    <!-- Server modal -->
    <div ref="serverModalEl" class="modal fade" tabindex="-1" aria-hidden="true">
      <div class="modal-dialog modal-lg">
        <div class="modal-content">
          <div class="modal-header">
            <h5 class="modal-title">{{ form.id ? t('pool.modal.editTitle') : t('pool.modal.createTitle') }}</h5>
            <button type="button" class="btn-close" data-bs-dismiss="modal" :aria-label="t('pool.cancel')" />
          </div>
          <div class="modal-body">
            <div v-if="modalError" class="alert alert-danger py-2">{{ modalError }}</div>
            <div v-if="probeResult" class="alert py-2" :class="probeResult.ok ? 'alert-success' : 'alert-warning'">
              <template v-if="probeResult.ok">
                {{ t('pool.probeOk', { count: probeResult.modelsFound, ms: probeResult.latencyMs }) }}
                <span v-if="probeResult.modelsAdded?.length"> (+{{ probeResult.modelsAdded.join(', ') }})</span>
              </template>
              <template v-else>{{ t('pool.probeFail', { error: probeResult.error }) }}</template>
            </div>

            <div class="row g-3">
              <div class="col-md-6">
                <label class="form-label">{{ t('pool.form.handle') }}</label>
                <input v-model="form.handle" class="form-control" :disabled="!!form.id" placeholder="gpu-01">
              </div>
              <div class="col-md-6">
                <label class="form-label">{{ t('pool.form.name') }}</label>
                <input v-model="form.name" class="form-control" placeholder="GPU server 01">
              </div>
              <div class="col-md-6">
                <label class="form-label">{{ t('pool.form.backend') }}</label>
                <select v-model="form.backend" class="form-select">
                  <option value="ollama">Ollama</option>
                  <option value="openai">OpenAI-compatible (vLLM, LM Studio)</option>
                </select>
              </div>
              <div class="col-md-6">
                <label class="form-label">{{ t('pool.form.url') }}</label>
                <input v-model="form.url" class="form-control" :placeholder="form.backend === 'openai' ? 'http://127.0.0.1:8000/v1' : 'http://127.0.0.1:11434'">
              </div>
              <div class="col-12">
                <label class="form-label">{{ t('pool.form.secret') }}</label>
                <input v-model="form.secret" type="password" class="form-control" :placeholder="form.secretSet ? '••••••••' : t('pool.form.secretOptional')">
                <div v-if="form.id && form.secretSet" class="form-check mt-1">
                  <input id="llm-clear-secret" v-model="form.clearSecret" class="form-check-input" type="checkbox">
                  <label class="form-check-label" for="llm-clear-secret">{{ t('pool.form.clearSecret') }}</label>
                </div>
              </div>
              <div class="col-md-3">
                <label class="form-label">{{ t('pool.form.priority') }}</label>
                <input v-model.number="form.priority" type="number" min="0" class="form-control">
              </div>
              <div class="col-md-3">
                <label class="form-label">{{ t('pool.form.maxInFlight') }}</label>
                <input v-model.number="form.maxInFlight" type="number" min="0" class="form-control">
              </div>
              <div class="col-md-3">
                <label class="form-label">{{ t('pool.form.maxPromptBytes') }}</label>
                <input v-model.number="form.maxPromptBytes" type="number" min="0" class="form-control">
              </div>
              <div class="col-md-3">
                <label class="form-label">{{ t('pool.form.numCtx') }}</label>
                <input v-model.number="form.numCtx" type="number" min="0" class="form-control">
              </div>
              <div class="col-12">
                <div class="form-check form-switch">
                  <input id="llm-server-enabled" v-model="form.enabled" class="form-check-input" type="checkbox">
                  <label class="form-check-label" for="llm-server-enabled">{{ t('pool.form.enabled') }}</label>
                </div>
              </div>
            </div>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-outline-secondary me-auto" :disabled="testing || !form.url" @click="testDraft">
              <span v-if="testing" class="spinner-border spinner-border-sm me-1" />
              {{ t('pool.testConnection') }}
            </button>
            <button type="button" class="btn btn-outline-secondary" data-bs-dismiss="modal">{{ t('pool.cancel') }}</button>
            <button type="button" class="btn btn-primary" :disabled="saving" @click="saveServer">
              <span v-if="saving" class="spinner-border spinner-border-sm me-1" />
              {{ t('pool.save') }}
            </button>
          </div>
        </div>
      </div>
    </div>

    <!-- Model modal -->
    <div ref="modelModalEl" class="modal fade" tabindex="-1" aria-hidden="true">
      <div class="modal-dialog">
        <div class="modal-content">
          <div class="modal-header">
            <h5 class="modal-title">{{ t('pool.modelModal.title', { name: modelForm.name }) }}</h5>
            <button type="button" class="btn-close" data-bs-dismiss="modal" :aria-label="t('pool.cancel')" />
          </div>
          <div class="modal-body">
            <div v-if="modelWarnings.length" class="alert alert-warning py-2">
              <div v-for="(w, i) in modelWarnings" :key="i">{{ w }}</div>
            </div>
            <p class="text-muted small">{{ t('pool.modelModal.help') }}</p>
            <div class="form-check form-switch mb-2">
              <input id="llm-model-enabled" v-model="modelForm.enabled" class="form-check-input" type="checkbox">
              <label class="form-check-label" for="llm-model-enabled">{{ t('pool.modelModal.enabled') }}</label>
            </div>
            <div class="form-check mb-2">
              <input id="llm-model-structured" v-model="modelForm.structured" class="form-check-input" type="checkbox">
              <label class="form-check-label" for="llm-model-structured">{{ t('pool.modelModal.structured') }}</label>
            </div>
            <div class="form-check mb-2">
              <input id="llm-model-tools" v-model="modelForm.tools" class="form-check-input" type="checkbox">
              <label class="form-check-label" for="llm-model-tools">{{ t('pool.modelModal.tools') }}</label>
            </div>
            <div class="form-check mb-3">
              <input id="llm-model-vision" v-model="modelForm.vision" class="form-check-input" type="checkbox">
              <label class="form-check-label" for="llm-model-vision">{{ t('pool.modelModal.vision') }}</label>
            </div>
            <div class="mb-3">
              <label class="form-label">{{ t('pool.modelModal.contextWindow') }}</label>
              <input v-model.number="modelForm.contextWindow" type="number" min="0" class="form-control">
            </div>
            <div class="mb-2">
              <label class="form-label">{{ t('pool.modelModal.fallback') }}</label>
              <input v-model="modelForm.fallbackModel" class="form-control" list="llm-pool-model-names" :placeholder="t('pool.modelModal.fallbackPlaceholder')">
              <datalist id="llm-pool-model-names">
                <option v-for="n in allModelNames" :key="n" :value="n" />
              </datalist>
            </div>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-outline-secondary" data-bs-dismiss="modal">{{ t('pool.cancel') }}</button>
            <button type="button" class="btn btn-primary" :disabled="savingModel" @click="saveModel">
              {{ t('pool.save') }}
            </button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted, onBeforeUnmount, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import { Modal } from 'bootstrap'

defineOptions({ i18nOptions: { namespaces: 'system.ai' } })

defineProps({
  canManage: { type: Boolean, default: true },
})

const { t } = useI18n()
const $SystemAPI = inject('$SystemAPI')

const servers = ref([])
const status = ref(null)
const loading = ref(false)
const error = ref('')
const notice = ref('')
const busyId = ref(null)

const serverModalEl = ref(null)
const modelModalEl = ref(null)
let serverModal = null
let modelModal = null
let pollTimer = null

const emptyForm = () => ({
  id: null,
  handle: '',
  name: '',
  backend: 'ollama',
  url: '',
  secret: '',
  secretSet: false,
  clearSecret: false,
  priority: 100,
  enabled: true,
  maxInFlight: 0,
  maxPromptBytes: 0,
  numCtx: 0,
})

const form = reactive(emptyForm())
const saving = ref(false)
const testing = ref(false)
const modalError = ref('')
const probeResult = ref(null)

const modelForm = reactive({
  id: null,
  serverName: '',
  name: '',
  enabled: true,
  structured: false,
  tools: false,
  vision: false,
  contextWindow: 0,
  fallbackModel: '',
})
const savingModel = ref(false)
const modelWarnings = ref([])

const events = computed(() => (status.value?.events || []).slice().reverse())

const allModelNames = computed(() => {
  const set = new Set()
  for (const s of servers.value) {
    for (const m of s.models || []) set.add(m.name)
  }
  return Array.from(set).sort()
})

onMounted(async () => {
  if (serverModalEl.value) serverModal = new Modal(serverModalEl.value)
  if (modelModalEl.value) modelModal = new Modal(modelModalEl.value)
  await refreshAll()
  pollTimer = setInterval(pollStatus, 5000)
})

onBeforeUnmount(() => {
  if (pollTimer) clearInterval(pollTimer)
  serverModal?.dispose()
  modelModal?.dispose()
})

async function refreshAll () {
  loading.value = true
  error.value = ''
  try {
    const [srvRes] = await Promise.all([
      $SystemAPI.llmPoolServers(),
      pollStatus(),
    ])
    servers.value = srvRes.servers || []
  } catch (e) {
    error.value = e?.message || String(e)
  } finally {
    loading.value = false
  }
}

async function pollStatus () {
  try {
    status.value = await $SystemAPI.llmPoolStatus()
  } catch (_) {
    // status polling is best-effort (e.g. user without search permission)
  }
}

function liveServer (id) {
  return status.value?.servers?.find(s => String(s.id) === String(id))
}

function liveInFlight (id) { return liveServer(id)?.inFlight ?? 0 }
function liveCalls (id) { return liveServer(id)?.totalCalls ?? 0 }
function liveErrors (id) { return liveServer(id)?.totalErrors ?? 0 }

function healthBadge (srv) {
  if (!srv.enabled) return 'bg-secondary'
  switch (srv.health) {
    case 'healthy': return 'bg-success'
    case 'unhealthy': return 'bg-danger'
    default: return 'bg-warning text-dark'
  }
}

function truncate (s, n) { return s.length > n ? `${s.slice(0, n)}…` : s }
function formatK (n) { return n >= 1024 ? `${Math.round(n / 1024)}k` : String(n) }
function formatTime (ts) {
  try { return new Date(ts).toLocaleTimeString() } catch (_) { return ts }
}

function openCreate () {
  Object.assign(form, emptyForm())
  modalError.value = ''
  probeResult.value = null
  serverModal?.show()
}

function openEdit (srv) {
  Object.assign(form, emptyForm(), {
    id: srv.id,
    handle: srv.handle,
    name: srv.name,
    backend: srv.backend || 'ollama',
    url: srv.url,
    secret: '',
    secretSet: !!srv.secretSet,
    clearSecret: false,
    priority: srv.priority ?? 100,
    enabled: !!srv.enabled,
    maxInFlight: srv.maxInFlight || 0,
    maxPromptBytes: srv.maxPromptBytes || 0,
    numCtx: srv.numCtx || 0,
  })
  modalError.value = ''
  probeResult.value = null
  serverModal?.show()
}

async function saveServer () {
  saving.value = true
  modalError.value = ''
  try {
    const payload = {
      handle: form.handle,
      name: form.name,
      backend: form.backend,
      url: form.url,
      secret: form.clearSecret ? '' : form.secret,
      clearSecret: form.clearSecret,
      priority: Number(form.priority) || 0,
      enabled: !!form.enabled,
      maxInFlight: Number(form.maxInFlight) || 0,
      maxPromptBytes: Number(form.maxPromptBytes) || 0,
      numCtx: Number(form.numCtx) || 0,
    }
    if (form.id) {
      await $SystemAPI.llmPoolServerUpdate({ id: form.id, ...payload })
    } else {
      await $SystemAPI.llmPoolServerCreate(payload)
    }
    serverModal?.hide()
    notice.value = t('pool.saved')
    setTimeout(() => { notice.value = '' }, 2500)
    await refreshAll()
  } catch (e) {
    modalError.value = e?.message || String(e)
  } finally {
    saving.value = false
  }
}

async function testDraft () {
  testing.value = true
  modalError.value = ''
  probeResult.value = null
  try {
    probeResult.value = await $SystemAPI.llmPoolServerTestDraft({
      backend: form.backend,
      url: form.url,
      secret: form.secret,
    })
  } catch (e) {
    modalError.value = e?.message || String(e)
  } finally {
    testing.value = false
  }
}

async function testServer (srv) {
  busyId.value = srv.id
  error.value = ''
  try {
    const res = await $SystemAPI.llmPoolServerTest({ id: srv.id })
    notice.value = res.ok
      ? t('pool.probeOk', { count: res.modelsFound, ms: res.latencyMs })
      : t('pool.probeFail', { error: res.error })
    setTimeout(() => { notice.value = '' }, 4000)
    await refreshAll()
  } catch (e) {
    error.value = e?.message || String(e)
  } finally {
    busyId.value = null
  }
}

async function removeServer (srv) {
  if (!window.confirm(t('pool.confirmDelete', { name: srv.name }))) return
  busyId.value = srv.id
  try {
    await $SystemAPI.llmPoolServerDelete({ id: srv.id })
    await refreshAll()
  } catch (e) {
    error.value = e?.message || String(e)
  } finally {
    busyId.value = null
  }
}

async function addModelPrompt (srv) {
  const name = window.prompt(t('pool.addModelPrompt', { server: srv.name }), 'qwen3.5:latest')
  if (!name || !name.trim()) return
  try {
    await $SystemAPI.llmPoolModelAdd({ id: srv.id, name: name.trim() })
    await refreshAll()
  } catch (e) {
    error.value = e?.message || String(e)
  }
}

function openModel (m, srv) {
  Object.assign(modelForm, {
    id: m.id,
    serverName: srv.name,
    name: m.name,
    enabled: !!m.enabled,
    structured: !!m.structured,
    tools: !!m.tools,
    vision: !!m.vision,
    contextWindow: m.contextWindow || 0,
    fallbackModel: m.fallbackModel || '',
  })
  modelWarnings.value = []
  modelModal?.show()
}

async function saveModel () {
  savingModel.value = true
  try {
    const res = await $SystemAPI.llmPoolModelUpdate({
      id: modelForm.id,
      enabled: !!modelForm.enabled,
      structured: !!modelForm.structured,
      tools: !!modelForm.tools,
      vision: !!modelForm.vision,
      contextWindow: Number(modelForm.contextWindow) || 0,
      fallbackModel: modelForm.fallbackModel || '',
    })
    modelWarnings.value = res.warnings || []
    if (!modelWarnings.value.length) {
      modelModal?.hide()
    }
    await refreshAll()
  } catch (e) {
    modelWarnings.value = [e?.message || String(e)]
  } finally {
    savingModel.value = false
  }
}
</script>
