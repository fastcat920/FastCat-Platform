import { useEffect, useState } from 'react'
import { Card, Line, Modal, useApp, useLoad, useTask } from './ui'
import { useSpace } from './workspace'
type Target = { stamp: string; name: string; url: string }
type Entry = { revision: number; apis: string[]; targets: Target[]; issued: number; expires: number }
type Pending = { id: number; previous: number; apis: string[]; targets: Target[] }
type Registry = {
  pending?: Pending | null
  enabled: boolean
  urls: string[]
  history: Entry[]
  cloud_error: boolean
  targets: Target[] | null
  states: { stamp: string; status: string; attempts: number; checked: number }[]
}
const path = '/v1/admin/discovery'
const date = (t: number) => new Date(t * 1000).toLocaleString()
const names: Record<string, string> = {
  queued: '等待同步',
  storage: '存储上传或回读失败',
  public: '公网回读不一致或不可达',
  verified: '已验证',
  changed: '目标变更',
}
export function Discovery({ section, legacy }: { section: string; legacy: React.ReactNode }) {
  const { api, reload, notify } = useApp()
  const { visit } = useSpace()
  const [watching, poll] = useState(false)
  const { data, message, loading } = useLoad<Registry>(
    api.staff?.role === 'manager' ? path : null,
    watching ? 8000 : 0,
  )
  const { busy, submit, run } = useTask()
  const [issued, mark] = useState(0)
  const [confirming, confirm] = useState<Pending>()
  const [discarding, discard] = useState<Pending>()
  const [draft, set] = useState<{
    draftID: number
    previous: number
    apis: string[]
    targets: string[]
  }>()
  const [probes, probe] = useState<Record<string, boolean>>({})
  const head = data?.history?.[0]
  const pendingSync = head?.targets.some(
    (t) => (data?.states.find((s) => s.stamp === t.stamp)?.status ?? 'queued') === 'queued',
  )
  useEffect(() => {
    poll(!!pendingSync && !busy && !draft && !confirming && !discarding && section !== 'history')
  }, [pendingSync, busy, draft, confirming, discarding, section])
  if (!data) return message
  const expired = head && head.expires <= Date.now() / 1000
  const verified = (head?.targets || []).filter((t) =>
    data.states.some((s) => s.stamp === t.stamp && s.status === 'verified'),
  ).length
  const syncing = issued > (head?.revision || 0)
  const saved = syncing ? null : data.pending
  const outdated = saved && saved.previous !== (head?.revision || 0)
  const missing = saved?.targets.some((t) => !data.targets?.some((x) => x.stamp === t.stamp))
  const scope = (v: Pending) => ['面板本地', ...v.targets.map((t) => t.name + ' · ' + t.url)].join('、')
  const history = section === 'history'
  const targets = section === 'targets'
  function edit(v?: Entry) {
    probe({})
    set({
      previous: head?.revision || 0,
      draftID: saved?.id || 0,
      apis: v?.apis || saved?.apis || head?.apis || [''],
      targets: (saved || head)?.targets.map((t) => t.stamp) || [],
    })
  }
  return (
    <Card
      title={history ? '签名发布记录' : targets ? '同步范围与验证状态' : '接口地址与分发'}
      extra={
        <div className="actions">
          {section === 'api' && (
            <button onClick={() => visit('config', { filter: 'targets' })}>管理发布目标</button>
          )}
          {data.enabled && (
            <>
              <button onClick={() => reload()}>刷新状态</button>
              {
                <>
                  <button
                    className={!saved || outdated || missing ? 'primary' : ''}
                    disabled={busy || loading || syncing}
                    onClick={() => edit()}
                  >
                    编辑配置
                  </button>
                  <button
                    className={saved && !outdated && !missing ? 'primary' : ''}
                    disabled={syncing || loading || !saved || busy || !!outdated || missing}
                    onClick={() => confirm(saved || undefined)}
                  >
                    发布配置
                  </button>
                </>
              }
            </>
          )}
        </div>
      }
    >
      {!data.enabled ? (
        <>
          {legacy}
          <p className="caption">尚未启用 V2 自动签名。请先配置独立的客户端引导文件和签名密钥。</p>
        </>
      ) : (
        <>
          {message}
          {data.cloud_error && <p role="alert">云目标暂不可用，请检查云资源服务。</p>}
          {syncing ? (
            <p role="status">修订 {issued} 已签发，正在核实面板状态。若长时间未更新，请刷新状态。</p>
          ) : saved ? (
            <div className="reviewBox stack">
              <strong>待发布草稿 · 尚未生效</strong>
              <Line label="接口顺序">{saved.apis.join(' → ')}</Line>
              <Line label="发布目标">{scope(saved)}</Line>
              {outdated && <p role="alert">生效版本已变更，请编辑并重新保存草稿。</p>}
              {missing && <p role="alert">部分目标已失效，请重新选择。</p>}
              <div className="actions">
                <button disabled={busy} onClick={() => discard(saved)}>
                  放弃草稿
                </button>
              </div>
            </div>
          ) : (
            <p className="caption">暂无待发布变更。编辑配置并保存草稿后即可发布。</p>
          )}
          {discarding && (
            <Modal drawer title="放弃草稿" locked={busy} close={() => discard(undefined)}>
              <p>放弃待发布变更？已发布的配置将保持不变。</p>
              <button
                disabled={busy}
                onClick={() =>
                  run(async () => {
                    await api.request(path, { action: 'discard', draftID: discarding.id })
                    discard(undefined)
                    reload()
                  })
                }
              >
                确认放弃
              </button>
            </Modal>
          )}
          {confirming && (
            <Modal drawer title="发布配置" locked={busy} close={() => confirm(undefined)}>
              <form
                className="stack"
                onSubmit={submit(async () => {
                  const result = await api.request<{ revision: number }>(path, {
                    action: 'publish',
                    draftID: confirming.id,
                    previous: confirming.previous,
                    apis: confirming.apis,
                    targets: confirming.targets.map((t) => t.stamp),
                  })
                  mark(result.revision)
                  confirm(undefined)
                  reload()
                  notify(
                    confirming.targets.length ? '已签名发布，OSS 将依次同步' : '已签名发布至面板本地',
                  )
                })}
              >
                <Line label="当前接口">{head?.apis.join(' → ') || '尚未发布'}</Line>
                <Line label="发布后接口">{confirming.apis.join(' → ')}</Line>
                <Line label="发布目标">{scope(confirming)}</Line>
                <label className="check">
                  <input type="checkbox" required />
                  已核对地址顺序和发布目标
                </label>
                <button className="primary" disabled={busy}>
                  确认发布
                </button>
              </form>
            </Modal>
          )}
          {head ? (
            <>
              <Line label="面板本地">
                <span className={expired ? 'danger' : ''}>
                  {(expired ? '已过期 · 修订 ' : '生效修订 ') + head.revision} · 有效至{' '}
                  {date(head.expires)}
                </span>
              </Line>
              {!history && (
                <>
                  <Line label="OSS 同步">
                    {head.targets.length
                      ? verified + ' / ' + head.targets.length + ' 个目标已验证'
                      : '仅面板本地，未选择 OSS 目标'}
                  </Line>
                  <Line label="客户端">
                    {expired ? '请重新发布有效配置。' : '下次读取配置源并通过校验后生效。'}
                  </Line>
                </>
              )}
              {!history &&
                head.apis.map((url, i) => (
                  <Line key={url} label={i ? '备用 ' + i : '主接口'}>
                    {url}
                  </Line>
                ))}
              {!history &&
                head.targets.map((t) => {
                  const s = data.states.find((x) => x.stamp === t.stamp)
                  return (
                    <Line key={t.stamp} label={t.name}>
                      <span>
                        {names[s?.status || 'queued'] || '状态待确认'} · {t.url}
                        {s?.checked ? ' · ' + date(s.checked) : ''}
                      </span>
                    </Line>
                  )
                })}
              {!history && !!head.targets.length && (
                <button
                  disabled={busy}
                  onClick={() =>
                    run(async () => {
                      await api.request(path, { previous: head.revision, retry: true })
                      reload()
                      notify('已加入同步队列')
                    })
                  }
                >
                  重新同步当前版本
                </button>
              )}
              {history && (
                <section className="stack">
                  {data.history.map((v) => (
                    <div className="stack" key={v.revision}>
                      <strong>
                        修订 {v.revision} · {date(v.issued)}
                      </strong>
                      <span>{v.apis.join(' → ')}</span>
                      <small>
                        面板本地{v.targets.map((t) => ' · ' + t.name)} · 有效至 {date(v.expires)}
                      </small>
                      {v !== head && (
                        <button disabled={syncing || busy || loading} onClick={() => edit(v)}>
                          用此版本地址编辑草稿
                        </button>
                      )}
                    </div>
                  ))}
                </section>
              )}
            </>
          ) : (
            <p>尚未发布 V2 配置，请先编辑配置并保存草稿。</p>
          )}
          <details open={targets}>
            <summary>客户端预置的配置源</summary>
            {data.urls.map((url) => (
              <p key={url}>{url}</p>
            ))}
          </details>
          {draft && (
            <Modal drawer locked={busy} title="编辑配置" close={() => set(undefined)}>
              <form
                className="stack"
                onSubmit={submit(async () => {
                  await api.request(path, { ...draft, action: 'save' })
                  set(undefined)
                  reload()
                  if (history) visit('config', { filter: 'api' })
                  notify(
                    history
                      ? '已恢复历史地址，沿用当前发布目标，请核对草稿'
                      : '草稿已保存，当前配置未变更',
                  )
                })}
              >
                <small>
                  仅填写同一业务环境的 HTTPS
                  地址，不含路径和末尾斜杠。按列表顺序优先连接。保存草稿不会影响客户端。
                </small>
                {draft.apis.map((url, i) => (
                  <div key={i}>
                    <label>
                      {i ? '备用接口 ' + i : '主接口'}
                      <input
                        required
                        type="url"
                        placeholder="https://api.example.com"
                        value={url}
                        onChange={(e) =>
                          set({
                            ...draft,
                            apis: draft.apis.map((u, n) => (n === i ? e.target.value : u)),
                          })
                        }
                      />
                    </label>
                    <div className="actions">
                      <button
                        type="button"
                        disabled={!url || busy}
                        onClick={() =>
                          run(async () => {
                            const r = await api.request<{ ok: boolean }>(path, { probe: url })
                            probe({ ...probes, [url]: r.ok })
                          })
                        }
                      >
                        检测
                      </button>
                      {url in probes && (probes[url] ? '可达' : '未通过')}
                      {i > 0 && (
                        <button
                          type="button"
                          onClick={() => {
                            const list = [...draft.apis]
                            list.splice(i, 1)
                            list.splice(i - 1, 0, url)
                            set({ ...draft, apis: list })
                          }}
                        >
                          上移
                        </button>
                      )}
                      {draft.apis.length > 1 && (
                        <button
                          type="button"
                          onClick={() => set({ ...draft, apis: draft.apis.filter((_, n) => n !== i) })}
                        >
                          移除
                        </button>
                      )}
                    </div>
                  </div>
                ))}
                {draft.apis.length < 6 && (
                  <button type="button" onClick={() => set({ ...draft, apis: [...draft.apis, ''] })}>
                    添加备用接口
                  </button>
                )}
                <strong>同步目标</strong>
                <small>
                  默认发布到面板本地。仅列出客户端预置且文件名为 fastcat-v2.json 的启用目标。
                </small>
                {[
                  ...(data.targets || []),
                  ...((saved || head)?.targets || []).filter(
                    (t) => !data.targets?.some((x) => x.stamp === t.stamp),
                  ),
                ].map((t) => (
                  <label key={t.stamp} className="check">
                    <input
                      type="checkbox"
                      checked={draft.targets.includes(t.stamp)}
                      onChange={(e) =>
                        set({
                          ...draft,
                          targets: e.target.checked
                            ? [...draft.targets, t.stamp]
                            : draft.targets.filter((s) => s !== t.stamp),
                        })
                      }
                    />
                    {t.name} · {t.url}
                    {!data.targets?.some((x) => x.stamp === t.stamp) && '（已失效，请取消选择）'}
                  </label>
                ))}

                <button className="primary" disabled={busy}>
                  保存草稿
                </button>
              </form>
            </Modal>
          )}
        </>
      )}
    </Card>
  )
}
