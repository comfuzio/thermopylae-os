// The website's page for new Proxmox servers calculates with the same code as the
// router. This writes it there without its types: node build-site.ts
// A unit test tells if somebody forgot. SPDX-License-Identifier: AGPL-3.0-or-later
import { readFileSync, writeFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'

export const site = new URL('../server/site/proxmox/', import.meta.url)
export const files = ['ip', 'proxmox', 'subnet']
export function plain(name: string): string {
  const js = stripTypeScriptTypes(readFileSync(new URL(`src/lib/${name}.ts`, import.meta.url), 'utf8').replaceAll('\r\n', '\n'))
  return `// Made from web/src/lib/${name}.ts by web/build-site.ts. Change it there.\n` + js.replace(/from '\.\/(\w+)\.ts'/g, "from './$1.js'").replace(/[ \t]+$/gm, '').replace(/\n{3,}/g, '\n\n').trimEnd() + '\n'
}
if (import.meta.main) for (const f of files) writeFileSync(new URL(`${f}.js`, site), plain(f))
