// SPDX-License-Identifier: AGPL-3.0-or-later
import { readFileSync } from 'node:fs'
import { expect, it } from 'vitest'
import { site } from '../../build-site.ts'

type Step = string | { code: string }
const url = 'data:text/javascript,' + encodeURIComponent(readFileSync(new URL('routers.js', site), 'utf8'))
const { routers, checks } = await import(/* @vite-ignore */ url) as { routers: Record<string, { name: string; tested?: boolean; steps: (n: object) => Step[] }>; checks: (n: object) => [string, Step[]][] }
const less = { address: '172.31.255.2/30', gateway: '172.31.255.1', mask: '255.255.255.252', bits: 30, six: null, extras: [] as string[], bridge: 'vmbr1', uplink: 'vmbr0' }
const all = { ...less, extras: ['192.0.2.7/32'], six: { prefix: '2001:db8:5::/56', net: '2001:db8:5::/64', lan: '2001:db8:5::1/64', address: 'fd5f:41c5:9e07::2/64', gateway: 'fd5f:41c5:9e07::1' } }
const text = (s: Step[]) => s.map((x) => typeof x === 'string' ? x : x.code).join('\n')

it('every router gets all values, and only those that there are', () => {
  for (const [id, r] of Object.entries(routers)) {
    const a = text(r.steps(all)), b = text(r.steps(less))
    for (const x of ['172.31.255.2', '172.31.255.1', 'fd5f:41c5:9e07::2/64', 'fd5f:41c5:9e07::1']) expect(a, id).toContain(x)
    expect(a, id).toMatch(/extra address/i)
    expect(b, id).not.toMatch(/IPv6|ipv6|fd5f|extra address/i)
    expect(a + b, id).not.toMatch(/undefined|null|NaN|\[object/)
  }
  expect(Object.values(routers).filter((r) => r.tested).map((r) => r.name)).toEqual(['thermopylae-os'])
})
it('the help for faults names the parts of this host', () => {
  const a = checks(all).map(([, s]) => text(s)).join('\n')
  expect(a).toContain('tcpdump -ni vmbr1 tcp port 443')
  expect(a).toContain('tcpdump -ni vmbr0 host 192.0.2.7')
  expect(checks(less)).toHaveLength(checks(all).length - 1)
})
