import { expect, it } from 'vitest'
import { complete, renameNetwork, usesOfNetwork } from '../../src/lib/edit.ts'
import { mayHoldPasswords, pathOf, placeOf, setPlace } from '../../src/lib/files.ts'

const router = () => complete({ version: 1, hostname: 'gate', ports: [], wans: [], networks: [
  { name: 'lan', vlan: 10, address: '10.0.10.1/24', dhcp: { start: '10.0.10.100', end: '10.0.10.200' } }, { name: 'phones', vlan: 20, address: '10.0.20.1/24', dhcp: { start: '10.0.20.100', end: '10.0.20.200' } }, { name: 'fixed', vlan: 30, address: '10.0.30.1/24' },
] })

it('files: where each network finds them', () => {
  const c = router(), before = JSON.stringify(c)
  setPlace(c, 'phones', 'router'); setPlace(c, 'fixed', 'router'); setPlace(c, 'lan', '10.0.20.9')
  expect(c.tftp).toEqual({ networks: ['phones', 'fixed'] })
  expect(c.networks.map((n) => n.dhcp?.tftp)).toEqual(['10.0.20.9', 'router', undefined])
  expect(['lan', 'phones', 'fixed'].map((n) => placeOf(c, n))).toEqual(['10.0.20.9', 'router', 'router'])
  expect(usesOfNetwork(c, 'phones')).toContain('Files for devices')
  renameNetwork(c, 'phones', 'voice')
  expect(placeOf(c, 'voice')).toBe('router')
  renameNetwork(c, 'voice', 'phones')
  setPlace(c, 'phones', '10.0.10.9')
  expect(c.tftp).toEqual({ networks: ['fixed'] })
  for (const n of ['lan', 'phones', 'fixed']) setPlace(c, n, '')
  expect(JSON.stringify(c)).toBe(before)
})
it('files: names', () => {
  expect(pathOf('Ringtones/a b#1.raw')).toBe('/api/tftp/files/Ringtones/a%20b%231.raw')
  expect(['SEP00.cnf.xml', 'a.CFG', 'x.loads'].map(mayHoldPasswords)).toEqual([true, true, false])
})
