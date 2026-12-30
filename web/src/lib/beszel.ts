// The settings of the Beszel agent. SPDX-License-Identifier: AGPL-3.0-or-later
import { parseIP } from './ip.ts'
import type { Beszel } from './types.ts'

/** The key as the hub shows it, also with a remark behind it, or with line breaks from copying. */
export const cleanKey = (s: string) => s.trim().replace(/^["']|["']$/g, '').split(/\s+/).slice(0, 2).join(' ')

/** What is wrong with what is there so far: the address, http across the internet, the key, or the token; or something is missing. */
export function beszelProblem(b: Beszel): '' | 'hub' | 'plain' | 'key' | 'token' | 'missing' {
  if (b.hub) {
    const m = /^(https?):\/\/([a-z0-9.-]+)(:\d{1,5})?(\/[\w.~-]+)*\/?$/i.exec(b.hub)
    if (!m) return 'hub'
    const ip = parseIP(m[2]!)
    if (ip === null && !/[a-z]/i.test(m[2]!)) return 'hub'
    if (ip !== null && m[1]!.toLowerCase() === 'http' && !/^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\.)/.test(m[2]!)) return 'plain'
  }
  if (b.key && !/^ssh-ed25519 [A-Za-z0-9+/]{68}$/.test(b.key)) return 'key'
  if (b.token && !/^[0-9A-Za-z._-]{8,128}$/.test(b.token) && b.token !== 'hidden') return 'token'
  return b.hub && b.key && b.token ? '' : 'missing'
}
