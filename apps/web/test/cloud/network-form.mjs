import assert from 'node:assert/strict'
import {
  preferredZone,
  networkOptions,
  usableSubnet,
  networkFields,
} from '../../src/cloud/server-network.js'
const zones = [
  { value: 'empty', label: 'A' },
  { value: 'ready', label: 'B' },
]
const catalog = {
  vpcs: [
    { value: 'vpc-a', available: true },
    { value: 'vpc-b', available: true },
  ],
  subnets: [
    { value: 'full', vpc: 'vpc-a', zone: 'empty', available: true, free_ips: 0 },
    { value: 'pending', vpc: 'vpc-a', zone: 'empty', available: false },
    { value: 'good', vpc: 'vpc-b', zone: 'ready', available: true, free_ips: 12 },
  ],
}
assert.equal(preferredZone(zones, catalog), 'ready')
assert.equal(preferredZone(zones, catalog, 'empty'), 'empty')
assert.equal(preferredZone(zones, { vpcs: [], subnets: [] }), 'empty')
assert.equal(preferredZone(zones, null), 'empty')
assert.equal(preferredZone([], null), '')
assert.deepEqual(
  networkOptions(catalog, 'ready').subnets.map((s) => s.value),
  ['good'],
)
assert.equal(networkOptions(catalog, 'ready').vpc, 'vpc-b')
assert.equal(networkOptions(catalog, 'ready', 'vpc-a').subnets.length, 0)
assert.equal(networkOptions(catalog, 'empty').subnets.length, 0)
assert.equal(usableSubnet({ available: true, free_ips: 0 }), false)
assert.equal(usableSubnet({ available: false }), false)
assert.equal(usableSubnet({ available: true }), true)
assert.match(networkFields('aliyun'), /交换机/)
assert.match(networkFields('tencent'), /子网/)
assert.match(networkFields('tencent'), /确认创建并选中/)
console.log(
  'PASS: prefer zones with usable subnets, preserve original zone, VPC filtering, full/pending exclusion and empty network guidance',
)
