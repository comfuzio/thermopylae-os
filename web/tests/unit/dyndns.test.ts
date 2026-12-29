import { readFileSync } from 'node:fs'
import { expect, it } from 'vitest'
import { check, services } from '../../src/lib/dyndns.ts'

it('knows the same services as the router, and what they need', () => {
  const go = readFileSync('../internal/dyndns/dyndns.go', 'utf8')
  const rows = [...go.matchAll(/^\t"([a-z0-9]+)":\s+\{(.*?)send:/gm)].map((m) => [m[1]!, m[2]!.includes('user: true'), m[2]!.includes('v6: true')])
  expect(rows.length).toBe(18)
  const here = Object.entries(services).map(([k, s]) => [k, !!s.login, s.v6])
  expect([...here, ['custom', false, true]].sort()).toEqual(rows.sort())
})
it('finds what is wrong', () => {
  const ok = { host: 'home.example.eu', provider: 'noip', user: 'a', password: 'b' }
  expect(check(ok, [])).toEqual({})
  expect(check(ok, ['home.example.eu'])).toEqual({ host: 'twice' })
  expect(check({ host: 'router', provider: 'noip' }, [])).toEqual({ host: 'host', user: 'user', password: 'password' })
  expect(check({ ...ok, provider: 'namecheap', user: 'example.com' }, [])).toEqual({ user: 'domain' })
  expect(check({ host: ok.host, provider: 'custom', url: 'http://x.example/{ip}', user: 'a' }, [])).toEqual({ url: 'url', password: 'both' })
  expect(check({ host: ok.host, provider: 'custom', url: 'https://x.example/' }, [])).toEqual({ url: 'ip' })
  expect(check({ host: ok.host, provider: 'custom', url: 'hidden' }, [])).toEqual({})
})
