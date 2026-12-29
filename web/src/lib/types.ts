// What the router's API sends and accepts. See docs/api.md. SPDX-License-Identifier: AGPL-3.0-or-later
export type Role = 'wan' | 'lan' | 'trunk' | 'disabled'

export interface Port { name: string; mac: string; role: Role; network?: string; tagged?: string[]; mtu?: number; speed?: number }
export interface DHCP { start: string; end: string; lease_seconds?: number; /** Where devices find their files: router, or the address of a server. */ tftp?: string }
export interface Network { name: string; vlan: number; address: string; dhcp?: DHCP; management?: boolean; ipv6?: { subnet: number }; kind?: 'containers' }
/** A service that runs on the router itself, see docs/configuration.md#containers. */
export interface Container {
  name: string; image: string; network: string; address: string; ports?: string[]; from?: string[]
  command?: string[]; env?: Record<string, string>; volumes?: string[]; memory_mb?: number; shm_mb?: number; cpus?: number; stopped?: boolean; systemd?: boolean
}
/** A disk for the data of containers, and one that is in the router now, used or not. */
export interface Disk { name: string; uuid: string }
export interface DiskInfo { path: string; size: number; model: string; serial: string; bus: string; spins?: boolean; system?: boolean; name?: string; ready?: string; label?: string; holds: string[]; empty: boolean; parts?: { size: number; holds?: string }[]; asks?: boolean; data?: boolean }
/** Downloads of games are kept in a container. No services: all of them. */
export interface GameCache { container: string; networks: string[]; services?: string[]; preload?: { from: string[]; at?: string } }
/** The program for access points and switches, in a container. */
export interface Controller { kind: 'unifi' | 'omada'; container: string; networks: string[] }
export interface Game { id: string; name?: string }
/** Games of one service that are loaded into the cache ahead. */
export interface Preload {
  service: string; login: boolean; signed_in: boolean; games: Game[]; choice?: Game[]; what: ('chosen' | 'recent' | 'bought' | 'all')[]; state: 'idle' | 'waiting' | 'running'; progress?: string
  last?: { time: string; run?: { games: number; failed: number; size: string }; stopped?: boolean; problem?: string }
}
export interface ContainerState {
  name: string; state: 'running' | 'starting' | 'stopping' | 'stopped' | 'failed' | 'off'; memory: number; restarts: number; since?: string; updating?: boolean
  update?: { time: string; result: 'updated' | 'newest' | 'failed'; text?: string }
}
export interface WAN {
  port: string; name?: string; path: number; addressing: 'dhcp' | 'static' | 'pppoe'; address?: string; gateway?: string
  /** Addresses that the provider sends here in addition to its own. */
  subnets?: string[]
  /** Who goes out with one of these: networks by name, devices by address. */
  outgoing?: Outgoing[]
  username?: string; password?: string; vlan?: number
  tier?: number; weight?: number; check?: string[]; down_kbit?: number; up_kbit?: number; ipv6?: 'auto' | 'static'; address6?: string; gateway6?: string; prefix6?: string
  /** Smart queues: on with the speeds, unless off. */
  queues?: { off?: boolean; link?: Link }
  /** The provider's voice service instead of the internet: only for these addresses. */
  only?: string[]
  /** Its own names, and who knows them. */
  domains?: string[]; dns?: string[]
  /** 802.1p, 0 to 7 */
  pbit?: number
  dhcp?: { vendor_class?: string; client_id?: string; routes?: boolean }
  /** The networks that get its TV streams. One WAN at most. */
  tv?: string[]
}
/** The kind of line, for the bytes it adds to each packet. */
export type Link = 'ethernet' | 'docsis' | 'vdsl' | 'adsl'
/** The delay through a WAN without load and while downloading or uploading, in ms. */
export interface QueueTest { wan: string; time: string; shaped: boolean; idle_ms: number; down_ms: number; up_ms: number; down_kbit: number; up_kbit: number }
export interface QueueTests { running?: string; last: QueueTest[] }
/** One VLAN of a provider, as it is now. */
export interface Line { name: string; port: string; role: 'internet' | 'service' | 'bridge'; vlan_id: number; mode: string; pbit: number; state: 'up' | 'down'; up_since?: string }
/** A VLAN of the provider that goes to your own ports as it is. */
export interface Through { name: string; port: string; vlan: number; as?: number; pbit?: number }
export interface VPN {
  name: string; path: number; via?: string; endpoint: string; address: string; address6?: string; dns?: string
  public_key: string; private_key: string; preshared_key?: string; mtu?: number; check?: string[]
}
/** A device of the WireGuard server. reach: router (only the router), networks (also those named), all (also the internet through home). */
export interface Peer { name: string; address?: string; reach: 'router' | 'networks' | 'all'; off?: boolean; networks?: string[]; public_key?: string; private_key?: string; preshared_key?: string }
/** A WireGuard server, for your own phone or laptop. quiet: no alert when a device connects from a new network. */
export interface WireGuard { name: string; countries?: CountryRule; off?: boolean; quiet?: boolean; wans?: string[]; port?: number; host?: string; range?: string; range6?: string; private_key?: string; peers?: Peer[] }
export interface Member { wan: string; tier?: number; weight?: number }
export interface Group { name: string; members: Member[]; when_all_down?: 'block' | 'default' }
export interface Rule { network?: string; source?: string; dest?: string; protocol?: string; ports?: string[]; via: string }
export interface List { name: string; presets?: string[]; entries?: string[] }
/** From which countries: only some, or all but some. Codes such as GR. */
export interface CountryRule { only?: string[]; except?: string[] }
export interface Countries { networks?: { network: string; block: string[] }[]; allow?: string[] }
export interface Outgoing { address: string; from: string[] }
export interface Forward { /** One of the subnets of the WAN; left out: its own. */ address?: string; countries?: CountryRule; wan: string; protocol: 'tcp' | 'udp'; port: number; to: string; to_port: number; from?: string[] }
export interface FirewallRule { from: string; to: string; protocol?: string; ports?: string[]; action: 'accept' | 'drop'; to_lists?: string[] }

/** A name that follows the router's internet address. password and url are "hidden" when they come from the router. */
export interface TunnelTarget { address: string; port: number }
/** The token is a secret. */
export interface Tunnel { container: string; token: string; to?: TunnelTarget[] }
export interface DynDNS { host: string; provider: string; user?: string; password?: string; url?: string; wan?: string; ipv6?: boolean }
/** shared: the provider shares the address among customers. outside: the router is behind another one. */
export interface DynDNSState { host: string; state: 'ok' | 'waiting' | 'retrying' | 'refused' | 'offline' | 'shared'; error?: string; wan?: string; ipv4?: string; ipv6?: string; updated?: string; next?: string; outside?: boolean }
export type AlertKind = 'wan.down' | 'wan.up' | 'vpn.down' | 'vpn.up' | 'port.unstable' | 'wireguard.flood' | 'wireguard.place' | 'config.failed' | 'change.undone' | 'terminal.opened' | 'emergency' | 'dyndns.stuck'
export const alertKinds: AlertKind[] = ['wan.down', 'wan.up', 'vpn.down', 'vpn.up', 'port.unstable', 'wireguard.flood', 'wireguard.place', 'dyndns.stuck', 'config.failed', 'change.undone', 'terminal.opened', 'emergency']
export type ChannelType = 'discord' | 'telegram' | 'email' | 'push'
export const channelTypes: ChannelType[] = ['discord', 'telegram', 'email', 'push']
/**
 * A place alerts are sent to. Its secrets (url, token, password) are "hidden" when they come from the router.
 * discord: url. telegram: token, chat. email: server, port, security, user, password, from, to. push: nothing more.
 */
export interface AlertChannel {
  name: string; type: ChannelType; events: AlertKind[]; details?: boolean
  url?: string; token?: string; chat?: string
  server?: string; port?: number; security?: 'starttls' | 'tls'; user?: string; password?: string; from?: string; to?: string[]
}

export interface Tailscale { range?: string; control_url?: string; hostname?: string; manage?: boolean; networks?: string[] }
/** One ZeroTier network the router is in. Its interface is zt-NAME. */
export interface ZeroTierNet { name: string; id: string; range: string; manage?: boolean; networks?: string[] }
export interface NetBird { range?: string; management_url?: string; hostname?: string; manage?: boolean; networks?: string[] }
/** community: whom others noticed. off: CrowdSec talks to nobody. share: also report whom this router noticed. */
export interface CrowdSec { community?: 'off' | 'receive' | 'share'; allow?: string[] }
/** ids: Suricata reads a copy of the traffic and tells. ips: the traffic waits for it, and it also stops malware and attacks. ignore: rules turned off. */
export interface Suricata {
  mode?: 'ids' | 'ips'; ignore?: number[]
  /** Traffic that is no attack, but that some do not want. What is not there has its default, see traffic in suricata.ts. */
  kinds?: Partial<Record<Kind, Watch>>
  /** What it leaves alone: devices by MAC address, networks by name. */
  except?: { devices?: string[]; networks?: string[] }
}
export type Kind = 'torrents' | 'tor' | 'games' | 'chat'
export type Watch = 'off' | 'tell' | 'stop'
/** What Suricata noticed. The same rule between the same addresses counts up. severity 1 is high. */
export interface SuricataAlert { id: number; time: string; first: string; count: number; sid: number; rule: string; category: string; severity: number; proto: string; from: string; to: string; blocked: boolean }
export interface RuleSet { version: string; date: string; rules: number; failed: number }
export interface SuricataStatus {
  state: 'rules' | 'starting' | 'on'; mode: 'ids' | 'ips'; problem?: string; rules?: RuleSet; checked: string; update?: string
  packets: number; missed: number; blocked: number; alerts: SuricataAlert[]
}

/** A list of names to block: well known (preset) or your own on the web (url). */
export interface BlockList { name: string; preset?: string; url?: string }
export interface BlockingNetwork { network: string; lists?: string[]; force?: boolean; block_bypass?: boolean }
export interface Blocking { lists?: BlockList[]; allow?: string[]; block?: string[]; networks?: BlockingNetwork[] }

export interface Config {
  version: number; hostname: string
  ports: Port[]; networks: Network[]; wans: WAN[]; through?: Through[]
  vpns?: VPN[]; wireguard?: WireGuard[]; groups?: Group[]; rules?: Rule[]; lists?: List[]; forwards?: Forward[]; firewall?: FirewallRule[]
  dns?: { tls_upstreams?: string[]; servers?: string[]; blocking?: Blocking }
  alerts?: { channels?: AlertChannel[] }
  dyndns?: DynDNS[]
  tunnel?: Tunnel
  packages?: { name: string; version: string }[]; tailscale?: Tailscale; netbird?: NetBird; zerotier?: ZeroTierNet[]; crowdsec?: CrowdSec; suricata?: Suricata
  updates?: { check?: 'daily' | 'never' }
  statistics_days?: number
  containers?: Container[]
  disks?: Disk[]
  game_cache?: GameCache
  controllers?: Controller[]
  zabbix?: Zabbix
  /** Networks that may fetch files from the router. */
  tftp?: { networks: string[] }
  countries?: Countries
  fast_path?: 'on' | 'off'
  terminal?: 'on' | 'off'
}

export interface Status {
  gen: number; confirmed: number; mode: 'factory' | 'normal' | 'recovery' | 'rescue'
  ports: { name: string; mac: string; state: string; role?: Role; speed?: number; half?: boolean; speeds?: number[]; loop?: { with: string; networks: string[] } }[]
  lines: Line[]
  wans: { name: string; port: string; service?: boolean; address?: string; gateway?: string; up: boolean; problem?: string; address6?: string; prefix6?: string; up6?: boolean }[]
  vpns: { name: string; address: string; endpoint: string; up: boolean }[]
  networks?: { name: string; ipv6: string[]; no_ipv6?: string }[]
  tailscale?: { state: 'starting' | 'login' | 'approval' | 'up' | 'down'; name?: string; tailnet?: string; address: string[]; devices: number; login_url?: string; health?: string; problem?: string }
  netbird?: { state: 'starting' | 'login' | 'connecting' | 'up' | 'stopped'; name?: string; address?: string; devices: number; login_url?: string; problem?: string }
  zerotier?: { state: 'starting' | 'up'; node?: string; online: boolean; networks: { name: string; id: string; state: 'joining' | 'approval' | 'up' | 'left'; address?: string; problem?: string }[] }
  /** seen: when each device last connected, in Unix seconds; 0: not since the router started. */
  /** strangers: addresses that tried its port in the last day and belong to none of its devices. flood: so many lately that some were cut off. */
  wireguard?: { name: string; off?: boolean; strangers: number; flood?: boolean; peers: { name: string; seen: number; off?: boolean; rx?: number; tx?: number }[] }[]
  crowdsec?: { state: 'starting' | 'on'; problem?: string; noticed: { address: string; reason: string; until: string }[]; community: number; refused: number; console?: string }
  suricata?: SuricataStatus
  containers?: { list: ContainerState[]; storage_limit: number }
  /** Of the processor, as Go says it. */
  arch?: string
  disks?: { name: string; state: 'ready' | 'missing' | 'starting'; size: number; free: number }[]
  /** traffic: bytes from the cache and from the internet, by service. */
  game_cache?: { working: boolean; problem?: 'container' | 'disk' | 'names'; traffic: Record<string, { hit: number; miss: number }>; since?: string }
  /** installed: how the last installation of a newer UniFi Network ended. */
  tunnel?: { connections: number }
  controllers?: { kind: Controller['kind']; working: boolean; version?: string; installing?: boolean; installed?: { time: string; result: 'updated' | 'newest' | 'failed'; text?: string } }[]
  system?: System
  /** Every connection is cut, except that of one device. Without keeps, only the console is left. */
  emergency?: { since: string; keeps?: string }
  pending: { from: number; to: number } | null
  left: number
}
/** Versions of the router itself: what runs, could be installed, starts at the next restart, and did not start. */
export interface System { version: string; update?: string; ready?: string; failed?: string; early?: boolean; support_end?: string; support?: 'soon' | 'ended'; keys?: string[] }
/** What is new in one version. Plain text: never show it as HTML. */
export interface Release { version: string; intro?: string; groups: { kind: '' | 'security' | 'new' | 'changed' | 'fixed' | 'removed'; items: string[] }[] }
export interface Update extends System { supported: boolean; development?: boolean; latest: string; news: Release[]; history: Release[]; checked: string | null; check: Progress; install: Progress }
export interface Cloud {
  supported: boolean; updates: boolean; report: Record<string, unknown>
  linked: boolean; account?: string; since?: string; contact?: string; problem?: string; sent?: unknown; ended?: string
}
export interface Progress { busy: boolean; done?: number; size?: number; error?: string }
export interface Package {
  name: string; title: string; about: string; service: string; license: string; memory_mb: number
  version: string; versions: string[]; latest: string; size: number; unsafe: string[]; data: boolean; problem?: string; fetch: Progress
}
export interface Packages { supported: boolean; development?: boolean; packages: Package[]; checked: string; refresh: Progress; free_mb: number }
export interface Change { time: string; from: number; to: number; result: 'confirmed' | 'reverted' | 'failed'; reason?: string }
/** The agent for a Zabbix server. */
export interface Zabbix { server: string; from?: string[]; send?: boolean; host?: string; key?: string }
export interface Client { mac: string; ip: string; ipv6?: string[]; hostname: string; network: string; port: string; last_seen: string; you?: boolean }
/** Processor, memory and temperature: now, and one value a minute, the newest last (null: not measured). */
export interface Load {
  now: { cpu: number; cores: number; memory_used: number; memory_total: number; temperature?: number; up: number; measured: boolean }
  step: number; to: number; cpu: (number | null)[]; memory: (number | null)[]; temperature: (number | null)[]
}
/** A part of the router that must run: dns, dhcp, ipv6, tv, undo, alerts, wireguard, or a package. */
export interface ServiceState { name: string; state: 'on' | 'starting' | 'failed' | 'stopped'; since?: string; restarts?: number }
/** Bytes a device exchanged with the internet. Without a mac it is in a VPN. */
export interface UsageDevice { mac?: string; addresses?: string[]; down: number; up: number }
export interface Usage { /** false: nothing is counted now */ counting: boolean; since: string; devices: UsageDevice[]; others: UsageDevice }

/** The traffic the map draws, in 5-minute steps over the last 24 hours. */
export interface MapSeries { down: number[]; up: number[] }
/** One device's traffic: its total over the 24 hours, and the newest step. */
export interface MapDevice { down: number; up: number; down_now: number; up_now: number }
export interface MapVPN { name: string; kind: 'client' | 'wireguard' | 'tailscale' | 'netbird' | 'zerotier'; series: MapSeries }
export interface MapTraffic {
  step: number; to: number
  networks: Record<string, MapSeries>
  wans: Record<string, MapSeries>
  vpns: MapVPN[]
  internet: MapSeries
  /** By hardware address, or by IP where there is none (a VPN). */
  devices: Record<string, MapDevice>
}

export type VPNKind = 'wireguard' | 'tailscale' | 'netbird' | 'zerotier'
/** A device in a VPN. What its VPN does not tell is left out. rx: bytes from the device, tx: to it. */
export interface VPNDevice {
  name?: string; addresses: string[]; mac?: string; state: 'online' | 'offline' | 'off' | 'idle'; seen?: string; way?: 'direct' | 'relay'; relay?: string; from?: string
  latency_ms?: number; rx?: number; tx?: number; os?: string; version?: string; owner?: string; id?: string; added?: string; expires?: string; networks?: string[]
}
export interface VPNDevices { kind: VPNKind; name?: string; up: boolean; problem?: string; devices: VPNDevice[] }
export interface Capture {
  id: string; on: string; dev: string; filter?: string; full: boolean; seconds: number; mb: number
  state: 'starting' | 'running' | 'done' | 'failed'; started: string; updated: string; packets: number; bytes: number
  dropped?: number; end?: 'time' | 'size' | 'stopped' | 'gone'; problem?: string; lines?: string[]
}
export type Tool = 'ping' | 'trace' | 'dns' | 'port' | 'blocked' | 'scan' | 'speed' | 'neighbours'
export interface Finding {
  protocol: string; from: string; to: string; port?: number; result: 'passed' | 'router' | 'dropped' | 'nowhere'; count: number
  why?: string; rule?: number; group?: string; text?: string; out?: string; now?: string; answered?: boolean
}
export interface ToolResult {
  id: number; tool: Tool; target: string; via: string; port: number; state: 'running' | 'done' | 'failed'; started: string; updated: string; problem?: string; address?: string
  ping?: { sent: number; received: number; min: number; avg: number; max: number; lines: string[] }
  hops?: { address?: string; name?: string; sent: number; received: number; avg: number; best: number; worst: number }[]
  dns?: { server: string; ms: number; status: string; secure: boolean; records: { name: string; type: string; ttl: number; value: string }[] }
  open?: 'open' | 'refused' | 'silent' | 'unreachable'; ms?: number
  devices?: { address: string; macs: string[]; own?: boolean }[]
  neighbours?: { port: string; protocol: string; name: string; about?: string; remote?: string; address?: string }[]
  speed?: { down: number; up: number }
  findings?: Finding[]
}
export interface ProblemReport { made: string; version: string; hardware: string; hidden: boolean; sections: { name: string; text: string }[] }
export interface Captures { running: Capture | null; files: Capture[] }
export interface Preset { name: string; title: string; url: string; ranges: number }
export interface BlockPreset { name: string; title: string; about: string; license: string; url: string; names: number }
export interface DNSStatus {
  on: boolean; paused_until?: string; counting: boolean
  counts: { questions: number; blocked: number; hours: { questions: number; blocked: number }[]; top_blocked: { name: string; count: number }[]; top_clients: { address: string; questions: number; blocked: number }[] }
  lists: { name: string; title: string; url: string; entries: number; updated?: string; tried?: string; error?: string; problem?: string }[]
  presets: BlockPreset[]
}
export interface CountryRuleStatus { kind: 'forward' | 'wireguard' | 'network'; name: string; codes: string[]; only: boolean }
export interface CountriesStatus {
  data: { month?: string; updated?: string; tried?: string; error?: string; ready: boolean; countries: number }
  continents: { name: string; countries: string[] }[]
  rules: (CountryRuleStatus & { refused: number })[]
  /** A device is there if one of yours wanted to go out. */
  refused: { time: string; address: string; country?: string; device?: string; protocol: string; port: number }[]
}
export interface SubnetSender { time: string; address: string; protocol: string; port?: number }
export interface SubnetsStatus { since?: string; addresses: { address: string; packets: number; bytes: number; last: string; from: SubnetSender[] }[] }
export interface CountryAnswer { address: string; country?: string; never: boolean; refused: CountryRuleStatus[] }
export interface Event { id: number; time: string; level: 'info' | 'warning' | 'error'; text: string }
export type Traffic = Record<string, { rx_bps: number; tx_bps: number }>
export interface Alert { id: number; time: string; kind: AlertKind | 'test'; subject?: string; level: 'info' | 'warning' | 'error'; text: string }
/** browsers: for push channels, how many browsers get them. */
export interface ChannelStatus { name: string; state: 'ok' | 'retrying' | 'refused'; error?: string; last_sent?: string; waiting: number; browsers?: number }
export interface Alerts { alerts: Alert[]; channels: ChannelStatus[] }
export interface AssistantProvider { id: string; name: string; eu: boolean; local?: boolean; model?: string; key: boolean; where: string }
export interface Assistant { on: boolean; provider: string; model: string; url?: string; keys: string[]; providers: AssistantProvider[] }
export interface AssistantPreview { id: string; provider: string; eu: boolean; expires: string; request: { method: string; url: string; header: Record<string, string>; body: string } }
export interface Proposal { title: string; explanation: string; config?: Config; gen: number; problem?: string }
export interface AssistantAnswer { text: string; proposal?: Proposal }
