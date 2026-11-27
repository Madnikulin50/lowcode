import { PageBlock, PageBlockInput, Registry } from './base'
import { Apply } from '../../../cast'

const kind = 'PtoVor'

interface Options {
  // Поле текущей записи, содержащее идентификатор комплекта ПТО (kitId).
  // Пусто — берётся ID самой записи.
  kitIdField: string;
  // Базовый URL ПТО-агента (пусто — относительный путь /pto из прокси).
  agentUrl: string;
  showBasis: boolean;
  showChecks: boolean;
}

const defaults: Readonly<Options> = Object.freeze({
  kitIdField: '',
  agentUrl: '',
  showBasis: true,
  showChecks: true,
})

export class PageBlockPtoVor extends PageBlock {
  readonly kind = kind

  options: Options = { ...defaults }

  constructor (i?: PageBlockInput) {
    super(i)
    this.applyOptions(i?.options as Partial<Options>)
  }

  applyOptions (o?: Partial<Options>): void {
    if (!o) return
    Apply(this.options, o, String, 'kitIdField', 'agentUrl')
    Apply(this.options, o, Boolean, 'showBasis', 'showChecks')
  }
}

Registry.set(kind, PageBlockPtoVor)
