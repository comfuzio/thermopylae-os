// SPDX-License-Identifier: AGPL-3.0-or-later
import { describe, expect, it } from 'vitest'
import { parseIP } from '../../src/lib/ip.ts'
import { parseKeep, plainFile, readFile } from '../../src/lib/proxmox.ts'
import { interfaces, missing, notPublic, parseBlocks, rows, wan, wan6, watched, type Plan, type Way } from '../../src/lib/subnet.ts'

const plan = (text: string, way: Way = 'routed', host = '198.51.100.10', gateway = '198.51.100.1'): Plan => ({ way, blocks: parseBlocks(text).blocks, file: readFile(plainFile('eno1', host, gateway)), share: true, keep: parseKeep('22, 8006').keep, six: parseBlocks(text).six })
const roles = (p: Plan) => rows(p).map((r) => r.role).join(' ')

it('passes an IPv6 subnet on', () => {
  expect(wan6(plan('2001:db8:1::/64'))).toEqual({ prefix: '2001:db8:1::/64', address: 'fd5f:41c5:9e07::2/64', gateway: 'fd5f:41c5:9e07::1' })
  expect([wan6(plan('')), wan6(plan('2001:db8:1::/64', 'bridge')), wan6(plan('198.51.100.0/26 2001:db8:1::/64', 'line'))]).toEqual([null, null, null])
  expect([missing(plan('2001:db8:1::/64', 'bridge')), missing(plan('', 'bridge'))]).toEqual(['', 'blocks'])
})

describe('what was pasted', () => {
  it('reads subnets, masks and single addresses', () => {
    const texts = (s: string) => parseBlocks(s).blocks.map((b) => b.text)
    expect(texts('203.0.113.40/29, 192.0.2.7')).toEqual(['203.0.113.40/29', '192.0.2.7/32'])
    expect(texts('203.0.113.40 / 29')).toEqual(['203.0.113.40/29'])
    expect(texts('203.0.113.40 255.255.255.248\n192.0.2.7')).toEqual(['203.0.113.40/29', '192.0.2.7/32'])
    expect(texts('203.0.113.40/255.255.255.248')).toEqual(['203.0.113.40/29'])
  })
  it('says what it does not take, and what it corrected', () => {
    expect(parseBlocks('203.0.113.43/29')).toMatchObject({ moved: ['203.0.113.40/29'], wrong: [] })
    expect(parseBlocks('hello 203.0.113.0/8 1.2.3.400 10.0.0.1/255.0.255.0').wrong).toHaveLength(4)
    expect(parseBlocks('2001:db8::/64')).toMatchObject({ six: '2001:db8::/64', blocks: [], wrong: [], badSix: [] })
    expect(parseBlocks('2001:DB8:0:1::2 / 64 203.0.113.41')).toMatchObject({ six: '2001:db8:0:1::/64', moved: ['2001:db8:0:1::/64'], wrong: [] })
    expect(parseBlocks('2001:db8::1 2001:db8::/80 fe80::/64 2001:db8:1::/64 2001:db8:2::/64')).toMatchObject({ six: '2001:db8:1::/64', badSix: ['2001:db8::1', '2001:db8::/80', 'fe80::/64', '2001:db8:2::/64'] })
  })
  it('counts an address once', () => {
    expect(parseBlocks('203.0.113.41 203.0.113.40/29 203.0.113.42').blocks.map((b) => b.text)).toEqual(['203.0.113.40/29'])
  })
  it('knows addresses that nobody reaches', () => {
    expect(['10.1.2.3', '100.64.0.1', '203.0.113.1', '127.0.0.1', '9.9.9.9'].map((x) => notPublic(parseIP(x)!))).toEqual(['private', 'shared', 'example', 'special', ''])
  })
})

describe('which addresses can be used', () => {
  it('all of a routed subnet', () => expect(roles(plan('203.0.113.40/29'))).toBe('free free free free free free free free'))
  it('all but three on a bridge', () => expect(roles(plan('203.0.113.40/29', 'bridge'))).toBe('network gateway free free free free free broadcast'))
  it('on the cable of the provider', () => {
    const p = plan('203.0.113.40/29', 'line', '203.0.113.42', '203.0.113.41')
    expect(roles(p)).toBe('network gateway host router free free free broadcast')
    expect(wan(p)).toEqual({ address: '203.0.113.43/29', gateway: '203.0.113.41', bridge: 'vmbr0' })
    expect(interfaces(p)).toContain('auto vmbr0\niface vmbr0 inet static\n\taddress 203.0.113.42/32\n\tgateway 203.0.113.41\n\tbridge-ports eno1')
    expect(watched(p)).toEqual(['203.0.113.40/29'])
    expect(watched(plan('203.0.113.40/29', 'bridge'))).toEqual([])
  })
  it('both of a /31 and a single one', () => {
    expect(roles(plan('203.0.113.40/31', 'bridge'))).toBe('free free')
    expect(roles(plan('203.0.113.40', 'bridge'))).toBe('free')
  })
})

describe('the Proxmox host', () => {
  it('gives the router the same address whatever is added later', () => {
    const all = ['', '198.51.100.10', '192.0.2.7', '192.0.2.7 203.0.113.40/29'].map((x) => plan(x))
    for (const p of all) expect(wan(p)).toEqual({ address: '172.31.255.2/30', gateway: '172.31.255.1', bridge: 'vmbr1' })
    // Its own address is none that it could pass on.
    expect(all.map((p) => watched(p))).toEqual([[], [], ['192.0.2.7/32'], ['192.0.2.7/32', '203.0.113.40/29']])
    expect(interfaces(all[1]!)).toBe(interfaces(all[0]!))
    expect(interfaces(all[3]!)).toContain('ip route replace 203.0.113.40/29 via 172.31.255.2')
  })
  it('says what is missing', () => {
    expect(missing({ ...plan(''), file: null })).toBe('file')
    expect(missing(plan(''))).toBe('')
    expect(missing(plan('', 'bridge'))).toBe('blocks')
    expect(missing(plan('203.0.113.40/29', 'line'))).toBe('inside')
    expect(missing({ ...plan('192.0.2.7', 'bridge'), file: readFile('iface eth0 inet dhcp') })).toBe('address')
    expect(wan(plan('203.0.113.40/29', 'bridge'))).toBeNull()
  })
})
