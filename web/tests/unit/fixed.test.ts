// SPDX-License-Identifier: AGPL-3.0-or-later
import { describe, expect, it } from 'vitest'
import { complete, renameExit, type Draft } from '../../src/lib/edit.ts'
import { alsoAt, awayFrom, freeOutside, holder, named, parseMAC, problems, removeFixed, setFixed, willBe } from '../../src/lib/fixed.ts'
import type { Client, Config } from '../../src/lib/types.ts'

const A = '02:00:00:00:00:0a', B = '02:00:00:00:00:0b'
const make = (): Draft => complete({ version: 1, hostname: 'gate', ports: [{ name: 'lan1', mac: '02:00:00:00:00:01', role: 'lan', network: 'lan' }, { name: 'lan2', mac: '02:00:00:00:00:02', role: 'lan', network: 'iot' }],
  networks: [{ name: 'lan', vlan: 10, address: '10.0.10.1/24', dhcp: { start: '10.0.10.3', end: '10.0.10.200' } }, { name: 'iot', vlan: 20, address: '10.0.20.1/24' }], wans: [], dns: {} } as unknown as Config)
const client = (mac: string, ip: string, port = 'lan1'): Client => ({ mac, ip, hostname: '', network: 'lan', port, last_seen: '' })

describe('fixed addresses', () => {
  it('takes a hardware address as people write it', () => {
    for (const s of ['02:00:00:00:00:0A', '02-00-00-00-00-0a', '0200.0000.000a', ' 02000000000a ']) expect(parseMAC(s)).toBe(A)
    for (const s of ['', '02:00:00:00:00', '02:00:00:00:00:0g', '01:00:5e:00:00:01', 'ff:ff:ff:ff:ff:ff', '00:00:00:00:00:00', '02:00-00:00:00:0a:0b']) expect(parseMAC(s)).toBeNull()
  })
  it('adds, changes and removes', () => {
    const d = make(), n = d.networks[0]!
    setFixed(n, { mac: A.toUpperCase(), address: '10.0.10.50 ', name: ' Printer ', port: 'lan1' }, '')
    setFixed(n, { mac: B, address: '10.0.10.2', name: '', port: '' }, '')
    expect(n.dhcp!.fixed).toEqual([{ mac: B, address: '10.0.10.2' }, { mac: A, address: '10.0.10.50', name: 'Printer', port: 'lan1' }])
    renameExit(d, 'lan1', 'desk')
    expect(n.dhcp!.fixed![1]!.port).toBe('desk')
    setFixed(n, { mac: B, address: '10.0.10.60', name: '', port: '' }, B)
    expect(n.dhcp!.fixed!.map((f) => f.address)).toEqual(['10.0.10.50', '10.0.10.60'])
    removeFixed(n, A); removeFixed(n, B)
    expect(n.dhcp).toEqual({ start: '10.0.10.3', end: '10.0.10.200' })
  })
  it('says what is wrong', () => {
    const d = make(), n = d.networks[0]!, ok = { mac: B, address: '10.0.10.51', name: '', port: '' }
    setFixed(n, { mac: A, address: '10.0.10.50', name: '', port: '' }, '')
    expect(problems(d, n, ok, '')).toEqual({})
    expect(problems(d, n, { ...ok, mac: A }, A)).toEqual({})
    for (const [x, field] of [[{ mac: 'x' }, 'mac'], [{ mac: A }, 'mac'], [{ address: '10.0.10.50' }, 'address'], [{ address: '10.0.10.1' }, 'address'], [{ address: '10.0.10.0' }, 'address'], [{ address: '10.0.10.255' }, 'address'], [{ address: '10.0.20.5' }, 'address'], [{ port: 'lan2' }, 'port'], [{ name: 'x'.repeat(65) }, 'name']] as const)
      expect(Object.keys(problems(d, n, { ...ok, ...x }, ''))).toEqual([field])
  })
  it('knows a free address, who has one, and who will move', () => {
    const d = make(), n = d.networks[0]!
    expect(freeOutside(n, [])).toBe('10.0.10.2')
    expect(freeOutside(n, [client(B, '10.0.10.2')])).toBe('10.0.10.201')
    setFixed(n, { mac: A, address: '10.0.10.2', name: '', port: '' }, '')
    const a = client(A, '10.0.10.100'), b = client(B, '10.0.10.101')
    expect(holder([a, b], '10.0.10.101', A)).toBe(b)
    expect(holder([a, b], '10.0.10.100', A)).toBeUndefined()
    expect(willBe(n, a, [a, b])).toBe('10.0.10.2')
    expect(willBe(n, b, [a, b])).toBe('')
    expect(willBe(n, a, [a, client(A, '10.0.10.2')])).toBe('')
    expect(awayFrom(n, [b])).toHaveLength(1)
    n.dhcp!.fixed![0]!.name = 'Printer'
    expect(named([a, b], d.networks).map((c) => c.hostname)).toEqual(['Printer', ''])
    expect(awayFrom(n, [a])).toHaveLength(0)
    expect(alsoAt([a, b, client(B, '10.0.10.9'), client('02:00:00:00:00:0c', '10.0.10.8', 'lan2')], 'lan1', A)).toBe(1)
  })
})
