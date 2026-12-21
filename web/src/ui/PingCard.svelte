<script lang="ts">
  // Latency, jitter and loss of each connection during the last minutes.
  import { onMount } from 'svelte'
  import { get } from '../lib/api.ts'
  import { byPath, line, main, ms, percent, summary, type History } from '../lib/ping.ts'
  import { t } from '../texts.ts'
  let history = $state.raw<History | null>(null)
  const load = () => get<History>('/api/ping?range=1h', 20).then((h) => { history = h }).catch(() => {})
  onMount(() => {
    void load()
    const every = setInterval(() => { if (!document.hidden) void load() }, 30_000)
    return () => clearInterval(every)
  })
  const paths = $derived(byPath(history).map((g) => {
    const s = main(g.series)!
    return { ...g, target: s.target, points: s.points, now: summary(s.points, (history?.to ?? 0) - 300) }
  }))
  const W = 120, H = 28
  function spark(points: History['series'][number]['points']) {
    if (!history) return ''
    const top = Math.max(1, ...points.map((p) => p.ms ?? 0))
    return line(points, 'ms', history.step, (x) => ((x - history!.from) / (history!.to - history!.from)) * W, (v) => H - 2 - (v / top) * (H - 4))
  }
</script>
<section class="card pad" aria-labelledby="ping-title">
  <div class="spread title"><h2 id="ping-title">{t.ping.card} <span class="soft small">{t.ping.last}</span></h2><a href="/latency">{t.ping.all}</a></div>
  {#if !history}<p class="soft" role="status">{t.loading}</p>
  {:else if !paths.length}<p class="soft">{t.ping.none}</p>
  {:else}
    <table class="table numbers">
      <thead><tr><th>{t.ping.path}</th><th>{t.ping.latency}</th><th>{t.ping.jitter}</th><th>{t.ping.loss}</th><th></th></tr></thead>
      <tbody>
        {#each paths as p (p.path)}
          <tr data-path={p.path}>
            <td><strong>{p.path}</strong> <span class="soft small mono">{p.target}</span></td>
            <td data-label={t.ping.latency}>{ms(p.now.ms)}</td>
            <td data-label={t.ping.jitter}>{ms(p.now.jitter)}</td>
            <td data-label={t.ping.loss} class:bad={(p.now.loss ?? 0) >= 5} class:warn={(p.now.loss ?? 0) > 0 && (p.now.loss ?? 0) < 5}>{percent(p.now.loss)}</td>
            <td class="spark"><svg width={W} height={H} role="img" aria-label={t.ping.spark(p.path)}><path d={spark(p.points)} /></svg></td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
</section>
<style>
  .pad { padding: 16px 18px; min-width: 0; }
  .title { margin-bottom: 8px; }
  .table td, .table th { padding-left: 0; }
  .spark { width: 130px; }
  .spark path { fill: none; stroke: var(--download); stroke-width: 1.5; }
  @media (max-width: 640px) { .spark { display: none !important; } }
</style>
