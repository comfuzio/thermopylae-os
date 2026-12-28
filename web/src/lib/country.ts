// Countries in words, and as forms have them. SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../texts.ts'
import type { Config, CountryRule } from './types.ts'

const names = new Intl.DisplayNames(['en'], { type: 'region' })
/** Names that this project writes in its own way. */
const own: Record<string, string> = { MK: 'Skopje' }
/** The name of a country: ours, or the browser's. Every page takes names from here. */
export const country = (code: string) => { if (own[code]) return own[code]; try { return names.of(code) ?? code } catch { return code } }
/** Codes in the order of their names. */
export const byName = (codes: string[]) => [...codes].sort((a, b) => country(a).localeCompare(country(b), 'en'))
export const sayCodes = (codes: string[]) => byName(codes).map(country).join(', ')
export const sayWho = (r?: CountryRule) => [r?.only?.length ? t.countries.only(sayCodes(r.only)) : '', r?.except?.length ? t.countries.except(sayCodes(r.except)) : ''].filter(Boolean).join(', ') || t.countries.all

/** The settings without empty parts, or nothing at all, so that nothing looks changed. */
export function tidy(c: NonNullable<Config['countries']>): Config['countries'] {
  const networks = (c.networks ?? []).filter((n) => n.block.length), allow = c.allow ?? []
  return networks.length || allow.length ? { ...(networks.length ? { networks } : {}), ...(allow.length ? { allow } : {}) } : undefined
}

/** Who gets in, as a form has it: everyone, only some, or everyone but some. */
export interface Who { mode: string; codes: string[] }
export const toWho = (r?: CountryRule): Who => (r?.only?.length ? { mode: 'only', codes: [...r.only] } : r?.except?.length ? { mode: 'except', codes: [...r.except] } : { mode: 'all', codes: [] })
export const fromWho = (w: Who): { countries?: CountryRule } => (w.mode === 'all' || !w.codes.length ? {} : { countries: { [w.mode]: [...w.codes].sort() } })
