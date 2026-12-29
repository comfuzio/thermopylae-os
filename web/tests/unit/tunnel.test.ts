// A tunnel is a network, a container and an entry, which must fit together. SPDX-License-Identifier: AGPL-3.0-or-later
import { expect, it } from 'vitest'
import { complete, usesOfContainer } from '../../src/lib/edit.ts'
import { check, removeTunnel, setTargets, setTunnel, tokenIn, urlOf } from '../../src/lib/tunnel.ts'

const token = btoa(JSON.stringify({ a: 'account', t: 'tunnel', s: 'secret' }))
const draft = () => complete({ version: 1, hostname: 'gate', ports: [], wans: [], networks: [{ name: 'lan', vlan: 1, address: '10.0.1.1/24', management: true }, { name: 'apps', vlan: 0, kind: 'containers', address: '10.89.255.1/24' }] })

it('finds the token in a command', () => {
  expect(tokenIn(`cloudflared.exe service install ${token}`)).toBe(token)
  expect(tokenIn(` ${token}\n`)).toBe(token)
  for (const x of ['', 'eyJhIjoxfQ==', 'brew install cloudflared', token.slice(0, 20)]) expect(tokenIn(x)).toBe('')
})

it('sets up a network of its own, and takes all of it away again', () => {
  const d = draft(), before = JSON.stringify(d)
  expect(setTunnel(d, token)).toBe(true)
  expect(d.networks.at(-1)).toMatchObject({ name: 'tunnel', kind: 'containers', address: '10.89.254.1/24' })
  expect(d.containers).toEqual([expect.objectContaining({ name: 'cloudflared', network: 'tunnel', address: '10.89.254.2', command: ['tunnel', 'run'] })])
  expect(JSON.stringify(d.containers)).not.toContain(token)
  expect(usesOfContainer(d, 'cloudflared')).toHaveLength(1)
  setTargets(d, [{ address: '10.0.1.20', port: 80 }])
  setTunnel(d, '')
  expect(d.tunnel).toEqual({ container: 'cloudflared', token, to: [{ address: '10.0.1.20', port: 80 }] })
  removeTunnel(d)
  expect(JSON.stringify(d)).toBe(before)
})

it('says what is wrong with a service', () => {
  const d = draft(); setTunnel(d, token)
  const x = (address: string, port = 80) => check(d, { address, port }, [{ address: '10.0.1.9', port: 80 }])
  expect([x('nas'), x('10.0.1.20', 0), x('10.0.1.1'), x('10.89.254.1'), x('8.8.8.8'), x('10.89.254.2'), x('10.0.1.9'), x('10.0.1.20'), x('10.89.255.7')]).toEqual(['ip', 'port', 'router', 'router', 'outside', 'outside', 'twice', '', ''])
  expect([80, 443, 8123, 8443].map((port) => urlOf({ address: '10.0.1.20', port }))).toEqual(['http://10.0.1.20', 'https://10.0.1.20', 'http://10.0.1.20:8123', 'https://10.0.1.20:8443'])
})
