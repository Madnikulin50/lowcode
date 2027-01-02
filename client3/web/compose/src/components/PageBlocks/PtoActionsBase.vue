<template>
  <Wrap v-bind="$props">
    <div class="h-100 d-flex flex-column gap-2 p-2">
      <div class="d-flex flex-wrap gap-2">
        <button
          type="button"
          class="btn btn-primary"
          :disabled="busy || !kitId"
          @click="restart"
        >
          <span v-if="busy === 'restart'" class="spinner-border spinner-border-sm me-1" />
          Перезапустить обработку
        </button>
        <button
          type="button"
          class="btn btn-outline-primary"
          :disabled="busy === 'xlsx' || !kitId"
          @click="downloadXlsx"
        >
          <span v-if="busy === 'xlsx'" class="spinner-border spinner-border-sm me-1" />
          Скачать ВОР (Excel)
        </button>
      </div>
      <div v-if="notice" class="alert alert-success mb-0 py-2">
        {{ notice }}
      </div>
      <div v-if="error" class="alert alert-warning mb-0 py-2">
        {{ error }}
      </div>
      <div class="small text-secondary">
        Перезапуск ставит новое задание по последнему манифесту комплекта.
        Сохранённые ответы моделей привязаны к заданию и будут запрошены заново.
      </div>
    </div>
  </Wrap>
</template>

<script setup>
import { ref, computed } from 'vue'
import { usePageBlockBase } from './usePageBlockBase'
import Wrap from './Wrap/index.js'

const props = defineProps({
  blockIndex: { type: Number, default: -1 },
  namespace: { type: Object, required: true },
  page: { type: Object, required: true },
  blocks: { type: Array, default: () => [] },
  block: { type: Object, required: true },
  module: { type: Object, required: false, default: undefined },
  record: { type: Object, required: false, default: undefined },
  mode: { type: String, required: false, default: '' },
  editable: { type: Boolean, required: false, default: false },
  resizing: { type: Boolean, required: false, default: false },
  magnified: { type: Boolean, required: false, default: false },
  unsavedBlocks: { type: Set, default: () => new Set() },
  loadingRecord: { type: Boolean, required: false, default: false },
  errors: { type: Object, required: false, default: () => ({}) },
})

const { options } = usePageBlockBase(props, {})

const busy = ref('')
const notice = ref('')
const error = ref('')

const kitId = computed(() => {
  const field = options.value.kitIdField
  if (field && props.record?.values) {
    const v = props.record.values[field]
    if (v) return String(v)
  }
  return props.record?.recordID ? String(props.record.recordID) : ''
})


// Лицензионный query namespaceID текущего пространства (specs/010 US2):
// прокси ПТО требует его на защищённых путях.
function withNamespaceID (url, nsID) {
  const ns = (nsID || '').toString().trim()
  if (!ns) return url
  const sep = url.includes('?') ? '&' : '?'
  return `${url}${sep}namespaceID=${encodeURIComponent(ns)}`
}

const agentBase = computed(() => {
  const fallback = `${window.CortezaAPI || ''}/compose/pto`
  return (options.value.agentUrl || fallback).replace(/\/$/, '')
})

const authHeaders = () => {
  const token = window.__auth?.accessTokenFn?.() || ''
  return token ? { Authorization: `Bearer ${token}` } : {}
}

async function restart () {
  if (!kitId.value) return
  if (!window.confirm('Перезапустить обработку комплекта? Текущее задание будет заменено новым.')) return
  busy.value = 'restart'
  notice.value = ''
  error.value = ''
  try {
    const res = await fetch(withNamespaceID(`${agentBase.value}/kits/${encodeURIComponent(kitId.value)}/restart`, props.namespace?.namespaceID), {
      method: 'POST',
      headers: { Accept: 'application/json', ...authHeaders() },
      credentials: 'same-origin',
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) {
      error.value = `Не удалось перезапустить: ${data.error || res.status}`
      return
    }
    notice.value = `Обработка поставлена в очередь (задание ${data.jobId}). Обновите страницу через минуту, чтобы увидеть ход.`
  } catch (e) {
    error.value = 'Агент ПТО недоступен'
  } finally {
    busy.value = ''
  }
}

async function downloadXlsx () {
  if (!kitId.value) return
  busy.value = 'xlsx'
  notice.value = ''
  error.value = ''
  try {
    const res = await fetch(withNamespaceID(`${agentBase.value}/kits/${encodeURIComponent(kitId.value)}/vor.xlsx`, props.namespace?.namespaceID), {
      headers: authHeaders(),
      credentials: 'same-origin',
    })
    if (!res.ok) {
      error.value = res.status === 404 ? 'ВОР ещё не рассчитана — дождитесь завершения обработки.' : `Ошибка выгрузки (${res.status})`
      return
    }
    const link = document.createElement('a')
    link.href = URL.createObjectURL(await res.blob())
    link.download = `vor-${kitId.value}.xlsx`
    link.click()
    URL.revokeObjectURL(link.href)
  } catch (e) {
    error.value = 'Агент ПТО недоступен'
  } finally {
    busy.value = ''
  }
}
</script>
