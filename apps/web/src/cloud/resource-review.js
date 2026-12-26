import { escape as e, select, field, date } from './ui.js'

const probes = {
  regions: '云主机地域',
  storage: '对象存储',
  dns: '云解析',
  gtm: '流量调度',
  zones: 'CF 解析',
  billing: '账单',
}
function modes(provider) {
  if (provider === 'cloudflare') return ['zones']
  return provider === 'aliyun'
    ? ['regions', 'dns', 'gtm', 'storage', 'billing']
    : ['regions', 'storage', 'billing']
}
export function accountStatus(a) {
  const p = a.probe
  const names = modes(a.provider)
    .map((x) => probes[x])
    .join(' · ')
  return `<div class="resource-summary"><small>支持查询　${e(names)}</small>
 <small>${p ? `最近校验　${e(probes[p.check])} · ${e(date(p.at))} · ${p.ok ? '通过' : e(p.reason)}` : '尚未校验接口权限'}</small>
 ${a.references.length ? `<small>分发目标　${e(a.references.join('、'))}</small>` : ''}</div>`
}
export function probeFields(a, edit) {
  const provider = a.provider
  const check =
    probes[a.probe?.check] && modes(provider).includes(a.probe.check)
      ? a.probe.check
      : modes(provider)[0]
  return `<div class="form-grid">${select(
    'check',
    edit ? '更换凭据时验证' : '验证接口',
    modes(provider).map((value) => ({ value, label: probes[value] })),
    check,
  )}
 ${field('region', '存储地域 ID', '', 'text', 'placeholder="填写云端存储地域"')}</div>`
}
export function wireProbe(form, edit = false) {
  if (!form?.elements.check) return
  const checked = form.elements.check
  function update() {
    const region = form.elements.region
    const on = checked.value === 'storage'
    region.disabled = !on
    region.required = on && !edit
    region.closest('.field').hidden = !on
  }
  checked.addEventListener('change', update)
  update()
}
export function describeObject(result) {
  const notes = result.references.map(
    (ref) => ref.name + (ref.plans.length ? '（' + ref.plans.join('、') + '）' : ''),
  )
  const record = result.published
  return `<section class="resource-summary">
 <strong>配置分发引用 · ${notes.length} 个目标</strong>
 ${notes.map((v) => '<p>' + e(v) + '</p>').join('')}
 ${record ? `<p>最近成功分发 · 版本 #${e(record.version_id)} · ${e(date(record.started_at))}</p><p>发布时 SHA-256</p><code>${e(record.checksum)}</code>` : ''}
 <small>仅核对本面板的分发记录，云端文件可能已被替换。外部链接和其他系统的引用需另行核实。</small></section>`
}
