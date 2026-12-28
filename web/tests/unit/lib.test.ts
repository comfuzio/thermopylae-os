// SPDX-License-Identifier: AGPL-3.0-or-later
import { change, watch } from '../../src/lib/suricata.ts'
import { clean, decode, encode } from '../../src/lib/paste.ts'
import { describe, expect, it } from 'vitest'
import { Refused, Unreachable } from '../../src/lib/api.ts'
import { bytes, clock } from '../../src/lib/format.ts'
import { Commit, type Outside, type Saved, type State } from '../../src/lib/commit.ts'
import { diff, impact } from '../../src/lib/diff.ts'
import { address, carried, clone, complete, freeContainerAddress, makeContainerNetwork, vlans, exitOf, exits, freePath, freeSubnet, networkProblem, older, onPort, renameExit, renameList, removePackage, renameNetwork, sendNetwork, setPackage, suggestNetwork, unplug, usesOfExit, usesOfList, usesOfNetwork } from '../../src/lib/edit.ts'
import { attack, inside, lastHours, path, reachable, user, who } from '../../src/lib/dashboard.ts'
import { inNetwork, inVPN, keyed, matches, nameOf, oneAtATime, vpnKey } from '../../src/lib/devices.ts'
import { grade, overhead } from '../../src/lib/queues.ts'
import { badNetBirdRange, badWgRange, isGateway, nextPeerAddress, parseIP, parsePorts, parsePrefix, suggestRange } from '../../src/lib/ip.ts'
import { conflictsOf, freeRange, uses } from '../../src/lib/ranges.ts'
import { blocked, readable, size } from '../../src/lib/assistant.ts'
import type { AssistantPreview, Change, Client, Config, Status } from '../../src/lib/types.ts'

const conf: Config = {
  version: 1, hostname: 'gate',
  ports: [
    { name: 'wan1', mac: 'a', role: 'wan' }, { name: 'wan2', mac: 'b', role: 'wan' },
    { name: 'lan1', mac: 'c', role: 'lan', network: 'lan' }, { name: 'trunk1', mac: 'd', role: 'trunk', network: 'lan', tagged: ['iot'] },
  ],
  networks: [{ name: 'lan', vlan: 10, address: '10.0.10.1/24', management: true }, { name: 'iot', vlan: 20, address: '10.0.20.1/24' }],
  wans: [{ port: 'wan1', path: 1, addressing: 'dhcp' }, { port: 'wan2', path: 2, addressing: 'dhcp' }],
  vpns: [{ name: 'sweden', path: 3, via: 'wan1', endpoint: 'x:1', address: '10.64.0.2', public_key: 'k', private_key: 'hidden' }],
  groups: [{ name: 'private', members: [{ wan: 'sweden' }] }],
  rules: [{ network: 'iot', dest: '192.0.2.0/24', via: 'wan1' }, { network: 'iot', via: 'private' }],
  lists: [{ name: 'web', presets: ['cloudflare'] }],
  forwards: [{ wan: 'wan1', protocol: 'tcp', port: 443, to: '10.0.10.5', to_port: 443, from: ['web'] }],
  firewall: [{ from: 'lan', to: 'iot', action: 'accept' }],
}
const base = () => complete(conf)
const texts = (b = base(), f: (c: ReturnType<typeof base>) => void = () => {}) => { const a = clone(b); f(a); return diff(b, a).map((l) => l.text) }

describe('addresses', () => {
  it('parses', () => {
    expect([parseIP('10.0.0.256'), parseIP('10.0.0'), parseIP('010.0.0.1'), parseIP('255.255.255.255')]).toEqual([null, null, null, 4294967295])
    expect(parsePrefix('192.0.2.130/25')).toMatchObject({ first: parseIP('192.0.2.128'), last: parseIP('192.0.2.255') })
    expect([isGateway('10.0.0.0/24'), isGateway('10.0.0.255/24'), isGateway('10.0.0.1/31'), isGateway('10.0.0.1/24')]).toEqual([false, false, false, true])
    expect([parsePorts('443, 8000-8100'), parsePorts('0'), parsePorts('9-8'), parsePorts('')]).toEqual([['443', '8000-8100'], null, null, []])
  })
  it('suggests DHCP ranges without the router', () => {
    expect(suggestRange('10.0.20.1/24')).toEqual({ start: '10.0.20.100', end: '10.0.20.200' })
    expect(suggestRange('10.0.20.150/24')).toEqual({ start: '10.0.20.151', end: '10.0.20.200' })
    for (const a of ['10.0.0.1/30', '10.0.0.2/30', '10.0.0.1/29', '10.1.2.3/8']) {
      const r = suggestRange(a), p = parsePrefix(a)!
      if (!r) continue
      const s = parseIP(r.start)!, e = parseIP(r.end)!
      expect(s > p.first && e < p.last && s <= e && !(p.ip >= s && p.ip <= e), a).toBe(true)
    }
  })
})

describe('editing', () => {
  it('renames everywhere', () => {
    const c = base()
    renameExit(c, 'wan1', 'fibre'); renameNetwork(c, 'iot', 'things')
    expect(JSON.stringify(c)).not.toMatch(/wan1|"iot"/)
  })
  it('keeps several VLANs of one port together', () => {
    const c = base()
    c.wans.push({ port: 'wan1', name: 'voice', path: 4, vlan: 837, addressing: 'dhcp', only: ['10.99.0.0/16'] })
    c.through.push({ name: 'tv', port: 'wan1', vlan: 836 })
    c.rules.push({ dest: '10.99.7.7/32', via: 'voice' }); c.ports[3]!.tagged!.push('tv')
    expect(onPort(c, 'wan1')).toEqual({ wans: ['wan1', 'voice'], through: ['tv'] })
    expect(exits(c)).toContain('voice'); expect(carried(c).at(-1)).toEqual({ name: 'tv', vlan: 836 })
    renameExit(c, 'wan1', 'fibre'); renameExit(c, 'voice', 'phone'); renameNetwork(c, 'tv', 'telly')
    expect(JSON.stringify(c)).not.toMatch(/wan1|"voice"|"tv"/)
    unplug(c, 'iot'); expect(c.ports[3]).toMatchObject({ role: 'trunk', tagged: ['telly'] })
    unplug(c, 'telly'); expect(c.ports[3]).toMatchObject({ role: 'lan', network: 'lan' }); expect(c.ports[3]!.tagged).toBeUndefined()
  })
  it('keeps the networks that get TV', () => {
    const c = base()
    c.wans.push({ port: 'wan1', name: 'iptv', path: 4, vlan: 836, addressing: 'dhcp', only: ['10.36.0.0/16'], tv: ['iot'] })
    expect(usesOfNetwork(c, 'iot')).toContain('the TV of iptv')
    renameNetwork(c, 'iot', 'things'); expect(c.wans.at(-1)!.tv).toEqual(['things'])
  })
  it('knows what is in use', () => {
    expect(usesOfExit(base(), 'wan1')).toEqual(['VPN sweden', 'routing rule 1', 'port forward 443'])
    expect(usesOfExit(base(), 'sweden')).toEqual(['group private'])
    expect(usesOfNetwork(base(), 'iot')).toEqual(['port trunk1', 'routing rule 1', 'routing rule 2', 'firewall rule 1'])
    expect(usesOfList(base(), 'web')).toEqual(['port forward 443'])
  })
  it('sends whole networks, and leaves narrower rules alone', () => {
    const c = base()
    sendNetwork(c, 'iot', 'sweden')
    expect(c.rules).toEqual([{ network: 'iot', via: 'sweden' }, conf.rules![0]])
    sendNetwork(c, 'iot', null)
    expect([exitOf(c, 'iot'), c.rules.length]).toEqual(['default', 1])
  })
  it('finds free places', () => {
    expect([freePath(base()), suggestNetwork(base()).address]).toEqual([4, '10.0.30.1/24'])
    expect(networkProblem(base(), { name: 'x', vlan: 5, address: '10.0.0.1/16' })).toContain('lan')
  })
})

describe('address lists in firewall rules', () => {
  it('count as a use, and follow a new name', () => {
    const c = base()
    c.firewall.push({ from: 'iot', to: 'internet', to_lists: ['web'], action: 'drop' })
    expect(usesOfList(c, 'web')).toEqual(['port forward 443', 'firewall rule 2'])
    renameList(c, 'web', 'cdn')
    expect(c.firewall[1]!.to_lists).toEqual(['cdn'])
  })
})

describe('changes in words', () => {
  it('says nothing about nothing', () => expect(texts()).toEqual([]))
  it('recognises a renamed port', () => expect(texts(base(), (c) => renameExit(c, 'wan1', 'fibre'))).toEqual(['Port wan1: name wan1 → fibre']))
  it('survives ports that swap names', () => expect(texts(base(), (c) => { renameExit(c, 'wan1', 'x'); renameExit(c, 'wan2', 'wan1'); renameExit(c, 'x', 'wan2') })).toHaveLength(2))
  it('mentions added, changed, deleted and reordered things', () => {
    expect(texts(base(), (c) => { c.rules.reverse() })).toEqual(['Routing: new order of the rules'])
    expect(texts(base(), (c) => { c.firewall = []; c.forwards[0]!.from = []; c.networks[1]!.dhcp = { start: '10.0.20.5', end: '10.0.20.9' } })).toEqual([
      'Network iot: DHCP off → 10.0.20.5 – 10.0.20.9',
      'Port forward: TCP 443 on wan1 to 10.0.10.5:443, for web', 'Port forward: TCP 443 on wan1 to 10.0.10.5:443, for everyone', 'Firewall: allow lan to iot, everything',
    ])
  })
  it('names the lists of a firewall rule', () => expect(texts(base(), (c) => { c.firewall[0]!.to_lists = ['web'] })).toEqual([
    'Firewall: allow lan to iot, everything', 'Firewall: allow lan to iot, everything to web',
  ]))
  it('never shows a key', () => expect(texts(base(), (c) => { c.vpns[0]!.private_key = 'SECRET' }).join()).toBe('VPN sweden: private key unchanged → new'))
  it('mentions IPv6', () => {
    expect(texts(base(), (c) => { c.wans[0]!.ipv6 = 'auto'; c.networks[0]!.ipv6 = { subnet: 3 }; c.vpns[0]!.address6 = 'fc00::2' })).toEqual([
      'Network lan: IPv6 subnet off → 3', 'Internet connection wan1: IPv6 off → on', 'VPN sweden: IPv6 address none → fc00::2',
    ])
  })
})

describe('IPv6', () => {
  it('gives a new network the next free subnet, once the router has IPv6', () => {
    expect(suggestNetwork(base()).ipv6).toBeUndefined()
    const c = base()
    c.wans[0]!.ipv6 = 'auto'
    c.networks[0]!.ipv6 = { subnet: 0 }
    c.networks[1]!.ipv6 = { subnet: 2 }
    expect([suggestNetwork(c).ipv6, freeSubnet(c)]).toEqual([{ subnet: 1 }, 1])
  })
})

describe('what a change means for its author', () => {
  const me = { ip: '10.0.10.100', network: 'lan', port: 'lan1' } as Client
  const of = (f: (c: ReturnType<typeof base>) => void, who: Client | null = me) => { const a = base(); f(a); return impact(base(), a, '10.0.10.1', who ?? undefined) }
  it('is harmless elsewhere', () => {
    expect(of((c) => { c.hostname = 'x' })).toEqual({ moves: null, risky: false, resets: false, seconds: 60 })
    expect(of((c) => { c.ports[3]!.tagged = []; c.ports[3]!.role = 'lan' }).risky).toBe(false)
    expect(of((c) => renameNetwork(c, 'iot', 'things')).risky).toBe(false)
  })
  it('warns', () => {
    expect(of((c) => { c.ports[2]!.network = 'iot' })).toMatchObject({ risky: true, seconds: 120 })
    expect(of((c) => { c.ports[3]!.network = '' }, null).risky).toBe(true)
    expect(of((c) => { c.networks[0]!.management = false }).risky).toBe(true)
    expect(of((c) => { c.networks.shift() }).risky).toBe(true)
    expect(of((c) => { c.rules = [] }).resets).toBe(true)
  })
  it('follows the address', () => expect(of((c) => { c.networks[0]!.address = '10.9.0.1/24' })).toMatchObject({ moves: '10.9.0.1', risky: true, seconds: 300 }))
})

/** A router and a network that can fail, with a clock that only moves when someone waits. */
class World implements Outside {
  clock = 0
  saved: Saved | null = null
  seen: string[] = []
  alive = true
  onPost: 'fine' | 'lost' | Refused = 'fine'
  cutFor = 0 // seconds without connection after applying
  pending: { from: number; to: number; until: number; nonce: string } | null = null
  gen = 5
  log: Change[] = [{ time: '', from: 4, to: 5, result: 'confirmed' }]
  cutUntil = 0
  confirmLost = false
  state!: State
  now = () => this.clock
  save = (s: Saved | null) => { this.saved = s }
  changed = (s: State) => { this.state = s; if (s.phase !== this.seen.at(-1)) this.seen.push(s.phase) }
  sleep = async (ms: number) => { await new Promise((r) => setImmediate(r)); if (!this.alive) await new Promise(() => {}); this.clock += ms }
  end(result: Change['result'], reason?: string) {
    const { from, to } = this.pending!
    this.pending = null
    this.log.unshift({ time: '', from, to, result, ...(reason ? { reason } : {}) })
    if (result !== 'confirmed') this.gen = from
  }
  async request<T>(method: string, path: string, body?: unknown): Promise<T> {
    await new Promise((r) => setImmediate(r))
    if (this.pending && this.clock >= this.pending.until) this.end('reverted', 'not confirmed in time')
    const q = body as { nonce: string; seconds: number }
    if (path === '/api/config') {
      if (this.onPost instanceof Refused) throw this.onPost
      this.pending = { from: 5, to: 7, until: this.clock + q.seconds * 1000, nonce: q.nonce }
      this.gen = 7
      this.cutUntil = this.clock + this.cutFor * 1000
      if (this.onPost === 'lost') throw new Unreachable()
      return { gen: 7, seconds: q.seconds } as T
    }
    if (this.clock < this.cutUntil && this.pending) throw new Unreachable()
    if (path === '/api/status') return { gen: this.gen, pending: this.pending && { from: 5, to: 7 }, left: this.pending ? (this.pending.until - this.clock) / 1000 : 0 } as Status as T
    if (path === '/api/history') return this.log as T
    if (path === '/api/config/confirm') {
      if (!this.pending || q.nonce !== this.pending.nonce) throw new Refused(422, 'no')
      this.end('confirmed')
      if (this.confirmLost) { this.confirmLost = false; throw new Unreachable() }
      return undefined as T
    }
    if (path === '/api/config/rollback') { this.end('reverted', 'undone by the administrator'); return undefined as T }
    throw new Error(path + method)
  }
  async until(test: (s: State) => boolean) {
    for (let i = 0; i < 5000; i++) { if (test(this.state)) return; await new Promise((r) => setImmediate(r)) }
    throw new Error(`stuck in ${JSON.stringify(this.state)}`)
  }
}
const saved: Saved = { nonce: 'n'.repeat(16), last: 6, seconds: 60, moves: null }
function begin(setup: (w: World) => void = () => {}) {
  const w = new World()
  setup(w)
  const c = new Commit(w)
  void c.start(5, conf, saved)
  return { w, c }
}

describe('apply and confirm', () => {
  it('keeps a change once the connection is proven', async () => {
    const { w, c } = begin()
    await w.until((s) => s.phase === 'waiting')
    expect(w.state.proven).toBe(false)
    await w.until((s) => s.proven)
    await c.keep()
    expect([w.seen, w.saved, w.log[0]!.result]).toEqual([['sending', 'waiting', 'confirming', 'kept'], null, 'confirmed'])
  })
  it('undoes on request', async () => {
    const { w, c } = begin()
    await w.until((s) => s.phase === 'waiting')
    await c.undo()
    expect([w.state.phase, w.state.reason]).toEqual(['undone', 'undone by the administrator'])
  })
  it('says when nobody confirmed', async () => {
    const { w } = begin()
    await w.until((s) => s.phase === 'undone')
    expect([w.state.reason, w.state.lost]).toEqual(['not confirmed in time', false])
  })
  it('explains a cut connection', async () => {
    const { w } = begin((x) => { x.cutFor = 999; x.onPost = 'lost' })
    await w.until((s) => s.phase === 'undone')
    expect([w.state.reason, w.state.lost]).toEqual(['not confirmed in time', true])
  })
  it('explains a connection that was cut after the answer', async () => {
    const { w } = begin((x) => { x.cutFor = 999 })
    await w.until((s) => s.phase === 'undone')
    expect(w.state.lost).toBe(true)
  })
  it('finds its change after a short interruption', async () => {
    const { w, c } = begin((x) => { x.cutFor = 20; x.onPost = 'lost' })
    await w.until((s) => s.proven)
    expect(w.state.lost).toBe(false)
    await c.keep()
    expect(w.state.phase).toBe('kept')
  })
  it('shows a refusal', async () => {
    const { w } = begin((x) => { x.onPost = new Refused(409, 'someone else') })
    await w.until((s) => s.phase === 'refused')
    expect([w.state.code, w.state.error, w.saved]).toEqual([409, 'someone else', null])
  })
  it('notices that the change never arrived', async () => {
    const w = new World(), c = new Commit(w)
    c.resume(saved)
    await w.until((s) => s.phase === 'refused')
    expect(w.state.error).toBe('')
  })
  it('waits for the change after opening a link, and never claims an older one', async () => {
    const w = new World(), c = new Commit(w)
    c.resume({ ...saved, last: 0 })
    await w.until((s) => s.phase === 'refused')
    expect(w.state.code).toBe(-1)
    c.resume({ ...saved, last: 0 })
    await w.sleep(1)
    await w.request('POST', '/api/config', { nonce: saved.nonce, seconds: 60 })
    await w.until((s) => s.proven)
    await c.keep()
    expect(w.state.phase).toBe('kept')
  })
  it('notices that it was kept although the answer got lost', async () => {
    const { w, c } = begin((x) => { x.confirmLost = true })
    await w.until((s) => s.proven)
    await c.keep()
    await w.until((s) => s.phase === 'kept')
  })
  it('continues after a reload', async () => {
    const { w } = begin()
    await w.until((s) => s.phase === 'waiting')
    const c = new Commit(w)
    c.resume(w.saved!)
    await w.until((s) => s.proven)
    await c.keep()
    expect(w.state.phase).toBe('kept')
  })
})

describe('alert channels in the review', () => {
  it('say what changes, and never show the webhook', () => {
    const a = base(), b = clone(a)
    b.alerts = { channels: [{ name: 'team', type: 'discord', url: 'https://discord.com/api/webhooks/9/secret', events: ['wan.down'] }] }
    const added = diff(a, b).map((l) => l.text).join('\n')
    expect(added).toContain('Alert channel team: new, service Discord, webhook new, sends Internet down')
    expect(added).not.toContain('secret')
    const c = clone(b)
    c.alerts!.channels![0] = { ...c.alerts!.channels![0]!, url: 'hidden', details: true }
    const after = clone(c)
    after.alerts!.channels![0]!.events.push('wan.up')
    expect(diff(c, after).map((l) => l.text)).toEqual(['Alert channel team: sends Internet down → Internet down, Internet back'])
    expect(diff(after, base()).map((l) => l.text)).toEqual(['Alert channel team: deleted'])
  })
})

describe('telegram and email channels in the review', () => {
  it('never show the token or the password', () => {
    const a = base(), b = clone(a)
    b.alerts = { channels: [
      { name: 'phone', type: 'telegram', token: '123:SECRETsecretSECRETsecret', chat: '-100', events: ['wan.down'] },
      { name: 'mail', type: 'email', server: 'smtp.example.com', security: 'tls', user: 'router', password: 'pass-word-1', from: 'gate@example.com', to: ['a@example.com', 'b@example.com'], events: ['vpn.down'] },
    ] }
    const added = diff(a, b).map((l) => l.text)
    expect(added).toEqual([
      'Alert channel phone: new, service Telegram, bot token new, chat -100, sends Internet down',
      'Alert channel mail: new, service Email, mail server smtp.example.com:465, TLS, login router, password new, from gate@example.com, to a@example.com, b@example.com, sends VPN down',
    ])
    const c = clone(b)
    c.alerts!.channels![0]!.token = 'hidden'
    c.alerts!.channels![1]!.password = 'hidden'
    const d = clone(c)
    d.alerts!.channels![1]!.password = 'another'
    d.alerts!.channels![1]!.port = 2465
    expect(diff(c, d).map((l) => l.text)).toEqual(['Alert channel mail: mail server smtp.example.com:465, TLS → smtp.example.com:2465, TLS', 'Alert channel mail: password unchanged → new'])
    expect(JSON.stringify(diff(a, b)) + JSON.stringify(diff(c, d))).not.toMatch(/SECRET|pass-word|another/)
  })
})

describe('packages', () => {
  it('are said in words, and follow a renamed network', () => {
    expect(texts(base(), (c) => { setPackage(c, 'tailscale', '1.106.6'); c.tailscale = { manage: true, networks: [c.networks[0]!.name] } })).toEqual([
      'Package tailscale: new, version 1.106.6', 'Tailscale: manage the router off → on', `Tailscale: reachable networks none → ${base().networks[0]!.name}`])
    const c = base(), old = c.networks[0]!.name
    setPackage(c, 'tailscale', '1'); c.tailscale = { networks: [old] }
    renameNetwork(c, old, 'fresh')
    expect(c.tailscale.networks).toEqual(['fresh'])
    expect(usesOfNetwork(c, 'fresh')).toContain('Tailscale')
    removePackage(c, 'tailscale')
    expect([c.packages, c.tailscale]).toEqual([[], undefined])
    expect([older('1.9', '1.10'), older('2.0', '1.99')]).toEqual([true, false])
  })
  it('the range of a NetBird network', () => {
    for (const x of ['10.100.0.0/16', '172.16.0.0/12', '192.168.7.0/24', '100.64.0.0/10', '100.70.0.0/16']) expect(badNetBirdRange(x), x).toBe(false)
    for (const x of ['10.100.0.1/16', '10.100.0.0/25', '172.0.0.0/8', '8.8.0.0/16', '0.0.0.0/0', '10.100.0.0', 'fd00::/64', 'x']) expect(badNetBirdRange(x), x).toBe(true)
  })
  it('NetBird, the same way', () => {
    expect(texts(base(), (c) => { setPackage(c, 'netbird', '0.85.2'); c.netbird = { manage: true, management_url: 'https://nb.example.eu', networks: [c.networks[0]!.name] } })).toEqual([
      'Package netbird: new, version 0.85.2', 'NetBird: manage the router off → on', `NetBird: reachable networks none → ${base().networks[0]!.name}`, 'NetBird: server automatic → https://nb.example.eu'])
    const c = base(), old = c.networks[0]!.name
    setPackage(c, 'netbird', '1'); c.netbird = { networks: [old] }
    renameNetwork(c, old, 'fresh')
    expect(c.netbird.networks).toEqual(['fresh'])
    expect(usesOfNetwork(c, 'fresh')).toContain('NetBird')
    setPackage(c, 'zerotier', '1'); c.zerotier = [{ name: 'office', id: '8056c2e21c000001', range: '10.147.17.0/24', networks: ['fresh'] }]
    expect(usesOfNetwork(c, 'fresh')).toContain('ZeroTier office')
    renameNetwork(c, 'fresh', 'again')
    expect(c.zerotier[0]!.networks).toEqual(['again'])
    removePackage(c, 'zerotier')
    expect(c.zerotier).toBeUndefined()
    removePackage(c, 'netbird')
    expect([c.packages, c.netbird]).toEqual([[], undefined])
  })
  it('CrowdSec: what may go on its list of never blocked addresses', () => {
    for (const x of ['203.0.113.5', '198.51.100.0/24', '2001:db8::1', '2001:db8::/32']) expect(address(x), x).toBe(true)
    for (const x of ['', '203.0.113', '203.0.113.256', '0.0.0.0/0', '10.0.0.0/33', '01.2.3.4', 'example.eu', '2001:db8::/129', '::g', '1.2.3.4/8/9']) expect(address(x), x).toBe(false)
    const c = base()
    setPackage(c, 'crowdsec', '1.8.3'); c.crowdsec = { community: 'receive' }
    removePackage(c, 'crowdsec')
    expect([c.packages, c.crowdsec]).toEqual([[], undefined])
  })
  it('Suricata: its mode and the rules turned off, in the list of changes', () => {
    const b = base(); setPackage(b, 'suricata', '8.0.9')
    expect(texts(b, (c) => { c.suricata = { mode: 'ips', ignore: [2100498, 2018959] } })).toEqual(['Suricata: mode Tell me (IDS) → Also stop them (IPS)', 'Suricata: rules turned off none → 2100498, 2018959'])
    const c = clone(b); c.suricata = { mode: 'ips' }
    removePackage(c, 'suricata')
    expect([c.packages, c.suricata]).toEqual([[], undefined])
  })
  it('containers: their own network, addresses, names and the change summary', () => {
    const c = base()
    expect(freeContainerAddress(c)).toBeNull()
    c.networks.push({ name: 'apps', vlan: 0, address: '10.89.0.1/24' })
    makeContainerNetwork(c)
    const net = c.networks.find((n) => n.kind === 'containers')!
    expect([net.name, net.address]).toEqual(['apps1', '10.89.1.1/24'])
    // A network for containers is not a VLAN: ports cannot carry it.
    expect(vlans(c).map((n) => n.name)).not.toContain('apps1')
    expect(carried(c).map((n) => n.name)).not.toContain('apps1')
    expect(freeContainerAddress(c)).toBe('10.89.1.2')
    c.containers.push({ name: 'web', image: 'docker.io/library/nginx:1.27', network: 'apps1', address: '10.89.1.2', ports: ['80'], from: ['lan'], memory_mb: 128 })
    expect(freeContainerAddress(c)).toBe('10.89.1.3')
    expect(usesOfNetwork(c, 'apps1')).toEqual(['container web'])
    expect(usesOfNetwork(c, 'lan')).toContain('container web')
    renameNetwork(c, 'lan', 'home')
    expect(c.containers[0]!.from).toEqual(['home'])
    expect(texts(base(), (x) => { x.networks.push(clone(net)); x.containers = clone(c.containers) })).toContain(
      'Container web: new, image docker.io/library/nginx:1.27, address apps1, 10.89.1.2, ports 80, reachable from home, memory 128 MB, shared memory 64 MB, processors 1, runs on')
  })
})

describe('smart queues', () => {
  it('counts the bytes of the line as the router does', () => {
    expect(overhead('ethernet', false, false)).toBe(38)
    expect(overhead('vdsl', true, true)).toBe(34)
    expect(overhead('adsl', true, false)).toBe(40)
    expect(overhead('docsis', false, true)).toBe(22)
  })
  it('grades the delay by the worse direction', () => {
    const x = { wan: 'wan1', time: '', shaped: false, idle_ms: 10, down_ms: 25, up_ms: 12, down_kbit: 1, up_kbit: 1 }
    expect(grade(x)).toBe('good')
    expect(grade({ ...x, up_ms: 90 })).toBe('fair')
    expect(grade({ ...x, down_ms: 400 })).toBe('bad')
  })
  it('says when they change', () => {
    const b = base(), a = clone(b)
    Object.assign(a.wans[0]!, { down_kbit: 100000, up_kbit: 20000, queues: { link: 'vdsl' } })
    const text = diff(b, a).map((c) => c.text)
    expect(text).toContain('Internet connection wan1: smart queues off → on')
    expect(text).toContain('Internet connection wan1: kind of line Fibre, Ethernet or other → VDSL')
    const c = clone(a); c.wans[0]!.queues = { off: true, link: 'vdsl' }
    expect(diff(a, c).map((x) => x.text)).toEqual(['Internet connection wan1: smart queues on → off'])
  })
})

describe('WireGuard server', () => {
  it('takes a free range, and its range is one of all ranges', () => {
    expect(freeRange(uses(base()), 'wgserver', 24)).toBe('10.100.0.0/24')
    const b = base()
    b.wireguard = [{ name: 'home', range: '10.0.20.0/24' }]
    expect(uses(b)).toContainEqual({ kind: 'wgserver', name: 'home', range: '10.0.20.0/24' })
    expect(conflictsOf(b, 'wgserver', 'home')).toEqual(['network iot (10.0.20.0/24) and WireGuard server home (10.0.20.0/24) overlap: change the range of WireGuard server home'])
  })
  it('checks ranges and hands out addresses', () => {
    expect(['10.255.0.0/24', '10.255.0.1/24', '10.0.0.0/8', '10.9.9.0/30', '100.64.0.0/24', '172.16.4.0/22'].map(badWgRange)).toEqual([false, true, true, true, true, false])
    expect(nextPeerAddress('10.255.0.0/24', [])).toBe('10.255.0.2')
    expect(nextPeerAddress('10.255.0.0/24', ['10.255.0.2', '10.255.0.4'])).toBe('10.255.0.3')
    expect(nextPeerAddress('10.255.0.0/30', ['10.255.0.2'])).toBe('')
  })
  it('says what changes, and keeps networks in step', () => {
    const b = base()
    b.wireguard = [{ name: 'home', peers: [{ name: 'phone', address: '10.255.0.2', reach: 'networks', networks: ['iot'], public_key: 'p1', private_key: 'hidden' }] }]
    expect(texts(b, (a) => { a.wireguard![0]!.peers![0]!.reach = 'all'; delete a.wireguard![0]!.peers![0]!.networks; a.wireguard![0]!.host = 'home.example.eu' })).toEqual([
      'WireGuard server home: address for devices the internet address of the moment → home.example.eu',
      'WireGuard device phone: may reach the router and iot → everything, also the internet',
    ])
    expect(texts(b, (a) => { a.wireguard![0]!.peers!.push({ name: 'laptop', address: '10.255.0.3', reach: 'router' }) })).toEqual(['WireGuard device laptop: new, name laptop, address 10.255.0.3, may reach only the router'])
    expect(texts(b, (a) => { delete a.wireguard })).toEqual(['WireGuard server home: deleted', 'WireGuard device phone: deleted'])
    expect(usesOfNetwork(b, 'iot')).toContain('WireGuard device phone')
    renameNetwork(b, 'iot', 'things')
    expect(b.wireguard[0]!.peers![0]!.networks).toEqual(['things'])
  })
})

describe('several WireGuard servers', () => {
  const two = () => { const b = base(); b.wireguard = [{ name: 'home', range: '10.100.0.0/24', peers: [{ name: 'phone', reach: 'all', public_key: 'p1' }] }, { name: 'work', range: '10.100.1.0/24', wans: ['wan1'], peers: [{ name: 'phone', reach: 'all', public_key: 'p2' }] }]; return b }
  it('names the server of a device, and follows a server to its new name', () => {
    expect(texts(two(), (a) => { a.wireguard![1]!.peers![0]!.reach = 'router' })).toEqual(['WireGuard device phone (work): may reach everything, also the internet → only the router'])
    expect(texts(two(), (a) => { a.wireguard![1]!.name = 'office' })).toEqual(['WireGuard server office: name work → office'])
    expect(texts(two(), (a) => { a.wireguard!.reverse() })).not.toContain('WireGuard server home: deleted')
    expect(texts(two(), (a) => { a.wireguard![0]!.off = true })).toEqual(['WireGuard server home: state Turned on → Turned off'])
    expect(texts(two(), (a) => { a.wireguard!.push({ name: 'club', range: '10.100.2.0/24', port: 51822 }) })).toEqual(['WireGuard server club: new, name club, port 51822, internet connections all, address for devices the internet address of the moment, address range 10.100.2.0/24'])
  })
  it('follows a connection to its new name, and does not lose it', () => {
    const b = two()
    expect(usesOfExit(b, 'wan1')).toContain('WireGuard server work')
    renameExit(b, 'wan1', 'fiber')
    expect(b.wireguard![1]!.wans).toEqual(['fiber'])
  })
  it('counts who tried them for the dashboard', () => {
    const s = (name: string, strangers: number, more = {}) => ({ name, strangers, peers: [], ...more })
    expect(attack({ wireguard: [s('home', 3), s('work', 4, { flood: true }), s('old', 9, { off: true })] }, []).wireguard).toEqual({ strangers: 7, flooded: ['work'] })
    expect(attack({ wireguard: [s('old', 9, { off: true })] }, []).wireguard).toBeUndefined()
  })
})

describe('the assistant', () => {
  const preview = (body: string): AssistantPreview => ({ id: 'x', provider: 'Mistral', eu: true, expires: '', request: { method: 'POST', url: 'https://api.mistral.ai/v1/chat/completions', header: {}, body } })
  it('shows the body as it is, broken into lines if it is JSON', () => {
    expect(readable('{"a":[1,"<hidden:wan1-address>"]}')).toBe('{\n  "a": [\n    1,\n    "<hidden:wan1-address>"\n  ]\n}')
    expect(readable('not json')).toBe('not json')
  })
  it('says how much leaves the router', () => {
    expect(size(preview('x'.repeat(10)))).toBe('10 bytes')
    expect(size(preview('é'.repeat(1024)))).toBe('2 KB')
  })
  it('takes a proposal only for the configuration it was made for', () => {
    expect(blocked({ title: 't', explanation: '', gen: 4, config: conf }, 4)).toBe('')
    expect(blocked({ title: 't', explanation: '', gen: 3, config: conf }, 4)).toContain('changed since')
    expect(blocked({ title: 't', explanation: '', gen: 4, problem: 'sets passwords' }, 4)).toContain('cannot be used')
  })
})

it('sizes of files and time left', () => {
  expect([24, 2048, 1536 * 1024, 50 * 1024 * 1024].map(bytes)).toEqual(['24 bytes', '2.0 KB', '1.5 MB', '50 MB'])
  expect([-1, 9, 75, 3600].map(clock)).toEqual(['0:00', '0:09', '1:15', '60:00'])
})

describe('the devices', () => {
  const c = (ip: string, hostname: string, network = 'lan', more = {}): Client => ({ mac: '02:00:00:00:00:0a', ip, hostname, network, port: 'lan1', last_seen: '', ...more })
  const list = [c('10.0.10.5', 'printer'), c('10.0.10.6', '', 'lan', { ipv6: ['2001:db8::6'] }), c('10.0.20.5', 'printer', 'iot')]
  it('are found by every word, in any case, by name and by address', () => {
    expect(matches('PRINT 10.5', 'Printer', '10.0.10.5')).toBe(true)
    expect(matches('print scan', 'Printer')).toBe(false)
    expect(inNetwork(list, 'lan', 'printer').map((x) => x.ip)).toEqual(['10.0.10.5'])
    expect(inNetwork(list, 'lan', '2001:db8::6').map((x) => x.ip)).toEqual(['10.0.10.6'])
    expect(inNetwork(list, 'iot', '')).toHaveLength(1)
  })
  it('take the name of a container from its address', () => {
    const web = { name: 'web', image: 'x', network: 'lan', address: '10.0.10.6' }
    expect(nameOf(list[1]!, [web])).toBe('web')
    expect(nameOf(list[0]!, [web])).toBe('printer')
    expect(inNetwork(list, 'lan', 'web', [web])).toHaveLength(1)
  })
  it('of a VPN have a key each, also without an address or a name', () => {
    const d = (name?: string, ...addresses: string[]) => ({ ...(name ? { name } : {}), addresses, state: 'offline' as const })
    const l = [d('nas'), d('nas'), d(), d(), d('pc', '100.64.0.2'), d('tv', '100.64.0.2'), d('nas#2')]
    const keys = keyed(l).map((x) => x.key)
    expect(keys.every(Boolean)).toBe(true)
    expect(new Set(keys).size).toBe(l.length)
    expect(keys[4]).toBe('100.64.0.2')
    // The search does not give a device another key.
    expect(inVPN({ kind: 'netbird', up: true, devices: l }, 'NetBird', 'tv')[0]!.key).toBe(keys[5])
  })
  it('are asked for one at a time', async () => {
    let asked = 0, answer = () => {}
    const load = oneAtATime(() => { asked++; return new Promise<void>((r) => { answer = r }) })
    const first = load()
    await load(); await load()
    expect(asked).toBe(1)
    await load(true) // the configuration changed meanwhile
    answer(); await Promise.resolve(); await Promise.resolve()
    expect(asked).toBe(2)
    answer(); await first
    void load()
    expect(asked).toBe(3)
  })
  it('of a VPN are found by owner and by the name of the VPN', () => {
    const g = { kind: 'zerotier' as const, name: 'family', up: true, devices: [{ name: 'nas', addresses: ['10.147.17.9'], state: 'online' as const, owner: 'anna@example.org' }] }
    expect(vpnKey(g)).toBe('zerotier:family')
    expect(vpnKey({ kind: 'netbird' })).toBe('netbird')
    for (const s of ['anna', 'zerotier nas', '147.17']) expect(inVPN(g, 'ZeroTier: family', s), s).toHaveLength(1)
    expect(inVPN(g, 'ZeroTier: family', 'iot')).toHaveLength(0)
  })
})

describe('the dashboard', () => {
  const now = Date.parse('2026-12-23T12:00:00Z'), at = (h: number) => new Date(now - h * 3600_000).toISOString()
  const cs = (more = {}) => ({ state: 'on' as const, noticed: [], community: 0, refused: 0, ...more })
  const alert = (more = {}) => ({ id: 1, time: at(1), first: at(1), count: 1, sid: 1, rule: 'r', category: 'c', severity: 2, proto: 'TCP', from: '10.0.10.42:5000', to: '192.0.2.9:80', blocked: false, ...more })
  const ids = (alerts: ReturnType<typeof alert>[] = [], more = {}) => ({ state: 'on' as const, mode: 'ids' as const, checked: '', packets: 1, missed: 0, blocked: 0, alerts, ...more })
  const level = (s: Parameters<typeof attack>[0]) => attack(s, [], now).level
  it('says whether the router is under attack', () => {
    expect(level({})).toBe('nobody')
    expect(level({ crowdsec: cs() })).toBe('quiet')
    expect(level({ crowdsec: cs({ refused: 3 }) })).toBe('tried')
    expect(level({ crowdsec: cs({ noticed: [{ address: '192.0.2.1', reason: 'scan', until: '' }] }) })).toBe('tried')
    expect(level({ crowdsec: cs({ noticed: [{ address: '192.0.2.1', reason: 'thermopylae/manual', until: '' }] }) })).toBe('quiet') // you did that
    expect(level({ crowdsec: cs({ state: 'starting' }) })).toBe('blind')
    expect(level({ crowdsec: cs({ problem: 'x' }), suricata: ids() })).toBe('blind')
    expect(level({ suricata: ids([alert()]) })).toBe('tried')
    expect(level({ suricata: ids([alert({ time: at(30), severity: 1 })]) })).toBe('quiet') // yesterday
    expect(level({ suricata: ids([alert({ severity: 1, blocked: true })], { mode: 'ips', blocked: 4 }) })).toBe('tried')
    // Something dangerous that was not stopped matters more than anything else.
    const a = attack({ crowdsec: cs({ problem: 'x' }), suricata: ids([alert({ id: 1, severity: 1, time: at(5) }), alert({ id: 2, severity: 1, from: '192.0.2.9:80', to: '10.0.10.42:1' })]) }, [], now)
    expect([a.level, a.look.map((x) => [x.id, x.inside])]).toEqual(['look', [[2, false], [1, true]]])
  })
  const clients: Client[] = [{ mac: '02:00:00:00:00:0a', ip: '10.0.10.42', ipv6: ['2001:db8::42'], hostname: 'laptop', network: 'lan', port: '', last_seen: '' }]
  it('knows who is at home, with names', () => {
    for (const x of ['10.0.10.42:80', '172.20.1.1', '192.168.1.1', '[fd00::1]:80', 'fd00::1', '2001:db8::42', '[2001:db8::42]:443']) expect(inside(x, clients), x).toBe(true)
    for (const x of ['192.0.2.1:80', '172.32.0.1', '2001:db8::43', '[2001:db8::43]:443']) expect(inside(x, clients), x).toBe(false)
    expect(who('[2001:db8::42]:443', clients)).toBe('laptop')
    expect(who('192.0.2.1:80', clients)).toBe('192.0.2.1')
  })
  it('names who used traffic, also in a VPN and in a container', () => {
    const c = { containers: [{ name: 'photos', image: 'x', network: 'apps', address: '10.88.0.2' }], wireguard: [{ name: 'work' }, { name: 'home', peers: [{ name: 'phone', address: '10.100.0.2', reach: 'all' as const, public_key: '', private_key: '' }] }] }
    const say = (d: Parameters<typeof user>[0]) => user(d, clients, c)
    expect(say({ mac: '02:00:00:00:00:0a', addresses: ['2001:db8::9'], down: 1, up: 1 })).toEqual({ name: 'laptop', address: '10.0.10.42' })
    expect(say({ addresses: ['10.100.0.2'], down: 1, up: 1 }).name).toBe('phone')
    expect(say({ addresses: ['10.100.0.2', 'fd3c:9e4b:1a07::2'], down: 1, up: 1 })).toEqual({ name: 'phone', address: '10.100.0.2' })
    expect(say({ mac: '02:00:00:00:00:99', addresses: ['10.88.0.2'], down: 1, up: 1 }).name).toBe('photos')
    expect(say({ mac: '02:00:00:00:00:98', addresses: ['10.0.10.7', '2001:db8::7'], down: 1, up: 1 })).toEqual({ name: '', address: '10.0.10.7' }) // gone, unknown
  })
  it('finds the containers that the internet reaches', () => {
    const box = (name: string, address: string, stopped = false) => ({ name, image: 'x', network: 'apps', address, ...(stopped ? { stopped } : {}) })
    const f = (port: number, to: string) => ({ wan: 'wan1', protocol: 'tcp' as const, port, to, to_port: 1 })
    const r = reachable({ containers: [box('a', '10.88.0.2'), box('b', '10.88.0.3'), box('c', '10.88.0.4', true)], forwards: [f(1, '10.88.0.2'), f(2, '10.88.0.2'), f(3, '10.88.0.4'), f(4, '10.0.10.5')] })
    expect(r.containers.map((x) => [x.name, x.off, x.ways.map((w) => w.port)])).toEqual([['a', false, [1, 2]], ['c', true, [3]]])
    expect([r.closed, r.others]).toEqual([1, 1])
    expect(reachable({})).toEqual({ containers: [], closed: 0, others: 0 })
  })
  it('draws the last hours, with gaps', () => {
    const l = lastHours({ step: 1800, to: 10_000 }, [9, 1, null, 3], 1.5)
    expect(l).toEqual([{ t: 6400, v: 1 }, { t: 8200, v: null }, { t: 10_000, v: 3 }])
    expect(path(l, (x) => x / 100, (y) => y)).toBe('M64.0,1.0h1M100.0,3.0h1')
    expect(path([{ t: 0, v: 1 }, { t: 1, v: 2 }], (x) => x, (y) => y)).toBe('M0.0,1.0L1.0,2.0')
  })
})

describe('pasting into the terminal', () => {
  it('one command waits for Enter, several lines are counted', () => {
    expect(clean('ls -l\r\n')).toEqual({ text: 'ls -l', lines: 1 })
    expect(clean('a\rb\r\nc\n\n')).toEqual({ text: 'a\nb\nc', lines: 3 })
    expect(clean('\n\n')).toEqual({ text: '', lines: 0 })
  })
  it('hidden control characters are left out', () => {
    expect(clean('ls\x1b[201~\x03;\x00 id\x7f\x9b\t€')).toEqual({ text: 'ls[201~; id\t€', lines: 1 })
  })
  it('bytes there and back', () => {
    expect(new TextDecoder().decode(decode(encode('ä€😀\x1b')))).toBe('ä€😀\x1b')
  })
})

describe('what Suricata does with kinds of traffic', () => {
  it('leaves out what is empty or the default', () => {
    expect(change(undefined, { kinds: { torrents: 'tell', tor: 'off' } })).toBeUndefined()
    expect(change({ mode: 'ips', kinds: { tor: 'stop' } }, { except: { devices: [], networks: ['lan'] } })).toEqual({ mode: 'ips', kinds: { tor: 'stop' }, except: { networks: ['lan'] } })
  })
  it('only tells what it stopped, after a change to IDS', () => {
    expect(change({ mode: 'ips', kinds: { torrents: 'stop', tor: 'stop' } }, { mode: 'ids' })).toEqual({ kinds: { tor: 'tell' } })
    expect(watch(undefined, 'torrents')).toBe('tell')
  })
})
