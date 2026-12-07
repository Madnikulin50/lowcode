// Provisioning namespace «ПТО» (PtoKit / PtoJob / PtoQuestion / PtoAiCall).
// Идемпотентно по handle. Сервер на :3333; JWT минтится из живой сессии.
//
//   node apply.mjs            # COMPOSE_DSN=test13 по умолчанию
//   COMPOSE_DSN=postgres://... node apply.mjs
//
// После apply открыть: /ns/pto
import {
  field, selectOptions, recordRel, userField, numberField,
  block, recordList, recordBlock, wrapStyle, metricBlock, metricItem,
  mintToken, detectBase, apiFactory,
  ensureNamespace, ensureModule, ensurePage, withRevisions, withBlockIDs,
} from './helpers.mjs'

const token = await mintToken()
const base = await detectBase(token)
const api = apiFactory(base, token)

const ns = await ensureNamespace(api, {
  name: 'ПТО',
  slug: 'pto',
  meta: { subtitle: 'Производственно-технический отдел: комплекты ПД → ВОР', description: 'Кабинет ПТО на платформенном агенте' },
})
const nsID = ns
console.log('namespace ПТО', nsID)

// ---- Модули ----

const kits = await ensureModule(api, nsID, {
  name: 'Комплекты ПТО',
  handle: 'pto_kit',
  fields: [
    field('title', 'Наименование', 'String', { required: true }),
    field('discipline', 'Раздел', 'String', { options: { multiLine: false } }),
    selectOptionsField('status', 'Статус', [
      ['draft', 'Черновик', { backgroundColor: '#e9ecef', textColor: '#495057' }],
      ['processing', 'В обработке', { backgroundColor: '#cfe2ff', textColor: '#084298' }],
      ['review', 'Черновик на проверке', { backgroundColor: '#fff3cd', textColor: '#664d03' }],
      ['done', 'Готово', { backgroundColor: '#d1e7dd', textColor: '#0f5132' }],
      ['blocked', 'Требует внимания', { backgroundColor: '#f8d7da', textColor: '#842029' }],
    ]),
    selectOptionsField('phase', 'Этап', [
      ['intake', 'Приём файлов'],
      ['extraction', 'Подготовка документов'],
      ['reader', 'Чтение документации'],
      ['composer', 'Составление ВОР'],
      ['reviewer', 'Проверка'],
      ['done', 'Завершено'],
    ]),
    numberField('progress', 'Готовность, %', { display: 'progress', min: 0, max: 100, suffix: '%', precision: 0, variant: 'primary' }),
    field('progress_note', 'Сейчас происходит', 'String', { options: { multiLine: true } }),
    field('issue_text', 'Причина остановки', 'String', { options: { multiLine: true } }),
    field('action_text', 'Что делать', 'String', { options: { multiLine: true } }),
    field('summary', 'Итог обработки', 'String', { options: { multiLine: true } }),
    field('kit_id', 'Идентификатор комплекта', 'String', { options: { description: { view: 'ID комплекта в агенте ПТО; пусто — ID записи' } } }),
    field('manifest', 'Манифест', 'String', { options: { multiLine: true, useRichTextEditor: true } }),
    field('result', 'Результат обработки', 'String', { options: { multiLine: true, useRichTextEditor: true } }),
    userField('owner', 'Владелец'),
    field('started_at', 'Запуск обработки', 'DateTime'),
    field('finished_at', 'Завершение', 'DateTime'),
  ],
  config: withRevisions(),
})

const jobs = await ensureModule(api, nsID, {
  name: 'Задания обработки',
  handle: 'pto_job',
  fields: [
    field('job_id', 'Job ID', 'String', { required: true }),
    recordRel('kit', 'Комплект', kits, 'title', ['title', 'kit_id'], true),
    selectOptionsField('status', 'Статус', [
      ['pending', 'В очереди'],
      ['running', 'Выполняется'],
      ['delivering', 'Доставка'],
      ['done', 'Завершено'],
      ['failed', 'Ошибка'],
      ['cancelled', 'Отменено'],
    ]),
    field('phase', 'Этап', 'String'),
    numberField('progress', 'Готовность, %', { display: 'progress', min: 0, max: 100, suffix: '%', precision: 0, variant: 'primary' }),
    field('progress_note', 'Сейчас происходит', 'String', { options: { multiLine: true } }),
    field('issue', 'Код остановки', 'String'),
    field('issue_text', 'Причина остановки', 'String', { options: { multiLine: true } }),
    field('action_text', 'Что делать', 'String', { options: { multiLine: true } }),
    field('attempts', 'Попытки', 'Number'),
    field('started_at', 'Начало', 'DateTime'),
    field('finished_at', 'Конец', 'DateTime'),
  ],
  config: { ...withRevisions(), records: { readOnly: true } },
})

const questions = await ensureModule(api, nsID, {
  name: 'Вопросы по комплекту',
  handle: 'pto_question',
  fields: [
    recordRel('kit', 'Комплект', kits, 'title', ['title'], true),
    field('question', 'Вопрос', 'String', { options: { multiLine: true, useRichTextEditor: true } }),
    field('answer', 'Ответ инженера', 'String', { options: { multiLine: true, useRichTextEditor: true } }),
    selectOptionsField('status', 'Статус', [
      ['open', 'Открыт'],
      ['answered', 'Отвечен'],
      ['resolved', 'Закрыт'],
    ]),
    userField('author', 'Автор ответа'),
    field('source_refs', 'Источники', 'String', { options: { multiLine: true } }),
  ],
  config: withRevisions(),
})

const aiCalls = await ensureModule(api, nsID, {
  name: 'ИИ-расход комплекта',
  handle: 'pto_ai_call',
  fields: [
    recordRel('kit', 'Комплект', kits, 'title', ['title'], true),
    field('role', 'Роль', 'String'),
    field('model', 'Модель', 'String'),
    field('phase', 'Фаза', 'String'),
    field('input_tokens', 'Входные токены', 'Number'),
    field('output_tokens', 'Выходные токены', 'Number'),
    field('duration_ms', 'Длительность, мс', 'Number'),
  ],
  config: { ...withRevisions(), records: { readOnly: true } },
})

function selectOptionsField (name, label, pairs) {
  return field(name, label, 'Select', { options: selectOptions(pairs) })
}

// ---- Страницы ----

// ---- Страницы ----

// Дашборд «Обзор» — стартовая точка: что происходит и что от меня нужно.
await ensurePage(api, nsID, {
  title: 'Обзор',
  handle: 'pto_dashboard',
  prompt: '',
  moduleID: '0',
  weight: -100,
  navItem: { expanded: false, icon: { type: 'fontawesome', src: 'gauge-high' } },
  blocks: withBlockIDs([
    metricBlock('Состояние', [0, 0, 48, 12], [
      metricItem('В обработке', kits, "status = 'processing'", { color: '#084298' }),
      metricItem('Требуют внимания', kits, "status = 'blocked'", { color: '#842029' }),
      metricItem('На проверке', kits, "status = 'review'", { color: '#664d03' }),
      metricItem('Вопросов без ответа', questions, "status = 'open'", { color: '#842029' }),
    ]),
    recordList('Требуют вашего действия — остановленные комплекты', [0, 12, 24, 32], kits,
      ['title', 'issue_text', 'action_text', 'finished_at'],
      { prefilter: "status = 'blocked'", presort: 'finishedAt DESC', hideAddButton: true, perPage: 5 }),
    recordList('Ждут вашего ответа — вопросы по комплектам', [24, 12, 24, 32], questions,
      ['kit', 'question', 'createdAt'],
      { prefilter: "status = 'open'", presort: 'createdAt DESC', hideAddButton: true, perPage: 5 }),
    recordList('Черновики ВОР на проверке', [0, 44, 24, 32], kits,
      ['title', 'summary', 'finished_at'],
      { prefilter: "status = 'review'", presort: 'finishedAt DESC', hideAddButton: true, perPage: 5 }),
    recordList('Сейчас в работе', [24, 44, 24, 32], kits,
      ['title', 'phase', 'progress', 'progress_note'],
      { prefilter: "status = 'processing'", presort: 'startedAt DESC', hideAddButton: true, perPage: 5 }),
  ]),
  description: 'Состояние обработки комплектов и очередь действий',
})

await ensurePage(api, nsID, {
  title: 'Комплекты',
  handle: 'pto_kits',
  prompt: '',
  moduleID: '0',
  navItem: { expanded: false, icon: { type: 'fontawesome', src: 'folder-open' } },
  blocks: withBlockIDs([
    recordList('Комплекты ПТО', [0, 0, 48, 60], kits,
      ['title', 'discipline', 'status', 'phase', 'progress', 'issue_text', 'owner', 'started_at'],
      { hideHeader: false, presort: 'createdAt DESC' }),
  ]),
  description: 'Список комплектов проектной документации',
})

await ensurePage(api, nsID, {
  title: 'Комплект ПТО',
  handle: 'pto_kit',
  prompt: '',
  moduleID: String(kits),
  blocks: withBlockIDs([
    { ...recordBlock('Комплект', [0, 0, 14, 34],
        ['title', 'discipline', 'status', 'phase', 'progress', 'progress_note', 'owner', 'kit_id', 'started_at', 'finished_at'],
        { hideEmptyFields: true, readOnlyFields: ['status', 'phase', 'progress', 'progress_note', 'started_at', 'finished_at'], horizontal: false }),
      style: wrapStyle() },
    { ...recordBlock('Остановка', [0, 34, 14, 14], ['issue_text', 'action_text'], { hideEmptyFields: true, readOnly: true, horizontal: false }),
      style: wrapStyle(), meta: { visibility: { expression: 'record.values.status == "blocked"', roles: [] } } },
    { ...recordBlock('Итог обработки', [0, 34, 14, 14], ['summary'], { hideEmptyFields: true, readOnly: true, horizontal: false }),
      style: wrapStyle(), meta: { visibility: { expression: 'record.values.status == "review" || record.values.status == "done"', roles: [] } } },
    { kind: 'PtoActions', title: 'Действия', xywh: [14, 0, 34, 10],
      options: { kitIdField: 'kit_id', agentUrl: '' },
      style: wrapStyle() },
    { kind: 'PtoVor', title: 'Ведомость объёмов работ', xywh: [14, 10, 34, 38],
      options: { kitIdField: 'kit_id', agentUrl: '', showBasis: true, showChecks: true },
      style: wrapStyle() },
    { kind: 'PtoExtraction', title: 'Извлечённый текст', xywh: [0, 112, 48, 32],
      options: { kitIdField: 'kit_id', agentUrl: '' },
      style: wrapStyle() },
    recordList('Вопросы по комплекту', [0, 48, 48, 32], questions,
      ['question', 'status', 'answer'],
      { refField: 'kit', presort: 'createdAt DESC', hideAddButton: true, perPage: 5 }),
    recordList('Задания обработки', [0, 80, 24, 32], jobs,
      ['job_id', 'status', 'phase', 'issue_text', 'attempts', 'started_at'],
      { refField: 'kit', presort: 'createdAt DESC', hideAddButton: true, perPage: 5 }),
    recordList('ИИ-вызовы', [24, 80, 24, 32], aiCalls,
      ['role', 'model', 'phase', 'input_tokens', 'output_tokens', 'duration_ms'],
      { refField: 'kit', presort: 'createdAt DESC', hideAddButton: true, perPage: 5 }),
  ]),
  description: 'Карточка комплекта: состояние, действия, ВОР, вопросы, задания',
})

await ensurePage(api, nsID, {
  title: 'Задания обработки',
  handle: 'pto_jobs',
  prompt: '',
  moduleID: '0',
  navItem: { expanded: false, icon: { type: 'fontawesome', src: 'list-check' } },
  blocks: withBlockIDs([
    recordList('Задания', [0, 0, 48, 60], jobs,
      ['job_id', 'kit', 'status', 'phase', 'issue_text', 'attempts', 'started_at', 'finished_at'],
      { hideHeader: false, presort: 'createdAt DESC' }),
  ]),
})

await ensurePage(api, nsID, {
  title: 'Вопросы',
  handle: 'pto_questions',
  prompt: '',
  moduleID: '0',
  navItem: { expanded: false, icon: { type: 'fontawesome', src: 'circle-question' } },
  blocks: withBlockIDs([
    recordList('Ждут ответа', [0, 0, 48, 32], questions,
      ['kit', 'question', 'source_refs', 'createdAt'],
      { prefilter: "status = 'open'", presort: 'createdAt DESC', hideAddButton: true, perPage: 10 }),
    recordList('Отвеченные и закрытые', [0, 32, 48, 32], questions,
      ['kit', 'question', 'answer', 'status', 'author'],
      { prefilter: "status != 'open'", presort: 'createdAt DESC', hideAddButton: true, perPage: 10 }),
  ]),
  description: 'Вопросы обработчика к инженеру: ответьте, чтобы обработка учла уточнения',
})

await ensurePage(api, nsID, {
  title: 'ИИ-расход',
  handle: 'pto_ai_calls',
  prompt: '',
  moduleID: '0',
  navItem: { expanded: false, icon: { type: 'fontawesome', src: 'coins' } },
  blocks: withBlockIDs([
    metricBlock('Расход на обработку', [0, 0, 48, 12], [
      metricItem('Вызовов модели', aiCalls, '', { color: '#2e59d9' }),
      metricItem('Входные токены', aiCalls, '', { field: 'input_tokens', operation: 'sum', color: '#084298' }),
      metricItem('Выходные токены', aiCalls, '', { field: 'output_tokens', operation: 'sum', color: '#664d03' }),
      metricItem('Суммарное время, мс', aiCalls, '', { field: 'duration_ms', operation: 'sum', fmt: '0,0', color: '#0f5132' }),
    ]),
    recordList('Вызовы моделей', [0, 12, 48, 48], aiCalls,
      ['kit', 'role', 'model', 'phase', 'input_tokens', 'output_tokens', 'duration_ms'],
      { hideHeader: false, presort: 'createdAt DESC' }),
  ]),
  description: 'Стоимость обработки: токены и время по каждому вызову модели',
})

console.log('ПТО provisioning done: /ns/pto')
