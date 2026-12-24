<script lang="ts">
  // What DNS blocking does now: on or paused, the last 24 hours, and the names
  // it blocked most. On the dashboard (card) it is short.
  import { app } from '../lib/app.svelte.ts'
  import { message } from '../lib/api.ts'
  import { dns, tidy } from '../lib/dns.svelte.ts'
  import type { Blocking } from '../lib/types.ts'
  import { t } from '../texts.ts'
  let { full = false }: { full?: boolean } = $props()
  $effect(() => dns.watch())
  // A new configuration may change the lists in use.
  $effect(() => { if (app.status?.gen) void dns.load() })
  const s = $derived(dns.status)
  const c = $derived(s?.counts)
  const planned = $derived(!!app.draft?.dns.blocking?.networks?.length)
  const time = (x: string) => new Date(x).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
  const most = $derived(Math.max(1, ...(c?.hours ?? []).map((h) => h.questions)))
  const allowed = $derived(app.draft?.dns.blocking?.allow ?? [])
  const who = (ip: string) => app.clients.find((x) => x.ip === ip)?.hostname || ip
  let problem = $state('')
  async function pause(minutes: number) {
    try { problem = ''; await dns.pause(minutes) } catch (e) { problem = message(e) }
  }
  function allow(name: string) {
    const d = app.draft!
    const b = $state.snapshot(d.dns.blocking ?? {}) as Blocking
    d.dns.blocking = tidy({ ...b, allow: [...(b.allow ?? []), name] })
  }
</script>
<section class="card pad stack" aria-label={t.blocking.card}>
  <div class="spread">
    {#if !full}<h2>{t.blocking.card}</h2>{/if}
    {#if s?.on}
      <span class="state" role="status"><span class="dot" class:up={!s.paused_until}></span>{s.paused_until ? t.blocking.paused(time(s.paused_until)) : t.blocking.on}</span>
    {/if}
  </div>
  {#if !s?.on}<p class="soft">{planned ? t.blocking.first : t.blocking.off}</p>
  {:else}
    <div class="row wrap">
      {#if s.paused_until}<button class="button" onclick={() => pause(0)}>{t.blocking.resume}</button>
      {:else}<button class="button" onclick={() => pause(5)}>{t.blocking.pause5}</button><button class="button" onclick={() => pause(60)}>{t.blocking.pause60}</button>{/if}
      {#if !full}<a class="more" href="/settings/blocking">{t.blocking.more}</a>{/if}
    </div>
    {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
    {#if c}
      <dl><dt>{t.blocking.questions}</dt><dd class="numbers">{c.questions.toLocaleString('en')}</dd><dt>{t.blocking.blocked}</dt><dd class="numbers">{c.blocked.toLocaleString('en')} ({t.blocking.share(c.blocked, c.questions)})</dd></dl>
      <div class="hours" role="img" aria-label="{t.blocking.day}: {c.questions} {t.blocking.questions}, {c.blocked} {t.blocking.blocked}">
        {#each c.hours as h, i (i)}<span class="bar" style="height: {(h.questions / most) * 100}%"><span class="fill" style="height: {h.questions ? (h.blocked / h.questions) * 100 : 0}%"></span></span>{/each}
      </div>
      <p class="soft small">{t.blocking.day}</p>
      <div class="lists">
        <div><h3>{t.blocking.topNames}</h3>
          {#if c.top_blocked.length}<ol>{#each c.top_blocked.slice(0, full ? 10 : 3) as x (x.name)}<li class="spread"><span class="name">{x.name}</span><span class="row"><span class="numbers soft">{x.count}</span>
            {#if full}{#if allowed.includes(x.name)}<span class="small soft">{t.blocking.allowed}</span>{:else}<button class="button small" onclick={() => allow(x.name)} aria-label="{t.blocking.allow}: {x.name}">{t.blocking.allow}</button>{/if}{/if}</span></li>{/each}</ol>
          {:else}<p class="soft small">{t.blocking.noCounts}</p>{/if}</div>
        {#if full}<div><h3>{t.blocking.topClients}</h3>
          {#if c.top_clients.length}<ol>{#each c.top_clients as x (x.address)}<li class="spread"><span class="name">{who(x.address)}</span><span class="numbers soft small">{t.blocking.asks(x.questions, x.blocked)}</span></li>{/each}</ol>
          {:else}<p class="soft small">{t.blocking.noCounts}</p>{/if}</div>{/if}
      </div>
    {/if}
  {/if}
</section>
<style>
  .pad { padding: 16px 18px; min-width: 0; } h3 { font-size: 1em; margin-bottom: 6px; }
  .wrap { flex-wrap: wrap; gap: 8px; } .more { margin-left: auto; }
  dl { display: grid; grid-template-columns: auto 1fr; gap: 4px 18px; } dt { color: var(--soft); }
  .hours { display: flex; align-items: flex-end; gap: 2px; height: 48px; }
  .bar { flex: 1; min-height: 1px; display: flex; flex-direction: column; justify-content: flex-end; background: var(--download); border-radius: 2px; opacity: 0.55; }
  .fill { display: block; background: var(--bad); border-radius: 2px; }
  .lists { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 260px), 1fr)); gap: 16px; }
  ol { list-style: none; margin: 0; padding: 0; display: grid; gap: 6px; } .name { overflow-wrap: anywhere; }
</style>
