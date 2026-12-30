// Says in words what a draft changes, and what that means for the person making
// the change. SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../texts.ts'
import { sayCodes, sayWho } from './country.ts'
import { keeps } from './dashboard.ts'
import { clone, complete, nameOf, renameExit, serverIn, type Draft } from './edit.ts'
import { nameOfService } from './dyndns.ts'
import { link } from './format.ts'
import { title } from './games.ts'
import { host } from './ip.ts'
import { kinds, watch } from './suricata.ts'
import type { Beszel, Blocking, BlockList, BlockingNetwork, Client, Container, Controller, CrowdSec, DynDNS, FirewallRule, Forward, GameCache, NetBird, Peer, Rule, Suricata, Tailscale, Tunnel, WireGuard, Zabbix, ZeroTierNet } from './types.ts'

export interface Line { kind: 'add' | 'remove' | 'change'; text: string }

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)
export const list = (v?: unknown[]) => (v?.length ? v.join(', ') : t.diff.none)
const onOff = (v: unknown) => (v ? t.on : t.off)
const DEFAULT_CHECKS = '86.54.11.100, 9.9.9.9'
const checks = (v?: string[]) => (!v?.length || list(v) === DEFAULT_CHECKS ? t.automatic : list(v))
const secret = (v?: string) => (!v ? t.diff.none : v === 'hidden' ? t.diff.sameKey : t.diff.newKey)
const lease = (s?: number) => (!s || s === 43200 ? t.automatic : s % 360 ? t.diff.seconds(s) : t.hours(s / 3600))
const rate = (v?: number) => (v ? `${v / 1000} Mbit/s` : t.diff.none)

type Fields<T> = [string, (v: T) => string][]

function named<T extends object>(what: (name: string) => string, key: (v: T) => string, name: (v: T) => string, fields: Fields<T>, before: T[], after: T[]): Line[] {
  // A new thing's routing table is the router's own business: it shows only when it changes.
  const out: Line[] = []
  for (const b of before) if (!after.some((a) => key(a) === key(b))) out.push({ kind: 'remove', text: t.diff.removed(what(name(b))) })
  for (const a of after) {
    const b = before.find((x) => key(x) === key(a))
    if (!b) {
      out.push({ kind: 'add', text: t.diff.added(what(name(a)), fields.map(([l, f]) => [l, f(a)] as const).filter(([l, v]) => l !== t.fields.path && v !== t.diff.none && v !== t.off && v !== t.automatic && v !== t.wg.on).map(([l, v]) => `${l} ${v}`).join(', ')) })
      continue
    }
    const found = fields.filter(([, f]) => f(a) !== f(b)).map(([l, f]) => ({ kind: 'change' as const, text: t.diff.changed(what(name(a)), l, f(b), f(a)) }))
    out.push(...found)
  }
  return out
}

/** Things without a name are compared by what they say. */
function sentences<T>(what: string, say: (v: T) => string, before: T[], after: T[]): Line[] {
  const b = before.map(say), a = after.map(say)
  const gone = [...b], fresh: string[] = []
  for (const s of a) {
    const i = gone.indexOf(s)
    if (i >= 0) gone.splice(i, 1)
    else fresh.push(s)
  }
  const out: Line[] = [...gone.map((s) => ({ kind: 'remove' as const, text: `${what}: ${s}` })), ...fresh.map((s) => ({ kind: 'add' as const, text: `${what}: ${s}` }))]
  const kept = (all: string[], not: string[]) => { const n = [...not]; return all.filter((s) => { const i = n.indexOf(s); if (i >= 0) n.splice(i, 1); return i < 0 }) }
  if (!same(kept(b, gone), kept(a, fresh))) out.push({ kind: 'change', text: t.diff.order(what) })
  return out
}

const traffic = (protocol?: string, ports?: string[]) => (protocol ? protocol.toUpperCase() + (ports?.length ? ` ${ports.join(', ')}` : '') : t.rules.everything)
export const sayExit = (via: string) => (via === 'default' ? t.rules.automatic : via)
export const sayRule = (r: Rule) => t.diff.rule(r.network ?? r.source ?? t.rules.anyone, [r.network && r.source ? r.source : '', traffic(r.protocol, r.ports), r.dest ? t.rules.to(r.dest) : ''].filter(Boolean).join(' '), sayExit(r.via))
export const sayPlace = (p: string) => (p === 'any' ? t.rules.anywhere : p === 'internet' ? t.rules.internet : p)
export const sayFirewall = (r: FirewallRule) => t.diff.firewall(r.action === 'accept', sayPlace(r.from), sayPlace(r.to), traffic(r.protocol, r.ports) + (r.to_lists?.length ? ` ${t.rules.to(r.to_lists.join(', '))}` : ''))
const peersOf = (c: { wireguard?: WireGuard[] }) => (c.wireguard ?? []).flatMap((w) => (w.peers ?? []).map((p) => ({ ...p, server: w.name })))
export const sayReach = (p: Peer) => (p.reach === 'networks' ? t.wg.reachNets(list(p.networks)) : t.wg.reachShort[p.reach])
export const sayForward = (f: Forward) => t.diff.forward(f.address ? `${f.wan} (${f.address})` : f.wan, `${f.protocol.toUpperCase()} ${f.port}`, `${f.to}:${f.to_port}`, [f.from?.length ? f.from.join(', ') : f.countries ? '' : t.rules.everyone, f.countries ? sayWho(f.countries) : ''].filter(Boolean).join('; '))

const fixedOf = (c: Draft) => c.networks.flatMap((n) => (n.dhcp?.fixed ?? []).map((x) => ({ ...x, network: n.name })))
const resolver = (c: { dns: { tls_upstreams?: string[]; servers?: string[] } }) => [...(c.dns.servers ?? []), ...(c.dns.tls_upstreams ?? [])].join(', ') || t.system.direct

export function diff(before: Draft, after: Draft): Line[] {
  // A port is recognised by its network card, so a new name is not a new port.
  const b = clone(before)
  const renamed = after.ports.flatMap((p) => { const o = before.ports.find((x) => x.mac === p.mac); return o && o.name !== p.name ? [[o.name, p.name] as const] : [] })
  renamed.forEach(([from], i) => renameExit(b, from, `\0${i}`))
  renamed.forEach(([, to], i) => renameExit(b, `\0${i}`, to))
  const a = after
  const f = t.fields
  const lines = [
    ...(b.version !== a.version ? [{ kind: 'change' as const, text: t.diff.changed(t.diff.router, f.format, String(b.version), String(a.version)) }] : []),
    ...(b.hostname !== a.hostname ? [{ kind: 'change' as const, text: t.diff.changed(t.diff.router, f.name, b.hostname, a.hostname) }] : []),
    ...renamed.map(([from, to]) => ({ kind: 'change' as const, text: t.diff.changed(t.diff.port(from), f.name, from, to) })),
    ...named(t.diff.port, (p) => p.mac, (p) => p.name, [
      [f.role, (p) => t.roles[p.role]], [f.network, (p) => p.network || t.diff.none], [f.tagged, (p) => list(p.tagged)], [f.mtu, (p) => (p.mtu ? String(p.mtu) : t.automatic)], [f.speed, (p) => (p.speed ? link(p.speed) : t.automatic)],
    ], b.ports, a.ports),
    ...named(t.diff.network, (n) => n.name, (n) => n.name, [
      [f.address, (n) => n.address], [f.vlan, (n) => String(n.vlan)], [f.dhcp, (n) => (n.dhcp ? `${n.dhcp.start} – ${n.dhcp.end}` : t.off)],
      [f.lease, (n) => lease(n.dhcp?.lease_seconds)], [f.files, (n) => (n.dhcp?.tftp === 'router' ? t.files.places.router : n.dhcp?.tftp ?? t.diff.none)], [f.management, (n) => onOff(n.management)],
      [f.subnet, (n) => (n.ipv6 ? String(n.ipv6.subnet) : t.off)], [f.kind, (n) => n.kind ?? t.diff.none],
    ], b.networks, a.networks),
    ...named(t.fixed.titled, (x) => `${x.network} ${x.mac}`, (x) => x.name || x.mac, [[f.network, (x) => x.network], [f.name, (x) => x.name || t.diff.none], [f.mac, (x) => x.mac], [f.address, (x) => x.address], [f.onlyAt, (x) => x.port || t.diff.none]], fixedOf(b), fixedOf(a)),
    ...named(t.diff.wan, nameOf, nameOf, [
      [f.port, (w) => w.port], [f.only, (w) => list(w.only)], [f.pbit, (w) => String(w.pbit ?? 0)], [f.domains, (w) => list(w.domains)], [f.dns, (w) => list(w.dns)], [f.tv, (w) => list(w.tv)], [f.subnets, (w) => list(w.subnets)], [f.outgoing, (w) => (w.outgoing?.length ? w.outgoing.map((o) => t.subnets.goesOut(o.from.join(', '), o.address)).join('; ') : t.diff.none)],
      [f.dhcpOptions, (w) => list([w.dhcp?.vendor_class, w.dhcp?.routes && t.diff.learned].filter((x) => !!x) as string[])], [f.clientId, (w) => secret(w.dhcp?.client_id)],
      [f.addressing, (w) => (w.addressing === 'dhcp' ? t.automatic : w.addressing === 'pppoe' ? t.diff.pppoe(w.username ?? '') : `${w.address}, ${t.diff.gateway(w.gateway ?? '')}`)],
      // Only a static connection uses them, but the router keeps what it is given.
      [f.address, (w) => (w.addressing !== 'static' && (w.address || w.gateway) ? `${w.address ?? ''}, ${t.diff.gateway(w.gateway ?? '')}` : t.diff.none)],
      [f.password, (w) => (!w.password ? t.diff.none : w.password === 'hidden' ? t.diff.sameKey : t.diff.newKey)], [f.vlan, (w) => (w.vlan ? String(w.vlan) : t.diff.none)],
      [f.tier, (w) => String(w.tier ?? 1)], [f.weight, (w) => String(w.weight ?? 1)], [f.check, (w) => checks(w.check)],
      [f.down, (w) => rate(w.down_kbit)], [f.up, (w) => rate(w.up_kbit)], [f.queues, (w) => onOff(!!w.down_kbit && !w.queues?.off)],
      [f.link, (w) => t.internet.links[w.queues?.link ?? 'ethernet']], [f.ipv6, (w) => (w.ipv6 === 'static' ? t.internet.six.fixed : onOff(w.ipv6))], [t.internet.six.prefix, (w) => w.prefix6 ?? t.diff.none], [t.internet.six.gateway, (w) => w.gateway6 ?? t.diff.none], [t.internet.six.address, (w) => w.address6 ?? t.diff.none], [f.path, (w) => String(w.path)],
    ], b.wans, a.wans),
    ...named(t.diff.through, (x) => x.name, (x) => x.name, [[f.port, (x) => x.port], [f.vlan, (x) => String(x.vlan)], [f.pbit, (x) => String(x.pbit ?? 0)], [f.as, (x) => (x.as ? String(x.as) : t.automatic)]], b.through, a.through),
    ...named(t.diff.vpn, (v) => v.name, (v) => v.name, [
      [f.endpoint, (v) => v.endpoint], [f.address, (v) => v.address], [f.address6, (v) => v.address6 || t.diff.none], [f.dns, (v) => v.dns || t.diff.none], [f.via, (v) => v.via || t.automatic],
      [f.mtu, (v) => String(v.mtu ?? 1420)], [f.check, (v) => checks(v.check)], [f.key, (v) => (v.private_key === 'hidden' ? t.diff.sameKey : t.diff.newKey)],
      [f.server, (v) => v.public_key], [f.psk, (v) => (!v.preshared_key ? t.diff.none : v.preshared_key === 'hidden' ? t.diff.sameKey : t.diff.newKey)], [f.path, (v) => String(v.path)],
    ], b.vpns, a.vpns),
    ...named(t.wg.titled, (x) => serverIn(x, b.wireguard)?.name ?? x.name, (x) => x.name, [
      [f.name, (x) => x.name], [f.wgState, (x) => (x.off ? t.wg.deviceOff : t.wg.on)],
      [f.port, (x) => String(x.port ?? 51820)], [f.wans, (x) => (x.wans?.length ? list(x.wans) : t.wg.everyWan)], [f.host, (x) => x.host || t.wg.hostAuto], [f.range, (x) => x.range || t.automatic], [f.range6, (x) => x.range6 || t.automatic],
      [f.key, (x) => secret(x.private_key)], [f.newPlace, (x) => (x.quiet ? t.wg.silent : t.wg.on)], [f.countries, (x) => (x.countries ? sayWho(x.countries) : t.diff.none)],
    ], b.wireguard ?? [], a.wireguard ?? []),
    ...named(t.diff.peer, (p) => p.public_key || `new ${p.server}/${p.name}`, (p) => ((b.wireguard?.length ?? 0) > 1 || (a.wireguard?.length ?? 0) > 1 ? `${p.name} (${p.server})` : p.name), [
      [f.name, (p) => p.name], [f.address, (p) => p.address || t.automatic], [f.mayReach, (p) => sayReach(p)], [f.wgState, (p) => (p.off ? t.wg.deviceOff : t.wg.on)], [f.key, (p) => secret(p.private_key)], [f.psk, (p) => (!p.preshared_key ? t.diff.none : p.preshared_key === 'hidden' ? t.diff.sameKey : t.diff.newKey)],
    ], peersOf(b), peersOf(a)),
    ...named(t.diff.group, (g) => g.name, (g) => g.name, [
      [f.members, (g) => g.members.map((m) => `${m.wan} (${t.groups.share(m.tier ?? 1, m.weight ?? 1)})`).join(', ')],
      [f.allDown, (g) => (g.when_all_down === 'default' ? t.groups.fallback : t.groups.block)],
    ], b.groups, a.groups),
    ...sentences(t.rules.one, sayRule, b.rules, a.rules),
    ...named(t.diff.list, (l) => l.name, (l) => l.name, [[f.presets, (l) => list(l.presets)], [f.entries, (l) => list(l.entries)]], b.lists, a.lists),
    ...sentences(t.forwards.one, sayForward, b.forwards, a.forwards),
    ...sentences(t.firewall.one, sayFirewall, b.firewall, a.firewall),
    // Webhooks, tokens and passwords are secrets: the review says only whether they change.
    ...named(t.diff.channel, (c) => c.name, (c) => c.name, [
      [f.service, (c) => t.channels.types[c.type] ?? c.type], [f.webhook, (c) => secret(c.url)], [f.token, (c) => secret(c.token)], [f.chat, (c) => c.chat || t.diff.none],
      [f.mailServer, (c) => (c.server ? `${c.server}:${c.port || (c.security === 'tls' ? 465 : 587)}, ${c.security === 'tls' ? 'TLS' : 'STARTTLS'}` : t.diff.none)],
      [f.login, (c) => c.user || t.diff.none], [f.mailPassword, (c) => secret(c.password)], [f.from, (c) => c.from || t.diff.none], [f.to, (c) => list(c.to)],
      [f.sends, (c) => c.events.map((k) => t.alerts.short[k] ?? k).join(', ')], [f.details, (c) => onOff(c.details)],
    ], b.alerts?.channels ?? [], a.alerts?.channels ?? []),
    ...named((n) => n, (n: DynDNS) => n.host, (n) => n.host, [
      [f.service, (n) => nameOfService(n.provider, t.dyndns.custom)], [f.login, (n) => n.user || t.diff.none], [f.dynSecret, (n) => secret(n.password)], [f.dynAddress, (n) => secret(n.url)], [f.follows, (n) => n.wan || t.automatic], ['IPv6', (n) => onOff(n.ipv6)],
    ], b.dyndns ?? [], a.dyndns ?? []),
    ...named(() => t.tunnel.title, () => 'x', () => 'x', [[f.container, (x: Tunnel) => x.container], [f.token, (x) => secret(x.token)], [f.reachable, (x) => list(x.to?.map((y) => `${y.address}:${y.port}`))]], b.tunnel ? [b.tunnel] : [], a.tunnel ? [a.tunnel] : []),
    ...named(t.diff.container, (x) => x.name, (x) => x.name, [
      [f.image, (x) => x.image], [f.address, (x) => `${x.network}, ${x.address}`], [f.ports, (x) => list(x.ports)], [f.reach, (x) => list(x.from)],
      [f.memory, (x) => `${x.memory_mb ?? 256} MB`], [f.shm, (x) => `${x.shm_mb ?? 64} MB`], [f.cpus, (x) => String(x.cpus ?? 1)], [f.command, (x) => (x.command?.length ? x.command.join(' ') : t.automatic)],
      [f.env, (x) => list(Object.keys(x.env ?? {}))], [f.volumes, (x) => list(x.volumes)], [f.running, (x: Container) => onOff(!x.stopped)], ['systemd', (x) => onOff(x.systemd)],
    ], b.containers, a.containers),
    ...named(t.diff.disk, (x) => x.name, (x) => x.name, [['UUID', (x) => x.uuid]], b.disks, a.disks),
    ...named(() => t.cache.title, () => 'x', () => 'x', [
      [f.container, (x: GameCache) => x.container], [f.cacheFor, (x) => list(x.networks)], [f.games, (x) => (x.services?.length ? x.services.map(title).join(', ') : t.cache.all)], [f.ahead, (x) => (x.preload ? x.preload.from.map(title).join(', ') + (x.preload.at ? ` ${x.preload.at}` : '') : '')],
    ], b.game_cache ? [b.game_cache] : [], a.game_cache ? [a.game_cache] : []),
    ...named(t.uses.controller, (x) => x.kind, (x) => t.controllers.names[x.kind], [
      [f.container, (x: Controller) => x.container], [f.cacheFor, (x) => list(x.networks)],
    ], b.controllers, a.controllers),
    ...named(() => t.files.title, () => 'x', () => 'x', [[f.cacheFor, (x: { networks: string[] }) => list(x.networks)]], b.tftp ? [b.tftp] : [], a.tftp ? [a.tftp] : []),
    ...named(t.diff.countries, (n: { network: string; block: string[] }) => n.network, (n) => n.network, [[f.unreachable, (n) => sayCodes(n.block)]], b.countries?.networks ?? [], a.countries?.networks ?? []),
    ...(list(b.countries?.allow) === list(a.countries?.allow) ? [] : [{ kind: 'change' as const, text: t.diff.changed(t.countries.title, f.never, list(b.countries?.allow), list(a.countries?.allow)) }]),
    // Variables may hold passwords: the review names a changed one, but not its value.
    ...a.containers.flatMap((x) => {
      const o = b.containers.find((y) => y.name === x.name)?.env
      return o ? Object.keys(x.env ?? {}).filter((k) => k in o && o[k] !== x.env![k]).map((k) => ({ kind: 'change' as const, text: t.diff.variable(t.diff.container(x.name), k) })) : []
    }),
    ...named(t.diff.package, (p) => p.name, (p) => p.name, [[f.version, (p) => p.version]], b.packages, a.packages),
    ...named(() => 'Tailscale', () => 'x', () => 'x', [
      [f.manage, (x) => onOff(x.manage)], [f.networks, (x) => list(x.networks)], [f.range, (x) => x.range || t.automatic], [f.control, (x) => x.control_url || t.automatic], [f.name, (x) => x.hostname || t.automatic],
    ], [b.tailscale ?? {}], [a.tailscale ?? {}] as Tailscale[]),
    ...named(() => 'NetBird', () => 'x', () => 'x', [
      [f.manage, (x) => onOff(x.manage)], [f.networks, (x) => list(x.networks)], [f.range, (x) => x.range || t.automatic], [f.control, (x) => x.management_url || t.automatic], [f.name, (x) => x.hostname || t.automatic],
    ], [b.netbird ?? {}], [a.netbird ?? {}] as NetBird[]),
    ...named((n) => `ZeroTier network ${n}`, (z: ZeroTierNet) => z.name, (z) => z.name, [
      [f.id, (z) => z.id], [f.range, (z) => z.range], [f.manage, (z) => onOff(z.manage)], [f.networks, (z) => list(z.networks)],
    ], b.zerotier ?? [], a.zerotier ?? []),
    ...named(() => 'CrowdSec', () => 'x', () => 'x', [
      [f.community, (x) => t.crowdsec.modes[x.community ?? 'off'][0]], [f.allow, (x) => list(x.allow)],
    ], [b.crowdsec ?? {}], [a.crowdsec ?? {}] as CrowdSec[]),
    ...named(() => 'Suricata', () => 'x', () => 'x', [
      [f.mode, (x) => t.security.modes[x.mode ?? 'ids'][0]], [f.ignore, (x) => list(x.ignore?.map(String))],
      ...kinds.map((k): [string, (x: Suricata) => string] => [t.security.kinds[k][0], (x) => t.security.watch[watch(x, k)]]),
      [f.exceptDevices, (x) => list(x.except?.devices)], [f.exceptNetworks, (x) => list(x.except?.networks)],
    ], [b.suricata ?? {}], [a.suricata ?? {}] as Suricata[]),
    ...named(() => 'Zabbix', () => 'x', () => 'x', [
      [f.zabbix, (x: Zabbix) => x.server], [f.asksFrom, (x) => list(x.from)], [f.itself, (x) => onOff(x.send)], [f.name, (x) => x.host || t.automatic], [f.zabbixKey, (x) => secret(x.key)],
    ], b.zabbix ? [b.zabbix] : [], a.zabbix ? [a.zabbix] : []),
    ...named(() => 'Beszel', () => 'x', () => 'x', [
      [f.hub, (x: Beszel) => x.hub], [f.hubKey, (x) => x.key], [f.token, (x) => secret(x.token)],
    ], b.beszel ? [b.beszel] : [], a.beszel ? [a.beszel] : []),
    ...named(t.diff.blocking, (n: BlockingNetwork) => n.network, (n) => n.network, [
      [f.lists, (n) => list(n.lists)], [f.force, (n) => onOff(n.force)], [f.bypass, (n) => onOff(n.block_bypass)],
    ], b.dns.blocking?.networks ?? [], a.dns.blocking?.networks ?? []),
    ...named(t.diff.blockList, (l: BlockList) => l.name, (l) => l.name, [[f.source, (l) => l.preset ?? l.url ?? '']], b.dns.blocking?.lists ?? [], a.dns.blocking?.lists ?? []),
    ...named(() => t.diff.blockingAll, () => 'x', () => 'x', [
      [f.allowed, (x: Blocking) => list(x.allow)], [f.blocked, (x) => list(x.block)],
    ], [b.dns.blocking ?? {}], [a.dns.blocking ?? {}]),
    ...(b.fast_path === 'off' === (a.fast_path === 'off') ? [] : [{ kind: 'change' as const, text: t.diff.changed(t.diff.router, t.fast.title, onOff(b.fast_path !== 'off'), onOff(a.fast_path !== 'off')) }]),
    ...((b.terminal === 'on') === (a.terminal === 'on') ? [] : [{ kind: 'change' as const, text: t.diff.changed(t.diff.router, t.terminal.title, onOff(b.terminal === 'on'), onOff(a.terminal === 'on')) }]),
    ...(resolver(b) === resolver(a) ? [] : [{ kind: 'change' as const, text: t.diff.changed(t.diff.router, f.resolver, resolver(b), resolver(a)) }]),
    ...(keeps(b) === keeps(a) ? [] : [{ kind: 'change' as const, text: t.diff.changed(t.diff.router, t.statistics.title, t.dashboard.days(keeps(b)), t.dashboard.days(keeps(a))) }]),
    ...(b.updates.check === a.updates.check ? [] : [{ kind: 'change' as const, text: t.diff.changed(t.diff.router, f.updates, onOff(b.updates.check !== 'never'), onOff(a.updates.check !== 'never')) }]),
  ]
  // Whatever the lines above miss still shows that something changes.
  if (!lines.length && !same(complete(before), complete(after))) lines.push({ kind: 'change', text: t.diff.other })
  return lines
}

export interface Impact {
  /** The router's address for this person changes: where it will be. */
  moves: string | null
  /** This person may lose the connection. */
  risky: boolean
  /** Every open connection ends. */
  resets: boolean
  seconds: number
}

/** What the change means for someone who reached the router at `address` from `me`. */
export function impact(b: Draft, a: Draft, address: string, me?: Client): Impact {
  const mine = b.networks.find((n) => host(n.address) === address || n.name === me?.network)
  const then = mine && a.networks.find((n) => n.name === mine.name || n.vlan === mine.vlan)
  const at = b.networks.find((n) => host(n.address) === address)
  const atThen = at && a.networks.find((n) => n.name === at.name || n.vlan === at.vlan)
  const moves = at && atThen && host(atThen.address) !== address ? host(atThen.address) : null
  const carriers = (c: Draft) => c.ports.filter((p) => p.network === mine?.name || p.tagged?.includes(mine?.name ?? '')).map((p) => [p.mac, p.role, p.network, p.tagged, p.mtu, p.speed])
  const port = me?.port ? b.ports.find((p) => p.name === me.port) : undefined
  // Names do not matter, and neither does what other ports do if we know ours.
  const own = (c: Draft) => { const p = c.ports.find((x) => x.mac === port!.mac); return p && [p.role, p.network, p.tagged, p.mtu, p.speed] }
  const risky = !mine || !then || !!moves || then.address !== mine.address || then.vlan !== mine.vlan || !then.management ||
    (port ? !same(own(b), own(a)) : !same(carriers(b), carriers(a)))
  const resets = !same(b.rules, a.rules) || !same(b.groups, a.groups)
  return { moves, risky, resets, seconds: moves ? 300 : risky ? 120 : 60 }
}
