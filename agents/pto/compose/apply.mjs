// Provisioning namespace «ПТО» (PtoKit / PtoJob / PtoQuestion / PtoAiCall).
// Идемпотентно по handle. Сервер на :3333; JWT минтится из живой сессии.
//
//   node apply.mjs            # COMPOSE_DSN=test13 по умолчанию
//   COMPOSE_DSN=postgres://... node apply.mjs
//
// После apply открыть: /ns/pto
import {
  field, selectOptions, recordRel, userField,
  block, recordList, recordBlock, wrapStyle,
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
      ['draft', 'Черновик'],
      ['processing', 'В обработке'],
      ['done', 'Обработан'],
      ['blocked', 'Остановлен'],
    ]),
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
    field('issue', 'Остановка', 'String', { options: { multiLine: true } }),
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

const listPage = await ensurePage(api, nsID, {
  title: 'Комплекты',
  handle: 'pto_kits',
  prompt: '',
  moduleID: '0',
  blocks: withBlockIDs([
    recordList('Комплекты ПТО', [0, 0, 12, 20], kits,
      ['title', 'discipline', 'status', 'owner', 'started_at', 'finished_at'],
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
    { ...recordBlock('Комплект', [0, 0, 4, 9], ['title', 'discipline', 'status', 'owner', 'kit_id', 'started_at', 'finished_at']), style: wrapStyle() },
    { kind: 'PtoVor', title: 'Ведомость объёмов работ', xywh: [4, 0, 8, 12],
      options: { kitIdField: 'kit_id', agentUrl: '/pto', showBasis: true, showChecks: true },
      style: wrapStyle() },
    { ...block('Content', 'Результат обработки', [0, 9, 4, 9], { body: '' }), style: wrapStyle() },
  ]),
  description: 'Карточка комплекта: данные, ВОР, результат',
})

await ensurePage(api, nsID, {
  title: 'Задания обработки',
  handle: 'pto_jobs',
  prompt: '',
  moduleID: '0',
  blocks: withBlockIDs([
    recordList('Задания', [0, 0, 12, 20], jobs,
      ['job_id', 'kit', 'status', 'issue', 'attempts', 'started_at', 'finished_at'],
      { hideHeader: false, presort: 'createdAt DESC' }),
  ]),
})

await ensurePage(api, nsID, {
  title: 'Вопросы',
  handle: 'pto_questions',
  prompt: '',
  moduleID: '0',
  blocks: withBlockIDs([
    recordList('Вопросы по комплектам', [0, 0, 12, 20], questions,
      ['kit', 'question', 'status', 'author'],
      { hideHeader: false, presort: 'createdAt DESC' }),
  ]),
})

await ensurePage(api, nsID, {
  title: 'ИИ-расход',
  handle: 'pto_ai_calls',
  prompt: '',
  moduleID: '0',
  blocks: withBlockIDs([
    recordList('Вызовы моделей', [0, 0, 12, 20], aiCalls,
      ['kit', 'role', 'model', 'phase', 'input_tokens', 'output_tokens', 'duration_ms'],
      { hideHeader: false, presort: 'createdAt DESC' }),
  ]),
})

console.log('ПТО provisioning done: /ns/pto')
