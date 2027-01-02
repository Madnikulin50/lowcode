// Hand-written helpers лицензионных ошибок для compose webapp
// (specs/010-namespace-agent-licensing, contracts/ui-and-i18n.md §3.2).
// Plain JS + JSDoc. Ключи — namespace licenseErrors.* в license.yaml.

// // Извлекает стабильный машинный код лицензионной ошибки из отклонённого
// промиса API-клиента.
//
// @param {unknown} err
// @returns {string} код причины или ''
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

// // Истинно для ошибок, которые должны показать полноэкранный экран
// блокировки пространства (коды пространства/глобальные коды лицензии).
//
// @param {unknown} err
// @returns {boolean}
export function isNamespaceLicenseError (err) {
  const code = licenseCodeFromError(err)
  if (!code) return false
  return code === 'namespace_not_licensed' ||
    code === 'namespace_quota_exceeded' ||
    code === 'namespace_slug_not_licensed' ||
    code === 'license_missing' ||
    code === 'license_expired' ||
    code === 'binding_mismatch' ||
    code === 'binding_source_unavailable' ||
    code === 'license_revision_rollback' ||
    code === 'license_signature_invalid' ||
    code === 'license_schema_invalid' ||
    code === 'license_key_unknown' ||
    code === 'license_verifier_unconfigured'
}

// // Локализованный текст лицензионной ошибки с fallback на licenseErrors.unknown.
//
// @param {(key:string, fallback?:string) => string} t функция $t
// @param {unknown} err
// @returns {string}
export function translateLicenseError (t, err) {
  const code = licenseCodeFromError(err)
  if (!code) return ''
  return t(`licenseErrors.${code}`, t('licenseErrors.unknown'))
}
