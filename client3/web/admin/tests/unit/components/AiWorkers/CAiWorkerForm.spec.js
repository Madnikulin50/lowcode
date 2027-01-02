/* eslint-disable no-unused-expressions */
import { expect } from 'chai'
import { mount } from '@vue/test-utils'

// Компонентный тест формы работника (add-ai-workers, задача 8.2): рендер,
// валидация handle, заполнение из шаблона, submit с payload.

import CAiWorkerForm from 'corteza-webapp-admin/src/components/AiWorkers/CAiWorkerForm.vue'

const stubs = [
  'b-form', 'b-card', 'b-form-group', 'b-form-input', 'b-form-textarea',
  'b-form-tags', 'b-form-checkbox', 'b-form-invalid-feedback', 'b-button',
]

const mountForm = (props = {}) => mount(CAiWorkerForm, {
  props,
  global: {
    stubs,
    mocks: { $t: (k) => k },
    renderStubDefaultSlot: true,
  },
})

const templates = [
  { key: 'estimator', name: 'Сметчик', role: 'Сметчик', systemPrompt: 'Ты сметчик.' },
]

describe('CAiWorkerForm', () => {
  it('renders the form fields', () => {
    const wrapper = mountForm({ templates })
    expect(wrapper.find('[data-test-id="input-handle"]').exists()).to.be.true
    expect(wrapper.find('[data-test-id="input-prompt"]').exists()).to.be.true
    expect(wrapper.find('[data-test-id="check-websearch"]').exists()).to.be.true
  })

  it('applyTemplate fills role, prompt and keeps the key (license)', async () => {
    const wrapper = mountForm({ templates })
    const ok = wrapper.vm.applyTemplate('estimator')
    expect(ok).to.be.true
    // ключ шаблона сохраняется и не сбрасывается правкой промпта
    wrapper.vm.worker.systemPrompt = 'Полностью свой промпт'
    wrapper.vm.submit()
    const emitted = wrapper.emitted('submit')
    expect(emitted).to.have.length(1)
    expect(emitted[0][0].templateKey).to.equal('estimator')
    expect(emitted[0][0].systemPrompt).to.equal('Полностью свой промпт')
    expect(emitted[0][0].role).to.equal('Сметчик')
  })

  it('rejects invalid handle and emits nothing', async () => {
    const wrapper = mountForm({ templates })
    wrapper.vm.worker.handle = 'Bad Handle!'
    await wrapper.vm.$nextTick()
    wrapper.vm.submit()
    expect(wrapper.emitted('submit') || []).to.have.length(0)
  })

  it('submits tools and namespaces', async () => {
    const wrapper = mountForm({ templates })
    wrapper.vm.worker.handle = 'estimator'
    wrapper.vm.worker.systemPrompt = 'промпт'
    wrapper.vm.worker.tools.webSearch = true
    wrapper.vm.worker.tools.documents = true
    wrapper.vm.worker.namespaces = ['42', '*']
    wrapper.vm.submit()
    const emitted = wrapper.emitted('submit')
    expect(emitted).to.have.length(1)
    expect(emitted[0][0].tools.webSearch).to.be.true
    expect(emitted[0][0].tools.documents).to.be.true
    expect(emitted[0][0].namespaces).to.deep.equal(['42', '*'])
  })
})
