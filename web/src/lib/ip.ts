// IPv4 arithmetic, for suggestions and quick checks. The router checks everything again.
// SPDX-License-Identifier: AGPL-3.0-or-later
export function parseIP(s: string): number | null {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(s)
  if (!m) return null
  let n = 0
  for (const x of m.slice(1)) {
    if (Number(x) > 255 || (x.length > 1 && x[0] === '0')) return null
    n = n * 256 + Number(x)
  }
  return n
}
export const formatIP = (n: number) => [24, 16, 8, 0].map((s) => Math.floor(n / 2 ** s) % 256).join('.')

export interface Prefix { ip: number; bits: number; first: number; last: number }
export function parsePrefix(s: string): Prefix | null {
  const [a = '', b = '', more] = s.split('/')
  const ip = parseIP(a)
  if (ip === null || more !== undefined || !/^\d{1,2}$/.test(b) || Number(b) > 32) return null
  const size = 2 ** (32 - Number(b))
  const first = Math.floor(ip / size) * size
  return { ip, bits: Number(b), first, last: first + size - 1 }
}
/** A gateway address such as 10.0.10.1/24: not the first or last address of its network. */
export function isGateway(s: string) {
  const p = parsePrefix(s)
  return !!p && p.bits >= 8 && p.bits <= 30 && p.ip !== p.first && p.ip !== p.last
}
export const overlap = (a: Prefix, b: Prefix) => a.first <= b.last && b.first <= a.last
export const host = (address: string) => address.split('/')[0]!

/** Addresses to hand out: .100 to .200 in a /24, similar in others, never the gateway. */
export function suggestRange(address: string): { start: string; end: string } | null {
  const p = parsePrefix(address)
  if (!p || !isGateway(address)) return null
  const size = p.last - p.first + 1
  let start = p.first + Math.max(1, Math.floor((size * 100) / 256))
  let end = Math.min(p.last - 1, p.first + Math.floor((size * 200) / 256))
  if (p.ip >= start && p.ip <= end) {
    if (p.ip - start > end - p.ip) end = p.ip - 1
    else start = p.ip + 1
  }
  return start <= end ? { start: formatIP(start), end: formatIP(end) } : null
}
/** "443, 8000-8100" as a list, or null if something in it is not a port. */
export function parsePorts(s: string): string[] | null {
  const all = s.split(/[\s,]+/).filter(Boolean)
  return all.every((x) => {
    const m = /^(\d{1,5})(?:-(\d{1,5}))?$/.exec(x)
    if (!m) return false
    const lo = Number(m[1]), hi = Number(m[2] ?? m[1])
    return lo >= 1 && hi <= 65535 && lo <= hi
  }) ? all : null
}

/** The range a new WireGuard server takes, and the next ones to try if that is used. */
export const WG_RANGE = '10.255.0.0/24'
const WG_CANDIDATES = [WG_RANGE, '10.254.0.0/24', '10.253.0.0/24', '172.31.255.0/24', '192.168.255.0/24']
/** Ranges that a WireGuard range must not overlap: networks, Tailscale, NetBird. */
export function takenRanges(c: { networks: { name: string; address: string }[]; packages?: { name: string }[]; netbird?: { range?: string } }): [string, Prefix][] {
  const out: [string, Prefix][] = []
  for (const n of c.networks) { const p = parsePrefix(n.address); if (p) out.push([n.name, p]) }
  out.push(['Tailscale', parsePrefix(TAILNET)!])
  if (c.netbird || c.packages?.some((p) => p.name === 'netbird')) out.push(['NetBird', parsePrefix(c.netbird?.range || TAILNET)!])
  return out
}
/** What a WireGuard range overlaps, or '' if nothing. The router checks more. */
export function wgClash(range: string, c: Parameters<typeof takenRanges>[0]) {
  const r = parsePrefix(range)
  return (r && takenRanges(c).find(([, p]) => overlap(r, p))?.[0]) ?? ''
}
/** A free range for a new WireGuard server: '' if the default is free, so that it stays out of the configuration. */
export function proposeRange(c: Parameters<typeof takenRanges>[0]) {
  const free = WG_CANDIDATES.find((x) => !wgClash(x, c))
  return free && free !== WG_RANGE ? free : ''
}
/** The rule of the router: private IPv4, /16 to /29, written as a network. */
export function badWgRange(s: string) {
  const p = parsePrefix(s)
  return !p || p.bits < 16 || p.bits > 29 || p.ip !== p.first || !['10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16'].map((x) => parsePrefix(x)!).some((q) => q.first <= p.first && p.last <= q.last)
}
/** The next free address for a device: after the router's, which is the first. */
export function nextPeerAddress(range: string, used: string[]) {
  const p = parsePrefix(range)
  if (!p) return ''
  for (let a = p.first + 2; a < p.last; a++) if (!used.includes(formatIP(a))) return formatIP(a)
  return ''
}

/** Where Tailscale takes its addresses from, and NetBird unless its network has another range. */
export const TAILNET = '100.64.0.0/10'
/** The same rule as the router's: private, /24 or larger, and written as a network. */
export function badNetBirdRange(s: string) {
  const p = parsePrefix(s)
  return !p || p.bits > 24 || p.ip !== p.first || !['10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', TAILNET].map((x) => parsePrefix(x)!).some((q) => q.first <= p.first && p.last <= q.last)
}
