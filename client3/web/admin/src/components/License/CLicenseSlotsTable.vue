<template>
  <div class="card">
    <div class="card-header d-flex align-items-center justify-content-between">
      <span>{{ $t('licensePage.slots.title') }}</span>
      <input
        v-model="slotQuery"
        class="form-control form-control-sm w-auto"
        :placeholder="$t('licensePage.slots.queryPlaceholder')"
        @input="load"
      >
    </div>
    <div class="card-body p-0">
      <table class="table table-hover mb-0">
        <thead>
          <tr>
            <th>{{ $t('licensePage.slots.columns.slug') }}</th>
            <th>{{ $t('licensePage.slots.columns.name') }}</th>
            <th>{{ $t('licensePage.slots.columns.enabled') }}</th>
            <th>{{ $t('licensePage.slots.columns.reserved') }}</th>
            <th>{{ $t('licensePage.slots.columns.usable') }}</th>
            <th />
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="ns in items"
            :key="ns.namespaceID"
          >
            <td><code>{{ ns.slug }}</code></td>
            <td>{{ ns.name }}</td>
            <td>
              <span
                class="badge"
                :class="ns.enabled ? 'bg-success' : 'bg-secondary'"
              >{{ ns.enabled ? '✓' : '—' }}</span>
            </td>
            <td>
              <span
                class="badge"
                :class="ns.reserved ? 'bg-primary' : 'bg-light text-dark'"
              >{{ ns.slotKey || (ns.reserved ? '#' : '—') }}</span>
            </td>
            <td>
              <span
                class="badge"
                :class="ns.usable ? 'bg-success' : 'bg-warning text-dark'"
              >{{ ns.usable ? '✓' : (ns.reasonCode || '—') }}</span>
            </td>
            <td class="text-end">
              <button
                v-if="canAssign && !ns.reserved"
                type="button"
                class="btn btn-outline-primary btn-sm"
                @click="setSlot(ns, true)"
              >
                {{ $t('licensePage.slots.reserve') }}
              </button>
              <button
                v-if="canAssign && ns.reserved"
                type="button"
                class="btn btn-outline-danger btn-sm"
                @click="setSlot(ns, false)"
              >
                {{ $t('licensePage.slots.release') }}
              </button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>

<script setup>
// Вкладка «Слоты пространств» лицензии (specs/010): таблица резервов,
// ручное назначение/снятие с подтверждением.
defineOptions({ i18nOptions: { namespaces: ['system.license'] } })

import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { licenseErrorText } from './licenseError'

const { t } = useI18n()
const SystemAPI = window.__SystemAPI

const props = defineProps({
  canAssign: { type: Boolean, default: false },
  refreshKey: { type: Number, default: 0 },
})
const emit = defineEmits(['error', 'changed'])

const slotQuery = ref('')
const items = ref([])

async function load () {
  try {
    const out = await SystemAPI.licenseNamespaces({ query: slotQuery.value || undefined })
    items.value = out.items || []
  } catch (e) {
    emit('error', licenseErrorText(t, e) || e.message)
  }
}

async function setSlot (ns, reserved) {
  if (!reserved && !window.confirm(t('licensePage.slots.releaseConfirm', { slug: ns.slug }))) return
  try {
    await SystemAPI.licenseNamespaceReserve({ namespaceID: ns.namespaceID, reserved })
    await load()
    emit('changed')
  } catch (e) {
    emit('error', licenseErrorText(t, e) || e.message)
  }
}

watch(() => props.refreshKey, () => load())
defineExpose({ load })
</script>
