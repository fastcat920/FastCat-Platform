export const endpoint = '/v1/admin/legacy-nodes'
export const protocols: Record<string, string> = {
  'fcn-v1': 'FCN v1',
  'fcn-v2': 'FCN v2',
  'fcn-v3': 'FCN v3',
  'fcn-v4': 'FCN v4',
  shadowsocks: 'Shadowsocks',
  vmess: 'VMess',
  vless: 'VLESS',
  trojan: 'Trojan',
  tuic: 'TUIC',
  hysteria: 'Hysteria',
  hysteria2: 'Hysteria 2',
  anytls: 'AnyTLS',
}
export const modes: Record<string, string> = {
  primary_only: '仅主入口',
  manual_backup: '手动选择备用入口',
  auto_fallback: '自动故障切换',
}
export const kinds: Record<string, string> = {
  v2node: 'V2node · FC-Node',
  ...Object.fromEntries(
    Object.entries(protocols)
      .filter(([k]) => !k.startsWith('fcn-') && k !== 'hysteria2')
      .map(([k, v]) => [k, v + ' · 独立表']),
  ),
}
export function choices(kind: string) {
  return Object.fromEntries(
    Object.entries(protocols).filter(([k]) =>
      kind === 'v2node' ? k !== 'hysteria' : k === kind || (kind === 'hysteria' && k === 'hysteria2'),
    ),
  )
}
export type Entry = {
  name: string
  host: string
  port: number
  ports?: string
  primary: boolean
  disabled?: boolean
}
export type Policy = {
  client_family: string
  client_platform: string
  user_agent: string
  min_version: string
  max_version: string
  visibility: string
  delivery_mode: string
  check_url: string
  check_interval: number
  disabled?: boolean
}
export type Transport = {
  server_port?: number
  listen_ip?: string
  network?: string
  path?: string
  host?: string
  service_name?: string
  http_mode?: string
  tls?: number
  cert_mode?: string
  fingerprint?: string
  public_key?: string
  short_id?: string
  allow_insecure?: boolean
  flow?: string
  cipher?: string
  created_at?: number
  congestion_control?: string
  zero_rtt_handshake?: boolean
  disable_sni?: boolean
  udp_relay_mode?: string
  up_mbps?: number
  down_mbps?: number
  obfs?: string
  padding_scheme?: string[]
  ech?: string
  ech_config?: string
  pull_interval?: number
  push_interval?: number
  encryption?: string
}
export type NodeDefinition = {
  kind?: string
  hidden?: boolean
  tags?: string[]
  options?: Transport
  parent: number
  rank: number
  id: number
  name: string
  groups: number[] | null
  protocol: string
  rate_bp: number
  enabled: boolean
  sni: string
  pin: string
  visibility: string
  mode: string
  check_url: string
  check_interval: number
  entries: Entry[]
  policies: Policy[]
}
export type LegacyRecord = {
  source: string
  revision: number
  node: NodeDefinition
  number: number
  access: string[]
  imported: boolean
  meter: boolean
  linked: boolean
  runtime: boolean
  private: boolean
  last_config: number
  last_users: number
  last_push: number
  online: number
  sampled: number
}
export type Catalog = {
  nodes: LegacyRecord[]
  sources: string[]
  groups: { id: string; name: string }[]
  active: boolean
  bridge: boolean
}
export type Draft = {
  source: string
  node: NodeDefinition
  title: string
  access: string[]
  original?: LegacyRecord
}
export const nodeKind = (n: NodeDefinition) => n.kind || 'v2node'
export function defaults(p: string): Transport {
  if (p === 'shadowsocks') return { cipher: 'aes-256-gcm' }
  const net = ['vmess', 'vless', 'trojan'].includes(p)
  return { tls: 1, cert_mode: 'file', ...(net ? { network: 'tcp' } : {}) }
}
export const newPolicy = (): Policy => ({
  client_family: 'FastCat',
  client_platform: '',
  user_agent: '',
  min_version: '',
  max_version: '',
  visibility: 'show',
  delivery_mode: '',
  check_url: '',
  check_interval: 0,
})
export const firstEntry = (): Entry => ({ host: '', port: 443, name: '主入口', primary: true })
export function draft(
  source: string,
  entry?: LegacyRecord,
  mode: 'new' | 'edit' | 'copy' | 'child' = 'new',
): Draft {
  const common = { source, access: [...(entry?.access ?? [])] }
  if (entry) {
    const n = structuredClone(entry.node)
    if (mode === 'edit') return { ...common, title: '编辑旧版节点', original: entry, node: n }
    n.id = 0
    n.enabled = false
    n.rank = 0
    n.groups = null
    if (n.options) delete n.options.created_at
    if (mode === 'child') {
      n.name = ''
      n.parent = entry.node.id
      n.entries = [firstEntry()]
      n.options = undefined
      n.pin = ''
      n.sni = ''
      n.hidden = false
      return { ...common, title: '新建子节点', node: n }
    }
    n.name += ' · 副本'
    return { ...common, title: '复制旧版节点', node: n }
  }
  return {
    ...common,
    title: '新建旧版节点',
    node: {
      kind: 'v2node',
      protocol: 'fcn-v4',
      parent: 0,
      id: 0,
      rank: 0,
      name: '',
      groups: null,
      enabled: false,
      rate_bp: 10000,
      sni: '',
      pin: '',
      options: defaults('fcn-v4'),
      visibility: 'all',
      mode: 'primary_only',
      check_url: '',
      check_interval: 60,
      entries: [firstEntry()],
      policies: [],
    },
  }
}
export function move<T>(list: T[], i: number, to: number): T[] {
  const result = [...list]
  result.splice(to, 0, ...result.splice(i, 1))
  return result
}
