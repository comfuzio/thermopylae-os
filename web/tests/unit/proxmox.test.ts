// SPDX-License-Identifier: AGPL-3.0-or-later
import { describe, expect, it } from 'vitest'
import { bridgeFor, changes, inner, lanFor, linkFor, onCable, parseKeep, plainFile, readFile, subnet6, taken, toGuests, toRouter, trouble6 } from '../../src/lib/proxmox.ts'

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
