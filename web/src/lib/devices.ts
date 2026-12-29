// The devices of the Devices page, by network and by VPN.
// SPDX-License-Identifier: AGPL-3.0-or-later
import type { Client, Container, Fixed, VPNDevice, VPNDevices, VPNKind } from './types.ts'

/** What the search looks at: every word of it must be somewhere in the device. */
export function matches(search: string, ...parts: (string | undefined)[]): boolean {
  const all = parts.filter(Boolean).join('\n').toLowerCase()
  return search.toLowerCase().split(/\s+/).every((w) => all.includes(w))
}

/** A device's name: the one you gave it, its own, or that of the container with its address. */
export const nameOf = (c: Client, containers: Container[] = [], fixed: Fixed[] = []) => fixed.find((f) => f.mac === c.mac)?.name || c.hostname || containers.find((x) => x.address === c.ip)?.name || ''

export const inNetwork = (list: Client[], network: string, search: string, containers: Container[] = [], fixed: Fixed[] = []) =>
  list.filter((c) => c.network === network && matches(search, nameOf(c, containers, fixed), c.hostname, c.ip, ...(c.ipv6 ?? []), c.mac, c.network, c.port))

/** Every device of a VPN with a key of its own. Some have no address, and some share a name: those are numbered. */
export function keyed(devices: VPNDevice[]): (VPNDevice & { key: string })[] {
  const used = new Set<string>()
  return devices.map((x) => {
    const base = x.id || x.mac || x.addresses[0] || x.name || ''
    let key = base
    for (let n = 2; used.has(key) || !key; n++) key = `${base}#${n}`
    used.add(key)
    return { ...x, key }
  })
}

export const inVPN = (g: VPNDevices, title: string, search: string) =>
  keyed(g.devices).filter((x) => matches(search, x.name, ...x.addresses, x.mac, x.id, x.owner, x.os, title))

/** The key of a VPN in the filter and in the page's address: ZeroTier has several networks. */
export const vpnKey = (g: { kind: VPNKind; name?: string }) => (g.name ? `${g.kind}:${g.name}` : g.kind)

/** Asks one at a time: who asks while an answer is awaited is left out, or with `again` gets a new answer after it. */
export function oneAtATime(ask: () => Promise<void>): (again?: boolean) => Promise<void> {
  let running = false, more = false
  return async (again = false) => {
    if (running) { more ||= again; return }
    running = true
    try { do { more = false; await ask() } while (more) } finally { running = false }
  }
}

export const online = (x: VPNDevice) => x.state === 'online'
