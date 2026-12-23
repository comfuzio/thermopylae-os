// The devices of the Devices page, by network and by VPN.
// SPDX-License-Identifier: AGPL-3.0-or-later
import type { Client, Container, VPNDevice, VPNDevices, VPNKind } from './types.ts'

/** What the search looks at: every word of it must be somewhere in the device. */
export function matches(search: string, ...parts: (string | undefined)[]): boolean {
  const all = parts.filter(Boolean).join('\n').toLowerCase()
  return search.toLowerCase().split(/\s+/).every((w) => all.includes(w))
}

/** A device's name: its own, or that of the container with its address. */
export const nameOf = (c: Client, containers: Container[] = []) => c.hostname || containers.find((x) => x.address === c.ip)?.name || ''

export const inNetwork = (list: Client[], network: string, search: string, containers: Container[] = []) =>
  list.filter((c) => c.network === network && matches(search, nameOf(c, containers), c.ip, ...(c.ipv6 ?? []), c.mac, c.network, c.port))

export const inVPN = (g: VPNDevices, title: string, search: string) =>
  g.devices.filter((x) => matches(search, x.name, ...x.addresses, x.mac, x.id, x.owner, x.os, title))

/** The key of a VPN in the filter and in the page's address: ZeroTier has several networks. */
export const vpnKey = (g: { kind: VPNKind; name?: string }) => (g.name ? `${g.kind}:${g.name}` : g.kind)

export const online = (x: VPNDevice) => x.state === 'online'
