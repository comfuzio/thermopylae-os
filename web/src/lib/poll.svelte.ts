// Something the router measures, asked again and again while its card is shown.
// SPDX-License-Identifier: AGPL-3.0-or-later
import { get } from './api.ts'

export class Poll<T> {
  value = $state.raw<T | null>(null)
  /** The last question got no answer. */
  failed = $state(false)
  private asked = 0
  private path: () => string
  constructor(path: () => string) { this.path = path }
  async load() {
    const n = ++this.asked
    try {
      const v = await get<T>(this.path(), 20)
      if (n === this.asked) { this.value = v; this.failed = false } // not an answer to an older question
    } catch { if (n === this.asked) this.failed = true }
  }
  /** For an $effect: loads now, and every few seconds while the page is visible. */
  watch(seconds: number) {
    void this.path()
    void this.load()
    const every = setInterval(() => { if (!document.hidden) void this.load() }, seconds * 1000)
    return () => clearInterval(every)
  }
}
