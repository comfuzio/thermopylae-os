// What the dashboard says, worked out of what the router tells.
// SPDX-License-Identifier: AGPL-3.0-or-later
import { nameOf } from './devices.ts'
import type { Client, Config, Container, Forward, Status, SuricataAlert, UsageDevice } from './types.ts'

const DAY = 86_400_000
const host = (x: string) => (x.startsWith('[') ? x.slice(1, x.indexOf(']')) : x.split(':').length === 2 ? x.split(':')[0]! : x)

/** An address of a home network: private, or of a device the router knows. */
export const inside = (address: string, clients: Client[] = []) => {
  const a = host(address)
  return /^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|f[cd][0-9a-f]{2}:)/i.test(a) || clients.some((c) => c.ip === a || !!c.ipv6?.includes(a))
}

/** The name of the device with an address, or the address. */
export function who(address: string, clients: Client[], containers: Container[] = []): string {
  const a = host(address), c = clients.find((x) => x.ip === a || x.ipv6?.includes(a))
  return (c && nameOf(c, containers)) || containers.find((x) => x.address === a)?.name || a
}

export interface Attack {
  /** nobody: nothing here watches. blind: it should, but does not. look: something needs a look. tried: kept out, nothing to do. */
  level: 'nobody' | 'blind' | 'look' | 'tried' | 'quiet'
  /** Dangerous, not stopped, in the last day; the latest first. */
  look: (SuricataAlert & { inside: boolean })[]
  crowdsec?: { blocked: number; shared: number; refused: number }
  suricata?: { noticed: number; stopped: number; stops: boolean }
  /** Who tried the ports of the WireGuard servers, and which of them are flooded. Only if one is on. */
  wireguard?: { strangers: number; flooded: string[] }
  problems: string[]
}

/** Is the router under attack? From what CrowdSec and Suricata noticed and blocked. */
export function attack(s: Pick<Status, 'crowdsec' | 'suricata' | 'wireguard'>, clients: Client[], now = Date.now()): Attack {
  const { crowdsec: c, suricata: i } = s
  const lately = (i?.alerts ?? []).filter((a) => now - Date.parse(a.time) < DAY)
  const out: Attack = {
    level: 'quiet', problems: [c?.problem, i?.problem].filter((x): x is string => !!x),
    look: lately.filter((a) => a.severity === 1 && !a.blocked).sort((a, b) => Date.parse(b.time) - Date.parse(a.time)).map((a) => ({ ...a, inside: inside(a.from, clients) })),
    ...(c ? { crowdsec: { blocked: c.noticed.filter((x) => x.reason !== 'thermopylae/manual').length, shared: c.community, refused: c.refused } } : {}),
    ...(i ? { suricata: { noticed: lately.length, stopped: i.blocked, stops: i.mode === 'ips' } } : {}),
  }
  const open = (s.wireguard ?? []).filter((w) => !w.off)
  if (open.length) out.wireguard = { strangers: open.reduce((n, w) => n + w.strangers, 0), flooded: open.filter((w) => w.flood).map((w) => w.name) }
  const working = c?.state === 'on' || i?.state === 'on'
  if (!c && !i) out.level = 'nobody'
  else if (out.look.length) out.level = 'look'
  else if (!working || out.problems.length) out.level = 'blind'
  else if (out.crowdsec?.blocked || out.crowdsec?.refused || out.suricata?.stopped || lately.length || out.wireguard?.strangers) out.level = 'tried'
  return out
}

export interface Reachable { name: string; off: boolean; ways: Forward[] }
/** The containers that a port forward opens to the internet, and how many forwards go to other devices. */
export function reachable(c: Pick<Config, 'containers' | 'forwards'>): { containers: Reachable[]; closed: number; others: number } {
  const all = c.containers ?? [], f = c.forwards ?? []
  const containers = all.map((x) => ({ name: x.name, off: !!x.stopped, ways: f.filter((w) => w.to === x.address) })).filter((x) => x.ways.length)
  return { containers, closed: all.length - containers.length, others: f.filter((w) => !all.some((x) => x.address === w.to)).length }
}

/** The name and the address to show for a device that used traffic. */
export function user(d: UsageDevice, clients: Client[], c: Pick<Config, 'containers' | 'wireguard'>): { name: string; address: string } {
  const known = clients.find((x) => d.mac && x.mac === d.mac) ?? clients.find((x) => !d.mac && d.addresses?.includes(x.ip))
  const address = known?.ip ?? d.addresses?.findLast((a) => !a.includes(':')) ?? d.addresses?.at(-1) ?? d.mac ?? ''
  return { address, name: (known && nameOf(known, c.containers)) || c.containers?.find((x) => x.address === address)?.name || c.wireguard?.flatMap((w) => w.peers ?? []).find((p) => p.address === address)?.name || '' }
}

/** For how many days the router keeps its statistics. */
export const keeps = (c: Pick<Config, 'statistics_days'>) => c.statistics_days || 30

/** Up to a day in hours, then what is kept: a week, a month, and everything. */
export const spans = (short: number[], days: number) => [...short, ...[7, 30].filter((n) => n < days), ...(days > 1 ? [days] : [])].map((n, i) => (i < short.length ? n : n * 24))

/** The part of a history that a chart shows: the last hours, with their times. */
export function lastHours(h: { step: number; to: number }, values: (number | null)[], hours: number): { t: number; v: number | null }[] {
  const l = values.slice(-Math.round((hours * 3600) / h.step))
  return l.map((v, i) => ({ t: h.to - (l.length - 1 - i) * h.step, v }))
}

/** An SVG path, broken where nothing was measured. A value alone is a short line, so that it can be seen. */
export function path(points: { t: number; v: number | null }[], x: (t: number) => number, y: (v: number) => number): string {
  let d = '', open = false
  points.forEach((p, i) => {
    if (p.v === null) { open = false; return }
    d += `${open ? 'L' : 'M'}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`
    if (!open && (points[i + 1]?.v ?? null) === null) d += 'h1'
    open = true
  })
  return d
}
