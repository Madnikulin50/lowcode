// Состояние доступа к меню «Лицензия» в admin webapp (specs/010).
// Серверные permissions из licenseStatus опрашиваются при загрузке
// приложения и раз в 60 с; пункт меню виден только при permissions.read.

import { ref } from 'vue'

export const canReadLicenseMenu = ref(false)

let timer = null
let loading = null

export function stopLicenseMenuRefresh () {
  if (timer) {
    clearInterval(timer)
    timer = null
  }
}

/**
 * Загружает licenseStatus и обновляет canReadLicenseMenu; ставит
 * интервальный опрос 60 с. Безопасен для повторных вызовов.
 *
 * @param {$SystemAPI} systemAPI клиент API
 */
export function refreshLicenseMenuAccess (systemAPI) {
  if (!systemAPI || typeof systemAPI.licenseStatus !== 'function') return
  if (loading) return loading

  const load = async () => {
    try {
      const st = await systemAPI.licenseStatus()
      canReadLicenseMenu.value = !!(st && st.permissions && st.permissions.read)
    } catch (e) {
      // Статус недоступен (сеть/401) — пункт меню не показываем.
      canReadLicenseMenu.value = false
    }
  }

  loading = load().finally(() => { loading = null })
  if (!timer) {
    timer = setInterval(load, 60000)
  }
  return loading
}
