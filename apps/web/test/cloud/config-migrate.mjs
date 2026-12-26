import assert from 'node:assert/strict'
import { migrateConfig } from '../../src/cloud/config-migrate.js'
const source = { same: 'old', removed: true, changed: 'wrong', nested: { a: 5 }, list: [{ x: 2 }] }
const schema = {
  type: 'object',
  properties: {
    same: { type: 'string', default: 'new' },
    changed: { type: 'boolean', default: false },
    added: { type: 'string', default: 'added' },
    nested: { type: 'object', properties: { a: { type: 'integer' } } },
    list: {
      type: 'array',
      items: {
        type: 'object',
        properties: { x: { type: 'integer' }, y: { type: 'boolean', default: true } },
      },
    },
  },
}
const result = migrateConfig(source, schema, true)
assert.equal(result.content.same, 'old')
assert.equal(result.content.changed, false)
assert.equal(result.content.removed, true)
assert.equal(result.content.added, 'added')
assert.equal(result.content.list[0].y, true)
assert.equal(result.content.list[0].x, 2)
assert.equal(migrateConfig(source, schema, false).content.removed, undefined)
assert.equal(source.changed, 'wrong')
assert.equal(source.list[0].y, undefined)
assert.ok(result.changes.some((c) => c.kind.includes('类型冲突')))
console.log(
  'PASS: recursive migration, defaults, conflicts, old-field decisions, arrays and source isolation',
)
