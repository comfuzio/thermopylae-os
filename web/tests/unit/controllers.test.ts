// A controller is a container and an entry, which must fit together.
// SPDX-License-Identifier: AGPL-3.0-or-later
import { expect, it } from 'vitest'
import { containerOf, pageOf, removeController, setController, wanted } from '../../src/lib/controllers.ts'
import { complete, renameNetwork, usesOfContainer, usesOfNetwork } from '../../src/lib/edit.ts'

const draft = () => complete({ version: 1, hostname: 'gate', ports: [], wans: [],
  networks: [{ name: 'lan', vlan: 1, address: '10.0.1.1/24', management: true }, { name: 'iot', vlan: 2, address: '10.0.2.1/24' }] })

it('sets up, changes and removes controllers', () => {
  const d = draft()
  expect(setController(d, 'unifi', ['lan'])).toBe(true)
  expect(setController(d, 'omada', ['lan', 'iot'])).toBe(true)
  const u = containerOf(d, 'unifi')!, o = containerOf(d, 'omada')!
  expect(u).toMatchObject({ name: 'unifi', network: 'apps', address: '10.89.0.2', from: ['lan'], systemd: true, env: { UOS_SYSTEM_IP: '10.89.0.2' } })
  expect(u.ports).toContain('8080')
  expect(o).toMatchObject({ name: 'omada', address: '10.89.0.3', from: ['lan', 'iot'] })
  expect([o.systemd, o.ports!.includes('29811-29817'), wanted(d)]).toEqual([undefined, true, 5120])
  expect([pageOf(d, 'unifi'), pageOf(d, 'omada')]).toEqual(['https://10.89.0.2', 'https://10.89.0.3:8043'])
  expect([usesOfContainer(d, 'unifi').length, usesOfNetwork(d, 'iot').length]).toEqual([1, 2])
  // What somebody set on the container itself stays, and it is still one container.
  u.memory_mb = 4096; u.from!.push('iot')
  renameNetwork(d, 'lan', 'home')
  setController(d, 'unifi', ['home'])
  expect(d.containers).toHaveLength(2)
  expect(u).toMatchObject({ memory_mb: 4096, from: ['iot', 'home'] })
  expect(d.controllers[0]).toEqual({ kind: 'unifi', container: 'unifi', networks: ['home'] })
  removeController(d, 'unifi')
  expect([d.containers.map((x) => x.name), d.controllers.map((x) => x.kind)]).toEqual([['omada'], ['omada']])
})
