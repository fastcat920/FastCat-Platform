import { MigrationUpload } from './migration-upload'
import { Card, useLoad } from './ui'
import { useSpace } from './workspace'
import './migration.css'

type Group = {
  id: string
  legacy_id: number
  name: string
  plans: number
  old_rates: number[]
  rates: number[]
  ready: number
}
function status(g: Group) {
  if (!g.rates.length) return '待配置'
  if (g.ready !== g.rates.length) return '有节点不可用'
  if (g.old_rates.length && g.rates.join() !== g.old_rates.join()) return '数量或倍率待核对'
  return '节点可用'
}
function rates(list: number[]) {
  const counts = new Map<number, number>()
  for (const rate of list) counts.set(rate, (counts.get(rate) ?? 0) + 1)
  return Array.from(counts, ([rate, n]) => n + ' 个 × ' + rate / 10000 + ' 倍').join('、')
}
export default function Migration() {
  const { visit, can } = useSpace()
  const { data, message, loading, refresh } = useLoad<Group[]>('/v1/admin/migration/groups', 30000, true)
  return (
    <div className="stack">
      <MigrationUpload done={refresh} />
      <Card
        title="权限组迁移"
        extra={
          <button disabled={loading} onClick={refresh}>
            刷新状态
          </button>
        }
      >
        <p className="caption">
          权限组随旧平台数据自动迁入，保留套餐和用户授权。新建 FCP 节点时直接选择迁入的权限组。
        </p>
        {message}
        {data && !data.length && <p>暂无迁入的权限组，无需预先建组或导入映射文件。</p>}
        {data && data.length > 0 && (
          <>
            <div className="migrationSummary">
              已迁入 {data.length} 组 · 待处理 {data.filter((g) => status(g) !== '节点可用').length} 组
              <button onClick={() => visit('permissions')}>权限组管理</button>
              {can('legacyNodes') && <button onClick={() => visit('legacyNodes')}>核对旧版节点</button>}
              <button className="primary" onClick={() => visit('lines')}>
                节点管理
              </button>
            </div>
            <div className="migrationTable">
              <table>
                <thead>
                  <tr>
                    {[
                      '权限组',
                      '关联套餐',
                      ...(can('legacyNodes') ? ['旧版节点（已展示）'] : []),
                      'FCP 节点（可用 / 授权）',
                      '核对状态',
                    ].map((v) => (
                      <th key={v}>{v}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {data.map((g) => (
                    <tr key={g.id}>
                      <td>
                        {g.name}
                        <small>原 ID {g.legacy_id}</small>
                      </td>
                      <td>{g.plans}</td>
                      {can('legacyNodes') && <td>{rates(g.old_rates) || '—'}</td>}
                      <td>
                        {g.ready} / {g.rates.length}
                        <small>{rates(g.rates)}</small>
                      </td>
                      <td>{status(g)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <p className="caption">
              这里只显示节点授权和可用性。正式切换前仍需核对用户实际下发、计费倍率和连通性。
            </p>
          </>
        )}
      </Card>
    </div>
  )
}
