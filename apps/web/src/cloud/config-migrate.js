export function migrateConfig(source, schema, keepOld = true) {
  const changes = []
  const type = (v) =>
    v === null
      ? 'null'
      : Array.isArray(v)
        ? 'array'
        : typeof v === 'object'
          ? 'object'
          : typeof v === 'number'
            ? Number.isInteger(v)
              ? 'integer'
              : 'number'
            : typeof v
  function walk(value, spec, path, exists) {
    const compatible =
      exists &&
      (!spec.type ||
        type(value) === spec.type ||
        (spec.type === 'number' && typeof value === 'number')) &&
      (!spec.enum || spec.enum.includes(value))
    if (!compatible) {
      changes.push({
        path: path.join('.'),
        kind: exists ? '类型冲突：已使用新默认值，请核对' : '新增：请核对默认值',
      })
      value = Object.hasOwn(spec, 'default')
        ? structuredClone(spec.default)
        : ({ object: {}, array: [], string: '', boolean: false, integer: 0, number: 0, null: null }[
            spec.type
          ] ?? null)
    }
    if (spec.type === 'object') {
      const result = {}
      for (const [key, child] of Object.entries(spec.properties || {}))
        Object.defineProperty(result, key, {
          value: walk(value?.[key], child, [...path, key], !!value && Object.hasOwn(value, key)),
          enumerable: true,
          writable: true,
          configurable: true,
        })
      for (const key of Object.keys(value || {}))
        if (!Object.hasOwn(spec.properties || {}, key)) {
          const keep = keepOld && spec.additionalProperties !== false
          changes.push({ path: [...path, key].join('.'), kind: keep ? '旧字段：保留' : '旧字段：移除' })
          if (keep)
            Object.defineProperty(result, key, {
              value: structuredClone(value[key]),
              enumerable: true,
              writable: true,
              configurable: true,
            })
        }
      return result
    }
    if (spec.type === 'array')
      return value.map((item, i) => walk(item, spec.items || {}, [...path, String(i)], true))
    if (compatible) changes.push({ path: path.join('.'), kind: '沿用旧值' })
    return structuredClone(value)
  }
  return { content: walk(source, schema, [], true), changes }
}
