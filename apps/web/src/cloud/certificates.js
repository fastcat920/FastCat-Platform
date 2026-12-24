import { escape as e, button, field, select, table, badge, panel } from './ui.js'

export function createCertificates({ api, render, pageHead, modal, toast }) {
  let data,
    error = '',
    loading = false,
    generation = 0
  async function load() {
    if (loading) return
    const request = generation
    loading = true
    try {
      const result = await api('ssl.list')
      if (request === generation) {
        data = result
        error = ''
      }
    } catch (failure) {
      if (request === generation) error = failure.message
    } finally {
      if (request === generation) {
        loading = false
        render()
      }
    }
  }
  const date = (value) => (value ? new Date(value * 1000).toLocaleString() : '—')
  function edit(row) {
    const channels = [
      { value: 0, label: '不提醒' },
      ...data.channels.map((channel) => ({ value: channel.id, label: channel.name })),
    ]
    if (row?.channel_id && !channels.some((channel) => channel.value === row.channel_id)) {
      channels.push({ value: row.channel_id, label: '当前渠道（已停用）' })
    }
    modal(
      row ? '编辑 SSL 监控' : '添加 SSL 监控',
      row
        ? '修改目标后可点击「立即检测」读取新证书。'
        : '保存后立即检查目标的 443 端口。IP 直连读取服务器默认证书。',
      field(
        'domain',
        '公网域名或 IP',
        row?.domain ?? '',
        'text',
        'required maxlength="253" placeholder="输入域名、IPv4 或 IPv6"',
      ) + select('channel_id', 'Telegram 提醒', channels, row?.channel_id ?? 0),
      async (form) => {
        const result = await api(row ? 'ssl.edit' : 'ssl.add', {
          ...Object.fromEntries(form),
          ...(row ? { id: row.id } : {}),
        })
        toast(row ? '已保存监控' : result.error || '已添加监控并完成检测', !row && !!result.error)
        await load()
      },
      row ? '保存' : '添加并检测',
    )
  }
  return {
    reset() {
      ++generation
      data = null
      error = ''
      loading = false
    },
    view() {
      if (!data && !loading && !error) queueMicrotask(load)
      const header = pageHead(
        button('提醒渠道', 'channel.list') +
          button('刷新', 'ssl.refresh') +
          (data ? button('添加监控', 'ssl.add', {}, 'primary', 'plus') : ''),
      )
      const warning = error ? `<div class="notice warn" role="alert">${e(error)}</div>` : ''
      if (!data) return header + (warning || '<p role="status">正在加载证书监控…</p>')
      const rows = data.items.map((row) => {
        const days = Math.ceil((row.expires - Date.now() / 1000) / 86400)
        const status = row.error
          ? badge('检测失败', 'bad')
          : !row.expires
            ? badge('待检测')
            : row.expires * 1000 <= Date.now()
              ? badge('已过期', 'bad')
              : days <= 30
                ? badge('即将到期', 'warn')
                : badge('有效期充足', 'good')
        return [
          e(row.domain),
          status + (row.error ? `<small class="help">${e(row.error)}</small>` : ''),
          e(row.expires ? Math.max(0, days) + ' 天' : '—'),
          e(date(row.expires)),
          e(row.issuer || '—'),
          e(date(row.checked_at)) +
            (row.error && row.last_success
              ? `<small class="help">上次成功 ${e(date(row.last_success))}</small>`
              : ''),
          e(
            data.channels.find((channel) => channel.id === row.channel_id)?.name ||
              (row.channel_id ? '渠道停用' : '不提醒'),
          ) + (row.notify_error ? `<small class="help">${e(row.notify_error)}</small>` : ''),
          `<div class="toolbar">${button('立即检测', 'ssl.check', { id: row.id }, 'text')}${button('编辑', 'ssl.edit', { id: row.id }, 'text')}${button('删除', 'ssl.remove', { id: row.id }, 'text danger')}</div>`,
        ]
      })
      return (
        header +
        warning +
        panel(
          '监控列表',
          table(
            [
              '域名 / IP',
              '检测状态',
              '剩余时间',
              '到期时间',
              '签发机构',
              '上次检测',
              'Telegram',
              '操作',
            ],
            rows,
          ),
        ) +
        '<p class="help monitor-explanation">后台每 6 小时检查一次 443 端口证书，到期前 30、14、7、3、1 天及到期时提醒。仅发送到已选的 Telegram 渠道。</p>'
      )
    },
    load,
    actions: {
      'ssl.refresh': load,
      'ssl.add': () => edit(),
      'ssl.edit': ({ id }) => {
        const row = data.items.find((item) => item.id === Number(id))
        if (row) edit(row)
      },
      'ssl.check': async ({ id }) => {
        const result = await api('ssl.check', { id })
        toast(result.error || '检测完成', !!result.error)
        await load()
      },
      'ssl.remove': ({ id }) => {
        const row = data.items.find((item) => item.id === Number(id))
        if (!row) return
        modal(
          '删除 SSL 监控',
          `停止检测 ${row.domain} 并停止新的到期提醒。`,
          '',
          async () => {
            await api('ssl.remove', { id })
            await load()
          },
          '确认删除',
          true,
        )
      },
    },
  }
}
