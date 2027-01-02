<template>
  <div
    v-if="visible"
    class="license-banner alert mb-0 rounded-0"
    :class="alertClass"
    role="alert"
  >
    <div class="container-xl d-flex align-items-center justify-content-between">
      <span>{{ message }}</span>
      <button
        type="button"
        class="btn-close"
        :aria-label="$t('label.close')"
        @click="dismissed = true"
      />
    </div>
  </div>
</template>

<script setup>
// Баннер состояния лицензии в compose webapp (specs/010, FR-041):
// warn-нарушения, приближение истечения, grace и блокировки. Опрос статуса
// каждые 60 с + при возврате на вкладку.

import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { useNsI18n } from 'corteza-lib/vue/dist'

defineOptions({ i18nOptions: { namespaces: ['license'] } })

const t = useNsI18n()

const status = ref(null)
const dismissed = ref(false)
let timer = null

const visible = computed(() => {
  if (dismissed.value || !status.value) return false
  const s = status.value
  if (s.observedCode === 'license_grace_active' && s.graceUntil) return true
  if (s.expiringSoon && s.expiresAt) return true
  if (s.state === 'expired' || s.state === 'invalid' || s.state === 'binding_mismatch') return true
  if (s.mode === 'warn' && s.details && s.details.warn &&
      (s.details.warn.namespaceViolations > 0 || s.details.warn.agentViolations > 0)) return true
  return false
})

const alertClass = computed(() => {
  const s = status.value
  if (!s) return 'alert-warning'
  if (s.state === 'expired' || s.state === 'invalid' || s.state === 'binding_mismatch') return 'alert-danger'
  return 'alert-warning'
})

const message = computed(() => {
  const s = status.value
  if (!s) return ''
  if (s.observedCode === 'license_grace_active' && s.graceUntil) {
    return t('banner.grace', { until: s.graceUntil })
  }
  if (s.expiringSoon && s.expiresAt) {
    return t('banner.expiring', { at: s.expiresAt })
  }
  if (s.mode === 'warn') {
    return t('banner.warn')
  }
  return t('banner.blocked')
})

async function load () {
  try {
    const api = window.Corteza?.SystemAPI || (window.$SystemAPI)
    if (!api || typeof api.licenseStatus !== 'function') return
    status.value = await api.licenseStatus()
  } catch (e) {
    // Статус недоступен — баннер не показываем.
  }
}

function onVisible () {
  if (document.visibilityState === 'visible') load()
}

onMounted(() => {
  load()
  timer = setInterval(load, 60000)
  document.addEventListener('visibilitychange', onVisible)
})

onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
  document.removeEventListener('visibilitychange', onVisible)
})
</script>
