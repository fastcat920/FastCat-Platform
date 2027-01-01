import { useState } from 'react'
import { ArrowRight } from 'lucide-react'
import { Modal, EditorBar, useApp, useTask } from './ui'
import {
  choices,
  defaults,
  endpoint,
  kinds,
  nodeKind,
  protocols,
  type Catalog,
  type Draft,
  type NodeDefinition,
} from './legacy-model'
import { LegacyTransport, LegacyCredentials, Select } from './legacy-transport'
import { LegacyEntries, LegacyPolicies } from './legacy-entries'

type Props = { data: Catalog; initial: Draft; close: () => void; saved: (source: string) => void }
export function LegacyEditor({ data, initial, close, saved }: Props) {
  const { api, notify } = useApp()
  const { busy, submit } = useTask()
  const { original } = initial
  const [n, setNode] = useState(initial.node)
  const [src, setSrc] = useState(initial.source || 'fcboard')
  const [access, assign] = useState(initial.access)
  const [tags, setTags] = useState(n.tags?.join('、') || '')
  const [search, find] = useState('')
  const [number, setNumber] = useState(original?.number || 0)
  const groups = data.groups.filter((g) => g.name.toLowerCase().includes(search.trim().toLowerCase()))
  const rows = data.nodes.filter((r) => r.source === src)
  const parent = rows.find((r) => r.node.id === n.parent)
  const children = rows.filter((r) => n.id && r.node.parent === n.id)
  const kind = nodeKind(n)
  const choicesForKind = choices(kind)
  const roots = rows.filter((r) => r.node.id !== n.id && !r.node.parent && nodeKind(r.node) === kind)
  const primary = n.entries.find((e) => e.primary)
  const fixed = n.enabled || children.length > 0
  const change = (patch: Partial<NodeDefinition>) => setNode((old) => ({ ...old, ...patch }))
  const switchProtocol = (protocol: string, kind = nodeKind(n)) => {
    change({
      kind,
      protocol,
      options: defaults(protocol),
      pin: '',
      sni: '',
      parent: 0,
      entries: n.entries.map((e) => ({ ...e, ports: undefined })),
    })
  }
  const changeParent = (value: string) => {
    const p = roots.find((r) => r.node.id === Number(value))?.node
    if (p) {
      change({
        parent: p.id,
        protocol: p.protocol,
        rate_bp: p.rate_bp,
        options: undefined,
        sni: '',
        pin: '',
        entries: n.entries.map((e) => ({
          ...e,
          ports: p.protocol.startsWith('hysteria') ? e.ports : undefined,
        })),
      })
    } else switchProtocol(n.protocol)
  }
  const apply = submit(async (form) => {
    const name = n.name.trim()
    if (!name || !src) return notify('请填写节点名称和数据来源', true)
    if (n.parent && !parent) return notify('父节点已不可用，请重新选择。', true)
    const entries = n.entries.map((e) => ({ ...e, name: e.name.trim(), host: e.host.trim() }))
    const seen = new Set(['主入口'])
    const addresses = new Set<string>()
    for (const e of entries) {
      if (!/^[A-Za-z0-9.:_-]{1,253}$/.test(e.host) || e.host.split(':').length === 2)
        return notify('入口请输入域名或 IP，不含协议和端口。', true)
      if (!e.disabled) {
        const address = e.host.toLowerCase().replace(/\.$/, '') + '|' + e.port
        if (addresses.has(address)) return notify('已启用的入口地址和端口不能重复。', true)
        addresses.add(address)
      }
      if (!e.primary && !e.disabled) {
        if (!e.name || seen.has(e.name))
          return notify('备用入口名称不能为空、重复或使用“主入口”。', true)
        seen.add(e.name)
      }
    }
    for (const [index, policy] of n.policies.entries()) {
      const { min_version: min, max_version: max } = policy
      if (
        !policy.disabled &&
        min &&
        max &&
        /^[0-9.]+$/.test(min) &&
        /^[0-9.]+$/.test(max) &&
        min.localeCompare(max, 'en', { numeric: true }) > 0
      )
        return notify('策略 ' + (index + 1) + ' 的最低版本不能高于最高版本。', true)
    }
    const raw = String(form.get('private') || '').trim()
    let secret: unknown
    if (raw) {
      try {
        secret = JSON.parse(raw)
        if (!secret || Array.isArray(secret) || typeof secret !== 'object') throw Error()
      } catch {
        return notify('服务端配置需要填写有效的 JSON 对象。', true)
      }
    }
    const rate_bp = parent?.node.rate_bp ?? Math.round(Number(form.get('rate')) * 10000)
    const tagsList = [
      ...new Set(
        tags
          .split(/[、,，]/)
          .map((v) => v.trim())
          .filter(Boolean),
      ),
    ]
    const node = { ...n, name, entries, rate_bp, tags: tagsList }
    const out = await api.request<{ id: number }>(endpoint, {
      action: 'save',
      source: src,
      revision: original?.revision || 0,
      number,
      node,
      access,
      token: String(form.get('token') || ''),
      private: secret,
      clear_private: form.has('clear_private'),
    })
    notify(
      original
        ? '旧版节点已保存'
        : '已创建 ' + protocols[n.protocol] + ' #' + (out.id % 4294967296) + '，默认停用',
    )
    saved(src)
  })
  return (
    <Modal title={initial.title} close={close} editForm locked={busy}>
      <form className="stack lcForm" onSubmit={apply}>
        <div className="lcPreview" aria-label="旧版节点预览">
          <strong>{n.name || '未命名节点'}</strong>
          <span>{protocols[n.protocol]}</span>
          <span>
            {primary?.host || '主入口'}:{primary?.port || '—'}
          </span>
          {parent && (
            <>
              <ArrowRight size={14} />
              <strong>{parent.node.name}</strong>
            </>
          )}
          <small>
            {n.enabled ? '启用中' : '已停用'}
            {n.hidden ? ' · 已隐藏' : ''}
          </small>
        </div>
        <section className="lcSection">
          <h3>节点信息</h3>
          <div className="lcGrid">
            <label>
              节点名称
              <input
                autoFocus
                required
                name="name"
                maxLength={120}
                placeholder="如 新加坡 01"
                value={n.name}
                onChange={(e) => change({ name: e.target.value })}
              />
            </label>
            <label>
              数据来源
              <input
                required
                value={src}
                disabled={!!original || !!n.parent}
                pattern="[a-zA-Z0-9][a-zA-Z0-9_\-]{0,62}"
                list="legacy-sources"
                onChange={(e) => setSrc(e.target.value.trim())}
              />
            </label>
            <datalist id="legacy-sources">
              {Array.from(new Set([...data.sources, ...data.nodes.map((r) => r.source)])).map((s) => (
                <option key={s} value={s} />
              ))}
            </datalist>
            <Select
              label="节点类型"
              value={kind}
              options={kinds}
              disabled={!!original}
              onChange={(k) => switchProtocol(k === 'v2node' ? 'fcn-v4' : k, k)}
            />
            <label>
              旧节点 ID
              <input
                type="number"
                min="1"
                max="4294967295"
                placeholder="留空自动分配"
                disabled={!!original}
                value={number || ''}
                onChange={(e) => setNumber(Number(e.target.value))}
              />
            </label>
            <Select
              label="父节点"
              disabled={fixed}
              value={String(n.parent)}
              options={{
                '0': '无 · 独立服务',
                ...Object.fromEntries(
                  roots.map((r) => [
                    r.node.id,
                    r.node.name + ' · ' + protocols[r.node.protocol] + ' #' + r.number,
                  ]),
                ),
              }}
              onChange={changeParent}
            />
            <Select
              label="节点协议"
              value={n.protocol}
              disabled={fixed || !!n.parent || Object.keys(choicesForKind).length === 1}
              options={choicesForKind}
              onChange={(v) => switchProtocol(v)}
            />
            {parent ? (
              <label>
                计费倍率
                <input disabled value={parent.node.rate_bp / 10000} />
              </label>
            ) : (
              <label>
                计费倍率
                <input
                  name="rate"
                  type="number"
                  step="0.0001"
                  min="0"
                  max="100"
                  required
                  defaultValue={n.rate_bp / 10000}
                />
              </label>
            )}
            <label>
              标签
              <input
                placeholder="多个标签用逗号分隔"
                value={tags}
                onChange={(e) => setTags(e.target.value)}
              />
            </label>
          </div>
          <label className="lcCheck">
            <input
              type="checkbox"
              checked={!n.hidden}
              onChange={(e) => change({ hidden: !e.target.checked })}
            />
            在旧客户端展示
          </label>
          {parent ? (
            <small>
              使用 {parent.node.name} 的服务端配置、协议和计费倍率。请将子节点入口转发到父节点。
            </small>
          ) : children.length > 0 ? (
            <small>
              关联 {children.length} 个子节点。隐藏父节点可以保留子节点服务，停用会同时暂停下发。
            </small>
          ) : n.enabled ? (
            <small>切换协议或关联父节点前，请先在列表中停用此节点。</small>
          ) : (
            !data.sources.includes(src) && (
              <small>请使用旧面板数据迁移时的来源标识。完成导入后可启用。</small>
            )
          )}
        </section>
        <LegacyEntries node={n} change={change} />
        {!n.parent && <LegacyTransport node={n} change={change} original={original} />}
        <section className="lcSection">
          <div className="lcHeading">
            <h3>权限组</h3>
            <small>已选 {access.length} 组</small>
          </div>
          {data.groups.length > 8 && (
            <input
              type="search"
              aria-label="搜索权限组"
              placeholder="搜索权限组"
              value={search}
              onChange={(e) => find(e.target.value)}
            />
          )}
          <div className="lcGroups">
            {groups.map((g) => (
              <label key={g.id} className="lcCheck">
                <input
                  type="checkbox"
                  checked={access.includes(g.id)}
                  onChange={(e) =>
                    assign(e.target.checked ? [...access, g.id] : access.filter((id) => id !== g.id))
                  }
                />
                {g.name}
              </label>
            ))}
          </div>
          {!groups.length && (
            <small>
              {data.groups.length ? '没有匹配的权限组' : '暂无权限组，可先保存节点，稍后分配。'}
            </small>
          )}
        </section>
        <LegacyPolicies node={n} change={change} />
        {original && n.protocol !== original.node.protocol && original.private && (
          <small className="lcWarn">保存新协议会清除原协议的高级服务端配置。请按新协议重新填写。</small>
        )}
        {!n.parent && (
          <LegacyCredentials
            node={n}
            change={change}
            original={
              original && n.protocol !== original.node.protocol
                ? { ...original, private: false, runtime: false }
                : original
            }
            key={n.protocol}
          />
        )}
        <EditorBar busy={busy}>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? '保存中…' : original ? '保存修改' : '保存节点'}
          </button>
        </EditorBar>
      </form>
    </Modal>
  )
}
