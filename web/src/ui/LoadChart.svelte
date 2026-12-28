<script lang="ts">
  // One measure of the router over the last hours: its value now, and a line.
  import { path } from '../lib/dashboard.ts'
  import { moment, timeLabel, timeTicks } from '../lib/ping.ts'
  import { t } from '../texts.ts'
  let { title, now, more = '', high = false, unit, points, from, to, step }: {
    title: string; now: string; more?: string; high?: boolean; unit: string
    points: { t: number; v: number | null }[]; from: number; to: number; step: number
  } = $props()
  let width = $state(0), hover = $state<number | null>(null)
  const days = $derived(to - from > 2 * 86400)
  const height = 96, left = 40, bottom = 18, up = 6
  const plotW = $derived(Math.max(10, width - left - 8)), plotH = height - bottom - up
  const x = (at: number) => left + ((at - from) / (to - from)) * plotW
  const y = (v: number) => up + plotH - (Math.min(100, Math.max(0, v)) / 100) * plotH
  const known = $derived(points.flatMap((p) => (p.v === null ? [] : [p.v])))
  const say = (v: number) => `${Math.round(v)} ${unit}`
  const label = $derived(known.length ? `${title}: ${t.dashboard.between(say(Math.min(...known)), say(Math.max(...known)))}` : title)
  const tip = $derived.by(() => {
    if (hover === null || !points.length) return null
    const at = from + ((hover - left) / plotW) * (to - from)
    const p = points.reduce((a, b) => (Math.abs(b.t - at) < Math.abs(a.t - at) ? b : a))
    return Math.abs(p.t - at) > step * 2 || p.v === null ? null : { left: x(p.t), top: y(p.v), when: days ? moment(p.t) : timeLabel(p.t, '1d'), v: say(p.v) }
  })
  function move(e: PointerEvent) {
    const px = e.clientX - (e.currentTarget as SVGElement).getBoundingClientRect().left
    hover = px < left || px > left + plotW ? null : px
  }
</script>
<figure>
  <figcaption><span class="soft">{title}</span><span class="value numbers"><strong>{now}</strong>{#if more}{' '}<span class="soft small">{more}</span>{/if}{#if high}{' '}<span class="tag warn">{t.dashboard.high}</span>{/if}</span></figcaption>
  <div class="chart" bind:clientWidth={width}>
    {#if width}
      <svg {width} {height} role="img" aria-label={label} onpointermove={move} onpointerdown={move} onpointerleave={() => (hover = null)}>
        {#each [0, 50, 100] as v (v)}<line class="grid" x1={left} x2={left + plotW} y1={y(v)} y2={y(v)} /><text class="axis" x={left - 6} y={y(v) + 4} text-anchor="end">{v} {unit}</text>{/each}
        {#each timeTicks(from, to).filter((_, i, a) => width > 420 || a.length < 5 || i % 2 === 0) as tt (tt)}<text class="axis" x={x(tt)} y={height - 3} text-anchor={x(tt) > width - 26 ? 'end' : x(tt) < left + 16 ? 'start' : 'middle'}>{timeLabel(tt, days ? '7d' : '1d')}</text>{/each}
        <path d={path(points, x, y)} />
        {#if tip}<line class="cursor" x1={tip.left} x2={tip.left} y1={up} y2={up + plotH} /><circle cx={tip.left} cy={tip.top} r="4" />{/if}
      </svg>
      {#if tip}<div class="tip numbers" class:flip={tip.left > width / 2} style="left: {tip.left}px"><span class="soft">{tip.when}</span> <strong>{tip.v}</strong></div>{/if}
    {/if}
  </div>
</figure>
<style>
  figure { margin: 0; min-width: 0; } figcaption { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: baseline; gap: 2px 10px; margin-bottom: 4px; }
  .value strong { font-size: 1.35em; }
  .chart { position: relative; min-height: 96px; } svg { display: block; touch-action: pan-y; }
  path { fill: none; stroke: var(--download); stroke-width: 2; stroke-linejoin: round; stroke-linecap: round; }
  circle { fill: var(--download); stroke: var(--card); stroke-width: 2; }
  .grid { stroke: var(--grid); stroke-width: 1; } .cursor { stroke: var(--line-strong); stroke-width: 1; }
  .axis { fill: var(--soft); font-size: 11px; font-variant-numeric: tabular-nums; }
  .tip { position: absolute; top: 0; transform: translateX(10px); pointer-events: none; padding: 4px 9px; border: 1px solid var(--line); border-radius: 6px; background: var(--raised); box-shadow: var(--shadow); font-size: 12px; white-space: nowrap; z-index: 2; }
  .flip { transform: translateX(calc(-100% - 10px)); }
</style>
