<script lang="ts">
  // The Beszel agent: which hub, its key, and the token it gave this router.
  // SPDX-License-Identifier: AGPL-3.0-or-later
  import { app } from '../lib/app.svelte.ts'
  import { beszelProblem, cleanKey } from '../lib/beszel.ts'
  import type { Beszel } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Field from './Field.svelte'
  const T = t.beszel
  const d = $derived(app.draft!)
  const b = $derived(d.beszel)
  const problem = $derived(b ? beszelProblem(b) : '')

  function set(change: Partial<Beszel>) {
    const x: Beszel = { hub: '', key: '', token: '', ...$state.snapshot(d.beszel), ...change }
    // The router gives a kept token to no other hub, so it has to be entered again.
    if (change.hub !== undefined && x.token === 'hidden') x.token = ''
    if (x.hub || x.key || x.token) d.beszel = x
    else delete d.beszel
  }
</script>
<section class="card pad stack" aria-label="{T.title}: {t.nav.settings}">
  <div><h3>{T.how}</h3><ol>{#each T.steps as s (s)}<li>{s}</li>{/each}</ol></div>
  <Field label={T.hub} hint={T.hubHint} error={problem === 'hub' ? T.badHub : problem === 'plain' ? T.needsTLS : ''}>{#snippet children(a)}<input {...a} value={b?.hub ?? ''} oninput={(e) => set({ hub: e.currentTarget.value.trim() })} placeholder="http://10.0.10.5:8090" spellcheck="false" autocapitalize="none" />{/snippet}</Field>
  <Field label={T.key} hint={T.keyHint} error={problem === 'key' ? T.badKey : ''}>{#snippet children(a)}<input {...a} value={b?.key ?? ''} oninput={(e) => set({ key: cleanKey(e.currentTarget.value) })} placeholder="ssh-ed25519 AAAA…" spellcheck="false" autocapitalize="none" />{/snippet}</Field>
  {#if b?.token === 'hidden'}<div><h3>{T.token}</h3><p class="soft small">{T.tokenKept}</p><button class="button" onclick={() => set({ token: '' })}>{T.tokenNew}</button></div>
  {:else}<Field label={T.token} hint={T.tokenHint} error={problem === 'token' ? T.badToken : ''}>{#snippet children(a)}<input {...a} value={b?.token ?? ''} oninput={(e) => set({ token: e.currentTarget.value.trim() })} spellcheck="false" autocapitalize="none" autocomplete="off" />{/snippet}</Field>{/if}
  {#if problem === 'missing'}<p class="soft small" role="status">{T.missing}</p>{/if}
  <p class="soft small">{T.sees}</p>
  <p class="soft small">{T.outside}</p>
  {#if b}<div><button class="button danger" onclick={() => delete d.beszel}>{T.off}</button></div>{/if}
</section>
<style>
  .pad { padding: 18px; } h3 { font-weight: 500; font-size: inherit; margin: 0 0 4px; }
  ol { margin: 0; padding-left: 20px; display: grid; gap: 6px; }
</style>
