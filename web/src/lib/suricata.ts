// What Suricata does with kinds of traffic, and what it leaves alone.
// SPDX-License-Identifier: AGPL-3.0-or-later
import type { Kind, Suricata, Watch } from './types.ts'

/** The kinds, with what the router does if nothing is set. As in internal/config/packages.go. */
export const traffic: Record<Kind, Watch> = { torrents: 'tell', tor: 'off', games: 'off', chat: 'off' }
export const kinds = Object.keys(traffic) as Kind[]
export const watch = (s: Suricata | undefined, k: Kind): Watch => s?.kinds?.[k] ?? traffic[k]

/** The settings with a change. What is empty or the default is left out, so that nothing looks changed. */
export function change(s: Suricata | undefined, by: Suricata): Suricata | undefined {
  const x = { ...s, ...by }, ips = x.mode === 'ips'
  // Nothing can be stopped by who only looks at a copy.
  const set = kinds.map((k) => [k, !ips && watch(x, k) === 'stop' ? 'tell' : watch(x, k)] as const).filter(([k, v]) => v !== traffic[k])
  const devices = x.except?.devices ?? [], networks = x.except?.networks ?? []
  const out: Suricata = {
    ...(ips ? { mode: 'ips' } : {}), ...(x.ignore?.length ? { ignore: x.ignore } : {}), ...(set.length ? { kinds: Object.fromEntries(set) } : {}),
    ...(devices.length || networks.length ? { except: { ...(devices.length ? { devices } : {}), ...(networks.length ? { networks } : {}) } } : {}),
  }
  return Object.keys(out).length ? out : undefined
}
