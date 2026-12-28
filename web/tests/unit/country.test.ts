// SPDX-License-Identifier: AGPL-3.0-or-later
import { expect, it } from 'vitest'
import { byName, country, fromWho, sayWho, tidy, toWho } from '../../src/lib/country.ts'
import { complete, renameNetwork, usesOfNetwork } from '../../src/lib/edit.ts'

it('says countries by name', () => {
  expect(country('GR')).toBe('Greece')
  expect(country('MK')).toBe('Skopje')
  expect(country('no code')).toBe('no code')
  expect(byName(['US', 'GR', 'AT'])).toEqual(['AT', 'GR', 'US'])
  expect([sayWho(), sayWho({ only: ['GR', 'CY'] }), sayWho({ except: ['FR'] })]).toEqual(['every country', 'only Cyprus, Greece', 'everyone except France'])
})
it('leaves nothing behind that looks like a change', () => {
  expect(tidy({ networks: [{ network: 'iot', block: [] }], allow: [] })).toBeUndefined()
  expect(tidy({ networks: [{ network: 'iot', block: ['FR'] }, { network: 'lan', block: [] }] })).toEqual({ networks: [{ network: 'iot', block: ['FR'] }] })
  for (const r of [undefined, { only: ['CY', 'GR'] }, { except: ['FR'] }]) expect(fromWho(toWho(r))).toEqual(r ? { countries: r } : {})
  expect(fromWho({ mode: 'all', codes: ['GR'] })).toEqual({})
})
it('follows a network to its new name, and keeps it from being deleted', () => {
  const c = complete({ version: 1, hostname: 'x', ports: [], networks: [{ name: 'iot', vlan: 2, address: '10.0.2.1/24' }], wans: [], countries: { networks: [{ network: 'iot', block: ['FR'] }] } })
  expect(usesOfNetwork(c, 'iot')).toHaveLength(1)
  renameNetwork(c, 'iot', 'things')
  expect(c.countries!.networks![0]!.network).toBe('things')
})
