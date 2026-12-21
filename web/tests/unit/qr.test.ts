import jsQR from 'jsqr'
import { describe, expect, it } from 'vitest'
import { qr, qrPath, type Level } from '../../src/lib/qr.ts'

/** Draws the code as an image, 4 pixels a module with the quiet zone, and reads it back. */
function scan(m: boolean[][]) {
  const px = 4, side = (m.length + 8) * px
  const img = new Uint8ClampedArray(side * side * 4).fill(255)
  m.forEach((row, y) => row.forEach((on, x) => {
    if (!on) return
    for (let dy = 0; dy < px; dy++) for (let dx = 0; dx < px; dx++) {
      const i = (((y + 4) * px + dy) * side + (x + 4) * px + dx) * 4
      img[i] = img[i + 1] = img[i + 2] = 0
    }
  }))
  return jsQR(img, side, side, { inversionAttempts: 'dontInvert' })?.data
}

const file = `# phone, to reach thermopylae from anywhere. Made by thermopylae-os.
[Interface]
PrivateKey = YNXtAzepDqRv9H52osJVDQnznT5AM11eCC3ESpwSt04=
Address = 10.255.0.2/32, fd3c:9e4b:1a07::2/128
DNS = 10.255.0.1

[Peer]
PublicKey = Z1XXLsKYkYxuiYjJIkRvtIKFepCYHTgON+GwPq7SOV4=
PresharedKey = Z1XXLsKYkYxuiYjJIkRvtIKFepCYHTgON+GwPq7SOV4=
AllowedIPs = 0.0.0.0/0, ::/0
Endpoint = home.example.eu:51820
PersistentKeepalive = 25
`

describe('qr', () => {
  it('makes codes a reader understands, small and large', () => {
    for (const level of ['L', 'M'] as Level[]) {
      for (const n of [1, 17, 30, 77, 120, 200, 271, 320, 500, 900, 1500]) {
        const text = Array.from({ length: n }, (_, i) => String.fromCharCode(33 + ((i * 7) % 90))).join('')
        const m = qr(text, level)!
        expect(scan(m), `${level} ${n}`).toBe(text)
      }
    }
  })
  it('carries a WireGuard file', () => {
    const m = qr(file)!
    expect(m.length).toBeLessThanOrEqual(4 * 15 + 17) // version 15 at most: a phone reads it from a screen
    expect(scan(m)).toBe(file)
    expect(qrPath(m)).toMatch(/^M\d+ \d+h1v1h-1z/)
  })
  it('refuses what does not fit', () => {
    expect(qr('x'.repeat(3000))).toBeNull()
  })
})
