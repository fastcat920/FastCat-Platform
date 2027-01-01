// A signed-in app can be online with no VPN. A stale Agent report
// affects the connection indicator only.
export const deviceStates: Record<string, string> = {
  online: '在线',
  offline: '离线',
  removed: '已移除',
}

export const vpnStates: Record<string, string> = {
  online: 'VPN 已连接',
  offline: 'VPN 未连接',
  unknown: 'VPN 状态未知',
}
