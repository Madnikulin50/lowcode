import { expect } from 'chai'
import System from './system'

// Тесты методов агентов лицензирования US2 (contracts/ui-and-i18n.md).

describe('license agents api client', () => {
  const mkExtra = () => {
    const seen: any[] = []
    const adapter = async (cfg: any) => {
      seen.push(cfg)
      return { status: 200, data: { response: { grants: [], endpoints: [{ handle: 'cmdb', baseURL: 'http://cmdb:8085/api' }] } }, headers: {}, config: cfg }
    }
    return { seen, extra: { adapter } }
  }

  const sys = () => new System({ baseURL: 'http://api.test/api/system', accessTokenFn: () => 't' } as any)

  it('licenseAgents hits GET /license/agents without /system prefix', async () => {
    const { seen, extra } = mkExtra()
    const res: any = await sys().licenseAgents({}, extra)
    expect(String(seen[0].method).toLowerCase()).to.equal('get')
    expect(seen[0].url).to.equal('/license/agents')
    expect(seen[0].url).to.not.contain('/system')
    expect(res.endpoints[0].handle).to.equal('cmdb')
    expect(res.response).to.equal(undefined)
  })

  it('licenseAgents supports empty-args call', async () => {
    const { seen, extra } = mkExtra()
    await (sys() as any).licenseAgents(undefined, extra)
    expect(seen[0].url).to.equal('/license/agents')
  })

  it('licenseProbeAgentLease posts only handle/baseURL', async () => {
    const { seen, extra } = mkExtra()
    await sys().licenseProbeAgentLease({ handle: 'cmdb' }, extra)
    expect(String(seen[0].method).toLowerCase()).to.equal('post')
    expect(seen[0].url).to.equal('/license/agents/probe-lease')
    const body = typeof seen[0].data === 'string' ? JSON.parse(seen[0].data) : seen[0].data
    expect(body.handle).to.equal('cmdb')
    expect('baseURL' in body).to.equal(false)

    await sys().licenseProbeAgentLease({ handle: 'cmdb', baseURL: 'http://cmdb:8085/api' }, extra)
    const body2 = typeof seen[1].data === 'string' ? JSON.parse(seen[1].data) : seen[1].data
    expect(body2.baseURL).to.equal('http://cmdb:8085/api')
  })
})
