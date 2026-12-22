// SPDX-License-Identifier: AGPL-3.0-or-later
import { describe, expect, it } from 'vitest'
import { at, byPath, line, main, ms, percent, scale, summary, timeTicks, value, type History, type Point } from '../../src/lib/ping.ts'

const pts: Point[] = [
  { t: 0, sent: 3, lost: 0, ms: 10, jitter: 1, max: 12 },
  { t: 6, sent: 3, lost: 1, ms: 20, jitter: 4, max: 30 },
  { t: 12, sent: 3, lost: 3 },
  // a gap: nothing was pinged from 18 to 30
  { t: 30, sent: 3, lost: 0, ms: 30, jitter: 2, max: 31 },
]

describe('ping history', () => {
  it('reads a metric', () => {
    expect(pts.map((p) => value(p, 'ms'))).toEqual([10, 20, null, 30])
    expect(value(pts[1]!, 'loss')).toBeCloseTo(33.33, 1)
    expect(value({ t: 0, sent: 0, lost: 0 }, 'loss')).toBeNull()
  })
  it('sums up, weighted by answers', () => {
    const s = summary(pts, 0)
    expect(s.ms).toBeCloseTo((10 * 3 + 20 * 2 + 30 * 3) / 8)
    expect(s.loss).toBeCloseTo((4 * 100) / 12)
    expect(summary(pts, 30)).toEqual({ ms: 30, jitter: 2, loss: 0 })
    expect(summary([], 0)).toEqual({ ms: null, jitter: null, loss: null })
  })
  it('breaks the line where nothing came back or nothing was sent', () => {
    expect(line(pts, 'ms', 6, (t) => t, (v) => v)).toBe('M3.0,10.0L9.0,20.0M33.0,30.0')
    expect(line(pts, 'loss', 6, (t) => t, (v) => v)).toBe('M3.0,0.0L9.0,33.3L15.0,100.0M33.0,0.0')
  })
  it('finds the point under the pointer', () => {
    expect(at(pts, 7, 6)?.t).toBe(6)
    expect(at(pts, 20, 6)).toBeUndefined()
    expect(at(pts, 35.9, 6)?.t).toBe(30)
  })
  it('rounds the axis', () => {
    expect(scale(13.2)).toEqual({ top: 15, ticks: [0, 5, 10, 15] })
    expect(scale(100)).toEqual({ top: 100, ticks: [0, 25, 50, 75, 100] })
    expect(scale(0).top).toBe(1)
    expect(scale(0.37).ticks.at(-1)).toBeGreaterThanOrEqual(0.37)
  })
  it('labels time on round steps', () => {
    const from = 1798538400, ticks = timeTicks(from, from + 3600)
    expect(ticks.length).toBeGreaterThanOrEqual(4)
    expect(ticks.length).toBeLessThanOrEqual(7)
    expect(new Set(ticks.map((t, i) => (i ? t - ticks[i - 1]! : 0)).slice(1)).size).toBe(1)
    expect(timeTicks(from, from + 365 * 86400).length).toBeLessThanOrEqual(7)
  })
  it('groups by path and picks the target that stands for it', () => {
    const h: History = { range: '1h', step: 6, from: 0, to: 3600, series: [
      { path: 'wan1', target: 'gateway', kind: 'wan', points: [] }, { path: 'wan1', target: '9.9.9.9', kind: 'wan', points: [] },
      { path: 'vpn0', target: '9.9.9.9', kind: 'vpn', points: [] }] }
    const g = byPath(h)
    expect(g.map((x) => [x.path, x.kind, x.series.length])).toEqual([['wan1', 'wan', 2], ['vpn0', 'vpn', 1]])
    expect(main(g[0]!.series)?.target).toBe('9.9.9.9')
    expect(byPath(null)).toEqual([])
  })
  it('formats', () => {
    expect([ms(null), ms(4.26), ms(12.6), percent(0), percent(0.25), percent(33.4)]).toEqual(['–', '4.3 ms', '13 ms', '0 %', '0.3 %', '33 %'])
  })
})
