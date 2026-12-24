import { useState } from 'react'
import { AdminTable } from './admin-table'
import { useApp, useTask, Modal, field, Empty } from './ui'
import type { EgressPolicy } from './contracts'

export type Outlet = {
  id: string
  version: number
  name: string
  config: { protocol: string; address: string; port: number; method?: string; user?: string }
}
export function Outlets({ rows, policies }: { rows: Outlet[]; policies: EgressPolicy[] }) {
  const { api, notify, reload } = useApp(),
    { busy, run, submit } = useTask()
  const [edit, open] = useState<Outlet | null>(),
    [remove, confirm] = useState<Outlet>()
  const [kind, setKind] = useState('shadowsocks')
  const close = () => {
    open(undefined)
    confirm(undefined)
  }
  const refs = (v: Outlet) =>
    policies.filter(
      (p) => p.default === 'proxy:' + v.id || p.rules.some((r) => r.action === 'proxy:' + v.id),
    )
  return (
    <div className="stack">
      <div className="taskBar">
        <small>
          出口凭证只下发给使用该路由的落地 Agent。检测从面板发起，仅验证代理能否建立 TLS 连接。
        </small>
        <button
          className="primary"
          onClick={() => {
            open(null)
            setKind('shadowsocks')
          }}
        >
          添加出口
        </button>
      </div>
      {rows.length ? (
        <AdminTable
          label="第三方出口"
          items={rows}
          rowKey={(r) => r.id}
          columns={[
            ['名称', (r) => r.name],
            ['协议', (r) => (r.config.protocol === 'socks' ? 'SOCKS5' : 'Shadowsocks')],
            ['地址', (r) => r.config.address],
            ['端口', (r) => r.config.port],
            ['引用规则', (r) => refs(r).length],
            [
              '操作',
              (r) => (
                <>
                  <button
                    onClick={() => {
                      open(r)
                      setKind(r.config.protocol)
                    }}
                  >
                    编辑
                  </button>
                  <button
                    disabled={busy}
                    onClick={() =>
                      run(async () => {
                        const v = await api.request<{ ok: boolean }>(
                          '/v1/admin/proxies/' + r.id + '/probe',
                          {},
                        )
                        notify(v.ok ? '代理连接正常' : '代理检测失败，请检查地址、认证和网络', !v.ok)
                      })
                    }
                  >
                    检测连接
                  </button>
                  <button disabled={refs(r).length > 0} onClick={() => confirm(r)}>
                    删除
                  </button>
                </>
              ),
            ],
          ]}
        />
      ) : (
        <Empty>暂无第三方出口，可手动填写或导入 Xray 出站 JSON。</Empty>
      )}
      {remove && (
        <Modal drawer title="删除出口" locked={busy} close={close}>
          <p>确认删除「{remove.name}」？</p>
          <button
            disabled={busy}
            onClick={() =>
              run(async () => {
                await api.request('/v1/admin/proxies/' + remove.id + '/remove', {
                  version: remove.version,
                })
                close()
                reload()
              })
            }
          >
            确认删除
          </button>
        </Modal>
      )}
      {edit !== undefined && (
        <Modal drawer locked={busy} title={edit ? '编辑出口' : '添加出口'} close={close}>
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              const password = String(f.get('password') || '')
              const config =
                kind === 'import'
                  ? {}
                  : {
                      protocol: kind,
                      address: field(f, 'address'),
                      port: Number(field(f, 'port')),
                      method: kind === 'shadowsocks' ? field(f, 'method') : '',
                      user: kind === 'socks' ? field(f, 'user') : '',
                      password,
                    }
              await api.request('/v1/admin/proxies/save', {
                id: edit?.id || '',
                version: edit?.version || 0,
                name: field(f, 'name'),
                config,
                keep:
                  !!edit && !password && kind !== 'import' && (kind !== 'socks' || !!field(f, 'user')),
                import: kind === 'import' ? field(f, 'json') : '',
              })
              close()
              reload()
              notify('出口已保存')
            })}
          >
            <label>
              出口名称
              <input name="name" required defaultValue={edit?.name} />
            </label>
            <label>
              配置方式
              <select value={kind} onChange={(e) => setKind(e.target.value)}>
                <option value="shadowsocks">Shadowsocks</option>
                <option value="socks">SOCKS5 · TCP</option>
                <option value="import">导入 Xray 出站 JSON</option>
              </select>
            </label>
            {kind === 'import' ? (
              <label>
                单个出站对象
                <textarea
                  required
                  spellCheck={false}
                  name="json"
                  rows={10}
                  placeholder='{"protocol":"shadowsocks","settings":{"servers":[…]}}'
                />
              </label>
            ) : (
              <>
                <label>
                  地址
                  <input name="address" required defaultValue={edit?.config.address} />
                </label>
                <label>
                  端口
                  <input
                    type="number"
                    min={1}
                    max={65535}
                    name="port"
                    required
                    defaultValue={edit?.config.port}
                  />
                </label>
                {kind === 'shadowsocks' ? (
                  <label>
                    加密方式
                    <select name="method" defaultValue={edit?.config.method}>
                      {['chacha20-ietf-poly1305', 'aes-128-gcm', 'aes-256-gcm'].map((m) => (
                        <option key={m}>{m}</option>
                      ))}
                    </select>
                  </label>
                ) : (
                  <label>
                    用户名（可选）
                    <input name="user" defaultValue={edit?.config.user} />
                  </label>
                )}
                <label>
                  密码
                  <input
                    type="password"
                    name="password"
                    autoComplete="new-password"
                    required={!edit && kind === 'shadowsocks'}
                  />
                </label>
                {edit && <small>留空保留原密码。更换地址、端口、账号或加密方式时需重新填写。</small>}
              </>
            )}
            <button className="primary" disabled={busy}>
              保存出口
            </button>
          </form>
        </Modal>
      )}
    </div>
  )
}
export function GroupEditor({
  item,
  rows,
  close,
}: {
  item?: EgressPolicy
  rows: EgressPolicy[]
  close: () => void
}) {
  const { api, notify } = useApp(),
    { busy, submit } = useTask()
  const [ids, set] = useState<string[]>(item?.board?.match || [])
  const eligible = rows.filter(
    (r) =>
      r.board &&
      !r.board.unsupported &&
      r.board.action !== 'group' &&
      !/^(exit|pool):/.test(r.board.action_value),
  )
  return (
    <Modal drawer title={item?.id ? '编辑路由组' : '新建路由组'} close={close} locked={busy}>
      <form
        className="stack"
        onSubmit={submit(async (f) => {
          await api.request('/v1/admin/egress/save', {
            id: item?.id || '',
            name: field(f, 'name'),
            version: item?.version || 0,
            board: { action: 'group', match: ids, action_value: '' },
          })
          notify('路由组已保存')
          close()
        })}
      >
        <label>
          路由组名称
          <input required name="name" defaultValue={item?.name} />
        </label>
        <small>
          按顺序匹配，默认出口放在最后。支持第三方出口、直连、拒绝和 DNS
          规则。首次应用请在节点中选择该组，之后落地每 30 秒检查一次更新。
        </small>
        <label>
          添加规则
          <select value="" disabled={ids.length >= 32} onChange={(e) => set([...ids, e.target.value])}>
            <option value="" disabled>
              选择已有路由
            </option>
            {eligible
              .filter((r) => !ids.includes(r.id))
              .map((r) => (
                <option key={r.id} value={r.id}>
                  {r.name}
                </option>
              ))}
          </select>
        </label>
        {ids.map((id, i) => (
          <div className="taskBar" key={id}>
            <strong>
              {i + 1}. {rows.find((r) => r.id === id)?.name || id}
            </strong>
            <button
              type="button"
              disabled={!i}
              onClick={() => {
                const a = [...ids]
                a.splice(i, 1)
                a.splice(i - 1, 0, id)
                set(a)
              }}
            >
              上移
            </button>
            <button type="button" onClick={() => set(ids.filter((x) => x !== id))}>
              移除
            </button>
          </div>
        ))}
        <button disabled={busy || !ids.length} className="primary">
          保存路由组
        </button>
      </form>
    </Modal>
  )
}
