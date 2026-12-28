<script lang="ts">
  // The disks for the data of containers. SPDX-License-Identifier: AGPL-3.0-or-later
  import { message } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { disks } from '../lib/disks.svelte.ts'
  import { label, usesOfDisk } from '../lib/edit.ts'
  import { bytes } from '../lib/format.ts'
  import type { DiskInfo } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Add from './Add.svelte'
  import Check from './Check.svelte'
  import Dialog from './Dialog.svelte'
  import Editor from './Editor.svelte'
  import Field from './Field.svelte'
  const T = t.disks
  const id = $props.id()
  const d = $derived(app.draft!)
  $effect(() => { void disks.load(); const i = setInterval(() => void disks.load(), 10_000); return () => clearInterval(i) }) // one may be plugged in
  const stateOf = (name: string) => app.status?.disks?.find((x) => x.name === name)
  const choices = $derived((disks.list ?? []).filter((x) => !x.system && !x.name && !d.disks.some((k) => k.uuid === x.ready)))

  let adding = $state(false), path = $state(''), what = $state('keep'), name = $state(''), again = $state(''), busy = $state(false)
  let errors = $state<{ name?: string; again?: string; all?: string }>({})
  let shown = $state<string | null>(null)
  const x = $derived(choices.find((c) => c.path === path) ?? choices[0])
  const erase = $derived(!x?.ready || what === 'erase')
  const found = $derived(choices.filter((c) => c.asks))
  const about = (c: DiskInfo) => T.about(bytes(c.size), [c.model, c.spins ? T.spins : ''].filter(Boolean).join(', '), c.path)
  let failed = $state('')
  async function leave(c: DiskInfo) { try { failed = ''; await disks.leave(c) } catch (e) { failed = message(e) } }
  function open(c?: DiskInfo, how = 'keep') {
    adding = true; errors = {}; again = ''; what = how; path = c?.path ?? ''
    name = d.disks.some((k) => k.name === 'data') ? `data${d.disks.length + 1}` : 'data'
    if (!c) void disks.load()
  }
  async function save(e: SubmitEvent) {
    e.preventDefault()
    if (!x || busy) return
    const n = name.trim()
    errors = {
      ...(!label.test(n) ? { name: t.errors.name } : d.disks.some((k) => k.name === n) ? { name: t.errors.taken } : {}),
      ...(erase && again.trim() !== n ? { again: T.sureBad } : {}),
    }
    if (Object.keys(errors).length) return
    busy = true
    try {
      d.disks.push(erase ? await disks.erase(x, n) : { name: n, uuid: x.ready! })
      adding = false
    } catch (e) { errors = { all: message(e) } } finally { busy = false }
  }
</script>
<section class="stack" id="disks" aria-labelledby={id}>
  <div class="spread"><div><h2 {id}>{T.title}</h2><p class="soft small">{T.intro}</p></div><Add label={T.add} onclick={() => open()} /></div>
  {#if failed}<p class="note bad" role="alert">{failed}</p>{/if}
  {#each found as c (c.path)}<div class="card pad stack" role="group" aria-label={T.found(about(c))}>
    <h3>{T.found(about(c))}</h3>
    <p>{c.ready ? T.known(c.label ?? '') : c.data ? T.data : c.empty ? T.blank : T.foundData}</p>
    {#if c.parts?.length}<ul class="small">{#each c.parts as k, i (i)}<li>{bytes(k.size)}{k.holds ? ` · ${k.holds}` : ''}</li>{/each}</ul>{:else if c.holds.length && !c.ready}<p class="small">{T.holds(c.holds.join(', '))}</p>{/if}
    <p class="soft small">{T.ask}</p>
    <div class="row">
      {#if c.ready}<button class="button primary" onclick={() => open(c)}>{T.keep}</button>{/if}
      <button class="button" onclick={() => open(c, 'erase')}>{T.eraseUse}</button>
      <button class="button" onclick={() => leave(c)}>{T.leave}</button>
    </div>
    <p class="soft small">{T.leaveHint}</p>
  </div>{/each}
  <div class="card">{#if d.disks.length}<table class="table">
    <thead><tr><th>{T.name}</th><th>{T.state}</th><th>{T.free}</th></tr></thead>
    <tbody>{#each d.disks as k (k.name)}{@const s = stateOf(k.name)}<tr class="open" onclick={() => (shown = k.name)}>
      <td><button class="link">{k.name}</button></td>
      <td data-label={T.state}><span class="state"><span class="dot" class:up={s?.state === 'ready'} class:down={s?.state === 'missing'}></span>{T.states[s?.state ?? 'planned']}</span></td>
      <td data-label={T.free} class="numbers">{s?.size ? T.freeOf(bytes(s.free), bytes(s.size)) : ''}</td>
    </tr>{/each}</tbody></table>{:else}<p class="empty">{T.empty}</p>{/if}</div>
</section>
{#if adding}
  <Dialog title={T.add} side locked={busy} onclose={() => (adding = false)}>
    <form id="{id}-form" class="stack" onsubmit={save} novalidate>
      {#if disks.problem || errors.all}<p class="note bad" role="alert">{errors.all || disks.problem}</p>{/if}
      {#if !disks.list}<p class="soft">{t.loading}</p>
      {:else if !x}<p>{T.none}</p><div><button type="button" class="button" onclick={() => disks.load()}>{T.again}</button></div>
      {:else}
        <Field label={T.choose} hint={x.ready ? T.known(x.label ?? '') : x.data ? T.data : x.empty ? T.blank : x.holds.length ? T.holds(x.holds.join(', ')) : T.unknown}>{#snippet children(a)}<select {...a} value={x!.path} disabled={busy} onchange={(e) => { path = e.currentTarget.value; what = 'keep'; again = '' }}>
          {#each choices as c (c.path)}<option value={c.path}>{about(c)}</option>{/each}
        </select>{/snippet}</Field>
        {#if x.ready}<fieldset><Check type="radio" value="keep" label={T.keep} hint={T.keepHint} bind:group={what} /><Check type="radio" value="erase" label={T.erase} bind:group={what} /></fieldset>{/if}
        <Field label={T.name} error={errors.name}>{#snippet children(a)}<input {...a} bind:value={name} disabled={busy} autocomplete="off" />{/snippet}</Field>
        {#if erase}
          <p class="note warn">{T.eraseHint}</p>
          <Field label={T.sure(name.trim())} error={errors.again}>{#snippet children(a)}<input {...a} bind:value={again} disabled={busy} autocomplete="off" />{/snippet}</Field>
        {/if}
      {/if}
    </form>
    {#snippet footer()}
      <button type="button" class="button" disabled={busy} onclick={() => (adding = false)}>{t.act.cancel}</button>
      {#if x}<button type="submit" form="{id}-form" class="button {erase ? 'danger' : 'primary'}" disabled={busy}>{busy ? T.erasing : erase ? T.go : T.use}</button>{/if}
    {/snippet}
  </Dialog>
{/if}
{#if shown}
  <Editor title={shown} onclose={() => (shown = null)} onsave={() => true} uses={usesOfDisk(d, shown)} onremove={() => { d.disks = d.disks.filter((k) => k.name !== shown) }}>
    <p class="numbers small">UUID {d.disks.find((k) => k.name === shown)?.uuid}</p>
    <p class="soft small">{T.removeHint}</p>
  </Editor>
{/if}
<style>
  .pad { padding: 16px 18px; }
  .pad ul { padding-left: 18px; }
</style>
