// Games that the router loads into the cache ahead. They are not part of the
// configuration: what you ask for here happens at once. SPDX-License-Identifier: AGPL-3.0-or-later
import { get, message, post } from './api.ts'
import type { Game, Preload } from './types.ts'

class Preloads {
  list = $state<Preload[] | null>(null)
  problem = $state('')
  async load() {
    try { this.list = await get<Preload[]>('/api/preload'); this.problem = '' } catch (e) { this.problem = message(e) }
  }
  /** Looks every few seconds, until the function it returns is called. */
  watch() {
    void this.load()
    const timer = setInterval(() => { if (!document.hidden) void this.load() }, 4000)
    return () => clearInterval(timer)
  }
  private async ask(op: string, body: object) {
    try { await post(`/api/preload/${op}`, body); await this.load() } catch (e) { this.problem = message(e) }
  }
  choose = (service: string, games: Game[]) => this.ask('games', { service, games })
  start = (service: string, what: string) => this.ask('start', { service, what })
  stop = (service: string) => this.ask('stop', { service })
}
export const preloads = new Preloads()
