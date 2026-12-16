<script lang="ts">
  // Download and upload of one connection during the last five minutes.
  import uPlot from 'uplot'
  import 'uplot/dist/uPlot.min.css'
  import { app } from '../lib/app.svelte.ts'
  import { bits } from '../lib/format.ts'
  import { theme } from '../lib/theme.svelte.ts'
  import { t } from '../texts.ts'
  let { name, label = name }: { name: string; label?: string } = $props()

  const SPAN = 300
  const now = $derived(app.now[name] ?? { rx_bps: 0, tx_bps: 0 })
  let tip = $state<{ left: number; ago: number; rx: number; tx: number } | null>(null)
  let table = $state(false)

  function data(): uPlot.AlignedData {
    const s = app.samples
    return [s.map((x) => x.at / 1000), s.map((x) => x.traffic[name]?.rx_bps ?? null), s.map((x) => x.traffic[name]?.tx_bps ?? null)]
  }
  const rows = $derived.by(() => {
    void app.now
    return table ? app.samples.filter((_, i, a) => (a.length - 1 - i) % 10 === 0).reverse().slice(0, 30) : []
  })

  function chart(box: HTMLElement) {
    const style = getComputedStyle(document.documentElement)
    void theme.dark // drawn again when the colours change
    const color = (n: string) => style.getPropertyValue(n).trim()
    const axis = { stroke: color('--soft'), font: '12px system-ui, sans-serif', grid: { stroke: color('--grid'), width: 1 }, ticks: { show: false } }
    const plot = new uPlot({
      width: box.clientWidth || 300, height: 150, legend: { show: false }, padding: [8, 16, 0, 0],
      cursor: { y: false, drag: { x: false, y: false }, points: { size: 8 } },
      scales: { x: { time: false, range: () => { const end = Date.now() / 1000; return [end - SPAN, end] } }, y: { range: (_, __, max) => [0, Math.max(1e6, (max || 0) * 1.1)] } },
      axes: [
        { ...axis, size: 24, splits: (_, __, min, max) => { const out = []; for (let x = max; x >= min - 1; x -= 60) out.unshift(x); return out }, values: (_, v) => v.map((x, i) => (i === v.length - 1 ? t.dashboard.now : `−${Math.round((v.at(-1)! - x) / 60)} min`)) },
        { ...axis, size: 76, space: 32, values: (_, v) => v.map((x) => (x ? bits(x) : '0')) },
      ],
      series: [{}, { stroke: color('--download'), width: 2, points: { show: false } }, { stroke: color('--upload'), width: 2, points: { show: false } }],
      hooks: { setCursor: [(u) => {
        const i = u.cursor.idx
        const at = i == null ? null : u.data[0][i]
        tip = i == null || at == null || (u.cursor.left ?? -1) < 0 ? null : { left: u.valToPos(at, 'x') + u.bbox.left / devicePixelRatio, ago: Math.round(Date.now() / 1000 - at), rx: u.data[1]![i] ?? 0, tx: u.data[2]![i] ?? 0 }
      }] },
    }, data(), box)
    const size = new ResizeObserver(() => plot.setSize({ width: box.clientWidth, height: 150 }))
    size.observe(box)
    $effect(() => { void app.now; plot.setData(data()) })
    return () => { size.disconnect(); plot.destroy() }
  }
</script>
<figure>
  <figcaption class="row">
    <span class="key"><span class="mark" style="background: var(--download)"></span><span class="soft">{t.dashboard.download}</span> <strong class="numbers">{bits(now.rx_bps)}</strong></span>
    <span class="key"><span class="mark" style="background: var(--upload)"></span><span class="soft">{t.dashboard.upload}</span> <strong class="numbers">{bits(now.tx_bps)}</strong></span>
    <button type="button" class="button plain table-button small" aria-pressed={table} onclick={() => (table = !table)} aria-label={t.dashboard.table} title={t.dashboard.table}>{t.dashboard.tableShort}</button>
  </figcaption>
  {#if table}
    <div class="scroll"><table class="table numbers">
      <thead><tr><th>{t.dashboard.time}</th><th>{t.dashboard.download}</th><th>{t.dashboard.upload}</th></tr></thead>
      <tbody>{#each rows as r (r.at)}<tr><td>{t.dashboard.seconds(Math.round((Date.now() - r.at) / 1000))}</td><td data-label={t.dashboard.download}>{bits(r.traffic[name]?.rx_bps ?? 0)}</td><td data-label={t.dashboard.upload}>{bits(r.traffic[name]?.tx_bps ?? 0)}</td></tr>{/each}</tbody>
    </table></div>
  {:else}
    <div class="plot" role="img" aria-label={t.dashboard.chart(label)}>
      <div {@attach chart}></div>
      {#if tip}<div class="tip numbers" class:flip={tip.left > 220} style="left: {tip.left}px">
        <div class="soft">{t.dashboard.seconds(tip.ago)}</div>
        <div><span class="mark" style="background: var(--download)"></span> {bits(tip.rx)}</div>
        <div><span class="mark" style="background: var(--upload)"></span> {bits(tip.tx)}</div>
      </div>{/if}
    </div>
  {/if}
</figure>
<style>
  figcaption { gap: 18px; margin-bottom: 8px; }
  .key { display: inline-flex; align-items: center; gap: 6px; }
  .mark { display: inline-block; width: 12px; height: 3px; border-radius: 2px; vertical-align: middle; }
  .table-button { margin-left: auto; min-height: 28px; padding: 2px 8px; color: var(--soft); font-weight: 400; }
  .plot { position: relative; min-height: 150px; }
  .scroll { height: 150px; overflow: auto; }
  .tip { position: absolute; top: 4px; transform: translateX(10px); pointer-events: none; padding: 6px 10px; border: 1px solid var(--line); border-radius: 6px; background: var(--raised); box-shadow: var(--shadow); font-size: 12px; white-space: nowrap; z-index: 2; }
  .flip { transform: translateX(calc(-100% - 10px)); }
</style>
