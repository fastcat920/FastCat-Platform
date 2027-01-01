import { useEffect, useState } from 'react'
import { Card, Modal, useApp, useLoad } from './ui'
import { useSpace } from './workspace'
import type { NetworkInventory, ManagedLine } from './contracts'
import { different, issue, label, parseMapping, selectable, type Mapping } from './migration-map'
import './migration.css'

const path = '/v1/admin/network'
const inventory = (lines: ManagedLine[]) => new Map(lines.map((l) => [l.id, l]))
export default function Migration() {
  const { api, notify } = useApp()
  const { protect } = useSpace()
  const net = useLoad<NetworkInventory>(path, 30000, true)
  const [snapshot, set] = useState<ReturnType<typeof parseMapping>>()
  const [edit, open] = useState<Mapping>()
  const [busy, wait] = useState(false)
  const [dirty, mark] = useState(false)
  const [filter, search] = useState('')
  const [pending, only] = useState(false)
  const [error, fail] = useState('')
  const groups = snapshot?.draft.groups ?? []
  const summary = new Map(snapshot?.summary.map((s) => [s.group_id, s]))
  const lines = net.data?.lines ?? []
  const byID = inventory(lines)
  const problems = new Map(groups.map((g) => [g.group_id, issue(g, byID)]))
  const blocked = groups.filter((g) => problems.get(g.group_id)).length
  const title = (g: Mapping) => summary.get(g.group_id)?.name || '权限组 ' + g.group_id
  const shown = groups.filter(
    (g) =>
      (!pending || problems.get(g.group_id)) &&
      (title(g) + ' ' + g.group_id).toLowerCase().includes(filter.trim().toLowerCase()),
  )
  useEffect(() => {
    if (!dirty && !edit && !busy) return
    protect(() => !busy && window.confirm('映射尚未导出，确定离开？'))
    const warn = (e: BeforeUnloadEvent) => {
      e.preventDefault()
      e.returnValue = ''
    }
    window.addEventListener('beforeunload', warn)
    return () => {
      protect(undefined)
      window.removeEventListener('beforeunload', warn)
    }
  }, [dirty, edit, busy, protect])
  async function read(file: File) {
    if (dirty && !window.confirm('替换清单会丢失未导出的选择，确定继续？')) return
    wait(true)
    fail('')
    try {
      if (file.size > 8 * 1024 * 1024) throw Error()
      const data = parseMapping(await file.text())
      set(data)
      search('')
      only(false)
      mark(false)
    } catch {
      fail('清单无效。请导入 8 MB 以内的权限组清单，勿选择完整用户快照。')
    } finally {
      wait(false)
    }
  }
  async function download() {
    if (!snapshot || blocked || busy) return
    wait(true)
    fail('')
    try {
      const fresh = inventory((await api.request<NetworkInventory>(path)).lines)
      if (groups.some((g) => issue(g, fresh))) {
        net.refresh()
        fail('线路状态或倍率已变化，请重新核对后导出。')
        return
      }
      const link = document.createElement('a')
      link.href = URL.createObjectURL(
        new Blob([JSON.stringify(snapshot.draft, null, 2)], { type: 'application/json' }),
      )
      link.download = 'mapping-' + snapshot.draft.source + '-' + snapshot.draft.captured + '.json'
      link.click()
      setTimeout(() => URL.revokeObjectURL(link.href), 30000)
      mark(false)
      notify('已导出映射，需在迁移工具中复核')
    } catch {
      fail('无法重新核对线路，未导出。请稍后重试。')
    } finally {
      wait(false)
    }
  }
  return (
    <div className="stack fcMap">
      <Card
        title="权限组映射"
        extra={
          <div className="mapBar">
            <label className="mapFile">
              {snapshot ? '更换清单' : '导入权限组清单'}
              <input
                type="file"
                aria-label="导入权限组清单"
                accept=".json"
                disabled={busy}
                onChange={(e) => {
                  const file = e.target.files?.[0]
                  e.target.value = ''
                  if (file) void read(file)
                }}
              />
            </label>
            <button
              className="primary"
              disabled={!snapshot || !!blocked || busy || net.loading || !net.data}
              onClick={download}
            >
              导出映射
            </button>
          </div>
        }
      >
        <p className="caption">
          在浏览器中为旧权限组选取现有 FCP 线路。导出仅生成映射文件，不修改线上授权。
        </p>
        {net.message}
        {error && <p role="alert">{error}</p>}
        {!snapshot ? (
          <div className="mapHelp">
            <strong>先准备旧权限组清单</strong>
            <p>
              在隔离迁移目录运行以下命令，再导入生成的 groups.json。不要上传用户数据、密钥或完整快照。
            </p>
            <code>python3 -B tools/fcboard/line_review.py panel &lt; raw.json &gt; groups.json</code>
          </div>
        ) : (
          <>
            <p>
              {snapshot.draft.source} · {new Date(snapshot.draft.captured * 1000).toLocaleString()}
            </p>
            <div className="mapBar">
              <strong>
                已核对 {groups.length - blocked} / {groups.length} 组
              </strong>
              <input
                type="search"
                placeholder="搜索权限组或编号"
                value={filter}
                onChange={(e) => search(e.target.value)}
              />
              <label>
                <input type="checkbox" checked={pending} onChange={(e) => only(e.target.checked)} />{' '}
                只看待处理（{blocked}）
              </label>
              <button disabled={busy || net.loading} onClick={net.refresh}>
                刷新线路
              </button>
            </div>
            <div className="mapScroll">
              <table>
                <thead>
                  <tr>
                    {['旧权限组', '归属 / 可用人数', '原节点', '已选 FCP 线路', '校验', '操作'].map(
                      (h) => (
                        <th key={h}>{h}</th>
                      ),
                    )}
                  </tr>
                </thead>
                <tbody>
                  {shown.map((g) => {
                    const s = summary.get(g.group_id),
                      problem = problems.get(g.group_id)
                    return (
                      <tr key={g.group_id}>
                        <td>
                          {title(g)}
                          <small>#{g.group_id}</small>
                        </td>
                        <td>{s ? s.assigned + ' / ' + s.eligible : '—'}</td>
                        <td>{g.old_nodes.length}</td>
                        <td>
                          {g.lines.map((l) => byID.get(l.line_id)?.name || l.line_id).join('、') || '—'}
                        </td>
                        <td className={problem ? 'mapWarn' : 'mapOK'}>
                          {problem || (different(g) ? '已记录差异' : '一致')}
                        </td>
                        <td>
                          <button disabled={busy} onClick={() => open(g)}>
                            {g.lines.length ? '编辑' : '选择线路'}
                          </button>
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
            {!shown.length && <p>没有符合条件的权限组</p>}
            {edit && (
              <Editor
                group={edit}
                name={title(edit)}
                lines={lines}
                close={() => open(undefined)}
                save={(g) => {
                  set({
                    ...snapshot,
                    draft: {
                      ...snapshot.draft,
                      groups: groups.map((old) => (old.group_id === g.group_id ? g : old)),
                    },
                  })
                  open(undefined)
                  mark(true)
                  fail('')
                }}
              />
            )}
          </>
        )}
      </Card>
    </div>
  )
}
function Editor({
  group,
  name,
  lines,
  save,
  close,
}: {
  group: Mapping
  name: string
  lines: ManagedLine[]
  save: (v: Mapping) => void
  close: () => void
}) {
  const [g, change] = useState(group)
  const [filter, search] = useState('')
  const byID = inventory(lines)
  const problem = issue(g, byID)
  const selected = new Map(g.lines.map((l) => [l.line_id, l]))
  const remove = (id: string) =>
    change({ ...g, lines: g.lines.filter((l) => l.line_id !== id), change_review: '' })
  return (
    <Modal drawer title={'选择线路 · ' + name} close={close}>
      <div className="stack fcMap">
        <strong>旧节点（{g.old_nodes.length}）</strong>
        <div className="mapBar">
          {g.old_nodes.map((n) => (
            <span key={n.node_id}>
              #{n.node_id} · {label(n.rate_bp)}
            </span>
          ))}
        </div>
        <strong>已选线路（{g.lines.length}）</strong>
        <div className="mapBar">
          {g.lines.map((l) => (
            <button key={l.line_id} onClick={() => remove(l.line_id)}>
              {byID.get(l.line_id)?.name || l.line_id} · {label(l.rate_bp)} ×
            </button>
          ))}
        </div>
        <input
          type="search"
          placeholder="搜索线路名称或 ID"
          value={filter}
          onChange={(e) => search(e.target.value)}
        />
        <div className="mapOptions">
          {lines
            .filter((l) => (l.name + ' ' + l.id).toLowerCase().includes(filter.trim().toLowerCase()))
            .map((l) => (
              <label key={l.id}>
                <input
                  type="checkbox"
                  checked={selected.has(l.id)}
                  disabled={!selected.has(l.id) && !selectable(l)}
                  onChange={(e) =>
                    e.target.checked
                      ? change({
                          ...g,
                          lines: [...g.lines, { line_id: l.id, rate_bp: l.rate_bp }],
                          change_review: '',
                        })
                      : remove(l.id)
                  }
                />
                <span>
                  {l.name}
                  <small>{l.id}</small>
                </span>
                <span>{selectable(l) ? label(l.rate_bp) : l.enabled ? '不可用' : '已停用'}</span>
              </label>
            ))}
          {!lines.length && <p>暂无线路，请先在节点管理创建并启用节点。</p>}
        </div>
        {g.lines.length > 0 && different(g) && (
          <label>
            线路数量或倍率有变化，请填写已确认的复核编号
            <input
              maxLength={63}
              placeholder="字母或数字开头，可含 - 和 _"
              value={g.change_review}
              onChange={(e) => change({ ...g, change_review: e.target.value })}
            />
          </label>
        )}
        <div className="mapBar">
          <span className="mapWarn" role="status">
            {problem}
          </span>
          <button onClick={close}>取消</button>
          <button className="primary" disabled={!!problem} onClick={() => save(g)}>
            保存选择
          </button>
        </div>
      </div>
    </Modal>
  )
}
