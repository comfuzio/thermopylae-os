// DNS blocking as the router reports it, asked again every 10 seconds while a
// page shows it. SPDX-License-Identifier: AGPL-3.0-or-later
import { get, post } from './api.ts'
import type { Blocking, DNSStatus } from './types.ts'

class DNS {
  status = $state.raw<DNSStatus | null>(null)
  private users = 0
  private timer: ReturnType<typeof setInterval> | undefined

  /** Call in an $effect; the returned function stops it. */
  watch() {
    if (this.users++ === 0) {
      void this.load()
      this.timer = setInterval(() => { if (!document.hidden) void this.load() }, 10_000)
    }
    return () => { if (--this.users === 0) clearInterval(this.timer) }
  }
  async load() {
    try { this.status = await get<DNSStatus>('/api/dns', 15) } catch { /* asked again soon */ }
  }
  async pause(minutes: number) {
    await post('/api/dns/pause', { minutes })
    await this.load()
  }
  async update() {
    await post('/api/dns/update')
  }
}
export const dns = new DNS()

/** Blocking without empty parts, or nothing at all, so that nothing looks changed. */
export function tidy(b: Blocking): Blocking | undefined {
  const out: Blocking = {}
  if (b.lists?.length) out.lists = b.lists
  if (b.allow?.length) out.allow = b.allow
  if (b.block?.length) out.block = b.block
  if (b.networks?.length) out.networks = b.networks.map((n) => ({ network: n.network, ...(n.lists?.length ? { lists: n.lists } : {}), ...(n.force ? { force: true } : {}), ...(n.block_bypass ? { block_bypass: true } : {}) }))
  return Object.keys(out).length ? out : undefined
}

export const isName = (s: string) => s.length <= 200 && !/(^|\.)rpz-/.test(s) && /^([a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(s)
/** Lists that need much memory. */
export const BIG = 500_000
