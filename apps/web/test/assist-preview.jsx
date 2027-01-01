// Isolated UI fixture. Never create an authenticated API client here.
import React from 'react'
import { createRoot } from 'react-dom/client'
import { AppScope } from '../src/ui'
import { AssistanceButton, AssistanceCenter } from '../src/remote-assistance'
import '../src/style.css'
import '../src/admin.css'
import '../src/workspace.css'

const member = location.search.includes('member')
const policy = {
  revision: 1,
  enabled: true,
  ai: true,
  deep: true,
  repair: true,
  log_days: 7,
  report_days: 30,
  audit_days: 180,
}
const time = (Date.now() / 1000) | 0
const data = {
  incidents: [{ server: '示例线路', issue: 'handshake', affected: 3, latest: time }],
  scopes: ['basic', 'deep', 'repair'],
  now: time,
  devices: [
    { target: '312ade', platform: 'iOS', seen: time },
    { target: 'ef4189', platform: 'Android', seen: time - 60 },
  ],
  tasks: [
    {
      id: 'check',
      source: '智能客服 · 312ade',
      title: '基础诊断 · 已完成',
      title_en: 'Basic check · Completed',
      detail: '业务接口 · 正常\n套餐状态 · 正常',
      created: time,
    },
  ],
  events: [
    {
      request: 'demo',
      scope: 'basic',
      title: '用户 · 基础诊断 · 已授权',
      title_en: 'Member · Basic check · Allowed',
      at: time,
    },
  ],
}
const grant = {
  id: 'grant',
  state: 'pending',
  target: '312ade',
  name: '在线客服',
  title: '深入诊断 · 等待确认',
  title_en: 'Detailed check · Pending',
  explanation: '确认后仅在该设备上检查连接。',
  explanation_en: 'Check the connection on this device.',
  expires: time + 300,
}
if (member) data.grants = [grant]
const api = {
  async request(path, input) {
    if (path === '/v1/admin/assistance') return { ...data, policy: input || policy }
    if (input.action === 'request') {
      if (input.target !== '312ade' || input.scope !== 'deep' || !input.key) throw Error('wrong scope')
      data.grants = [grant]
    } else if (['cancel', 'revoke'].includes(input.action)) {
      if (input.request !== 'grant' || member !== (input.action === 'revoke')) throw Error('wrong action')
      data.grants = []
    } else if (input.action !== 'state') throw Error('unexpected action')
    return structuredClone(data)
  },
}
const t = { id: 'fake', assist_revision: 1, round: 2, member: true, closed: false, mine: true }
createRoot(document.getElementById('root')).render(
  <AppScope.Provider value={{ api, features: {}, notify: (message) => (document.title = message) }}>
    <main style={{ padding: 16 }}>
      {location.search.includes('center') ? <AssistanceCenter /> : <AssistanceButton t={t} member={member} />}
    </main>
  </AppScope.Provider>,
)
