<script lang="ts">
  import { get, message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { day } from '../lib/format.ts'
  import type { Update } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Changes from '../ui/Changes.svelte'
  import Check from '../ui/Check.svelte'
  import Page from '../ui/Page.svelte'
  const d = $derived(app.draft!)
  let u = $state<Update | null>(null), problem = $state(''), restarting = $state(false)
  const busy = $derived(!!u && (u.check.busy || u.install.busy))

  async function load() {
    try { u = await get<Update>('/api/update', 30) } catch (e) { problem = message(e) }
  }
  async function act(path: string) {
    problem = ''
    try { await post(path); await load() } catch (e) { problem = message(e) }
  }
  async function restart() {
    if (!confirm(u?.ready ? t.updates.restartAsk(u.ready) : t.updates.restartOnlyAsk)) return
    problem = ''
    try { await post('/api/restart'); restarting = true } catch (e) { problem = message(e) }
  }
  $effect(() => { void app.status?.system; void load() })
  $effect(() => {
    if (!busy) return
    const timer = setInterval(() => void load(), 1000)
    return () => clearInterval(timer)
  })
  let asked = false
  $effect(() => { if (u?.supported && !u.development && !asked && d.updates.check !== 'never') { asked = true; void act('/api/update/check') } })
</script>
<Page title={t.updates.title} intro={t.updates.intro}>
  {#snippet action()}{#if u?.supported && !u.development}<button class="button" disabled={busy || restarting} onclick={() => act('/api/update/check')}>{u.check.busy ? t.packages.checking : t.packages.check}</button>{/if}{/snippet}
  {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
  {#if !u}<p class="empty" role="status">{t.loading}</p>
  {:else if !u.supported}<p class="card empty">{t.updates.unsupported}</p>
  {:else}
    {#if restarting}<p class="note warn" role="status">{t.updates.restarting}</p>{/if}
    {#if u.failed}<p class="note warn" role="status">{t.updates.failed(u.failed, u.version)}</p>{/if}
    {#each u.keys ?? [] as w}<p class="note warn" role="status">{w}</p>{/each}
    {#if u.development}<p class="note warn" role="status">{t.updates.development}</p>
    {:else if u.check.error}<p class="note warn" role="status">{t.updates.noNews} {u.check.error}</p>{/if}
    <section class="card pad stack" aria-label={t.updates.system}>
      <div class="spread">
        <div><h2>thermopylae-os <span class="numbers">{u.version}</span></h2>
          <p class="soft" role="status">{u.ready ? t.updates.ready(u.ready) : u.update ? t.updates.available(u.update) : u.latest && !u.failed ? t.updates.newest : ''}</p></div>
        <div class="row">
          {#if u.update}<button class="button" class:primary={!u.ready} disabled={busy || restarting} onclick={() => act('/api/update/install')}>{t.updates.install(u.update)}</button>{/if}
          <button class="button" class:primary={!!u.ready} disabled={u.install.busy || restarting} onclick={restart}>{u.ready ? t.updates.restartInto : t.updates.restart}</button>
        </div>
      </div>
      {#if u.install.busy}<p class="soft" role="status">{t.updates.installing(u.install.done ?? 0)}</p><progress max="100" value={u.install.done ?? 0} aria-label={t.updates.progress}></progress>
      {:else if u.install.error}<p class="note bad" role="alert">{u.install.error}</p>{/if}
      {#if u.update || u.ready === u.latest}<Changes releases={u.news} />{/if}
      {#if !u.development}<p class="soft small">{u.support_end && !u.support ? t.updates.supported(day(u.support_end)) + ' ' : ''}{u.checked ? t.updates.checked(new Date(u.checked).toLocaleString()) : t.updates.never}</p>{/if}
    </section>
    {#if u.history.length}<details class="card pad"><summary>{t.updates.history}</summary><div class="stack past"><Changes releases={u.history} /></div></details>{/if}
    {#if !u.development}<div class="card pad"><Check toggle label={t.updates.daily} hint={t.updates.dailyHint} checked={d.updates.check !== 'never'} onchange={(on) => { d.updates = on ? {} : { check: 'never' } }} /></div>{/if}
  {/if}
</Page>
<style>.pad { padding: 18px; } progress { width: 100%; accent-color: var(--accent); } summary { cursor: pointer; } .past { margin-top: 14px; }</style>
