import assert from 'node:assert/strict'
import { gtmScope, gtmReceipt } from '../../src/cloud/gtm.js'
assert.deepEqual(
  gtmScope(
    { ScheduleDomainName: 'EXAMPLE.net.' },
    { ScheduleZoneName: 'example.net', ScheduleHostname: '@' },
    { Address: '192.0.2.77' },
  ),
  ['example.net', '192.0.2.77'],
)
const receipt = gtmReceipt(
  {
    partial: true,
    steps: [{ verification: 'confirmed', request_id: '<script>' }, { verification: 'unavailable' }],
  },
  ['修改名称', '配置地址', '启用'],
)
assert.match(
  receipt,
  /1 \/ 3 步.*修改名称 · 回读一致 · &lt;script&gt;.*配置地址 · 待核实.*启用 · 未执行/,
)
assert.ok(!receipt.includes('<script>'))
import { nextCertificateNotice } from '../../src/cloud/certificates.js'
import { references, recordSummary, receiptView } from '../../src/cloud/record-review.js'
const now = 1798128000,
  day = 86400
const cert = { domain: 'edge.example.net', channel_id: 9, expires: now + 14 * day }
assert.equal(nextCertificateNotice({ ...cert, channel_id: 0 }, now), '未配置')
assert.match(nextCertificateNotice({ ...cert, error: 'offline' }, now), /等待检测/)
assert.match(nextCertificateNotice({ ...cert, expires: now + 32 * day }, now), /^到期前 30 天/)
assert.match(nextCertificateNotice(cert, now), /^到期前 14 天 · 下次检测/)
const reminded = { ...cert, last_notice: [cert.domain, 9, cert.expires, 14].join(':') }
assert.match(nextCertificateNotice(reminded, now), /^到期前 7 天/)
assert.match(nextCertificateNotice({ ...reminded, channel_id: 10 }, now), /^到期前 14 天/)
assert.match(nextCertificateNotice(reminded, cert.expires + 4), /^到期时/)
assert.match(
  nextCertificateNotice(
    { ...cert, last_notice: [cert.domain, 9, cert.expires, 0].join(':') },
    cert.expires,
  ),
  /已提交/,
)
assert.match(
  references({
    links: [{ name: '<b>unsafe</b>', domain: cert.domain, usage: '节点地址', enabled: false }],
  }),
  /&lt;b&gt;unsafe.*未启用/,
)
const prev = { RR: 'edge', Value: '192.0.2.1', Type: 'A', TTL: 600 }
const next = { ...prev, RR: '@', Value: '<textarea>sample' }
const view = recordSummary({ certificates: ['example.net'] }, prev, next, 'example.net')
assert.match(view, /edge\.example\.net/)
assert.match(view, /&lt;textarea&gt;sample/)
assert.match(view, /面板关联 · 1 处/)
const target = { account: '1', domain: 'example.net', zone: '' }
const dnsReceipt = { ...target, ok: false, when: Date.now(), name: cert.domain }
assert.match(receiptView({ ...target, dnsReceipt }), /回读待核实/)
assert.equal(receiptView({ ...target, dnsReceipt, account: '2' }), '')
console.log(
  'PASS certificate reminder thresholds, same-channel deduplication, DNS previews and receipt scope',
)
