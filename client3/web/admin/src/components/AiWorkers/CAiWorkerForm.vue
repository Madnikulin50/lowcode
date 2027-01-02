<template>
  <b-form
    data-test-id="ai-worker-form"
    @submit.prevent="submit"
  >
    <b-card>
      <b-form-group
        :label="$t('handle')"
        label-class="text-primary"
      >
        <b-form-input
          v-model="worker.handle"
          data-test-id="input-handle"
          :state="handleState"
          required
        />
        <b-form-invalid-feedback data-test-id="handle-feedback">
          {{ $t('handle-invalid') }}
        </b-form-invalid-feedback>
      </b-form-group>

      <b-form-group
        :label="$t('name')"
        label-class="text-primary"
      >
        <b-form-input
          v-model="worker.name"
          data-test-id="input-name"
        />
      </b-form-group>

      <b-form-group
        :label="$t('role')"
        label-class="text-primary"
      >
        <b-form-input
          v-model="worker.role"
          data-test-id="input-role"
        />
      </b-form-group>

      <b-form-group
        :label="$t('model')"
        label-class="text-primary"
      >
        <b-form-input
          v-model="worker.model"
          data-test-id="input-model"
          :placeholder="$t('model-placeholder')"
        />
      </b-form-group>

      <b-form-group :label="$t('system-prompt')">
        <b-form-textarea
          v-model="worker.systemPrompt"
          data-test-id="input-prompt"
          rows="8"
          required
        />
      </b-form-group>

      <b-form-group :label="$t('limits')">
        <div class="d-flex gap-3">
          <b-form-input
            v-model.number="worker.maxSteps"
            type="number"
            min="0"
            data-test-id="input-max-steps"
            :placeholder="$t('max-steps')"
          />
          <b-form-input
            v-model.number="worker.maxTokens"
            type="number"
            min="0"
            data-test-id="input-max-tokens"
            :placeholder="$t('max-tokens')"
          />
        </div>
      </b-form-group>

      <b-form-group :label="$t('namespaces')">
        <b-form-tags
          v-model="worker.namespaces"
          data-test-id="input-namespaces"
          :placeholder="$t('namespaces-placeholder')"
        />
        <small class="text-muted">{{ $t('namespaces-help') }}</small>
      </b-form-group>

      <b-form-group :label="$t('sources')">
        <b-form-checkbox
          v-model="worker.tools.documents"
          data-test-id="check-documents"
        >
          {{ $t('sources-documents') }}
        </b-form-checkbox>
        <b-form-checkbox
          v-model="worker.tools.webSearch"
          data-test-id="check-websearch"
        >
          {{ $t('sources-websearch') }}
        </b-form-checkbox>
        <b-form-checkbox
          v-model="worker.tools.mutating"
          data-test-id="check-mutating"
        >
          {{ $t('sources-mutating') }}
        </b-form-checkbox>
      </b-form-group>

      <b-form-group :label="$t('agents')">
        <b-form-tags
          v-model="worker.tools.agents"
          data-test-id="input-agents"
          :placeholder="$t('agents-placeholder')"
        />
      </b-form-group>

      <div class="d-flex justify-content-end">
        <b-button
          variant="primary"
          type="submit"
          data-test-id="submit"
          :disabled="processing"
        >
          {{ $t('save') }}
        </b-button>
      </div>
    </b-card>
  </b-form>
</template>

<script setup>
import { reactive, computed, watch } from 'vue'

const props = defineProps({
  value: { type: Object, default: () => ({}) },
  // шаблоны для создания из шаблона: [{ key, name, role, systemPrompt }]
  templates: { type: Array, default: () => [] },
  processing: { type: Boolean, default: false },
})

const emit = defineEmits(['submit'])

const worker = reactive({
  handle: '',
  name: '',
  role: '',
  model: '',
  systemPrompt: '',
  enabled: true,
  templateKey: '',
  namespaces: [],
  maxSteps: 0,
  maxTokens: 0,
  tools: {
    modules: [],
    agents: [],
    documents: false,
    webSearch: false,
    mutating: false,
  },
})

watch(() => props.value, (v) => {
  if (!v || !v.handle) return
  worker.handle = v.handle
  worker.name = v.name || ''
  worker.role = v.role || ''
  worker.model = v.model || ''
  worker.systemPrompt = v.systemPrompt || ''
  worker.enabled = v.enabled !== false
  worker.templateKey = v.templateKey || ''
  worker.maxSteps = v.maxSteps || 0
  worker.maxTokens = v.maxTokens || 0
  worker.namespaces = v.namespaces || []
  worker.tools = {
    modules: (v.tools && v.tools.modules) || [],
    agents: (v.tools && v.tools.agents) || [],
    documents: !!(v.tools && v.tools.documents),
    webSearch: !!(v.tools && v.tools.webSearch),
    mutating: !!(v.tools && v.tools.mutating),
  }
}, { immediate: true, deep: true })

// выбор шаблона при создании: заполняет роль, промпт и помечает ключ
const handleState = computed(() => {
  const h = worker.handle
  if (!h) return null
  return /^[a-z0-9][a-z0-9_-]{0,63}$/.test(h) ? null : false
})

function submit () {
  if (handleState.value === false) return
  emit('submit', JSON.parse(JSON.stringify(worker)))
}

// программный выбор шаблона (используется представлением создания)
defineExpose({
  applyTemplate (key) {
    const tpl = props.templates.find(t => t.key === key)
    if (!tpl) return false
    worker.templateKey = tpl.key
    worker.role = tpl.role || worker.role
    worker.systemPrompt = tpl.systemPrompt
    return true
  },
})
</script>
