import { useState } from 'react'
import { Copy, KeyRound } from 'lucide-react'
import { useApp } from './ui'
import { nodeKind, type NodeDefinition, type LegacyRecord, type Transport } from './legacy-model'

type Props = {
  node: NodeDefinition
  change: (patch: Partial<NodeDefinition>) => void
  original?: LegacyRecord
}

export function Select({
  label,
  value,
  options,
  onChange,
  disabled = false,
}: {
  label: string
  value: string
  options: Record<string, string>
  onChange: (s: string) => void
  disabled?: boolean
}) {
  return (
    <label>
      {label}
      <select value={value} disabled={disabled} onChange={(e) => onChange(e.target.value)}>
        {!Object.hasOwn(options, value) && value && <option value={value}>{value}</option>}
        {Object.entries(options).map(([key, text]) => (
          <option key={key} value={key}>
            {text}
          </option>
        ))}
      </select>
    </label>
  )
}

export function LegacyTransport({ node: n, change, original }: Props) {
  const o = n.options ?? {}
  const p = n.protocol
  const update = (patch: Partial<Transport>) => change({ options: { ...o, ...patch } })
  const text = (key: keyof Transport, label: string, placeholder = '') => (
    <label>
      {label}
      <input
        value={String(o[key] ?? '')}
        placeholder={placeholder}
        onChange={(e) => update({ [key]: e.target.value })}
      />
    </label>
  )
  const num = (key: keyof Transport, label: string, placeholder = '0', max = 10000000, min = 0) => (
    <label>
      {label}
      <input
        type="number"
        min={min}
        max={max}
        value={String(o[key] ?? '')}
        placeholder={placeholder}
        onChange={(e) => update({ [key]: e.target.value === '' ? undefined : Number(e.target.value) })}
      />
    </label>
  )
  const check = (key: keyof Transport, label: string) => (
    <label className="lcCheck">
      <input type="checkbox" checked={!!o[key]} onChange={(e) => update({ [key]: e.target.checked })} />
      {label}
    </label>
  )
  const hasTLS = p !== 'shadowsocks' && (!['vmess', 'vless'].includes(p) || !!o.tls)
  const fcn = p.startsWith('fcn-')
  const pinned = p === 'fcn-v1' || p === 'fcn-v2'
  const network = o.network || 'tcp'
  const cert = o.cert_mode || 'file'
  const primary = n.entries.find((e) => e.primary)
  const isV2 = nodeKind(n) === 'v2node'
  const algorithms = [
    'aes-128-gcm',
    'aes-256-gcm',
    'chacha20-ietf-poly1305',
    'xchacha20-ietf-poly1305',
    '2022-blake3-aes-128-gcm',
    '2022-blake3-aes-256-gcm',
  ]
  return (
    <section className="lcSection">
      <h3>服务端与协议</h3>
      {original?.runtime && !n.options && (
        <small>使用接入文件中的服务配置。修改协议参数后，面板设置优先。</small>
      )}
      <div className="lcGrid">
        {num('server_port', '服务端监听端口', String(primary?.port || 443), 65535, 1)}
        {isV2 && text('listen_ip', '监听地址', '0.0.0.0')}
        {['vmess', 'vless', 'trojan'].includes(p) && (
          <>
            <Select
              label="传输方式"
              value={network}
              options={{
                tcp: 'TCP',
                ws: 'WebSocket',
                grpc: 'gRPC',
                ...(p === 'vless' || network === 'xhttp' ? { xhttp: 'XHTTP' } : {}),
                ...(network === 'http' || network === 'httpupgrade'
                  ? { [network]: network.toUpperCase() }
                  : {}),
              }}
              onChange={(network) =>
                update({
                  network,
                  host: undefined,
                  path: undefined,
                  service_name: undefined,
                  http_mode: undefined,
                })
              }
            />
            {['ws', 'http', 'httpupgrade', 'xhttp'].includes(network) && (
              <>
                {text('host', '请求主机', 'Host')}
                {text('path', '请求路径', '/')}
              </>
            )}
            {network === 'grpc' && text('service_name', 'gRPC 服务名')}
            {network === 'xhttp' && (
              <Select
                label="XHTTP 模式"
                value={o.http_mode || 'auto'}
                options={{
                  auto: '自动',
                  'packet-up': 'Packet Up',
                  'stream-up': 'Stream Up',
                  'stream-one': 'Stream One',
                }}
                onChange={(http_mode) => update({ http_mode })}
              />
            )}
          </>
        )}
        {['vmess', 'vless'].includes(p) && (
          <Select
            label="传输安全"
            value={String(o.tls ?? 0)}
            options={{ '0': '关闭', '1': 'TLS', ...(p === 'vless' ? { '2': 'REALITY' } : {}) }}
            onChange={(v) =>
              update({
                tls: Number(v),
                short_id: undefined,
                public_key: undefined,
                allow_insecure: false,
              })
            }
          />
        )}
        {hasTLS && (
          <label>
            服务器名称（SNI）
            <input
              placeholder={primary?.host || '默认使用主入口主机'}
              value={n.sni}
              onChange={(e) => change({ sni: e.target.value.trim() })}
            />
          </label>
        )}
        {hasTLS && o.tls !== 2 && isV2 && (
          <Select
            label="证书方式"
            options={{
              file: '节点本地文件',
              http: 'HTTP 自动签发',
              dns: 'DNS 自动签发',
              ...(!fcn || pinned ? { remote: '面板提供证书' } : {}),
            }}
            value={cert}
            onChange={(cert_mode) => update({ cert_mode })}
          />
        )}
        {pinned && (
          <label className="lcFull">
            公钥指纹（可选）
            <input
              placeholder="sha256/…，留空使用 CA 校验"
              value={n.pin}
              onChange={(e) => change({ pin: e.target.value.trim() })}
            />
          </label>
        )}
        {p === 'vless' && (
          <>
            <Select
              label="流控"
              value={o.flow || ''}
              options={{ '': '默认', 'xtls-rprx-vision': 'XTLS Vision' }}
              onChange={(flow) => update({ flow })}
            />
            {hasTLS && text('fingerprint', '客户端指纹', 'chrome')}
            {o.tls === 2 && (
              <>
                <label>
                  REALITY 公钥
                  <input
                    required
                    value={o.public_key || ''}
                    onChange={(e) => update({ public_key: e.target.value.trim() })}
                  />
                </label>
                {text('short_id', 'Short ID')}
              </>
            )}
            <Select
              label="VLESS 加密"
              value={o.encryption || ''}
              options={{ '': '关闭', mlkem768x25519plus: 'mlkem768x25519plus' }}
              onChange={(encryption) => update({ encryption })}
            />
          </>
        )}
        {['vless', 'vmess'].includes(p) && hasTLS && (
          <>
            <Select
              label="ECH"
              value={o.ech || ''}
              options={{ '': '关闭', cloudflare: 'Cloudflare', custom: '自定义' }}
              onChange={(ech) => update({ ech })}
            />
            {o.ech === 'custom' && text('ech_config', 'ECH 配置')}
          </>
        )}
        {p === 'shadowsocks' && (
          <>
            <Select
              label="加密算法"
              value={o.cipher || ''}
              options={Object.fromEntries(algorithms.map((v) => [v, v]))}
              onChange={(cipher) => update({ cipher })}
            />
            {!isV2 && (
              <Select
                label="混淆方式"
                value={o.obfs || ''}
                options={{ '': '关闭', http: 'HTTP' }}
                onChange={(obfs) => update({ obfs })}
              />
            )}
            {o.obfs === 'http' && (
              <>
                {text('host', '混淆主机')}
                {text('path', '混淆路径')}
              </>
            )}
          </>
        )}
        {p.startsWith('hysteria') && (
          <>
            {num('up_mbps', '上行带宽（Mbps）')}
            {num('down_mbps', '下行带宽（Mbps）')}
            <Select
              label="混淆方式"
              value={o.obfs || ''}
              options={
                p === 'hysteria2'
                  ? { '': '关闭', salamander: 'Salamander' }
                  : { '': '关闭', obfs: '开启' }
              }
              onChange={(obfs) => update({ obfs })}
            />
          </>
        )}
        {p === 'tuic' && (
          <>
            <Select
              label="拥塞控制"
              value={o.congestion_control || 'cubic'}
              options={{ cubic: 'CUBIC', bbr: 'BBR', new_reno: 'New Reno' }}
              onChange={(congestion_control) => update({ congestion_control })}
            />
            <Select
              label="UDP 转发"
              value={o.udp_relay_mode || 'native'}
              options={{ native: 'Native', quic: 'QUIC' }}
              onChange={(udp_relay_mode) => update({ udp_relay_mode })}
            />
            {check('zero_rtt_handshake', '启用 0-RTT')}
            {check('disable_sni', '关闭 SNI')}
          </>
        )}
        {p === 'anytls' && (
          <label className="lcFull">
            填充规则
            <textarea
              rows={4}
              placeholder="每行一条"
              value={o.padding_scheme?.join('\n') || ''}
              onChange={(e) => update({ padding_scheme: e.target.value.split('\n') })}
            />
          </label>
        )}
        {!fcn && hasTLS && o.tls !== 2 && check('allow_insecure', '跳过证书校验（不推荐）')}
      </div>
      {hasTLS && o.tls !== 2 && isV2 && cert === 'file' && (
        <small>默认读取节点本地证书。自定义路径可在下方服务端配置中填写。</small>
      )}
    </section>
  )
}

export function LegacyCredentials({ node: n, change, original }: Props) {
  const { notify } = useApp()
  const [token, setToken] = useState('')
  const [clear, setClear] = useState(false)
  const [replace, setReplace] = useState(!original?.private)
  const o = n.options ?? {}
  const required =
    o.tls === 2 ||
    o.cert_mode === 'dns' ||
    o.cert_mode === 'remote' ||
    !!o.encryption ||
    (!!o.obfs && n.protocol.startsWith('hysteria'))
  const exists = original?.private || original?.runtime
  const needs = !exists && required
  const samples =
    o.tls === 2
      ? { tls_settings: { private_key: '', dest: '', server_port: '443' } }
      : o.cert_mode === 'dns'
        ? { tls_settings: { provider: '', dns_env: '' } }
        : o.cert_mode === 'remote'
          ? { tls_settings: { tls_cert: '', tls_key: '' } }
          : o.obfs && n.protocol.startsWith('hysteria')
            ? { obfs_password: '' }
            : o.encryption
              ? { encryption_settings: { mode: 'native', rtt: '1rtt', private_key: '', password: '' } }
              : { tls_settings: { cert_file: '/etc/v2node/node.cer', key_file: '/etc/v2node/node.key' } }
  return (
    <section className="lcSection">
      <h3>节点接入</h3>
      <div className="lcInline lcKey">
        <label>
          通信密钥
          <input
            name="token"
            type="password"
            autoComplete="new-password"
            minLength={16}
            maxLength={512}
            placeholder={original?.linked ? '已配置，留空保持不变' : '可稍后填写，启用前必填'}
            value={token}
            onChange={(e) => setToken(e.target.value)}
          />
        </label>
        <button
          type="button"
          onClick={() =>
            setToken(
              Array.from(crypto.getRandomValues(new Uint8Array(24)), (v) =>
                v.toString(16).padStart(2, '0'),
              ).join(''),
            )
          }
        >
          <KeyRound size={15} />
          生成
        </button>
        <button
          type="button"
          disabled={!token}
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(token)
              notify('通信密钥已复制')
            } catch {
              notify('浏览器不允许复制，请手动输入节点密钥。', true)
            }
          }}
        >
          <Copy size={15} />
          复制
        </button>
      </div>
      <small>
        {original?.linked ? '保存新密钥后原密钥立即失效。' : '可填旧节点现有的通信密钥。'}
        密钥只可在本次保存前复制，需与节点配置一致。
      </small>
      <details open={needs || undefined}>
        <summary>
          高级服务端配置
          {original?.private
            ? ' · 已加密保存'
            : original?.runtime
              ? ' · 已挂载接入文件'
              : needs
                ? ' · 启用前需补齐'
                : ''}
        </summary>
        <div className="lcGrid">
          <label>
            拉取间隔（秒）
            <input
              type="number"
              min={1}
              max={86400}
              placeholder="60"
              value={o.pull_interval ?? ''}
              onChange={(e) =>
                change({ options: { ...o, pull_interval: Number(e.target.value) || undefined } })
              }
            />
          </label>
          <label>
            上报间隔（秒）
            <input
              type="number"
              min={1}
              max={86400}
              placeholder="60"
              value={o.push_interval ?? ''}
              onChange={(e) =>
                change({ options: { ...o, push_interval: Number(e.target.value) || undefined } })
              }
            />
          </label>
        </div>
        {original?.private && (
          <div className="lcInline">
            <label className="lcCheck">
              <input
                type="checkbox"
                checked={replace}
                onChange={(e) => {
                  setReplace(e.target.checked)
                  setClear(false)
                }}
              />
              替换已存配置
            </label>
            <label className="lcCheck">
              <input
                type="checkbox"
                name="clear_private"
                checked={clear}
                onChange={(e) => {
                  setClear(e.target.checked)
                  setReplace(false)
                }}
              />
              清除面板保存的配置
            </label>
          </div>
        )}
        {replace && (
          <label>
            服务端配置 JSON
            <textarea
              spellCheck={false}
              autoComplete="off"
              name="private"
              rows={5}
              required={original?.private}
              placeholder={JSON.stringify(samples, null, 2)}
            />
          </label>
        )}
        <small>
          支持 TLS、DNS、混淆密码、路由和可信代理等服务端字段。这里填写的私钥不会回显。
          {needs ? '补齐后才能正常下发。' : ''}
        </small>
      </details>
    </section>
  )
}
