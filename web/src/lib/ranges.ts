// Which ranges collide, and a free one: the same rules as the router's, in
// internal/config/ranges.go. internal/config/testdata/ranges.json keeps the two
// in step. The words are the router's, too. SPDX-License-Identifier: AGPL-3.0-or-later
import { formatIP, parsePrefix, type Prefix, TAILNET } from './ip.ts'
import type { Config } from './types.ts'

export type Kind = 'network' | 'wan' | 'service' | 'vpn' | 'tailscale' | 'netbird' | 'zerotier' | 'wgserver'
export interface Use { kind: Kind; name?: string; range: string }
export interface Conflict { a: Use; b: Use }

export function describe(u: Use): string {
  switch (u.kind) {
    case 'network': return `network ${u.name}`
    case 'wan': return `WAN ${u.name}`
    case 'service': return `the service of WAN ${u.name}`
    case 'vpn': return `VPN ${u.name}`
    case 'tailscale': return 'Tailscale'
    case 'netbird': return 'NetBird'
    case 'zerotier': return `ZeroTier network ${u.name}`
    case 'wgserver': return `WireGuard server ${u.name}`
  }
}
/** How to change a range, and how easily: the higher one is to change. */
function fix(u: Use): [number, string] {
  switch (u.kind) {
    case 'network': return [4, `change the address of network ${u.name}`]
    case 'wgserver': return [4, `change the range of WireGuard server ${u.name}`]
    case 'netbird': return [3, 'give NetBird another range in its dashboard, under Settings, Networks, then enter it here as the range of netbird']
    case 'zerotier': return [3, `give ZeroTier network ${u.name} another range in its controller`]
    case 'tailscale': return [1, 'limit Tailscale to another part of 100.64.0.0/10 with an IP pool in its admin console, then enter it here as the range of tailscale']
    case 'vpn': return [2, 'ask your VPN provider for a configuration with other addresses']
    default: return [0, 'this range is fixed']
  }
}
const allowed = new Set(['vpn/vpn', 'wan/wan', 'service/wan', 'service/service', 'tailscale/wan', 'service/tailscale'])
const clash = (a: Kind, b: Kind) => !allowed.has(a < b ? `${a}/${b}` : `${b}/${a}`)
const range = (u: Use) => parsePrefix(u.range)!
const collide = (a: Use, b: Use) => {
  const p = range(a), q = range(b)
  return p.first <= q.last && q.first <= p.last && clash(a.kind, b.kind) && (a.kind !== b.kind || a.name !== b.name)
}
const bothFix = "enter the range that each of them really uses. NetBird's is in its dashboard, under Settings, Networks. Tailscale can be limited to a part of 100.64.0.0/10 with an IP pool in its admin console"
/** A single address without its /32. */
export const short = (s: string) => s.replace(/\/32$/, '')
export function message({ a, b }: Conflict) {
  const [ra, fa] = fix(a), [rb, fb] = fix(b)
  // Both take a part of the same large range, so often there is room for both.
  const both = [a.kind, b.kind].sort().join('/') === 'netbird/tailscale'
  return `${describe(a)} (${short(a.range)}) and ${describe(b)} (${short(b.range)}) overlap: ${both ? bothFix : ra > rb ? fa : fb}`
}

/** Every IPv4 range a configuration takes, as the router lists them. */
export function uses(c: Config): Use[] {
  const out: Use[] = []
  const add = (kind: Kind, name: string | undefined, s: string | undefined, host = false) => {
    const p = s ? parsePrefix(host ? `${s}/32` : s) : null
    if (p) out.push({ kind, ...(name === undefined ? {} : { name }), range: `${formatIP(p.first)}/${p.bits}` })
  }
  for (const n of c.networks) add('network', n.name, n.address)
  for (const w of c.wans) {
    if (w.addressing === 'static') add('wan', w.name ?? w.port, w.address)
    for (const o of w.only ?? []) if (!o.endsWith('/0')) add('service', w.name ?? w.port, o)
  }
  for (const v of c.vpns ?? []) {
    add('vpn', v.name, v.address, true)
    if (v.dns && v.dns !== v.address) add('vpn', v.name, v.dns, true)
  }
  const has = (n: string) => !!c.packages?.some((p) => p.name === n)
  if (has('tailscale')) add('tailscale', undefined, c.tailscale?.range || TAILNET)
  if (has('netbird')) add('netbird', undefined, c.netbird?.range || TAILNET)
  for (const z of c.zerotier ?? []) add('zerotier', z.name, z.range)
  for (const w of c.wireguard ?? []) if (w.range) add('wgserver', w.name, w.range)
  return out
}

export function conflicts(all: Use[]): Conflict[] {
  const out: Conflict[] = []
  all.forEach((a, i) => { for (const b of all.slice(i + 1)) if (collide(a, b)) out.push({ a, b }) })
  return out
}
/** What a use would collide with. */
export const against = (all: Use[], u: Use) => all.filter((b) => collide(u, b))
/** The conflicts that one thing is part of, as the router words them. */
export const conflictsOf = (c: Config, kind: Kind, name?: string) =>
  conflicts(uses(c)).filter(({ a, b }) => [a, b].some((u) => u.kind === kind && u.name === name)).map(message)

/** Where freeRange looks, in this order, as on the router. */
const areas = ['10.100.0.0/14', '10.104.0.0/13', '10.112.0.0/12', '10.128.0.0/9', '10.64.0.0/11', '10.1.0.0/16', '10.2.0.0/15', '10.4.0.0/14', '10.8.0.0/13',
  '10.16.0.0/12', '10.32.0.0/11', '10.96.0.0/14', '172.16.0.0/12', '10.0.0.0/16', '192.168.0.0/16'].map((s) => parsePrefix(s)!)

/** The lowest free range of this size, or '' if there is none. */
export function freeRange(all: Use[], kind: Kind, bits: number): string {
  if (bits < 8 || bits > 30) return ''
  const taken = all.map((u) => ({ u, p: range(u) }))
  for (const area of kind === 'tailscale' ? [parsePrefix(TAILNET)!] : areas) {
    if (area.bits > bits) continue
    const step = 2 ** (32 - bits)
    for (let a = area.first; a <= area.last; a += step) {
      const p: Prefix = { ip: a, bits, first: a, last: a + step - 1 }
      const s = `${formatIP(a)}/${bits}`
      if (!taken.some(({ u, p: q }) => p.first <= q.last && q.first <= p.last && clash(kind, u.kind) && (kind !== u.kind || u.name !== undefined))) return s
    }
  }
  return ''
}

/** The largest part of Tailscale's range that nothing uses, so that as many devices as possible keep their address. */
export function freeTailnet(all: Use[]): string {
  for (let bits = 11; bits <= 24; bits++) {
    const r = freeRange(all, 'tailscale', bits)
    if (r) return r
  }
  return ''
}
