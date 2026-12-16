// The most important flow: a change is applied for a while, and undone by the
// router unless this page proves that it still reaches it and someone agrees.
// Everything here must survive a lost connection. SPDX-License-Identifier: AGPL-3.0-or-later
import { Refused } from './api.ts'
import type { Change, Config, Status } from './types.ts'

export type Phase =
  | 'idle'
  | 'sending' // the router is applying it, or we do not know yet
  | 'waiting' // it runs, the countdown runs
  | 'confirming'
  | 'undoing'
  | 'kept'
  | 'undone'
  | 'refused' // never applied

/** What must survive reloading the page. It holds no configuration, because that can hold keys. */
export interface Saved { nonce: string; last: number /* newest change before ours; 0: we only have a link */; seconds: number; moves: string | null }

export interface State extends Saved {
  phase: Phase
  deadline: number // milliseconds, our clock
  reachable: boolean
  proven: boolean // a new connection worked after the change
  lost: boolean // the connection was gone while the countdown still ran
  error: string
  code: number
  reason: string // why the router undid it
}

export interface Outside {
  request<T>(method: string, path: string, body?: unknown, seconds?: number): Promise<T>
  save(s: Saved | null): void
  changed(s: State): void
  now(): number
  sleep(ms: number): Promise<void>
}

/** The code of a link that has no change to confirm. */
export const NOTHING = -1

export const idle: State = { phase: 'idle', nonce: '', last: 0, seconds: 0, moves: null, deadline: 0, reachable: true, proven: false, lost: false, error: '', code: 0, reason: '' }

export class Commit {
  state: State = { ...idle }
  private run = 0
  private lostAnswer = false
  private seen = 0

  constructor(private out: Outside) {}

  private set(s: Partial<State>) {
    this.state = { ...this.state, ...s }
    this.out.changed(this.state)
  }
  private get busy() { return this.state.phase === 'sending' || this.state.phase === 'waiting' }

  async start(base: number, config: Config, saved: Saved) {
    const run = ++this.run
    this.lostAnswer = false
    this.seen = 0
    this.out.save(saved)
    this.set({ ...idle, ...saved, phase: 'sending' })
    void this.out.sleep(2500).then(() => this.watch(run))
    try {
      const a = await this.out.request<{ seconds: number }>('POST', '/api/config', { base, config, seconds: saved.seconds, nonce: saved.nonce }, 120)
      if (run === this.run && this.state.phase === 'sending') this.waiting(a.seconds)
    } catch (e) {
      if (run !== this.run) return
      if (e instanceof Refused && e.status !== 503 && e.status !== 401) this.end({ phase: 'refused', error: e.message, code: e.status })
      else this.lostAnswer = true // it may be running all the same: the watch finds out
    }
  }

  /** After reloading the page, logging in again, or opening the link to the new address. */
  resume(saved: Saved) {
    const run = ++this.run
    this.lostAnswer = true
    this.seen = 0
    this.out.save(saved)
    this.set({ ...idle, ...saved, phase: 'sending' })
    void this.watch(run)
  }

  private waiting(left: number) {
    this.seen = 0
    this.set({ phase: 'waiting', deadline: this.out.now() + left * 1000 })
  }

  private async watch(run: number) {
    while (run === this.run && this.state.phase !== 'kept' && this.state.phase !== 'undone' && this.state.phase !== 'refused') {
      if (this.busy) {
        try {
          const s = await this.out.request<Status>('GET', '/api/status', undefined, 4)
          if (run !== this.run) return
          if (this.busy) await this.look(s)
        } catch (e) {
          if (run !== this.run) return
          if (e instanceof Refused && e.status === 401) return // the login continues with resume
          if (this.busy && !(e instanceof Refused)) {
            // Undoing a change can cut the connection as well, so the last seconds do not count.
            const lost = this.state.lost || this.state.phase === 'sending' || this.state.deadline - this.out.now() > 5000
            this.set({ reachable: false, proven: false, lost })
          }
        }
      }
      await this.out.sleep(1500)
    }
  }

  private async look(s: Status) {
    if (s.pending) {
      const running = s.gen === s.pending.to
      if (this.state.phase === 'sending') {
        if (running) this.waiting(s.left)
        this.set({ reachable: true })
        return
      }
      // The router ends each connection that it answered during a change, so
      // the second answer came over a new one.
      this.seen++
      this.set({ reachable: true, lost: false, proven: this.seen > 1, deadline: this.out.now() + s.left * 1000 })
      return
    }
    this.set({ reachable: true })
    if (this.state.phase === 'waiting' || this.lostAnswer || this.state.lost) await this.conclude()
  }

  /** Nothing is pending any more: the history says how it ended. */
  private async conclude() {
    const run = this.run
    if (!this.state.last && this.state.phase === 'sending') {
      // Opened from a link. Without knowing which change it was about, we must not
      // claim how it ended. It may also not have arrived yet.
      if (++this.seen > 5) this.end({ phase: 'refused', error: '', code: NOTHING })
      return
    }
    const last = (await this.out.request<Change[]>('GET', '/api/history', undefined, 10))[0]
    if (run !== this.run) return
    if (last && last.to > this.state.last) {
      if (last.result === 'confirmed') this.end({ phase: 'kept' })
      else this.end({ phase: 'undone', reason: last.reason ?? '' })
    } else if (this.state.phase === 'waiting' || this.lostAnswer) this.end({ phase: 'refused', error: '', code: 0 })
  }

  private end(s: Partial<State>) {
    this.run++
    this.out.save(null)
    this.set(s)
  }

  async keep() {
    if (this.state.phase !== 'waiting') return
    const run = this.run
    this.set({ phase: 'confirming', error: '' })
    try {
      await this.out.request('POST', '/api/config/confirm', { nonce: this.state.nonce }, 30)
      if (run === this.run) this.end({ phase: 'kept' })
    } catch (e) {
      if (run === this.run) this.set({ phase: 'waiting', error: e instanceof Refused ? e.message : '' })
    }
  }

  async undo() {
    if (this.state.phase !== 'waiting') return
    const run = this.run
    this.set({ phase: 'undoing', error: '' })
    try {
      await this.out.request('POST', '/api/config/rollback', undefined, 60)
      if (run === this.run) this.end({ phase: 'undone', reason: 'undone by the administrator' })
    } catch (e) {
      if (run === this.run) this.set({ phase: 'waiting', error: e instanceof Refused ? e.message : '' })
    }
  }

  close() {
    this.run++
    this.out.save(null)
    this.set({ ...idle })
  }
}

export function newNonce() {
  const b = crypto.getRandomValues(new Uint8Array(16))
  return Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')
}
