<script lang="ts">
  // How busy the router is, now and during the last hours.
  import { app } from '../lib/app.svelte.ts'
  import { keeps, lastHours, spans } from '../lib/dashboard.ts'
  import { bytes } from '../lib/format.ts'
  import { moment, timeLabel } from '../lib/ping.ts'
  import { Poll } from '../lib/poll.svelte.ts'
  import type { Load } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import LoadChart from './LoadChart.svelte'
  import Spans from './Spans.svelte'
  const data = new Poll<Load>(() => `/api/load?hours=${Math.max(24, hours)}`)
  $effect(() => data.watch(hours > 24 ? 60 : 10))
  const options = $derived(spans([1, 6, 24], keeps(app.base ?? {})))
  let hours = $state(6), table = $state(false)
  $effect(() => { if (!options.includes(hours)) hours = 24 })
  const h = $derived(data.value), n = $derived(h?.now)
  const to = $derived(h?.to ?? 0), from = $derived(to - hours * 3600)
  const memory = $derived(n ? (n.memory_used / n.memory_total) * 100 : 0)
  const cpu = $derived(h ? lastHours(h, h.cpu, hours) : []), mem = $derived(h ? lastHours(h, h.memory, hours) : []), temp = $derived(h ? lastHours(h, h.temperature, hours) : [])
  /** Busy for some minutes, not only in this moment. */
  const long = (l: { v: number | null }[], limit: number) => { const x = l.slice(-5); return h?.step === 60 && x.length === 5 && x.every((p) => p.v !== null && p.v >= limit) }
  const up = (s: number) => (s >= 172800 ? t.dashboard.days(Math.floor(s / 86400)) : s >= 7200 ? t.dashboard.hours(Math.floor(s / 3600)) : t.dashboard.minutes(Math.max(1, Math.floor(s / 60))))
  // Twelve rows over the span, the newest first.
  const rows = $derived.by(() => {
    const size = Math.max(1, Math.round((hours * 3600) / (h?.step ?? 60) / 12)), out = []
    const mean = (l: { v: number | null }[]) => { const x = l.flatMap((p) => (p.v === null ? [] : [p.v])); return x.length ? Math.round(x.reduce((a, b) => a + b) / x.length) : null }
    for (let i = cpu.length; i > 0; i -= size) out.push({ t: cpu[i - 1]!.t, cpu: mean(cpu.slice(Math.max(0, i - size), i)), mem: mean(mem.slice(Math.max(0, i - size), i)), temp: mean(temp.slice(Math.max(0, i - size), i)) })
    return out
  })
  const cell = (v: number | null, unit: string) => (v === null ? '–' : `${v} ${unit}`)
</script>
<section class="card pad stack" aria-label={t.dashboard.load}>
  <div class="spread"><h2>{t.dashboard.load} {#if n}<span class="soft small">{t.dashboard.runs(up(n.up))}</span>{/if}</h2>
    <div class="row"><Spans {options} bind:value={hours} label={t.dashboard.span} /><button type="button" class="button plain small" aria-pressed={table} title={t.dashboard.table} onclick={() => (table = !table)}>{t.dashboard.tableShort}</button></div></div>
  {#if !h || !n}<p class="soft" role="status">{data.failed ? t.dashboard.noAnswer : t.loading}</p>
  {:else if table}
    <table class="table numbers"><thead><tr><th>{t.dashboard.time}</th><th>{t.dashboard.cpu}</th><th>{t.dashboard.memory}</th><th>{t.dashboard.temperature}</th></tr></thead>
      <tbody>{#each rows as r (r.t)}<tr><td>{hours > 24 ? moment(r.t) : timeLabel(r.t, '1d')}</td><td data-label={t.dashboard.cpu}>{cell(r.cpu, '%')}</td><td data-label={t.dashboard.memory}>{cell(r.mem, '%')}</td><td data-label={t.dashboard.temperature}>{cell(r.temp, '°C')}</td></tr>{:else}<tr><td colspan="4">{hours > 24 ? t.dashboard.later : t.dashboard.soon}</td></tr>{/each}</tbody></table>
  {:else}
    <LoadChart title={t.dashboard.cpu} now={n.measured ? `${Math.round(n.cpu)} %` : '–'} more={t.dashboard.cores(n.cores)} high={long(cpu, 90)} unit="%" points={cpu} {from} {to} step={h.step} />
    <LoadChart title={t.dashboard.memory} now="{Math.round(memory)} %" more={t.dashboard.of(bytes(n.memory_used), bytes(n.memory_total))} high={long(mem, 90)} unit="%" points={mem} {from} {to} step={h.step} />
    {#if n.temperature !== undefined}<LoadChart title={t.dashboard.temperature} now="{Math.round(n.temperature)} °C" high={long(temp, 85)} unit="°C" points={temp} {from} {to} step={h.step} />
    {:else}<p class="soft small">{t.dashboard.noSensor}</p>{/if}
    {#if !cpu.length}<p class="soft small">{hours > 24 ? t.dashboard.later : t.dashboard.soon}</p>{/if}
  {/if}
</section>
<style>.pad { padding: 16px 18px; min-width: 0; }</style>
