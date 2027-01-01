import { useState } from 'react'
import { ArrowLeft, RefreshCw, Search } from 'lucide-react'
import { DeviceTrendPanel } from './device-trends'
import type {
  DeviceTrendQuery,
  DeviceTrends,
  DeviceDistribution,
  DeviceStats,
  DeviceStatsFilter,
  DeviceStatsRow,
} from './contracts'
import { AdminTable } from './admin-table'
import { usePageState } from './page-state'
import { deviceTime, Card, Empty, useLoad } from './ui'
import { useSpace } from './workspace'
import { platforms } from './version-desk'
import { deviceStates, vpnStates } from './device-status'
import './device-stats.css'

const tabs = { platform: '统计概览', version: '版本分布', region: '地区与运营商', devices: '设备列表' }
const areas: Record<string, string> = { country: '国家或地区', region: '省份 / 地区', isp: '运营商' }
const platformName = (key: string) => platforms[key] || '未知平台'
const quantity = (n: number) => n.toLocaleString('zh-CN')

function Summary({ data: d }: { data: DeviceStats }) {
  return (
    <dl className="deviceMetrics">
      <div>
        <dt>有效设备</dt>
        <dd>{quantity(d.signed_in)}</dd>
        <dd>所属用户 {quantity(d.users)} 人</dd>
      </div>
      <div>
        <dt>在线设备</dt>
        <dd>{quantity(d.online_devices)}</dd>
        <dd>离线 {quantity(d.signed_in - d.online_devices)} 台</dd>
      </div>
      <div>
        <dt>在线用户</dt>
        <dd>{quantity(d.online_users)}</dd>
        <dd>同一账号只计一次</dd>
      </div>
      <div>
        <dt>VPN 已连接用户</dt>
        <dd>{quantity(d.vpn_users)}</dd>
        <dd>已连接 {quantity(d.vpn_devices)} 台</dd>
      </div>
    </dl>
  )
}

function DeviceTable({ rows }: { rows: DeviceStatsRow[] }) {
  const { visit } = useSpace()
  const removed = rows[0]?.state === 'removed'
  const profile: [string, (d: DeviceStatsRow) => React.ReactNode][] = removed
    ? [['平台', (d) => platformName(d.platform)]]
    : [
        [
          '系统与版本',
          (d) => (
            <>
              {platformName(d.platform)} {d.os_version}
              <small>{d.version ? d.version + ' (' + d.build + ')' : '版本未上报'}</small>
            </>
          ),
        ],
        [
          '最近网络',
          (d) => (
            <span title={d.located_at ? '识别时间 ' + deviceTime(d.located_at) : ''}>
              {d.location || '未识别'}
              <small>{d.isp || '运营商未识别'}</small>
            </span>
          ),
        ],
      ]
  return (
    <AdminTable
      label="设备列表"
      items={rows}
      rowKey={(d) => d.member_no + '/' + d.ref}
      widths={{ 用户: 205, 设备: 152, 系统与版本: 168, 最近网络: 205, 设备状态: 132, 最近在线: 152 }}
      columns={[
        [
          '用户',
          (d) => (
            <button className="deviceLink" onClick={() => visit('members', { member: d.member_no })}>
              {d.email}
              <small>用户 ID {d.member_no}</small>
            </button>
          ),
        ],
        [
          '设备',
          (d) => (
            <>
              {d.name || '未知设备'}
              <small>#{d.ref}</small>
            </>
          ),
        ],
        ...profile,
        [
          '设备状态',
          (d) => (
            <>
              <span className={d.state === 'online' ? 'deviceOnline' : ''}>{deviceStates[d.state]}</span>
              <small>
                {d.state === 'removed'
                  ? d.removed_at
                    ? '移除于 ' + deviceTime(d.removed_at)
                    : '—'
                  : vpnStates[d.vpn_state]}
              </small>
            </>
          ),
        ],
        ['最近在线', (d) => (d.last_online ? deviceTime(d.last_online) : '暂无记录')],
      ]}
    />
  )
}

function groupName(group: string, key: string) {
  if (group === 'platform') return platformName(key)
  if (group !== 'version') return key
  const [platform, version, build] = key.split('/')
  return platformName(platform) + ' · ' + (version ? version + ' (' + build + ')' : '版本未上报')
}
function Groups({
  data,
  group,
  open,
}: {
  data: DeviceStats
  group: string
  open: (key: string) => void
}) {
  const { can, visit } = useSpace()
  const area = areas[group]
  const percentage = (n: number) => (data.users ? (100 * n) / data.users : 0)
  const link = (g: DeviceDistribution) => (
    <button className="deviceLink" onClick={() => open(g.key)}>
      {groupName(group, g.key)}
    </button>
  )
  if (area)
    return (
      <AdminTable
        label={area + '分布'}
        rowKey={(g) => g.key}
        items={data.groups}
        columns={[
          [area, link],
          ['用户数', (g) => quantity(g.users)],
          [
            '用户占比',
            (g) => (
              <div className="deviceShare">
                <progress value={g.users} max={data.users || 1} aria-label={g.key + '用户占比'} />
                <span>{percentage(g.users).toFixed(1)}%</span>
              </div>
            ),
          ],
        ]}
      />
    )
  const columns: [string, (row: DeviceDistribution) => React.ReactNode][] = [
    [group === 'platform' ? '平台' : '平台与版本（构建号）', link],
    ['用户数', (g) => quantity(g.users)],
    ['设备数', (g) => quantity(g.devices)],
    ['在线用户', (g) => quantity(g.online_users)],
    ['在线设备', (g) => quantity(g.online_devices)],
    ['VPN 已连接用户', (g) => quantity(g.vpn_users)],
  ]
  if (group === 'version' && can('versions'))
    columns.push([
      '发布记录',
      (g) =>
        g.build && g.platform ? (
          <button
            className="deviceLink"
            onClick={() => visit('versions', { filter: 'history', id: g.platform + '/' + g.build })}
          >
            查看记录
          </button>
        ) : (
          '—'
        ),
    ])
  return (
    <AdminTable
      label={group === 'platform' ? '平台分布' : '版本分布'}
      rowKey={(g) => g.key}
      items={data.groups}
      widths={{ 平台: 167, '平台与版本（构建号）': 220 }}
      columns={columns}
    />
  )
}

export function DeviceStatsPage() {
  const { target, can, visit } = useSpace()
  const [filter, set] = usePageState<DeviceStatsFilter>('scope', {
    group: target.filter === 'version' ? 'version' : 'platform',
    page: 1,
  })
  const [previous, remember] = usePageState('previous', 1)
  const [search, type] = useState(filter.query || '')
  const { data, loading, refresh, message } = useLoad<DeviceStats>(
    '/v1/admin/device-stats',
    60000,
    true,
    filter,
  )
  const { group, value, page } = filter
  const table = group === 'devices' || !!value
  const tab = table ? 'devices' : areas[group] ? 'region' : group
  const showTrends = tab === 'platform' && !filter.state && !filter.vpn_state && !filter.query
  const [range, setRange] = usePageState<DeviceTrendQuery>('range', { period: '7d' })
  const trends = useLoad<DeviceTrends>(showTrends ? '/v1/admin/device-trends' : null, 60000, true, {
    ...range,
    platform: filter.platform,
  })
  const apply = (patch: Partial<DeviceStatsFilter>) => set({ ...filter, page: 1, ...patch })
  const select = (name: string) =>
    apply({
      group: name,
      value: undefined,
      state: filter.state === 'removed' && name !== 'devices' ? undefined : filter.state,
    })
  const pages = Math.max(1, Math.ceil((data?.total || 0) / 30))
  const filtered = filter.platform || filter.state || filter.vpn_state || filter.query

  return (
    <Card>
      <div className="deviceStats">
        <h2 className="sectionLabel">设备统计</h2>
        <div className="deviceToolbar">
          <div className="actions releaseViews" role="group" aria-label="统计视图">
            {Object.entries(tabs).map(([key, name]) => (
              <button
                key={key}
                className={tab === key ? 'primary' : ''}
                aria-pressed={tab === key}
                onClick={() => select(key)}
              >
                {name}
              </button>
            ))}
          </div>
          <div className="actions">
            {data && (
              <small className="caption">
                更新于 {new Date(data.at * 1000).toLocaleTimeString('zh-CN', { hour12: false })}
              </small>
            )}
            <button
              disabled={loading}
              onClick={() => {
                refresh()
                if (showTrends) trends.refresh()
              }}
            >
              <RefreshCw size={15} />
              刷新
            </button>
          </div>
        </div>
        <form
          className="deviceFilters"
          onSubmit={(e) => {
            e.preventDefault()
            apply({ query: search.trim() })
          }}
        >
          {!table && areas[group] && (
            <select aria-label="统计维度" value={group} onChange={(e) => select(e.target.value)}>
              {Object.entries(areas).map(([key, name]) => (
                <option key={key} value={key}>
                  {name}
                </option>
              ))}
            </select>
          )}
          <select
            aria-label="客户端平台"
            value={filter.platform || ''}
            onChange={(e) => apply({ platform: e.target.value })}
          >
            <option value="">全部平台</option>
            {['ios', 'android', 'macos', 'windows', 'linux', 'tvos', 'unknown'].map((key) => (
              <option value={key} key={key}>
                {platformName(key)}
              </option>
            ))}
          </select>
          <select
            aria-label="设备状态"
            value={filter.state || ''}
            onChange={(e) =>
              apply({
                state: e.target.value,
                vpn_state: e.target.value === 'removed' ? undefined : filter.vpn_state,
              })
            }
          >
            <option value="">全部有效设备</option>
            <option value="online">在线</option>
            <option value="offline">离线</option>
            {group === 'devices' && <option value="removed">已移除（近 90 天）</option>}
          </select>
          {filter.state !== 'removed' && (
            <select
              aria-label="VPN 连接状态"
              value={filter.vpn_state || ''}
              onChange={(e) => apply({ vpn_state: e.target.value })}
            >
              <option value="">全部 VPN 状态</option>
              {Object.entries(vpnStates).map(([key, label]) => (
                <option key={key} value={key}>
                  {label}
                </option>
              ))}
            </select>
          )}
          <input
            aria-label="搜索设备"
            type="search"
            value={search}
            maxLength={100}
            placeholder={
              filter.state === 'removed' ? '用户 ID、邮箱或设备' : '用户 ID、邮箱、设备、版本或网络'
            }
            onChange={(e) => type(e.target.value)}
          />
          <button type="submit">
            <Search size={15} />
            查询
          </button>
          {(filtered || search) && (
            <button
              type="button"
              onClick={() => {
                type('')
                set({ group, value, page: 1 })
              }}
            >
              重置
            </button>
          )}
        </form>
        {value && (
          <div className="actions deviceScope">
            <button onClick={() => apply({ value: undefined, page: previous })}>
              <ArrowLeft size={15} />
              返回分布
            </button>
            <strong>{groupName(group, value)}</strong>
            {areas[group] && <small>每位用户仅列最近活跃的一台设备</small>}
          </div>
        )}
        {message}
        {data && (
          <>
            {tab === 'platform' && <Summary data={data} />}
            <div className="deviceCaption">
              <strong>
                {table
                  ? '共 ' + quantity(data.devices) + ' 台设备'
                  : '共 ' + quantity(data.users) + ' 位用户'}
              </strong>
              {tab === 'platform' && (
                <span>客户端在前台或已连接 VPN 均算在线。有效设备占用名额，跨平台用户按账号去重。</span>
              )}
              {tab === 'version' && <span>每个版本内按账号去重。同一用户可能使用多个版本。</span>}
              {tab === 'region' && <span>按每位用户最近活跃的设备归属，未识别用户计入总数。</span>}
              {table && (
                <span>
                  涉及 {quantity(data.users)} 位用户，点击邮箱查看用户。
                  {filter.state === 'removed' && '已移除设备不占用名额。'}
                </span>
              )}
              {tab === 'version' && can('versions') && (
                <button className="deviceLink" onClick={() => visit('versions', { filter: 'stats' })}>
                  查看升级统计
                </button>
              )}
            </div>
            {data.unknown > 0 && tab !== 'region' && (
              <p className="caption">
                {data.unknown} 台设备的 VPN 连接状态暂时无法确认。客户端在前台时仍计为在线。
              </p>
            )}
            {(!table && data.groups.length) || (table && data.rows.length) ? (
              table ? (
                <DeviceTable rows={data.rows} />
              ) : (
                <Groups
                  data={data}
                  group={group}
                  open={(key) => {
                    remember(page)
                    apply({ value: key })
                  }}
                />
              )
            ) : (
              <Empty>{filtered || value ? '暂无符合条件的设备' : '暂无有效设备'}</Empty>
            )}
            {(pages > 1 || page > 1) && (
              <div className="actions devicePager">
                <button disabled={page === 1} onClick={() => apply({ page: page - 1 })}>
                  上一页
                </button>
                {page} / {pages}
                <button disabled={page >= pages} onClick={() => apply({ page: page + 1 })}>
                  下一页
                </button>
              </div>
            )}
            {showTrends && (
              <DeviceTrendPanel
                now={data.at}
                range={range}
                change={setRange}
                data={trends.data}
                message={trends.message}
              />
            )}
            {tab === 'platform' && !showTrends && (
              <p className="caption">清除实时状态和关键词筛选后可查看平台历史趋势。</p>
            )}
            {(tab === 'region' || table) && filter.state !== 'removed' && (
              <div className="deviceCaption">
                {data.database ? (
                  <span>
                    离线库 {data.database} · 地区已识别 {quantity(data.located)} /{' '}
                    {quantity(data.devices)}
                  </span>
                ) : (
                  <span>离线库尚未就绪，仅显示已保存的网络归属。</span>
                )}
                <span>
                  网络归属为 IP 估算结果。
                  <a href="https://db-ip.com/" target="_blank" rel="noreferrer">
                    IP by DB-IP
                  </a>
                </span>
              </div>
            )}
          </>
        )}
      </div>
    </Card>
  )
}
