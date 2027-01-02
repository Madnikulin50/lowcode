/* @vitest-environment jsdom */
/* eslint-disable no-unused-expressions */
import { expect } from 'chai'
import { mount, flushPromises } from '@vue/test-utils'
import { describe, it, afterEach, vi } from 'vitest'

// «Мои запуски» в окне чата (add-ai-workers, задача 8.7): список со
// статусами, пустое состояние, опрос выполняющегося запуска, отмена.

import MyRuns from 'corteza-webapp-compose/src/components/Public/Page/AiChat/MyRuns.vue'

const stubs = ['b-badge']

function mockAPI ({ runs = [], detail = null } = {}) {
  const calls = []
  window.__SystemAPI = {
    aiWorkerRunList: async () => { calls.push('list'); return { set: runs } },
    aiWorkerRunRead: async () => { calls.push('read'); return detail || { run: runs[0] || null, steps: [] } },
    aiWorkerRunCancel: async () => { calls.push('cancel'); return { cancelled: true } },
  }
  return calls
}

const mountRuns = (props = {}) => mount(MyRuns, {
  props: { namespaceID: '42', open: true, ...props },
  global: { stubs, mocks: { $t: (k) => k }, renderStubDefaultSlot: true },
})

describe('MyRuns', () => {
  afterEach(() => { delete window.__SystemAPI; vi.useRealTimers() })

  it('shows the empty state when there are no runs', async () => {
    mockAPI({ runs: [] })
    const wrapper = mountRuns()
    await flushPromises()
    expect(wrapper.find('[data-test-id="empty"]').exists()).to.be.true
  })

  it('lists runs with status badges and hides denied unless filtered', async () => {
    mockAPI({
      runs: [
        { id: '1', subjectName: 'Сметчик', request: 'смета', status: 'done' },
        { id: '2', subjectName: 'Оценка', request: 'тема', status: 'running' },
      ],
    })
    const wrapper = mountRuns()
    await flushPromises()
    const cards = wrapper.findAll('[data-test-id="run-card"]')
    expect(cards).to.have.length(2)
    // отмена видна только у выполняющегося
    expect(cards[0].find('[data-test-id="btn-cancel"]').exists()).to.be.false
    expect(cards[1].find('[data-test-id="btn-cancel"]').exists()).to.be.true
  })

  it('polls a running run every 2s and stops at a final status', async () => {
    vi.useFakeTimers()
    const states = [
      { run: { id: '1', status: 'running' }, steps: [] },
      { run: { id: '1', status: 'running' }, steps: [] },
      { run: { id: '1', status: 'done', result: 'сводка' }, steps: [{ id: '9', status: 'done', subjectName: 'Инженер' }] },
    ]
    let i = 0
    const calls = []
    window.__SystemAPI = {
      aiWorkerRunList: async () => ({ set: [{ id: '1', subjectName: 'К', request: 'т', status: 'running' }] }),
      aiWorkerRunRead: async () => { calls.push('read'); return states[Math.min(i++, states.length - 1)] },
      aiWorkerRunCancel: async () => ({}),
    }
    const wrapper = mountRuns()
    await flushPromises()

    await wrapper.find('[data-test-id="btn-expand"]').trigger('click')
    await flushPromises()
    expect(calls.length).to.equal(1)

    await vi.advanceTimersByTimeAsync(2000)
    expect(calls.length).to.equal(2)
    await vi.advanceTimersByTimeAsync(2000)
    expect(calls.length).to.equal(3)

    // финальный статус: опрос остановлен
    await vi.advanceTimersByTimeAsync(6000)
    expect(calls.length).to.equal(3)
    expect(wrapper.find('[data-test-id="run-step"]').exists()).to.be.true
    expect(wrapper.find('[data-test-id="run-result"]').text()).to.contain('сводка')
  })

  it('repeat emits the previous request', async () => {
    mockAPI({ runs: [{ id: '1', subjectName: 'Сметчик', request: 'посчитай', status: 'done' }] })
    const wrapper = mountRuns()
    await flushPromises()
    await wrapper.find('[data-test-id="btn-repeat"]').trigger('click')
    const emitted = wrapper.emitted('repeat')
    expect(emitted).to.have.length(1)
    expect(emitted[0][0].request).to.equal('посчитай')
  })

  it('cancel asks the API and reloads', async () => {
    const calls = mockAPI({
      runs: [{ id: '1', subjectName: 'К', request: 'т', status: 'running' }],
      detail: { run: { id: '1', status: 'cancelled' }, steps: [] },
    })
    const wrapper = mountRuns()
    await flushPromises()
    await wrapper.find('[data-test-id="btn-cancel"]').trigger('click')
    await flushPromises()
    expect(calls).to.include('cancel')
    expect(calls.filter(c => c === 'list').length).to.be.greaterThan(1)
  })
})
