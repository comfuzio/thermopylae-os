// SPDX-License-Identifier: AGPL-3.0-or-later
/** A size in bytes, such as 1.2 GB. */
export function bytes(n: number): string {
  for (const [size, unit] of [[1e9, 'GB'], [1e6, 'MB'], [1e3, 'KB']] as const)
    if (n >= size) return `${(n / size).toFixed(n / size < 10 ? 1 : 0)} ${unit}`
  return `${Math.round(n)} B`
}
export function bits(n: number): string {
  for (const [size, unit] of [[1e9, 'Gbit/s'], [1e6, 'Mbit/s'], [1e3, 'kbit/s']] as const)
    if (n >= size) return `${(n / size).toFixed(n / size < 10 ? 1 : 0)} ${unit}`
  return `${Math.round(n)} bit/s`
}
/** The speed of a link, given in Mbit/s: 2.5 Gbit/s. */
export const link = (mbit: number) => (mbit >= 1000 ? `${mbit / 1000} Gbit/s` : `${mbit} Mbit/s`)
/** A size in the units of files, such as 1.2 MB. */
export function bytes(n: number): string {
  for (const [size, unit] of [[1 << 30, 'GB'], [1 << 20, 'MB'], [1 << 10, 'KB']] as const)
    if (n >= size) return `${(n / size).toFixed(n / size < 10 ? 1 : 0)} ${unit}`
  return `${n} bytes`
}
/** 75 seconds as 1:15. */
export const clock = (s: number) => `${Math.floor(Math.max(0, s) / 60)}:${String(Math.floor(Math.max(0, s) % 60)).padStart(2, '0')}`
const relative = new Intl.RelativeTimeFormat('en', { numeric: 'auto' })
export function ago(time: string, now = Date.now()): string {
  const s = Math.max(0, Math.round((now - Date.parse(time)) / 1000))
  if (s < 60) return relative.format(0, 'second')
  if (s < 3600) return relative.format(-Math.floor(s / 60), 'minute')
  if (s < 86400) return relative.format(-Math.floor(s / 3600), 'hour')
  return new Date(time).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' })
}
/** A date without a time, such as 2027-07-31. */
export const day = (date: string) => new Date(`${date}T12:00`).toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: 'numeric' })
export const exact = (time: string) => new Date(time).toLocaleString()
