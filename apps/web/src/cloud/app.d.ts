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
  go: (target: 'managed' | 'servers' | 'cloudflare' | 'alerts', id: string) => void,
  selected?: string,
  place?: {
    legacy?: boolean
    filter?: string
    region?: string
    project?: string
    instance?: string
    page?: number
  },
): { beforeLeave: () => boolean | Promise<boolean>; dispose: () => void }
