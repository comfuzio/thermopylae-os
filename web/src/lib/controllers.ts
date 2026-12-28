// Controllers of access points and switches, and their containers. The same kinds
// as in internal/config/controllers.go. SPDX-License-Identifier: AGPL-3.0-or-later
import { freeContainerAddress, makeContainerNetwork, type Draft } from './edit.ts'
import type { Container, Controller } from './types.ts'

export type Kind = Controller['kind']
export interface Program {
  kind: Kind; title: string; image: string; source: string; memory: number
  /** Where its page is, on its address. */
  page: string
  ports: string[]; volumes: string[]; systemd?: boolean
  env: (address: string) => Record<string, string>
}
export const programs: Program[] = [
  {
    kind: 'unifi', title: 'UniFi', image: 'ghcr.io/lemker/unifi-os-server:latest', source: 'https://github.com/lemker/unifi-os-server', memory: 3072, page: '', systemd: true,
    // The page, reports of devices, STUN, guests, the speed test of the app, and the search for devices.
    ports: ['443', '8080', '3478/udp', '8444', '8880-8882', '6789', '10001/udp'],
    volumes: ['persistent:/persistent', 'data:/data', 'srv:/srv', 'log:/var/log'],
    // It tells its devices this address.
    env: (address) => ({ UOS_SYSTEM_IP: address }),
  },
  {
    kind: 'omada', title: 'Omada', image: 'docker.io/mbentley/omada-controller:6', source: 'https://github.com/mbentley/docker-omada-controller', memory: 2048, page: ':8043',
    ports: ['8043', '8044', '8088', '8843', '19810/udp', '27001/udp', '29810/udp', '29811-29817'],
    volumes: ['data:/opt/tplink/EAPController/data', 'logs:/opt/tplink/EAPController/logs'],
    // Its database would otherwise take half of the memory for itself.
    env: () => ({ MONGOD_EXTRA_ARGS: '--wiredTigerCacheSizeGB 0.25' }),
  },
]
export const program = (kind: Kind) => programs.find((p) => p.kind === kind)!
export const controllerOf = (c: Draft, kind: Kind) => c.controllers.find((k) => k.kind === kind)
export const containerOf = (c: Draft, kind: Kind): Container | undefined => c.containers.find((x) => x.name === controllerOf(c, kind)?.container)
export const pageOf = (c: Draft, kind: Kind) => { const x = containerOf(c, kind); return x ? `https://${x.address}${program(kind).page}` : '' }

/** Sets one up, or changes its networks. False: there is no free address for it. */
export function setController(c: Draft, kind: Kind, networks: string[]): boolean {
  const p = program(kind), old = controllerOf(c, kind)
  let x = containerOf(c, kind)
  if (!x) {
    if (!c.networks.some((n) => n.kind === 'containers')) makeContainerNetwork(c)
    const address = freeContainerAddress(c)
    if (!address) return false
    let name: string = kind
    for (let i = 2; c.containers.some((y) => y.name === name); i++) name = `${kind}${i}`
    x = { name, image: p.image, network: c.networks.find((n) => n.kind === 'containers')!.name, address, ports: [...p.ports], env: p.env(address), volumes: [...p.volumes], memory_mb: p.memory, cpus: 2, ...(p.systemd ? { systemd: true } : {}) }
    c.containers.push(x)
    x = c.containers.at(-1)!
  }
  // Networks that you allowed in the container's own settings stay.
  x.from = [...new Set([...(x.from ?? []).filter((n) => !old?.networks.includes(n)), ...networks])]
  if (old) old.networks = [...networks]
  else c.controllers.push({ kind, container: x.name, networks: [...networks] })
  return true
}
export function removeController(c: Draft, kind: Kind) {
  const name = controllerOf(c, kind)?.container
  c.containers = c.containers.filter((x) => x.name !== name)
  c.controllers = c.controllers.filter((k) => k.kind !== kind)
}
/** What all containers that run may use together, in MB. */
export const wanted = (c: Draft) => c.containers.filter((x) => !x.stopped).reduce((n, x) => n + (x.memory_mb ?? 256), 0)
