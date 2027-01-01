import { titles } from './workspace'

// Keep raw audit actions untouched for exact matches, exports and historical records.
const exact: Record<string, string> = {
  'self-check': '提交自检结果',
  'desk.dispatch': '自动分配会话',
  'allow diagnose': '授权客服诊断',
  'revoke diagnose': '撤回客服诊断授权',
  'allow refresh': '允许刷新节点',
  'revoke refresh': '撤回节点刷新授权',
  'refresh applied': '已应用节点刷新',
  'POST /v1/admin/session': '登录后台',
  'POST /v1/admin/logout': '退出后台',
  'POST /v1/admin/settings': '保存接入地址',
  'POST /v1/admin/workbench': '查询工作概览',
  'POST /v1/admin/ledger': '查询钱包流水',
  'POST /v1/admin/notifications/history': '查询发送记录',
  'POST /v1/admin/notifications/rule': '更新通知规则',
  'POST /v1/admin/notifications/templates': '保存消息模板',
  'POST /v1/admin/support/queue': '查询会话队列',
  'POST /v1/admin/support/messages': '读取会话消息',
  'POST /v1/admin/support/heartbeat': '坐席状态上报',
  'POST /v1/admin/members/batch': '批量管理用户',
  'POST /v1/admin/members/{id}/delete': '删除用户',
  'POST /v1/admin/content': '保存内容',
  'POST /v1/admin/plans/switch': '切换套餐状态',
  'POST /v1/admin/registration': '保存注册设置',
  'POST /v1/admin/client-features': '保存客户端功能',
}
const areas: Record<string, string> = {
  ...titles,
  'system-jobs': titles.systemJobs,
  'cloud-desk': '云资源',
  'cloud-hosts': titles.cloudHosts,
  'coupon-templates': '优惠券模板',
  'access-groups': '权限组',
  'gift-batches': '礼品卡批次',
  'client-features': '客户端功能',
  'client-routing': '客户端分流',
  'line-groups': '节点分组',
  'referral-policy': '返佣规则',
  'referral-rewards': '返佣明细',
  'referral-overview': '返佣概览',
  'invitation-links': '邀请关系',
  'front-pools': '入口组',
  content: '文档',
  announcements: '公告',
  support: '在线客服',
  staff: '员工',
  machines: '服务器',
  products: '套餐',
  catalog: '套餐目录',
  maintenance: '服务器维护',
  releases: '版本与配置',
  routes: '节点',
  enrollments: '服务器接入',
  registration: '注册设置',
  notifications: '通知中心',
  discovery: '接口地址',
  promotions: '优惠活动',
  campaigns: '营销推广',
  accounts: '账号',
  promoters: '推广员',
  proxies: '出站代理',
  network: '网络概览',
  refunds: '退款',
  inbox: '后台收件箱',
}
const operation: Record<string, string> = {
  search: '查询',
  history: '查看历史',
  list: '查询列表',
  preview: '预览',
  remove: '移除',
  update: '更新',
  change: '变更',
  apply: '应用',
  save: '保存',
  edit: '编辑',
  export: '导出',
  confirm: '确认变更',
  archive: '归档',
  publish: '发布',
  simulate: '模拟',
  trial: '试算',
  claim: '接单',
  transfer: '转交',
  handback: '交回 AI',
  release: '退回',
  diagnose: '诊断',
  close: '关闭',
  test: '发送测试',
  import: '导入',
  send: '发送',
  cancel: '取消',
  read: '标为已读',
  disable: '停用',
  enable: '启用',
  revoke: '撤回',
  retry: '重试',
  issue: '发放',
  assign: '分配',
  switch: '切换状态',
  sort: '排序',
  rights: '查询权益',
  impact: '检查影响',
  check: '检查',
}
export function auditLabel(action: string) {
  if (Object.hasOwn(exact, action)) return exact[action]
  const route = /^(GET|POST|PUT|DELETE|PATCH) \/v1\/admin\/(.+)$/.exec(action)
  if (!route) return action
  const parts = route[2].split('/')
  const name = Object.hasOwn(areas, parts[0]) ? areas[parts[0]] : '后台请求'
  const op = parts.at(-1)!
  const verb =
    route[1] === 'GET'
      ? '查看'
      : route[1] === 'DELETE'
        ? '删除'
        : Object.hasOwn(operation, op)
          ? operation[op]
          : '提交请求'
  return name + ' · ' + verb
}
