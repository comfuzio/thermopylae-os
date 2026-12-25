// The language of the interface. It belongs to this browser, as the colours do.
// SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../texts.ts'

type Part<T> = T extends (...a: infer A) => unknown ? (...a: A) => string : T extends string ? string : { [K in keyof T]?: Part<T[K]> }
/** The texts of another language. What is missing stays in English. */
export type Translation = Part<typeof t>

// The project does not offer mk. Its files never get into a build.
const files = import.meta.glob<{ default: Translation }>(['../languages/*.ts', '!../languages/{mk,mkd,MK,MKD}{,-*,_*}.ts'])
const code = (path: string) => path.split('/').pop()!.replace('.ts', '')

/** The languages to choose from, by their own names. */
export const languages: [code: string, name: string][] = ['en', ...Object.keys(files).map(code)].map((c) => [c, own(c)])

function own(c: string): string {
  const name = new Intl.DisplayNames([c], { type: 'language' }).of(c) ?? c
  return name.charAt(0).toLocaleUpperCase(c) + name.slice(1)
}

/** The chosen language, else the first of the browser's that we have. */
export function pick(saved: string | null, wanted: readonly string[], have: string[]): string {
  if (saved && have.includes(saved)) return saved
  for (const w of wanted) {
    const found = have.find((h) => h.toLowerCase() === w.toLowerCase()) ?? have.find((h) => h === w.split('-')[0])
    if (found) return found
  }
  return 'en'
}

/** Puts the texts of a translation in the place of the English ones. */
export function put(into: Record<string, unknown>, from: Record<string, unknown>) {
  for (const [k, v] of Object.entries(from)) {
    const old = Object.hasOwn(into, k) ? into[k] : undefined
    if (typeof old !== typeof v || !v) continue
    if (typeof v === 'object') put(old as Record<string, unknown>, v as Record<string, unknown>)
    else into[k] = v
  }
}

export let language = 'en'

/** Has to end before the first page is loaded: some of them read texts at once. */
export async function speak() {
  const c = pick(localStorage.getItem('language'), navigator.languages, languages.map(([x]) => x))
  if (c === 'en') return
  try {
    put(t, (await files[`../languages/${c}.ts`]!()).default)
    language = document.documentElement.lang = c
  } catch { /* the English texts are there */ }
}

export function choose(c: string) {
  localStorage.setItem('language', c)
  location.reload()
}
