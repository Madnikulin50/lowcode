<template>
  <Wrap v-bind="$props">
    <div class="h-100 overflow-auto p-2">
      <div v-if="isProcessing" class="d-flex align-items-center justify-content-center h-100">
        <span class="spinner-border" />
      </div>
      <div v-else-if="error" class="alert alert-warning mb-0">
        {{ error }}
      </div>
      <div v-else-if="!pages.length" class="text-secondary">
        Текст ещё не извлечён — дождитесь подготовки документов.
      </div>
      <template v-else>
        <div class="d-flex gap-3 mb-2 small text-secondary">
          <span>Документов: {{ documents.length }}</span>
          <span>Страниц: {{ pages.length }}</span>
          <span v-if="garbledCount" class="text-warning">Битый текст заменён: {{ garbledCount }}</span>
          <span v-if="emptyCount" class="text-danger">Без текста: {{ emptyCount }}</span>
          <button type="button" class="btn btn-sm btn-outline-secondary ms-auto" @click="load">
            Обновить
          </button>
        </div>
        <table class="table table-sm table-hover align-middle mb-0">
          <thead class="sticky-top bg-body">
            <tr>
              <th style="width: 8rem">Файл</th>
              <th style="width: 4rem">Стр.</th>
              <th style="width: 7rem">Источник</th>
              <th style="width: 9rem">Качество</th>
              <th>Фрагмент текста</th>
            </tr>
          </thead>
          <tbody>
            <template v-for="(p, i) in pages" :key="i">
              <tr role="button" @click="expanded = expanded === i ? -1 : i">
                <td class="small">{{ fileName(p.fileId) }}</td>
                <td>{{ p.page }}</td>
                <td>
                  <span class="badge" :class="p.source === 'ocr' ? 'text-bg-info' : 'text-bg-light border'">
                    {{ p.source === 'ocr' ? 'OCR' : 'текст' }}
                  </span>
                </td>
                <td>
                  <span class="badge" :class="qualityClass(p.quality)">{{ qualityLabel(p.quality) }}</span>
                </td>
                <td class="small text-secondary" style="white-space: pre-wrap">{{ p.preview }}</td>
              </tr>
              <tr v-if="expanded === i">
                <td colspan="5">
                  <pre class="small bg-body-tertiary p-2 rounded mb-0" style="white-space: pre-wrap; max-height: 24rem; overflow: auto">{{ p.text }}</pre>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
      </template>
    </div>
  </Wrap>
</template>

<script setup>
import { ref, computed, watch } from 'vue'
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

const { processing, isProcessing, options } = usePageBlockBase(props, {})

const documents = ref([])
const pages = ref([])
const error = ref('')
const expanded = ref(-1)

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

const garbledCount = computed(() => pages.value.filter(p => p.quality === 'garbled_replaced').length)
const emptyCount = computed(() => pages.value.filter(p => p.quality === 'empty').length)

const fileName = (fileId) => {
  const doc = documents.value.find(d => d.fileId === fileId)
  if (!doc?.path) return fileId
  const parts = String(doc.path).split('/')
  return parts[parts.length - 1]
}

const qualityLabel = (q) => ({
  ok: 'нормально',
  garbled_replaced: 'битый текст заменён',
  empty: 'текста нет',
}[q] || q)

const qualityClass = (q) => ({
  ok: 'text-bg-success',
  garbled_replaced: 'text-bg-warning',
  empty: 'text-bg-danger',
}[q] || 'text-bg-light')

async function load () {
  error.value = ''
  if (!kitId.value) {
    error.value = 'Откройте запись комплекта ПТО'
    return
  }
  processing.value = true
  try {
    const res = await fetch(withNamespaceID(`${agentBase.value}/kits/${encodeURIComponent(kitId.value)}/extraction`, props.namespace?.namespaceID), {
      headers: { Accept: 'application/json', ...authHeaders() },
      credentials: 'same-origin',
    })
    if (!res.ok) {
      error.value = `Не удалось загрузить извлечение (HTTP ${res.status})`
      return
    }
    const data = await res.json()
    documents.value = data.documents || []
    pages.value = data.pages || []
  } catch (e) {
    error.value = 'Агент ПТО недоступен'
  } finally {
    processing.value = false
  }
}

watch(kitId, load, { immediate: true })
</script>
