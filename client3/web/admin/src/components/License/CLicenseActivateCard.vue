<template>
  <div class="card mb-3">
    <div class="card-header">
      {{ $t('licensePage.activate.title') }}
    </div>
    <div class="card-body">
      <div class="mb-3">
        <label class="form-label">{{ $t('licensePage.activate.tokenLabel') }}</label>
        <textarea
          v-model="token"
          class="form-control font-monospace"
          rows="6"
          :placeholder="$t('licensePage.activate.tokenPlaceholder')"
        />
        <input
          ref="fileInput"
          type="file"
          class="d-none"
          accept=".lic,.txt"
          @change="onFile"
        >
        <button
          type="button"
          class="btn btn-outline-secondary btn-sm mt-2"
          @click="$refs.fileInput.click()"
        >
          {{ $t('licensePage.activate.fileButton') }}
        </button>
      </div>

      <div class="mb-3">
        <label class="form-label">{{ $t('licensePage.activate.serialConfirmLabel') }}</label>
        <input
          v-model="serialConfirm"
          class="form-control"
          :placeholder="$t('licensePage.activate.serialConfirmPlaceholder')"
        >
      </div>

      <div class="d-flex gap-2">
        <button
          type="button"
          class="btn btn-outline-primary"
          :disabled="!token || activating"
          @click="precheck"
        >
          {{ $t('licensePage.activate.precheck') }}
        </button>
        <button
          type="button"
          class="btn btn-primary"
          :disabled="!canActivate"
          @click="activate"
        >
          {{ $t('licensePage.activate.activate') }}
        </button>
      </div>

      <div
        v-if="precheckResult"
        class="mt-3"
      >
        <div
          v-if="precheckResult.valid && precheckResult.canActivate"
          class="alert alert-success mb-0"
        >
          {{ $t('licensePage.activate.precheckOk') }}
          <span
            v-if="precheckResult.stateIfActivated"
            class="ms-2"
          >→ {{ precheckResult.stateIfActivated }}</span>
        </div>
        <div
          v-else
          class="alert alert-warning mb-0"
        >
          <p class="mb-1">
            {{ precheckResult.message || licenseErrorText(t, precheckResult) }}
          </p>
          <ul
            v-if="precheckResult.conflicts && precheckResult.conflicts.length"
            class="mb-0"
          >
            <li
              v-for="(c, i) in precheckResult.conflicts"
              :key="i"
            >
              {{ c.namespaceID || '—' }} {{ c.slug }}: {{ c.code }} ({{ c.reasonCode }})
            </li>
          </ul>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
// Вкладка «Активация» лицензии (specs/010): токен/файл, serialConfirm,
// precheck с конфликтами, активация с подтверждением.
defineOptions({ i18nOptions: { namespaces: ['system.license'] } })

import { ref, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { licenseErrorText } from './licenseError'

const { t } = useI18n()
const SystemAPI = window.__SystemAPI

const props = defineProps({
  canActivatePerm: { type: Boolean, default: false },
})
const emit = defineEmits(['activated'])

const token = ref('')
const serialConfirm = ref('')
const activating = ref(false)
const precheckResult = ref(null)

const canActivate = computed(() => !!props.canActivatePerm && (!precheckResult.value || precheckResult.value.canActivate))

function onFile (ev) {
  const f = ev.target.files && ev.target.files[0]
  if (!f) return
  const reader = new FileReader()
  reader.onload = () => {
    token.value = String(reader.result || '').trim()
    precheckResult.value = null
  }
  reader.readAsText(f)
}

async function precheck () {
  precheckResult.value = null
  try {
    precheckResult.value = await SystemAPI.licensePrecheck({ token: token.value.trim(), serialConfirm: serialConfirm.value.trim() || undefined })
  } catch (e) {
    precheckResult.value = { valid: false, canActivate: false, message: licenseErrorText(t, e) || e.message }
  }
}

async function activate () {
  if (!window.confirm(t('licensePage.activate.activate') + '?')) return
  activating.value = true
  try {
    await SystemAPI.licenseActivate({ token: token.value.trim(), serialConfirm: serialConfirm.value.trim() || undefined })
    precheckResult.value = null
    token.value = ''
    emit('activated')
  } catch (e) {
    precheckResult.value = { valid: false, canActivate: false, message: licenseErrorText(t, e) || e.message }
  } finally {
    activating.value = false
  }
}

defineExpose({ refresh: () => { precheckResult.value = null } })
</script>
