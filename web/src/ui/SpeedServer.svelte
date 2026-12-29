<script lang="ts">
  // The other end of a speed test: iperf3 on the router, for a while.
  // SPDX-License-Identifier: AGPL-3.0-or-later
  import { message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { clock } from '../lib/format.ts'
  import { Poll } from '../lib/poll.svelte.ts'
  import { computer, install, runs, type Computer, type SpeedTest } from '../lib/speed.ts'
  import { t } from '../texts.ts'
  import Check from './Check.svelte'
  import Copy from './Copy.svelte'
  import Field from './Field.svelte'
  const T = t.speedServer
  const poll = new Poll<SpeedTest>(() => '/api/speed-server')
  $effect(() => { void app.status?.gen; return poll.watch(3) })
  const s = $derived(poll.value), on = $derived(!!s?.on.length)
  let chosen = $state<Record<string, boolean>>({}), minutes = $state('15'), problem = $state(''), busy = $state(false)
  // Without a choice, the first network.
  const picked = $derived((s?.places ?? []).filter((p, i) => chosen[p.id] ?? i === 0))
  let os = $state<Computer>(computer(navigator.userAgent)), at = $state('')
  const open = $derived((s?.places ?? []).filter((p) => s!.on.includes(p.id)))
  const place = $derived(open.find((p) => p.id === at) ?? open[0])
  let now = $state(Date.now())
  $effect(() => {
    if (!on) return
    const timer = setInterval(() => (now = Date.now()), 1000)
    return () => clearInterval(timer)
  })
  async function turn(ids: string[]) {
    problem = ''; busy = true
    try { await post('/api/speed-server', { on: ids, minutes: ids.length ? Number(minutes) : 0 }) } catch (e) { problem = message(e) }
    await poll.load(); now = Date.now(); busy = false
  }
  const label = (p: { id: string; name: string }) => (p.id.startsWith('wireguard:') ? T.wireguard(p.name) : p.name)
</script>
<section class="card pad stack" aria-label={T.title}>
  <div class="text"><h2>{T.title}</h2><p class="soft">{T.intro}</p></div>
  {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
  {#if on && place}
    <div class="spread">
      <div class="state">
        <p role="status">{#if s!.running}<strong>{T.on}</strong>{:else}<strong class="bad">{T.stuck}</strong>{/if}<br /><span class="soft">{T.reach(open.map(label).join(', '))}</span></p>
        {#if s!.running}<p class="soft numbers left">{T.left(clock(Math.max(0, (Date.parse(s!.until!) - now) / 1000)))}</p>{/if}
      </div>
      <button class="button" disabled={busy} onclick={() => turn([])}>{T.stop}</button>
    </div>
    <div class="grid">
      <Field label={T.computer}>{#snippet children(a)}<select {...a} bind:value={os}>{#each Object.entries(T.systems) as [id, name] (id)}<option value={id}>{name}</option>{/each}</select>{/snippet}</Field>
      {#if open.length > 1}<Field label={T.isIn}>{#snippet children(a)}<select {...a} value={place.id} onchange={(e) => (at = e.currentTarget.value)}>{#each open as p (p.id)}<option value={p.id}>{label(p)}</option>{/each}</select>{/snippet}</Field>{/if}
    </div>
    <ol class="stack">
      <li><strong>{T.install}</strong> <span class="soft">{T.where[os]}</span>
        {#each install[os] as [name, line] (line)}<div class="line">{#if name}<span class="soft small">{name}</span>{/if}<Copy text={line} what={T.command} block /></div>{/each}</li>
      <li><strong>{T.run}</strong> <span class="soft">{T.runHint}</span>
        {#each runs(place.address) as [name, line] (line)}<div class="line"><span class="soft small">{T.runs[name]}</span><Copy text={line} what={T.command} block /></div>{/each}</li>
      <li><strong>{T.read}</strong> <span class="soft">{T.readHint}</span></li>
    </ol>
  {:else if s}
    <fieldset class="places"><legend>{T.from}</legend>{#each s.places as p, i (p.id)}<Check label={label(p)} bind:checked={() => chosen[p.id] ?? i === 0, (v) => (chosen[p.id] = v)} />{/each}</fieldset>
    <div class="grid"><Field label={T.time}>{#snippet children(a)}<select {...a} bind:value={minutes}>{#each Object.entries(T.times) as [n, name] (n)}<option value={n}>{name}</option>{/each}</select>{/snippet}</Field></div>
    <div><button class="button primary" disabled={busy || !picked.length} onclick={() => turn(picked.map((p) => p.id))}>{T.start}</button></div>
  {/if}
  <p class="soft small text">{T.limits}</p>
</section>
<style>
  .pad { padding: 18px; } .text { max-width: 75ch; margin: 0; }
  .state { display: grid; gap: 2px; } .state p { margin: 0; } .left { font-size: 0.9em; }
  .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(230px, 320px)); gap: 14px 18px; align-items: start; }
  .places { display: flex; flex-wrap: wrap; gap: 6px 22px; border: 0; margin: 0; padding: 0; } legend { padding: 0; font-weight: 600; margin-bottom: 4px; }
  ol { margin: 0; padding-left: 1.3em; } li::marker { font-weight: 600; }
  .line { max-width: 620px; margin-top: 8px; padding: 8px 12px; background: var(--hover); border-radius: 8px; } .line > .small { display: block; }
</style>
