/* @vitest-environment jsdom */
/* eslint-disable no-unused-expressions */
import { describe, it, afterEach, vi } from 'vitest'
import { expect } from 'chai'
import { mount, flushPromises } from '@vue/test-utils'

// Переключатель «Ассистент / Работник / Конвейер» (add-ai-workers, задача
// 8.6): режимы скрыты, когда доступных работников нет; выбор работника из
// доступных в namespace; запуск конвейера с темой.

import WorkerLauncher from 'corteza-webapp-compose/src/components/Public/Page/AiChat/WorkerLauncher.vue'

function mockAPI ({ workers = [], pipelines = [] } = {}) {
  const calls = []
  window.__ComposeAPI = {
    aiWorkerOptions: async () => { calls.push('workers'); return workers },
  }
  window.__SystemAPI = {
    aiWorkerPipelineList: async () => { calls.push('pipelines'); return { set: pipelines } },
  }
  return calls
}

const mountLauncher = (props = {}) => mount(WorkerLauncher, {
  props: { namespaceID: '42', ...props },
  global: { mocks: { $t: (k) => k }, renderStubDefaultSlot: true },
})

describe('WorkerLauncher', () => {
  afterEach(() => { delete window.__ComposeAPI; delete window.__SystemAPI })

  it('hides worker and pipeline modes when nothing is available', async () => {
    mockAPI({ workers: [], pipelines: [] })
    const wrapper = mountLauncher()
    await flushPromises()
    expect(wrapper.find('[data-test-id="worker-launcher"]').exists()).to.be.false
  })

  it('lists only workers callable in the namespace', async () => {
    mockAPI({
      workers: [
        { id: '1', handle: 'estimator', name: 'Сметчик' },
        { id: '2', handle: 'jurist', name: 'Юрист' },
      ],
    })
    const wrapper = mountLauncher()
    await flushPromises()
    await wrapper.find('[data-test-id="mode-worker"]').trigger('click')
    const options = wrapper.find('[data-test-id="worker-select"]').findAll('option')
    expect(options).to.have.length(2)
    expect(options[0].text()).to.contain('Сметчик')
  })

  it('worker mode emits the selected worker', async () => {
    mockAPI({ workers: [{ id: '1', handle: 'estimator', name: 'Сметчик' }] })
    const wrapper = mountLauncher()
    await flushPromises()
    await wrapper.find('[data-test-id="mode-worker"]').trigger('click')
    const emitted = wrapper.emitted('call-worker')
    expect(emitted).to.have.length(1)
    expect(emitted[0][0].worker).to.equal('estimator')
  })

  it('pipeline start requires a topic and emits pipelineID + topic', async () => {
    mockAPI({
      workers: [{ id: '1', handle: 'estimator', name: 'Сметчик' }],
      pipelines: [{ id: '9', handle: 'review', name: 'Оценка', enabled: true }],
    })
    const wrapper = mountLauncher()
    await flushPromises()
    await wrapper.find('[data-test-id="mode-pipeline"]').trigger('click')

    const start = wrapper.find('[data-test-id="pipeline-start"]')
    // без темы запуск отключён
    expect(start.attributes('disabled')).to.exist

    wrapper.vm.topic = 'Строительство склада'
    await wrapper.vm.$nextTick()
    expect(start.attributes('disabled')).to.not.exist
    await start.trigger('click')
    const emitted = wrapper.emitted('start-pipeline')
    expect(emitted).to.have.length(1)
    expect(emitted[0][0].pipelineID).to.equal('9')
    expect(emitted[0][0].topic).to.contain('склада')
  })
})
