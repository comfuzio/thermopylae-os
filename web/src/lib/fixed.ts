// Devices that always get the same address from the router's DHCP server.
// SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../texts.ts'
import type { Draft } from './edit.ts'
import { formatIP, parseIP, parsePrefix } from './ip.ts'
import type { Client, Fixed, Network } from './types.ts'

/** A hardware address as people write it: 0A-1B-…, 0a1b.2c3d.…, or without anything between. */
export function parseMAC(s: string): string | null {
  const x = s.trim().toLowerCase()
  if (!/^([0-9a-f]{12}|([0-9a-f]{2}[:-]){5}[0-9a-f]{2}|([0-9a-f]{4}\.){2}[0-9a-f]{4})$/.test(x)) return null
  const h = x.replace(/[^0-9a-f]/g, '')
  // Zero is nobody, and an odd second digit is a group.
  return /^0+$/.test(h) || parseInt(h[1]!, 16) % 2 ? null : h.match(/../g)!.join(':')
}

export const fixedFor = (n: Network | undefined, mac: string): Fixed | undefined => n?.dhcp?.fixed?.find((f) => f.mac === mac)
/** Devices with the names you gave them, instead of those they gave themselves. */
export const named = (clients: Client[], networks: Network[]) => clients.map((c) => { const name = fixedFor(networks.find((n) => n.name === c.network), c.mac)?.name; return name ? { ...c, hostname: name } : c })
/** Ports whose devices can be in a network. */
export const portsWith = (c: Draft, network: string) => c.ports.filter((p) => (p.role === 'lan' || p.role === 'trunk') && (p.network === network || p.tagged?.includes(network))).map((p) => p.name)

const pool = (n: Network) => { const a = parseIP(n.dhcp?.start ?? ''), b = parseIP(n.dhcp?.end ?? ''); return (ip: number) => a !== null && b !== null && ip >= a && ip <= b }
/** The first address outside of the range that nobody is known to have. */
export function freeOutside(n: Network, clients: Client[]): string | null {
  const p = parsePrefix(n.address), inside = pool(n)
  if (!p) return null
  const used = new Set([p.ip, ...(n.dhcp?.fixed ?? []).map((f) => parseIP(f.address)), ...clients.filter((c) => c.network === n.name).map((c) => parseIP(c.ip))])
  for (let ip = p.first + 1; ip < p.last && ip < p.first + 70000; ip++) if (!used.has(ip) && !inside(ip)) return formatIP(ip)
  return null
}

export interface FixedForm { mac: string; address: string; name: string; port: string }
/** What is wrong with it, by field. was: the hardware address that it had before. */
export function problems(c: Draft, n: Network, x: FixedForm, was: string): Partial<Record<keyof FixedForm, string>> {
  const e: Partial<Record<keyof FixedForm, string>> = {}, T = t.fixed
  const mac = parseMAC(x.mac), ip = parseIP(x.address.trim()), p = parsePrefix(n.address)
  const others = (n.dhcp?.fixed ?? []).filter((f) => f.mac !== was)
  if (!mac) e.mac = T.badMAC
  else if (others.some((f) => f.mac === mac)) e.mac = T.twice
  const other = others.find((f) => parseIP(f.address) === ip)
  if (!p || ip === null || ip <= p.first || ip >= p.last) e.address = T.badAddress(n.address)
  else if (ip === p.ip) e.address = T.router
  else if (other) e.address = T.taken(other.name || other.mac)
  if (x.name.trim().length > 64) e.name = T.longName
  if (x.port && !portsWith(c, n.name).includes(x.port)) e.port = T.badPort(x.port)
  return e
}
export function setFixed(n: Network, x: FixedForm, was: string) {
  const f: Fixed = { mac: parseMAC(x.mac)!, address: x.address.trim(), ...(x.name.trim() ? { name: x.name.trim() } : {}), ...(x.port ? { port: x.port } : {}) }
  n.dhcp!.fixed = [...(n.dhcp!.fixed ?? []).filter((o) => o.mac !== was), f].sort((a, b) => parseIP(a.address)! - parseIP(b.address)!)
}
export function removeFixed(n: Network, mac: string) {
  const rest = (n.dhcp!.fixed ?? []).filter((f) => f.mac !== mac)
  if (rest.length) n.dhcp!.fixed = rest
  else delete n.dhcp!.fixed
}

/** Who has this address now, if it is somebody else. */
export const holder = (clients: Client[], address: string, mac: string) => clients.find((c) => c.ip === address.trim() && c.mac !== parseMAC(mac))
/** Devices with a fixed address that are not in the list of those that are here. */
export const awayFrom = (n: Network, clients: Client[]) => (n.dhcp?.fixed ?? []).filter((f) => !clients.some((c) => c.network === n.name && c.mac === f.mac))
/** The address that a device will have once it asks again, if that is another one. */
export function willBe(n: Network | undefined, c: Client, clients: Client[]): string {
  const f = fixedFor(n, c.mac)
  // It may show up twice for a while, with the old address and the new one.
  return f && f.address !== c.ip && !clients.some((o) => o.mac === c.mac && o.ip === f.address) ? f.address : ''
}
/** How many other devices lose their connection for a moment if this port is reconnected. */
export const alsoAt = (clients: Client[], port: string, mac: string) => new Set(clients.filter((c) => c.port === port && c.mac !== mac).map((c) => c.mac)).size
