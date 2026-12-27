// Made from web/src/lib/ip6.ts by web/build-site.ts. Change it there.
// IPv6 addresses, as numbers. SPDX-License-Identifier: AGPL-3.0-or-later

/** null if it is not an IPv6 address. IPv4 inside one is not taken. */
export function parseIP6(text        )                {
  const halves = text.trim().toLowerCase().split('::')
  if (halves.length > 2) return null
  const [a, b] = halves.map((h) => (h ? h.split(':') : []))
  const left = a ?? [], all = b ? [...left, ...Array        (Math.max(0, 8 - left.length - b.length)).fill('0'), ...b] : left
  if (all.length !== 8 || (b && left.length + b.length > 7) || !all.every((x) => /^[0-9a-f]{1,4}$/.test(x))) return null
  return all.reduce((n, x) => (n << 16n) | BigInt(`0x${x}`), 0n)
}
export function parsePrefix6(text        )                 {
  const [a = '', b = '', more] = text.trim().split('/'), ip = parseIP6(a), bits = /^\d{1,3}$/.test(b) ? Number(b) : -1
  if (ip === null || more !== undefined || bits < 0 || bits > 128) return null
  const rest = BigInt(128 - bits)
  return { ip, first: (ip >> rest) << rest, bits }
}
/** As everybody writes it: the longest run of zeros left out. */
export function formatIP6(n        )         {
  const parts = Array.from({ length: 8 }, (_, i) => ((n >> BigInt(112 - 16 * i)) & 0xffffn).toString(16))
  let at = -1, long = 1
  for (let i = 0; i < 8; i++) { let j = i; while (parts[j] === '0') j++; if (j - i > long) { at = i; long = j - i } }
  return at < 0 ? parts.join(':') : `${parts.slice(0, at).join(':')}::${parts.slice(at + long).join(':')}`
}
export const isLinkLocal = (n        ) => n >> 118n === 0x3fan
/** What a provider assigns, or a private range (fd00::/8). */
export const isUsual = (n        ) => n >> 120n !== 0xffn && !isLinkLocal(n) && n > 1n
export const contains6 = (p         , n        ) => (n >> BigInt(128 - p.bits)) << BigInt(128 - p.bits) === p.first
