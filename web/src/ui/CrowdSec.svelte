<script lang="ts">
  // Everything about CrowdSec: whom the router keeps out now, blocking and
  // unblocking by hand, which works at once, the shared list with what sharing
  // means, the console, and the addresses that are never blocked.
  import { message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { address } from '../lib/edit.ts'
  import type { CrowdSec } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Check from './Check.svelte'
  import Field from './Field.svelte'
  const d = $derived(app.draft!)
  const s = $derived(app.status?.crowdsec)
  const running = $derived(!!app.base?.packages.some((p) => p.name === 'crowdsec'))
  const mode = $derived(d.crowdsec?.community ?? 'off')
  const allow = $derived(d.crowdsec?.allow ?? [])
  // svelte-ignore state_referenced_locally
  let text = $state(allow.join('\n'))
  const entries = (v: string) => v.split(/[\s,]+/).filter(Boolean)
  // Also follows "undo" and the button next to an address.
  $effect(() => { const now = allow.join('\n'); if (entries(text).join('\n') !== now) text = now })
  const bad = $derived(allow.find((x) => !address(x)))

  /** Empty settings are left out, so that nothing looks changed. */
  function set(change: CrowdSec) {
    const x: CrowdSec = { ...$state.snapshot(d.crowdsec), ...change }
    const next: CrowdSec = { ...(x.community && x.community !== 'off' ? { community: x.community } : {}), ...(x.allow?.length ? { allow: x.allow } : {}) }
    if (Object.keys(next).length) d.crowdsec = next
    else delete d.crowdsec
  }
  const until = (x: string) => {
    const d = new Date(x), soon = d.getTime() - Date.now() < 20 * 3600_000
    return soon ? d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : d.toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
  }

  // What works at once, without applying a change.
  let busy = $state(false), problem = $state(''), done = $state(''), who = $state(''), hours = $state(4), key = $state('')
  const badWho = $derived(who.trim() !== '' && !address(who.trim()))
  async function send(path: string, body: unknown, ok: string, seconds = 70) {
    problem = ''; done = ''; busy = true
    try { await post(path, body, seconds); done = ok; return true } catch (e) { problem = message(e); return false } finally { busy = false }
  }
  const unblock = (x: string) => send('/api/crowdsec/unblock', { address: x }, t.crowdsec.unblocked(x))
  async function block(e: SubmitEvent) {
    e.preventDefault()
    const x = who.trim()
    if (await send('/api/crowdsec/block', { address: x, hours }, t.crowdsec.blocked(x))) who = ''
  }
  async function unblockTyped() { const x = who.trim(); if (await unblock(x)) who = '' }
  async function join(e: SubmitEvent) { e.preventDefault(); if (await send('/api/crowdsec/enroll', { key: key.trim() }, t.crowdsec.joined, 200)) key = '' }
  const since = (x: string) => new Date(x).toLocaleDateString([], { year: 'numeric', month: 'short', day: 'numeric' })
</script>
<section class="card pad stack" aria-label="{t.crowdsec.title}: {t.nav.settings}">
  {#if !running || !s}<p class="soft">{running ? t.crowdsec.starting : t.crowdsec.first}</p>
  {:else}
    <span class="state" role="status"><span class="dot" class:up={s.state === 'on'}></span>{s.state === 'on' ? t.crowdsec.on : t.crowdsec.starting}</span>
    {#if s.problem}<p class="note warn">{s.problem}</p>{/if}
    <dl><dt>{t.crowdsec.noticed}</dt><dd>{s.noticed.length}</dd><dt>{t.crowdsec.shared}</dt><dd>{s.community}</dd><dt>{t.crowdsec.refused}</dt><dd>{s.refused}</dd></dl>
    {#if problem}<p class="note bad" role="alert">{problem}</p>{:else if done}<p class="note" role="status">{done}</p>{/if}
    {#if s.noticed.length}
      <ul class="plain">{#each s.noticed as b (b.address)}<li class="spread"><span><span class="mono">{b.address}</span> <span class="soft small">{t.crowdsec.until(until(b.until))}{b.reason === 'thermopylae/manual' ? `, ${t.crowdsec.byHand}` : ''}</span></span>
        <span class="row"><button class="button" disabled={busy} onclick={() => unblock(b.address)} aria-label="{t.crowdsec.unblock}: {b.address}">{t.crowdsec.unblock}</button>
        {#if !allow.includes(b.address)}<button class="button" onclick={() => set({ allow: [...allow, b.address] })} aria-label="{t.crowdsec.neverBlock}: {b.address}">{t.crowdsec.neverBlock}</button>{/if}</span></li>{/each}</ul>
    {:else}<p class="soft small">{t.crowdsec.nobody}</p>{/if}
    <form class="now" onsubmit={block} aria-label={t.crowdsec.now}>
      <Field label={t.crowdsec.address} hint={t.crowdsec.addressHint} error={badWho ? t.crowdsec.badAllow(who.trim()) : ''}>{#snippet children(a)}<input {...a} bind:value={who} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
      <div class="field"><label for="cs-hours">{t.crowdsec.hours}</label><select id="cs-hours" bind:value={hours}>{#each t.crowdsec.durations as [h, text] (h)}<option value={h}>{text}</option>{/each}</select></div>
      <div class="row go"><button class="button primary" disabled={busy || !who.trim() || badWho}>{t.crowdsec.block}</button><button type="button" class="button" disabled={busy || !who.trim() || badWho} onclick={unblockTyped}>{t.crowdsec.unblock}</button></div>
    </form>
  {/if}
  <p class="note">{t.crowdsec.limits}</p>
  <fieldset><legend>{t.crowdsec.list}</legend>
    {#each ['off', 'receive', 'share'] as const as m (m)}<Check type="radio" label={t.crowdsec.modes[m][0]} hint={t.crowdsec.modes[m][1]} value={m} group={mode} onpick={() => set({ community: m })} />{/each}</fieldset>
  {#if running && s}
    <fieldset><legend>{t.crowdsec.console}</legend>
      {#if s.console}<p class="soft small">{t.crowdsec.inConsole(since(s.console))}</p>
      {:else if (app.base?.crowdsec?.community ?? 'off') === 'off'}<p class="soft small">{t.crowdsec.consoleOff}</p>
      {:else}<p class="soft small">{t.crowdsec.consoleAbout}</p>
        <form class="key" onsubmit={join}><Field label={t.crowdsec.key} hint={t.crowdsec.keyHint}>{#snippet children(a)}<input {...a} type="password" autocomplete="off" bind:value={key} />{/snippet}</Field><button class="button" disabled={busy || !key.trim()}>{t.crowdsec.join}</button></form>
      {/if}</fieldset>
  {/if}
  <Field label={t.crowdsec.allow} hint={t.crowdsec.allowHint} error={bad ? t.crowdsec.badAllow(bad) : ''}>{#snippet children(a)}<textarea {...a} value={text} oninput={(e) => { text = e.currentTarget.value; set({ allow: entries(text) }) }} rows="3" spellcheck="false"></textarea>{/snippet}</Field>
</section>
<style>
  .pad { padding: 18px; } legend { font-weight: 500; padding: 0; margin-bottom: 4px; }
  dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 18px; } dt { color: var(--soft); }
  .plain { list-style: none; margin: 0; padding: 0; display: grid; gap: 6px; } .mono { overflow-wrap: anywhere; }
  .now { display: grid; grid-template-columns: minmax(0, 300px) auto auto; gap: 10px; align-items: start; justify-content: start; } .now .go, .key .button { margin-top: 25px; }
  .key { display: grid; grid-template-columns: minmax(0, 360px) auto; gap: 10px; align-items: start; justify-content: start; }
  .field { display: grid; gap: 5px; } .field label { font-weight: 500; }
  @media (max-width: 640px) { .now, .key { grid-template-columns: 1fr; } .now .go, .key .button { margin-top: 0; } }
</style>
