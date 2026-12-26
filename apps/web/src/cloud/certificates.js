import { escape as e, button, field, select, table, badge, panel } from './ui.js'

import { references } from './record-review.js'

export function nextCertificateNotice(row, now) {
  if (!row.channel_id) return '未配置'
  if (row.error || !row.expires) return '等待检测成功'
  const thresholds = [0, 1, 3, 7, 14, 30]
  let index = thresholds.findIndex((d) => row.expires - now <= d * 86400)
  if (index < 0) index = thresholds.length - 1
  const key = [row.domain, row.channel_id, row.expires, thresholds[index]].join(':')
  if (key === row.last_notice) index--
  if (index < 0) return '本期到期提醒已提交'
  const days = thresholds[index]
  const due = row.expires - days * 86400
  const label = days ? '到期前 ' + days + ' 天' : '到期时'
  return (
    label +
    ' · ' +
    (due <= now ? '下次检测' : new Date(due * 1000).toLocaleString('zh-CN') + ' 后首次检测')
  )
}

export function createCertificates({ api, render, pageHead, modal, toast, go }) {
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
          `<div class="toolbar">${button('关联与提醒', 'ssl.references', { id: row.id }, 'text')}${button('立即检测', 'ssl.check', { id: row.id }, 'text')}${button('编辑', 'ssl.edit', { id: row.id }, 'text')}${button('删除', 'ssl.remove', { id: row.id }, 'text danger')}</div>`,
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
        '<p class="help monitor-explanation">后台每 6 小时检查一次 443 端口证书，到期前 30、14、7、3、1 天及到期时提醒。原有提醒发往选定的 Telegram 渠道。统一告警按通知规则另行处理。</p>'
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
      'ssl.references': async ({ id }) => {
        const item = data.items.find((x) => x.id === Number(id))
        if (!item) return
        const ref = await api('refs', { domains: [item.domain], certificate: item.id })
        const channel = data.channels.find((x) => x.id === item.channel_id)
        if (ref.days == null) throw new Error('证书监控已变化，请刷新后重试')
        const now = Date.now() / 1000
        const next = item.checked_at ? item.checked_at + 6 * 3600 : 0
        modal(
          '关联与提醒',
          item.domain,
          '<section class="resource-summary"><strong>证书检测</strong><p>上次检测　' +
            e(date(item.checked_at)) +
            '</p>' +
            '<p>预计下次检测　' +
            e(next > now ? date(next) : '等待后台检测') +
            '</p>' +
            '<strong>原有 Telegram 提醒</strong><p>渠道　' +
            e(channel?.name || (item.channel_id ? '渠道停用' : '未设置')) +
            '</p>' +
            (channel
              ? '<p>下次提醒　' +
                e(nextCertificateNotice(item, now)) +
                '</p><small>按最近检测的到期时间估算，实际投递以渠道记录为准。</small>'
              : '') +
            (item.notify_error ? '<p class="notice warn">' + e(item.notify_error) + '</p>' : '') +
            '<strong>统一告警</strong><p>剩余 ' +
            e(ref.days) +
            ' 天以内、检测失败或超过 12 小时未更新时触发。</p>' +
            '<small>到期提醒使用同一 Telegram 渠道时会去重。' +
            (ref.incident ? '可在告警详情查看关联通知。' : '当前没有关联告警记录。') +
            '</small></section>' +
            references({ links: ref.links }),
          async () => {
            if (ref.incident) go('alerts', ref.incident)
          },
          ref.incident ? '查看关联告警' : '关闭',
        )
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
