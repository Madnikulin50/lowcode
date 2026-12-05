// Минимальная высота блока в строках сетки (1 строка = 10 px) по умолчанию
// для каждого типа. Типы вне таблицы — глобальный минимум GLOBAL_MIN_ROWS.
export const MIN_ROWS_BY_KIND = {
  Automation: 5,
  RuleChain: 5,
  Variables: 5,
  ImageSearch: 5,
  Metric: 8,
  Progress: 8,
  Content: 15,
  Record: 15,
  File: 15,
  Comment: 15,
  RecordList: 20,
  RecordOrganizer: 20,
  Report: 20,
  Chart: 20,
  IFrame: 20,
  SocialFeed: 20,
  Tabs: 20,
  Calendar: 25,
  Geometry: 30,
  RecordGraph: 30,
  AiChat: 30,
}

export const GLOBAL_MIN_ROWS = 5

// Стартовая высота нового блока, если тип не задаёт свою.
export const DEFAULT_BLOCK_ROWS = 15

// Действующий минимум для типа блока; неизвестный/отсутствующий kind —
// глобальный минимум.
export function minRowsForKind (kind) {
  return MIN_ROWS_BY_KIND[kind] ?? GLOBAL_MIN_ROWS
}

// Переопределение minHeight (px, строка) в строки сетки.
// Нечисловое/отрицательное — undefined (падаем к дефолту типа);
// меньше 50 px — глобальный минимум; округление вверх до строки.
function overrideRows (minHeight) {
  if (minHeight === undefined || minHeight === null || minHeight === '') return undefined
  const px = Number(minHeight)
  if (!Number.isFinite(px) || px < 0) return undefined
  return Math.max(GLOBAL_MIN_ROWS, Math.ceil(px / 10))
}

// Действующий минимум блока: override (block.style.minHeight) → тип → глобальный.
export function minRowsForBlock (block) {
  return overrideRows(block?.style?.minHeight) ?? minRowsForKind(block?.kind)
}

// Стартовая высота нового блока: не ниже минимума, для типов без своего
// дефолта — прежние DEFAULT_BLOCK_ROWS.
export function defaultRowsForBlock (block) {
  return Math.max(DEFAULT_BLOCK_ROWS, minRowsForBlock(block))
}

export function normalizeXYWH (xywh) {
  const src = Array.isArray(xywh) ? xywh : []
  const num = (v, fallback, min) => {
    const n = Number(v)
    if (!Number.isFinite(n) || n < min) return fallback
    return n
  }
  return [
    num(src[0], 0, 0),
    num(src[1], 0, 0),
    num(src[2], 20, 1),
    num(src[3], 15, 1),
  ]
}

export function xywhSignature (blocks = []) {
  return blocks.map((b, i) => {
    const hidden = b?.meta?.hidden ? 1 : 0
    const invisible = b?.meta?.invisible ? 1 : 0
    const [x, y, w, h] = normalizeXYWH(b?.xywh)
    return `${i}:${hidden}:${invisible}:${x},${y},${w},${h}`
  }).join('|')
}
