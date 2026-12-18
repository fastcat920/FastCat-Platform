import { useState } from 'react'
import { Plus, Pencil, ShieldCheck, CircleOff, ClipboardList } from 'lucide-react'
import { key } from './api'
import type { Article, Staff, Audit } from './contracts'
import { useApp, useLoad, useTask, Card, Line, Modal, Empty, field, at } from './ui'

const positions: Record<string, string> = {
  manager: '管理员',
  finance: '财务',
  ops: '运维',
  support: '客服',
  publisher: '发布',
}
const kinds: Record<string, string> = { notice: '公告', guide: '使用指南', reply: '内部回复' }
export const timestamp = (v: number) =>
  new Date(v * 1000).toLocaleString('zh-CN', { hour12: false })

export function Directory() {
  const { api, notify, reload } = useApp()
  const staff = useLoad<Staff[]>('/v1/admin/staff')
  const audit = useLoad<Audit[]>('/v1/admin/audit')
  const { submit, busy, run } = useTask()
  const [add, show] = useState(false)
  const [remove, choose] = useState<Staff>()
  const [query, search] = useState('')
  const who = (id: string) =>
    staff.data?.find((a) => a.id === id)?.name ||
    (id === 'bootstrap' ? '部署管理员' : id.slice(0, 8))
  return (
    <div className="stack">
      <Card
        title="员工权限"
        extra={
          <button onClick={() => show(true)}>
            <Plus />
            添加员工
          </button>
        }
      >
        {staff.message}
        {staff.data?.map((x) => (
          <Line
            key={x.id}
            label={x.name + ' · ' + positions[x.role]}
            icon={x.enabled ? ShieldCheck : CircleOff}
          >
            <span className="auditMail">{x.email}</span>
            {!x.enabled ? (
              '已停用'
            ) : x.id === api.staff?.id ? (
              '本人'
            ) : (
              <button onClick={() => choose(x)}>停用</button>
            )}
          </Line>
        ))}
      </Card>
      <Card title="操作记录" extra={<span className="caption">最近 200 条</span>}>
        {audit.message}
        <input
          type="search"
          aria-label="筛选操作记录"
          placeholder="姓名、操作、请求号或对象"
          value={query}
          onChange={(e) => search(e.target.value)}
        />
        {audit.data
          ?.filter((x) => [who(x.actor), x.action, x.id, x.target].join(' ').includes(query.trim()))
          .map((x) => (
            <details className="entry" key={x.id}>
              <summary>
                <span className="auditActor">
                  {who(x.actor)} · {timestamp(x.at)}
                </span>
                <br />
                {x.action}
                <span className={'pill ' + (x.outcome === 'ok' ? '' : 'warn')}>
                  {(
                    { ok: '成功', failed: '失败', denied: '拒绝', started: '受理中' } as Record<
                      string,
                      string
                    >
                  )[x.outcome] || x.outcome}
                </span>
              </summary>
              <p>请求号 {x.id}</p>
              <p>
                {positions[x.role] || '用户'} · {x.actor}
              </p>
              <p>操作对象 {x.target || '无'}</p>
              {x.reason && <p>原因 {x.reason}</p>}
            </details>
          ))}
      </Card>
      {add && (
        <Modal title="添加员工" locked={busy} close={() => show(false)}>
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              await api.request('/v1/admin/staff', {
                email: field(f, 'email'),
                name: field(f, 'name'),
                role: field(f, 'role'),
                password: f.get('password'),
              })
              show(false)
              reload()
              notify('员工已添加')
            })}
          >
            <label>
              显示名
              <input name="name" required autoComplete="off" maxLength={30} />
            </label>
            <label>
              工作邮箱
              <input name="email" required type="email" autoComplete="off" />
            </label>
            <label>
              岗位
              <select name="role" defaultValue="support">
                {Object.entries(positions).map(([k, v]) => (
                  <option key={k} value={k}>
                    {v}
                  </option>
                ))}
              </select>
            </label>
            <label>
              登录密码
              <input
                name="password"
                type="password"
                minLength={12}
                maxLength={72}
                required
                autoComplete="new-password"
              />
            </label>
            <button className="primary" disabled={busy}>
              创建账户
            </button>
          </form>
        </Modal>
      )}
      {remove && (
        <Modal title="停用员工" close={() => choose(undefined)} locked={busy}>
          <p>停用 {remove.email} 后会注销所有员工会话、退回已接咨询并撤销协助权限。</p>
          <button
            className="full danger"
            disabled={busy}
            onClick={() =>
              run(async () => {
                await api.request('/v1/admin/staff/' + remove.id + '/disable', {})
                choose(undefined)
                reload()
                notify('员工已停用')
              })
            }
          >
            确认停用
          </button>
        </Modal>
      )}
    </div>
  )
}

export function Library({ edit = false }: { edit?: boolean }) {
  const { api, notify, reload } = useApp()
  const { data, message } = useLoad<Article[]>(edit ? '/v1/admin/content' : '/v1/public/content')
  const [doc, select] = useState<Article>()
  const [query, find] = useState('')
  const { busy, submit } = useTask()
  const items = data?.filter((x) =>
    [x.title, x.body, kinds[x.kind]].join(' ').toLowerCase().includes(query.trim().toLowerCase()),
  )
  return (
    <div className="stack">
      <Card
        title={edit ? '发布与知识库' : '帮助中心'}
        extra={
          edit && (
            <button
              onClick={() =>
                select({
                  id: key(),
                  revision: 0,
                  title: '',
                  body: '',
                  kind: 'guide',
                  published: false,
                  updated: 0,
                })
              }
            >
              <Plus />
              新建内容
            </button>
          )
        }
      >
        {message}
        <input
          type="search"
          aria-label="搜索内容"
          placeholder="按标题或正文查找"
          value={query}
          onChange={(e) => find(e.target.value)}
        />
        {items?.length === 0 && <Empty>{query ? '没有匹配的内容' : '暂无内容'}</Empty>}
        {items?.map((x) => (
          <details key={x.id} className="entry">
            <summary>
              <span className="pill">{kinds[x.kind]}</span>
              {x.title} {edit && !x.published && ' · 草稿'}
            </summary>
            <header>
              <small>
                {at(x.updated)} · 第 {x.revision} 版
              </small>
              {edit && (
                <button onClick={() => select(x)}>
                  <Pencil />
                  编辑
                </button>
              )}
            </header>
            <p>{x.body}</p>
          </details>
        ))}
      </Card>
      {doc && (
        <Modal
          title={doc.revision ? '编辑内容' : '新建内容'}
          close={() => select(undefined)}
          locked={busy}
        >
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              await api.request('/v1/admin/content', {
                ...doc,
                kind: field(f, 'kind') || doc.kind,
                title: field(f, 'title'),
                body: field(f, 'body'),
                published: f.has('publish'),
              })
              select(undefined)
              reload()
              notify('内容已保存')
            })}
          >
            <label>
              内容分类
              <select name="kind" defaultValue={doc.kind} disabled={!!doc.revision}>
                {Object.entries(kinds).map(([k, v]) => (
                  <option key={k} value={k}>
                    {v}
                  </option>
                ))}
              </select>
            </label>
            <label>
              标题
              <input name="title" defaultValue={doc.title} required maxLength={60} />
            </label>
            <label>
              正文
              <textarea name="body" rows={8} maxLength={1500} defaultValue={doc.body} required />
            </label>
            <label className="check">
              <input type="checkbox" name="publish" defaultChecked={doc.published} />
              发布此版本
            </label>
            <small>
              <ClipboardList /> 内部回复仅供员工使用。公告和指南发布后所有人可见。
            </small>
            <button className="primary" disabled={busy}>
              保存内容
            </button>
          </form>
        </Modal>
      )}
    </div>
  )
}
