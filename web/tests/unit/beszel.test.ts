import { expect, it } from 'vitest'
import { beszelProblem, cleanKey } from '../../src/lib/beszel.ts'

const key = `ssh-ed25519 ${'A'.repeat(68)}`, token = '0b6e3c1a-aaaa-4bbb-8ccc-1234567890ab'
it('beszel: what is wrong with the settings', () => {
  const p = (hub: string, k = key, t = token) => beszelProblem({ hub, key: k, token: t })
  for (const hub of ['https://beszel.example.org', 'http://10.0.10.5:8090', 'http://100.70.1.2:8090', 'https://192.0.2.7', 'http://beszel:8090', 'https://example.org:8443/beszel/']) expect(p(hub), hub).toBe('')
  for (const hub of ['10.0.10.5:8090', 'beszel', 'http://10.0.10:8090', 'https://a b', 'https://a:b@example.org']) expect(p(hub), hub).toBe('hub')
  expect(p('http://192.0.2.7:8090')).toBe('plain')
  expect([p('https://b.example', 'ssh-rsa AAAA'), p('https://b.example', key, 'a b c'), p('https://b.example', key, 'hidden'), p('', key), p('https://b.example', '')]).toEqual(['key', 'token', '', 'missing', 'missing'])
})
it('beszel: a key as it is copied', () => {
  expect([cleanKey(` "${key}"\n`), cleanKey(`${key} beszel hub`)]).toEqual([key, key])
})
