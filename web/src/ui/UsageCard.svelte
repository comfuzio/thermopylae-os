<script lang="ts">
  // Which devices exchanged the most with the internet.
  import { app } from '../lib/app.svelte.ts'
  import { keeps, spans, user } from '../lib/dashboard.ts'
  import { bytes } from '../lib/format.ts'
  import { moment } from '../lib/ping.ts'
  import { Poll } from '../lib/poll.svelte.ts'
  import type { Usage } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Copy from './Copy.svelte'
  import Spans from './Spans.svelte'
  const options = $derived(spans([1, 24], keeps(app.base ?? {})))
  let hours = $state(24)
  $effect(() => { if (!options.includes(hours)) hours = 24 })
  const data = new Poll<Usage>(() => `/api/usage?hours=${hours}`)
  $effect(() => data.watch(10))
  const u = $derived(data.value)
  const list = $derived((u?.devices ?? []).slice(0, 6).map((d) => ({ ...d, ...user(d, app.clients, app.base ?? {}) })))
  const rest = $derived((u?.devices ?? []).slice(6).reduce((a, d) => a + d.down + d.up, (u?.others.down ?? 0) + (u?.others.up ?? 0)))
  const most = $derived(Math.max(1, ...list.map((d) => d.down + d.up)))
  // Counting began later than the span asks for, so the router started since.
  const short = $derived(!!u && Date.now() - Date.parse(u.since) < (hours - (hours > 24 ? 24 : 0.25)) * 3600_000)
  const since = $derived(u ? hours > 24 ? moment(Date.parse(u.since) / 1000) : new Date(u.since).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : '')
</script>
<section class="card pad stack" aria-label={t.dashboard.usage}>
  <div class="spread"><h2>{t.dashboard.usage}</h2><Spans {options} bind:value={hours} label={t.dashboard.span} /></div>
  {#if !u}<p class="soft" role="status">{data.failed ? t.dashboard.noAnswer : t.loading}</p>
  {:else}
    {#if !u.counting}<div role="status"><p class="warn">{t.dashboard.notCounting}</p><p class="soft small">{t.dashboard.notCountingHint}</p></div>
    {:else if !list.length}<p class="soft">{t.dashboard.noUsage}</p>{/if}
  {/if}
  {#if u && list.length}
    <p class="row small soft"><span class="key"><span class="mark" style="background: var(--download)"></span>{t.dashboard.download}</span><span class="key"><span class="mark" style="background: var(--upload)"></span>{t.dashboard.upload}</span></p>
    <ol>
      {#each list as d (d.mac || d.address)}
        <li>
          <div class="spread"><span class="who"><strong>{d.name || t.devices.unknown}</strong> {#if d.address}<span class="soft small"><Copy text={d.address} /></span>{/if}</span><span class="numbers small">{t.wg.traffic(bytes(d.down), bytes(d.up))}</span></div>
          <div class="track" title={t.wg.traffic(bytes(d.down), bytes(d.up))}><span style="width: {(d.down / most) * 100}%; background: var(--download)"></span><span style="width: {(d.up / most) * 100}%; background: var(--upload)"></span></div>
        </li>
      {/each}
    </ol>
    {#if rest}<p class="soft small">{t.dashboard.rest(bytes(rest))}</p>{/if}
  {/if}
  {#if u && (u.counting || list.length)}<p class="soft small">{t.dashboard.usageHint}{#if short}{' '}{t.dashboard.since(since)}{/if}</p>{/if}
</section>
<style>
  .pad { padding: 16px 18px; min-width: 0; } ol { list-style: none; margin: 0; padding: 0; display: grid; gap: 12px; }
  .who { display: inline-flex; flex-wrap: wrap; gap: 2px 10px; align-items: baseline; min-width: 0; overflow-wrap: anywhere; }
  .key { display: inline-flex; align-items: center; gap: 6px; } .mark { width: 10px; height: 10px; border-radius: 3px; }
  .track { display: flex; gap: 2px; height: 8px; margin-top: 5px; } .track span { border-radius: 4px; min-width: 2px; }
</style>
