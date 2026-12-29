// A Cloudflare tunnel and its container, as in internal/config/tunnel.go. SPDX-License-Identifier: AGPL-3.0-or-later
import { formatIP, overlap, parseIP, parsePrefix } from './ip.ts'
import { type Draft } from './edit.ts'
import type { Tunnel, TunnelTarget } from './types.ts'

export const image = 'docker.io/cloudflare/cloudflared:latest'

/** The token in what somebody pasted: Cloudflare shows it only inside a command. */
export function tokenIn(text: string): string {
  for (const [s] of text.matchAll(/eyJ[A-Za-z0-9+/]+={0,2}/g)) {
    try {
      const v = JSON.parse(atob(s)) as Record<string, unknown>
      if (v.a && v.t && v.s) return s
    } catch { /* not this one */ }
  }
  return ''
}

export type Problem = 'ip' | 'port' | 'outside' | 'router' | 'twice'
/** What is wrong with a service, if anything. */
export function check(c: Draft, x: TunnelTarget, others: TunnelTarget[]): Problem | '' {
  const ip = parseIP(x.address)
  if (ip === null) return 'ip'
  if (!Number.isInteger(x.port) || x.port < 1 || x.port > 65535) return 'port'
  if (c.networks.some((n) => parsePrefix(n.address)?.ip === ip)) return 'router'
  const own = c.containers.find((y) => y.name === c.tunnel?.container)?.network
  if (!c.networks.some((n) => { const p = parsePrefix(n.address); return n.name !== own && p && ip > p.first && ip < p.last })) return 'outside'
  return others.some((o) => o.address === x.address && o.port === x.port) ? 'twice' : ''
}

/** What to enter at Cloudflare. A port that is usually HTTPS gets that. */
export const urlOf = (x: TunnelTarget) => ([443, 8443, 9443].includes(x.port) ? `https://${x.address}${x.port === 443 ? '' : `:${x.port}`}` : `http://${x.address}${x.port === 80 ? '' : `:${x.port}`}`)

/** Sets it up, or gives it another token. An empty token keeps the stored one. False: no range is free. */
export function setTunnel(c: Draft, token: string): boolean {
  if (c.tunnel) {
    if (token) c.tunnel.token = token
    return true
  }
  // A network of its own: containers in one network reach each other without the firewall.
  const taken = c.networks.map((n) => parsePrefix(n.address)).filter((p) => !!p)
  const name = (used: string[], want: string) => { let n = want; for (let i = 2; used.includes(n); i++) n = `${want}${i}`; return n }
  for (let i = 255; i >= 0; i--) {
    const p = parsePrefix(`10.89.${i}.1/24`)!
    if (taken.some((q) => overlap(p, q))) continue
    const network = name(c.networks.map((n) => n.name), 'tunnel'), container = name(c.containers.map((x) => x.name), 'cloudflared')
    c.networks.push({ name: network, vlan: 0, address: `10.89.${i}.1/24`, kind: 'containers' })
    c.containers.push({ name: container, image, network, address: formatIP(p.ip + 1), command: ['tunnel', 'run'], memory_mb: 256, cpus: 1 })
    c.tunnel = { container, token }
    return true
  }
  return false
}

export function removeTunnel(c: Draft) {
  const x = c.containers.find((y) => y.name === c.tunnel?.container)
  delete c.tunnel
  c.containers = c.containers.filter((y) => y !== x)
  if (x && !c.containers.some((y) => y.network === x.network)) c.networks = c.networks.filter((n) => n.name !== x.network)
}
export function setTargets(c: Draft, to: TunnelTarget[]) {
  const { to: _, ...rest } = c.tunnel as Tunnel
  c.tunnel = to.length ? { ...rest, to } : rest
}
