<template>
  <div
    v-if="workers.length || pipelines.length"
    class="worker-launcher border-bottom px-2 py-1"
    data-test-id="worker-launcher"
  >
    <div class="btn-group btn-group-sm">
      <button
        type="button"
        class="btn"
        :class="mode === 'assistant' ? 'btn-primary' : 'btn-outline-primary'"
        data-test-id="mode-assistant"
        @click="setMode('assistant')"
      >
        {{ $t('mode.assistant') }}
      </button>
      <button
        v-if="workers.length"
        type="button"
        class="btn"
        :class="mode === 'worker' ? 'btn-primary' : 'btn-outline-primary'"
        data-test-id="mode-worker"
        @click="setMode('worker')"
      >
        {{ $t('mode.worker') }}
      </button>
      <button
        v-if="pipelines.length"
        type="button"
        class="btn"
        :class="mode === 'pipeline' ? 'btn-primary' : 'btn-outline-primary'"
        data-test-id="mode-pipeline"
        @click="setMode('pipeline')"
      >
        {{ $t('mode.pipeline') }}
      </button>
    </div>

    <template v-if="mode === 'worker'">
      <select
        v-model="selectedWorker"
        class="form-select form-select-sm d-inline-block w-auto ms-2"
        data-test-id="worker-select"
      >
        <option
          v-for="w in workers"
          :key="w.id"
          :value="w.handle"
        >
          {{ w.name || w.handle }}
        </option>
      </select>
    </template>

    <template v-if="mode === 'pipeline'">
      <select
        v-model="selectedPipeline"
        class="form-select form-select-sm d-inline-block w-auto ms-2"
        data-test-id="pipeline-select"
      >
        <option
          v-for="p in pipelines"
          :key="p.id"
          :value="p.id"
        >
          {{ p.name || p.handle }}
        </option>
      </select>
      <input
        v-model="topic"
        type="text"
        class="form-control form-control-sm d-inline-block w-auto ms-2"
        :placeholder="$t('topic-placeholder')"
        data-test-id="pipeline-topic"
      >
      <button
        type="button"
        class="btn btn-sm btn-primary ms-2"
        data-test-id="pipeline-start"
        :disabled="!topic.trim() || starting"
        @click="startPipeline"
      >
        {{ $t('start') }}
      </button>
    </template>
  </div>
</template>

<script setup>
defineOptions({ i18nOptions: { namespaces: 'page', keyPrefix: 'aiChat.launcher' } })

import { ref, onMounted } from 'vue' 

const props = defineProps({
  namespaceID: { type: String, required: true },
})

const emit = defineEmits(['call-worker', 'start-pipeline'])

const mode = ref('assistant')
const workers = ref([])
const pipelines = ref([])
const selectedWorker = ref('')
const selectedPipeline = ref('')
const topic = ref('')
const starting = ref(false)

onMounted(() => {
  // доступные работники текущего namespace (право call + лицензия)
  window.__ComposeAPI.aiWorkerOptions({ namespaceID: props.namespaceID }).then(set => {
    workers.value = set || []
    if (workers.value.length) selectedWorker.value = workers.value[0].handle
  }).catch(() => {})
  window.__SystemAPI.aiWorkerPipelineList().then(({ set }) => {
    pipelines.value = (set || []).filter(p => p.enabled)
    if (pipelines.value.length) selectedPipeline.value = pipelines.value[0].id
  }).catch(() => {})
})

function setMode (m) {
  mode.value = m
  if (m === 'worker' && selectedWorker.value) {
    emit('call-worker', { worker: selectedWorker.value })
  }
}

function startPipeline () {
  starting.value = true
  emit('start-pipeline', { pipelineID: selectedPipeline.value, topic: topic.value.trim() })
  starting.value = false
}

defineExpose({ mode, workers, setMode })
</script>
