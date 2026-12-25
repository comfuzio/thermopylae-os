// The game cache is a container and a switch, which must fit together.
// SPDX-License-Identifier: AGPL-3.0-or-later
import { expect, it } from 'vitest'
import { complete, renameNetwork, usesOfContainer, usesOfDisk, usesOfNetwork } from '../../src/lib/edit.ts'
import { cacheOf, removeCache, sensible, setCache } from '../../src/lib/games.ts'

const draft = () => complete({ version: 1, hostname: 'gate', ports: [], wans: [], disks: [{ name: 'games', uuid: 'x' }],
  networks: [{ name: 'lan', vlan: 1, address: '10.0.1.1/24', management: true }, { name: 'iot', vlan: 2, address: '10.0.2.1/24' }] })

it('sets up, changes and removes the cache', () => {
  const d = draft(), want = { disk: 'games', gb: 1500, networks: ['lan'], services: [] as string[] }
  expect(cacheOf(d)).toBeNull()
  setCache(d, want)
  expect(cacheOf(d)).toEqual(want)
  const x = d.containers[0]!
  expect(x).toMatchObject({ name: 'lancache', address: '10.89.0.2', ports: ['80', '443'], from: ['lan'], volumes: ['cache@games:/data/cache', 'logs@games:/data/logs'], memory_mb: 1143 })
  expect(x.env).toMatchObject({ UPSTREAM_DNS: '10.89.0.1', CACHE_DISK_SIZE: '1500g', CACHE_INDEX_SIZE: '375m' })
  expect(d.game_cache).toEqual({ container: 'lancache', networks: ['lan'] })
  expect([usesOfDisk(d, 'games').length, usesOfContainer(d, 'lancache').length, usesOfNetwork(d, 'lan').length]).toEqual([1, 1, 2])
  // What somebody set on the container itself stays, and it is still one container.
  x.env!.TZ = 'Europe/Athens'; x.memory_mb = 3000
  setCache(d, { disk: '', gb: 40, networks: ['iot'], services: ['steam'] })
  expect(d.containers).toHaveLength(1)
  expect(x).toMatchObject({ from: ['iot'], volumes: ['cache:/data/cache', 'logs:/data/logs'], memory_mb: 3000, env: { TZ: 'Europe/Athens', CACHE_DISK_SIZE: '40g' } })
  renameNetwork(d, 'iot', 'things')
  expect(d.game_cache).toEqual({ container: 'lancache', networks: ['things'], services: ['steam'] })
  removeCache(d)
  expect([d.containers, d.game_cache]).toEqual([[], undefined])
})

it('takes another name if there is a container called lancache', () => {
  const d = draft()
  d.containers.push({ name: 'lancache', image: 'docker.io/library/a', network: 'apps', address: '10.89.0.2' })
  setCache(d, { disk: '', gb: 40, networks: ['lan'], services: [] })
  expect(d.game_cache!.container).toBe('lancache2')
})

it('leaves room on a disk', () => { expect(sensible(2_000_398_934_016)).toBe(1676) })
