// The one terminal of this browser tab. It lives here and not in its page, so
// that it stays open while you look at another page. SPDX-License-Identifier: AGPL-3.0-or-later
import type { FitAddon } from '@xterm/addon-fit'
import type { Terminal } from '@xterm/xterm'
import { post, Refused, request } from './api.ts'
import { clean, decode, encode } from './paste.ts'

class Shell {
  state = $state<'none' | 'opening' | 'open' | 'ended'>('none')
  why = $state('') // it ended: exit, idle, off, or unknown
  lost = $state(false) // the connection is interrupted
  selected = $state(false)
  /** Several lines that wait for an answer. */
  asking = $state<{ text: string; lines: number } | null>(null)
  noClipboard = $state(false)

  /** What the page shows. */
  readonly box = Object.assign(document.createElement('div'), { className: 'terminal-box' })
  private term: Terminal | null = null
  private fitting: FitAddon | null = null
  private stream: EventSource | null = null
  private id = ''
  private keys = ''
  private size: { cols: number; rows: number } | null = null
  private sending = false
  private got = 0 // the number of the last event
  private confirmed = 0
  private confirming = false

  constructor() {
    new ResizeObserver(() => this.fit()).observe(this.box)
    // Before the terminal sees it.
    this.box.addEventListener('paste', (e) => {
      e.preventDefault()
      e.stopPropagation()
      this.paste(e.clipboardData?.getData('text/plain') ?? '')
    }, true)
    addEventListener('pagehide', () => { if (this.id) void fetch(`/api/terminal/${this.id}`, { method: 'DELETE', keepalive: true }).catch(() => {}) })
  }

  async open(password: string) {
    this.clear()
    this.state = 'opening'
    try {
      const [{ Terminal }, { FitAddon }] = await Promise.all([import('@xterm/xterm'), import('@xterm/addon-fit'), import('@xterm/xterm/css/xterm.css')])
      const { id } = await post<{ id: string }>('/api/terminal', { password, cols: 80, rows: 24 })
      this.id = id
      const term = this.term = new Terminal({
        fontFamily: 'ui-monospace, Consolas, "DejaVu Sans Mono", Menlo, monospace', fontSize: 14, scrollback: 5000, cursorBlink: true,
        theme: { background: '#0b0d10', foreground: '#eceff3', cursor: '#5b9be8', selectionBackground: '#33507a' },
      })
      this.fitting = new FitAddon()
      term.loadAddon(this.fitting)
      term.onData((s) => { this.keys += s; void this.send() })
      term.onResize((s) => { this.size = { cols: s.cols, rows: s.rows }; void this.send() })
      term.onSelectionChange(() => { this.selected = term.hasSelection() })
      term.attachCustomKeyEventHandler((e) => this.key(e))
      this.state = 'open'
      term.open(this.box)
      this.listen()
      this.fit()
      term.focus()
    } catch (e) {
      this.clear()
      throw e
    }
  }

  /** Ends the shell and forgets what was on the screen. */
  close() {
    if (this.id && this.state === 'open') void request('DELETE', `/api/terminal/${this.id}`).catch(() => {})
    this.clear()
  }
  private clear() {
    this.stream?.close()
    this.term?.dispose()
    this.box.replaceChildren()
    this.term = this.fitting = this.stream = this.size = this.asking = null
    this.id = this.keys = this.why = ''
    this.got = this.confirmed = 0
    this.lost = this.selected = this.noClipboard = false
    this.state = 'none'
  }
  private end(why: string) {
    if (this.state !== 'open') return
    this.stream?.close()
    this.id = ''
    this.why = why || 'unknown'
    this.lost = false
    this.asking = null
    this.state = 'ended'
    this.term!.options.disableStdin = true
    this.term!.options.cursorBlink = false
  }

  private listen() {
    const s = this.stream = new EventSource(`/api/terminal/${this.id}`)
    s.onopen = () => { this.lost = false }
    // The browser tries again by itself, unless the router said no.
    s.onerror = () => { if (s.readyState === EventSource.CLOSED) this.end(''); else this.lost = true }
    s.addEventListener('data', (e) => {
      this.term?.write(decode(e.data))
      this.got = Number(e.lastEventId)
      void this.confirm()
    })
    s.addEventListener('end', (e) => this.end(JSON.parse(e.data)))
  }

  /** Says how much has arrived. The router keeps the rest, and waits if it is too much. */
  private async confirm() {
    if (this.confirming) return
    this.confirming = true
    while (this.state === 'open' && this.got - this.confirmed >= 65536) {
      const id = this.id, seen = this.got
      try {
        await post(`/api/terminal/${id}`, { seen }, 20)
        if (id === this.id) this.confirmed = seen
      } catch (e) {
        if (e instanceof Refused && (e.status === 401 || e.status === 404)) break
        await new Promise((f) => setTimeout(f, 1000))
      }
    }
    this.confirming = false
  }

  /** One request at a time, or the keys could arrive in another order. */
  private async send() {
    if (this.sending || this.state !== 'open') return
    this.sending = true
    const id = this.id
    while (id === this.id && (this.keys || this.size)) {
      let n = Math.min(this.keys.length, 32768)
      if (/[\uD800-\uDBFF]/.test(this.keys[n - 1] ?? '') && n < this.keys.length) n++ // not through the middle of a character
      const data = this.keys.slice(0, n), size = this.size
      this.keys = this.keys.slice(n)
      this.size = null
      try {
        await post(`/api/terminal/${id}`, { ...(data ? { data: encode(data) } : {}), ...size }, 20)
      } catch {
        if (id !== this.id) break
        // They may have arrived or not. Sending them twice would be worse. Not
        // the end, even if the router says so: the stream still brings the last output.
        this.lost = true
        this.keys = ''
        break
      }
    }
    this.sending = false
    if (id !== this.id && (this.keys || this.size)) void this.send()
  }

  fit() {
    if (this.box.isConnected && this.box.clientHeight > 0) this.fitting?.fit()
  }
  focus() { this.term?.focus() }

  // ---- keys, copy and paste

  private key(e: KeyboardEvent): boolean {
    const k = e.key.toLowerCase()
    if (e.type !== 'keydown' || !e.ctrlKey || e.altKey || e.metaKey) return true
    if (k === 'c' && (e.shiftKey || this.term!.hasSelection())) { e.preventDefault(); void this.copy(); return false }
    if (k === 'v') return false // the browser pastes, see above
    return true
  }
  press(keys: string) { this.keys += keys; this.focus(); void this.send() }

  async copy() {
    const text = this.term?.getSelection()
    if (!text) return
    try { await navigator.clipboard.writeText(text); this.term?.clearSelection(); this.noClipboard = false } catch { this.noClipboard = true }
    this.focus()
  }
  async pasteFromClipboard() {
    try { this.paste(await navigator.clipboard.readText()); this.noClipboard = false } catch { this.noClipboard = true; this.focus() }
  }
  private paste(text: string) {
    if (this.state !== 'open') return
    const p = clean(text)
    if (p.lines > 1) this.asking = p
    else if (p.lines) { this.term!.paste(p.text); this.focus() }
  }
  answer(yes: boolean) {
    const p = this.asking
    this.asking = null
    if (yes && p) this.term?.paste(p.text)
    this.focus()
  }
}
export const shell = new Shell()
