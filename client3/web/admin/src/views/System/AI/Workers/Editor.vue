<template>
  <div class="container pt-2 pb-3">
    <c-content-header :title="isNew ? $t('new-title') : $t('edit-title')" />

    <div
      v-if="isNew && templates.length"
      class="card mb-3"
      data-test-id="template-picker"
    >
      <div class="card-body">
        <h5>{{ $t('from-template') }}</h5>
        <div class="d-flex gap-2">
          <button
            v-for="tpl in templates"
            :key="tpl.key"
            type="button"
            class="btn btn-outline-primary"
            :class="{ active: selectedTemplate === tpl.key }"
            :data-test-id="`template-${tpl.key}`"
            @click="pickTemplate(tpl)"
          >
            {{ tpl.name }}
          </button>
          <button
            type="button"
            class="btn btn-outline-secondary"
            :class="{ active: !selectedTemplate }"
            data-test-id="template-custom"
            @click="pickTemplate(null)"
          >
            {{ $t('from-scratch') }}
          </button>
        </div>
      </div>
    </div>

    <c-ai-worker-form
      ref="form"
      :value="worker"
      :templates="templates"
      :processing="saving"
      @submit="save"
    />

    <div v-if="!isNew" class="mt-3">
      <c-ai-worker-documents :worker-id="workerID" />
    </div>

    <div v-if="!isNew" class="mt-3 d-flex gap-2">
      <b-button
        variant="outline-warning"
        data-test-id="btn-toggle-enabled"
        @click="toggleEnabled"
      >
        {{ worker.enabled ? $t('disable') : $t('enable') }}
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
defineOptions({ i18nOptions: { namespaces: 'system.ai-workers' } })

import { ref, computed, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import CAiWorkerForm from '../../../../components/AiWorkers/CAiWorkerForm.vue'
import CAiWorkerDocuments from '../../../../components/AiWorkers/CAiWorkerDocuments.vue'

const route = useRoute()
const router = useRouter()

const worker = ref({})
const templates = ref([])
const selectedTemplate = ref('')
const saving = ref(false)
const form = ref(null)

const workerID = computed(() => route.params.workerID)
const isNew = computed(() => !workerID.value)

onMounted(() => {
  // встроенные шаблоны (только для чтения) приходят с сервера; при
  // недоступности список остаётся пустым — создание «с нуля» работает
  window.__SystemAPI.aiWorkerTemplates()
    .then(res => {
      templates.value = (res && Array.isArray(res.set) ? res.set : []).map(t => ({
        key: t.key,
        name: t.name,
        role: t.role,
        systemPrompt: t.systemPrompt,
      }))
    })
    .catch(() => {})
  if (!isNew.value) {
    window.__SystemAPI.aiWorkerRead({ workerID: workerID.value }).then(w => {
      worker.value = w
    })
  }
})

function pickTemplate (tpl) {
  selectedTemplate.value = tpl ? tpl.key : ''
  form.value && form.value.applyTemplate(tpl ? tpl.key : 'nonexistent-clear')
  if (!tpl && form.value) {
    // «С нуля»: сбрасываем пометку шаблона
    form.value.applyTemplate('__none__')
  }
}

function save (payload) {
  saving.value = true
  const req = isNew.value
    ? window.__SystemAPI.aiWorkerCreate(payload)
    : window.__SystemAPI.aiWorkerUpdate({ workerID: workerID.value, ...payload })
  req.then(() => {
    router.push({ name: 'system.ai.workers' })
  }).finally(() => {
    saving.value = false
  })
}

function toggleEnabled () {
  window.__SystemAPI.aiWorkerSetEnabled({ workerID: workerID.value, enabled: !worker.value.enabled }).then(w => {
    worker.value = w
  })
}

function remove () {
  window.__SystemAPI.aiWorkerDelete({ workerID: workerID.value }).then(() => {
    router.push({ name: 'system.ai.workers' })
  })
}
</script>
