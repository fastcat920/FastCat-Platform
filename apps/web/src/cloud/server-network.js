import { escape as e, field, select, button } from './ui.js'

export const usableSubnet = (s) =>
  s.available !== false && (s.free_ips == null || Number(s.free_ips) > 0)
export function preferredZone(zones, catalog, original = '') {
  return (
    original ||
    zones.find((z) => catalog?.subnets.some((s) => s.zone === z.value && usableSubnet(s)))?.value ||
    zones[0]?.value ||
    ''
  )
}
export function networkOptions(catalog, zone, vpc = '') {
  const subnets = (catalog?.subnets || []).filter((s) => s.zone === zone && usableSubnet(s))
  const vpcs = (catalog?.vpcs || []).filter((v) => v.available !== false)
  const selectedVpc = vpcs.some((v) => v.value === vpc)
    ? vpc
    : vpcs.find((v) => subnets.some((s) => s.vpc === v.value))?.value || vpcs[0]?.value || ''
  return { vpcs, vpc: selectedVpc, subnets: subnets.filter((s) => s.vpc === selectedVpc) }
}
export function networkFields(provider) {
  const subnetLabel = provider === 'aliyun' ? '交换机' : '子网'
  return `<div class="span-2 server-network"><p id="network-status" class="help" role="status" aria-live="polite"></p>${button('刷新网络', 'server.network.refresh', {}, 'text')}<details id="network-create"><summary>创建 VPC / ${subnetLabel}</summary><p class="help">只创建私网，不创建公网 IP、NAT 或额外路由。资源名称会附加操作标识，方便找回及避免重复创建。</p><div id="network-pending"></div><div id="network-create-fields" class="form-grid">${select(
    'network_mode',
    '创建方式',
    [
      { value: 'existing', label: '使用已有 VPC' },
      { value: 'new', label: '新建 VPC 和' + subnetLabel },
    ],
    'existing',
  )}${select('network_vpc_id', '已有 VPC', [], '')}${field('network_vpc_name', '新 VPC 名称', 'server-vpc', 'text', 'maxlength="40"')}${field('network_vpc_cidr', '新 VPC 网段', '10.0.0.0/16')}${field('network_subnet_name', subnetLabel + '名称', 'server-subnet', 'text', 'maxlength="40"')}${field('network_subnet_cidr', subnetLabel + '网段', '', 'text', 'placeholder="例如 10.0.0.0/24"')}</div><p id="network-existing" class="help network-existing"></p><div id="network-preview" class="notice"></div><p id="network-job-status" class="help" role="status" aria-live="polite"></p><div class="toolbar"><button type="button" class="button" data-network="create">确认创建并选中</button><button type="button" class="button text" data-network="reset" hidden>新建其他网络</button></div></details></div>`
}

export function attachServerNetwork({
  form,
  provider,
  accountId,
  region,
  zones,
  initial,
  initialError = '',
  original = null,
  groups,
  subnets,
  api,
  onZone,
  onInvalidate,
}) {
  let catalog = initial,
    error = initialError,
    busy = false,
    zoneLoading = false,
    refreshing = false,
    refreshVersion = 0,
    active = null
  let draftToken = crypto.randomUUID()
  const f = (name) => form.elements[name]
  const setOptions = (control, values, preferred = '', empty = '没有可用选项') => {
    control.replaceChildren(
      ...(values.length ? values : [{ value: '', label: empty }]).map(
        (v) => new Option(v.label, v.value),
      ),
    )
    const wanted = control.dataset.originalMissing || preferred
    control.value = values.some((v) => v.value === wanted)
      ? wanted
      : control.dataset.originalMissing
        ? ''
        : values[0]?.value || ''
    if (control.value && control.value === control.dataset.originalMissing)
      delete control.dataset.originalMissing
    if (control.dataset.originalMissing && !control.value)
      control.prepend(new Option('原网络不可用，请重新选择', '', true, true))
  }
  const invalidate = () => {
    onInvalidate()
  }
  function updateZones() {
    const previous = f('zone').value
    setOptions(
      f('zone'),
      zones.map((z) => ({
        ...z,
        label: `${z.label}（${catalog && !error ? catalog.subnets.filter((s) => s.zone === z.value && usableSubnet(s)).length + ' 个' + (provider === 'aliyun' ? '交换机' : '子网') : '数量未知'}）`,
      })),
      previous,
    )
  }
  function updateGroups(preferred = f('group').value) {
    const available = groups.filter((g) => provider !== 'aliyun' || g.vpc === f('vpc').value)
    setOptions(f('group'), available, preferred, '当前 VPC 没有安全组，请创建或刷新')
  }
  function render(preferred = {}) {
    if (!form.isConnected) return
    const options = networkOptions(catalog, f('zone').value, preferred.vpc ?? f('vpc').value)
    setOptions(f('vpc'), options.vpcs, options.vpc, '当前地域没有可用 VPC')
    const matching = (catalog?.subnets || []).filter(
      (s) => s.zone === f('zone').value && s.vpc === f('vpc').value && usableSubnet(s),
    )
    setOptions(f('subnet'), matching, preferred.subnet ?? f('subnet').value, '当前可用区没有可用子网')
    updateGroups(preferred.group)
    const status = form.querySelector('#network-status')
    status.textContent = error
      ? `网络读取失败：${error}。请刷新网络，不能将查询失败当作无资源。`
      : !matching.length
        ? '当前可用区 / VPC 没有可用子网，请切换选择或创建网络。'
        : '网络已就绪，可继续填写服务器配置。'
    status.classList.toggle('warn', !!error || !matching.length)
    const ready =
      !error &&
      !busy &&
      !zoneLoading &&
      !refreshing &&
      !!f('subnet').value &&
      !!f('vpc').value &&
      !!f('group').value &&
      !!f('type').value
    form.querySelector('button[type="submit"]').disabled = !ready
    f('zone').disabled = busy
    f('vpc').disabled = busy
    f('subnet').disabled = busy
  }
  function pending() {
    const items = catalog?.jobs || []
    form.querySelector('#network-pending').innerHTML = items.length
      ? `<p class="help">以下操作尚未完成，可继续原操作，避免重复创建：</p>${items.map((j) => `<button type="button" class="button text" data-network="resume" data-token="${e(j.token)}">继续 ${e(j.subnet_name)}</button>`).join('')}`
      : ''
  }
  function creationFields() {
    const mode = f('network_mode').value
    const newVpc = mode === 'new'
    for (const name of ['network_vpc_name', 'network_vpc_cidr'])
      f(name).closest('.field').hidden = !newVpc
    f('network_vpc_id').closest('.field').hidden = newVpc
    for (const control of form.querySelectorAll(
      '#network-create-fields input,#network-create-fields select',
    ))
      control.disabled = !!active || busy || refreshing
    const parent = newVpc
      ? f('network_vpc_cidr').value
      : catalog?.vpcs.find((v) => v.value === f('network_vpc_id').value)?.cidr || '未选择'
    const existing = (catalog?.subnets || []).filter((s) => s.vpc === f('network_vpc_id').value)
    form.querySelector('#network-existing').textContent = newVpc
      ? ''
      : `VPC 网段：${parent}；已用子网：${existing.map((s) => s.cidr).join('、') || '无'}。子网必须在 VPC 内且不与已有子网重叠。`
    const suffix = '-' + draftToken.replaceAll('-', '').slice(0, 10)
    const zone = zones.find((z) => z.value === f('zone').value)?.label || f('zone').value
    form.querySelector('#network-preview').textContent =
      `地域：${region}；可用区：${zone}；VPC：${newVpc ? f('network_vpc_name').value + suffix : catalog?.vpcs.find((v) => v.value === f('network_vpc_id').value)?.name || f('network_vpc_id').value}（${parent}）；子网：${f('network_subnet_name').value + suffix}（${f('network_subnet_cidr').value || '请填写网段'}）。`
    form.querySelector('[data-network="create"]').disabled = busy || refreshing || !!error
    form.querySelector('[data-network="create"]').textContent = busy
      ? '正在创建 / 查询结果…'
      : active
        ? '继续原操作'
        : '确认创建并选中'
    form.querySelector('[data-network="reset"]').hidden = !active
  }
  function creationVpcChoices() {
    setOptions(
      f('network_vpc_id'),
      (catalog?.vpcs || []).filter((v) => v.available !== false),
      f('network_vpc_id').value,
    )
    if (!catalog?.vpcs.some((v) => v.available !== false)) {
      f('network_mode').value = 'new'
      if (!f('network_subnet_cidr').value) f('network_subnet_cidr').value = '10.0.0.0/24'
    }
    creationFields()
    pending()
  }
  async function refresh(preferred = {}) {
    const revision = ++refreshVersion
    refreshing = true
    render()
    creationFields()
    try {
      const results = await Promise.allSettled([
        api('network.catalog', { account_id: accountId, region }),
        api('server.options', { account_id: accountId, region, section: 'groups' }),
      ])
      if (!form.isConnected || revision !== refreshVersion) return
      const [networkResult, groupResult] = results
      if (networkResult.status === 'rejected') throw networkResult.reason
      if (groupResult.status === 'rejected') throw groupResult.reason
      catalog = networkResult.value
      error = ''
      subnets.splice(0, subnets.length, ...catalog.subnets)
      groups.splice(0, groups.length, ...groupResult.value)
      updateZones()
      creationVpcChoices()
      render(preferred)
      invalidate()
    } catch (failure) {
      if (revision === refreshVersion && form.isConnected) {
        error = failure.message
        render()
      }
    } finally {
      if (revision === refreshVersion && form.isConnected) {
        refreshing = false
        render(preferred)
        creationFields()
      }
    }
  }
  function input() {
    return {
      mode: f('network_mode').value,
      zone: f('zone').value,
      vpc_id: f('network_mode').value === 'existing' ? f('network_vpc_id').value : '',
      vpc_name: f('network_mode').value === 'new' ? f('network_vpc_name').value.trim() : '',
      vpc_cidr: f('network_mode').value === 'new' ? f('network_vpc_cidr').value.trim() : '',
      subnet_name: f('network_subnet_name').value.trim(),
      subnet_cidr: f('network_subnet_cidr').value.trim(),
    }
  }
  async function create() {
    if (busy || refreshing) return
    if (error) throw new Error('请先刷新网络并排除查询错误')
    if (!active) {
      const request = input()
      if (
        !request.zone ||
        !request.subnet_name ||
        !request.subnet_cidr ||
        (request.mode === 'existing' ? !request.vpc_id : !request.vpc_name || !request.vpc_cidr)
      )
        throw new Error('请填写完整的可用区、名称和网段')
      active = { token: draftToken, input: request }
    }
    if (f('zone').value !== active.input.zone) throw new Error('请先切换至该操作的原可用区再继续')
    busy = true
    render()
    creationFields()
    const status = form.querySelector('#network-job-status')
    try {
      for (let poll = 0; poll < 25 && form.isConnected; poll++) {
        const result = await api('network.create', {
          account_id: accountId,
          region,
          ...active.input,
          token: active.token,
        })
        if (!form.isConnected) return
        active.receipt = result
        status.textContent =
          [
            result.error,
            result.vpc_id ? `VPC：${result.vpc_name}（${result.vpc_id}），已保留` : '',
            result.subnet_id ? `子网：${result.subnet_name}（${result.subnet_id}）` : '',
          ]
            .filter(Boolean)
            .join('；') || '正在等待云端创建结果…'
        invalidate()
        if (result.phase === 'done') {
          const target = { vpc: result.vpc_id, subnet: result.subnet_id }
          active = null
          draftToken = crypto.randomUUID()
          busy = false
          await refresh(target)
          if (!error) {
            status.textContent = '网络创建成功并已选中，请继续选择安全组、填写服务器配置。'
            form.querySelector('#network-create').open = false
          }
          return
        }
        if (result.error && !['wait_vpc', 'wait_subnet'].includes(result.phase)) return
        await new Promise((resolve) => setTimeout(resolve, 2000))
      }
      if (form.isConnected)
        status.textContent += '；本次等待已结束，稍后点击继续可查询同一操作，不会重建已确认资源。'
    } finally {
      busy = false
      if (form.isConnected) {
        render()
        creationFields()
      }
    }
  }
  form.querySelector('.server-network').addEventListener('input', () => creationFields())
  form.querySelector('.server-network').addEventListener('change', () => {
    if (!active && f('network_mode').value === 'new' && !f('network_subnet_cidr').value)
      f('network_subnet_cidr').value = '10.0.0.0/24'
    creationFields()
  })
  form.querySelector('.server-network').addEventListener('click', async (event) => {
    const target = event.target.closest('[data-network]')
    if (!target) return
    try {
      if (target.dataset.network === 'reset') {
        if (busy) return
        const createdVpc = active?.receipt?.vpc_id
        active = null
        draftToken = crypto.randomUUID()
        if (createdVpc) {
          await refresh()
          f('network_mode').value = 'existing'
          f('network_vpc_id').value = createdVpc
        }
        form.querySelector('#network-job-status').textContent =
          '可创建其他网络，原操作及已创建的资源均保留。若 VPC 未就绪，请先刷新网络。'
        creationFields()
        return
      }
      if (target.dataset.network === 'resume') {
        if (busy) return
        const job = catalog.jobs.find((j) => j.token === target.dataset.token)
        if (f('zone').value !== job.input.zone)
          throw new Error('请先切换到该操作的可用区：' + job.input.zone)
        active = { token: job.token, input: job.input }
        draftToken = job.token
        for (const [name, value] of Object.entries(job.input))
          if (f('network_' + name)) f('network_' + name).value = value
        creationFields()
      }
      await create()
    } catch (failure) {
      if (form.isConnected)
        form.querySelector('#network-job-status').textContent =
          failure.message + '。已提交的操作会保留，请刷新网络后继续核对。'
    }
  })
  f('vpc').addEventListener('change', () => {
    delete f('vpc').dataset.originalMissing
    delete f('subnet').dataset.originalMissing
    delete f('group').dataset.originalMissing
    render()
    invalidate()
    creationFields()
  })
  f('subnet').addEventListener('change', () => {
    delete f('subnet').dataset.originalMissing
    render()
    invalidate()
  })
  f('group').addEventListener('change', () => {
    delete f('group').dataset.originalMissing
    render()
  })
  f('type').addEventListener('change', () => render())
  f('zone').addEventListener('change', async () => {
    const selected = f('zone').value
    delete f('zone').dataset.originalMissing
    for (const name of ['vpc', 'subnet', 'group']) delete f(name).dataset.originalMissing
    zoneLoading = true
    render()
    invalidate()
    creationFields()
    try {
      await onZone(selected)
    } catch (failure) {
      if (form.isConnected) form.querySelector('.dialog-error').textContent = failure.message
    } finally {
      if (form.isConnected && f('zone').value === selected) {
        zoneLoading = false
        render()
      }
    }
  })
  if (original) {
    if (!zones.some((z) => z.value === original.zone)) f('zone').dataset.originalMissing = original.zone
    if (!catalog?.vpcs.some((v) => v.value === original.vpc && v.available !== false))
      f('vpc').dataset.originalMissing = original.vpc
    if (
      !catalog?.subnets.some(
        (s) => s.value === original.subnet && s.zone === original.zone && usableSubnet(s),
      )
    )
      f('subnet').dataset.originalMissing = original.subnet
    if (
      !groups.some(
        (g) => g.value === original.group && (provider !== 'aliyun' || g.vpc === original.vpc),
      )
    )
      f('group').dataset.originalMissing = original.group
  }
  updateZones()
  creationVpcChoices()
  render(
    original
      ? { vpc: original.vpc, subnet: original.subnet, group: original.group }
      : { vpc: networkOptions(catalog, f('zone').value).vpc },
  )
  return {
    refresh,
    assertReady() {
      if (busy || zoneLoading || refreshing || error || !f('subnet').value || !f('vpc').value)
        throw new Error(error || '请选择可用子网，或先创建并刷新网络')
    },
    select(preferred) {
      render(preferred)
    },
    groupAdded(group) {
      delete f('group').dataset.originalMissing
      if (!groups.some((g) => g.value === group.value)) groups.push(group)
      render({ group: group.value })
    },
  }
}
