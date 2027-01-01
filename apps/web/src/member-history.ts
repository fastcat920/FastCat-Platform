import { type API, Fault } from './api'
import type { ChatMessage, ChatPage, Thread } from './contracts'

export type DisplayMessage = ChatMessage & { quote?: ChatMessage; ownKey?: string }
export function chatRows(page: ChatPage): DisplayMessage[] {
  return page.messages.map((m) => ({
    ...m,
    quote: page.quotes?.[m.seq],
    ownKey: page.own_keys?.[m.seq],
  }))
}

export function grouped(a?: DisplayMessage, b?: DisplayMessage) {
  return !!(
    a &&
    b &&
    a.source !== 'system' &&
    a.source === b.source &&
    a.actor === b.actor &&
    a.staff === b.staff &&
    a.name === b.name &&
    a.round === b.round &&
    new Date(a.at * 1000).toDateString() === new Date(b.at * 1000).toDateString()
  )
}

const empty: Thread = {
  priority: 0,
  state: '',
  channel: '',
  round: 0,
  id: '',
  member: false,
  label: '',
  owner: '',
  assigned: false,
  mine: false,
  closed: false,
  latest: 0,
  unread: 0,
  seen: 0,
  peer_seen: 0,
  diagnose_until: 0,
  refresh_until: 0,
}
function display(t: Thread): Thread {
  const {
    id,
    round,
    state,
    member,
    owner,
    owner_avatar,
    assigned,
    closed,
    latest,
    unread,
    seen,
    peer_seen,
  } = t
  return {
    ...empty,
    id,
    round,
    state,
    member,
    owner,
    owner_avatar,
    assigned,
    closed,
    latest,
    unread,
    seen,
    peer_seen,
  }
}
function visibleMessage(m: ChatMessage): ChatMessage {
  const { seq, round, source, staff, name, text, at, file } = m
  return { seq, round, source, staff, name, text, at, file }
}
function storeRow(m: DisplayMessage): DisplayMessage {
  return { ...visibleMessage(m), quote: m.quote && visibleMessage(m.quote) }
}
type MemberDraft = { text: string; serial: string; quote?: ChatMessage }
const recent = 50,
  limit = 200
// The web client keeps display data in the active tab only. No localStorage,
// credentials, selected files, permission windows or pending mutations.
let scopeID = 0
export function lostConversation(e: unknown) {
  return e instanceof Fault && ['unauthorized', 'not_found', 'forbidden', 'disabled'].includes(e.code)
}
class MemberHistory {
  readonly viewID = ++scopeID
  private pendingSync = false
  private thread = empty
  private messages: DisplayMessage[] = []
  private more = false
  private version = 0
  private opening?: Promise<string>
  private warming = false
  active = 0
  draft?: MemberDraft
  readonly images = new Map<string, string>()
  constructor(
    private api: API,
    private scope: object,
  ) {}
  get valid() {
    return this.api.chatScope === this.scope
  }
  private setThread(t: Thread) {
    if (t.id !== this.thread.id) {
      this.pendingSync = false
      this.messages = []
      this.images.clear()
      this.more = false
    }
    if (this.thread.id && (t.id !== this.thread.id || t.round !== this.thread.round))
      this.draft = undefined
    this.thread = display(t)
    this.version++
  }
  reset() {
    this.setThread(empty)
    this.draft = undefined
  }
  preview() {
    return {
      thread: this.thread,
      messages: this.messages.slice(-recent),
      more: this.more || this.messages.length > recent,
    }
  }
  before(seq: number) {
    const end = this.messages.findIndex((m) => m.seq === seq)
    if (end <= 0) return
    const start = Math.max(0, end - recent)
    return { rows: this.messages.slice(start, end), more: start > 0 || this.more }
  }
  prepend(before: number, rows: DisplayMessage[], more: boolean) {
    if (!this.valid || this.messages[0]?.seq !== before || !rows.length) return
    const next = rows.map(storeRow).concat(this.messages)
    this.more = more || next.length > limit
    this.messages = next.slice(-limit)
  }
  update(t: Thread, rows: DisplayMessage[], more: boolean) {
    if (!this.valid || !t.id) return
    this.setThread(t)
    const index = this.messages.findIndex((m) => m.seq === rows[0]?.seq)
    const earlier = index > 0 ? this.messages.slice(0, index) : []
    const combined = earlier.concat(rows.slice(-limit).map(storeRow))
    this.more = (index > 0 ? this.more : more) || earlier.length + rows.length > limit
    this.messages = combined.slice(-limit)
    this.pendingSync = false
  }
  async open(guest: boolean): Promise<string> {
    if (!this.valid) throw new Fault('unauthorized')
    if (this.thread.id) return this.thread.id
    if (!this.opening)
      this.opening = (async () => {
        if (guest) await this.api.visitor()
        if (!this.valid) throw new Fault('unauthorized')
        const thread = await this.api.request<Thread>('/v1/support/open', {})
        if (!this.valid) throw new Fault('unauthorized')
        this.setThread(thread)
        return thread.id
      })().finally(() => {
        this.opening = undefined
      })
    return this.opening
  }

  // Preload updates to an existing member conversation only. The status
  // endpoint alone never opens a conversation or marks messages as read.
  async status() {
    const at = this.version
    let thread: Thread
    try {
      thread = await this.api.request<Thread>('/v1/support/status')
    } catch (e) {
      if (this.valid && !this.active && !this.opening && at === this.version && lostConversation(e))
        this.reset()
      throw e
    }
    if (!this.valid || this.active || this.opening || at !== this.version) return thread
    const previous = this.thread
    this.setThread(thread)
    const last = this.messages.at(-1)
    if (!thread.id || !thread.latest) return thread
    // Two replies can arrive in the same second. Keep the unread change
    // pending until a successful fetch, even if the next status is identical.
    this.pendingSync ||=
      !last ||
      thread.latest > last.at ||
      previous.unread < thread.unread ||
      previous.round !== thread.round
    if (this.pendingSync && !this.warming) void this.preload(thread.id, last?.seq || 0)
    return thread
  }
  private async preload(id: string, after: number) {
    this.warming = true
    const version = this.version
    const current = () => this.valid && !this.active && version === this.version
    try {
      let page = await this.api.request<ChatPage>('/v1/support/messages', { thread: id, after })
      if (!current() || page.thread.id !== id) return
      if (after && page.more) {
        // A long absence should not cause a full history replay.
        page = await this.api.request<ChatPage>('/v1/support/messages', { thread: id })
        if (!current() || page.thread.id !== id) return
        after = 0
      }
      const next = chatRows(page).filter((m) => m.seq > after)
      this.update(page.thread, after ? this.messages.concat(next) : next, after ? this.more : page.more)
    } catch (e) {
      if (current() && lostConversation(e)) this.reset()
    } finally {
      this.warming = false
    }
  }
}

const local = new WeakMap<object, MemberHistory>()
export function memberHistory(api: API) {
  let v = local.get(api.chatScope)
  if (!v) {
    v = new MemberHistory(api, api.chatScope)
    local.set(api.chatScope, v)
  }
  return v
}
