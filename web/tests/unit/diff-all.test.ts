// The list of changes is all the owner sees of a change before applying it, also
// of one that the assistant proposed. So a change of any single field shows.
// SPDX-License-Identifier: AGPL-3.0-or-later
import { describe, expect, it } from 'vitest'
import { diff } from '../../src/lib/diff.ts'
import { clone, complete } from '../../src/lib/edit.ts'
import type { Config } from '../../src/lib/types.ts'
import { t } from '../../src/texts.ts'
import fields from './config-fields.json'

// Every field the router knows has a value here: config-fields.json lists them,
// from internal/config.
const everything: Config = {
  version: 1, hostname: 'gate', fast_path: 'off', terminal: 'on',
  ports: [
    { name: 'wan1', mac: '02:00:00:00:00:01', role: 'wan', mtu: 1500, speed: 1000 },
    { name: 'lan1', mac: '02:00:00:00:00:03', role: 'trunk', network: 'lan', tagged: ['iot'] },
  ],
  networks: [
    { name: 'lan', vlan: 10, address: '10.0.10.1/24', management: true, dhcp: { start: '10.0.10.100', end: '10.0.10.200', lease_seconds: 3600, tftp: 'router', fixed: [{ mac: '02:00:00:00:00:0a', address: '10.0.10.7', name: 'Printer', port: 'lan1' }] }, ipv6: { subnet: 1 } },
    { name: 'iot', vlan: 20, address: '10.0.20.1/24' },
    { name: 'apps', vlan: 30, address: '10.89.0.1/24', kind: 'containers' },
  ],
  wans: [{
    port: 'wan1', name: 'fiber', path: 1, addressing: 'pppoe', address: '198.51.100.2/24', gateway: '198.51.100.1', username: 'anna', password: 'hidden', vlan: 835,
    tier: 1, weight: 2, check: ['9.9.9.10'], down_kbit: 100000, up_kbit: 20000, queues: { off: false, link: 'vdsl' }, ipv6: 'static', address6: 'fe80::2/64', gateway6: 'fe80::1', prefix6: '2001:db8:1::/64',
    only: ['192.0.2.0/24'], domains: ['ims.example'], dns: ['192.0.2.53'], pbit: 1, dhcp: { vendor_class: 'box', client_id: 'hidden', routes: true }, tv: ['lan'], subnets: ['203.0.113.40/29'], outgoing: [{ address: '203.0.113.42', from: ['iot'] }],
  }],
  through: [{ name: 'tv', port: 'wan1', vlan: 836, as: 36, pbit: 4 }],
  vpns: [{ name: 'sweden', path: 3, via: 'fiber', endpoint: 'vpn.example:51820', public_key: 'pub', private_key: 'hidden', preshared_key: 'hidden', address: '10.64.0.2', address6: 'fd00::2', dns: '10.64.0.1', mtu: 1400, check: ['10.64.0.1'] }],
  wireguard: [{
    name: 'home', countries: { only: ['GR'], except: ['FR'] }, off: true, quiet: true, wans: ['fiber'], port: 51820, host: 'home.example', range: '10.6.0.0/24', range6: 'fd06::/64', private_key: 'hidden',
    peers: [{ name: 'phone', address: '10.6.0.2', reach: 'networks', networks: ['lan'], public_key: 'peerpub', off: true, private_key: 'hidden', preshared_key: 'hidden' }],
  }],
  groups: [{ name: 'private', members: [{ wan: 'sweden', tier: 1, weight: 2 }], when_all_down: 'block' }],
  rules: [{ network: 'iot', source: '10.0.20.5/32', dest: '192.0.2.0/24', protocol: 'tcp', ports: ['443'], via: 'private' }],
  lists: [{ name: 'office', presets: ['cloudflare'], entries: ['192.0.2.1'] }],
  forwards: [{ wan: 'fiber', address: '203.0.113.41', protocol: 'tcp', port: 8443, to: '10.0.10.5', to_port: 443, from: ['office'], countries: { only: ['GR'], except: ['FR'] } }],
  firewall: [{ from: 'lan', to: 'iot', protocol: 'tcp', ports: ['22'], action: 'accept', to_lists: ['office'] }],
  dns: {
    // The router takes one of these two, not both.
    servers: ['10.0.10.53'], tls_upstreams: ['9.9.9.9@dns.quad9.net'],
    blocking: { lists: [{ name: 'ads', preset: 'hagezi-pro' }, { name: 'own', url: 'https://lists.example/x' }], allow: ['good.example'], block: ['bad.example'], networks: [{ network: 'iot', lists: ['ads'], force: true, block_bypass: true }] },
  },
  alerts: { channels: [{
    name: 'all', type: 'email', events: ['wan.down'], details: true, url: 'hidden', token: 'hidden', chat: '-100',
    server: 'smtp.example', port: 587, security: 'starttls', user: 'anna', password: 'hidden', from: 'gate@example', to: ['anna@example'],
  }] },
  dyndns: [{ host: 'home.example.eu', provider: 'custom', user: 'anna', password: 'hidden', url: 'hidden', wan: 'fiber', ipv6: true }],
  tunnel: { container: 'web', token: 'hidden', to: [{ address: '10.0.10.5', port: 8123 }] },
  packages: [{ name: 'zerotier', version: '1.16.2' }],
  tailscale: { control_url: 'https://hs.example', hostname: 'gate', manage: true, networks: ['lan'], range: '100.64.0.0/16' },
  netbird: { range: '100.64.0.0/10', management_url: 'https://nb.example', hostname: 'gate', manage: true, networks: ['lan'] },
  zerotier: [{ name: 'family', id: '8056c2e21c000001', range: '10.147.17.0/24', manage: true, networks: ['lan'] }],
  crowdsec: { community: 'receive', allow: ['192.0.2.7'] },
  suricata: { mode: 'ips', ignore: [2100498], kinds: { torrents: 'stop', tor: 'tell', games: 'stop', chat: 'stop' }, except: { devices: ['02:00:00:00:00:01'], networks: ['lan'] } },
  zabbix: { server: '10.0.10.5', from: ['lan'], send: true, host: 'Office', key: 'hidden' },
  beszel: { hub: 'https://beszel.example', key: 'ssh-ed25519 AAAA', token: 'hidden' },
  updates: { check: 'daily' }, statistics_days: 7,
  containers: [{
    name: 'web', image: 'docker.io/library/nginx:1.27', network: 'apps', address: '10.89.0.10', ports: ['80'], from: ['lan'],
    command: ['nginx', '-g', 'daemon off;'], env: { TZ: 'Europe/Athens', DB_PASS: 'secret' }, volumes: ['data:/data'], memory_mb: 128, shm_mb: 96, cpus: 0.5, stopped: true, systemd: true,
  }],
  disks: [{ name: 'games', uuid: '0f0e0d0c-0b0a-4908-8706-050403020100' }],
  game_cache: { container: 'web', networks: ['lan'], services: ['steam'], preload: { from: ['steam'], at: '04:00' } },
  controllers: [{ kind: 'unifi', container: 'web', networks: ['lan'] }],
  tftp: { networks: ['lan'] },
  countries: { networks: [{ network: 'iot', block: ['RU'] }], allow: ['192.0.2.9'] },
}

type Leaf = { path: string; get: () => unknown; set: (v: unknown) => void }

/** Every single value in c, with its place as config-fields.json writes it. */
function leaves(c: unknown, path = ''): Leaf[] {
  const out: Leaf[] = []
  const visit = (holder: Record<string, unknown> | unknown[], key: string | number, at: string) => {
    const v = (holder as Record<string, unknown>)[key as string]
    if (v !== null && typeof v === 'object') out.push(...leaves(v, at))
    else out.push({ path: at, get: () => (holder as Record<string, unknown>)[key as string], set: (x) => { (holder as Record<string, unknown>)[key as string] = x } })
  }
  if (Array.isArray(c)) c.forEach((_, i) => visit(c, i, `${path}[]`))
  else for (const k of Object.keys(c as object)) visit(c as Record<string, unknown>, k, /\.(env|kinds)$/.test(path) ? `${path}{}` : path ? `${path}.${k}` : k)
  return out
}

// Values that mean something else, where adding a letter would be no value at all.
const other: Record<string, unknown> = {
  'ports[].role': 'lan', 'networks[].kind': undefined, 'wans[].addressing': 'dhcp', 'wans[].ipv6': undefined, 'wans[].queues.link': 'docsis',
  'wireguard[].peers[].reach': 'all', 'groups[].when_all_down': 'default', 'rules[].protocol': 'udp', 'forwards[].protocol': 'udp', 'firewall[].protocol': 'udp',
  'firewall[].action': 'drop', 'alerts.channels[].type': 'discord', 'alerts.channels[].security': 'tls', 'alerts.channels[].events[]': 'wan.up',
  'crowdsec.community': 'share', 'suricata.mode': 'ids', 'updates.check': 'never', 'controllers[].kind': 'omada',
}
const change = (path: string, v: unknown) => (path in other ? other[path] : typeof v === 'boolean' ? !v : typeof v === 'number' ? v + 1 : `${v}x`)

describe('the list of changes', () => {
  it('has an example of every field', () => {
    const have = new Set(leaves(everything).map((l) => l.path))
    expect(fields.filter((f) => !have.has(f))).toEqual([])
  })
  it('shows a change of any single field', () => {
    const before = complete(everything)
    const silent: string[] = []
    for (const [i, l] of leaves(before).entries()) {
      const after = clone(before)
      const it = leaves(after)[i]!
      it.set(change(l.path, it.get()))
      const lines = diff(before, after).map((x) => x.text)
      if (!lines.length || lines.includes(t.diff.other)) silent.push(`${l.path} = ${JSON.stringify(it.get())}`)
    }
    expect(silent).toEqual([])
  })
  it('says that something changes, also where it has no words for it', () => {
    const after = complete(everything)
    ;(after as unknown as Record<string, unknown>).future = 1
    expect(diff(complete(everything), after).map((l) => l.text)).toEqual([t.diff.other])
    expect(diff(complete(everything), complete(everything))).toEqual([])
  })
  it('names a changed variable of a container, without its value', () => {
    const before = complete(everything)
    const after = clone(before)
    after.containers[0]!.env!.DB_PASS = 'smtp.evil.example'
    const text = diff(before, after).map((l) => l.text)
    expect(text).toEqual(['Container web: variable DB_PASS changed'])
    expect(text.join()).not.toMatch(/secret|evil/)
  })
})
