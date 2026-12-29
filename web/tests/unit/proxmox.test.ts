// SPDX-License-Identifier: AGPL-3.0-or-later
import { describe, expect, it } from 'vitest'
import { formatIP } from '../../src/lib/ip.ts'
import { alongside, bridgeFor, changes, inner, lanFor, linkFor, onCable, parseKeep, plainFile, readFile, routed, subnet6, taken, toGuests, toRouter, trouble6 } from '../../src/lib/proxmox.ts'

const pve = `auto lo
iface lo inet loopback

iface eno1 inet manual

auto vmbr0
iface vmbr0 inet static
	address 198.51.100.10/26
	gateway 198.51.100.1
	bridge-ports eno1
	bridge-stp off
	bridge-fd 0
# my first bridge

source /etc/network/interfaces.d/*
`
// As a provider's installer writes it, copied from a terminal.
const card = `root@pve:~# cat /etc/network/interfaces
source /etc/network/interfaces.d/*

auto lo
iface lo inet loopback
iface lo inet6 loopback

auto enp0s31f6
iface enp0s31f6 inet static
  address 198.51.100.10
  netmask 255.255.255.192
  gateway 198.51.100.1
  up route add -net 198.51.100.0 netmask 255.255.255.192 gw 198.51.100.1 dev enp0s31f6

iface enp0s31f6 inet6 static
  address 2001:db8::2
  netmask 64
  gateway fe80::1
root@pve:~#
`
const usual = parseKeep('22, 8006').keep

describe('reading', () => {
  it('finds the way out on a bridge and on a card', () => {
    expect(readFile(pve)!.uplink).toEqual({ name: 'vmbr0', address: '198.51.100.10', bits: 26, gateway: '198.51.100.1', bridge: true })
    expect(readFile(card.replaceAll('\n', '\r\n'))!.uplink).toEqual({ name: 'enp0s31f6', address: '198.51.100.10', bits: 26, gateway: '198.51.100.1', bridge: false })
    expect(readFile('auto eth0\niface eth0 inet dhcp')!.uplink).toMatchObject({ name: 'eth0', address: '' })
    expect(readFile('auto lo\niface lo inet loopback')!.uplink).toBeNull()
    for (const x of ['', 'hello', '203.0.113.40/29']) expect(readFile(x)).toBeNull()
    expect(readFile('address 1.2.3.4\nauto lo')!.strange).toEqual(['address 1.2.3.4'])
  })
  it('sees rules that forward ports already, and addresses that the host has', () => {
    const f = readFile(pve + '\nauto vmbr1\niface vmbr1 inet static\n\taddress 10.0.0.1/24\n\tpost-up iptables -t nat -A PREROUTING -i vmbr0 -p tcp --dport 443 -j DNAT --to 10.0.0.2\n\tpost-down iptables -t nat -D PREROUTING -i vmbr0 -p tcp --dport 443 -j DNAT --to 10.0.0.2\nauto vmbr0:1\niface vmbr0:1 inet static\n\taddress 203.0.113.41/32\n')!
    expect(f.forwards).toHaveLength(1)
    expect(taken(f, ['203.0.113.40/29'])).toEqual(['203.0.113.41'])
    expect(bridgeFor(f)).toBe('vmbr2')
  })
  it('takes the ports that the host keeps', () => {
    expect(parseKeep('22 8006,51820/udp 5900-5999')).toEqual({ keep: { tcp: ['22', '8006', '5900:5999'], udp: ['51820'] }, wrong: [] })
    expect(parseKeep('0 70000 ssh 9-8').wrong).toHaveLength(4)
  })
})

describe('the way through the router', () => {
  it('changes no line that was there', () => {
    for (const x of [pve, card]) {
      const f = readFile(x)!, now = toRouter(f, ['203.0.113.40/29'], true, usual)
      expect(now.startsWith(f.lines.join('\n'))).toBe(true)
    }
    expect(readFile(card)!.lines[0]).toBe('source /etc/network/interfaces.d/*')
  })
  it('can be pasted again, with one more address or without any', () => {
    for (const x of [pve, card]) {
      const one = toRouter(readFile(x)!, [], true, usual), f = readFile(one)!
      expect(f.before).toEqual({ name: bridgeFor(readFile(x)!), six: '', way: 'routed', extras: [], keep: '22, 8006', share: true })
      expect(toRouter(f, [], true, usual)).toBe(one)
      const more = toRouter(f, ['203.0.113.40/29', '192.0.2.7/32'], true, parseKeep('22, 8006, 51820/udp').keep)
      expect(readFile(more)!.before).toMatchObject({ extras: ['203.0.113.40/29', '192.0.2.7/32'], keep: '22, 8006, 51820/udp' })
      expect(more).toContain('post-up ip route replace 192.0.2.7/32 via 172.31.255.2 dev vmbr1 proto 84\n')
      expect(toRouter(readFile(more)!, [], true, usual)).toBe(one)
      expect(readFile(more)!.lines).toEqual(readFile(x)!.lines)
    }
  })
  it('never sends on the ports of the host', () => {
    const text = toRouter(readFile(pve)!, [], true, usual)
    expect(text.indexOf('--dports 22,8006 -j RETURN')).toBeGreaterThan(0)
    expect(text.indexOf('--dports 22,8006 -j RETURN')).toBeLessThan(text.indexOf('-j DNAT'))
    expect(text).toContain('-A to-router -d 198.51.100.10 -p tcp -j DNAT')
    const own = toRouter(readFile(pve)!, ['192.0.2.7/32'], false, usual)
    expect(own).not.toContain('DNAT')
    expect(readFile(own)!.before).toMatchObject({ way: 'routed', share: false })
  })
  it('leaves out a private range that is in use', () => {
    expect(linkFor(readFile(pve)!).router).toBe('172.31.255.2')
    expect(linkFor(readFile(pve + 'iface x inet static\n\taddress 172.31.0.1/16\n')!).router).toBe('172.30.255.2')
  })
  it('works for a server that is not there yet', () => {
    expect(toRouter(readFile(plainFile('eno1', '198.51.100.10', '198.51.100.1'))!, [], true, usual)).toContain('auto vmbr1\n')
  })
})

describe('IPv6', () => {
  const S = '2001:db8::/64'
  it('leaves the host one address, and sends the subnet on', () => {
    const f = readFile(card)!
    expect([subnet6(f), trouble6(f, S)]).toEqual([S, ''])
    const text = toRouter(f, [], true, usual, S)
    expect(text).toContain('iface enp0s31f6 inet6 static\n  address 2001:db8::2/128\n  gateway fe80::1\n')
    expect(text).toContain('\tpost-up ip -6 addr replace fd5f:41c5:9e07::1/64 dev vmbr1 nodad\n\tpost-up ip -6 route replace 2001:db8::/64 via fd5f:41c5:9e07::2 dev vmbr1 proto 84\n')
    // Pasted again, nothing is lost and nothing comes twice.
    const again = readFile(text)!
    expect(again.before).toMatchObject({ six: S, extras: [] })
    expect(subnet6(again)).toBe(S)
    expect(toRouter(again, [], true, usual, S)).toBe(text)
    expect(toRouter(again, [], true, usual)).not.toContain('ip -6 route replace')
    expect(toRouter(again, [], true, usual)).toContain('address 2001:db8::2/64\n')
  })
  it('moves the host away from the address that the router gets', () => {
    const one = readFile(card.replace('2001:db8::2', '2001:db8::1'))!
    expect(toRouter(one, [], true, usual, S)).toContain('address 2001:db8::2/128')
    expect(toGuests(one, [], S)).toContain('address 2001:db8::1/128')
  })
  it('writes what is missing, for the provider that has fe80::1', () => {
    expect(toRouter(readFile(pve)!, [], true, usual, S)).toContain('\tbridge-fd 0\n\niface vmbr0 inet6 static\n\taddress 2001:db8::2/128\n\tgateway fe80::1\n# my first bridge\n')
    expect(toGuests(readFile(pve)!, [], S)).toContain('ip -6 route replace 2001:db8::/64 dev vmbr1 proto 84')
  })
  it('knows where it cannot work', () => {
    const cable = readFile(card.replace('fe80::1', '2001:db8::ff'))!, auto = readFile(pve + '\niface vmbr0 inet6 auto\n')!
    expect([trouble6(cable, S), subnet6(cable), trouble6(auto, S), subnet6(auto)]).toEqual(['cable', '', 'auto', ''])
    expect(taken(readFile(card + '\nauto vmbr5\niface vmbr5 inet6 static\n\taddress 2001:db8::3/64\n')!, [], S)).toEqual(['2001:db8::3'])
  })
})

describe('the other ways', () => {
  it('is the gateway of virtual machines', () => {
    const text = toGuests(readFile(pve)!, ['203.0.113.40/29', '192.0.2.7/32'])
    expect(text).toContain('\taddress 203.0.113.41/29\n\taddress 198.51.100.10/32\n')
    expect(text).toContain('ip route replace 192.0.2.7/32 dev vmbr1 proto 84')
    expect(readFile(text)!.before).toMatchObject({ way: 'bridge', extras: ['203.0.113.40/29', '192.0.2.7/32'] })
    expect(toGuests(readFile(text)!, ['203.0.113.40/29', '192.0.2.7/32'])).toBe(text)
  })
  it('moves the address from a card to a bridge, IPv6 and routes too', () => {
    const text = onCable(readFile(card)!)
    expect(text).toContain('iface enp0s31f6 inet manual\n\nauto vmbr0\niface vmbr0 inet static\n  address 198.51.100.10\n')
    expect(text).toContain('gw 198.51.100.1 dev vmbr0\n\tbridge-ports enp0s31f6\n')
    expect(text).toContain('iface vmbr0 inet6 static\n  address 2001:db8::2')
    expect(readFile(text)!.uplink).toMatchObject({ name: 'vmbr0', bridge: true })
    expect(onCable(readFile(pve)!)).toBe(readFile(pve)!.lines.join('\n') + '\n')
  })
})

it('shows what changes, and only that', () => {
  const f = readFile(pve)!, now = changes(pve, toRouter(f, [], true, usual))
  expect(now.some((l) => l.mark === '-')).toBe(false)
  expect(now.filter((l) => !l.mark).map((l) => l.text)).toEqual(pve.trimEnd().split('\n'))
  expect(changes('a\nb\nc', 'a\nx\nc').map((l) => l.mark + l.text)).toEqual(['a', '-b', '+x', 'c'])
  expect(changes(pve, pve).every((l) => !l.mark)).toBe(true)
})

describe('the bridge behind the router', () => {
  it('comes once, stays, and is not mistaken for ours', () => {
    for (const x of [pve, card]) {
      const f = readFile(x)!, name = lanFor(f)
      expect(inner(f)).toBe('')
      const one = toRouter(f, [], true, usual, '', true), again = readFile(one)!
      expect(one.split(`auto ${name}\n`)).toHaveLength(2)
      expect(name).not.toBe(bridgeFor(f))
      expect(inner(again)).toBe(name)
      expect(toRouter(again, [], true, usual, '', true)).toBe(one)
      expect(toRouter(again, [], true, usual)).toBe(one)
      expect(toRouter(f, [], true, usual)).not.toContain('bridge-vids')
    }
  })
  it('leaves a bridge alone on which the host has an address', () => {
    expect(inner(readFile(pve + '\nauto vmbr1\niface vmbr1 inet static\n\taddress 10.0.0.1/24\n\tbridge-ports none\n')!)).toBe('')
  })
})

describe('routes the host already adds to a machine', () => {
  const base = [
    'auto lo', 'iface lo inet loopback', '',
    'iface enp0s31f6 inet manual', '',
    'auto vmbr0', 'iface vmbr0 inet static',
    '\taddress 198.51.100.10/26', '\tgateway 198.51.100.1', '\tbridge-ports enp0s31f6',
    '\tpost-up ip route add 203.0.113.41/32 dev vmbr0',
    '\tup route add -host 203.0.113.42 dev vmbr5',
    '\tpost-up ip route add 192.0.2.20/32 dev vmbr1  # a guest, routed here',
    '\tpost-up ip route add 192.168.0.0/16 via 192.168.1.1 dev vmbr4000',
    '\tpost-up ip route add 198.51.100.10/32 dev vmbr0',
    '\t#post-up ip route add 203.0.113.99/32 dev vmbr0',
    '\tpost-up iptables -t nat -A POSTROUTING -o enp0s31f6 -j MASQUERADE', '',
    'auto vmbr1', 'iface vmbr1 inet manual', '\tbridge-ports none', '',
    'source /etc/network/interfaces.d/*', '',
  ].join('\n')

  it('reads the routes and their bridge, and keeps gateway routes apart', () => {
    const f = readFile(base)!
    // The commented line and the iptables rule are not routes; the trailing comment is cut.
    expect(f.routes.map((r) => [formatIP(r.first), r.bits, r.bridge, r.gateway])).toEqual([
      ['203.0.113.41', 32, 'vmbr0', false],
      ['203.0.113.42', 32, 'vmbr5', false],
      ['192.0.2.20', 32, 'vmbr1', false],
      ['192.168.0.0', 16, 'vmbr4000', true],
      ['198.51.100.10', 32, 'vmbr0', false],
    ])
    expect(readFile(pve)!.routes).toEqual([])
    // A legacy "-net … gw … dev" line for the host's own subnet is a gateway route.
    expect(readFile(card)!.routes).toMatchObject([{ bits: 26, bridge: 'enp0s31f6', gateway: true }])
  })
  it('notes an "up" line whose dev is no interface in the file', () => {
    const f = readFile(base)!
    expect(f.badDev).toEqual([
      { line: 'up route add -host 203.0.113.42 dev vmbr5', dev: 'vmbr5', kind: 'route' },
      { line: 'post-up ip route add 192.168.0.0/16 via 192.168.1.1 dev vmbr4000', dev: 'vmbr4000', kind: 'route' },
    ])
    // enp0s31f6 and vmbr0/vmbr1 are in the file, so -o enp0s31f6 and their routes are fine.
    expect(readFile(pve)!.badDev).toEqual([])
    expect(readFile(card)!.badDev).toEqual([])
  })
  it('reads more route forms: ip -4, a full path, and after && or ;', () => {
    const one = (cmd: string) => readFile(
      'auto vmbr0\niface vmbr0 inet static\n\taddress 198.51.100.10/26\n\tgateway 198.51.100.1\n\tbridge-ports eno1\n\t' + cmd + '\n')!
    for (const cmd of [
      'up ip -4 route add 203.0.113.60/32 dev vmbr0',
      'up /sbin/ip route add 203.0.113.60/32 dev vmbr0',
      'up /usr/sbin/route add -host 203.0.113.60 dev vmbr0',
      'up sysctl -w net.ipv4.ip_forward=1 && ip route add 203.0.113.60/32 dev vmbr0',
      'post-up ip link add dummy0 type dummy ; ip route add 203.0.113.60/32 dev vmbr0',
    ]) expect(routed(one(cmd), ['203.0.113.60/32'])).toEqual({ lose: [{ ip: '203.0.113.60', bridge: 'vmbr0' }], miss: [] })
    // "ip -6" is left out.
    expect(one('up ip -6 route add 2001:db8::/64 dev vmbr0').routes).toEqual([])
  })
  it('a device the file makes itself is no fault; a firewall -o is softer than a route dev', () => {
    const made = readFile('auto vmbr0\niface vmbr0 inet static\n\taddress 198.51.100.10/26\n\tgateway 198.51.100.1\n\tbridge-ports eno1\n' +
      '\tpost-up ip link add dummy0 type dummy; ip addr add 10.9.0.1/24 dev dummy0\n' +
      '\tpost-up iptables -t nat -A POSTROUTING -o wt0 -j MASQUERADE\n' +
      '\tpost-up iptables -t nat -A POSTROUTING -o fwbr+ -j MASQUERADE\n')!
    // dummy0 is created here, fwbr+ is a wildcard: neither is flagged. wt0 is, as a rule (not "fails").
    expect(made.badDev).toEqual([{ line: 'post-up iptables -t nat -A POSTROUTING -o wt0 -j MASQUERADE', dev: 'wt0', kind: 'rule' }])
  })
  it('sees files pulled in with "source"', () => {
    expect(readFile(base)!.included).toBe(true)
    expect(readFile(base.replace('source /etc/network/interfaces.d/*', ''))!.included).toBe(false)
  })
  it('warns which addresses a machine uses, and which a block would miss', () => {
    const f = readFile(base)!
    // A /29 block: the more specific /32 routes stay with the old machine, so they would miss the router.
    expect(routed(f, ['203.0.113.40/29'])).toEqual({
      lose: [], miss: [{ ip: '203.0.113.41', bridge: 'vmbr0' }, { ip: '203.0.113.42', bridge: 'vmbr5' }],
    })
    // The same single address: our route takes it over, and the machine there loses it.
    expect(routed(f, ['192.0.2.20/32'])).toEqual({ lose: [{ ip: '192.0.2.20', bridge: 'vmbr1' }], miss: [] })
    // The host's own address, routed to itself, is not a guest.
    expect(routed(f, ['198.51.100.10/32'])).toEqual({ lose: [], miss: [] })
    // A gateway route (via a next hop) is never taken for a guest address.
    expect(routed(f, ['192.168.0.0/16'])).toEqual({ lose: [], miss: [] })
    // The host's own subnet route in the standard file is a gateway route, so nothing is flagged.
    expect(routed(readFile(card)!, ['198.51.100.0/26'])).toEqual({ lose: [], miss: [] })
  })
  const withRoutes = (...cmds: string[]) => readFile(
    'auto vmbr0\niface vmbr0 inet static\n\taddress 198.51.100.10/26\n\tgateway 198.51.100.1\n\tbridge-ports eno1\n' +
    cmds.map((c) => '\t' + c + '\n').join(''))!
  it('warns for one address out of a broader routed block', () => {
    const f = withRoutes('up ip route add 203.0.113.72/29 dev vmbr0')
    expect(routed(f, ['203.0.113.79/32'])).toEqual({ lose: [{ ip: '203.0.113.79', bridge: 'vmbr0' }], miss: [] })
    // Listed once, even when the file has both the /29 and the exact /32.
    const g = withRoutes('up ip route add 203.0.113.72/29 dev vmbr0', 'up ip route add 203.0.113.79/32 dev vmbr0')
    expect(routed(g, ['203.0.113.79/32'])).toEqual({ lose: [{ ip: '203.0.113.79', bridge: 'vmbr0' }], miss: [] })
  })
  it('a broad route to the uplink card (no bridge) is not a machine', () => {
    const f = readFile('auto eno1\niface eno1 inet static\n\taddress 198.51.100.10/26\n\tgateway 198.51.100.1\n' +
      '\tup ip route add 203.0.113.72/29 dev eno1\n')!
    expect(f.uplink).toMatchObject({ name: 'eno1', bridge: false })
    expect(routed(f, ['203.0.113.79/32'])).toEqual({ lose: [], miss: [] })
  })
  it('does not put a missed address into lose as well, and joins what remains', () => {
    const f = withRoutes('up ip route add 203.0.113.72/29 dev vmbr0',
      ...[0, 1, 2, 3, 4, 5, 6].map((n) => `up ip route add 203.0.113.${72 + n}/32 dev vmbr0`))
    // .72–.78 keep their own /32 route (miss); only .79 is left to the /29, and is taken over (lose).
    expect(routed(f, ['203.0.113.72/29'])).toEqual({
      lose: [{ ip: '203.0.113.79', bridge: 'vmbr0' }],
      miss: [{ ip: '203.0.113.72/30, 203.0.113.76/31, 203.0.113.78', bridge: 'vmbr0' }],
    })
  })
})

describe('files that the network file names with "source"', () => {
  const main = readFile('auto eno1\niface eno1 inet static\n\taddress 198.51.100.10/32\n\tgateway 198.51.100.1\n\nauto vmbr0\niface vmbr0 inet manual\n\tbridge-ports none\n\tup iptables -t nat -A PREROUTING -j DNAT --to 10.0.0.2\n\nsource /etc/network/interfaces.d/*\n')!
  const other = 'iface vmbr0 inet static\n\taddress 198.51.100.10/32\n\tup ip route add 203.0.113.72/29 dev vmbr0\n\tup iptables -t nat -A PREROUTING -j DNAT --to 10.0.0.2\n\nauto vmbr1\niface vmbr1 inet static\n\taddress 172.31.255.1/30\n\tbridge-ports none\n'
  const none = { tcp: [], udp: [] }

  it('count for the check and for what is free', () => {
    const f = alongside(main, other)
    expect(routed(main, ['203.0.113.79/32']).lose).toEqual([])
    expect(routed(f, ['203.0.113.79/32']).lose).toEqual([{ ip: '203.0.113.79', bridge: 'vmbr0' }])
    // vmbr1 and the first private range are taken over there.
    expect([bridgeFor(main), bridgeFor(f)]).toEqual(['vmbr1', 'vmbr2'])
    expect([linkFor(main).net, linkFor(f).net]).toEqual(['172.31.255.0/30', '172.30.255.0/30'])
    // vmbr0 has an address there, so it is no bridge for the networks of a router.
    expect([inner(main), inner(f)]).toEqual(['vmbr0', ''])
    expect(f.forwards).toHaveLength(1)
    expect(f.included).toBe(false)
  })
  it('never go into the new file', () => {
    const f = alongside(main, other), out = toRouter(f, ['203.0.113.79/32'], true, none)
    expect(f.pasted).toBe(main.pasted)
    expect(out).not.toMatch(/ip route add|172\.31\.255\.1/)
    expect(changes(f.pasted, out).filter((l) => l.mark === '-')).toEqual([])
    // Pasted again with them, nothing changes.
    expect(toRouter(alongside(readFile(out)!, other), ['203.0.113.79/32'], true, none)).toBe(out)
  })
  it('that are empty or something else change nothing', () => {
    expect(alongside(main, '')).toBe(main)
    expect(alongside(main, 'hello')).toBe(main)
  })
})
