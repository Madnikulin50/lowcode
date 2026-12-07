<template>
  <div class="mb-3">
    <label class="form-label text-primary">Поле с идентификатором комплекта</label>
    <input
      v-model="options.kitIdField"
      type="text"
      class="form-control"
      placeholder="kit_id"
    >
    <small class="text-muted d-block mb-1">Поле текущей записи со значением kitId; пусто — ID записи.</small>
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
