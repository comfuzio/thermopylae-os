<script lang="ts">
  // Load games into the cache now, and choose which. SPDX-License-Identifier: AGPL-3.0-or-later
  import { exact } from '../lib/format.ts'
  import { steamGame, title } from '../lib/games.ts'
  import { preloads } from '../lib/preload.svelte.ts'
  import type { Preload } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Copy from './Copy.svelte'
  import Field from './Field.svelte'
  const T = t.cache.ahead
  $effect(() => preloads.watch())
  let link = $state(''), bad = $state(''), what = $state<Record<string, string>>({})
  const command = (s: Preload) => `sudo thermo preload choose ${s.service}`
  const ready = (s: Preload) => !s.login || s.signed_in
  async function add(e: SubmitEvent, s: Preload) {
    e.preventDefault()
    const g = steamGame(link)
    bad = !g ? T.badLink : s.games.some((x) => x.id === g.id) ? T.there : ''
    if (!g || bad) return
    await preloads.choose(s.service, [...s.games, g])
    if (!preloads.problem) link = ''
  }
  function pick(e: Event & { currentTarget: HTMLSelectElement }, s: Preload) {
    const g = s.choice!.find((x) => x.id === e.currentTarget.value)
    e.currentTarget.value = ''
    if (g) void preloads.choose(s.service, [...s.games, g])
  }
  const ended = (s: Preload) => {
    const l = s.last!
    return l.stopped ? T.stopped : l.run ? T.done(l.run.games, l.run.size) + (l.run.failed ? ` ${T.failed(l.run.failed)}` : '') : T.problem(l.problem ?? '')
  }
</script>
<section class="card pad stack" aria-labelledby="ahead">
  <div><h2 id="ahead">{T.title}</h2><p class="soft small">{T.intro}</p></div>
  {#if preloads.problem}<p class="note bad" role="alert">{preloads.problem}</p>{/if}
  {#each preloads.list ?? [] as s (s.service)}
    <section class="service stack" aria-label={title(s.service)}>
      <h3>{title(s.service)}</h3>
      {#if !ready(s)}
        <p>{T.login(title(s.service))}</p>
        <p><Copy text={command(s)} /></p>
        <p class="soft small">{T.loginHint}{s.service === 'epicgames' ? ` ${T.epicHint}` : ''}</p>
      {:else}
        {#if s.games.length && (s.service !== 'epicgames' || s.games.some((g) => g.name))}
          <ul>{#each s.games as g (g.id)}<li class="spread"><span>{#if s.service === 'steam'}<a href="https://store.steampowered.com/app/{g.id}/" target="_blank" rel="noreferrer noopener">{g.name || T.game(g.id)}</a>{:else}{g.name || T.game(g.id)}{/if}</span>
            <button class="button" aria-label="{t.act.remove}: {g.name || g.id}" onclick={() => preloads.choose(s.service, s.games.filter((x) => x.id !== g.id))}>{t.act.remove}</button></li>{/each}</ul>
        {:else}<p class="soft">{s.games.length ? T.count(s.games.length) : T.none}</p>{/if}
        {#if s.service === 'steam'}
          <form class="add" onsubmit={(e) => add(e, s)} novalidate>
            <Field label={T.link} hint={T.linkHint} error={bad}>{#snippet children(a)}<input {...a} bind:value={link} oninput={() => (bad = '')} spellcheck="false" autocapitalize="none" placeholder="https://store.steampowered.com/app/…" />{/snippet}</Field>
            <button class="button" type="submit">{T.add}</button>
          </form>
        {:else if s.choice}
          <Field label={T.pick}>{#snippet children(a)}<select {...a} value="" onchange={(e) => pick(e, s)}><option value="" disabled>{T.pickOne}</option>{#each s.choice!.filter((g) => !s.games.some((x) => x.id === g.id)) as g (g.id)}<option value={g.id}>{g.name}</option>{/each}</select>{/snippet}</Field>
        {/if}
        {#if s.login}<p class="soft small">{T.more} <Copy text={command(s)} /></p>{/if}
        <div class="row wrap">
          {#if s.state === 'idle'}
            {#if s.what.length > 1}<select aria-label={T.what} value={what[s.service] ?? 'chosen'} onchange={(e) => (what[s.service] = e.currentTarget.value)}>{#each s.what as w (w)}<option value={w}>{T.whats[w]}</option>{/each}</select>{/if}
            <button class="button primary" disabled={(what[s.service] ?? 'chosen') === 'chosen' && !s.games.length} onclick={() => preloads.start(s.service, what[s.service] ?? 'chosen')}>{T.start}</button>
          {:else}
            <span role="status">{s.state === 'waiting' ? T.waiting : T.running}{#if s.progress}{' '}<span class="soft">{s.progress}</span>{/if}</span>
            <button class="button" onclick={() => preloads.stop(s.service)}>{T.stop}</button>
          {/if}
        </div>
        {#if what[s.service] === 'all'}<p class="warn small">{T.allHint}</p>{/if}
      {/if}
      {#if s.last && s.state === 'idle'}<p class="small" class:warn={!!s.last.problem || !!s.last.run?.failed}>{T.last(exact(s.last.time))} {ended(s)}</p>{/if}
    </section>
  {/each}
</section>
<style>
  .pad { padding: 18px; } h3 { font-size: 1em; }
  .service { padding-top: 14px; border-top: 1px solid var(--line); }
  ul { list-style: none; margin: 0; padding: 0; display: grid; gap: 6px; } .wrap { flex-wrap: wrap; }
  .add { display: grid; grid-template-columns: 1fr auto; gap: 12px; align-items: end; } select { max-width: 100%; }
  @media (max-width: 640px) { .add { grid-template-columns: 1fr; } }
</style>
