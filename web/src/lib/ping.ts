// Latency, jitter and loss from the health check's pings, and the arithmetic to
// draw them. SPDX-License-Identifier: AGPL-3.0-or-later

export const ranges = ['1h', '1d', '7d', '30d', '1y'] as const
export type Range = (typeof ranges)[number]

/** One step of a range; times in ms. ms, jitter and max are missing when every ping was lost. */
export interface Point { t: number; sent: number; lost: number; ms?: number; jitter?: number; max?: number }
export interface Series { path: string; target: string; kind: 'wan' | 'vpn'; points: Point[] }
export interface History { range: Range; step: number; from: number; to: number; series: Series[] }

export type Metric = 'ms' | 'jitter' | 'loss'

/** The value of a point for a metric: loss in percent, or null if there is none. */
export function value(p: Point, m: Metric): number | null {
  if (m === 'loss') return p.sent ? (p.lost * 100) / p.sent : null
  return p[m] ?? null
}

/** Averages over the points since a time (Unix seconds): what the dashboard shows. */
export function summary(points: Point[], since: number): { ms: number | null; jitter: number | null; loss: number | null } {
  let sent = 0, lost = 0, answered = 0, ms = 0, jitter = 0, withJitter = 0
  for (const p of points) {
    if (p.t < since) continue
    sent += p.sent; lost += p.lost
    const got = p.sent - p.lost
    if (got > 0 && p.ms !== undefined) { ms += p.ms * got; answered += got }
    if (got > 0 && p.jitter !== undefined) { jitter += p.jitter * got; withJitter += got }
  }
  return { ms: answered ? ms / answered : null, jitter: withJitter ? jitter / withJitter : null, loss: sent ? (lost * 100) / sent : null }
}

/** Series grouped by path, in the order the router sends them. */
export function byPath(h: History | null): { path: string; kind: 'wan' | 'vpn'; series: Series[] }[] {
  const out: { path: string; kind: 'wan' | 'vpn'; series: Series[] }[] = []
  for (const s of h?.series ?? []) {
    const g = out.find((x) => x.path === s.path)
    if (g) g.series.push(s)
    else out.push({ path: s.path, kind: s.kind, series: [s] })
  }
  return out
}

/** The target that stands for a path: the first one pinged on the internet, not the gateway. */
export const main = (series: Series[]) => series.find((s) => s.target !== 'gateway') ?? series[0]

/** A round top for the y axis, and the ticks up to it. */
export function scale(top: number): { top: number; ticks: number[] } {
  if (!(top > 0)) top = 1
  const raw = top / 4
  const mag = 10 ** Math.floor(Math.log10(raw))
  const step = [1, 2, 2.5, 5, 10].map((f) => f * mag).find((s) => s >= raw)!
  const n = Math.ceil(top / step - 1e-9)
  return { top: n * step, ticks: Array.from({ length: n + 1 }, (_, i) => +(i * step).toPrecision(6)) }
}

/**
 * An SVG path through the points of one metric, broken where a step has no
 * value or the router did not ping (the path was down, or the router off).
 */
export function line(points: Point[], m: Metric, step: number, x: (t: number) => number, y: (v: number) => number): string {
  let d = '', last = -Infinity
  for (const p of points) {
    const v = value(p, m)
    if (v === null) { last = -Infinity; continue }
    d += `${p.t - last > step * 1.5 ? 'M' : 'L'}${x(p.t + step / 2).toFixed(1)},${y(v).toFixed(1)}`
    last = p.t
  }
  return d
}

/** The point whose step contains this time, if any. */
export function at(points: Point[], t: number, step: number): Point | undefined {
  let lo = 0, hi = points.length - 1
  while (lo <= hi) {
    const mid = (lo + hi) >> 1, p = points[mid]!
    if (t < p.t) hi = mid - 1
    else if (t >= p.t + step) lo = mid + 1
    else return p
  }
  return undefined
}

/** Labels for the time axis: about five, on round times. */
export function timeTicks(from: number, to: number): number[] {
  const span = to - from
  const steps = [600, 900, 1800, 3600, 3 * 3600, 6 * 3600, 12 * 3600, 86400, 2 * 86400, 7 * 86400, 14 * 86400, 30 * 86400, 61 * 86400]
  const step = steps.find((s) => span / s <= 6) ?? 91 * 86400
  const zone = new Date(from * 1000).getTimezoneOffset() * 60 // round on local time
  const out: number[] = []
  for (let t = Math.ceil((from - zone) / step) * step + zone; t <= to; t += step) out.push(t)
  return out
}

/** A time on some day, short. */
export const moment = (t: number) => new Date(t * 1000).toLocaleString(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })

export function timeLabel(t: number, range: Range): string {
  const d = new Date(t * 1000)
  if (range === '1h' || range === '1d') return d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
  return d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' })
}

export const ms = (v: number | null | undefined) => (v == null ? '–' : `${v < 10 ? v.toFixed(1) : Math.round(v)} ms`)
export const percent = (v: number | null | undefined) => (v == null ? '–' : `${v > 0 && v < 1 ? v.toFixed(1) : Math.round(v)} %`)

/** Colours of the targets of one path, in the order the router sends them. */
export const colors = ['var(--download)', 'var(--upload)', 'var(--ping3)', 'var(--ping4)']
