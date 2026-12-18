// SPDX-License-Identifier: AGPL-3.0-or-later
export function bits(n: number): string {
  for (const [size, unit] of [[1e9, 'Gbit/s'], [1e6, 'Mbit/s'], [1e3, 'kbit/s']] as const)
    if (n >= size) return `${(n / size).toFixed(n / size < 10 ? 1 : 0)} ${unit}`
  return `${Math.round(n)} bit/s`
}
const relative = new Intl.RelativeTimeFormat('en', { numeric: 'auto' })
export function ago(time: string, now = Date.now()): string {
  const s = Math.max(0, Math.round((now - Date.parse(time)) / 1000))
  if (s < 60) return relative.format(0, 'second')
  if (s < 3600) return relative.format(-Math.floor(s / 60), 'minute')
  if (s < 86400) return relative.format(-Math.floor(s / 3600), 'hour')
  return new Date(time).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' })
}
export const exact = (time: string) => new Date(time).toLocaleString()

/** The colour of a network, 0 to 7: it follows from the name, so a network
 *  looks the same on every page. The classes n0 to n7 set it. */
export const netHue = (name: string): number => [...name].reduce((h, ch) => (h * 31 + ch.charCodeAt(0)) >>> 0, 7) % 8
