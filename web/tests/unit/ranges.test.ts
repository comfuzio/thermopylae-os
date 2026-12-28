// The router's own cases, so that both sides agree. SPDX-License-Identifier: AGPL-3.0-or-later
import { readFileSync } from 'node:fs'
import { describe as group, expect, it } from 'vitest'
import { complete } from '../../src/lib/edit.ts'
import { conflicts, conflictsOf, freeRange, freeTailnet, message, uses, type Kind, type Use } from '../../src/lib/ranges.ts'

interface Case { name: string; uses: Use[]; conflicts: [number, number][]; message?: string; free?: { kind: Kind; bits: number; want: string }[] }
const doc: { cases: Case[] } = JSON.parse(readFileSync(new URL('../../../internal/config/testdata/ranges.json', import.meta.url), 'utf8'))

group('ranges, as on the router', () => {
  for (const x of doc.cases) {
    it(x.name, () => {
      const got = conflicts(x.uses)
      expect(got).toEqual(x.conflicts.map(([a, b]) => ({ a: x.uses[a], b: x.uses[b] })))
      if (x.message) expect(message(got[0]!)).toBe(x.message)
      for (const f of x.free ?? []) expect(freeRange(x.uses, f.kind, f.bits)).toBe(f.want)
    })
  }
  it('lists what a configuration uses', () => {
    const c = complete({
      version: 1, hostname: 'gate', ports: [],
      networks: [{ name: 'lan', vlan: 10, address: '10.0.10.1/24' }],
      wans: [{ port: 'wan1', path: 1, addressing: 'static', address: '198.51.100.7/24', gateway: '198.51.100.1' }, { port: 'wan1', name: 'tv', path: 2, addressing: 'dhcp', only: ['10.99.0.0/16'] }],
      vpns: [{ name: 'x', path: 3, endpoint: 'e:1', address: '10.0.10.9', dns: '10.64.0.1', public_key: 'k', private_key: 'k' }],
      packages: [{ name: 'netbird', version: '1' }, { name: 'zerotier', version: '1' }], netbird: { range: '10.100.0.0/16' },
      zerotier: [{ name: 'office', id: '8056c2e21c000001', range: '10.147.17.0/24' }],
    })
    expect(uses(c).map((u) => `${u.kind} ${u.name ?? ''} ${u.range}`)).toEqual(['network lan 10.0.10.0/24', 'wan wan1 198.51.100.0/24', 'service tv 10.99.0.0/16', 'vpn x 10.0.10.9/32', 'vpn x 10.64.0.1/32', 'netbird  10.100.0.0/16', 'zerotier office 10.147.17.0/24'])
    expect(conflictsOf(c, 'vpn', 'x')).toEqual(['network lan (10.0.10.0/24) and VPN x (10.0.10.9) overlap: change the address of network lan'])
    expect(conflictsOf(c, 'netbird')).toEqual([])
  })

  it('the largest part for Tailscale', () => {
    const nb = (range: string): Use[] => [{ kind: 'netbird', range }]
    expect(freeTailnet(nb('100.91.0.0/16'))).toBe('100.96.0.0/11')
    expect(freeTailnet(nb('100.100.0.0/16'))).toBe('100.64.0.0/11')
    expect(freeTailnet(nb('100.80.0.0/12').concat({ kind: 'network', name: 'x', range: '100.112.0.0/12' }))).toBe('100.64.0.0/12')
    expect(freeTailnet(nb('100.64.0.0/10'))).toBe('')
  })
})
