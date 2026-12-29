// The network file of a Proxmox VE host, /etc/network/interfaces: reads the one
// that somebody has, and gives it back with what the router needs. Every other
// line stays as it was. SPDX-License-Identifier: AGPL-3.0-or-later
import { contains6, formatIP6, parseIP6, parsePrefix6, type Prefix6 } from './ip6.ts'
import { formatIP, overlap, parseIP, parsePrefix, type Prefix } from './ip.ts'

/** The way out of the host. address is empty if DHCP gives it. */
export interface Uplink { name: string; address: string; bits: number; gateway: string; bridge: boolean }
/** A route the file adds at each start: where it sends, on which bridge, and whether
 * it points at a next hop (a gateway route, not a machine's own address). */
export interface Route extends Prefix { bridge: string; gateway: boolean }
export interface NetFile {
  /** As it was pasted, without a prompt of the terminal. */
  pasted: string
  /** Without what this tool added before. */
  lines: string[]
  uplink: Uplink | null
  /** Its way out over IPv6. fixed is false if that comes from router advertisements or DHCP. */
  six: { name: string; address: string; gateway: string; fixed: boolean } | null
  /** Every IPv6 address in the file, with its interface. */
  ranges6: { name: string; prefix: Prefix6 }[]
  names: string[]
  /** Bridges without a network card and an address. */
  lonely: string[]
  ranges: Prefix[]
  /** Addresses the host already routes to a machine, with their bridge: up/post-up
   * lines with "ip route add/replace", "ip r a" or "route add". Not the tool's own. */
  routes: Route[]
  /** up/post-up lines that name an interface the file does not have: a route to a
   * "dev X" (kind "route", fails at each start) or a firewall rule with "-o X" (kind
   * "rule", matches nothing until X appears). Not a device the file makes itself. */
  badDev: { line: string; dev: string; kind: 'route' | 'rule' }[]
  /** The file pulls in others with "source" or "source-directory", so what they hold
   * is not seen here. */
  included: boolean
  /** What this tool added before: it can be pasted again to add an address. */
  before: { name: string; way: 'routed' | 'bridge'; extras: string[]; six: string; keep: string; share: boolean } | null
  /** Rules that send ports elsewhere already. */
  forwards: string[]
  /** Lines at the start that belong to nothing: the file is not whole. */
  strange: string[]
}
/** Ports of its own address that the host keeps. */
export interface Keep { tcp: string[]; udp: string[] }

const starts = /^\s*(auto|allow-\S+|iface|mapping|source|source-directory|no-auto-down|no-scripts|rename)\b/
const ours = /\bproto 84\b|\bto-router\b/
interface Stanza { head: string[]; at: number; end: number }

// Only lines that run at start count: "down" lines take routes away again.
const upLine = /^\s*(?:up|pre-up|post-up)\s+(.*\S)\s*$/
const bitsOfMask = (m: string) => { const n = parseIP(m); if (n === null) return null; const inv = 2 ** 32 - n; return Number.isInteger(Math.log2(inv)) ? 32 - Math.log2(inv) : null }
// "a && b", "a || b" and "a ; b" are two commands, not one.
const subCommands = (cmd: string) => cmd.split(/\s*(?:&&|\|\||;)\s*/).filter(Boolean)
const prog = (cmd: string) => (cmd.split(/\s+/)[0] ?? '').replace(/^.*\//, '')
/** One "ip route add/replace …" or "route add …" command to a prefix, or null. A full
 * path ("/sbin/ip"), the "-4" family and "ip r a" are taken; the IPv6 forms ("ip -6
 * route …") are left out, as they are not handled here. */
function parseRoute(cmd: string): Route | null {
  const w = cmd.replace(/\s+#.*$/, '').split(/\s+/)
  let dest = '', bits: number | null = null, gateway = false, bridge = '', i: number
  if (prog(cmd) === 'ip') {
    let j = 1
    if (w[1] === '-6') return null
    if (w[1] === '-4') j = 2
    if (!/^(route|ro|r)$/.test(w[j] ?? '') || !/^(add|a|append|replace|change)$/.test(w[j + 1] ?? '')) return null
    dest = w[j + 2] ?? ''
    for (i = j + 3; i < w.length; i++) { if (w[i] === 'via') gateway = true; else if (w[i] === 'dev') bridge = w[i + 1] ?? '' }
  } else if (prog(cmd) === 'route' && w[1] === 'add') {
    i = 2
    if (w[i] === '-host') { bits = 32; i++ } else if (w[i] === '-net') i++
    dest = w[i] ?? ''; i++
    for (; i < w.length; i++) { if (w[i] === 'netmask') bits = bitsOfMask(w[i + 1] ?? ''); else if (w[i] === 'gw') gateway = true; else if (w[i] === 'dev') bridge = w[i + 1] ?? '' }
  } else return null
  const p = parsePrefix(dest.includes('/') ? dest : `${dest}/${bits ?? 32}`)
  return p ? { ...p, bridge, gateway } : null
}
/** A set of addresses as the fewest subnets, each the start and a length: a single
 * address as itself, a whole block as "203.0.113.72/30". */
function asBlocks(ns: number[]): string[] {
  const s = [...new Set(ns)].sort((a, b) => a - b), out: string[] = []
  let i = 0
  while (i < s.length) {
    const first = s[i]!
    let last = first
    while (i + 1 < s.length && s[i + 1] === last + 1) { i++; last = s[i]! }
    for (let a = first; a <= last;) {
      let size = 1
      while (a % (size * 2) === 0 && a + size * 2 - 1 <= last) size *= 2
      out.push(size === 1 ? formatIP(a) : `${formatIP(a)}/${32 - Math.log2(size)}`)
      a += size
    }
    i++
  }
  return out
}

function stanzas(lines: string[]): Stanza[] {
  const out: Stanza[] = []
  lines.forEach((l, i) => {
    if (starts.test(l)) out.push({ head: l.trim().split(/\s+/), at: i, end: i + 1 })
    else if (out.length && l.trim() && !l.trim().startsWith('#')) out.at(-1)!.end = i + 1
  })
  return out
}

export function readFile(text: string): NetFile | null {
  let lines = text.replaceAll('\r', '').split('\n').map((l) => l.trimEnd())
  // Copied from a terminal, the prompt comes with it.
  const prompt = /^\S+@\S+[:~ ].*[#$](\s|$)/
  lines = lines.filter((l) => !prompt.test(l))
  if (!lines.some((l) => starts.test(l))) return null
  const pasted = lines.join('\n'), first = lines.findIndex((l) => starts.test(l))
  const strange = lines.slice(0, first).filter((l) => l.trim() && !l.trim().startsWith('#'))
  let before: NetFile['before'] = null
  for (const s of stanzas(lines)) {
    const body = lines.slice(s.at + 1, s.end)
    if (s.head[0] !== 'iface' || !body.some((l) => ours.test(l))) continue
    const all = body.join('\n'), name = s.head[1]!
    const kept = (p: string) => [...all.matchAll(new RegExp(`-p ${p} -m multiport --dports (\\S+) -j RETURN`, 'g'))].flatMap((m) => m[1]!.split(',').map((x) => x.replace(':', '-')))
    before = { name, way: /\bMASQUERADE\b/.test(all) ? 'routed' : 'bridge', share: /\bDNAT\b/.test(all), keep: [...kept('tcp'), ...kept('udp').map((x) => `${x}/udp`)].join(', '), six: /ip -6 route replace (\S+) .*proto 84/.exec(all)?.[1] ?? '', extras: [...all.matchAll(/ip route replace (\S+) .*proto 84/g)].map((m) => m[1]!) }
    // Addresses of a subnet on the bridge itself: 203.0.113.41/29 is of 203.0.113.40/29.
    for (const m of all.matchAll(/^\s*address (\S+)/gm)) { const p = parsePrefix(m[1]!); if (p && p.bits < 32 && !links.some((l) => overlap(p, parsePrefix(l)!))) before.extras.unshift(`${formatIP(p.first)}/${p.bits}`) }
    let from = s.at
    for (let i = from - 1; i >= 0 && (/^\s*(auto|allow-\S+)\b/.test(lines[i]!) && lines[i]!.includes(name) || lines[i]!.startsWith('# Router:')); i--) from = i
    const rest = lines.slice(from, s.at).filter((l) => /^\s*(auto|allow-\S+)\b/.test(l)).map((l) => l.split(/\s+/).filter((w) => w !== name).join(' ')).filter((l) => l.includes(' '))
    lines.splice(from, s.end - from, ...rest)
    break
  }
  while (lines.length && !lines.at(-1)!.trim()) lines.pop()
  let uplink: Uplink | null = null, six: NetFile['six'] = null
  const names: string[] = [], lonely: string[] = [], ranges: Prefix[] = [], ranges6: NetFile['ranges6'] = []
  for (const s of stanzas(lines)) {
    if (s.head[0] !== 'iface') { if (/^(auto|allow-)/.test(s.head[0]!)) names.push(...s.head.slice(1)); continue }
    const name = s.head[1] ?? '', body = lines.slice(s.at + 1, s.end).map((l) => l.trim().split(/\s+/))
    names.push(name)
    const get = (k: string) => body.find((w) => w[0] === k)?.slice(1).join(' ') ?? ''
    if ((get('bridge-ports') || get('bridge_ports')) === 'none' && !get('address') && !lonely.includes(name)) lonely.push(name)
    if (s.head[2] === 'inet6') {
      const mine: Prefix6[] = []
      for (const w of body.filter((x) => x[0] === 'address')) { const [a, b] = (w[1] ?? '').split('/'), p = parsePrefix6(`${a}/${b ?? (get('netmask') || 128)}`); if (p) mine.push(p) }
      ranges6.push(...mine.map((prefix) => ({ name, prefix })))
      const fixed = s.head[3] === 'static'
      if (!six && (fixed ? get('gateway') && mine[0] : /^(auto|dhcp)$/.test(s.head[3] ?? ''))) six = { name, address: mine[0] ? `${formatIP6(mine[0].ip)}/${mine[0].bits}` : '', gateway: get('gateway'), fixed }
      continue
    }
    const own: Prefix[] = []
    for (const w of body.filter((x) => x[0] === 'address')) {
      const [a = '', b] = (w[1] ?? '').split('/'), m = b ?? get('netmask')
      const bits = m.includes('.') ? 32 - Math.log2(2 ** 32 - parseIP(m)!) : Number(m || 32), p = parsePrefix(`${a}/${bits}`)
      if (p) own.push(p)
    }
    ranges.push(...own)
    const gateway = get('gateway'), ports = get('bridge-ports') || get('bridge_ports')
    if (s.head[2] === 'inet' && !uplink && (parseIP(gateway) !== null && own.length || s.head[3] === 'dhcp')) {
      uplink = { name, address: own[0] ? formatIP(own[0].ip) : '', bits: own[0]?.bits ?? 32, gateway, bridge: ports !== '' && ports !== 'none' }
    }
  }
  const routes: Route[] = [], badDev: NetFile['badDev'] = [], known = new Set(names)
  // Devices the file makes itself (e.g. "ip link add dummy0 type dummy") are no fault.
  for (const l of lines) { const m = upLine.exec(l); if (m) for (const a of m[1]!.matchAll(/\bip\s+(?:-\S+\s+)?link\s+add\s+(?:link\s+\S+\s+)?(?:name\s+)?(\S+)/g)) known.add(a[1]!) }
  const note = (line: string, dev: string, kind: 'route' | 'rule') => { if (!known.has(dev) && !badDev.some((b) => b.line === line && b.dev === dev)) badDev.push({ line, dev, kind }) }
  for (const l of lines) {
    if (ours.test(l)) continue
    const m = upLine.exec(l)
    if (!m) continue
    const line = l.trim()
    for (const sub of subCommands(m[1]!.replace(/\s+#.*$/, ''))) {
      const r = parseRoute(sub)
      if (r) { routes.push(r); if (r.bridge) note(line, r.bridge, 'route'); continue }
      // iptables accepts an "-o" interface that is not there yet; the wildcard "fwbr+" always does.
      if (/^(ip6?tables|nft)$/.test(prog(sub))) for (const d of sub.matchAll(/(?:^|\s)-o\s+(\S+)/g)) if (!d[1]!.endsWith('+')) note(line, d[1]!, 'rule')
    }
  }
  const included = lines.some((l) => /^\s*source(-directory)?\s+\S/.test(l) && !l.trimStart().startsWith('#'))
  return { pasted, lines, uplink, six, ranges6, names, lonely, ranges, routes, badDev, included, before, strange, forwards: lines.filter((l) => !l.trim().startsWith('#') && /\bDNAT\b|\bREDIRECT\b/.test(l) && !/^\s*(post-)?down\b/.test(l)).map((l) => l.trim()) }
}

/** With the files that this one names with "source", pasted next to it. What they
 * have counts for every check and for free names, but it never goes into the new
 * file: there it would be twice, and the second copy fails at each start. */
export function alongside(f: NetFile, text: string): NetFile {
  const other = readFile(text), all = other && readFile([...f.lines, ...other.lines].join('\n'))
  if (!other || !all) return f
  const { names, ranges, ranges6, routes, badDev } = all, forwards = [...new Set(all.forwards)]
  // A bridge that is in both can have its address or its cable over there.
  const lonely = [...f.lonely.filter((x) => !other.names.includes(x)), ...other.lonely.filter((x) => !f.names.includes(x))]
  return { ...f, names, ranges, ranges6, routes, badDev, forwards, lonely, included: false }
}

/** Ports as somebody writes them: "22, 8006, 51820/udp". */
export function parseKeep(text: string): { keep: Keep; wrong: string[] } {
  const keep: Keep = { tcp: [], udp: [] }, wrong: string[] = []
  for (const w of text.split(/[\s,;]+/).filter(Boolean)) {
    const m = /^(\d{1,5})(?:[-:](\d{1,5}))?(?:\/(tcp|udp))?$/i.exec(w), a = Number(m?.[1]), b = Number(m?.[2] ?? a)
    if (!m || a < 1 || b > 65535 || a > b) wrong.push(w)
    else keep[(m[3]?.toLowerCase() ?? 'tcp') as 'tcp' | 'udp'].push(b > a ? `${a}:${b}` : String(a))
  }
  return { keep, wrong }
}

const links = ['172.31.255.0/30', '172.30.255.0/30', '10.255.255.0/30', '192.168.255.0/30']
/** A private range between host and router that the host does not use yet. */
export function linkFor(f: NetFile): { net: string; host: string; router: string } {
  const net = links.find((l) => !f.ranges.some((r) => r.bits > 0 && overlap(r, parsePrefix(l)!))) ?? links[0]!, n = parsePrefix(net)!.first
  return { net, host: formatIP(n + 1), router: formatIP(n + 2) }
}
/** The bridge to the router: the one from before, or the first free name. */
export function bridgeFor(f: NetFile): string {
  if (f.before) return f.before.name
  for (let i = 0; ; i++) if (!f.names.includes(`vmbr${i}`) && !(i === 0 && f.uplink && !f.uplink.bridge)) return `vmbr${i}`
}

// "ifreload" runs these lines again each time. So each must do no harm twice, and
// take away what it did before.
const once = (table: string, chain: string, rule: string, how = '-A') => `iptables -t ${table} -C ${chain} ${rule} 2>/dev/null || iptables -t ${table} ${how} ${chain} ${rule}`
const some = <T>(l: T[], n: number): T[][] => (l.length ? [l.slice(0, n), ...some(l.slice(n), n)] : [])
// While a virtual machine is on the bridge, "ifreload" does not run the lines for
// taking it down. So the rules are in chains of their own, emptied each time.
const chains = [['PREROUTING', 'to-router'], ['POSTROUTING', 'from-router']] as const
const emptied = chains.map(([, c]) => `iptables -t nat -N ${c} 2>/dev/null || iptables -t nat -F ${c}`)
const stanza = (note: string, name: string, addresses: string[], up: string[], down: string[]) => [
  '', `# Router: ${note}`, `auto ${name}`, `iface ${name} inet static`, ...addresses.map((a) => `\taddress ${a}`), '\tbridge-ports none', '\tbridge-stp off', '\tbridge-fd 0',
  ...up.map((x) => `\tpost-up ${x}`), ...down.map((x) => `\tpost-down ${x}`),
]
const forwarding = (up: Uplink, extras: string[]) => ['echo 1 > /proc/sys/net/ipv4/ip_forward', ...(extras.length ? [`echo 1 > /proc/sys/net/ipv4/conf/${up.name}/proxy_arp`] : [])]

/** The IPv6 subnet that the host has now, if the provider sends it to the host: then a router can get it. */
export function subnet6(f: NetFile): string {
  const p = f.six?.fixed ? parsePrefix6(f.six.address) : null, g = parseIP6(f.six?.gateway ?? '')
  if (f.before?.six) return f.before.six
  return p && p.bits <= 64 && g !== null && !contains6(p, g) ? `${formatIP6(p.first)}/${p.bits}` : ''
}
/** Why this IPv6 subnet cannot be passed on. auto: the host needs a fixed address.
 * cable: the provider's gateway is one of its addresses, so it is not sent to the host. */
export function trouble6(f: NetFile, six: string): 'auto' | 'cable' | '' {
  const p = parsePrefix6(six), g = parseIP6(f.six?.gateway ?? '')
  return !p || !f.six ? '' : !f.six.fixed ? 'auto' : g !== null && contains6(p, g) ? 'cable' : ''
}
/** The private link between host and router. Some routers, such as pfSense, take
 * no address that begins with fe80 there. */
export const link6 = { host: 'fd5f:41c5:9e07::1', router: 'fd5f:41c5:9e07::2' }
/** What virtual machines without a router get as gateway. */
export const guest6 = 'fe80::1'

/** The host keeps only one address of the subnet on its way out: with the whole
 * subnet there, it would look for the other addresses at the provider. The first
 * one is for the router. */
function host6(f: NetFile, six: string, first: boolean): string[] {
  const p = parsePrefix6(six), up = f.uplink!, out = [...f.lines]
  // Taken out again: with only one address left there, the host would send what
  // comes for the others back to the provider, and some block a server for that.
  const was = p ? null : parsePrefix6(f.before?.six ?? '')
  if (was) return out.map((l) => l.replace(/^(\s*address\s+)(\S+)\/128$/, (all, k: string, a: string) => { const n = parseIP6(a); return n !== null && contains6(was, n) ? `${k}${a}/${Math.max(was.bits, 64)}` : all }))
  if (!p) return out
  if (!f.six) {
    const at = stanzas(f.lines).find((s) => s.head[0] === 'iface' && s.head[1] === up.name && s.head[2] === 'inet')!
    out.splice(at.end, 0, '', `iface ${up.name} inet6 static`, `\taddress ${formatIP6(p.first + 2n)}/128`, '\tgateway fe80::1')
    return out
  }
  for (const s of stanzas(f.lines).filter((x) => x.head[0] === 'iface' && x.head[1] === f.six!.name && x.head[2] === 'inet6').reverse()) {
    const mask = f.lines.slice(s.at + 1, s.end).findIndex((l) => /^\s*netmask\s/.test(l))
    let mine = false
    for (let i = s.at + 1; i < s.end; i++) {
      const m = /^(\s*address\s+)([^\s/]+)/.exec(f.lines[i]!), a = m && parseIP6(m[2]!)
      if (!m || a === null || !contains6(p, a!)) continue
      out[i] = `${m[1]}${first && a === p.first + 1n ? formatIP6(p.first + 2n) : m[2]}/128`; mine = true
    }
    if (mine && mask >= 0) out.splice(s.at + 1 + mask, 1)
  }
  return out
}
// The first line is there without a subnet, too: it takes an earlier one away.
const pass6 = (name: string, six: string, host: string, via: string) => [`ip -6 route flush dev ${name} proto 84 2>/dev/null || true`, ...(six ? ['echo 1 > /proc/sys/net/ipv6/conf/all/forwarding', `ip -6 addr replace ${host}/64 dev ${name} nodad`, `ip -6 route replace ${six}${via} dev ${name} proto 84`] : [])]

/** A bridge without a cable that is not from here: the networks of a router can be on it. */
export const inner = (f: NetFile) => f.lonely.find((x) => x !== f.uplink?.name) ?? ''
/** The name for a new one. */
export function lanFor(f: NetFile): string {
  for (let i = 0; ; i++) if (!f.names.includes(`vmbr${i}`) && `vmbr${i}` !== bridgeFor(f) && !(i === 0 && f.uplink && !f.uplink.bridge)) return `vmbr${i}`
}
const lanBridge = (f: NetFile) => { const n = lanFor(f); return ['', '# The networks behind the router are on this bridge', `auto ${n}`, `iface ${n} inet manual`, '\tbridge-ports none', '\tbridge-stp off', '\tbridge-fd 0', '\tbridge-vlan-aware yes', '\tbridge-vids 2-4094'] }

/** The host sends every extra address on to the router and, with share, also the
 * ports of its own address, except those that it keeps. */
export function toRouter(f: NetFile, extras: string[], share: boolean, keep: Keep, six = '', lan = false): string {
  const up = f.uplink!, name = bridgeFor(f), link = linkFor(f)
  // A device behind the router may ask for the host's address, too. With DHCP it
  // is not known, and only what comes from outside is sent on.
  const mine = up.address ? `-d ${up.address}` : `-i ${up.name} -m addrtype --dst-type LOCAL`, zone = '-i fwbr+ -j CT --zone 1'
  const nat = (chain: string, rule: string) => `iptables -t nat -A ${chain} ${rule}`
  const returns = (['tcp', 'udp'] as const).flatMap((p) => some(keep[p], 7).map((l) => nat('to-router', `-p ${p} -m multiport --dports ${l.join(',')} -j RETURN`)))
  return [...host6(f, six, true), ...(lan && !inner(f) ? lanBridge(f) : []), ...stanza('its WAN is on this bridge', name, [`${link.host}/30`], [
    ...forwarding(up, extras), ...emptied, ...chains.map(([from, to]) => once('nat', from, `-j ${to}`)),
    nat('from-router', `-s ${link.net} -o ${up.name} -j MASQUERADE`),
    ...(share ? [...returns, ...['tcp', 'udp'].map((p) => nat('to-router', `${mine} -p ${p} -j DNAT --to-destination ${link.router}`)), nat('from-router', `-s ${link.net} -d ${link.router} -o ${name} -j MASQUERADE`)] : []),
    once('raw', 'PREROUTING', zone, '-I'),
    `ip route flush dev ${name} proto 84`, ...extras.map((x) => `ip route replace ${x} via ${link.router} dev ${name} proto 84`), ...pass6(name, six, link6.host, ` via ${link6.router}`),
  ], [...chains.flatMap(([from, to]) => [`iptables -t nat -D ${from} -j ${to}`, `iptables -t nat -F ${to}`, `iptables -t nat -X ${to}`]), `iptables -t raw -D PREROUTING ${zone}`]), ''].join('\n')
}

/** The host is the gateway of a bridge with your addresses. */
export function toGuests(f: NetFile, extras: string[], six = ''): string {
  const up = f.uplink!, name = bridgeFor(f), all = extras.map((x) => parsePrefix(x)!)
  const nets = all.filter((p) => p.bits <= 30), single = all.filter((p) => p.bits > 30)
  return [...host6(f, six, false), ...stanza('virtual machines with public addresses are on this bridge', name, [...nets.map((p) => `${formatIP(p.first + 1)}/${p.bits}`), ...(single.length || !nets.length ? [`${up.address}/32`] : [])], [
    ...forwarding(up, extras), ...emptied, `ip route flush dev ${name} proto 84`, ...single.map((p) => `ip route replace ${formatIP(p.first)}/${p.bits} dev ${name} proto 84`), ...pass6(name, six, guest6, ''),
  ], []), ''].join('\n')
}

/** The bridge that the provider's cable is on. */
export const cable = (f: NetFile) => (f.uplink?.bridge ? f.uplink.name : f.names.includes('vmbr0') ? bridgeFor(f) : 'vmbr0')
/** The host's address moves from its network card to a bridge, on which the
 * router is, too. Nothing changes if it is on a bridge already. */
export function onCable(f: NetFile): string {
  const up = f.uplink!
  if (up.bridge) return [...f.lines, ''].join('\n')
  const name = cable(f), out = [...f.lines]
  const mine = stanzas(f.lines).filter((s) => s.head[0] === 'iface' && s.head[1] === up.name)
  for (const s of mine.reverse()) {
    const body = out.slice(s.at + 1, s.end).map((l) => l.replaceAll(new RegExp(`(\\bdev|-[io]) ${up.name.replaceAll('.', '\\.')}(?=\\s|$)`, 'g'), `$1 ${name}`))
    const main = s.head[2] === 'inet'
    out.splice(s.at, s.end - s.at, ...(main ? [`iface ${up.name} inet manual`, '', `auto ${name}`] : []), `iface ${name} ${s.head.slice(2).join(' ')}`, ...body, ...(main ? [`\tbridge-ports ${up.name}`, '\tbridge-stp off', '\tbridge-fd 0'] : []))
  }
  return [...out, ''].join('\n')
}

/** Extra addresses that the host has or uses itself, outside of what this tool wrote. */
export const taken = (f: NetFile, extras: string[], six = '') => {
  const p = parsePrefix6(six), sixes = p ? f.ranges6.filter((r) => r.name !== f.six?.name && contains6(p, r.prefix.ip)).map((r) => formatIP6(r.prefix.ip)) : []
  const l = extras.map((x) => parsePrefix(x)!)
  return [...sixes, ...new Set(f.ranges.filter((r) => formatIP(r.ip) !== f.uplink?.address && l.some((x) => r.ip >= x.first && r.ip <= x.last)).map((r) => formatIP(r.ip)))]
}
/** Addresses a machine already reaches through a route in the file that fall in what
 * you would send to the router. Each address is weighed on its own against the most
 * specific route the file has for it. lose: our route is as specific or more, so it
 * takes the address over and the machine there stops getting it. miss: the file has a
 * more specific route, so the address stays with the machine there and the new setup
 * never gets it. Gateway routes (a via/gw next hop), a broad route to the uplink card
 * when that is not a bridge, and the host's own address are not machines, and are left
 * out. The addresses are joined into the fewest subnets. */
export function routed(f: NetFile, extras: string[]): { lose: { ip: string; bridge: string }[]; miss: { ip: string; bridge: string }[] } {
  const blocks = extras.map((x) => parsePrefix(x)).filter((x): x is Prefix => x !== null)
  // A route that points at a machine, not at a gateway or at the uplink network card.
  const real = f.routes.filter((r) => !r.gateway && !(r.bridge === f.uplink?.name && !f.uplink?.bridge))
  const loseBy = new Map<string, number[]>(), missBy = new Map<string, number[]>()
  for (const b of blocks) {
    if (!real.some((r) => r.first <= b.last && b.first <= r.last)) continue
    for (let a = b.first; a <= b.last; a++) {
      if (formatIP(a) === f.uplink?.address) continue
      let best: Route | null = null
      for (const r of real) if (a >= r.first && a <= r.last && (!best || r.bits > best.bits)) best = r
      if (!best) continue
      const map = best.bits > b.bits ? missBy : loseBy
      map.set(best.bridge, [...(map.get(best.bridge) ?? []), a])
    }
  }
  const out = (m: Map<string, number[]>) => [...m].map(([bridge, ns]) => ({ ip: asBlocks(ns).join(', '), bridge }))
  return { lose: out(loseBy), miss: out(missBy) }
}
/** A plain file, for a server that is not there yet. */
export const plainFile = (port: string, address: string, gateway: string) => `auto lo\niface lo inet loopback\n\nauto ${port}\niface ${port} inet static\n\taddress ${address}/32\n\tgateway ${gateway}\n`

/** What changes from one file to another, line by line. */
export function changes(from: string, to: string): { mark: '+' | '-' | ''; text: string }[] {
  const cut = (x: string) => { const l = x.replaceAll('\r', '').split('\n').map((y) => y.trimEnd()); while (l.length && !l.at(-1)) l.pop(); return l }
  const a = cut(from), b = cut(to), n = a.map(() => b.map(() => 0)), at = (i: number, j: number) => n[i]?.[j] ?? 0
  for (let i = a.length; i--;) for (let j = b.length; j--;) n[i]![j] = a[i] === b[j] ? at(i + 1, j + 1) + 1 : Math.max(at(i + 1, j), at(i, j + 1))
  const out: { mark: '+' | '-' | ''; text: string }[] = []
  let i = 0, j = 0
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) { out.push({ mark: '', text: b[j]! }); i++; j++ }
    else if (j === b.length || (i < a.length && at(i + 1, j) >= at(i, j + 1))) out.push({ mark: '-', text: a[i++]! })
    else out.push({ mark: '+', text: b[j++]! })
  }
  return out
}

/** On the host. It goes back to the old file by itself, unless somebody still gets in. */
export const commands = {
  save: 'cp /etc/network/interfaces /root/interfaces.before\nnano /etc/network/interfaces',
  apply: "systemd-run --collect --on-active=3min --timer-property=AccuracySec=1s --unit=network-undo sh -c 'cp /root/interfaces.before /etc/network/interfaces; ifreload -a' && ifreload -a",
  keep: 'systemctl stop network-undo.timer',
}
