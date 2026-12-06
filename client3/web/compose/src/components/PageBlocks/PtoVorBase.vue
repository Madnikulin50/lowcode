<template>
  <Wrap v-bind="$props">
    <div class="h-100 overflow-auto p-2">
      <div v-if="isProcessing" class="d-flex align-items-center justify-content-center h-100">
        <span class="spinner-border" />
      </div>
      <div v-else-if="error" class="alert alert-warning mb-0">
        {{ error }}
      </div>
      <div v-else-if="processingRemote" class="d-flex align-items-center gap-2 text-secondary">
        <span class="spinner-border spinner-border-sm" />
        Обработка в работе — ВОР появится по завершении.
      </div>
      <div v-else-if="!rows.length" class="text-secondary">
        {{ $t('ptoVor.empty', 'Строки ВОР ещё не рассчитаны') }}
      </div>
      <table v-else class="table table-sm table-hover align-middle mb-0">
        <thead class="sticky-top bg-body">
          <tr>
            <th style="width: 3rem">№</th>
            <th>{{ $t('ptoVor.position') }}</th>
            <th style="width: 8rem">{{ $t('ptoVor.section') }}</th>
            <th style="width: 9rem" class="text-end">{{ $t('ptoVor.quantity') }}</th>
            <th style="width: 6rem">{{ $t('ptoVor.unit') }}</th>
            <th v-if="options.showBasis">{{ $t('ptoVor.basis') }}</th>
            <th style="width: 11rem">{{ $t('ptoVor.status') }}</th>
            <th v-if="options.showChecks" style="width: 30%">{{ $t('ptoVor.checks') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(row, i) in rows" :key="row.id || i">
            <td>{{ i + 1 }}</td>
            <td>{{ row.name || row.id }}</td>
            <td>{{ row.section }}</td>
            <td class="text-end font-monospace">
              <span v-if="usesProjectQuantity(row)" class="badge text-bg-light border">{{ projectQuantity(row) }} · {{ $t('ptoVor.byPD') }}</span>
              <template v-else>{{ row.quantity ?? '—' }}</template>
            </td>
            <td>{{ row.unit }}</td>
            <td v-if="options.showBasis" class="small text-secondary">
              {{ basisOf(row) }}
            </td>
            <td>
              <span class="badge" :class="statusClass(row)">{{ statusLabel(row) }}</span>
            </td>
            <td v-if="options.showChecks" class="small text-secondary">
              {{ (row.checks || []).join('; ') }}
            </td>
          </tr>
        </tbody>
      </table>
      <div v-if="summary" class="small text-secondary mt-2">{{ summary }}</div>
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

const rows = ref([])
const summary = ref('')
const error = ref('')
const processingRemote = ref(false)

const kitId = computed(() => {
  const field = options.value.kitIdField
  if (field && props.record?.values) {
    const v = props.record.values[field]
    if (v) return String(v)
  }
  return props.record?.recordID ? String(props.record.recordID) : ''
})

const agentBase = computed(() => {
  const fallback = `${window.CortezaAPI || ''}/compose/pto`
  return (options.value.agentUrl || fallback).replace(/\/$/, '')
})

const authHeaders = () => {
  const token = window.__auth?.accessTokenFn?.() || ''
  return token ? { Authorization: `Bearer ${token}` } : {}
}

const statusLabel = (row) => ({
  confirmed: 'Подтверждено',
  preliminary: 'Предварительно',
  insufficient_data: 'Нет данных',
}[row.status] || row.status || '—')

const statusClass = (row) => ({
  confirmed: 'text-bg-success',
  preliminary: 'text-bg-warning',
  insufficient_data: 'text-bg-secondary',
}[row.status] || 'text-bg-light')

const usesProjectQuantity = (row) => !!(row.projectDocumentQuantity && row.quantityAccounting?.includedInQuantity !== false)
const projectQuantity = (row) => row.projectDocumentQuantity?.value

const basisOf = (row) => {
  const parts = []
  if (row.operationReference?.title) parts.push(row.operationReference.title)
  if (row.calculationReference?.title) parts.push(row.calculationReference.title)
  const refs = row.sourceRefs || []
  if (refs.length) parts.push(refs.map(r => `стр. ${r.page}`).join(', '))
  return parts.join(' · ')
}

async function load () {
  error.value = ''
  rows.value = []
  summary.value = ''
  if (!kitId.value) {
    error.value = 'Откройте запись комплекта ПТО'
    return
  }
  processing.value = true
  try {
    const res = await fetch(`${agentBase.value}/kits/${encodeURIComponent(kitId.value)}/vor.json`, {
      headers: { Accept: 'application/json', ...authHeaders() },
      credentials: 'same-origin',
    })
    if (!res.ok) {
      error.value = `Не удалось загрузить ВОР (HTTP ${res.status})`
      return
    }
    const data = await res.json()
    processingRemote.value = !!data.processing
    rows.value = data.rows || []
    summary.value = data.chief?.summary || ''
  } catch (e) {
    error.value = 'Не удалось загрузить ВОР'
  } finally {
    processing.value = false
  }
}

watch(kitId, load, { immediate: true })
</script>
