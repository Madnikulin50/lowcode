<template>
  <b-form
    data-test-id="ai-pipeline-form"
    @submit.prevent="submit"
  >
    <b-card>
      <b-form-group
        :label="$t('handle')"
        label-class="text-primary"
      >
        <b-form-input
          v-model="pipeline.handle"
          data-test-id="input-handle"
          required
        />
      </b-form-group>

      <b-form-group
        :label="$t('name')"
        label-class="text-primary"
      >
        <b-form-input
          v-model="pipeline.name"
          data-test-id="input-name"
        />
      </b-form-group>

      <b-form-group :label="$t('steps')">
        <div
          v-for="(step, i) in pipeline.steps"
          :key="i"
          class="d-flex gap-2 mb-2"
          data-test-id="step-row"
        >
          <b-form-input
            v-model="step.worker"
            :placeholder="$t('step-worker')"
            :data-test-id="`step-worker-${i}`"
          />
          <b-form-input
            v-model="step.instruction"
            :placeholder="$t('step-instruction')"
            :data-test-id="`step-instruction-${i}`"
          />
          <b-button
            variant="outline-danger"
            size="sm"
            :data-test-id="`step-remove-${i}`"
            @click="pipeline.steps.splice(i, 1)"
          >
            ×
          </b-button>
        </div>
        <b-button
          variant="outline-primary"
          size="sm"
          data-test-id="step-add"
          @click="pipeline.steps.push({ worker: '', instruction: '' })"
        >
          {{ $t('step-add') }}
        </b-button>
        <b-form-invalid-feedback :state="stepsState">
          {{ $t('steps-invalid') }}
        </b-form-invalid-feedback>
      </b-form-group>

      <b-form-group :label="$t('token-budget')">
        <b-form-input
          v-model.number="pipeline.tokenBudget"
          type="number"
          min="0"
          data-test-id="input-token-budget"
        />
      </b-form-group>

      <b-form-group :label="$t('step-prompt')">
        <small class="text-muted d-block mb-1">{{ $t('substitutions-step') }}</small>
        <b-form-textarea
          v-model="pipeline.stepPrompt"
          data-test-id="input-step-prompt"
          rows="5"
        />
        <div class="d-flex justify-content-end mt-1">
          <b-button
            variant="link"
            size="sm"
            data-test-id="reset-step-prompt"
            @click="pipeline.stepPrompt = ''"
          >
            {{ $t('reset-to-default') }}
          </b-button>
        </div>
      </b-form-group>

      <b-form-group :label="$t('synthesis-prompt')">
        <small class="text-muted d-block mb-1">{{ $t('substitutions-synthesis') }}</small>
        <b-form-textarea
          v-model="pipeline.synthesisPrompt"
          data-test-id="input-synthesis-prompt"
          rows="5"
        />
        <div class="d-flex justify-content-end mt-1">
          <b-button
            variant="link"
            size="sm"
            data-test-id="reset-synthesis-prompt"
            @click="pipeline.synthesisPrompt = ''"
          >
            {{ $t('reset-to-default') }}
          </b-button>
        </div>
      </b-form-group>

      <div class="d-flex justify-content-end">
        <b-button
          variant="primary"
          type="submit"
          data-test-id="submit"
          :disabled="processing || stepsState === false"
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
  processing: { type: Boolean, default: false },
})

const emit = defineEmits(['submit'])

const pipeline = reactive({
  handle: '',
  name: '',
  steps: [],
  stepPrompt: '',
  synthesisPrompt: '',
  synthesisModel: '',
  tokenBudget: 0,
})

watch(() => props.value, (v) => {
  if (!v || !v.handle) return
  pipeline.handle = v.handle
  pipeline.name = v.name || ''
  pipeline.steps = (v.steps || []).map(s => ({ worker: s.worker || '', instruction: s.instruction || '' }))
  pipeline.stepPrompt = v.stepPrompt || ''
  pipeline.synthesisPrompt = v.synthesisPrompt || ''
  pipeline.synthesisModel = v.synthesisModel || ''
  pipeline.tokenBudget = v.tokenBudget || 0
}, { immediate: true, deep: true })

// минимум два шага; повтор работника допустим
const stepsState = computed(() => {
  const filled = pipeline.steps.filter(s => s.worker)
  if (filled.length === 0) return null
  return filled.length >= 2
})

function submit () {
  if (stepsState.value === false) return
  emit('submit', JSON.parse(JSON.stringify(pipeline)))
}
</script>
