// The state of the whole page: the session, what the router reports, and the
// draft. SPDX-License-Identifier: AGPL-3.0-or-later
import { named } from './fixed.ts'
import { get, message, post, request, Refused, whenLoggedOut } from './api.ts'
import { Commit, idle, newNonce, type Saved, type State } from './commit.ts'
import { diff } from './diff.ts'
import { complete, type Draft } from './edit.ts'
import type { Alerts, Client, Config, Event, Preset, Status, Traffic } from './types.ts'

const KEEP = 300 // seconds of throughput
const SAVED = 'change'

function readSaved(): Saved | null {
  try {
    const s = JSON.parse(sessionStorage.getItem(SAVED) ?? 'null')
    return s && typeof s.nonce === 'string' ? s : null
  } catch {
    return null
  }
}

class App {
  session = $state<'unknown' | 'in' | 'out'>('unknown')
  status = $state.raw<Status | null>(null)
  live = $state(true) // the event stream works
  events = $state.raw<Event[]>([])
  #found = $state.raw<Client[]>([])
  presets = $state.raw<Preset[]>([])
  now = $state.raw<Traffic>({})
  alerts = $state.raw<Alerts>({ alerts: [], channels: [] })
  /** The newest alert this browser has shown on the Alerts page. */
  seenAlert = $state(Number(localStorage.getItem('seen-alert') ?? 0))
  unread = $derived(this.alerts.alerts.filter((a) => a.id > this.seenAlert).length)
  samples: { at: number; traffic: Traffic }[] = []

  gen = $state(0)
  base = $state.raw<Draft | null>(null)
  /** The devices, by the names you gave them, on every page. */
  clients = $derived(named(this.#found, this.base?.networks ?? []))
  draft = $state<Draft | null>(null)
  problem = $state('') // why there is no configuration
  lines = $derived(this.base && this.draft ? diff(this.base, this.draft) : [])
  dirty = $derived(!!this.base && !!this.draft && JSON.stringify(this.base) !== JSON.stringify(this.draft))

  change = $state.raw<State>(idle)
  otherLeft = $state(0) // seconds until someone else's change is undone
  commit = new Commit({
    request,
    save: (s) => (s ? sessionStorage.setItem(SAVED, JSON.stringify(s)) : sessionStorage.removeItem(SAVED)),
    changed: (s) => this.changed(s),
    now: Date.now,
    sleep: (ms) => new Promise((r) => setTimeout(r, ms)),
  })

  me = $derived(this.clients.find((c) => c.you))
  stale = $derived(this.change.phase === 'idle' && !!this.status && !this.status.pending && !!this.base && this.status.gen !== this.gen)

  /** Our draft is based on something that does not run any more. */
  outdated = $derived(!!this.status && this.status.gen !== this.gen)

  private stream: EventSource | null = null
  private heard = 0
  private otherUntil = 0
  private count = 0
  private hidden = 0

  constructor() {
    whenLoggedOut(() => {
      this.session = 'out'
      this.stop()
    })
    setInterval(() => this.tick(), 1000)
    document.addEventListener('visibilitychange', () => this.tick())
  }

  async begin() {
    try {
      this.status = await get<Status>('/api/status', 10)
      this.session = 'in'
      const saved = readSaved()
      if (saved) this.commit.resume(saved)
      this.listen()
      // A login after a timeout must not throw the draft away.
      await Promise.all([this.draft ? undefined : this.load(), this.refresh(), get<Preset[]>('/api/lists').then((l) => { this.presets = l })])
      this.note()
    } catch (e) {
      if (e instanceof Refused && e.status === 401) return
      this.live = false
      setTimeout(() => this.begin(), 3000)
    }
  }

  async login(user: string, password: string) {
    await post('/api/login', { user, password }, 30)
    await this.begin()
  }
  async logout() {
    await post('/api/logout').catch(() => {})
    this.session = 'out'
    this.stop()
    this.draft = this.base = null
  }

  /** Starts over from what the router runs. */
  async load() {
    try {
      const c = await get<{ gen: number; config: Config }>('/api/config')
      this.gen = c.gen
      this.base = complete(c.config)
      this.draft = complete(c.config)
      this.problem = ''
    } catch (e) {
      if (!(e instanceof Refused) || e.status === 401) throw e
      this.problem = message(e)
    }
  }
  async refresh() {
    try {
      this.#found = await get<Client[]>('/api/clients', 15)
    } catch { /* asked again soon */ }
    await this.refreshAlerts()
  }
  async refreshAlerts() {
    try {
      this.alerts = await get<Alerts>('/api/alerts', 15)
    } catch { /* the alerts service may be restarting: asked again soon */ }
  }
  /** The Alerts page was seen: what is listed now is not new any more. */
  readAlerts() {
    const newest = this.alerts.alerts[0]?.id ?? 0
    if (newest > this.seenAlert) {
      this.seenAlert = newest
      localStorage.setItem('seen-alert', String(newest))
    }
  }
  discard() {
    if (this.base) this.draft = complete(this.base)
  }

  /** Cuts every connection except that of this device, or ends that. */
  async emergency(on: boolean) {
    await post('/api/emergency', { on }, 30)
    this.status = await get<Status>('/api/status', 10)
  }

  async undoOther() {
    await post('/api/config/rollback').catch(() => {})
  }

  /** What an open change needs to survive a reload. */
  async plan(): Promise<Saved> {
    const h = await get<{ to: number }[]>('/api/history', 15)
    return { nonce: newNonce(), last: Math.max(this.gen, ...h.map((x) => x.to)), seconds: 60, moves: null }
  }
  apply(saved: Saved) {
    void this.commit.start(this.gen, $state.snapshot(this.draft) as Config, saved)
  }

  private changed(s: State) {
    const before = this.change.phase
    this.change = s
    if (s.phase === before) return
    if (s.phase === 'kept') void this.load().catch(() => {})
    if (s.phase === 'kept' || s.phase === 'undone') this.listen()
  }

  private note() {
    if (this.status?.pending) this.otherUntil = Date.now() + this.status.left * 1000
    // Nothing of ours is at stake, so simply show what runs now.
    if (this.stale && !this.dirty) void this.load().catch(() => {})
  }

  private listen() {
    this.stop()
    this.heard = Date.now()
    const s = (this.stream = new EventSource('/api/events'))
    const on = <T,>(name: string, f: (v: T) => void) =>
      s.addEventListener(name, (e) => {
        this.heard = Date.now()
        this.live = true
        f(JSON.parse((e as MessageEvent).data))
      })
    on<Status>('status', (v) => {
      this.status = v
      this.note()
    })
    on<Event>('event', (v) => {
      if (!this.events.some((e) => e.id === v.id)) this.events = [v, ...this.events].slice(0, 100)
    })
    on<Traffic>('traffic', (v) => {
      this.samples.push({ at: Date.now(), traffic: v })
      if (this.samples.length > KEEP) this.samples.shift()
      this.now = v
    })
  }
  private stop() {
    this.stream?.close()
    this.stream = null
  }

  private tick() {
    this.otherLeft = Math.max(0, Math.ceil((this.otherUntil - Date.now()) / 1000))
    if (this.session !== 'in') return
    // Each open page costs the router a connection, so a page that nobody sees stops listening.
    if (document.hidden) {
      this.hidden ||= Date.now()
      if (this.stream && Date.now() - this.hidden > 60_000) this.stop()
      return
    }
    this.hidden = 0
    if (!this.stream) this.listen()
    else if (Date.now() - this.heard > 6000) {
      this.live = false
      this.listen()
      // This also notices that the session has ended.
      void get<Status>('/api/status', 5).then((s) => {
        this.status = s
        this.note()
      }).catch(() => {})
    }
    if (++this.count % 10 === 0 && this.live) void this.refresh()
  }
}

export const app = new App()

// ---- addresses inside the page

class Place {
  path = $state(location.pathname)
  constructor() {
    // These were settings before. Old bookmarks still work.
    const moved = { '/settings/vpn': '/vpn', '/settings/blocking': '/dns', '/settings/cache': '/cache' }[this.path]
    if (moved) { this.path = moved; history.replaceState(null, '', moved) }
    addEventListener('popstate', () => { this.path = location.pathname })
  }
  go(path: string) {
    if (path !== location.pathname) history.pushState(null, '', path)
    this.path = path
    scrollTo(0, 0)
  }
}
export const place = new Place()

/** Takes the nonce out of a link such as https://10.0.30.1/#confirm=NONCE. */
export function takeLink() {
  const m = /^#confirm=([A-Za-z0-9-]{16,64})$/.exec(location.hash)
  if (!m) return
  sessionStorage.setItem(SAVED, JSON.stringify({ nonce: m[1]!, last: 0, seconds: 0, moves: null } satisfies Saved))
  history.replaceState(null, '', '/')
}
export const hasSaved = () => !!readSaved()
