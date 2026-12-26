// A tab retains only ciphertext. IndexedDB holds non-exportable keys, never
// a password, bearer token, staff profile, or guest conversation. Keep the
// record format stable across frontend builds and scope it to one surface.
type Keys = {
  identity: CryptoKeyPair
  seal: CryptoKey
  expires: number
}
type Ticket = { id: string; iv: string; body: string }
const store = 'keys'
const encode = new TextEncoder()
const pack = (bytes: Uint8Array) => btoa(String.fromCharCode(...bytes))
const unpack = (s: string) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0))

async function withKeys<T>(work: (records: IDBObjectStore) => IDBRequest<T>): Promise<T> {
  const db = await new Promise<IDBDatabase>((resolve, reject) => {
    const open = indexedDB.open('fastcat-web-auth', 1)
    open.onupgradeneeded = () => {
      open.result.createObjectStore(store).createIndex('expires', 'expires')
    }
    open.onerror = open.onblocked = () => reject(new Error('session store unavailable'))
    open.onsuccess = () => resolve(open.result)
  })
  try {
    return await new Promise<T>((resolve, reject) => {
      const tx = db.transaction(store, 'readwrite')
      tx.onabort = () => reject(tx.error)
      const keys = tx.objectStore(store)
      // Closed tabs no longer hold the sealed token. Discard their orphaned
      // keys on the next use after the original server deadline.
      const expired = keys.index('expires').getAllKeys(IDBKeyRange.upperBound(Date.now()))
      expired.onsuccess = () => expired.result.forEach((key) => keys.delete(key))
      const request = work(keys)
      tx.oncomplete = () => resolve(request.result)
    })
  } finally {
    db.close()
  }
}

function drop(id: string) {
  void withKeys((db) => db.delete(id)).catch(() => {})
}

export class TabSession {
  private readonly name: string
  id = ''
  private seal?: CryptoKey
  constructor(consoleMode: boolean) {
    this.name = consoleMode ? 'fcp.staff.v1' : 'fcp.member.v1'
  }
  // Keep only navigation labels. An old history entry cannot choose a page
  // for a new sign-in, and the UI still filters the menu by the current role.
  section(key: 'menu' | 'servers'): string | undefined {
    const nav = history.state?.fastcat
    return this.id && nav?.id === this.id ? nav[key] : undefined
  }
  remember(key: 'menu' | 'servers', value: string) {
    if (!this.id || this.section(key) === value) return
    const state = history.state
    const nav = state?.fastcat?.id === this.id ? state.fastcat : { id: this.id }
    try {
      history.replaceState({ ...state, fastcat: { ...nav, [key]: value } }, '')
    } catch {
      /* optional browser history */
    }
  }
  // Bind search context to this login and page. Do not put personal data or
  // reusable credentials in URLs, plaintext storage or browser history.
  async sealView(scope: string, data: string) {
    if (!this.seal || !this.id) throw Error('session unavailable')
    const iv = crypto.getRandomValues(new Uint8Array(12))
    const body = await crypto.subtle.encrypt(
      { name: 'AES-GCM', iv, additionalData: encode.encode([this.id, 'admin-view', scope].join('/')) },
      this.seal,
      encode.encode(data),
    )
    return { iv, body }
  }
  async readView(scope: string, view: { iv: Uint8Array; body: ArrayBuffer }) {
    if (!this.seal || !this.id) throw Error('session unavailable')
    const plain = await crypto.subtle.decrypt(
      {
        name: 'AES-GCM',
        iv: new Uint8Array(view.iv),
        additionalData: encode.encode([this.id, 'admin-view', scope].join('/')),
      },
      this.seal,
      view.body,
    )
    return JSON.parse(new TextDecoder().decode(plain))
  }
  async extend(expires: number) {
    const id = this.id
    if (!id || !Number.isSafeInteger(expires)) return
    await withKeys((db) => {
      const req = db.get(id)
      req.onsuccess = () => {
        const keys = req.result as Keys | undefined
        if (this.id === id && keys && keys.expires > Date.now() && keys.expires < expires * 1000)
          db.put({ ...keys, expires: expires * 1000 }, id)
      }
      return req
    })
  }
  clear() {
    const id = this.id
    this.id = ''
    this.seal = undefined
    try {
      // Synchronous removal also covers a tab closed during network logout.
      sessionStorage.removeItem(this.name)
      if (
        this.name === 'fcp.staff.v1' &&
        id &&
        JSON.parse(localStorage.getItem(this.name) || 'null')?.id === id
      )
        localStorage.removeItem(this.name)
    } catch {
      // Storage may be disabled by the browser.
    }
    if (id) drop(id)
  }

  async save(
    token: string,
    expires: number,
    identity: CryptoKeyPair,
    remember = false,
  ): Promise<boolean> {
    this.clear()
    const id = this.name + '.' + crypto.randomUUID()
    try {
      const seal = await crypto.subtle.generateKey({ name: 'AES-GCM', length: 256 }, false, [
        'encrypt',
        'decrypt',
      ])
      const iv = crypto.getRandomValues(new Uint8Array(12))
      const data = await crypto.subtle.encrypt(
        { name: 'AES-GCM', iv, additionalData: encode.encode(id) },
        seal,
        encode.encode(token),
      )
      const ticket: Ticket = { id, iv: pack(iv), body: pack(new Uint8Array(data)) }
      await withKeys((db) => db.put({ identity, seal, expires: expires * 1000 } satisfies Keys, id))
      const storage = remember && this.name === 'fcp.staff.v1' ? localStorage : sessionStorage
      storage.setItem(this.name, JSON.stringify(ticket))
      this.id = id
      this.seal = seal
      return true
    } catch {
      // A browser that cannot clone WebCrypto keys may still sign in. Never
      // downgrade to a plaintext or exportable fallback.
      drop(id)
      return false
    }
  }

  async read() {
    try {
      const raw =
        sessionStorage.getItem(this.name) ||
        (this.name === 'fcp.staff.v1' ? localStorage.getItem(this.name) : null)
      if (!raw) return
      const ticket: Ticket = JSON.parse(raw)
      if (
        typeof ticket?.id !== 'string' ||
        !ticket.id.startsWith(this.name + '.') ||
        ticket.id.length !== this.name.length + 37 ||
        raw.length > 1024
      ) {
        this.clear()
        return
      }
      const { id, iv, body } = ticket
      this.id = id
      const keys: Keys | undefined = await withKeys((db) => db.get(id))
      if (
        !keys ||
        !(keys.expires > Date.now()) ||
        keys.identity.privateKey.extractable ||
        keys.seal.extractable
      ) {
        this.clear()
        return
      }
      const data = await crypto.subtle.decrypt(
        { name: 'AES-GCM', iv: unpack(iv), additionalData: encode.encode(id) },
        keys.seal,
        unpack(body),
      )
      const token = new TextDecoder().decode(data)
      if (!/^[a-f0-9]{48}$/.test(token)) throw new Error('invalid session')
      this.id = id
      this.seal = keys.seal
      return { token, identity: keys.identity }
    } catch {
      this.clear()
      return
    }
  }
}
