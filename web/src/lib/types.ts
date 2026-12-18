// What the router's API sends and accepts. See docs/api.md. SPDX-License-Identifier: AGPL-3.0-or-later
export type Role = 'wan' | 'lan' | 'trunk' | 'disabled'

export interface Port { name: string; mac: string; role: Role; network?: string; tagged?: string[]; mtu?: number }
export interface DHCP { start: string; end: string; lease_seconds?: number }
export interface Network { name: string; vlan: number; address: string; dhcp?: DHCP; management?: boolean; ipv6?: { subnet: number } }
export interface WAN {
  port: string; path: number; addressing: 'dhcp' | 'static' | 'pppoe'; address?: string; gateway?: string
  username?: string; password?: string; vlan?: number
  tier?: number; weight?: number; check?: string[]; down_kbit?: number; up_kbit?: number; ipv6?: 'auto'
}
export interface VPN {
  name: string; path: number; via?: string; endpoint: string; address: string; address6?: string; dns?: string
  public_key: string; private_key: string; preshared_key?: string; mtu?: number; check?: string[]
}
export interface Member { wan: string; tier?: number; weight?: number }
export interface Group { name: string; members: Member[]; when_all_down?: 'block' | 'default' }
export interface Rule { network?: string; source?: string; dest?: string; protocol?: string; ports?: string[]; via: string }
export interface List { name: string; presets?: string[]; entries?: string[] }
export interface Forward { wan: string; protocol: 'tcp' | 'udp'; port: number; to: string; to_port: number; from?: string[] }
export interface FirewallRule { from: string; to: string; protocol?: string; ports?: string[]; action: 'accept' | 'drop'; to_lists?: string[] }

export type AlertKind = 'wan.down' | 'wan.up' | 'vpn.down' | 'vpn.up' | 'config.failed' | 'change.undone'
export const alertKinds: AlertKind[] = ['wan.down', 'wan.up', 'vpn.down', 'vpn.up', 'config.failed', 'change.undone']
/** A place alerts are sent to. Its url is a secret: "hidden" when it comes from the router. */
export interface AlertChannel { name: string; type: 'discord'; url: string; events: AlertKind[]; details?: boolean }

export interface Config {
  version: number; hostname: string
  ports: Port[]; networks: Network[]; wans: WAN[]
  vpns?: VPN[]; groups?: Group[]; rules?: Rule[]; lists?: List[]; forwards?: Forward[]; firewall?: FirewallRule[]
  dns?: { tls_upstreams?: string[] }
  alerts?: { channels?: AlertChannel[] }
}

export interface Status {
  gen: number; confirmed: number; mode: 'factory' | 'normal' | 'recovery' | 'rescue'
  ports: { name: string; mac: string; state: string; role?: Role }[]
  wans: { port: string; address?: string; gateway?: string; up: boolean; problem?: string; address6?: string; prefix6?: string; up6?: boolean }[]
  vpns: { name: string; address: string; endpoint: string; up: boolean }[]
  networks?: { name: string; ipv6: string[]; no_ipv6?: string }[]
  pending: { from: number; to: number } | null
  left: number
}
export interface Change { time: string; from: number; to: number; result: 'confirmed' | 'reverted' | 'failed'; reason?: string }
export interface Client { mac: string; ip: string; hostname: string; network: string; port: string; last_seen: string; you?: boolean }
export interface Preset { name: string; title: string; url: string; ranges: number }
export interface Event { id: number; time: string; level: 'info' | 'warning' | 'error'; text: string }
export type Traffic = Record<string, { rx_bps: number; tx_bps: number }>
export interface Alert { id: number; time: string; kind: AlertKind | 'test'; subject?: string; level: 'info' | 'warning' | 'error'; text: string }
export interface ChannelStatus { name: string; state: 'ok' | 'retrying' | 'refused'; error?: string; last_sent?: string; waiting: number }
export interface Alerts { alerts: Alert[]; channels: ChannelStatus[] }
