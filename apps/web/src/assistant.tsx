import { useState } from 'react'
import { Bot, Plus } from 'lucide-react'
import { Card, Empty, field, useLoad } from './ui'
import { useSpace } from './workspace'
import { AdminTable } from './admin-table'
import {
  AIStatus,
  FormPanel,
  RemoveAI,
  aiBase,
  record,
  useAIFilter,
  useSaveAI,
  usable,
  type Catalog,
  type Closing,
} from './assistant-common'
import { AssistantDraft } from './assistant-draft'
import type { AIAgent } from './contracts'

export function Assistants() {
  const { data, message } = useLoad<Catalog>(aiBase + 'catalog')
  const { visit } = useSpace()
  const [edit, set] = useState<Partial<AIAgent>>()
  const [debug, test] = useState<AIAgent>()
  const [remove, confirm] = useState<AIAgent>()
  const { filter, match } = useAIFilter('智能体名称、角色或描述')
  if (!data) return message
  const agents = data.agents.filter((a) => match(a.enabled, a.name, a.profession, a.description))
  const models = data.models.filter((m) => m.kind === 'chat' && usable(data, m))
  const name = (id: string) => data.models.find((m) => m.id === id)?.name || '—'
  const scope = (a: AIAgent) =>
    a.scope === 'all'
      ? '全部知识库'
      : a.scope === 'none'
        ? '不使用'
        : a.collections.map((id) => data.collections.find((c) => c.id === id)?.name).join('、')
  return (
    <Card
      title="AI 助手"
      extra={
        <div className="actions">
          <button type="button" className="primary" onClick={() => set({})}>
            <Plus />
            创建智能体
          </button>
        </div>
      }
    >
      {filter(agents.length)}
      {!data.agents.length ? (
        <div className="aiEmpty">
          <Bot />
          <strong>暂无智能体</strong>
          <p>
            {models.length
              ? '为客服设置角色、服务指令和可用知识，调试后即可在在线会话中生成回复草稿。'
              : '先添加一个可用的对话模型，再为智能体设置角色和可查阅的知识。'}
          </p>
          {!models.length && <button onClick={() => visit('models')}>前往模型管理</button>}
        </div>
      ) : agents.length ? (
        <AdminTable
          label="智能体列表"
          items={agents}
          rowKey={(a) => a.id}
          widths={{ 智能体: 220, 状态: 110, 对话模型: 165, 备用模型: 150, 知识范围: 200, 操作: 94 }}
          columns={[
            [
              '智能体',
              (a) => (
                <>
                  <strong>{a.name}</strong>
                  {a.profession && <small className="aiSubline">{a.profession}</small>}
                </>
              ),
            ],
            [
              '状态',
              (a) =>
                a.enabled && !models.some((m) => [a.model, a.fallback].includes(m.id)) ? (
                  <span className="pill warn">模型不可用</span>
                ) : (
                  <AIStatus enabled={a.enabled} />
                ),
            ],
            ['对话模型', (a) => name(a.model)],
            ['备用模型', (a) => name(a.fallback)],
            ['知识范围', scope],
            [
              '操作',
              (a) => (
                <>
                  <button onClick={() => set(a)}>编辑</button>
                  <button
                    disabled={!a.enabled || !models.some((m) => [a.model, a.fallback].includes(m.id))}
                    onClick={() => test(a)}
                  >
                    调试
                  </button>
                  <button
                    onClick={() =>
                      set({ ...a, id: '', revision: 0, name: a.name + ' 副本', enabled: false })
                    }
                  >
                    复制智能体
                  </button>
                  <button className="danger" onClick={() => confirm(a)}>
                    删除
                  </button>
                </>
              ),
            ],
          ]}
        />
      ) : (
        <Empty>没有符合筛选条件的智能体</Empty>
      )}
      {edit && <AgentEditor data={data} agent={edit} close={() => set(undefined)} />}
      {debug && <AssistantDraft selected={debug} close={() => test(undefined)} />}
      {remove && <RemoveAI kind="agent" item={remove} close={() => confirm(undefined)} />}
    </Card>
  )
}

function AgentEditor({ data, agent: a, close }: Closing & { data: Catalog; agent: Partial<AIAgent> }) {
  const save = useSaveAI(close)
  const { visit } = useSpace()
  const models = data.models.filter((m) => m.kind === 'chat')
  const preferred =
    models.find((m) => m.default && usable(data, m)) || models.find((m) => usable(data, m))
  const [model, choose] = useState(a.model || preferred?.id || '')
  const [fallback, backup] = useState(a.fallback || '')
  const [scope, scopeTo] = useState(a.scope || 'none')
  const [ids, select] = useState(a.collections || [])
  const [delay, setDelay] = useState((a.dialogue?.wait_ms ?? 3000) / 1000)
  const choices = models.map((m) => (
    <option key={m.id} value={m.id} disabled={!usable(data, m)}>
      {m.name} · {data.providers.find((p) => p.id === m.provider)?.name}
      {!usable(data, m) ? ' · 已停用' : ''}
    </option>
  ))
  return (
    <FormPanel
      title={a.id ? '编辑智能体' : a.name ? '复制智能体' : '创建智能体'}
      close={close}
      disabled={!model || (scope === 'selected' && !ids.length)}
      submit={(f) =>
        save(
          'agents',
          {
            ...record(a.id ? (a as AIAgent) : undefined),
            name: field(f, 'name'),
            profession: field(f, 'profession'),
            description: field(f, 'description'),
            instructions: field(f, 'instructions'),
            model,
            fallback,
            scope,
            autonomous: f.has('autonomous'),
            business: f.has('business'),
            dialogue: {
              turns: Number(f.get('turns')),
              minutes: Number(f.get('minutes')),
              wait_ms: Math.round(Number(f.get('wait')) * 1000),
              max_wait_ms: Math.round(Number(f.get('maxWait')) * 1000),
              follow: f.has('follow'),
              compact: f.has('compact'),
              resume: f.has('resume'),
            },
            collections: scope === 'selected' ? ids : [],
            detail: field(f, 'detail'),
            enabled: f.has('enabled'),
            markdown: f.has('markdown'),
            datetime: f.has('datetime'),
          },
          '智能体已保存',
        )
      }
    >
      <h3>基本信息</h3>
      <div className="aiSplit">
        <label>
          名称
          <input
            name="name"
            required
            maxLength={80}
            defaultValue={a.name}
            placeholder="例如，套餐顾问"
          />
        </label>
        <label>
          职业 / 角色
          <input
            name="profession"
            defaultValue={a.profession}
            maxLength={120}
            placeholder="例如，售后客服"
          />
        </label>
      </div>
      <label>
        能力描述
        <input
          name="description"
          defaultValue={a.description}
          maxLength={500}
          placeholder="向坐席说明适用场景"
        />
      </label>
      <label>
        服务指令
        <textarea
          rows={5}
          name="instructions"
          maxLength={10000}
          required
          defaultValue={a.instructions}
          placeholder="说明如何回答问题、需要核实的内容和交给人工处理的情况。"
        />
      </label>
      <h3>模型配置</h3>
      <div className="aiSplit">
        <label>
          对话模型
          <select
            required
            value={model}
            onChange={(e) => {
              choose(e.target.value)
              if (e.target.value === fallback) backup('')
            }}
          >
            <option value="">请选择模型</option>
            {choices}
          </select>
        </label>
        <label>
          备用对话模型
          <select value={fallback} onChange={(e) => backup(e.target.value)}>
            <option value="">不启用备用模型</option>
            {choices.filter((x) => x.key !== model)}
          </select>
        </label>
      </div>
      {!preferred ? (
        <div className="actions">
          <small>暂无可用对话模型</small>
          <button type="button" onClick={() => visit('models')}>
            前往模型管理
          </button>
        </div>
      ) : (
        <small>主模型请求失败或超时时会尝试备用模型。更改默认模型不会替换已绑定的模型。</small>
      )}
      <label>
        知识范围
        <select value={scope} onChange={(e) => scopeTo(e.target.value)}>
          <option value="none">不使用知识库</option>
          <option value="selected">仅使用所选知识库</option>
          <option value="all">全部知识库（含以后新增）</option>
        </select>
      </label>
      {scope === 'selected' &&
        (data.collections.length ? (
          <div className="checkList">
            {data.collections.map((c) => (
              <label key={c.id} className="check">
                <input
                  type="checkbox"
                  checked={ids.includes(c.id)}
                  onChange={(e) =>
                    select(e.target.checked ? [...ids, c.id] : ids.filter((id) => id !== c.id))
                  }
                />
                {c.name}
                {!c.enabled && '（已停用）'}
              </label>
            ))}
          </div>
        ) : (
          <button type="button" onClick={() => visit('knowledge')}>
            前往创建知识库
          </button>
        ))}
      <label className="check">
        <input type="checkbox" name="autonomous" defaultChecked={a.autonomous ?? !a.id} />
        允许 AI 自主回答
      </label>
      <small>
        开启后，无知识库或资料未命中时，将通过安全检查的问题、当前轮允许使用的近期对话和角色指令发送至所选模型。关闭时仅引用已批准的资料和公开指南，未命中转人工。
      </small>
      <label className="check">
        <input type="checkbox" name="business" defaultChecked={a.business} />
        允许面板只读查询
      </label>
      <small>
        访客可查在售套餐、客户端版本。登录后还可查本人套餐、流量、设备数量、最近订单状态和可用节点数量。查询结果直接回复，不发给模型。
      </small>
      <h3>对话管理</h3>
      <div className="aiSplit">
        <label>
          上下文轮数（0 关闭）
          <input
            type="number"
            required
            name="turns"
            min={0}
            max={30}
            defaultValue={a.dialogue?.turns ?? 10}
          />
        </label>
        <label>
          有效时间（分钟）
          <input
            type="number"
            required
            name="minutes"
            min={1}
            max={1440}
            defaultValue={a.dialogue?.minutes ?? 30}
          />
        </label>
        <label>
          合并等待（秒，0 关闭）
          <input
            type="number"
            required
            name="wait"
            min={0}
            max={10}
            step={0.1}
            defaultValue={delay}
            onChange={(e) => setDelay(Number(e.target.value))}
          />
        </label>
        <label>
          最长等待（秒）
          <input
            type="number"
            required
            name="maxWait"
            min={delay}
            max={30}
            step={0.1}
            defaultValue={(a.dialogue?.max_wait_ms ?? 10000) / 1000}
          />
        </label>
      </div>
      <small>连续消息从首条开始计时。最长等待不能小于合并等待。人工接管后自动暂停 AI。</small>
      <label className="check">
        <input type="checkbox" name="follow" defaultChecked={a.dialogue?.follow ?? true} />
        允许业务查询追问
      </label>
      <label className="check">
        <input type="checkbox" name="compact" defaultChecked={a.dialogue?.compact ?? true} />
        长对话摘要与重复内容压缩
      </label>
      <label className="check">
        <input type="checkbox" name="resume" defaultChecked={a.dialogue?.resume ?? false} />
        交回 AI 后沿用安全的用户问题
      </label>
      <small>
        开启压缩时，本地提取较早问题的关键句，保留近期原文。不向模型发送人工回复、业务查询结果和附件。上下文最多保留
        6000 字节。
      </small>
      <h3>回复设置</h3>
      <label>
        回复详细程度
        <select name="detail" defaultValue={a.detail || 'standard'}>
          <option value="auto">自动</option>
          <option value="concise">简洁</option>
          <option value="standard">标准</option>
          <option value="detailed">详细</option>
        </select>
      </label>
      <div className="aiSplit">
        <label className="check">
          <input type="checkbox" name="markdown" defaultChecked={a.markdown} />
          使用 Markdown 格式
        </label>
        <label className="check">
          <input type="checkbox" name="datetime" defaultChecked={a.datetime} />
          添加当前日期与时间
        </label>
      </div>
      <label className="check">
        <input type="checkbox" name="enabled" defaultChecked={a.enabled ?? true} />
        启用智能体
      </label>
    </FormPanel>
  )
}
