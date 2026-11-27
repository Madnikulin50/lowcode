// Модули пространства backup-verify (ТЗ §5.4). Секреты — kind Secret
// (шифрование на сервере; основное хранилище — vault платформы, А2).
import { field, selectOptions, recordRel, numberField, boolSwitch, dateField } from '../../backup/compose/helpers.mjs'

const opt = (...pairs) => selectOptions(pairs.map(([value, label]) => [value, label]))

export function systemFields (m) {
  return [
    field('handle', 'Handle', 'String'),
    field('name', 'Название', 'String'),
    field('type', 'Тип', 'Select', { options: opt(['veeam', 'Veeam'], ['acronis', 'Acronis'], ['rubrik', 'Rubrik'], ['rubackup', 'RuBackup'], ['tivoli', 'Tivoli (ISP)'], ['storage', 'Файловое хранилище'], ['filecloud', 'Файловое облако']) }),
    field('vendor', 'Вендор облака', 'Select', { options: opt(['nextcloud', 'Nextcloud'], ['owncloud', 'Owncloud'], ['yandex360', 'Яндекс 360 для бизнеса'], ['r7disk', 'Р7-Диск']) }),
    field('access_mode', 'Режим доступа', 'Select', { options: opt(['api', 'REST API'], ['storage', 'Прямое чтение хранилища']) }),
    field('url', 'API endpoint', 'String'),
    field('storage_uri', 'URI хранилища', 'String'),
    field('storage_format', 'Формат', 'Select', { options: opt(['auto', 'auto'], ['targz', 'tar.gz'], ['zip', 'zip'], ['restic', 'restic'], ['kopia', 'kopia'], ['vzdump', 'vzdump (Proxmox)']) }),
    recordRel('credential', 'Учётные данные', m.credentials, 'name', ['handle', 'name']),
    field('executor_host', 'Executor-хост', 'String'),
    field('version', 'Версия', 'String'),
    dateField('last_check_at', 'Проверено'),
    field('last_check_status', 'Статус проверки', 'Select', { options: opt(['ok', 'ok'], ['failed', 'failed']) }),
    field('last_check_error', 'Ошибка проверки', 'String', { multiLine: true }),
    field('notes', 'Примечания', 'String', { multiLine: true }),
  ]
}

export function credentialFields () {
  return [
    field('handle', 'Handle', 'String'),
    field('name', 'Название', 'String'),
    field('type', 'Тип', 'Select', { options: opt(['token', 'token'], ['oauth', 'oauth'], ['userpass', 'userpass'], ['apikey', 'apikey'], ['smb', 'smb']) }),
    field('username', 'Логин', 'String'),
    field('password', 'Пароль / секрет (kind Secret — шифруется на сервере)', 'Secret'),
    dateField('last_check_at', 'Проверено'),
  ]
}

export function objectFields (m) {
  return [
    recordRel('system', 'Система РК', m.systems, 'name', ['name', 'type']),
    field('external_id', 'External ID / путь копии', 'String'),
    field('name', 'Название', 'String'),
    field('kind', 'Вид', 'Select', { options: opt(['vm', 'VM'], ['host', 'Хост'], ['fileset', 'Файловый набор'], ['share', 'Шара'], ['database', 'БД'], ['application', 'Приложение'], ['saas', 'SaaS/облако'], ['other', 'Прочее']) }),
    field('policy_name', 'Политика (в системе РК)', 'String'),
    field('last_snapshot_id', 'Последний снапшот (ext)', 'String'),
    dateField('last_snapshot_at', 'Время снапшота'),
    boolSwitch('check_enabled', 'Контент-проверки по расписанию'),
    field('check_cron', 'Cron проверок', 'String'),
    field('check_profile', 'Профиль', 'Select', { options: opt(['quick', 'quick'], ['full', 'full']) }),
    field('check_mode', 'Режим', 'Select', { options: opt(['auto', 'auto'], ['api', 'api'], ['storage', 'storage']) }),
    recordRel('check_scenario', 'Сценарий проверки', m.scenarios, 'name', ['handle', 'name']),
    boolSwitch('drill_enabled', 'Учения по расписанию'),
    field('drill_cron', 'Cron учений', 'String'),
    recordRel('drill_scenario', 'Сценарий учения', m.scenarios, 'name', ['handle', 'name']),
    numberField('target_rto_sec', 'Целевой RTO, сек'),
    dateField('last_check_at', 'Последняя проверка'),
    field('last_check_status', 'Статус', 'Select', { options: opt(['clean', 'clean'], ['infected', 'infected'], ['encrypted', 'encrypted'], ['corrupt', 'corrupt'], ['suspicious', 'suspicious'], ['mixed', 'mixed'], ['unknown', 'unknown'], ['failed', 'failed']) }),
  ]
}

export function scenarioFields () {
  return [
    field('handle', 'Handle', 'String'),
    field('name', 'Название', 'String'),
    field('kind', 'Вид', 'Select', { options: opt(['check', 'Проверка'], ['drill', 'Учение']) }),
    field('applies_to', 'Применимость', 'String'),
    field('params_json', 'Параметры (JSON)', 'String', { multiLine: true }),
    field('success_criteria', 'Критерий успеха', 'String', { multiLine: true }),
    numberField('target_rto_sec', 'Целевой RTO, сек'),
    boolSwitch('enabled', 'Включён'),
  ]
}

export function canaryFields (m) {
  return [
    recordRel('object', 'Объект защиты', m.protected_objects, 'name', ['name']),
    field('path', 'Путь внутри копии', 'String'),
    field('expected_sha256', 'Эталон sha256', 'String'),
    field('status', 'Статус', 'Select', { options: opt(['ok', 'ok'], ['missing', 'missing'], ['mismatch', 'mismatch']) }),
  ]
}

const counter = (name, label) => numberField(name, label)

export function checkFields (m) {
  return [
    recordRel('object', 'Объект защиты', m.protected_objects, 'name', ['name']),
    recordRel('scenario', 'Сценарий', m.scenarios, 'name', ['handle']),
    field('kind', 'Вид', 'Select', { options: opt(['content', 'Контент'], ['drill', 'Учение'], ['canary', 'Канарейки']) }),
    field('access_mode', 'Режим', 'Select', { options: opt(['api', 'api'], ['storage', 'storage']) }),
    field('status', 'Статус', 'Select', { options: opt(['pending', 'pending'], ['running', 'running'], ['completed', 'completed'], ['failed', 'failed']) }),
    field('verdict', 'Вердикт', 'Select', { options: opt(['clean', 'clean'], ['infected', 'infected'], ['encrypted', 'encrypted'], ['corrupt', 'corrupt'], ['suspicious', 'suspicious'], ['mixed', 'mixed'], ['unknown', 'unknown']) }),
    dateField('started_at', 'Начало'),
    dateField('finished_at', 'Завершение'),
    numberField('duration_sec', 'Длительность, сек'),
    numberField('rto_sec', 'Фактический RTO, сек'),
    numberField('target_rto_sec', 'Целевой RTO, сек'),
    counter('files_total', 'Файлов всего'),
    counter('files_scanned', 'Проверено'),
    counter('files_infected', 'Infected'),
    counter('files_encrypted', 'Encrypted'),
    counter('files_suspicious', 'Suspicious'),
    counter('files_corrupt', 'Corrupt'),
    counter('files_skipped', 'Пропущено'),
    field('drill_sandbox', 'Песочница', 'Select', { options: opt(['container', 'container'], ['qemu', 'qemu (фаза 2)']) }),
    boolSwitch('drill_boot_ok', 'Загрузка успешна'),
    field('agent_job', 'Job ID агента', 'String'),
    field('error', 'Ошибка', 'String', { multiLine: true }),
    field('log', 'Лог', 'String', { multiLine: true }),
    field('triggered_by', 'Запуск', 'Select', { options: opt(['manual', 'Вручную'], ['cron', 'Расписание']) }),
  ]
}

export function findingFields (m) {
  return [
    recordRel('check', 'Проверка', m.checks, 'kind', ['kind']),
    recordRel('object', 'Объект защиты', m.protected_objects, 'name', ['name']),
    field('severity', 'Severity', 'Select', { options: opt(['critical', 'critical'], ['high', 'high'], ['medium', 'medium'], ['low', 'low']) }),
    field('category', 'Категория', 'Select', { options: opt(['virus', 'virus'], ['ransomware', 'ransomware'], ['corrupt', 'corrupt'], ['suspicious', 'suspicious'], ['canary_missing', 'canary_missing'], ['canary_mismatch', 'canary_mismatch'], ['auth_failed', 'auth_failed'], ['unreachable', 'unreachable'], ['mode_mismatch', 'mode_mismatch'], ['rto_exceeded', 'rto_exceeded']) }),
    field('path', 'Путь', 'String'),
    field('signature', 'Сигнатура / причина', 'String'),
    field('detail', 'Детали', 'String', { multiLine: true }),
    field('evidence', 'Свидетельство', 'String', { multiLine: true }),
    boolSwitch('acknowledged', 'Квитировано'),
  ]
}

export function agentFields () {
  return [
    field('name', 'Имя', 'String'),
    field('url', 'URL', 'String'),
    field('hostname', 'Хост', 'String'),
    field('capabilities', 'Capabilities', 'String'),
    field('status', 'Статус', 'Select', { options: opt(['online', 'online'], ['offline', 'offline']) }),
    dateField('last_seen', 'Виден'),
  ]
}

// Порядок важен: Record-поля ссылаются на ранее созданные модули
// (protected_objects → scenarios, checks → objects/scenarios и т.д.).
export const moduleDefs = [
  { name: 'Системы РК', handle: 'systems', fields: systemFields },
  { name: 'Учётные данные', handle: 'credentials', fields: credentialFields },
  { name: 'Сценарии', handle: 'scenarios', fields: scenarioFields },
  { name: 'Объекты защиты', handle: 'protected_objects', fields: objectFields },
  { name: 'Канарейки', handle: 'canaries', fields: canaryFields },
  { name: 'Проверки', handle: 'checks', fields: checkFields },
  { name: 'Находки', handle: 'findings', fields: findingFields },
  { name: 'Агенты', handle: 'agents', fields: agentFields },
]
