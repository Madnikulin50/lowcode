/* eslint-disable no-unused-expressions */
import { expect } from 'chai'
import { mount } from '@vue/test-utils'

// Компонентный тест формы конвейера (add-ai-workers, задача 8.4): минимум
// два шага, повтор работника допустим, сброс шаблонов к умолчанию.

import CAiPipelineForm from 'corteza-webapp-admin/src/components/AiWorkers/CAiPipelineForm.vue'

const stubs = [
  'b-form', 'b-card', 'b-form-group', 'b-form-input', 'b-form-textarea',
  'b-form-invalid-feedback', 'b-button',
]

const translations = {
  'substitutions-step': 'Подстановки: {{topic}}, {{instruction}}, {{previous}}. Пусто — по умолчанию.',
  'substitutions-synthesis': 'Подстановки: {{topic}}, {{steps}}. Пусто — по умолчанию.',
}

const mountForm = (props = {}) => mount(CAiPipelineForm, {
  props,
  global: { stubs, mocks: { $t: (k) => translations[k] || k }, renderStubDefaultSlot: true },
})

describe('CAiPipelineForm', () => {
  it('rejects one step and accepts a repeated worker', async () => {
    const wrapper = mountForm()
    wrapper.vm.pipeline.handle = 'review'
    wrapper.vm.pipeline.steps = [{ worker: 'eng', instruction: '' }]
    wrapper.vm.submit()
    expect(wrapper.emitted('submit') || []).to.have.length(0)

    // повтор работника допустим
    wrapper.vm.pipeline.steps = [
      { worker: 'eng', instruction: 'оцени' },
      { worker: 'eng', instruction: 'проверь ещё раз' },
    ]
    await wrapper.vm.$nextTick()
    wrapper.vm.submit()
    const emitted = wrapper.emitted('submit')
    expect(emitted).to.have.length(1)
    expect(emitted[0][0].steps).to.have.length(2)
  })

  it('reset buttons restore the built-in templates (empty = default)', async () => {
    const wrapper = mountForm()
    wrapper.vm.pipeline.stepPrompt = 'свой шаблон {{topic}}'
    wrapper.vm.pipeline.synthesisPrompt = 'своя сводка {{topic}}'
    await wrapper.find('[data-test-id="reset-step-prompt"]').trigger('click')
    await wrapper.find('[data-test-id="reset-synthesis-prompt"]').trigger('click')
    expect(wrapper.vm.pipeline.stepPrompt).to.equal('')
    expect(wrapper.vm.pipeline.synthesisPrompt).to.equal('')
  })

  it('hint about substitutions is shown next to templates', () => {
    const wrapper = mountForm()
    expect(wrapper.text()).to.contain('{{topic}}')
    expect(wrapper.text()).to.contain('{{previous}}')
    expect(wrapper.text()).to.contain('{{steps}}')
  })
})
