// Pasting into a terminal. SPDX-License-Identifier: AGPL-3.0-or-later

/**
 * What of a pasted text goes to the shell. Websites can hide things in a text
 * that you copy: control characters are left out, and line ends at the end, so
 * that one command waits for Enter. Several lines run at once, so ask first.
 */
export function clean(text: string): { text: string; lines: number } {
  const s = text.replace(/\r\n?/g, '\n').replace(/[^\P{Cc}\n\t]/gu, '').replace(/\n+$/, '')
  return { text: s, lines: s ? s.split('\n').length : 0 }
}

/** Bytes for JSON, as Go writes them. */
export function encode(text: string): string {
  let s = ''
  for (const b of new TextEncoder().encode(text)) s += String.fromCharCode(b)
  return btoa(s)
}
export const decode = (s: string) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0))
