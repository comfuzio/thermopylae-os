import { expect, it } from 'vitest'
import { newKey, zabbixProblem } from '../../src/lib/zabbix.ts'

it('zabbix: what is wrong with the settings', () => {
  const p = (server: string, from: string[] = [], send = false) => zabbixProblem({ server, from, send })
  expect([p('10.0.10.5', ['lan']), p('zabbix.example.org', [], true), p('10.0.10.5', ['lan'], true)]).toEqual(['', '', ''])
  expect([p('10.0.10.', ['lan']), p('300.1.1.1', ['lan']), p('a b', [], true), p('zabbix.example.org', ['lan']), p('10.0.10.5')]).toEqual(['server', 'server', 'server', 'name', 'way'])
})
it('zabbix: a key', () => {
  expect(newKey()).toMatch(/^[0-9a-f]{64}$/)
  expect(newKey()).not.toBe(newKey())
})
