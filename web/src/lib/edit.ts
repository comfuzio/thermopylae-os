// Operations on a configuration that touch more than one place. SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../texts.ts'
import { formatIP, isGateway, overlap, parseIP, parsePrefix } from './ip.ts'
import { against, describe, short, uses } from './ranges.ts'
import type { Config, Network, Rule, WAN, WireGuard } from './types.ts'

/** A configuration in which every list exists, so that forms can simply add to them. */
export type Draft = Config & Required<Pick<Config, 'through' | 'vpns' | 'groups' | 'rules' | 'lists' | 'forwards' | 'firewall' | 'dns' | 'packages' | 'updates' | 'containers' | 'disks' | 'controllers'>>
export const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v))
export const complete = (c: Config): Draft => ({ through: [], vpns: [], groups: [], rules: [], lists: [], forwards: [], firewall: [], dns: {}, packages: [], updates: {}, containers: [], disks: [], controllers: [], ...clone(c) })

export const portName = /^[a-z][a-z0-9_-]{0,11}$/
export const label = /^[a-z][a-z0-9_]{0,23}$/
/** An image with its registry. The same rule as imageRe in internal/config/containers.go; a Go test compares them. */
export const imageName = /^(localhost|[a-z0-9][a-z0-9-]*(\.[a-z0-9][a-z0-9-]*)+)(:[0-9]{1,5})?(\/[a-z0-9]+([._-]+[a-z0-9]+)*)+(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?(@sha256:[0-9a-f]{64})?$/
const reserved = /^(lo|br0|ifb.*|docker.*|podman.*|veth.*|tailscale.*|wt.*|zt.*|thm.*|tmp.*|ct-.*|wgs-.*|all|default|any|internet)$/
export const isReserved = (name: string) => reserved.test(name)

/** What rules call a WAN: its own name, or its port's. */
export const nameOf = (w: WAN) => w.name ?? w.port
/** A service of the provider, such as voice, and not the internet. */
export const isService = (w: WAN) => !!w.only?.length || !!w.dhcp?.routes
/** Everything a LAN port can carry, with its VLAN on this side. */
export const carried = (c: Draft) => [...vlans(c).map(({ name, vlan }) => ({ name, vlan })), ...c.through.map((x) => ({ name: x.name, vlan: x.as ?? x.vlan }))]
/** The networks that are VLANs, not those of containers on the router. */
export const vlans = (c: Config) => c.networks.filter((n) => n.kind !== 'containers')
/** What a WAN port brings, by name. */
export const onPort = (c: Draft, port: string) => ({ wans: c.wans.filter((w) => w.port === port).map(nameOf), through: c.through.filter((x) => x.port === port).map((x) => x.name) })
/** Nothing carries this any more. A port that had nothing else is disabled. */
export function unplug(c: Draft, name: string) {
  for (const p of c.ports) {
    if (p.network !== name && !p.tagged?.includes(name)) continue
    if (p.network === name) delete p.network
    p.tagged = p.tagged?.filter((x) => x !== name) ?? []
    if (!p.tagged.length) { delete p.tagged; p.role = p.network ? 'lan' : 'disabled' }
  }
}

/** Every way out of the router that a rule can name. */
export const exits = (c: Draft) => [...c.wans.map(nameOf), ...c.vpns.map((v) => v.name), ...c.groups.map((g) => g.name)]

/** The addresses of a WAN's subnets that can be used in addition to its own. The
 * same rule as Config.usable in internal/config/subnets.go. */
export function extras(w?: WAN): string[] {
  const own = w?.addressing === 'static' ? parsePrefix(w.address ?? '') : null, gateway = own ? w!.gateway : ''
  const out: string[] = []
  for (const s of w?.subnets ?? []) {
    const p = parsePrefix(s)
    if (!p) continue
    for (let x = p.first; x <= p.last; x++) {
      const edge = own && own.last - own.first > 1 && (x === own.first || x === own.last)
      if (x !== own?.ip && formatIP(x) !== gateway && !edge) out.push(formatIP(x))
    }
  }
  return out
}
/** What uses one of them: port forwards, and who goes out with it. */
export const usesOfAddress = (c: Draft, w: WAN, a: string) => ({
  forwards: c.forwards.filter((f) => f.wan === nameOf(w) && f.address === a),
  from: (w.outgoing ?? []).find((o) => o.address === a)?.from ?? [],
})
/** All of them that something uses. */
export const usedExtras = (c: Draft, w: WAN) => [...new Set([...(w.outgoing ?? []).map((o) => o.address), ...c.forwards.flatMap((f) => (f.wan === nameOf(w) && f.address ? [f.address] : []))])]
/** Lets these networks and devices go out with an address, and with no other of this WAN. */
export function sendOut(w: WAN, a: string, from: string[]) {
  const rest = (w.outgoing ?? []).filter((o) => o.address !== a).map((o) => ({ ...o, from: o.from.filter((x) => !from.includes(x)) })).filter((o) => o.from.length)
  const all = from.length ? [...rest, { address: a, from }].sort((x, y) => parseIP(x.address)! - parseIP(y.address)!) : rest
  if (all.length) w.outgoing = all
  else delete w.outgoing
}

/** Where something is used, in words. What is in use cannot be deleted: for
 * example, a VPN that disappears would send its networks to the open internet,
 * and a forward that loses its list would accept everyone. */
export function usesOfExit(c: Draft, name: string): string[] {
  return [
    ...c.vpns.filter((v) => v.via === name).map((v) => t.uses.vpn(v.name)),
    ...c.groups.filter((g) => g.members.some((m) => m.wan === name)).map((g) => t.uses.group(g.name)),
    ...c.rules.flatMap((r, i) => (r.via === name ? [t.uses.rule(i + 1)] : [])),
    ...c.forwards.flatMap((f) => (f.wan === name ? [t.uses.forward(f.port)] : [])),
    ...(c.wireguard ?? []).filter((w) => w.wans?.includes(name)).map((w) => t.wg.titled(w.name)),
    ...(c.zabbix?.from?.includes(name) ? ['Zabbix'] : []),
    ...(c.dyndns ?? []).filter((n) => n.wan === name).map((n) => n.host),
  ]
}
export function usesOfNetwork(c: Draft, name: string): string[] {
  return [
    ...c.ports.filter((p) => p.network === name || p.tagged?.includes(name)).map((p) => t.uses.port(p.name)),
    ...c.rules.flatMap((r, i) => (r.network === name ? [t.uses.rule(i + 1)] : [])),
    ...c.firewall.flatMap((r, i) => (r.from === name || r.to === name ? [t.uses.firewall(i + 1)] : [])),
    ...(c.tailscale?.networks?.includes(name) ? ['Tailscale'] : []),
    ...(c.netbird?.networks?.includes(name) ? ['NetBird'] : []),
    ...(c.zerotier ?? []).filter((z) => z.networks?.includes(name)).map((z) => `ZeroTier ${z.name}`),
    ...c.wans.filter((w) => w.tv?.includes(name)).map((w) => t.uses.tv(nameOf(w))),
    ...c.wans.flatMap((w) => (w.outgoing ?? []).filter((o) => o.from.includes(name)).map((o) => t.uses.address(o.address))),
    ...c.containers.filter((x) => x.network === name || x.from?.includes(name)).map((x) => t.uses.container(x.name)),
    ...(c.wireguard ?? []).flatMap((w) => w.peers ?? []).filter((p) => p.networks?.includes(name)).map((p) => t.uses.peer(p.name)),
    ...(c.dns.blocking?.networks?.some((n) => n.network === name) ? [t.uses.blocking] : []),
    ...(c.game_cache?.networks.includes(name) ? [t.uses.cache] : []),
    ...c.controllers.filter((k) => k.networks.includes(name)).map((k) => t.uses.controller(t.controllers.names[k.kind])),
    ...(c.tftp?.networks.includes(name) ? [t.files.title] : []),
    ...(c.zabbix?.from?.includes(name) ? ['Zabbix'] : []),
    ...(c.suricata?.except?.networks?.includes(name) ? ['Suricata'] : []),
    ...(c.countries?.networks?.some((n) => n.network === name) ? [t.uses.countries] : []),
  ]
}
/** The disk that a volume is on, if it is not the router's own. */
export const diskOf = (volume: string) => /^[^:@]+@([^:]+):/.exec(volume)?.[1]
export const usesOfDisk = (c: Draft, name: string) => c.containers.filter((x) => x.volumes?.some((v) => diskOf(v) === name)).map((x) => t.uses.container(x.name))
export const usesOfContainer = (c: Draft, name: string) => [...(c.game_cache?.container === name ? [t.uses.cache] : []), ...(c.tunnel?.container === name ? [t.uses.tunnel] : []), ...c.controllers.filter((k) => k.container === name).map((k) => t.uses.controller(t.controllers.names[k.kind]))]
export const usesOfList = (c: Draft, name: string) => [
  ...c.forwards.filter((f) => f.from?.includes(name)).map((f) => t.uses.forward(f.port)),
  ...c.firewall.flatMap((r, i) => (r.to_lists?.includes(name) ? [t.uses.firewall(i + 1)] : [])),
]

export function renameNetwork(c: Draft, from: string, to: string) {
  for (const n of [...c.networks, ...c.through]) if (n.name === from) n.name = to
  for (const p of c.ports) {
    if (p.network === from) p.network = to
    if (p.tagged) p.tagged = p.tagged.map((x) => (x === from ? to : x))
  }
  for (const r of c.rules) if (r.network === from) r.network = to
  if (c.tailscale?.networks) c.tailscale.networks = c.tailscale.networks.map((x) => (x === from ? to : x))
  if (c.netbird?.networks) c.netbird.networks = c.netbird.networks.map((x) => (x === from ? to : x))
  for (const z of c.zerotier ?? []) if (z.networks) z.networks = z.networks.map((x) => (x === from ? to : x))
  for (const w of c.wans) if (w.tv) w.tv = w.tv.map((x) => (x === from ? to : x))
  for (const o of c.wans.flatMap((w) => w.outgoing ?? [])) o.from = o.from.map((x) => (x === from ? to : x))
  for (const x of c.containers) {
    if (x.network === from) x.network = to
    if (x.from) x.from = x.from.map((n) => (n === from ? to : n))
  }
  for (const p of (c.wireguard ?? []).flatMap((w) => w.peers ?? [])) if (p.networks) p.networks = p.networks.map((x) => (x === from ? to : x))
  for (const n of c.dns.blocking?.networks ?? []) if (n.network === from) n.network = to
  for (const n of c.countries?.networks ?? []) if (n.network === from) n.network = to
  if (c.suricata?.except?.networks) c.suricata.except.networks = c.suricata.except.networks.map((x) => (x === from ? to : x))
  for (const k of c.controllers) k.networks = k.networks.map((x) => (x === from ? to : x))
  if (c.zabbix?.from) c.zabbix.from = c.zabbix.from.map((x) => (x === from ? to : x))
  if (c.tftp) c.tftp.networks = c.tftp.networks.map((x) => (x === from ? to : x))
  if (c.game_cache) c.game_cache.networks = c.game_cache.networks.map((x) => (x === from ? to : x))
  for (const r of c.firewall) {
    if (r.from === from) r.from = to
    if (r.to === from) r.to = to
  }
}
/** Renames a WAN port, a VPN or a group everywhere. */
export function renameExit(c: Draft, from: string, to: string) {
  for (const p of c.ports) if (p.name === from) p.name = to
  for (const f of c.networks.flatMap((n) => n.dhcp?.fixed ?? [])) if (f.port === from) f.port = to
  for (const w of c.wans) if (w.name === from) w.name = to
  for (const x of [...c.wans, ...c.through]) if (x.port === from) x.port = to
  for (const v of c.vpns) {
    if (v.name === from) v.name = to
    if (v.via === from) v.via = to
  }
  for (const g of c.groups) {
    if (g.name === from) g.name = to
    for (const m of g.members) if (m.wan === from) m.wan = to
  }
  for (const r of c.rules) if (r.via === from) r.via = to
  for (const f of c.forwards) if (f.wan === from) f.wan = to
  for (const w of c.wireguard ?? []) if (w.wans) w.wans = w.wans.map((x) => (x === from ? to : x))
  if (c.zabbix?.from) c.zabbix.from = c.zabbix.from.map((x) => (x === from ? to : x))
  for (const n of c.dyndns ?? []) if (n.wan === from) n.wan = to
}
export function renameList(c: Draft, from: string, to: string) {
  for (const l of c.lists) if (l.name === from) l.name = to
  for (const f of c.forwards) if (f.from) f.from = f.from.map((x) => (x === from ? to : x))
  for (const r of c.firewall) if (r.to_lists) r.to_lists = r.to_lists.map((x) => (x === from ? to : x))
}

export const setPackage = (c: Draft, name: string, version: string) => { c.packages = [...c.packages.filter((p) => p.name !== name), { name, version }] }
export function removePackage(c: Draft, name: string) {
  c.packages = c.packages.filter((p) => p.name !== name)
  if (name === 'tailscale') delete c.tailscale
  if (name === 'netbird') delete c.netbird
  if (name === 'zerotier') delete c.zerotier
  if (name === 'crowdsec') delete c.crowdsec
  if (name === 'suricata') delete c.suricata
  if (name === 'zabbix') delete c.zabbix
  if (name === 'beszel') delete c.beszel
}
/** An address or a network, as far as it can be told here: the router checks it again. */
export function address(s: string): boolean {
  const [a = '', bits, more] = s.split('/')
  if (more !== undefined || (bits !== undefined && !/^[1-9]\d{0,2}$/.test(bits))) return false
  if (a.includes(':')) return /^[0-9a-f:.]{2,45}$/i.test(a) && URL.canParse(`http://[${a}]/`) && Number(bits ?? 1) <= 128
  return /^(\d{1,3})(\.\d{1,3}){3}$/.test(a) && a.split('.').every((x) => Number(x) < 256 && String(Number(x)) === x) && Number(bits ?? 1) <= 32
}
/** 1.9 is older than 1.10. */
export const older = (a: string, b: string) => a.localeCompare(b, 'en', { numeric: true }) < 0

export function freePath(c: Draft): number {
  const used = new Set([...c.wans, ...c.vpns].map((x) => x.path))
  for (let n = 1; n <= 250; n++) if (!used.has(n)) return n
  return 250
}
export function freeName(taken: string[], stem: string): string {
  for (let n = 1; ; n++) if (!taken.includes(stem + n)) return stem + n
}

/** A new network that does not collide with anything. */
/** The lowest IPv6 subnet number no network uses. */
export function freeSubnet(c: Draft): number {
  let n = 0
  while (c.networks.some((x) => x.ipv6?.subnet === n)) n++
  return n
}
export function suggestNetwork(c: Draft): Network {
  const taken = [...c.networks.map((n) => n.address), ...c.wans.map((w) => w.address ?? '')].flatMap((a) => parsePrefix(a) ?? [])
  // IPv6 too, if the router has it at all.
  const ipv6 = c.wans.some((w) => w.ipv6) ? { ipv6: { subnet: freeSubnet(c) } } : {}
  for (let vlan = 10; vlan < 255; vlan += 10) {
    const address = `10.0.${vlan}.1/24`
    const p = parsePrefix(address)!
    if (!carried(c).some((n) => n.vlan === vlan) && !taken.some((x) => overlap(x, p)))
      return { name: '', vlan, address, dhcp: { start: `10.0.${vlan}.100`, end: `10.0.${vlan}.200` }, ...ipv6 }
  }
  return { name: '', vlan: 2, address: '', ...ipv6 }
}
export function networkProblem(c: Draft, n: Network, self?: Network): string {
  if (!isGateway(n.address)) return t.errors.gateway
  const p = parsePrefix(n.address)!
  const others = uses({ ...c, networks: c.networks.filter((o) => o !== self) })
  const other = against(others, { kind: 'network', name: n.name, range: `${formatIP(p.first)}/${p.bits}` })[0]
  return other ? t.errors.overlap(describe(other), short(other.range)) : ''
}

// ---- whole networks through a VPN

/** A rule that sends everything of one network somewhere, including its DNS questions. */
export const isWhole = (r: Rule) => !!r.network && !r.source && !r.dest && !r.protocol && !r.ports?.length
export const networksVia = (c: Draft, via: string) => c.rules.filter((r) => isWhole(r) && r.via === via).map((r) => r.network!)
/** Where the traffic of a network goes if no narrower rule matches. */
export const exitOf = (c: Draft, network: string) => c.rules.find((r) => isWhole(r) && r.network === network)?.via ?? 'default'
export function sendNetwork(c: Draft, network: string, via: string | null) {
  c.rules = c.rules.filter((r) => !(isWhole(r) && r.network === network))
  if (via && via !== 'default') c.rules.unshift({ network, via })
}

/** The first address in the network for containers that no container has yet. */
export function freeContainerAddress(c: Draft): string | null {
  const n = c.networks.find((x) => x.kind === 'containers')
  const p = n && parsePrefix(n.address)
  if (!p) return null
  const used = new Set(c.containers.filter((x) => x.network === n.name).map((x) => parseIP(x.address)))
  for (let ip = p.first + 1; ip < p.last; ip++) if (ip !== p.ip && !used.has(ip)) return formatIP(ip)
  return null
}

/** Adds the network for containers, in the first 10.89.x.0/24 nobody uses. */
export function makeContainerNetwork(c: Draft) {
  const taken = c.networks.map((n) => parsePrefix(n.address)).filter((p) => !!p)
  for (let i = 0; i < 256; i++) {
    const p = parsePrefix(`10.89.${i}.1/24`)!
    if (taken.some((q) => overlap(p, q))) continue
    const names = c.networks.map((n) => n.name)
    c.networks.push({ name: names.includes('apps') ? freeName(names, 'apps') : 'apps', vlan: 0, address: `10.89.${i}.1/24`, kind: 'containers' })
    return
  }
}
/** Whether a link runs far below what the port can do, as with a cable that has only 4 wires. */
export const slow = (p?: { speed?: number; speeds?: number[] }) => !!p?.speed && p.speed <= 100 && Math.max(0, ...(p.speeds ?? [])) >= 1000

/** The same WireGuard server in other settings, also when it has got another name or range: the router finds its keys in the same way. */
export function serverIn(w: WireGuard, servers: WireGuard[] = []): WireGuard | undefined {
  const keys = new Set((w.peers ?? []).flatMap((p) => p.public_key ?? []))
  return servers.find((x) => x.peers?.some((p) => p.public_key && keys.has(p.public_key))) ?? servers.find((x) => x.name === w.name) ?? servers.find((x) => !!w.range && x.range === w.range)
}
