<template>
  <div
    v-if="open"
    class="my-runs border-bottom px-2 py-1"
    data-test-id="my-runs"
  >
    <div class="d-flex align-items-center justify-content-between mb-1">
      <strong class="small">{{ $t('title') }}</strong>
      <button
        type="button"
        class="btn btn-sm btn-link"
        data-test-id="close"
        @click="close"
      >
        {{ $t('close') }}
      </button>
    </div>

    <div class="d-flex gap-2 align-items-center mb-1 small">
      <select
        v-model="statusFilter"
        class="form-select form-select-sm w-auto"
        data-test-id="filter-status"
        @change="load"
      >
        <option value="">{{ $t('status.all') }}</option>
        <option value="done">{{ $t('status.done') }}</option>
        <option value="failed">{{ $t('status.failed') }}</option>
        <option value="running">{{ $t('status.running') }}</option>
        <option value="denied">{{ $t('status.denied') }}</option>
      </select>
      <div class="form-check form-switch">
        <input
          id="my-runs-scope"
          v-model="allNamespaces"
          class="form-check-input"
          type="checkbox"
          data-test-id="scope-all"
          @change="load"
        >
        <label class="form-check-label" for="my-runs-scope">{{ $t('all-namespaces') }}</label>
      </div>
    </div>

    <div v-if="!runs.length" class="text-muted small" data-test-id="empty">
      {{ $t('empty') }}
    </div>

    <div
      v-for="run in runs"
      :key="run.id"
      class="border rounded p-1 mb-1 small"
      data-test-id="run-card"
    >
      <div class="d-flex justify-content-between">
        <strong>{{ run.subjectName || run.subjectHandle }}</strong>
        <b-badge :variant="statusVariant(run.status)">
          {{ $t(`status.${run.status}`, run.status) }}
        </b-badge>
      </div>
      <div class="text-muted text-truncate">{{ run.request }}</div>

      <template v-if="expanded === run.id && detail">
        <div
          v-for="step in detail.steps || []"
          :key="step.id"
          class="border-start ps-2 my-1"
          data-test-id="run-step"
        >
          <b-badge :variant="statusVariant(step.status)" class="me-1">
            {{ $t(`status.${step.status}`, step.status) }}
          </b-badge>
          {{ step.subjectName || step.subjectHandle }}
        </div>
        <pre
          v-if="resultText"
          class="bg-light p-1 small"
          data-test-id="run-result"
        >{{ resultText }}</pre>
        <div v-if="detail.run.error" class="text-danger small">{{ detail.run.error }}</div>
        <div class="text-muted small">
          {{ detail.run.model }}<span v-if="detail.run.fallback"> · fallback</span> ·
          {{ (detail.run.tokensIn || 0) + (detail.run.tokensOut || 0) }} tok
        </div>
      </template>

      <div class="d-flex gap-2 mt-1">
        <button
          type="button"
          class="btn btn-sm btn-link p-0"
          data-test-id="btn-expand"
          @click="toggle(run)"
        >
          {{ expanded === run.id ? $t('collapse') : $t('expand') }}
        </button>
        <button
          v-if="run.status === 'running'"
          type="button"
          class="btn btn-sm btn-link p-0 text-danger"
          data-test-id="btn-cancel"
          @click="cancel(run)"
        >
          {{ $t('cancel') }}
        </button>
        <button
          type="button"
          class="btn btn-sm btn-link p-0"
          data-test-id="btn-repeat"
          @click="repeat(run)"
        >
          {{ $t('repeat') }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup>
defineOptions({ i18nOptions: { namespaces: 'page', keyPrefix: 'aiChat.myRuns' } })

import { ref, computed, onMounted, watch, onBeforeUnmount } from 'vue' 

const props = defineProps({
  namespaceID: { type: String, required: true },
  open: { type: Boolean, default: false },
})

const emit = defineEmits(['close', 'repeat'])

const runs = ref([])
const statusFilter = ref('')
const allNamespaces = ref(false)
const expanded = ref(0)
const detail = ref(null)

let pollTimer = null

const resultText = computed(() => {
  if (!detail.value || !detail.value.run) return ''
  return detail.value.run.result || ''
})

onMounted(load)
watch(() => props.open, (v) => { if (v) load() })

function load () {
  const params = { scope: 'mine', status: statusFilter.value || undefined }
  if (!allNamespaces.value) params.namespaceID = props.namespaceID
  window.__SystemAPI.aiWorkerRunList(params).then(({ set }) => {
    runs.value = (set || []).slice(0, 20)
  }).catch(() => {})
}

function toggle (run) {
  if (expanded.value === run.id) {
    expanded.value = 0
    detail.value = null
    stopPolling()
    return
  }
  expanded.value = run.id
  loadDetail(run)
}

function loadDetail (run) {
  window.__SystemAPI.aiWorkerRunRead({ runID: run.id }).then(d => {
    detail.value = d
    // выполняющийся запуск опрашиваем раз в 2 с до финального статуса
    if (d.run && d.run.status === 'running') {
      startPolling(run)
    } else {
      stopPolling()
    }
  }).catch(() => {})
}

function startPolling (run) {
  stopPolling()
  pollTimer = setInterval(() => {
    window.__SystemAPI.aiWorkerRunRead({ runID: run.id }).then(d => {
      detail.value = d
      if (!d.run || d.run.status !== 'running') {
        stopPolling()
        load()
      }
    }).catch(() => stopPolling())
  }, 2000)
}

function stopPolling () {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

function cancel (run) {
  window.__SystemAPI.aiWorkerRunCancel({ runID: run.id }).then(() => {
    load()
    if (expanded.value === run.id) loadDetail(run)
  }).catch(() => {})
}

function repeat (run) {
  emit('repeat', {
    kind: run.kind,
    subjectHandle: run.subjectHandle,
    request: run.request,
  })
}

function statusVariant (status) {
  switch (status) {
    case 'done': return 'success'
    case 'failed': return 'danger'
    case 'cancelled': return 'warning'
    case 'denied': return 'dark'
    case 'running': return 'info'
    default: return 'secondary'
  }
}

function close () {
  stopPolling()
  emit('close')
}

onBeforeUnmount(stopPolling)

defineExpose({ load, statusVariant, runs })
</script>
