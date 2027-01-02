<template>
  <b-card data-test-id="ai-run-journal">
    <h5>{{ $t('stats-title') }}</h5>
    <table class="table table-sm">
      <thead>
        <tr>
          <th>{{ $t('col-subject') }}</th>
          <th>{{ $t('col-runs') }}</th>
          <th>{{ $t('col-calls') }}</th>
          <th>{{ $t('col-tokens') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr
          v-for="row in stats"
          :key="row.subjectHandle"
          data-test-id="stats-row"
        >
          <td>{{ row.subjectName || row.subjectHandle }}</td>
          <td>{{ row.runs }}</td>
          <td>{{ row.llmCalls }}</td>
          <td>{{ row.tokensIn + row.tokensOut }}</td>
        </tr>
        <tr v-if="!stats.length">
          <td
            colspan="4"
            class="text-muted"
          >
            {{ $t('stats-empty') }}
          </td>
        </tr>
      </tbody>
    </table>

    <h5 class="mt-4">{{ $t('runs-title') }}</h5>
    <table class="table">
      <thead>
        <tr>
          <th>{{ $t('col-time') }}</th>
          <th>{{ $t('col-subject') }}</th>
          <th>{{ $t('col-request') }}</th>
          <th>{{ $t('col-status') }}</th>
          <th>{{ $t('col-duration') }}</th>
        </tr>
      </thead>
      <tbody>
        <template
          v-for="run in runs"
          :key="run.id"
        >
          <tr
            data-test-id="run-row"
            :class="{ 'table-active': expanded === run.id }"
            @click="toggle(run)"
          >
            <td>{{ formatTime(run.createdAt) }}</td>
            <td>{{ run.subjectName || run.subjectHandle }}</td>
            <td class="text-truncate" style="max-width: 20rem;">
              {{ run.request }}
            </td>
            <td>
              <b-badge :variant="statusVariant(run.status)">
                {{ $t(`status.${run.status}`, run.status) }}
              </b-badge>
            </td>
            <td>{{ formatDuration(run.durationMs) }}</td>
          </tr>
          <tr v-if="expanded === run.id">
            <td colspan="5" data-test-id="run-detail">
              <div v-if="run.kind === 'pipeline'">
                <div
                  v-for="step in steps"
                  :key="step.id"
                  class="border-start border-2 ps-2 mb-2"
                  data-test-id="pipeline-step"
                >
                  <b-badge
                    :variant="statusVariant(step.status)"
                    class="me-2"
                  >
                    {{ $t(`status.${step.status}`, step.status) }}
                  </b-badge>
                  <strong>{{ step.subjectName || step.subjectHandle }}</strong>
                  <div class="small text-muted">
                    {{ step.model }}<span v-if="step.fallback"> · fallback</span> ·
                    {{ step.tokensIn + step.tokensOut }} tok
                  </div>
                </div>
                <h6 v-if="detail && detail.run && detail.run.result">
                  {{ $t('synthesis') }}
                </h6>
                <pre
                  v-if="detail && detail.run && detail.run.result"
                  class="small bg-light p-2"
                >{{ detail.run.result }}</pre>
              </div>
              <pre
                v-else-if="run.result"
                class="small bg-light p-2"
                data-test-id="run-result"
              >{{ run.result }}</pre>
              <div
                v-if="run.error"
                class="text-danger small"
              >
                {{ run.error }}
              </div>
              <div class="small text-muted">
                {{ run.model }}<span v-if="run.fallback"> · fallback</span>
              </div>
            </td>
          </tr>
        </template>
        <tr v-if="!runs.length">
          <td
            colspan="5"
            class="text-muted"
            data-test-id="runs-empty"
          >
            {{ $t('runs-empty') }}
          </td>
        </tr>
      </tbody>
    </table>
  </b-card>
</template>

<script setup>
defineOptions({ i18nOptions: { namespaces: 'system.ai-runs', keyPrefix: 'journal' } })

import { ref, onMounted } from 'vue' 

const props = defineProps({
  scope: { type: String, default: 'all' },
})

const runs = ref([])
const stats = ref([])
const expanded = ref(0)
const detail = ref(null)
const steps = ref([])

const api = () => window.__SystemAPI

onMounted(() => {
  api().aiWorkerRunList({ scope: props.scope }).then(({ set }) => {
    runs.value = set || []
  })
  api().aiWorkerRunStats({}).then(({ stats: s }) => {
    stats.value = s || []
  })
})

function toggle (run) {
  if (expanded.value === run.id) {
    expanded.value = 0
    detail.value = null
    steps.value = []
    return
  }
  expanded.value = run.id
  detail.value = null
  steps.value = []
  if (run.kind === 'pipeline') {
    api().aiWorkerRunRead({ runID: run.id }).then((d) => {
      detail.value = d
      steps.value = d.steps || []
    })
  }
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

function formatTime (t) {
  return t ? new Date(t).toLocaleString() : ''
}

function formatDuration (ms) {
  return ms ? `${(ms / 1000).toFixed(1)} s` : ''
}

defineExpose({ statusVariant, formatDuration })
</script>
