<script lang="ts">
  // Everything about CrowdSec: whom the router keeps out now, the shared list
  // with what sharing means, and the addresses that are never blocked.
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
  const until = (x: string) => new Date(x).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
</script>
<section class="card pad stack" aria-label="{t.crowdsec.title}: {t.nav.settings}">
  {#if !running || !s}<p class="soft">{running ? t.crowdsec.starting : t.crowdsec.first}</p>
  {:else}
    <span class="state" role="status"><span class="dot" class:up={s.state === 'on'}></span>{s.state === 'on' ? t.crowdsec.on : t.crowdsec.starting}</span>
    {#if s.problem}<p class="note warn">{s.problem}</p>{/if}
    <dl><dt>{t.crowdsec.noticed}</dt><dd>{s.noticed.length}</dd><dt>{t.crowdsec.shared}</dt><dd>{s.community}</dd><dt>{t.crowdsec.refused}</dt><dd>{s.refused}</dd></dl>
    {#if s.noticed.length}
      <ul class="plain">{#each s.noticed as b (b.address)}<li class="spread"><span><span class="mono">{b.address}</span> <span class="soft small">{t.crowdsec.until(until(b.until))}</span></span>
        {#if !allow.includes(b.address)}<button class="button" onclick={() => set({ allow: [...allow, b.address] })} aria-label="{t.crowdsec.neverBlock}: {b.address}">{t.crowdsec.neverBlock}</button>{/if}</li>{/each}</ul>
    {:else}<p class="soft small">{t.crowdsec.nobody}</p>{/if}
  {/if}
  <p class="note">{t.crowdsec.limits}</p>
  <fieldset><legend>{t.crowdsec.list}</legend>
    {#each ['off', 'receive', 'share'] as const as m (m)}<Check type="radio" label={t.crowdsec.modes[m][0]} hint={t.crowdsec.modes[m][1]} value={m} group={mode} onpick={() => set({ community: m })} />{/each}</fieldset>
  <Field label={t.crowdsec.allow} hint={t.crowdsec.allowHint} error={bad ? t.crowdsec.badAllow(bad) : ''}>{#snippet children(a)}<textarea {...a} value={text} oninput={(e) => { text = e.currentTarget.value; set({ allow: entries(text) }) }} rows="3" spellcheck="false"></textarea>{/snippet}</Field>
</section>
<style>
  .pad { padding: 18px; } legend { font-weight: 500; padding: 0; margin-bottom: 4px; }
  dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 18px; } dt { color: var(--soft); }
  .plain { list-style: none; margin: 0; padding: 0; display: grid; gap: 6px; } .mono { overflow-wrap: anywhere; }
</style>
