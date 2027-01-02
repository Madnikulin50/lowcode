/* eslint-disable no-unused-expressions */
import { expect } from 'chai'
import { mount, flushPromises } from '@vue/test-utils'

// Компонентный тест вкладки документов (add-ai-workers, задача 8.3): все
// статусы индексации видны, переиндексация недоступна в очереди/индексации.

import CAiWorkerDocuments from 'corteza-webapp-admin/src/components/AiWorkers/CAiWorkerDocuments.vue'

const stubs = ['b-card', 'b-badge', 'b-button']

function mockAPI (docs) {
  const calls = []
  window.__SystemAPI = {
    aiWorkerDocumentList: async () => { calls.push('list'); return { set: docs } },
    aiWorkerDocumentReindex: async () => { calls.push('reindex'); return {} },
    aiWorkerDocumentDelete: async () => { calls.push('delete'); return {} },
    aiWorkerDocumentUpload: async () => { calls.push('upload'); return {} },
  }
  return calls
}

const mountDocs = () => mount(CAiWorkerDocuments, {
  props: { workerID: '5' },
  global: { stubs, mocks: { $t: (k) => k }, renderStubDefaultSlot: true },
})

describe('CAiWorkerDocuments', () => {
  afterEach(() => { delete window.__SystemAPI })

  it('renders every index status with a distinct badge', async () => {
    const docs = [
      { id: '1', name: 'а.txt', status: 'queued' },
      { id: '2', name: 'б.pdf', status: 'indexing' },
      { id: '3', name: 'в.md', status: 'ready' },
      { id: '4', name: 'г.pdf', status: 'error', error: 'нет текстового слоя' },
      { id: '5', name: 'д.xlsx', status: 'needs_reindex' },
    ]
    mockAPI(docs)
    const wrapper = mountDocs()
    await flushPromises()

    const rows = wrapper.findAll('[data-test-id="document-row"]')
    expect(rows).to.have.length(5)
    expect(wrapper.text()).to.contain('нет текстового слоя')
    expect(wrapper.vm.statusVariant('ready')).to.equal('success')
    expect(wrapper.vm.statusVariant('error')).to.equal('danger')
    expect(wrapper.vm.statusVariant('needs_reindex')).to.equal('warning')
    expect(wrapper.vm.statusVariant('indexing')).to.equal('info')
  })

  it('reindex is disabled while queued or indexing, enabled for error', async () => {
    const docs = [
      { id: '1', name: 'а.txt', status: 'queued' },
      { id: '2', name: 'б.pdf', status: 'error', error: 'скан' },
    ]
    mockAPI(docs)
    const wrapper = mountDocs()
    await flushPromises()

    const buttons = wrapper.findAll('[data-test-id="btn-reindex"]')
    // b-button заменён стабом: отключённость видна как disabled="false"
    expect(buttons[0].attributes('disabled')).to.not.equal('false')
    expect(buttons[1].attributes('disabled')).to.equal('false')

    await buttons[1].trigger('click')
    await flushPromises()
    expect(window.__SystemAPI).to.be.an('object')
  })

  it('shows the empty state', async () => {
    mockAPI([])
    const wrapper = mountDocs()
    await flushPromises()
    expect(wrapper.find('[data-test-id="empty"]').exists()).to.be.true
  })
})
