// Hand-written helpers лицензионных ошибок для admin webapp
// (specs/010-namespace-agent-licensing, contracts/ui-and-i18n.md §1.3).
// Plain JS + JSDoc: в client3/web/admin/src нет .ts файлов.

// Извлекает стабильный машинный код лицензионной ошибки из отклонённого
// промиса API-клиента. Понимает объект meta.code (HTTP 200-конверт, 4xx/5xx)
// и строковый error. Возвращает код причины или пустую строку.
export function licenseCodeFromError (err) {
  if (!err) return ''
  if (typeof err === 'string') return err
  const meta = err.meta || (err.error && err.error.meta)
  if (meta && typeof meta.code === 'string') return meta.code
  if (err.response && err.response.data && err.response.data.error) {
    const e = err.response.data.error
    if (e && e.meta && typeof e.meta.code === 'string') return e.meta.code
  }
  return ''
}

// Локализованный текст лицензионной ошибки. Ключи — licenseErrors.code в
// locale/*/corteza-webapp-admin/system.license.yaml, fallback — unknown.
// t — функция i18n, err — отклонённый промис API.
export function licenseErrorText (t, err) {
  const code = licenseCodeFromError(err)
  if (!code) return ''
  return t(`licenseErrors.${code}`, t('licenseErrors.unknown'))
}
