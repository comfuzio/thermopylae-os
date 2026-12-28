// Countries as the router reports them, asked again every 10 seconds while a
// page shows them. SPDX-License-Identifier: AGPL-3.0-or-later
import { get, post } from './api.ts'
import type { CountriesStatus, CountryAnswer } from './types.ts'

class Countries {
  status = $state.raw<CountriesStatus | null>(null)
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
    try { this.status = await get<CountriesStatus>('/api/countries', 15) } catch { /* asked again soon */ }
  }
  find(address: string) {
    return post<CountryAnswer>('/api/countries/find', { address })
  }
  async update() {
    await post('/api/countries/update')
  }
}
export const countries = new Countries()
