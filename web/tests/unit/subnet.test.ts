// SPDX-License-Identifier: AGPL-3.0-or-later
import { describe, expect, it } from 'vitest'
import { parseIP } from '../../src/lib/ip.ts'
import { interfaces, notPublic, parseBlocks, routes, rows, shared, wan, watched, type Plan, type Way } from '../../src/lib/subnet.ts'

const plan = (text: string, way: Way = 'routed'): Plan => ({ way, host: '198.51.100.10', gateway: '198.51.100.1', port: 'eno1', blocks: parseBlocks(text).blocks })
const roles = (p: Plan) => rows(p).map((r) => r.role).join(' ')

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
    expect(parseBlocks('2001:db8::/64')).toMatchObject({ six: true, blocks: [], wrong: [] })
  })
  it('counts an address once', () => {
    expect(parseBlocks('203.0.113.41 203.0.113.40/29 203.0.113.42').blocks.map((b) => b.text)).toEqual(['203.0.113.40/29'])
  })
  it('knows addresses that nobody reaches', () => {
    expect(['10.1.2.3', '100.64.0.1', '203.0.113.1', '127.0.0.1', '9.9.9.9'].map((x) => notPublic(parseIP(x)!))).toEqual(['private', 'shared', 'example', 'special', ''])
  })
})

describe('which addresses can be used', () => {
  it('all of a routed subnet', () => expect(roles(plan('203.0.113.40/29'))).toBe('router free free free free free free free'))
  it('all but three on a bridge', () => expect(roles(plan('203.0.113.40/29', 'bridge'))).toBe('network gateway free free free free free broadcast'))
  it('on the cable of the provider', () => {
    const p = { ...plan('203.0.113.40/29', 'line'), host: '203.0.113.42', gateway: '203.0.113.41' }
    expect(roles(p)).toBe('network gateway host router free free free broadcast')
    expect(wan(p)).toEqual({ address: '203.0.113.43/29', gateway: '203.0.113.41', bridge: 'vmbr0' })
    expect(interfaces(p)).toContain('address 203.0.113.42/29\n    gateway 203.0.113.41\n    bridge-ports eno1')
    expect(watched(p)).toEqual(['203.0.113.40/29'])
    expect(watched(plan('203.0.113.40/29', 'bridge'))).toEqual([])
  })
  it('both of a /31 and a single one', () => {
    expect(roles(plan('203.0.113.40/31', 'bridge'))).toBe('free free')
    expect(roles(plan('203.0.113.40', 'bridge'))).toBe('free')
  })
})

describe('the Proxmox host', () => {
  it('passes a subnet on to the router', () => {
    const p = plan('203.0.113.40/29')
    expect(routes(p)).toEqual(['203.0.113.40/32 dev vmbr1', '203.0.113.40/29 via 203.0.113.40 dev vmbr1'])
    expect(wan(p)).toEqual({ address: '203.0.113.40/32', gateway: '198.51.100.10', bridge: 'vmbr1' })
    expect(interfaces(p)).toContain('iface eno1 inet static\n    address 198.51.100.10/32\n    gateway 198.51.100.1\n')
    expect(interfaces(p)).toContain('    bridge-ports none\n    bridge-stp off\n    bridge-fd 0\n    post-up ip route replace 203.0.113.40/32 dev vmbr1\n')
  })
  it('shares its only address', () => {
    for (const p of [plan(''), plan('198.51.100.10')]) {
      expect(shared(p)).toBe(true)
      expect(wan(p)).toEqual({ address: '172.31.255.2/30', gateway: '172.31.255.1', bridge: 'vmbr1' })
      // Whoever sets this up over the internet must still get in.
      expect(interfaces(p)).toContain('! --dports 22,8006')
    }
  })
  it('a second single address later is one more line, and the router keeps its own', () => {
    const one = plan('198.51.100.10 192.0.2.7'), two = plan('198.51.100.10 192.0.2.7 192.0.2.99')
    expect(routes(one)).toEqual(['192.0.2.7/32 dev vmbr1'])
    expect(routes(two)).toEqual([...routes(one), '192.0.2.99/32 via 192.0.2.7 dev vmbr1'])
    expect(wan(two)).toEqual(wan(one))
    expect(watched(two)).toEqual(['192.0.2.7/32', '192.0.2.99/32'])
  })
  it('has the gateway of a bridge itself', () => {
    expect(interfaces(plan('203.0.113.40/29 192.0.2.7', 'bridge'))).toContain('    address 198.51.100.10/32\n    address 203.0.113.41/29\n    bridge-ports none')
    expect(routes(plan('203.0.113.40/29 192.0.2.7', 'bridge'))).toEqual(['192.0.2.7/32 dev vmbr1'])
    expect(wan(plan('203.0.113.40/29', 'bridge'))).toBeNull()
  })
})
