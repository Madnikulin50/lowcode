import { block, metricBlock } from './helpers.mjs'

function report (moduleID, dimField, { modifier = '(no grouping / buckets)', filter = '', type = 'bar', limit = 0, sort = '' } = {}) {
  const r = {
    moduleID: String(moduleID),
    filter,
    dimensions: dimField ? [{ field: dimField, modifier, skipMissing: false, conditions: {}, meta: {} }] : [],
    metrics: [{ field: 'ID', aggregate: 'COUNT', type, label: 'События', fixTooltips: true }],
    yAxis: {},
    tooltip: {},
    renderer: { version: '' },
  }
  if (limit > 0) r.limit = limit
  if (sort) r.sort = sort
  return r
}

export function chartDef (name, handle, reports, extra = {}) {
  return {
    name,
    handle,
    config: {
      colorScheme: extra.colorScheme || 'tableau.Tableau10',
      noAnimation: true,
      reports,
      toolbox: { saveAsImage: false, showDataTable: true },
    },
  }
}

export function chartBlock (chartID, xywh, extra = {}) {
  return block('Chart', {
    chartID: String(chartID),
    refreshRate: 5,
    showRefresh: true,
    reportLimit: extra.reportLimit || 0,
    reportSort: extra.reportSort || '',
    magnifyOption: 'sameTab',
    drillDown: { enabled: true, blockID: '', recordListOptions: { fields: [] } },
  }, { title: extra.title || '', xywh })
}

export function buildDashboardDefs (moduleID) {
  const errFilter = 'severity <= 3'
  const charts = [
    chartDef('Syslog Volume', 'syslog-volume', [
      report(moduleID, 'timestamp', { modifier: 'MINUTE', type: 'line' }),
    ]),
    chartDef('Syslog by Severity', 'syslog-by-severity', [
      report(moduleID, 'severityLabel', { type: 'doughnut' }),
    ]),
    chartDef('Syslog by Facility', 'syslog-by-facility', [
      report(moduleID, 'facility', { type: 'bar' }),
    ]),
    chartDef('Syslog by Hostname', 'syslog-by-host', [
      report(moduleID, 'hostname', { type: 'bar' }),
    ]),
    chartDef('Syslog Top Processes', 'syslog-top-processes', [
      report(moduleID, 'process', { type: 'bar' }),
    ], { colorScheme: 'tableau.Tableau10' }),
    chartDef('Syslog Top Error Templates', 'syslog-top-errors', [
      report(moduleID, 'messageTemplate', { filter: errFilter, type: 'bar' }),
    ], { colorScheme: 'tableau.Tableau10' }),
  ]
  return { charts }
}

function metricItem (moduleID, label, filter = '', extra = {}) {
  return {
    label,
    moduleID: String(moduleID),
    metricField: 'count',
    operation: 'count',
    dimensionField: '',
    filter,
    showLabel: true,
    role: 'hero',
    balloonFullWidth: false,
    numberFormat: '',
    prefix: '',
    suffix: '',
    valueStyle: {
      backgroundColor: '#FFFFFF00',
      color: extra.color || '#2e59d9',
      fontSize: '',
      colorThresholds: [],
    },
    drillDown: { enabled: true, blockID: '', recordListOptions: { fields: [] } },
  }
}

export function overviewBlocks (moduleID, chartIDs) {
  const metrics = (filter, label, color) => [metricItem(moduleID, label, filter, { color })]

  return [
    metricBlock(metrics('', 'Всего событий'), { title: 'Всего', xywh: [0, 0, 12, 12] }),
    metricBlock(metrics('severity <= 3', 'Ошибки (err и выше)', '#dc3545'), { title: 'Ошибки', xywh: [12, 0, 12, 12] }),
    metricBlock(metrics('severity <= 2', 'Критические (crit и выше)', '#b02a37'), { title: 'Критические', xywh: [24, 0, 12, 12] }),
    metricBlock([metricItem(moduleID, 'Событий за час', 'timestamp > DATE_SUB(NOW(), INTERVAL 1 HOUR)', { color: '#198754' })], { title: 'За последний час', xywh: [36, 0, 12, 12] }),

    chartBlock(chartIDs['syslog-volume'], [0, 12, 48, 22], { title: 'Динамика событий (по минутам)' }),
    chartBlock(chartIDs['syslog-by-severity'], [0, 34, 12, 24], { title: 'По severity' }),
    chartBlock(chartIDs['syslog-by-facility'], [12, 34, 12, 24], { title: 'По facility' }),
    chartBlock(chartIDs['syslog-by-host'], [24, 34, 12, 24], { title: 'По хостам' }),
    chartBlock(chartIDs['syslog-top-processes'], [36, 34, 12, 24], { title: 'Топ процессов', reportLimit: 10, reportSort: 'count DESC' }),
    chartBlock(chartIDs['syslog-top-errors'], [0, 58, 48, 28], { title: 'Топ шаблонов ошибок', reportLimit: 10, reportSort: 'count DESC' }),
  ]
}
