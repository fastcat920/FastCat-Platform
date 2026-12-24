import { useState } from 'react'
import { Boxes, Plus, RefreshCw } from 'lucide-react'
import { SecondaryActions } from './list-tools'
import { AdminTable } from './admin-table'
import { Card, Empty, field, useApp, useLoad, useTask } from './ui'
import {
  aiBase,
  AIStatus,
  FormPanel,
  RemoveAI,
  record,
  useAIFilter,
  useSaveAI,
  usable,
  type Removal,
  type Closing,
  type Catalog,
} from './assistant-common'
import type { AIModel, AIProvider, AIUsage } from './contracts'
import { timestamp } from './operators'

const commonModels = (protocol?: string, kind = 'chat') =>
  kind === 'embedding'
    ? ['text-embedding-3-small', 'text-embedding-3-large', 'text-embedding-v3', 'bge-m3']
    : protocol === 'anthropic'
      ? ['claude-sonnet-4-5', 'claude-haiku-4-5', 'claude-opus-4-5']
      : [
          'gpt-4.1-mini',
          'gpt-4.1',
          'gpt-4o-mini',
          'gpt-4o',
          'deepseek-chat',
          'deepseek-reasoner',
          'qwen-plus',
          'qwen-turbo',
          'qwen-max',
          'glm-4-flash',
          'gemini-2.5-flash',
          'gemini-2.5-pro',
        ]
const modes = { services: '模型服务', models: '模型目录', usage: '调用记录' }
const protocol = (v: string) => (v === 'anthropic' ? 'Anthropic Messages' : 'OpenAI 兼容')
const typeName = (v: string) => (v === 'chat' ? '对话' : '向量')
export function Models() {
  const { api, notify, reload } = useApp()
  const { data, message } = useLoad<Catalog>(aiBase + 'catalog')
  const { busy, run } = useTask()
  const [view, change] = useState<keyof typeof modes>('services')
  const [provider, providerForm] = useState<{ item?: AIProvider }>()
  const [model, modelForm] = useState<{ item?: AIModel; provider?: string }>()
  const [remove, confirm] = useState<Removal>()
  const { filter, match } = useAIFilter('服务名称、模型或接口')
  if (!data) return message
  const services = data.providers.filter((p) =>
    match(
      p.enabled,
      p.name,
      p.endpoint,
      protocol(p.protocol),
      ...data.models.filter((m) => m.provider === p.id).map((m) => m.name + ' ' + m.model),
    ),
  )
  const parent = (id: string) => data.providers.find((p) => p.id === id)
  const models = data.models.filter((m) =>
    match(usable(data, m), m.name, m.model, parent(m.provider)?.name || '', typeName(m.kind)),
  )
  function test(m: AIModel) {
    run(async () => {
      const result = await api.request<{ duration: number }>(aiBase + 'test', record(m))
      notify(m.name + ' 连接成功 · ' + result.duration + ' ms')
      reload()
    })
  }
  return (
    <Card
      title="模型管理"
      extra={
        <div className="actions">
          <SecondaryActions>
            <button type="button" onClick={reload}>
              <RefreshCw />
              刷新
            </button>
            {data.providers.length > 0 && (
              <button type="button" onClick={() => modelForm({})}>
                <Plus />
                添加模型
              </button>
            )}
          </SecondaryActions>
          <button type="button" className="primary" onClick={() => providerForm({})}>
            <Plus />
            添加模型服务
          </button>
        </div>
      }
    >
      {view !== 'usage' && filter}
      <div className="aiToggle" role="group" aria-label="模型视图">
        {(Object.keys(modes) as (keyof typeof modes)[]).map((v) => (
          <button key={v} aria-pressed={view === v} onClick={() => change(v)}>
            {modes[v]}
          </button>
        ))}
      </div>
      {view === 'usage' ? (
        <Usage items={data.usage} />
      ) : view === 'services' ? (
        !data.providers.length ? (
          <div className="aiEmpty">
            <Boxes />
            <strong>暂未连接模型服务</strong>
            <p>
              填写服务地址和 API 密钥，可同时添加首个对话模型。支持 OpenAI 兼容接口和 Anthropic
              Messages。
            </p>
          </div>
        ) : services.length ? (
          <AdminTable
            label="模型服务列表"
            rowKey={(p) => p.id}
            items={services}
            widths={{ 服务名称: 164, 协议: 160, 服务地址: 240, 模型数: 84, 状态: 90, 操作: 94 }}
            columns={[
              [
                '服务名称',
                (p) => (
                  <button className="itemName" onClick={() => providerForm({ item: p })}>
                    {p.name}
                  </button>
                ),
              ],
              ['协议', (p) => protocol(p.protocol)],
              [
                '服务地址',
                (p) => (
                  <>
                    {p.endpoint}
                    <small className="aiSubline">{p.configured ? '密钥已配置' : '未配置密钥'}</small>
                  </>
                ),
              ],
              ['模型数', (p) => data.models.filter((m) => m.provider === p.id).length],
              ['状态', (p) => <AIStatus enabled={p.enabled} />],
              [
                '操作',
                (p) => (
                  <>
                    <button onClick={() => providerForm({ item: p })}>连接配置</button>
                    <button onClick={() => modelForm({ provider: p.id })}>添加模型</button>
                    <button className="danger" onClick={() => confirm({ kind: 'provider', item: p })}>
                      删除
                    </button>
                  </>
                ),
              ],
            ]}
          />
        ) : (
          <Empty>没有匹配的模型服务</Empty>
        )
      ) : models.length ? (
        <AdminTable
          label="模型目录"
          rowKey={(m) => m.id}
          items={models}
          widths={{ 模型名称: 168, 模型标识: 190, 供应商: 145, 类型: 105, 状态: 105, 操作: 96 }}
          columns={[
            [
              '模型名称',
              (m) => (
                <>
                  <button className="itemName" onClick={() => modelForm({ item: m })}>
                    {m.name}
                  </button>{' '}
                  {m.default && <span className="pill green">默认</span>}
                </>
              ),
            ],
            ['模型标识', (m) => m.model],
            ['供应商', (m) => parent(m.provider)?.name],
            ['类型', (m) => typeName(m.kind)],
            [
              '状态',
              (m) =>
                m.enabled && !usable(data, m) ? (
                  <span className="pill warn">服务停用</span>
                ) : (
                  <AIStatus enabled={m.enabled} />
                ),
            ],
            [
              '操作',
              (m) => (
                <>
                  <button onClick={() => modelForm({ item: m })}>编辑</button>
                  <button disabled={!usable(data, m) || busy} onClick={() => test(m)}>
                    测试连接
                  </button>
                  {!m.default && (
                    <button
                      disabled={!usable(data, m) || busy}
                      onClick={() =>
                        run(async () => {
                          await api.request(aiBase + 'models', { ...m, default: true })
                          notify('已设为默认' + typeName(m.kind) + '模型')
                          reload()
                        })
                      }
                    >
                      设为默认
                    </button>
                  )}
                  <button className="danger" onClick={() => confirm({ item: m, kind: 'model' })}>
                    删除
                  </button>
                </>
              ),
            ],
          ]}
        />
      ) : (
        <Empty>{data.models.length ? '没有匹配的模型' : '暂无模型，请先连接服务并添加模型。'}</Empty>
      )}
      {provider && <ProviderForm item={provider.item} close={() => providerForm(undefined)} />}
      {model && (
        <ModelForm
          data={data}
          item={model.item}
          provider={model.provider}
          close={() => modelForm(undefined)}
          saved={() => change('models')}
        />
      )}
      {remove && <RemoveAI {...remove} close={() => confirm(undefined)} />}
    </Card>
  )
}
function Usage({ items }: { items: AIUsage[] }) {
  if (!items.length) return <Empty>暂无调用记录</Empty>
  const purposes: Record<string, string> = {
    test: '连接测试',
    debug: '智能体调试',
    draft: '会话草稿',
    index: '知识索引',
    retrieve: '知识检索',
  }
  return (
    <>
      <AdminTable
        label="调用记录"
        items={items.map((x, i) => ({ ...x, i }))}
        rowKey={(x) => String(x.i)}
        widths={{ 时间: 182, 模型: 185, 场景: 110, 结果: 84, 输入: 80, 输出: 80, 耗时: 92 }}
        columns={[
          ['时间', (x) => timestamp(x.at)],
          [
            '模型',
            (x) => (
              <>
                {x.model}
                <small className="aiSubline">{x.provider}</small>
              </>
            ),
          ],
          ['场景', (x) => purposes[x.purpose] || x.purpose],
          [
            '结果',
            (x) => (
              <span className={'pill ' + (x.success ? 'green' : 'red')}>
                {x.success ? '成功' : '失败'}
              </span>
            ),
          ],
          ['输入', (x) => x.input],
          ['输出', (x) => x.output],
          ['耗时', (x) => x.duration + ' ms'],
        ]}
      />
      <small>显示最近 100 次调用，输入、输出按服务返回的 Token 数统计。</small>
    </>
  )
}
const services = [
  ['OpenAI', 'https://api.openai.com/v1', 'gpt-4.1-mini'],
  ['DeepSeek', 'https://api.deepseek.com/v1', 'deepseek-chat'],
  ['通义千问', 'https://dashscope.aliyuncs.com/compatible-mode/v1', 'qwen-plus'],
  ['月之暗面', 'https://api.moonshot.cn/v1', 'moonshot-v1-8k'],
  ['百川智能', 'https://api.baichuan-ai.com/v1', 'Baichuan4'],
  ['Anthropic', 'https://api.anthropic.com/v1', 'claude-sonnet-4-5'],
]
function ProviderForm({ item: p, close }: Closing & { item?: AIProvider }) {
  const save = useSaveAI(close)
  const [type, select] = useState(p?.protocol || 'openai')
  const [url, change] = useState(p?.endpoint || '')
  const [preset, setPreset] = useState('')
  const needsKey = !p || url.trim().replace(/\/+$/, '') !== p.endpoint
  return (
    <FormPanel
      title={p ? '连接配置' : '添加模型服务'}
      close={close}
      submit={(f) =>
        save(
          'providers',
          {
            ...record(p),
            name: field(f, 'name'),
            protocol: type,
            endpoint: url,
            key: field(f, 'key'),
            initial_model: field(f, 'initial_model'),
            enabled: f.has('enabled'),
          },
          '模型服务已保存',
        )
      }
    >
      {!p && (
        <label>
          常用服务
          <select
            value={preset}
            onChange={(e) => {
              const value = e.target.value
              const row = services.find((r) => r[0] === value)
              setPreset(value)
              change(row?.[1] || '')
              select(value === 'Anthropic' ? 'anthropic' : 'openai')
            }}
          >
            <option value="">自定义服务</option>
            {services.map(([label]) => (
              <option key={label}>{label}</option>
            ))}
          </select>
          <small>预设仅用于填表，保存前请核对服务地址和账号可用的模型。</small>
        </label>
      )}
      <label>
        服务名称
        <input
          required
          maxLength={80}
          name="name"
          key={preset}
          defaultValue={p?.name || preset}
          placeholder="例如，客服专用服务"
        />
      </label>
      <label>
        接口协议
        <select disabled={!!p} value={type} onChange={(e) => select(e.target.value)}>
          <option value="openai">OpenAI 兼容 · Chat Completions</option>
          <option value="anthropic">Anthropic Messages</option>
        </select>
      </label>
      <label>
        基础地址
        <input
          type="url"
          required
          maxLength={2048}
          pattern="https://.+"
          value={url}
          onChange={(e) => change(e.target.value)}
          placeholder={type === 'openai' ? 'https://api.openai.com/v1' : 'https://api.anthropic.com/v1'}
        />
      </label>
      <label>
        API 密钥
        <input
          type="password"
          name="key"
          key={preset}
          required={needsKey}
          maxLength={4096}
          autoComplete="new-password"
          placeholder={needsKey ? '请输入服务密钥' : '已配置，留空保持不变'}
        />
      </label>
      <small>
        {p && needsKey ? '服务地址已变化，请重新输入对应的密钥。' : '密钥加密保存，保存后无法查看明文。'}
      </small>
      {!p && (
        <label>
          首个对话模型（可选）
          <datalist id="initialSuggestions">
            {commonModels(type).map((v) => (
              <option key={v} value={v} />
            ))}
          </datalist>
          <input
            list="initialSuggestions"
            name="initial_model"
            key={preset}
            defaultValue={services.find((r) => r[0] === preset)?.[2] || ''}
            maxLength={100}
            placeholder="填写供应商提供的模型标识"
          />
        </label>
      )}
      <label className="check">
        <input name="enabled" type="checkbox" defaultChecked={p?.enabled ?? true} />
        启用模型服务
      </label>
      {p && <small>停用服务会同时停用其下所有模型的调用。</small>}
    </FormPanel>
  )
}

function ModelForm({
  item: m,
  provider,
  data,
  close,
  saved,
}: Closing & { item?: AIModel; provider?: string; data: Catalog; saved: () => void }) {
  const { api, notify } = useApp()
  const save = useSaveAI(close)
  const { busy, run } = useTask()
  const [id, choose] = useState(m?.provider || provider || data.providers[0]?.id)
  const [name, inputName] = useState(m?.name || '')
  const [code, inputCode] = useState(m?.model || '')
  const [kind, mode] = useState(m?.kind || 'chat')
  const [enabled, toggle] = useState(m?.enabled ?? true)
  const [discovered, set] = useState<string[]>([])
  const parent = data.providers.find((p) => p.id === id)
  const options = Array.from(new Set([...discovered, ...commonModels(parent?.protocol, kind)]))
  const defaultModel = data.models.find((x) => x.kind === kind && x.default)
  return (
    <FormPanel
      title={m ? '编辑模型' : '添加模型'}
      disabled={busy || !parent}
      close={close}
      submit={async (f) => {
        await save(
          'models',
          {
            ...record(m),
            provider: id,
            kind,
            model: code,
            name: name.trim() || code,
            enabled,
            max_tokens: kind === 'chat' ? Number(field(f, 'max_tokens')) : 0,
            default: f.has('default'),
          },
          '模型已保存',
        )
        saved()
      }}
    >
      <div className="aiSplit">
        <label>
          模型服务
          <select
            disabled={!!m || busy}
            required
            value={id}
            onChange={(e) => {
              inputCode('')
              choose(e.target.value)
              set([])
              mode('chat')
            }}
          >
            {data.providers.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
                {p.enabled ? '' : ' · 已停用'}
              </option>
            ))}
          </select>
        </label>
        <label>
          模型类型
          <select
            value={kind}
            disabled={!!m}
            onChange={(e) => {
              inputCode('')
              mode(e.target.value)
            }}
          >
            <option value="chat">对话模型</option>
            {parent?.protocol === 'openai' && <option value="embedding">向量模型</option>}
          </select>
        </label>
      </div>
      <div className="aiSplit">
        <label>
          模型标识
          <input
            required
            autoComplete="off"
            list="aiModelSuggestions"
            maxLength={200}
            value={code}
            onChange={(e) => inputCode(e.target.value)}
            placeholder="输入标识或从服务获取"
          />
        </label>
        <div className="actions aiAlignEnd">
          <button
            type="button"
            disabled={busy || !parent?.enabled}
            onClick={() =>
              run(async () => {
                const list = await api.request<string[]>(aiBase + 'discover', record(parent))
                set(list)
                notify(
                  list.length
                    ? '已获取 ' + list.length + ' 个模型'
                    : '该服务没有返回模型，请手动输入标识',
                )
              })
            }
          >
            {busy ? '正在获取…' : '获取模型列表'}
          </button>
        </div>
      </div>
      <datalist id="aiModelSuggestions">
        {options.map((v) => (
          <option key={v} value={v} />
        ))}
      </datalist>
      {options.length > 0 && (
        <label>
          常用模型与服务返回的模型
          <select value={options.includes(code) ? code : ''} onChange={(e) => inputCode(e.target.value)}>
            <option value="">选择模型（以当前服务支持为准）</option>
            {options.map((v) => (
              <option key={v} value={v}>
                {v}
              </option>
            ))}
          </select>
        </label>
      )}
      <label>
        显示名称
        <input
          value={name}
          onChange={(e) => inputName(e.target.value)}
          maxLength={100}
          required={code.length > 100}
          placeholder="默认使用模型标识"
        />
      </label>
      {kind === 'chat' && (
        <label>
          最大输出 Token
          <input
            type="number"
            name="max_tokens"
            required
            min={1}
            max={32768}
            defaultValue={m?.max_tokens || 1024}
          />
        </label>
      )}
      <label className="check">
        <input
          type="checkbox"
          name="enabled"
          checked={enabled}
          onChange={(e) => toggle(e.target.checked)}
        />
        启用模型
      </label>
      <label className="check">
        <input
          key={kind}
          type="checkbox"
          name="default"
          disabled={!enabled || !parent?.enabled}
          defaultChecked={m?.default ?? !defaultModel}
        />
        设为默认{typeName(kind)}模型
      </label>
      {defaultModel && (
        <small>当前默认模型为 {defaultModel.name}。切换默认模型会保留智能体已选的模型。</small>
      )}
    </FormPanel>
  )
}
