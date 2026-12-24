import { escape as e, button, field, check, table, badge, date } from './ui.js'

// The certificate shortcut shares the channels managed under 消息通知 → TG Bot.
// Only certificate and channel test deliveries are returned here.
export function channels({ api, modal, toast, certificates }) {
  let rows = []
  async function list() {
    const data = await api('notify.list')
    rows = data.channels
    const channelRows = rows.map((c) => [
      e(c.name),
      e(c.chat_id),
      badge(c.enabled ? '已启用' : '已停用', c.enabled ? 'good' : ''),
      '<div class="toolbar">' +
        button('编辑', 'channel.edit', { id: c.id }, 'text') +
        button('验证', 'channel.verify', { id: c.id }, 'text') +
        button('发送测试', 'channel.test', { id: c.id }, 'text') +
        button('删除', 'channel.delete', { id: c.id }, 'text danger') +
        '</div>',
    ])
    const jobs = data.deliveries.map((j) => [
      e(date(j.created_at)),
      e(j.channel_name),
      e(j.message),
      badge(
        {
          failed: '失败',
          sent: '成功',
          pending: '待发送',
          sending: '发送中',
          retry: '等待重试',
          cancelled: '已取消',
        }[j.status] || j.status,
        j.status === 'sent' ? 'good' : '',
      ) + (j.error ? '<p class="help">' + e(j.error) + '</p>' : ''),
      j.status === 'failed' ? button('重试', 'channel.retry', { id: j.id }, 'text') : '—',
    ])
    modal(
      '证书提醒渠道',
      '到期提醒通过 Telegram 发送。可在每个监控目标中选择提醒渠道。',
      button('添加渠道', 'channel.edit', {}, 'primary', 'plus') +
        table(['名称', 'Chat ID', '状态', '操作'], channelRows, '还没有提醒渠道') +
        '<h3 data-spacing="top">投递记录</h3>' +
        table(['时间', '渠道', '内容', '结果', '操作'], jobs, '暂无投递记录'),
      async () => {},
      '完成',
    )
  }
  function edit({ id }) {
    const c = rows.find((item) => item.id === Number(id))
    modal(
      c ? '编辑提醒渠道' : '添加提醒渠道',
      '填写 Telegram 机器人的接收信息。编辑时留空可保留现有 Token。',
      field('name', '渠道名称', c?.name, 'text', 'required maxlength="80"') +
        field('chat_id', 'Chat ID', c?.chat_id, 'text', 'required') +
        field('thread_id', '话题 ID（可选）', c?.thread_id ?? '', 'number', 'min="1"') +
        field(
          'token',
          'Bot Token',
          '',
          'password',
          'autocomplete="new-password" ' + (c ? '' : 'required'),
        ) +
        check('enabled', '启用渠道', c?.enabled ?? true) +
        button('返回渠道列表', 'channel.list', {}, 'text'),
      async (form) => {
        await api('notify.channel.save', {
          ...Object.fromEntries(form),
          id: c?.id || 0,
          enabled: form.has('enabled'),
        })
        await certificates.load()
        await list()
      },
    )
  }
  function submit(title, desc, action, id) {
    modal(
      title,
      desc,
      '',
      async () => {
        const job = await api(action, { id, confirmed: true })
        if (job?.error) throw new Error(job.error)
        await certificates.load()
        await list()
      },
      '确认',
      action === 'notify.channel.delete',
    )
  }
  return {
    'channel.list': list,
    'channel.edit': edit,
    'channel.delete': ({ id }) =>
      submit('删除提醒渠道', '删除后不再投递到此渠道。', 'notify.channel.delete', id),
    'channel.test': ({ id }) =>
      submit('发送测试通知', '将发送一条消息到所选的 Telegram 渠道。', 'notify.test', id),
    'channel.retry': ({ id }) => submit('重新发送', '将重新投递这条失败的消息。', 'notify.retry', id),
    'channel.verify': async ({ id }) => {
      const info = await api('notify.verify', { id })
      toast('验证通过 · @' + info.username)
    },
  }
}
