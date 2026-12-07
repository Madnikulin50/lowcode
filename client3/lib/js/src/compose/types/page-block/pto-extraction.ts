import { PageBlock, PageBlockInput, Registry } from './base'
import { Apply } from '../../../cast'

const kind = 'PtoExtraction'

interface Options {
  // Поле текущей записи, содержащее идентификатор комплекта ПТО (kitId).
  kitIdField: string;
  // Базовый URL ПТО-агента (пусто — прокси платформы /compose/pto).
  agentUrl: string;
}

const defaults: Readonly<Options> = Object.freeze({
  kitIdField: '',
  agentUrl: '',
})

export class PageBlockPtoExtraction extends PageBlock {
  readonly kind = kind

  options: Options = { ...defaults }

  constructor (i?: PageBlockInput) {
    super(i)
    this.applyOptions(i?.options as Partial<Options>)
  }

  applyOptions (o?: Partial<Options>): void {
    if (!o) return
    Apply(this.options, o, String, 'kitIdField', 'agentUrl')
  }
}

Registry.set(kind, PageBlockPtoExtraction)
