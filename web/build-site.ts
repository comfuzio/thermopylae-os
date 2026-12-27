// The website's page for new Proxmox servers calculates with the same code as the
// router. This writes it there without its types: node build-site.ts
// A unit test tells if somebody forgot. SPDX-License-Identifier: AGPL-3.0-or-later
import { createHash } from 'node:crypto'
import { readFileSync, writeFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'

/** Written by hand, and only used there. */
export const own = ['page.js', 'routers.js']
export const site = new URL('../server/site/proxmox/', import.meta.url)
export const files = ['ip', 'ip6', 'proxmox', 'subnet']
const read = (u: URL) => readFileSync(u, 'utf8').replaceAll('\r\n', '\n')
const source = (name: string) => read(new URL(`src/lib/${name}.ts`, import.meta.url))
// Caches between here and a browser keep scripts for hours. With the version in
// each name, nobody gets an old one together with a new one.
const asks = /(\/proxmox\/page\.js|\.\/\w+\.js)\?\w+/g
const version = createHash('sha256').update([...files.map(source), ...own.map((f) => read(new URL(f, site)).replace(asks, '$1'))].join('\0')).digest('hex').slice(0, 8)
export const versioned = (name: string) => read(new URL(name, site)).replace(asks, `$1?${version}`)
export function plain(name: string): string {
  const js = stripTypeScriptTypes(source(name))
  return `// Made from web/src/lib/${name}.ts by web/build-site.ts. Change it there.\n` + js.replace(/from '\.\/(\w+)\.ts'/g, `from './$1.js?${version}'`).replace(/[ \t]+$/gm, '').replace(/\n{3,}/g, '\n\n').trimEnd() + '\n'
}
if (import.meta.main) for (const f of files) writeFileSync(new URL(`${f}.js`, site), plain(f))
if (import.meta.main) for (const f of ['page.js', 'index.html']) writeFileSync(new URL(f, site), versioned(f))
