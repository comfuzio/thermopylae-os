// SPDX-License-Identifier: AGPL-3.0-or-later
import { readFileSync } from 'node:fs'
import { expect, it } from 'vitest'
import { files, plain, site, versioned } from '../../build-site.ts'

it('the website calculates as the router does (if not: node build-site.ts)', () => {
  for (const f of files) expect(readFileSync(new URL(`${f}.js`, site), 'utf8').replaceAll('\r\n', '\n')).toBe(plain(f))
  for (const f of ['page.js', 'index.html']) expect(readFileSync(new URL(f, site), 'utf8').replaceAll('\r\n', '\n')).toBe(versioned(f))
})
it('the page for Proxmox loads and sends nothing outside', () => {
  const html = readFileSync(new URL('index.html', site), 'utf8'), js = readFileSync(new URL('page.js', site), 'utf8')
  expect(html).not.toMatch(/<script(?![^>]*src="\/proxmox\/)|<form|(?:src|href)="http[^"]*"(?<!<a[^>]*)/)
  expect(html).not.toMatch(/ on\w+="/)
  expect(js).not.toMatch(/fetch|XMLHttp|sendBeacon|innerHTML|localStorage|cookie|location/)
})
