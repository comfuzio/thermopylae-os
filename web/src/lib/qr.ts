// QR codes, for the files of WireGuard devices: the phone app scans them. Byte
// mode only, with the low level of error correction that phones scan best from
// a screen. It follows ISO/IEC 18004 the way Project Nayuki's generator does.
// SPDX-License-Identifier: AGPL-3.0-or-later

// Per version 1 to 40, for the levels L and M.
const ECC_PER_BLOCK = {
  L: [7, 10, 15, 20, 26, 18, 20, 24, 30, 18, 20, 24, 26, 30, 22, 24, 28, 30, 28, 28, 28, 28, 30, 30, 26, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30],
  M: [10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24, 28, 28, 26, 26, 26, 26, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28],
}
const BLOCKS = {
  L: [1, 1, 1, 1, 1, 2, 2, 2, 2, 4, 4, 4, 4, 4, 6, 6, 6, 6, 7, 8, 8, 9, 9, 10, 12, 12, 12, 13, 14, 15, 16, 17, 18, 19, 19, 20, 21, 22, 24, 25],
  M: [1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10, 10, 11, 13, 14, 16, 17, 17, 18, 20, 21, 23, 25, 26, 28, 29, 31, 33, 35, 37, 38, 40, 43, 45, 47, 49],
}
const FORMAT = { L: 1, M: 0 }
export type Level = keyof typeof FORMAT

function rawModules(ver: number) {
  let n = (16 * ver + 128) * ver + 64
  if (ver >= 2) {
    const align = Math.floor(ver / 7) + 2
    n -= (25 * align - 10) * align - 55
    if (ver >= 7) n -= 36
  }
  return n
}
const dataCodewords = (ver: number, l: Level) => Math.floor(rawModules(ver) / 8) - ECC_PER_BLOCK[l][ver - 1]! * BLOCKS[l][ver - 1]!

function mul(x: number, y: number) {
  let z = 0
  for (let i = 7; i >= 0; i--) {
    z = (z << 1) ^ ((z >>> 7) * 0x11d)
    z ^= ((y >>> i) & 1) * x
  }
  return z
}
function divisor(degree: number) {
  const r = new Array<number>(degree).fill(0)
  r[degree - 1] = 1
  let root = 1
  for (let i = 0; i < degree; i++) {
    for (let j = 0; j < r.length; j++) {
      r[j] = mul(r[j]!, root)
      if (j + 1 < r.length) r[j]! ^= r[j + 1]!
    }
    root = mul(root, 2)
  }
  return r
}
function remainder(data: number[], div: number[]) {
  const r = new Array<number>(div.length).fill(0)
  for (const b of data) {
    const factor = b ^ r.shift()!
    r.push(0)
    div.forEach((c, i) => (r[i]! ^= mul(c, factor)))
  }
  return r
}

const bit = (x: number, i: number) => ((x >>> i) & 1) !== 0

/** The modules of a QR code, rows of dark (true) and light, without the quiet zone. Null if the text is too long. */
export function qr(text: string, level: Level = 'L'): boolean[][] | null {
  const bytes = new TextEncoder().encode(text)
  let ver = 1
  for (; ver <= 40; ver++) if (4 + (ver < 10 ? 8 : 16) + bytes.length * 8 <= dataCodewords(ver, level) * 8) break
  if (ver > 40) return null

  // The data: mode, length, bytes, end, padding.
  const bits: number[] = []
  const put = (v: number, n: number) => { for (let i = n - 1; i >= 0; i--) bits.push((v >>> i) & 1) }
  put(4, 4)
  put(bytes.length, ver < 10 ? 8 : 16)
  bytes.forEach((b) => put(b, 8))
  const capacity = dataCodewords(ver, level) * 8
  put(0, Math.min(4, capacity - bits.length))
  put(0, (8 - (bits.length % 8)) % 8)
  for (let pad = 0xec; bits.length < capacity; pad ^= 0xec ^ 0x11) put(pad, 8)
  const data: number[] = []
  for (let i = 0; i < bits.length; i += 8) data.push(bits.slice(i, i + 8).reduce((a, b) => a * 2 + b, 0))

  // Error correction, in blocks that are then interleaved.
  const blocks = BLOCKS[level][ver - 1]!, eccLen = ECC_PER_BLOCK[level][ver - 1]!
  const raw = Math.floor(rawModules(ver) / 8)
  const short = blocks - (raw % blocks), shortLen = Math.floor(raw / blocks)
  const div = divisor(eccLen)
  const parts: number[][] = []
  for (let i = 0, k = 0; i < blocks; i++) {
    const d = data.slice(k, k + shortLen - eccLen + (i < short ? 0 : 1))
    k += d.length
    const ecc = remainder(d, div)
    if (i < short) d.push(0)
    parts.push([...d, ...ecc])
  }
  const words: number[] = []
  for (let i = 0; i < parts[0]!.length; i++) parts.forEach((p, j) => { if (i !== shortLen - eccLen || j >= short) words.push(p[i]!) })

  // Fixed patterns.
  const size = ver * 4 + 17
  const dark = Array.from({ length: size }, () => new Array<boolean>(size).fill(false))
  const fixed = Array.from({ length: size }, () => new Array<boolean>(size).fill(false))
  const set = (x: number, y: number, on: boolean) => { dark[y]![x] = on; fixed[y]![x] = true }
  for (let i = 0; i < size; i++) { set(6, i, i % 2 === 0); set(i, 6, i % 2 === 0) }
  for (const [x, y] of [[3, 3], [size - 4, 3], [3, size - 4]] as const) {
    for (let dy = -4; dy <= 4; dy++) for (let dx = -4; dx <= 4; dx++) {
      const dist = Math.max(Math.abs(dx), Math.abs(dy))
      if (x + dx >= 0 && x + dx < size && y + dy >= 0 && y + dy < size) set(x + dx, y + dy, dist !== 2 && dist !== 4)
    }
  }
  const align: number[] = []
  if (ver > 1) {
    const n = Math.floor(ver / 7) + 2
    const step = Math.floor((ver * 8 + n * 3 + 5) / (n * 4 - 4)) * 2
    for (let pos = size - 7; align.length < n - 1; pos -= step) align.unshift(pos)
    align.unshift(6)
  }
  align.forEach((ax, i) => align.forEach((ay, j) => {
    if ((i === 0 && j === 0) || (i === 0 && j === align.length - 1) || (i === align.length - 1 && j === 0)) return
    for (let dy = -2; dy <= 2; dy++) for (let dx = -2; dx <= 2; dx++) set(ax + dx, ay + dy, Math.max(Math.abs(dx), Math.abs(dy)) !== 1)
  }))
  const format = (mask: number) => {
    const d = (FORMAT[level] << 3) | mask
    let r = d
    for (let i = 0; i < 10; i++) r = (r << 1) ^ ((r >>> 9) * 0x537)
    const b = ((d << 10) | r) ^ 0x5412
    for (let i = 0; i <= 5; i++) set(8, i, bit(b, i))
    set(8, 7, bit(b, 6)); set(8, 8, bit(b, 7)); set(7, 8, bit(b, 8))
    for (let i = 9; i < 15; i++) set(14 - i, 8, bit(b, i))
    for (let i = 0; i < 8; i++) set(size - 1 - i, 8, bit(b, i))
    for (let i = 8; i < 15; i++) set(8, size - 15 + i, bit(b, i))
    set(8, size - 8, true)
  }
  format(0) // reserves the area; drawn again with the chosen mask
  if (ver >= 7) {
    let r = ver
    for (let i = 0; i < 12; i++) r = (r << 1) ^ ((r >>> 11) * 0x1f25)
    const b = (ver << 12) | r
    for (let i = 0; i < 18; i++) {
      const a = size - 11 + (i % 3), c = Math.floor(i / 3)
      set(a, c, bit(b, i)); set(c, a, bit(b, i))
    }
  }

  // The codewords, in two-module columns from the right, up and down.
  let i = 0
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5
    for (let v = 0; v < size; v++) for (let j = 0; j < 2; j++) {
      const x = right - j, y = ((right + 1) & 2) === 0 ? size - 1 - v : v
      if (!fixed[y]![x] && i < words.length * 8) { dark[y]![x] = bit(words[i >>> 3]!, 7 - (i & 7)); i++ }
    }
  }

  const masks = [
    (x: number, y: number) => (x + y) % 2 === 0, (_: number, y: number) => y % 2 === 0, (x: number) => x % 3 === 0, (x: number, y: number) => (x + y) % 3 === 0,
    (x: number, y: number) => (Math.floor(x / 3) + Math.floor(y / 2)) % 2 === 0, (x: number, y: number) => ((x * y) % 2) + ((x * y) % 3) === 0,
    (x: number, y: number) => (((x * y) % 2) + ((x * y) % 3)) % 2 === 0, (x: number, y: number) => (((x + y) % 2) + ((x * y) % 3)) % 2 === 0,
  ]
  const apply = (m: number) => { for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) if (!fixed[y]![x] && masks[m]!(x, y)) dark[y]![x] = !dark[y]![x] }
  let best = 0, least = Infinity
  for (let m = 0; m < 8; m++) {
    apply(m); format(m)
    const p = penalty(dark)
    if (p < least) { least = p; best = m }
    apply(m) // undone
  }
  apply(best); format(best)
  return dark
}

/** How hard a code is to scan: long runs, blocks, look-alikes of the corners, and too much of one colour. */
function penalty(m: boolean[][]) {
  const size = m.length
  let p = 0, darkCount = 0
  const at = (x: number, y: number, rows: boolean) => (rows ? m[y]![x]! : m[x]![y]!)
  const finder = [true, false, true, true, true, false, true]
  for (const rows of [true, false]) {
    for (let y = 0; y < size; y++) {
      let run = 1
      for (let x = 1; x <= size; x++) {
        if (x < size && at(x, y, rows) === at(x - 1, y, rows)) { run++; continue }
        if (run >= 5) p += run - 2
        run = 1
      }
      for (let x = 0; x + 7 <= size; x++) {
        if (!finder.every((v, k) => at(x + k, y, rows) === v)) continue
        const light = (from: number) => [0, 1, 2, 3].every((k) => from + k < 0 || from + k >= size || !at(from + k, y, rows))
        if (light(x - 4) || light(x + 7)) p += 40
      }
    }
  }
  for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) {
    if (m[y]![x]) darkCount++
    if (x + 1 < size && y + 1 < size) {
      const c = m[y]![x]
      if (c === m[y]![x + 1] && c === m[y + 1]![x] && c === m[y + 1]![x + 1]) p += 3
    }
  }
  const total = size * size
  return p + (Math.ceil(Math.abs(darkCount * 20 - total * 10) / total) - 1) * 10
}

/** An SVG path of the dark modules, with the quiet zone of 4 around them. */
export function qrPath(m: boolean[][]) {
  let d = ''
  m.forEach((row, y) => row.forEach((on, x) => { if (on) d += `M${x + 4} ${y + 4}h1v1h-1z` }))
  return d
}
