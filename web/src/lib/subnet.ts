// Addresses from a provider: which there are, which cannot be used and why, and
// what to write on a Proxmox VE host. SPDX-License-Identifier: AGPL-3.0-or-later
import { formatIP, parseIP, parsePrefix } from './ip.ts'

export interface Block { first: number; last: number; bits: number; text: string }
/** routed: the host passes every address on to the router. bridge: the host has the
 * subnet on a bridge, and virtual machines take addresses. line: the provider's
 * gateway is inside the subnet, on the cable. */
export type Way = 'routed' | 'bridge' | 'line'
export type Role = 'router' | 'free' | 'network' | 'broadcast' | 'gateway' | 'host'
export interface Row { ip: string; role: Role }
export interface Plan { way: Way; host: string; gateway: string; port: string; blocks: Block[] }

const mask = (s: string) => { const n = parseIP(s); if (n === null) return null; const inv = 2 ** 32 - 1 - n; return Number.isInteger(Math.log2(inv + 1)) ? 32 - Math.log2(inv + 1) : null }
export const say = (first: number, bits: number) => `${formatIP(first)}/${bits}`

/** What somebody pasted: subnets as 203.0.113.40/29 or with a mask, and single addresses. */
export function parseBlocks(text: string): { blocks: Block[]; wrong: string[]; six: boolean; moved: string[] } {
  const wrong: string[] = [], moved: string[] = [], blocks: Block[] = []
  let six = false
  const words = text.replace(/(\d)\s*\/\s*(\d)/g, '$1/$2').replace(/(\d+(?:\.\d+){3})\s+(255(?:\.\d+){3})/g, '$1/$2').split(/[\s,;]+/).filter(Boolean)
  for (const w of words) {
    if (/^[0-9a-f:]*:[0-9a-f:]*(\/\d+)?$/i.test(w)) { six = true; continue }
    const [a = '', b = '32', more] = w.split('/')
    const bits = b.includes('.') ? mask(b) : /^\d{1,2}$/.test(b) ? Number(b) : null
    const p = more === undefined && bits !== null ? parsePrefix(`${a}/${bits}`) : null
    if (!p || p.bits < 20) { wrong.push(w); continue }
    if (p.ip !== p.first) moved.push(say(p.first, p.bits))
    if (blocks.some((x) => x.first <= p.first && p.last <= x.last)) continue
    for (let i = blocks.length; i--;) if (p.first <= blocks[i]!.first && blocks[i]!.last <= p.last) blocks.splice(i, 1)
    blocks.push({ first: p.first, last: p.last, bits: p.bits, text: say(p.first, p.bits) })
  }
  return { blocks, wrong, six, moved }
}

const inside = (n: number, range: string) => { const p = parsePrefix(range)!; return n >= p.first && n <= p.last }
/** Why nobody on the internet reaches this address. */
export function notPublic(n: number): 'private' | 'shared' | 'example' | 'special' | '' {
  if (['10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16'].some((r) => inside(n, r))) return 'private'
  if (inside(n, '100.64.0.0/10')) return 'shared'
  if (['192.0.2.0/24', '198.51.100.0/24', '203.0.113.0/24'].some((r) => inside(n, r))) return 'example'
  return ['0.0.0.0/8', '127.0.0.0/8', '169.254.0.0/16', '224.0.0.0/3'].some((r) => inside(n, r)) ? 'special' : ''
}

/** The address that the router has itself: the first that is free. */
export function routerIP(p: Plan): number | null {
  for (const b of p.blocks) for (const r of rowsOf(p, b)) if (r.role === 'free') return parseIP(r.ip)
  return null
}
function rowsOf(p: Plan, b: Block): Row[] {
  const host = parseIP(p.host), gateway = parseIP(p.gateway), out: Row[] = []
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
  const mine = p.way === 'bridge' ? null : routerIP(p)
  return p.blocks.flatMap((b) => rowsOf(p, b)).map((r) => (mine !== null && r.ip === formatIP(mine) ? { ...r, role: 'router' as const } : r))
}

/** The blocks without the host's own address, if that is one of them alone. */
const others = (p: Plan) => p.blocks.filter((b) => !(b.bits === 32 && formatIP(b.first) === p.host))
/** With one address only, the host shares it with the router. */
export const shared = (p: Plan) => p.way !== 'line' && !others(p).length
/** Between host and router, if they share an address. */
export const link = { host: '172.31.255.1', router: '172.31.255.2', net: '172.31.255.0/30' }

/** The routes to the extra addresses, as arguments of "ip route replace". */
export function routes(p: Plan): string[] {
  const me = routerIP(p)
  if (p.way === 'line' || shared(p) || me === null) return []
  if (p.way === 'bridge') return others(p).filter((b) => b.bits >= 31).map((b) => `${b.text} dev vmbr1`)
  const ip = formatIP(me)
  return [`${ip}/32 dev vmbr1`, ...others(p).filter((b) => b.text !== `${ip}/32`).map((b) => `${b.text} via ${ip} dev vmbr1`)]
}

/** /etc/network/interfaces of the Proxmox host. */
export function interfaces(p: Plan): string {
  const port = p.port || 'PORT', out = ['auto lo', 'iface lo inet loopback', '']
  const bridge = (name: string, ports: string, address: string[], more: string[] = []) => [`auto ${name}`, `iface ${name} inet static`, ...address.map((a) => `    address ${a}`), ...more.filter((x) => x.startsWith('gateway')).map((x) => `    ${x}`), `    bridge-ports ${ports}`, '    bridge-stp off', '    bridge-fd 0', ...more.filter((x) => !x.startsWith('gateway')).map((x) => `    ${x}`), '']
  if (p.way === 'line') {
    const b = p.blocks.find((x) => { const g = parseIP(p.gateway); return g !== null && g >= x.first && g <= x.last })
    return [...out, `iface ${port} inet manual`, '', ...bridge('vmbr0', port, [`${p.host}/${b?.bits ?? 32}`], [`gateway ${p.gateway}`])].join('\n')
  }
  out.push(`auto ${port}`, `iface ${port} inet static`, `    address ${p.host}/32`, `    gateway ${p.gateway}`, '')
  if (shared(p)) {
    const nat = `iptables -t nat -%s PREROUTING -i ${port} -p tcp -m multiport ! --dports 22,8006 -j DNAT --to-destination ${link.router}`, udp = `iptables -t nat -%s PREROUTING -i ${port} -p udp -j DNAT --to-destination ${link.router}`, snat = `iptables -t nat -%s POSTROUTING -s ${link.net} -o ${port} -j MASQUERADE`
    return [...out, ...bridge('vmbr1', 'none', [`${link.host}/30`], [...[snat, nat, udp].map((x) => `post-up ${x.replace('%s', 'A')}`), ...[snat, nat, udp].map((x) => `post-down ${x.replace('%s', 'D')}`)])].join('\n')
  }
  const addresses = p.way === 'bridge' ? [`${p.host}/32`, ...p.blocks.filter((b) => b.bits <= 30).map((b) => `${formatIP(b.first + 1)}/${b.bits}`)] : [`${p.host}/32`]
  return [...out, ...bridge('vmbr1', 'none', addresses, routes(p).map((r) => `post-up ip route replace ${r}`))].join('\n')
}

/** The settings of the router's internet connection. */
export function wan(p: Plan): { address: string; gateway: string; bridge: string } | null {
  if (p.way === 'bridge') return null
  if (shared(p)) return { address: `${link.router}/30`, gateway: link.host, bridge: 'vmbr1' }
  const me = routerIP(p)
  if (me === null) return null
  if (p.way === 'line') return { address: `${formatIP(me)}/${p.blocks.find((b) => me >= b.first && me <= b.last)!.bits}`, gateway: p.gateway, bridge: 'vmbr0' }
  return { address: `${formatIP(me)}/32`, gateway: p.host, bridge: 'vmbr1' }
}
/** What the router should watch: everything that is sent on to it. */
export const watched = (p: Plan) => (p.way === 'routed' ? others(p).map((b) => b.text) : [])
