// The website's page for new Proxmox servers calculates with the same code as the
// router. This writes it there without its types: node build-site.ts
// It also makes the changelog, from the notes of the versions (release/notes) and
// of the website (server/changes.txt). A unit test tells if somebody forgot. SPDX-License-Identifier: AGPL-3.0-or-later
import { createHash } from 'node:crypto'
import { mkdirSync, readdirSync, readFileSync, writeFileSync } from 'node:fs'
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

export const changelogPage = new URL('../server/site/changelog/index.html', import.meta.url)
const notes = new URL('../release/notes/', import.meta.url)
const escape = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
const rich = (s: string) => escape(s).replace(/https:\/\/[^\s),]+[^\s),.]/g, (u) => `<a target="_blank" rel="noopener" href="${u}">${u.slice(8)}</a>`)
/** The first words of an item say what it is about, if a colon ends them. */
const item = (s: string) => { const m = /^([^:.]{2,60}):(?= )/.exec(s); return `<li>${m ? `<b>${rich(m[1]!)}:</b>${rich(s.slice(m[0].length))}` : rich(s)}</li>` }
const day = (d: string) => new Date(`${d}T00:00:00Z`).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' })
const newer = (a: string, b: string) => b.localeCompare(a, 'en', { numeric: true })

/** Paragraphs, headings such as "New:", and lists, as release/README.md describes them. */
function body(text: string): string {
  const out: string[] = []; let list = false
  const end = () => { if (list) out.push('</ul>'); list = false }
  for (const line of text.split('\n').map((l) => l.trim()).filter(Boolean)) {
    if (line.startsWith('- ')) { if (!list) out.push('<ul>'); list = true; out.push(item(line.slice(2))); continue }
    end(); out.push(/^(Security|New|Changed|Fixed|Removed):$/.test(line) ? `<h3>${line.slice(0, -1)}</h3>` : `<p>${rich(line)}</p>`)
  }
  end(); return out.join('\n')
}
export function changelog(): string {
  const dates = new Map(read(new URL('dates', notes)).split('\n').filter((l) => /^\d/.test(l)).map((l) => [l.split(' ')[0]!, l.slice(l.indexOf(' ') + 1).trim()]))
  const versions = readdirSync(notes).filter((f) => /^\d.*\.txt$/.test(f)).map((f) => f.slice(0, -4)).sort(newer)
  const when = (v: string) => { const d = dates.get(v); return !d ? 'Not released yet' : /^\d{4}-\d\d-\d\d$/.test(d) ? `<time datetime="${d}">${day(d)}</time>` : escape(d[0]!.toUpperCase() + d.slice(1)) }
  const releases = versions.map((v) => `<section id="v${v}"${dates.has(v) ? '' : ' class="next"'}>\n<div class="side"><h2>${v}</h2><p>${when(v)}</p></div>\n<div class="text">\n${dates.has(v) ? '' : '<p>What is finished so far. It can still change until this version is released.</p>\n'}${body(read(new URL(`${v}.txt`, notes)))}\n</div>\n</section>`)
  const website = read(new URL('../server/changes.txt', import.meta.url)).split(/^== /m).filter(Boolean).map((part) => {
    const [head, ...rest] = part.split(' ==\n')
    return `<h3><time datetime="${head}">${day(head!)}</time></h3>\n${body(rest.join(''))}`
  })
  return read(new URL('changelog.html', import.meta.url))
    .replace('<!-- jump -->', () => [...versions.map((v) => `<a href="#v${v}">${v}</a>`), '<a href="#website">Website</a>'].join('\n    '))
    .replace('<!-- versions -->', () => releases.join('\n')).replace('<!-- website -->', () => website.join('\n'))
}
if (import.meta.main) { mkdirSync(new URL('.', changelogPage), { recursive: true }); writeFileSync(changelogPage, changelog()) }
if (import.meta.main) for (const f of files) writeFileSync(new URL(`${f}.js`, site), plain(f))
if (import.meta.main) for (const f of ['page.js', 'index.html']) writeFileSync(new URL(f, site), versioned(f))
