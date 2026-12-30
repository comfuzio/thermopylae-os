// SPDX-License-Identifier: AGPL-3.0-or-later
import { readFileSync } from 'node:fs'
import { expect, it } from 'vitest'
import { changelog, changelogPage, files, plain, site, versioned } from '../../build-site.ts'

it('the website calculates as the router does (if not: node build-site.ts)', () => {
  for (const f of files) expect(readFileSync(new URL(`${f}.js`, site), 'utf8').replaceAll('\r\n', '\n')).toBe(plain(f))
  for (const f of ['page.js', 'index.html']) expect(readFileSync(new URL(f, site), 'utf8').replaceAll('\r\n', '\n')).toBe(versioned(f))
})
it('the page for Proxmox loads and sends nothing outside', () => {
  const html = readFileSync(new URL('index.html', site), 'utf8'), js = readFileSync(new URL('page.js', site), 'utf8')
  expect(html).not.toMatch(/<script(?! src="\/theme\.js\?1"| type="module" src="\/proxmox\/)|<form|(?:src|href)="http[^"]*"(?<!<a[^>]*)/)
  expect(html).not.toMatch(/ on\w+="/)
  expect(js).not.toMatch(/fetch|XMLHttp|sendBeacon|innerHTML|localStorage|cookie|location/)
})
it('every page lets you choose the colours', () => {
  for (const page of ['index.html', 'changelog/index.html', 'proxmox/index.html']) {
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
