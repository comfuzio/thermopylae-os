<script lang="ts">
  // Controllers of access points and switches. SPDX-License-Identifier: AGPL-3.0-or-later
  import { app } from '../lib/app.svelte.ts'
  import { message, post } from '../lib/api.ts'
  import { containerOf, controllerOf, pageOf, programs, removeController, setController, wanted, type Kind } from '../lib/controllers.ts'
  import { vlans } from '../lib/edit.ts'
  import { bytes } from '../lib/format.ts'
  import { Poll } from '../lib/poll.svelte.ts'
  import type { Load } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Check from '../ui/Check.svelte'
  import Dialog from '../ui/Dialog.svelte'
  import Page from '../ui/Page.svelte'
  const T = t.controllers
  const d = $derived(app.draft!)
  const nets = $derived(vlans(d).map((n) => n.name))
  const load = new Poll<Load>(() => '/api/load?hours=1')
  $effect(() => load.watch(60))
  /** All containers together get half of the memory, as in containers.slice. */
  const most = $derived((load.value?.now.memory_total ?? 0) / 2)
  const tight = $derived(!!d.controllers.length && most > 0 && wanted(d) * 2 ** 20 > most)

  // Each form follows the settings until something is typed.
  let typed = $state<Partial<Record<Kind, string[]>>>({}), errors = $state<Partial<Record<Kind, string>>>({})
  let removing = $state<Kind | null>(null), installing = $state<string | null>(null), problem = $state('')
  const usual = $derived(d.networks.filter((n) => n.management && n.kind !== 'containers').map((n) => n.name))
  const chosen = (k: Kind) => typed[k] ?? controllerOf(d, k)?.networks ?? usual
  function save(e: SubmitEvent, k: Kind) {
    e.preventDefault()
    const want = nets.filter((n) => chosen(k).includes(n))
    errors[k] = !want.length ? T.noNetwork : setController(d, k, want) ? '' : T.noAddress
    if (!errors[k]) delete typed[k]
  }
  function stateOf(k: Kind) {
    const s = app.status?.controllers?.find((x) => x.kind === k), x = containerOf(d, k)
    const c = app.status?.containers?.list.find((y) => y.name === x?.name)
    return { s, state: !s || !c ? 'planned' as const : c.state === 'off' ? 'off' as const : s.working ? 'working' as const : c.state === 'failed' ? 'failed' as const : 'starting' as const }
  }
  async function install() {
    const name = installing!
    installing = null; problem = ''
    try { await post('/api/containers/unifi', { name }) } catch (e) { problem = message(e) }
  }
</script>
<Page title={T.title} intro={T.intro}>
  {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
  {#if tight}<p class="note warn">{T.tight(bytes(wanted(d) * 2 ** 20), bytes(most))}</p>{/if}
  <details class="card pad" open={!d.controllers.length}><summary><h2>{T.how}</h2></summary>
    <ol>{#each T.steps as s (s)}<li>{s}</li>{/each}</ol><p>{T.stuck}</p></details>
  {#each programs as p (p.kind)}
    {@const now = controllerOf(d, p.kind)}{@const { s, state } = stateOf(p.kind)}
    <form class="card pad stack" onsubmit={(e) => save(e, p.kind)} novalidate aria-labelledby="c-{p.kind}">
      <div><h2 id="c-{p.kind}">{T.names[p.kind]}</h2><p class="soft small">{T.about[p.kind]} {T.memory(bytes((containerOf(d, p.kind)?.memory_mb ?? p.memory) * 2 ** 20))}
        <a href={p.source} target="_blank" rel="noreferrer">{T.source}</a></p></div>
      {#if now}
        <p role="status"><span class="state"><span class="dot" class:up={state === 'working'} class:down={state === 'failed'}></span>{T.states[state]}</span>{#if state === 'working' && s?.version}<span class="soft">&nbsp;· {T.version(s.version)}</span>{/if}</p>
        {#if state === 'working'}<div><a class="button" href={pageOf(d, p.kind)} target="_blank" rel="noreferrer">{T.open}</a><p class="soft small">{T.openHint}</p></div>{/if}
        {#if p.kind === 'unifi' && state === 'working' || s?.installing}
          {#if s?.installing}<p role="status">{T.installing}</p>
          {:else}<div><button type="button" class="button" onclick={() => (installing = now.container)}>{T.newest}</button>
            <p class="soft small">{s?.installed ? T.results[s.installed.result](s.installed.text ?? '') : T.newestHint}</p></div>{/if}
        {/if}
      {/if}
      <fieldset><legend>{T.networks}</legend><p class="soft small">{T.networksHint}</p>
        {#each nets as n (n)}<Check label={n} checked={chosen(p.kind).includes(n)} onchange={(on) => (typed[p.kind] = on ? [...chosen(p.kind), n] : chosen(p.kind).filter((x) => x !== n))} />{/each}
        {#each d.networks.filter((n) => !n.dhcp && n.kind !== 'containers' && chosen(p.kind).includes(n.name)) as n (n.name)}<p class="soft small">{T.noDHCP(n.name)}</p>{/each}
        {#if errors[p.kind]}<p class="bad small" role="alert">{errors[p.kind]}</p>{/if}
      </fieldset>
      <div class="row"><button class="button primary" disabled={!!now && !typed[p.kind]}>{now ? T.save : T.make(T.names[p.kind])}</button>
        {#if now}<button type="button" class="button danger" onclick={() => (removing = p.kind)}>{T.remove(T.names[p.kind])}</button>{/if}</div>
      {#if now}<p class="soft small">{T.container(now.container)}</p>{/if}
    </form>
  {/each}
  <section class="card pad stack" aria-labelledby="know"><h2 id="know">{T.know}</h2><ul>{#each T.notes as n (n)}<li>{n}</li>{/each}</ul></section>
</Page>
{#if removing}
  <Dialog title={T.remove(T.names[removing])} onclose={() => (removing = null)}>
    <p>{T.removeAsk}</p>
    {#snippet footer()}<button class="button" onclick={() => (removing = null)}>{t.act.cancel}</button><button class="button danger" onclick={() => { delete typed[removing!]; removeController(d, removing!); removing = null }}>{T.remove(T.names[removing!])}</button>{/snippet}
  </Dialog>
{/if}
{#if installing}
  <Dialog title={T.newest} onclose={() => (installing = null)}>
    {#each T.newestAsk as x (x)}<p>{x}</p>{/each}
    {#snippet footer()}<button class="button" onclick={() => (installing = null)}>{t.act.cancel}</button><button class="button primary" onclick={install}>{T.newest}</button>{/snippet}
  </Dialog>
{/if}
<style>
  .pad { padding: 18px; } ul { margin: 0; padding-left: 20px; display: grid; gap: 6px; } legend { font-weight: 500; padding: 0; margin-bottom: 4px; }
  summary { cursor: pointer; } summary h2 { display: inline; } details p { margin: 12px 0 0; } ol { margin: 12px 0 0; padding-left: 20px; display: grid; gap: 6px; }
</style>
