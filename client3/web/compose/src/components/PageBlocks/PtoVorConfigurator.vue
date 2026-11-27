<template>
  <div class="mb-3">
    <label class="form-label text-primary">{{ $t('ptoVor.kitIdField') }}</label>
    <input
      v-model="options.kitIdField"
      type="text"
      class="form-control"
      :placeholder="$t('ptoVor.kitIdFieldPlaceholder')"
    >
    <small class="text-muted d-block mb-1">{{ $t('ptoVor.kitIdFieldHelp') }}</small>
  </div>
  <div class="mb-3">
    <label class="form-label text-primary">{{ $t('ptoVor.agentUrl') }}</label>
    <input
      v-model="options.agentUrl"
      type="text"
      class="form-control"
      placeholder="/pto"
    >
    <small class="text-muted d-block mb-1">{{ $t('ptoVor.agentUrlHelp') }}</small>
  </div>
  <div class="d-flex gap-3 mb-3">
    <div class="form-check">
      <input
        id="pto-vor-basis"
        v-model="options.showBasis"
        type="checkbox"
        class="form-check-input"
      >
      <label for="pto-vor-basis" class="form-check-label">{{ $t('ptoVor.showBasis') }}</label>
    </div>
    <div class="form-check">
      <input
        id="pto-vor-checks"
        v-model="options.showChecks"
        type="checkbox"
        class="form-check-input"
      >
      <label for="pto-vor-checks" class="form-check-label">{{ $t('ptoVor.showChecks') }}</label>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue'

const props = defineProps({
  block: { type: Object, required: true },
  namespace: { type: Object, required: true },
  page: { type: Object, required: true },
})

const emit = defineEmits(['change'])

const options = computed({
  get: () => props.block.options,
  set: (value) => emit('change', { ...props.block, options: value }),
})
</script>
