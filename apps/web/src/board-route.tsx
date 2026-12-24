import { useState } from 'react'
import { Modal, useTask, useApp, field } from './ui'
import type { Machine, FrontPool, EgressPolicy } from './contracts'

export const actions: Record<string, string> = {
  group: '路由组',
  block: '禁止访问(域名目标)',
  block_ip: '禁止访问(IP目标)',
  block_port: '禁止访问(端口目标)',
  protocol: '禁止访问(协议)',
  dns: '指定DNS服务器进行解析',
  route: '指定出站服务器(域名目标)',
  route_ip: '指定出站服务器(IP目标)',
  default_out: '自定义默认出站',
}
function example(action: string) {
  if (action === 'protocol') return 'tcp\nudp'
  if (action === 'block_port') return '53\n443\n1000-2000'
  if (action.endsWith('_ip')) return '192.0.2.10\n198.51.100.0/24'
  return 'example.org\ndomain:example.com\nfull:www.example.net'
}
export function BoardEditor({
  proxies,
  item,
  hosts,
  pools,
  close,
}: {
  proxies: import('./native-egress').Outlet[]
  item?: EgressPolicy
  hosts: Machine[]
  pools: FrontPool[]
  close: () => void
}) {
  const { api, notify } = useApp()
  const { submit, busy } = useTask()
  const [action, setAction] = useState(item?.board?.action || 'block')
  const [match, setMatch] = useState(item?.board?.match.join('\n') || '')
  const [help, toggle] = useState(false)
  const [error, setError] = useState('')
  const old = item?.board?.action_value || ''
  const [outlet, choose] = useState(/^(exit|pool|proxy):/.test(old) ? old : '')
  const [json, write] = useState(old.startsWith('{') ? old : '')
  const outbound = ['route', 'route_ip', 'default_out'].includes(action)
  return (
    <Modal title={item?.id ? '编辑路由' : '创建路由'} locked={busy} close={close}>
      <form
        className="stack"
        onSubmit={submit(async (f) => {
          setError('')
          const values =
            action === 'default_out'
              ? []
              : match
                  .split(/\r?\n/)
                  .map((x) => x.trim())
                  .filter(Boolean)
          if (action !== 'default_out' && (!values.length || values.length > 256)) {
            setError('请输入 1 至 256 条匹配值')
            return
          }
          const value = action === 'dns' ? field(f, 'dns') : outbound ? outlet || json.trim() : ''
          if (outbound && !outlet) {
            try {
              const v = JSON.parse(value)
              if (!v.protocol) throw Error()
              if (!['freedom', 'blackhole', 'shadowsocks', 'socks'].includes(v.protocol)) {
                setError('仅支持 SS、SOCKS5、freedom 和 blackhole')
                return
              }
            } catch {
              setError('请填写包含 protocol 的 Xray 出站 JSON 对象')
              return
            }
          }
          const p = await api.request<EgressPolicy>('/v1/admin/egress/save', {
            id: item?.id || '',
            name: field(f, 'remarks'),
            version: item?.version || 0,
            board: { action, match: values, action_value: value },
          })
          notify(
            p.board?.unsupported
              ? '已保存为草稿，' + p.board.unsupported
              : '已保存路由，请在节点管理中应用',
          )
          close()
        })}
      >
        <label>
          备注
          <input name="remarks" required defaultValue={item?.name} maxLength={52} />
        </label>
        {action !== 'default_out' && (
          <div className="stack">
            <div className="taskBar">
              <label htmlFor="route-match">匹配值</label>
              <button
                type="button"
                className="itemName"
                onClick={() => toggle(!help)}
                aria-expanded={help}
              >
                填写参考
              </button>
            </div>
            {help && (
              <small>
                每行一条。域名支持关键字、domain: 子域名、full: 完整域名及 regexp: 正则表达式。IP
                支持单个地址和 CIDR，端口支持单个端口或区间。协议支持 TCP 和 UDP。
              </small>
            )}
            <textarea
              id="route-match"
              required
              rows={6}
              value={match}
              onChange={(e) => setMatch(e.target.value)}
              placeholder={example(action)}
            />
          </div>
        )}
        <label>
          动作
          <select
            value={action}
            onChange={(e) => {
              setAction(e.target.value)
              setError('')
            }}
          >
            {Object.entries(actions)
              .filter(([k]) => k !== 'group')
              .map(([id, label]) => (
                <option key={id} value={id}>
                  {label}
                </option>
              ))}
          </select>
        </label>
        {action === 'dns' && (
          <label>
            DNS服务器
            <input
              name="dns"
              required
              defaultValue={item?.board?.action === 'dns' ? old : ''}
              placeholder="1.1.1.1:53"
            />
          </label>
        )}
        {outbound && (
          <>
            <label>
              出站方式
              <select value={outlet} onChange={(e) => choose(e.target.value)}>
                <option value="">Xray 出站配置</option>
                {proxies.map((p) => (
                  <option key={p.id} value={'proxy:' + p.id}>
                    第三方 · {p.name}
                  </option>
                ))}
                {hosts.map((h) => (
                  <option key={h.id} value={'exit:' + h.id}>
                    {h.name}
                  </option>
                ))}
                {pools
                  .filter((p) => p.members.length && p.members.length <= 8)
                  .map((p) => (
                    <option key={p.id} value={'pool:' + p.id}>
                      出口组 · {p.name}
                    </option>
                  ))}
              </select>
            </label>
            {!outlet && (
              <>
                <label>
                  Xray出站配置
                  <textarea
                    required
                    rows={6}
                    spellCheck={false}
                    value={json}
                    onChange={(e) => write(e.target.value)}
                    placeholder={'{"tag":"direct","protocol":"freedom","settings":{}}'}
                  />
                </label>
                <small>
                  支持 freedom、blackhole 和单服务器 SS、SOCKS5。保存时自动创建第三方出口，密码加密保存。
                </small>
              </>
            )}
          </>
        )}
        {/^(geoip|geosite):/im.test(match) && (
          <small>
            需新版落地 Agent。首次加载会下载规则库，此后每 24
            小时检查更新。仅支持分类名称，不支持属性筛选。
          </small>
        )}
        {action === 'protocol' && <small>仅支持 TCP 和 UDP，其他协议仅保存为草稿。</small>}
        {error && <small role="alert">{error}</small>}
        <div className="operatorActions">
          <button type="button" disabled={busy} onClick={close}>
            取消
          </button>
          <button className="primary" disabled={busy}>
            保存路由
          </button>
        </div>
      </form>
    </Modal>
  )
}
