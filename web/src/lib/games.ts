// The game cache: which services it knows, and its container. The same services
// as in internal/gamecache; a Go test compares them. SPDX-License-Identifier: AGPL-3.0-or-later
import { diskOf, freeContainerAddress, makeContainerNetwork, type Draft } from './edit.ts'
import { host } from './ip.ts'
import type { Game } from './types.ts'

export const services: [name: string, title: string][] = [
  ['steam', 'Steam'],
  ['epicgames', 'Epic Games'],
  ['blizzard', 'Battle.net'],
  ['riot', 'Riot Games'],
  ['origin', 'EA'],
  ['uplay', 'Ubisoft'],
  ['rockstar', 'Rockstar Games'],
  ['cod', 'Call of Duty'],
  ['xboxlive', 'Xbox'],
  ['sony', 'PlayStation'],
  ['nintendo', 'Nintendo'],
  ['wsus', 'Windows Update'],
  ['wargaming', 'Wargaming'],
  ['warframe', 'Warframe'],
  ['pathofexile', 'Path of Exile'],
  ['square', 'Final Fantasy XIV'],
  ['arenanet', 'Guild Wars'],
  ['teso', 'The Elder Scrolls Online'],
  ['bsg', 'Escape from Tarkov'],
  ['frontier', 'Frontier'],
  ['daybreak', 'Daybreak Games'],
  ['nexusmods', 'Nexus Mods'],
  ['neverwinter', 'Neverwinter'],
  ['cityofheroes', 'City of Heroes'],
  ['renegadex', 'Renegade X'],
  ['blur', 'Blur'],
]
/** Ready-made choices of what to keep. Only wsus is not about games. */
const consoles = ['xboxlive', 'sony', 'nintendo'], updates = ['wsus']
const names = services.map((s) => s[0])
export const choices: [name: 'games' | 'pc' | 'consoles' | 'updates', services: string[]][] = [
  ['games', names.filter((n) => !updates.includes(n))],
  ['pc', names.filter((n) => !updates.includes(n) && !consoles.includes(n))],
  ['consoles', consoles],
  ['updates', updates],
]
/** The choice that a list of services is: none of them is all, and any other list is your own. */
export const choiceOf = (list: string[]) => (list.length ? (choices.find(([, x]) => x.length === list.length && x.every((n) => list.includes(n)))?.[0] ?? 'some') : 'all')

/** Services whose games can be loaded ahead. The same as in internal/gamecache/preload.go. */
export const preloaders = ['steam', 'epicgames', 'blizzard']
/** A game from its page in Steam's shop, or from its number. */
export function steamGame(text: string): Game | null {
  const m = /^(?:https?:\/\/)?(?:store\.steampowered\.com|steamcommunity\.com)\/app\/([1-9]\d{0,8})(?:\/([^/?#]*))?/.exec(text.trim()) ?? /^([1-9]\d{0,8})$/.exec(text.trim())
  if (!m) return null
  let name = m[2] ?? ''
  try { name = decodeURIComponent(name) } catch { /* as it is */ }
  name = name.replaceAll('_', ' ').trim().slice(0, 100)
  return { id: m[1]!, ...(name ? { name } : {}) }
}
export const title = (name: string) => services.find((s) => s[0] === name)?.[1] ?? name
export const IMAGE = 'docker.io/lancachenet/monolithic:latest'

export interface Cache { disk: string; gb: number; networks: string[]; services: string[]; preload: string[]; at: string }

/** What the cache is now, or null. */
export function cacheOf(c: Draft): Cache | null {
  const g = c.game_cache, x = g && c.containers.find((y) => y.name === g.container)
  if (!g || !x) return null
  const v = x.volumes?.find((y) => /:\/data\/cache$/.test(y))
  return { disk: (v && diskOf(v)) ?? '', gb: parseInt(x.env?.CACHE_DISK_SIZE ?? '') || 0, networks: [...g.networks], services: [...(g.services ?? [])], preload: [...(g.preload?.from ?? [])], at: g.preload?.at ?? '' }
}

/** Makes the container and sends the names to it, or changes both. */
export function setCache(c: Draft, w: Cache) {
  if (!c.networks.some((n) => n.kind === 'containers')) makeContainerNetwork(c)
  let x = c.containers.find((y) => y.name === c.game_cache?.container)
  if (!x) {
    const net = c.networks.find((n) => n.kind === 'containers')!
    let name = 'lancache'
    for (let i = 2; c.containers.some((y) => y.name === name); i++) name = `lancache${i}`
    x = { name, image: IMAGE, network: net.name, address: freeContainerAddress(c)!, cpus: 2 }
    c.containers.push(x)
    x = c.containers.at(-1)!
  }
  const on = w.disk ? `@${w.disk}` : ''
  const net = c.networks.find((n) => n.name === x.network)!
  x.ports = ['80', '443']
  x.from = [...new Set([...(x.from ?? []).filter((n) => !c.game_cache?.networks.includes(n)), ...w.networks])]
  x.volumes = [`cache${on}:/data/cache`, `logs${on}:/data/logs`]
  // The router answers there with the real addresses, not with the cache's own.
  x.env = { ...x.env, UPSTREAM_DNS: host(net.address), CACHE_DISK_SIZE: `${w.gb}g`, CACHE_INDEX_SIZE: `${Math.max(50, Math.ceil(w.gb / 4))}m`, MIN_FREE_DISK: `${w.gb >= 200 ? 10 : 2}g`, NGINX_WORKER_PROCESSES: '2' }
  // Its index is in memory, about 250 MB for each TB.
  x.memory_mb = Math.max(x.memory_mb ?? 0, 768 + Math.ceil(w.gb / 4))
  c.game_cache = { container: x.name, networks: [...w.networks], ...(w.services.length ? { services: [...w.services] } : {}), ...(w.preload.length ? { preload: { from: [...w.preload], ...(w.at ? { at: w.at } : {}) } } : {}) }
}

export function removeCache(c: Draft) {
  c.containers = c.containers.filter((x) => x.name !== c.game_cache?.container)
  delete c.game_cache
}

/** How much of a disk the cache should take, in GB: not all, so that it never fills up. */
export const sensible = (size: number) => Math.max(10, Math.floor((size / 2 ** 30) * 0.9))
