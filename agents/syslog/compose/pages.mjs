import { block, recordList } from './helpers.mjs'
import { overviewBlocks } from './dashboard.mjs'

const ALL_FIELDS = [
  'timestamp', 'hostname', 'severity', 'severityLabel', 'facility',
  'process', 'pid', 'message', 'messageTemplate', 'cursor', 'raw',
]

export function eventsPage (moduleID) {
  return {
    handle: 'events',
    title: 'События',
    name: 'События',
    visible: true,
    moduleID: String(moduleID),
    blocks: [
      recordList(moduleID, {
        fields: ALL_FIELDS,
        prefilter: '',
        presort: 'timestamp DESC',
        perPage: 50,
        refreshRate: 5,
        showRefresh: true,
      }, {
        title: 'Поток системных событий',
        xywh: [0, 0, 48, 48],
      }),
    ],
  }
}

export function overviewPage (moduleID, chartIDs) {
  return {
    handle: 'overview',
    title: 'Обзор',
    name: 'Обзор',
    visible: true,
    blocks: overviewBlocks(moduleID, chartIDs),
  }
}

export function anomaliesPage (moduleID) {
  return {
    handle: 'anomalies',
    title: 'Аномалии',
    name: 'Аномалии',
    visible: true,
    blocks: [
      block('Anomaly', {
        moduleID: String(moduleID),
        showSummary: true,
        showList: true,
        limit: 25,
        refreshRate: 5,
        showRefresh: true,
      }, {
        title: 'Находки аномалий',
        xywh: [0, 0, 48, 40],
      }),
    ],
  }
}
