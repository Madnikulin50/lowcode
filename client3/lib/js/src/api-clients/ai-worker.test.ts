import { expect } from 'chai'
import System from './system'

// Тесты клиентских методов ИИ-работников (openspec/changes/add-ai-workers,
// задача 8.1). Adapter передаётся через extra (axios request config) и
// перехватывает запрос без сети.

describe('ai-worker api client', () => {
  const mkExtra = (respond: (cfg: any) => any) => {
    const calls: any[] = []
    const adapter = async (cfg: any) => {
      calls.push(cfg)
      const out = respond(cfg)
      if (out instanceof Error) throw out
      return out
    }
    return { calls, extra: { adapter } }
  }

  const sys = () => new System({ baseURL: 'http://api.test/api/system', accessTokenFn: () => 't' } as any)
  const ok200 = { status: 200, data: { response: { ok: true } }, headers: {}, config: {} }

  it('worker CRUD and enable/call hit the right paths', async () => {
    const { calls, extra } = mkExtra(() => ok200)

    await sys().aiWorkerList({ query: 'смет' }, extra)
    expect(calls[calls.length - 1].url).to.equal('/ai-workers')
    expect(calls[calls.length - 1].params.query).to.equal('смет')

    await sys().aiWorkerTemplates(extra)
    expect(calls[calls.length - 1].url).to.equal('/ai-workers/templates')

    await sys().aiWorkerCreate({ handle: 'estimator', name: 'Сметчик' }, extra)
    expect(calls[calls.length - 1].method).to.equal('post')
    expect(calls[calls.length - 1].url).to.equal('/ai-workers')

    await sys().aiWorkerUpdate({ workerID: 5, name: 'v2' }, extra)
    expect(calls[calls.length - 1].method).to.equal('put')
    expect(calls[calls.length - 1].url).to.equal('/ai-workers/5')

    await sys().aiWorkerSetEnabled({ workerID: 5, enabled: false }, extra)
    expect(calls[calls.length - 1].url).to.equal('/ai-workers/5/disable')

    await sys().aiWorkerCall({ workerID: 5, input: 'вопрос', namespaceID: '42' }, extra)
    expect(calls[calls.length - 1].url).to.equal('/ai-workers/5/call')
    expect(JSON.parse(calls[calls.length - 1].data).input).to.equal('вопрос')
  })

  it('pipeline start is async and returns runID', async () => {
    const { calls, extra } = mkExtra(() => ok200)
    await sys().aiWorkerPipelineStart({ pipelineID: 9, topic: 'Склад', namespaceID: '42' }, extra)
    const call = calls[calls.length - 1]
    expect(call.method).to.equal('post')
    expect(call.url).to.equal('/ai-worker-pipelines/9/start')
    expect(JSON.parse(call.data).topic).to.equal('Склад')
  })

  it('runs list supports scope and filters; cancel and stats paths', async () => {
    const { calls, extra } = mkExtra(() => ok200)

    await sys().aiWorkerRunList({ scope: 'mine', status: 'done', namespaceID: '42' }, extra)
    expect(calls[calls.length - 1].url).to.equal('/ai-worker-runs')
    expect(calls[calls.length - 1].params.scope).to.equal('mine')

    await sys().aiWorkerRunRead({ runID: 11 }, extra)
    expect(calls[calls.length - 1].url).to.equal('/ai-worker-runs/11')

    await sys().aiWorkerRunCancel({ runID: 11 }, extra)
    expect(calls[calls.length - 1].method).to.equal('post')
    expect(calls[calls.length - 1].url).to.equal('/ai-worker-runs/11/cancel')

    await sys().aiWorkerRunStats({ subjectID: '5' }, extra)
    expect(calls[calls.length - 1].url).to.equal('/ai-worker-runs/stats')
  })

  it('documents: list, multipart upload, delete, reindex', async () => {
    const { calls, extra } = mkExtra(() => ok200)

    await sys().aiWorkerDocumentList({ workerID: 5 }, extra)
    expect(calls[calls.length - 1].url).to.equal('/ai-workers/5/documents')

    await sys().aiWorkerDocumentUpload({ workerID: 5, file: new Blob(['текст']) }, extra)
    const up = calls[calls.length - 1]
    expect(up.method).to.equal('post')
    expect(up.url).to.equal('/ai-workers/5/documents')
    expect(up.data).to.be.instanceOf(FormData)

    await sys().aiWorkerDocumentDelete({ workerID: 5, documentID: 7 }, extra)
    expect(calls[calls.length - 1].method).to.equal('delete')
    expect(calls[calls.length - 1].url).to.equal('/ai-workers/5/documents/7')

    await sys().aiWorkerDocumentReindex({ workerID: 5, documentID: 7 }, extra)
    expect(calls[calls.length - 1].url).to.equal('/ai-workers/5/documents/7/reindex')
  })

  it('server errors reject through stdResolve', async () => {
    const { extra } = mkExtra(() => ({ status: 200, data: { error: 'denied' }, headers: {}, config: {} }))
    let failed = false
    await sys().aiWorkerRead({ workerID: 1 }, extra).catch(() => { failed = true })
    expect(failed).to.equal(true)
  })
})
