<script lang="ts">
  import { get, message, post } from '../lib/api.ts'
  import { exact } from '../lib/format.ts'
  import type { Cloud } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Check from '../ui/Check.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'
  let c = $state<Cloud | null>(null), problem = $state(''), busy = $state(false), code = $state(''), updates = $state(true), untold = $state(false)

  async function load() {
    try { c = await get<Cloud>('/api/cloud', 30) } catch (e) { problem = message(e) }
  }
  async function act(f: () => Promise<void>) {
    problem = ''
    busy = true
    try { await f() } catch (e) { problem = message(e) }
    await load()
    busy = false
  }
  const link = () => act(async () => { untold = false; await post('/api/cloud/link', { code, updates }, 120); code = '' })
  const unlink = () => { if (confirm(t.cloud.unlinkAsk)) void act(async () => { untold = !(await post<{ told: boolean }>('/api/cloud/unlink')).told }) }
  // The switch works at once: it is no part of the configuration.
  const allow = (on: boolean) => void act(() => post('/api/cloud/updates', { on }))
  $effect(() => {
    void load()
    const timer = setInterval(() => { if (c?.linked && !busy) void load() }, 5000)
    return () => clearInterval(timer)
  })
  const pretty = (v: unknown) => JSON.stringify(v, null, 2)
</script>
<Page title={t.cloud.title} intro={t.cloud.intro}>
  {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
  {#if !c}{#if !problem}<p class="empty" role="status">{t.loading}</p>{/if}
  {:else if !c.supported}<p class="card empty">{t.cloud.unsupported}</p>
  {:else if c.linked}
    {#if c.problem}<p class="note warn" role="status">{c.problem}</p>{/if}
    <section class="card pad stack" aria-label={t.cloud.title}>
      <div class="spread">
        <div><h2 class="state"><span class="dot" class:up={!c.problem && !!c.contact}></span>{t.cloud.account(c.account ?? '')}</h2>
          <p class="soft small">{c.since ? t.cloud.since(exact(c.since)) : ''} {c.contact ? t.cloud.contact(exact(c.contact)) : t.cloud.noContact}</p></div>
        <button class="button danger" disabled={busy} onclick={unlink}>{t.cloud.unlink}</button>
      </div>
      <Check toggle label={t.cloud.updates} hint={t.cloud.updatesHint} checked={c.updates} disabled={busy} onchange={allow} />
    </section>
    {#if c.sent}<section class="card pad stack"><div><h2>{t.cloud.sent}</h2><p class="soft small">{t.cloud.sentHint}</p></div><pre class="mono">{pretty(c.sent)}</pre></section>{/if}
  {:else}
    {#if c.ended}<p class="note warn" role="status">{c.ended}</p>{/if}
    {#if untold}<p class="note warn" role="status">{t.cloud.untold}</p>{/if}
    <form class="card pad stack" onsubmit={(e) => { e.preventDefault(); void link() }}>
      <div><h2>{t.cloud.link}</h2><p class="soft">{t.cloud.linkHint}</p></div>
      <Field label={t.cloud.code} hint={t.cloud.codeHint}>{#snippet children(a)}<input {...a} class="short mono" bind:value={code} spellcheck="false" autocomplete="off" autocapitalize="characters" placeholder="K7QM-4XT-P9D" />{/snippet}</Field>
      <Check label={t.cloud.updates} hint={t.cloud.updatesHint} bind:checked={updates} />
      <div><button class="button primary" disabled={busy || !code.trim()}>{busy ? t.cloud.linking : t.cloud.link}</button></div>
    </form>
    <section class="card pad stack"><div><h2>{t.cloud.gets}</h2><p class="soft">{t.cloud.never}</p></div>
      <pre class="mono">{pretty(c.report)}</pre></section>
  {/if}
</Page>
<style>.pad { padding: 18px; } .short { max-width: 260px; } pre { margin: 0; padding: 12px; border-radius: 8px; background: var(--hover); white-space: pre-wrap; overflow-wrap: anywhere; } .dot { margin-right: 2px; }</style>
