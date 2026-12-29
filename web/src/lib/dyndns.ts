// Dynamic DNS: what each service asks for, as in internal/dyndns.
// SPDX-License-Identifier: AGPL-3.0-or-later
import type { DynDNS } from './types.ts'

/** login: what the user is. secret: what the password is. The words are in the texts. */
export interface Service { name: string; url: string; login?: 'user' | 'key' | 'domain'; secret: 'token' | 'password' | 'key' | 'secretKey' | 'ddnsPassword'; v6: boolean }
export const services: Record<string, Service> = {
  desec: { name: 'deSEC', url: 'https://desec.io', secret: 'token', v6: true },
  duckdns: { name: 'DuckDNS', url: 'https://www.duckdns.org', secret: 'token', v6: true },
  dynv6: { name: 'dynv6', url: 'https://dynv6.com', secret: 'token', v6: true },
  dynu: { name: 'Dynu', url: 'https://www.dynu.com', login: 'user', secret: 'ddnsPassword', v6: true },
  ipv64: { name: 'IPv64.net', url: 'https://ipv64.net', secret: 'token', v6: true },
  noip: { name: 'No-IP', url: 'https://www.noip.com', login: 'user', secret: 'password', v6: true },
  cloudflare: { name: 'Cloudflare', url: 'https://dash.cloudflare.com/profile/api-tokens', secret: 'token', v6: true },
  dyn: { name: 'Dyn (Oracle)', url: 'https://account.dyn.com', login: 'user', secret: 'key', v6: true },
  gandi: { name: 'Gandi', url: 'https://admin.gandi.net', secret: 'token', v6: true },
  hetzner: { name: 'Hetzner', url: 'https://console.hetzner.com', secret: 'token', v6: true },
  he: { name: 'Hurricane Electric', url: 'https://dns.he.net', secret: 'key', v6: true },
  infomaniak: { name: 'Infomaniak', url: 'https://manager.infomaniak.com', login: 'user', secret: 'ddnsPassword', v6: true },
  inwx: { name: 'INWX', url: 'https://www.inwx.de', login: 'user', secret: 'ddnsPassword', v6: false },
  namecheap: { name: 'Namecheap', url: 'https://www.namecheap.com', login: 'domain', secret: 'ddnsPassword', v6: false },
  ovh: { name: 'OVHcloud', url: 'https://www.ovhcloud.com', login: 'user', secret: 'ddnsPassword', v6: true },
  porkbun: { name: 'Porkbun', url: 'https://porkbun.com/account/api', login: 'key', secret: 'secretKey', v6: true },
  strato: { name: 'STRATO', url: 'https://www.strato.de', login: 'domain', secret: 'ddnsPassword', v6: true },
}
/** Free names for everybody, and services for people who have a domain there. */
export const free = ['desec', 'duckdns', 'dynu', 'dynv6', 'ipv64', 'noip']
export const own = Object.keys(services).filter((k) => !free.includes(k))
export const nameOfService = (p: string, custom: string) => services[p]?.name ?? (p === 'custom' ? custom : p)

export type Problem = 'host' | 'duck' | 'twice' | 'user' | 'password' | 'url' | 'ip' | 'domain' | 'both'
const hostRe = /^(\*\.)?([a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$/

/** What is wrong with a name, by field. The router checks it again. */
export function check(n: DynDNS, others: string[]): Partial<Record<'host' | 'user' | 'password' | 'url', Problem>> {
  const e: ReturnType<typeof check> = {}, s = services[n.provider]
  if (!hostRe.test(n.host) || n.host.length > 253) e.host = 'host'
  else if (n.provider === 'duckdns' && !n.host.endsWith('.duckdns.org')) e.host = 'duck'
  else if (others.includes(n.host)) e.host = 'twice'
  if (s) {
    if (s.login && !n.user) e.user = 'user'
    else if (n.provider === 'namecheap' && !e.host && n.host !== n.user && !n.host.endsWith(`.${n.user}`)) e.user = 'domain'
    if (!n.password) e.password = 'password'
    return e
  }
  if (n.url !== 'hidden') {
    if (!/^https:\/\/[^/@\s]+(\/|\?|$)/.test(n.url ?? '')) e.url = 'url'
    else if (!/\{ip6?\}/.test(n.url!)) e.url = 'ip'
  }
  if (!n.user !== !n.password) e.password = 'both'
  return e
}
