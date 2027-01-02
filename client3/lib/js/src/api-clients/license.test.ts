import { expect } from 'chai'
import System from './system'
import Compose from './compose'

// Тесты клиентских методов лицензирования (specs/010-namespace-agent-licensing,
// contracts/ui-and-i18n.md §1.1–1.2). Adapter передаётся через extra
// (axios request config) и перехватывает запрос без сети.

describe('license api client', () => {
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
  const comp = () => new Compose({ baseURL: 'http://api.test/api/compose', accessTokenFn: () => 't' } as any)

  const ok200 = { status: 200, data: { response: { state: 'valid' } }, headers: {}, config: {} }

  it('licenseStatus hits GET /license/status without /system prefix', async () => {
    const { calls, extra } = mkExtra(() => ok200)
    await sys().licenseStatus(extra)
    expect(calls[0].method).to.equal('get')
    expect(calls[0].url).to.equal('/license/status')
    expect(calls[0].url).to.not.contain('/system')
  })

  it('licenseRequestCode sends only mode/source', async () => {
    const { calls, extra } = mkExtra(() => ok200)
    await sys().licenseRequestCode({ mode: 'host', source: 'machine-id', extraField: 'bad' }, extra)
    expect(calls[0].url).to.equal('/license/request-code')
    expect(JSON.parse(calls[0].data)).to.deep.equal({ mode: 'host', source: 'machine-id' })
  })

  it('licensePrecheck omits namespaceIDs when key absent, keeps [] / null / value', async () => {
    const { calls, extra } = mkExtra(() => ok200)
    const s = sys()

    await s.licensePrecheck({ token: 'LIC1.a.b.c' }, extra)
    expect(JSON.parse(calls[0].data)).to.not.have.property('namespaceIDs')

    await s.licensePrecheck({ token: 'LIC1.a.b.c', namespaceIDs: [] }, extra)
    expect(JSON.parse(calls[1].data).namespaceIDs).to.deep.equal([])

    await s.licensePrecheck({ token: 'LIC1.a.b.c', namespaceIDs: null }, extra)
    expect(JSON.parse(calls[2].data).namespaceIDs).to.equal(null)

    await s.licensePrecheck({ token: 'LIC1.a.b.c', namespaceIDs: ['501', '502'] }, extra)
    expect(JSON.parse(calls[3].data).namespaceIDs).to.deep.equal(['501', '502'])
  })

  it('serialConfirm passed only when present', async () => {
    const { calls, extra } = mkExtra(() => ok200)
    const s = sys()
    await s.licenseActivate({ token: 'LIC1.a.b.c' }, extra)
    expect(JSON.parse(calls[0].data)).to.not.have.property('serialConfirm')
    await s.licenseActivate({ token: 'LIC1.a.b.c', serialConfirm: '' }, extra)
    expect(JSON.parse(calls[1].data).serialConfirm).to.equal('')
  })

  it('licenseNamespaceReserve builds escaped URL and validates reserved', async () => {
    const { calls, extra } = mkExtra(() => ok200)
    const s = sys()

    await s.licenseNamespaceReserve({ namespaceID: '501', reserved: false }, extra)
    expect(calls[0].url).to.equal('/license/namespaces/501')
    expect(JSON.parse(calls[0].data)).to.deep.equal({ reserved: false })

    await s.licenseNamespaceReserve({ namespaceID: 501, reserved: true }, extra)
    expect(calls[1].url).to.equal('/license/namespaces/501')

    await s.licenseNamespaceReserve({ namespaceID: '50/1', reserved: true }, extra)
    expect(calls[2].url).to.equal('/license/namespaces/50%2F1')

    let rejected = false
    try {
      await s.licenseNamespaceReserve({ namespaceID: '1', reserved: undefined }, extra)
    } catch (e: any) {
      rejected = true
      expect(e.message).to.contain('reserved')
    }
    expect(rejected).to.equal(true)
    expect(calls.length).to.equal(3)
  })

  it('rejects error envelopes with meta.code', async () => {
    const { extra } = mkExtra(() => ({
      status: 200,
      data: { error: { message: 'quota', meta: { code: 'namespace_quota_exceeded' } } },
      headers: {},
      config: {},
    }))
    try {
      await sys().licenseStatus(extra)
      expect.fail('must reject')
    } catch (e: any) {
      expect(e.meta.code).to.equal('namespace_quota_exceeded')
      expect(e.message).to.equal('quota')
    }
  })

  it('keeps meta.details on conflicts', async () => {
    const { extra } = mkExtra(() => ({
      status: 200,
      data: { error: { message: 'conflict', meta: { code: 'license_slot_conflict', details: { conflicts: [{ namespaceID: '501' }] } } } },
      headers: {},
      config: {},
    }))
    try {
      await sys().licensePrecheck({ token: 'LIC1.a.b.c' }, extra)
      expect.fail('must reject')
    } catch (e: any) {
      expect(e.meta.code).to.equal('license_slot_conflict')
      expect(e.meta.details.conflicts).to.have.length(1)
    }
  })

  it('licenseActivations and licenseNamespaces pass params', async () => {
    const { calls, extra } = mkExtra(() => ok200)
    const s = sys()
    await s.licenseActivations({ limit: 10, pageCursor: 'abc' }, extra)
    expect(calls[0].params).to.deep.equal({ limit: 10, pageCursor: 'abc' })
    await s.licenseNamespaces({ query: 'backup' }, extra)
    expect(calls[1].params).to.deep.equal({ query: 'backup' })
  })

  it('compose licenseAvailability hits GET /license/availability', async () => {
    const { calls, extra } = mkExtra(() => ok200)
    await comp().licenseAvailability(extra)
    expect(calls[0].url).to.equal('/license/availability')
  })
})
