// The settings of the Zabbix agent. SPDX-License-Identifier: AGPL-3.0-or-later
import { parseIP } from './ip.ts'
import type { Zabbix } from './types.ts'

/** 256 random bits, as Zabbix writes a key. */
export const newKey = () => [...crypto.getRandomValues(new Uint8Array(32))].map((x) => x.toString(16).padStart(2, '0')).join('')

/** What is wrong: the server, its name where an address is needed, or no way to talk. */
export function zabbixProblem(z: Zabbix): '' | 'server' | 'name' | 'way' {
  const isAddress = parseIP(z.server) !== null
  if (!isAddress && !/^(?=.*[a-z])[a-z0-9-]+(\.[a-z0-9-]+)*$/i.test(z.server)) return 'server'
  if (!isAddress && z.from?.length) return 'name'
  return z.from?.length || z.send ? '' : 'way'
}
