<script lang="ts">
  // Whether every part of the router runs, and which containers the internet reaches.
  import { message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { reachable } from '../lib/dashboard.ts'
  import { list } from '../lib/diff.ts'
  import { exact } from '../lib/format.ts'
  import { Poll } from '../lib/poll.svelte.ts'
  import type { ServiceState } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Dialog from './Dialog.svelte'
  const data = new Poll<ServiceState[]>(() => { void app.status?.gen; return '/api/services' })
  $effect(() => data.watch(10))
  const T = t.dashboard.services
  const states = $derived(app.status?.containers?.list ?? [])
  const all = $derived([...(data.value ?? []), ...states.filter((c) => c.state !== 'off').map((c) => ({
    name: T.container(c.name), state: c.state === 'running' ? 'on' as const : c.state === 'starting' || c.state === 'stopping' ? 'starting' as const : c.state === 'failed' ? 'failed' as const : 'stopped' as const, since: c.since, restarts: c.restarts }))])
  const bad = $derived(all.filter((s) => s.state === 'failed' || s.state === 'stopped').length)
  const open = $derived(reachable(app.base ?? {}))
  // One service, to start, stop or restart. WireGuard is a part of the kernel, and containers have a page of their own.
  let chosen = $state(''), sure = $state(false), busy = $state(false), problem = $state('')
  const one = $derived(data.value?.find((s) => s.name === chosen))
  const title = (name: string) => T.names[name] ?? name
  const show = (name: string) => { chosen = name; sure = false; problem = '' }
  async function act(action: 'start' | 'stop' | 'restart') {
    busy = true; problem = ''; sure = false
    try { await post('/api/services', { name: chosen, action }); await new Promise((f) => setTimeout(f, 1200)); await data.load() } catch (e) { problem = message(e) } finally { busy = false }
  }
</script>
<section class="card pad stack" aria-label={T.title}>
  <div class="spread"><h2>{T.title}</h2>{#if data.value}<span class="small {bad ? 'warn' : 'soft'}" role="status">{bad ? T.bad(bad) : T.good}</span>{/if}</div>
  {#if !data.value}<p class="soft" role="status">{data.failed ? t.dashboard.noAnswer : t.loading}</p>
  {:else}
    <ul class="parts">
      {#each all as s (s.name)}<li><span class="dot" class:up={s.state === 'on'} class:down={s.state === 'failed' || s.state === 'stopped'}></span><span title={s.since ? T.since(exact(s.since)) : undefined}>{#if data.value.includes(s) && s.name !== 'wireguard'}<button class="name" type="button" aria-label={T.manage(title(s.name))} onclick={() => show(s.name)}>{title(s.name)}</button>{:else}{title(s.name)}{/if}{#if s.state !== 'on'}{' '}<span class="small warn">{T.states[s.state]}</span>{:else if s.restarts}{' '}<span class="small soft">{T.restarts(s.restarts)}</span>{/if}</span></li>{/each}
    </ul>
  {/if}
  <div class="spread second"><h3>{T.open}</h3><a href="/settings/forwards">{t.nav.forwards}</a></div>
  {#if open.containers.length}
    <ul class="open">
      {#each open.containers as c (c.name)}<li><strong>{c.name}</strong>{#if c.off}{' '}<span class="tag">{T.off}</span>{/if}
        {#each c.ways as w (`${w.wan} ${w.protocol} ${w.port}`)}<div class="small">{T.way(w.wan, w.port, w.protocol.toUpperCase())}, <span class={w.from?.length ? 'soft' : 'warn'}>{w.from?.length ? T.only(list(w.from)) : T.everyone}</span></div>{/each}</li>{/each}
    </ul>
  {:else}<p class="soft">{app.base?.containers?.length ? T.none : T.noContainers}</p>{/if}
  {#if open.containers.length && open.closed}<p class="soft small">{T.closed(open.closed)}</p>{/if}
  {#if open.others}<p class="soft small">{T.others(open.others)}</p>{/if}
</section>
{#if one}
  <Dialog title={title(one.name)} onclose={() => (chosen = '')}>
    <p role="status"><span class="dot" class:up={one.state === 'on'} class:down={one.state === 'failed' || one.state === 'stopped'}></span> {one.since ? T.since(exact(one.since)) : T.states[one.state]}{#if one.restarts}, {T.restarts(one.restarts)}{/if}</p>
    {#if sure}<p class="note warn">{T.effect[one.name] ? `${T.effect[one.name]} ` : ''}{T.stopped}</p>
    {:else}<p class="soft">{T.about}{one.name === 'undo' ? ` ${T.undo}` : ''}</p>{/if}
    {#if problem}<p class="note warn" role="alert">{problem}</p>{/if}
    {#snippet footer()}
      {#if sure}
        <button class="button" type="button" onclick={() => (sure = false)}>{t.act.cancel}</button>
        <button class="button danger" type="button" disabled={busy} onclick={() => act('stop')}>{T.stopIt}</button>
      {:else}
        {#if one.name !== 'undo' && one.state !== 'stopped'}<button class="button danger" type="button" disabled={busy} onclick={() => (sure = true)}>{T.stop}</button>{/if}
        <button class="button primary" type="button" disabled={busy} onclick={() => act(one.state === 'stopped' ? 'start' : 'restart')}>{one.state === 'stopped' ? T.start : T.restart}</button>
      {/if}
    {/snippet}
  </Dialog>
{/if}
<style>
  .name { all: unset; cursor: pointer; text-decoration: underline dotted; text-underline-offset: 3px; } .name:hover { color: var(--accent); } .name:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; border-radius: 3px; }
  .pad { padding: 16px 18px; min-width: 0; } h3 { font-size: 1em; } .second { padding-top: 14px; border-top: 1px solid var(--line); }
  ul { list-style: none; margin: 0; padding: 0; } .parts { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(100%, 190px), 1fr)); gap: 8px 14px; } .parts li { display: flex; gap: 8px; align-items: baseline; min-width: 0; overflow-wrap: anywhere; } .parts .dot { flex: none; }
  .open { display: grid; gap: 10px; }
</style>
