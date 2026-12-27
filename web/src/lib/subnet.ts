// Addresses from a provider: which there are, which cannot be used and why, and
// what to write on a Proxmox VE host. SPDX-License-Identifier: AGPL-3.0-or-later
import { formatIP, parseIP, parsePrefix } from './ip.ts'
import { formatIP6, isUsual, parsePrefix6 } from './ip6.ts'
import { bridgeFor, cable, link6, linkFor, onCable, toGuests, toRouter, trouble6, type Keep, type NetFile } from './proxmox.ts'

export interface Block { first: number; last: number; bits: number; text: string }
/** routed: the host passes every address on to the router. bridge: the host has the
 * subnet on a bridge, and virtual machines take addresses. line: the provider's
 * gateway is inside the subnet, on the cable. */
export type Way = 'routed' | 'bridge' | 'line'
export type Role = 'router' | 'free' | 'network' | 'broadcast' | 'gateway' | 'host'
export interface Row { ip: string; role: Role }
export interface Plan {
  way: Way; blocks: Block[]
  /** The network file of the host, as it is now. */
  file: NetFile | null
  /** The router gets what arrives for the host's own address, but for the ports in keep. */
  share: boolean; keep: Keep
  /** The IPv6 subnet, or empty. */
  six: string
  /** Add a bridge for the networks behind the router. */
  lan?: boolean
}
const own = (p: Plan) => p.file?.uplink?.address ?? ''

const mask = (s: string) => { const n = parseIP(s); if (n === null) return null; const inv = 2 ** 32 - 1 - n; return Number.isInteger(Math.log2(inv + 1)) ? 32 - Math.log2(inv + 1) : null }
export const say = (first: number, bits: number) => `${formatIP(first)}/${bits}`

/** What somebody pasted: subnets as 203.0.113.40/29 or with a mask, and single addresses. */
export function parseBlocks(text: string): { blocks: Block[]; wrong: string[]; six: string; badSix: string[]; moved: string[] } {
  const wrong: string[] = [], moved: string[] = [], blocks: Block[] = []
  const badSix: string[] = []
  let six = ''
  const words = text.replace(/([\da-f:])\s*\/\s*(\d)/gi, '$1/$2').replace(/(\d+(?:\.\d+){3})\s+(255(?:\.\d+){3})/g, '$1/$2').split(/[\s,;]+/).filter(Boolean)
  for (const w of words) {
    if (/^[0-9a-f:]*:[0-9a-f:]*(\/\d+)?$/i.test(w)) {
      const p = parsePrefix6(w), s = p && p.bits >= 32 && p.bits <= 64 && isUsual(p.ip) ? `${formatIP6(p.first)}/${p.bits}` : ''
      if (!s || (six && six !== s)) badSix.push(w)
      else { six = s; if (p!.ip !== p!.first) moved.push(s) }
      continue
    }
    const [a = '', b = '32', more] = w.split('/')
    const bits = b.includes('.') ? mask(b) : /^\d{1,2}$/.test(b) ? Number(b) : null
    const p = more === undefined && bits !== null ? parsePrefix(`${a}/${bits}`) : null
    if (!p || p.bits < 20) { wrong.push(w); continue }
    if (p.ip !== p.first) moved.push(say(p.first, p.bits))
    if (blocks.some((x) => x.first <= p.first && p.last <= x.last)) continue
    for (let i = blocks.length; i--;) if (p.first <= blocks[i]!.first && blocks[i]!.last <= p.last) blocks.splice(i, 1)
    blocks.push({ first: p.first, last: p.last, bits: p.bits, text: say(p.first, p.bits) })
  }
  return { blocks, wrong, six, badSix, moved }
}

const inside = (n: number, range: string) => { const p = parsePrefix(range)!; return n >= p.first && n <= p.last }
/** Why nobody on the internet reaches this address. */
export function notPublic(n: number): 'private' | 'shared' | 'example' | 'special' | '' {
  if (['10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16'].some((r) => inside(n, r))) return 'private'
  if (inside(n, '100.64.0.0/10')) return 'shared'
  if (['192.0.2.0/24', '198.51.100.0/24', '203.0.113.0/24'].some((r) => inside(n, r))) return 'example'
  return ['0.0.0.0/8', '127.0.0.0/8', '169.254.0.0/16', '224.0.0.0/3'].some((r) => inside(n, r)) ? 'special' : ''
}

/** On the provider's cable, the address that the router has itself: the first that is free. */
function routerIP(p: Plan): number | null {
  for (const b of p.blocks) for (const r of rowsOf(p, b)) if (r.role === 'free') return parseIP(r.ip)
  return null
}
function rowsOf(p: Plan, b: Block): Row[] {
  const host = parseIP(own(p)), gateway = parseIP(p.file?.uplink?.gateway ?? ''), out: Row[] = []
  for (let n = b.first; n <= b.last; n++) {
    // A /31 has only two ends, and a single address nothing around it.
    const ends = p.way !== 'routed' && b.bits <= 30
    const role: Role = n === host ? 'host' : ends && n === b.first ? 'network' : ends && n === b.last ? 'broadcast'
      : p.way === 'line' ? (n === gateway ? 'gateway' : 'free') : p.way === 'bridge' && b.bits <= 30 && n === b.first + 1 ? 'gateway' : 'free'
    out.push({ ip: formatIP(n), role })
  }
  return out
}
/** Every address, with what it is for. */
export function rows(p: Plan): Row[] {
  const mine = p.way === 'line' ? routerIP(p) : null
  return p.blocks.flatMap((b) => rowsOf(p, b)).map((r) => (mine !== null && r.ip === formatIP(mine) ? { ...r, role: 'router' as const } : r))
}

/** The addresses besides the host's own, if that is one of them alone. */
export const extra = (p: Plan) => p.blocks.filter((b) => !(b.bits === 32 && formatIP(b.first) === own(p))).map((b) => b.text)

/** The IPv6 subnet, if the host can pass it on. */
export const six = (p: Plan) => (p.way !== 'line' && p.file?.uplink && !trouble6(p.file, p.six) ? p.six : '')

/** What is still missing before the file can be written. */
export function missing(p: Plan): 'file' | 'address' | 'blocks' | 'inside' | '' {
  const up = p.file?.uplink
  if (!up) return 'file'
  if (p.way === 'routed') return ''
  if (!up.address) return 'address'
  if (!extra(p).length && !(p.way === 'bridge' && six(p))) return 'blocks'
  const list = rows(p)
  return p.way === 'line' && ![up.address, up.gateway].every((x) => list.some((r) => r.ip === x)) ? 'inside' : ''
}
/** The new /etc/network/interfaces of the host. */
export const interfaces = (p: Plan) => (p.way === 'line' ? onCable(p.file!) : p.way === 'bridge' ? toGuests(p.file!, extra(p), six(p)) : toRouter(p.file!, extra(p), p.share, p.keep, six(p), p.lan))

/** The settings of the router's internet connection. With the addresses passed on
 * to it, they stay the same whatever is added later. */
export function wan(p: Plan): { address: string; gateway: string; bridge: string } | null {
  if (p.way === 'bridge' || !p.file) return null
  if (p.way === 'routed') { const l = linkFor(p.file); return { address: `${l.router}/30`, gateway: l.host, bridge: bridgeFor(p.file) } }
  const me = routerIP(p)
  return me === null ? null : { address: `${formatIP(me)}/${p.blocks.find((b) => me >= b.first && me <= b.last)!.bits}`, gateway: p.file.uplink!.gateway, bridge: cable(p.file) }
}
/** The same for IPv6. */
export const wan6 = (p: Plan) => (p.way === 'routed' && six(p) ? { prefix: six(p), address: `${link6.router}/64`, gateway: link6.host } : null)
/** What the router should know: everything that reaches it. */
export const watched = (p: Plan) => (p.way === 'bridge' ? [] : extra(p))
