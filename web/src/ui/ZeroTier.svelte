<script lang="ts">
  // ZeroTier: the networks the router is in, which are part of the
  // configuration, and whether their controllers approved it yet.
  import { app } from '../lib/app.svelte.ts'
  import { parsePrefix } from '../lib/ip.ts'
  import { conflictsOf, freeRange, uses } from '../lib/ranges.ts'
  import type { ZeroTierNet } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Check from './Check.svelte'
  import Field from './Field.svelte'
  const d = $derived(app.draft!)
  const s = $derived(app.status?.zerotier)
  const running = $derived(!!app.base?.packages.some((p) => p.name === 'zerotier'))
  const nets = $derived(d.zerotier ?? [])
  const live = (id: string) => s?.networks.find((n) => n.id === id)

  /** The same rule as the router's: a private network, not an address in it. */
  function badRange(r: string) {
    const p = parsePrefix(r)
    return !p || p.bits > 30 || p.ip !== p.first || !['10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', '100.64.0.0/10'].map((x) => parsePrefix(x)!).some((q) => q.first <= p.first && p.last <= q.last)
  }
  function nextName() {
    for (let n = 1; ; n++) if (!nets.some((z) => z.name === `zt${n}`)) return `zt${n}`
  }

  let id = $state(''), name = $state(''), range = $state(''), errors = $state<Record<string, string>>({})
  const free = $derived(freeRange(uses(d), 'zerotier', 24))
  function join(e: SubmitEvent) {
    e.preventDefault()
    const z: ZeroTierNet = { name: name.trim() || nextName(), id: id.trim().toLowerCase(), range: range.trim() || free }
    const x: Record<string, string> = {}
    if (!/^[0-9a-f]{16}$/.test(z.id)) x.id = t.zerotier.badId
    else if (nets.some((n) => n.id === z.id)) x.id = t.zerotier.idTaken
    if (!/^[a-z][a-z0-9]{0,11}$/.test(z.name)) x.name = t.zerotier.badName
    else if (nets.some((n) => n.name === z.name)) x.name = t.errors.taken
    if (badRange(z.range)) x.range = t.zerotier.badRange
    else {
      const clash = conflictsOf({ ...d, zerotier: [...nets, z] }, 'zerotier', z.name)
      if (clash.length) x.range = clash.join(' ')
    }
    errors = x
    if (Object.keys(x).length) return
    d.zerotier = [...nets, z]
    id = name = range = ''
  }
  function change(i: number, c: Partial<ZeroTierNet>) {
    const all = $state.snapshot(nets) as ZeroTierNet[]
    const z = { ...all[i]!, ...c }
    if (!z.manage) delete z.manage
    if (!z.networks?.length) delete z.networks
    all[i] = z
    d.zerotier = all
  }
  function leave(i: number) {
    if (!confirm(t.zerotier.removeAsk(nets[i]!.name))) return
    const all = nets.filter((_, j) => j !== i)
    if (all.length) d.zerotier = all
    else delete d.zerotier
  }
</script>
<section class="card pad stack" aria-label="{t.zerotier.title}: {t.nav.settings}">
  <h2>{t.zerotier.title}</h2>
  {#if !running || !s}<p class="soft">{running ? t.zerotier.starting : t.zerotier.first}</p>
  {:else if s.node}<dl><dt>{t.zerotier.node}</dt><dd class="numbers">{s.node}</dd></dl><p class="soft small">{t.zerotier.nodeHint}</p>{/if}
  <p class="note">{t.zerotier.controller}</p>
  {#each nets as z, i (z.id)}
    {@const l = live(z.id)}
    {@const clash = conflictsOf(d, 'zerotier', z.name)}
    <div class="net stack" role="group" aria-label="ZeroTier {z.name}">
      <div class="spread"><h3>{z.name} <span class="soft numbers">{z.id}</span></h3><button class="button danger" onclick={() => leave(i)}>{t.zerotier.remove}</button></div>
      <p class="row"><span class="state" role="status"><span class="dot" class:up={l?.state === 'up'} class:down={l?.state === 'left'}></span>{l ? t.zerotier.states[l.state] : t.zerotier.notApplied}</span>
        {#if l?.address}<span class="soft numbers">{t.zerotier.address} {l.address}</span>{/if}</p>
      {#if l?.state === 'left'}<p class="note bad" role="alert">{l.problem}</p>{:else if l?.problem}<p class="note warn">{l.problem}</p>{/if}
      {#if clash.length}<div class="note bad" role="alert"><ul>{#each clash as c (c)}<li>{c}</li>{/each}</ul></div>{/if}
      <Field label={t.zerotier.range} error={badRange(z.range) ? t.zerotier.badRange : ''}>{#snippet children(a)}<input {...a} value={z.range} onchange={(e) => change(i, { range: e.currentTarget.value.trim() })} spellcheck="false" />{/snippet}</Field>
      <Check toggle label={t.zerotier.manage} hint={t.zerotier.manageHint} checked={!!z.manage} onchange={(manage) => change(i, { manage })} />
      <fieldset><legend>{t.zerotier.networks}</legend><p class="soft small">{t.zerotier.networksHint}</p>
        {#each d.networks as n (n.name)}<Check label={n.name} hint={n.address} checked={!!z.networks?.includes(n.name)} onchange={(on) => change(i, { networks: on ? [...(z.networks ?? []), n.name] : (z.networks ?? []).filter((x) => x !== n.name) })} />{/each}</fieldset>
    </div>
  {/each}
  <form class="stack join" onsubmit={join} aria-label={t.zerotier.join}>
    <h3>{t.zerotier.join}</h3>
    <Field label={t.zerotier.id} hint={t.zerotier.idHint} error={errors.id}>{#snippet children(a)}<input {...a} bind:value={id} spellcheck="false" autocapitalize="none" autocomplete="off" />{/snippet}</Field>
    <Field label={t.zerotier.name} hint={t.zerotier.nameHint} error={errors.name}>{#snippet children(a)}<input {...a} bind:value={name} placeholder={nextName()} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
    <Field label={t.zerotier.range} hint={t.zerotier.rangeHint} error={errors.range}>{#snippet children(a)}<input {...a} bind:value={range} placeholder={free} spellcheck="false" />{/snippet}</Field>
    <div><button class="button primary">{t.zerotier.add}</button></div>
  </form>
</section>
<style>
  .pad { padding: 18px; } legend { font-weight: 500; padding: 0; } fieldset p { margin-bottom: 6px; }
  h3 { font-size: 1em; font-weight: 500; margin: 0; } dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 18px; } dt { color: var(--soft); }
  .net, .join { border-top: 1px solid var(--line); padding-top: 14px; }
</style>
