// Страницы пространства backup-verify (FR-8.1): дашборд + списки модулей.
import { recordList, recordBlock, metricBlock, metricItem, doughnutChart, pageIcon } from '../../backup/compose/helpers.mjs'

const LIST = [0, 0, 12, 12]

const modulePage = (handle, title, moduleID, fields, extra = {}) => ({
  handle,
  title,
  blocks: [
    recordList(title, LIST, moduleID, fields, extra),
  ],
})

// Record-страницы: карточка с readOnly-полями агента и условной видимостью.
const recordPage = (handle, title, moduleID, fields, extra = {}) => ({
  handle,
  title,
  moduleID: String(moduleID),
  blocks: [
    recordBlock(title, LIST, fields, { hideEmptyFields: true, ...extra }),
  ],
})

export function buildPages ({ modules }) {
  const m = modules
  return [
    {
      handle: 'dashboard',
      title: 'Дашборд',
      blocks: [
        metricBlock('Сводка', [0, 0, 12, 2], [
          metricItem('Систем РК на контроле', m.systems, ''),
          metricItem('Проверок running', m.checks, "status = 'running'"),
          metricItem('Находок без квитирования', m.findings, "acknowledged = '0'"),
          metricItem('Учений с загрузкой ок', m.checks, "drill_boot_ok = '1'"),
        ]),
        doughnutChart('Проверки по вердиктам', 'checks-by-verdict', m.checks, 'verdict'),
        doughnutChart('Находки по severity', 'findings-by-severity', m.findings, 'severity'),
      ],
    },
    modulePage('systems', 'Системы РК', m.systems,
      ['name', 'type', 'access_mode', 'url', 'storage_uri', 'last_check_status', 'last_check_at']),
    recordPage('system', 'Система РК', m.systems,
      ['handle', 'name', 'type', 'vendor', 'access_mode', 'url', 'storage_uri', 'storage_format', 'credential', 'executor_host', 'version', 'last_check_at', 'last_check_status', 'last_check_error', 'notes'],
      { readOnlyFields: ['version', 'last_check_at', 'last_check_status', 'last_check_error'] }),
    modulePage('credentials', 'Учётные данные', m.credentials, ['handle', 'name', 'type', 'username', 'last_check_at']),
    recordPage('credential', 'Учётные данные', m.credentials, ['handle', 'name', 'type', 'username', 'password', 'last_check_at']),
    modulePage('objects', 'Объекты защиты', m.protected_objects,
      ['name', 'system', 'kind', 'policy_name', 'last_snapshot_at', 'check_enabled', 'last_check_status']),
    recordPage('object', 'Объект защиты', m.protected_objects,
      ['system', 'external_id', 'name', 'kind', 'policy_name', 'last_snapshot_id', 'last_snapshot_at',
        'check_enabled', 'check_cron', 'check_profile', 'check_mode', 'check_scenario',
        'drill_enabled', 'drill_cron', 'drill_scenario', 'target_rto_sec',
        'last_check_at', 'last_check_status'],
      {
        readOnlyFields: ['last_snapshot_id', 'last_snapshot_at', 'last_check_at', 'last_check_status'],
        fieldConditions: [
          { field: 'check_cron', condition: 'record.values.check_enabled == "1"' },
          { field: 'check_profile', condition: 'record.values.check_enabled == "1"' },
          { field: 'check_mode', condition: 'record.values.check_enabled == "1"' },
          { field: 'check_scenario', condition: 'record.values.check_enabled == "1"' },
          { field: 'drill_cron', condition: 'record.values.drill_enabled == "1"' },
          { field: 'drill_scenario', condition: 'record.values.drill_enabled == "1"' },
          { field: 'target_rto_sec', condition: 'record.values.drill_enabled == "1"' },
        ],
      }),
    modulePage('scenarios', 'Сценарии', m.scenarios, ['handle', 'name', 'kind', 'target_rto_sec', 'enabled']),
    recordPage('scenario', 'Сценарий', m.scenarios, ['handle', 'name', 'kind', 'applies_to', 'params_json', 'success_criteria', 'target_rto_sec', 'enabled']),
    modulePage('canaries', 'Канарейки', m.canaries, ['object', 'path', 'status']),
    recordPage('canary', 'Канарейка', m.canaries, ['object', 'path', 'expected_sha256', 'status'], { readOnlyFields: ['status'] }),
    modulePage('checks', 'Проверки', m.checks,
      ['object', 'kind', 'status', 'verdict', 'started_at', 'finished_at', 'rto_sec', 'triggered_by'],
      { presort: 'createdAt DESC' }),
    recordPage('check', 'Проверка', m.checks,
      ['object', 'scenario', 'kind', 'access_mode', 'status', 'verdict', 'started_at', 'finished_at',
        'duration_sec', 'rto_sec', 'target_rto_sec', 'files_total', 'files_scanned', 'files_infected',
        'files_encrypted', 'files_suspicious', 'files_corrupt', 'files_skipped',
        'drill_sandbox', 'drill_boot_ok', 'agent_job', 'error', 'log', 'triggered_by'],
      { readOnlyFields: ['status', 'verdict', 'duration_sec', 'rto_sec', 'files_total', 'files_scanned', 'files_infected', 'files_encrypted', 'files_suspicious', 'files_corrupt', 'files_skipped', 'drill_boot_ok', 'agent_job', 'error', 'log'] }),
    modulePage('findings', 'Находки', m.findings,
      ['object', 'severity', 'category', 'path', 'acknowledged'],
      { presort: 'createdAt DESC' }),
    recordPage('finding', 'Находка', m.findings,
      ['check', 'object', 'severity', 'category', 'path', 'signature', 'detail', 'evidence', 'acknowledged']),
    modulePage('agents', 'Агенты', m.agents, ['name', 'url', 'hostname', 'status', 'last_seen']),
    recordPage('agent', 'Агент', m.agents, ['name', 'url', 'hostname', 'capabilities', 'status', 'last_seen'], { readOnly: true }),
  ]
}
