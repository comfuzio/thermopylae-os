<script lang="ts">
  // One measure of the pings of one path over a range, in plain SVG: a line per
  // target, with gaps where nothing was pinged.
  import { at, line, scale, timeLabel, timeTicks, value, type Metric, type Range, type Series } from '../lib/ping.ts'
  import { t } from '../texts.ts'
  let { series, metric, range, step, from, to, colors, label, height = 140 }: {
    series: Series[]; metric: Metric; range: Range; step: number; from: number; to: number; colors: string[]; label: string; height?: number
  } = $props()

  let width = $state(0)
  let hover = $state<number | null>(null) // time under the pointer
  const left = 44, bottom = 20, topPad = 6
  const plotW = $derived(Math.max(10, width - left - 8))
  const plotH = $derived(height - bottom - topPad)
  const top = $derived.by(() => {
    let m = metric === 'loss' ? 10 : 1
    for (const s of series) for (const p of s.points) { const v = value(p, metric); if (v !== null && v > m) m = v }
    return scale(metric === 'loss' ? Math.min(100, m) : m * 1.1)
  })
  const x = (time: number) => left + ((time - from) / (to - from)) * plotW
  const y = (v: number) => topPad + plotH - (Math.min(v, top.top) / top.top) * plotH
  const unit = (v: number) => (metric === 'loss' ? `${v} %` : `${v} ms`)
  const show = (v: number | null) => (v === null ? '–' : metric === 'loss' ? `${v < 1 && v > 0 ? v.toFixed(1) : Math.round(v)} %` : `${v < 10 ? v.toFixed(1) : Math.round(v)} ms`)

  function move(e: PointerEvent) {
    const r = (e.currentTarget as SVGElement).getBoundingClientRect()
    const px = e.clientX - r.left
    hover = px < left || px > left + plotW ? null : from + ((px - left) / plotW) * (to - from)
  }
  const tip = $derived.by(() => {
    const h = hover
    if (h === null) return null
    const rows = series.map((s, i) => { const p = at(s.points, h, step); return { name: s.target, color: colors[i % colors.length]!, v: p ? value(p, metric) : null } })
    const start = Math.floor(h / step) * step
    return { left: x(start + step / 2), when: new Date(start * 1000).toLocaleString(), rows }
  })
</script>
<div class="chart" bind:clientWidth={width}>
  {#if width}
    <svg {width} {height} role="img" aria-label={label} onpointermove={move} onpointerleave={() => (hover = null)}>
      {#each top.ticks as v (v)}
        <line class="grid" x1={left} x2={left + plotW} y1={y(v)} y2={y(v)} />
        <text class="axis" x={left - 6} y={y(v) + 4} text-anchor="end">{unit(v)}</text>
      {/each}
      {#each timeTicks(from, to) as tt (tt)}{@const px = x(tt)}
        <text class="axis" x={px} y={height - 4} text-anchor={px > width - 30 ? 'end' : 'middle'}>{timeLabel(tt, range)}</text>
      {/each}
      {#each series as s, i (s.target)}
        <path d={line(s.points, metric, step, x, y)} stroke={colors[i % colors.length]} data-target={s.target} />
      {/each}
      {#if tip}<line class="cursor" x1={tip.left} x2={tip.left} y1={topPad} y2={topPad + plotH} />{/if}
    </svg>
    {#if tip}
      <div class="tip numbers" class:flip={tip.left > width / 2} style="left: {tip.left}px">
        <div class="soft">{tip.when}</div>
        {#each tip.rows as r (r.name)}<div><span class="mark" style="background: {r.color}"></span> {r.name === 'gateway' ? t.ping.gateway : r.name}: <strong>{show(r.v)}</strong></div>{/each}
      </div>
    {/if}
  {/if}
</div>
<style>
  .chart { position: relative; min-height: 40px; }
  svg { display: block; touch-action: pan-y; }
  path { fill: none; stroke-width: 1.6; stroke-linejoin: round; stroke-linecap: round; }
  .grid { stroke: var(--grid); stroke-width: 1; }
  .cursor { stroke: var(--line-strong); stroke-width: 1; }
  .axis { fill: var(--soft); font-size: 11px; font-variant-numeric: tabular-nums; }
  .tip { position: absolute; top: 0; transform: translateX(10px); pointer-events: none; padding: 6px 10px; border: 1px solid var(--line); border-radius: 6px; background: var(--raised); box-shadow: var(--shadow); font-size: 12px; white-space: nowrap; z-index: 2; }
  .flip { transform: translateX(calc(-100% - 10px)); }
  .mark { display: inline-block; width: 12px; height: 3px; border-radius: 2px; vertical-align: middle; }
</style>
