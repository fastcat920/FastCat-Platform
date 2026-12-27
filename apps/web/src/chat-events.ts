import type { API } from './api'

const streams = new WeakMap<API, Map<boolean, Stream>>()
class Stream {
  listeners = new Set<() => void>()
  active = false
  constructor(
    private api: API,
    private admin: boolean,
  ) {}
  private controller?: AbortController
  private retry = 0
  private delay = 500
  private wake = () => {
    for (const fn of this.listeners) fn()
  }
  private connect = async () => {
    if (document.hidden || !this.listeners.size || this.controller) return
    const ctrl = new AbortController()
    this.controller = ctrl
    const watchdog = window.setTimeout(() => ctrl.abort(), 85000)
    try {
      await this.api.chatEvents(this.admin, ctrl.signal, () => {
        if (ctrl.signal.aborted) return
        this.active = true
        this.delay = 500
        this.wake()
      })
    } catch {
      /* Keep polling while offline. */
    } finally {
      clearTimeout(watchdog)
      if (this.controller === ctrl) {
        this.controller = undefined
        if (this.active) {
          this.active = false
          this.wake()
        }
        this.retry = window.setTimeout(this.connect, this.delay)
        this.delay = Math.min(30000, this.delay * 2)
      }
    }
  }
  private stop = () => {
    clearTimeout(this.retry)
    this.controller?.abort()
    this.controller = undefined
    this.active = false
  }
  private visibility = () => (document.hidden ? this.stop() : void this.connect())
  subscribe(fn: () => void) {
    this.listeners.add(fn)
    if (this.listeners.size === 1) {
      document.addEventListener('visibilitychange', this.visibility)
      void this.connect()
    }
    return () => {
      this.listeners.delete(fn)
      if (!this.listeners.size) {
        document.removeEventListener('visibilitychange', this.visibility)
        this.stop()
      }
    }
  }
}
export function streamFor(api: API, admin: boolean) {
  let channels = streams.get(api)
  if (!channels) {
    channels = new Map()
    streams.set(api, channels)
  }
  let stream = channels.get(admin)
  if (!stream) {
    stream = new Stream(api, admin)
    channels.set(admin, stream)
  }
  return stream
}
