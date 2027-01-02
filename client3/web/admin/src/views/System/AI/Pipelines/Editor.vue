<template>
  <div class="container pt-2 pb-3">
    <c-content-header :title="isNew ? $t('new-title') : $t('edit-title')" />
    <c-ai-pipeline-form
      :value="pipeline"
      :processing="saving"
      @submit="save"
    />
    <div v-if="!isNew" class="mt-3 d-flex gap-2">
      <b-button
        variant="outline-warning"
        data-test-id="btn-toggle-enabled"
        @click="toggleEnabled"
      >
        {{ pipeline.enabled ? $t('disable') : $t('enable') }}
      </b-button>
      <b-button
        variant="outline-danger"
        data-test-id="btn-delete"
        @click="remove"
      >
        {{ $t('delete') }}
      </b-button>
    </div>
  </div>
</template>

<script setup>
defineOptions({ i18nOptions: { namespaces: 'system.ai-pipelines' } })

import { ref, computed, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import CAiPipelineForm from '../../../../components/AiWorkers/CAiPipelineForm.vue'

const route = useRoute()
const router = useRouter()

const pipeline = ref({})
const saving = ref(false)

const pipelineID = computed(() => route.params.pipelineID)
const isNew = computed(() => !pipelineID.value)

onMounted(() => {
  if (!isNew.value) {
    window.__SystemAPI.aiWorkerPipelineRead({ pipelineID: pipelineID.value }).then(({ pipeline: p, steps }) => {
      pipeline.value = { ...p, steps }
    })
  }
})

function save (payload) {
  saving.value = true
  const req = isNew.value
    ? window.__SystemAPI.aiWorkerPipelineCreate(payload)
    : window.__SystemAPI.aiWorkerPipelineUpdate({ pipelineID: pipelineID.value, ...payload })
  req.then(() => {
    router.push({ name: 'system.ai.pipelines' })
  }).finally(() => {
    saving.value = false
  })
}

function toggleEnabled () {
  window.__SystemAPI.aiWorkerPipelineSetEnabled({ pipelineID: pipelineID.value, enabled: !pipeline.value.enabled }).then(p => {
    pipeline.value = p
  })
}

function remove () {
  window.__SystemAPI.aiWorkerPipelineDelete({ pipelineID: pipelineID.value }).then(() => {
    router.push({ name: 'system.ai.pipelines' })
  })
}
</script>
