// SPDX-License-Identifier: AGPL-3.0-or-later
import { readdirSync, readFileSync } from 'node:fs'
import { expect, it } from 'vitest'
import { changelog, changelogPage, files, plain, site, versioned } from '../../build-site.ts'

const pages = ['index.html', 'changelog/index.html', 'proxmox/index.html', 'pfsense-opnsense-alternative/index.html', 'unifi-gateway-vm/index.html']

it('the website calculates as the router does (if not: node build-site.ts)', () => {
  for (const f of files) expect(readFileSync(new URL(`${f}.js`, site), 'utf8').replaceAll('\r\n', '\n')).toBe(plain(f))
  for (const f of ['page.js', 'index.html']) expect(readFileSync(new URL(f, site), 'utf8').replaceAll('\r\n', '\n')).toBe(versioned(f))
})
it('the page for Proxmox loads and sends nothing outside', () => {
  const html = readFileSync(new URL('index.html', site), 'utf8'), js = readFileSync(new URL('page.js', site), 'utf8')
  expect(html).not.toMatch(/<script(?! src="\/theme\.js\?1"| type="module" src="\/proxmox\/)|<form|(?:src|href)="http[^"]*"(?<!<a[^>]*|<link rel="canonical"[^>]*)/)
  expect(html).not.toMatch(/ on\w+="/)
  expect(js).not.toMatch(/fetch|XMLHttp|sendBeacon|innerHTML|localStorage|cookie|location/)
})
it('every page lets you choose the colours', () => {
  for (const page of pages) {
    const html = readFileSync(new URL(`../${page}`, site), 'utf8')
    expect(html.indexOf('<script src="/theme.js?1"></script>')).toBeGreaterThan(0)
    expect(html.split('id="theme"').length).toBe(2)
    expect(html).toContain('color-scheme: dark;')
    expect(html).not.toContain('prefers-color-scheme')
  }
  expect(readFileSync(new URL('../theme.js', site), 'utf8')).not.toMatch(/fetch|XMLHttp|sendBeacon|cookie|location/)
})
it('the changelog has the notes of every version (if not: node build-site.ts)', () => {
  const html = readFileSync(changelogPage, 'utf8').replaceAll('\r\n', '\n')
  expect(html).toBe(changelog())
  expect(html).not.toMatch(/<script(?! src="\/theme\.js\?1">)|<!-- (?!Made by)|<li>- |undefined|Invalid/)
  expect(html.indexOf('id="v0.2.0"')).toBeLessThan(html.indexOf('id="v0.1.0"'))
  const items = ['0.1.0', '0.2.0', '0.2.1'].flatMap((v) => readFileSync(new URL(`../../../release/notes/${v}.txt`, import.meta.url), 'utf8').match(/^- /gm)!)
  expect(html.split('id="website"')[0]!.match(/<li>/g)!.length).toBeGreaterThanOrEqual(items.length)
})
it('search engines and shared links find every page', () => {
  const root = new URL('../', site), map = readFileSync(new URL('sitemap.xml', root), 'utf8')
  const all = readdirSync(root, { recursive: true, encoding: 'utf8' }).map((f) => f.replaceAll('\\', '/')).filter((f) => f.endsWith('.html'))
  expect(all.sort()).toEqual([...pages].sort())
  expect(map.match(/<loc>/g)!.length).toBe(pages.length)
  const titles = pages.map((page) => {
    const html = readFileSync(new URL(page, root), 'utf8'), url = `https://thermopylae-os.eu/${page.replace('index.html', '')}`
    const title = /<title>(.+?)<\/title>/.exec(html)![1]!
    expect(map).toContain(`<loc>${url}</loc>`)
    expect(html).toContain(`<link rel="canonical" href="${url}">`)
    expect(html).toContain(`<meta property="og:url" content="${url}">`)
    expect(html).toContain(`<meta property="og:title" content="${title}">`)
    expect(html.match(/<h1/g)!.length).toBe(1)
    // Every link inside the website leads to a page that exists.
    for (const [, path] of html.matchAll(/<a [^>]*?href="\/([^"#?]*)"/g)) expect(pages).toContain(`${path}index.html`)
    return title
  })
  expect(new Set(titles).size).toBe(pages.length)
  expect(readFileSync(new URL('robots.txt', root), 'utf8')).toContain('Sitemap: https://thermopylae-os.eu/sitemap.xml')
  expect(readFileSync(new URL('preview.png', root)).length).toBeGreaterThan(1000)
})
