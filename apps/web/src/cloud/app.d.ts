export type CloudRoute =
  | 'accounts'
  | 'servers'
  | 'storage'
  | 'dns'
  | 'gtm'
  | 'cloudflare'
  | 'certificates'
  | 'configs'
export function mountCloud(
  scope: HTMLElement,
  route: CloudRoute,
  request: (action: string, data: unknown) => Promise<unknown>,
  go: (target: 'servers' | 'cloudflare', id: string) => void,
  selected?: string,
): { beforeLeave: () => boolean | Promise<boolean>; dispose: () => void }
