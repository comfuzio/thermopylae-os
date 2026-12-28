// SPDX-License-Identifier: AGPL-3.0-or-later
import { readdirSync } from 'node:fs'
import { expect, it } from 'vitest'
import { languages, pick, put } from '../../src/lib/language.ts'

it('follows the browser, unless a language was chosen', () => {
  const have = ['en', 'de', 'pt-BR']
  expect(pick(null, ['fr-FR', 'de-AT', 'en'], have)).toBe('de')
  expect(pick(null, ['pt-br'], have)).toBe('pt-BR')
  expect(pick(null, ['en-GB', 'de'], have)).toBe('en')
  expect(pick('en', ['de'], have)).toBe('en')
  expect(pick('gone', ['fr'], have)).toBe('en')
})
it('keeps the English text where a translation has none', () => {
  const t = { a: 'one', b: { c: 'two', d: (n: number) => `${n} three` }, e: 'five' }
  put(t, { a: 'eins', b: { d: (n: number) => `${n} drei` }, e: '', unknown: 'x', toString: 'x' })
  expect([t.a, t.b.c, t.b.d(3), t.e]).toEqual(['eins', 'two', '3 drei', 'five'])
  expect(Object.keys(t)).toEqual(['a', 'b', 'e'])
})
it('does not let a text take the place of a function', () => {
  const t = { d: (n: number) => `${n} three` }
  put(t, { d: 'drei' })
  expect(t.d(3)).toBe('3 three')
})
it('names every language in itself', () => { for (const [code, name] of languages) expect(name.toLowerCase()).not.toBe(code) })
it('has only languages that the project offers, each under its code', () => {
  const codes = readdirSync('src/languages').filter((f) => f !== 'README.md').map((f) => f.replace(/\.ts$/, ''))
  for (const c of codes) {
    expect(Intl.getCanonicalLocales(c), 'the usual spelling of the code').toEqual([c])
    expect(new Intl.Locale(c).language, 'not offered by this project').not.toBe('mk')
  }
})
