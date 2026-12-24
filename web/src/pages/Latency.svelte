<script lang="ts">
  import { onMount } from 'svelte'
  import { get, message } from '../lib/api.ts'
  import { byPath, colors, ms, percent, ranges, summary, type History, type Metric, type Range } from '../lib/ping.ts'
  import { t } from '../texts.ts'
  import Page from '../ui/Page.svelte'
  import PingChart from '../ui/PingChart.svelte'
  let range = $state<Range>('1h')
  let history = $state.raw<History | null>(null), error = $state('')
  async function load() {
    const want = range
    try {
      const h = await get<History>(`/api/ping?range=${want}`, 30)
      if (want === range) { history = h; error = '' }
    } catch (e) { if (want === range) error = message(e) }
  }
  $effect(() => { void range; history = null; void load() })
  onMount(() => {
    // An hour moves on quickly; longer ranges hardly change.
    const every = setInterval(() => { if (!document.hidden && (range === '1h' || Date.now() % 300_000 < 30_000)) void load() }, 30_000)
    return () => clearInterval(every)
  })
  const paths = $derived(byPath(history))
  const metrics: [Metric, string][] = [['ms', t.ping.latency], ['jitter', t.ping.jitter], ['loss', t.ping.loss]]
</script>
<Page title={t.ping.title} intro={t.ping.intro}>
  {#snippet action()}
    <div class="row">
      <div class="choice" role="radiogroup" aria-label={t.ping.range}>
        {#each ranges as r (r)}<button type="button" role="radio" aria-checked={range === r} class="button" class:on={range === r} onclick={() => (range = r)}>{t.ping.ranges[r]}</button>{/each}
      </div>
      <a class="button" href="/api/ping.csv?range={range}" download>{t.ping.csv}</a>
    </div>
  {/snippet}
  <p class="soft small">{t.ping.targets}</p>
  {#if error}<p class="card empty">{error}</p>
  {:else if !history}<p class="card empty" role="status">{t.loading}</p>
  {:else if !paths.length}<p class="card empty">{t.ping.none}</p>
  {:else}
    {#each paths as g (g.path)}
      <section class="card pad" aria-label={g.path} data-path={g.path}>
        <div class="spread head">
          <h2>{g.path} <span class="tag">{g.kind === 'vpn' ? t.nav.vpn : t.nav.internet}</span></h2>
          <ul class="keys row">
            {#each g.series as s, i (s.target)}{@const n = summary(s.points, history.from)}
              <li><span class="mark" style="background: {colors[i % colors.length]}"></span><span class="mono small">{s.target === 'gateway' ? t.ping.gateway : s.target}</span>
                <span class="soft small numbers">{ms(n.ms)} · {ms(n.jitter)} · {percent(n.loss)}</span></li>
            {/each}
          </ul>
        </div>
        <div class="charts">
          {#each metrics as [m, name] (m)}
            <figure><figcaption class="soft small">{name}</figcaption>
              <PingChart series={g.series} metric={m} {range} step={history.step} from={history.from} to={history.to} {colors} label={t.ping.chart(name, g.path)} height={m === 'ms' ? 160 : 110} />
            </figure>
          {/each}
        </div>
      </section>
    {/each}
  {/if}
</Page>
<style>
  .pad { padding: 16px 18px; min-width: 0; }
  .head { margin-bottom: 10px; align-items: flex-start; }
  .keys { list-style: none; gap: 6px 18px; }
  .keys li { display: inline-flex; align-items: center; gap: 6px; }
  .mark { display: inline-block; width: 12px; height: 3px; border-radius: 2px; }
  .charts { display: grid; gap: 10px; }
  figcaption { margin-bottom: 2px; }
  .choice { display: inline-flex; }
  .choice .button { border-radius: 0; margin-left: -1px; min-height: 32px; padding: 4px 12px; font-weight: 400; }
  .choice .button:first-child { border-radius: 6px 0 0 6px; margin-left: 0; }
  .choice .button:last-child { border-radius: 0 6px 6px 0; }
  .choice .button.on { background: var(--accent-soft); color: var(--accent); border-color: var(--accent); position: relative; z-index: 1; font-weight: 500; }
</style>
