// SPDX-License-Identifier: AGPL-3.0-or-later
import { expect, it } from 'vitest'
import { complete, extras, renameNetwork, sendOut, usedExtras, usesOfNetwork } from '../../src/lib/edit.ts'
import type { Config, WAN } from '../../src/lib/types.ts'

const wan = (more: Partial<WAN>): WAN => ({ port: 'wan1', path: 1, addressing: 'static', address: '203.0.113.42/29', gateway: '203.0.113.41', subnets: ['203.0.113.40/29'], ...more })

it('offers what the router accepts (see TestExtraAddresses in internal/config)', () => {
  expect(extras(wan({}))).toEqual(['203.0.113.43', '203.0.113.44', '203.0.113.45', '203.0.113.46'])
  expect(extras(wan({ address: '203.0.113.40/32', gateway: '192.0.2.1' }))).toHaveLength(7) // routed: none is lost
  expect(extras(wan({ addressing: 'dhcp', address: undefined, gateway: undefined } as Partial<WAN>))).toHaveLength(8)
  expect(extras(undefined)).toEqual([])
})
it('sends everybody out with one address only', () => {
  const w = wan({})
  sendOut(w, '203.0.113.44', ['lan', '10.0.10.5'])
  sendOut(w, '203.0.113.43', ['lan'])
  expect(w.outgoing).toEqual([{ address: '203.0.113.43', from: ['lan'] }, { address: '203.0.113.44', from: ['10.0.10.5'] }])
  const c = complete({ version: 1, hostname: 'x', ports: [], networks: [{ name: 'lan', vlan: 10, address: '10.0.10.1/24' }], wans: [w], forwards: [{ wan: 'wan1', address: '203.0.113.45', protocol: 'tcp', port: 1, to: '10.0.10.5', to_port: 1 }] } as Config)
  expect(usedExtras(c, c.wans[0]!)).toEqual(['203.0.113.43', '203.0.113.44', '203.0.113.45'])
  expect(usesOfNetwork(c, 'lan')).toEqual(['outgoing address 203.0.113.43'])
  renameNetwork(c, 'lan', 'home')
  expect(c.wans[0]!.outgoing![0]!.from).toEqual(['home'])
  sendOut(w, '203.0.113.43', []); sendOut(w, '203.0.113.44', [])
  expect('outgoing' in w).toBe(false)
})
