<script lang="ts">
  // The cache for downloads of games. SPDX-License-Identifier: AGPL-3.0-or-later
  import { app } from '../lib/app.svelte.ts'
  import { disks } from '../lib/disks.svelte.ts'
  import { vlans } from '../lib/edit.ts'
  import { bytes, exact } from '../lib/format.ts'
  import { host } from '../lib/ip.ts'
  import { cacheOf, choiceOf, choices, preloaders, removeCache, sensible, services, setCache, title } from '../lib/games.ts'
  import { t } from '../texts.ts'
  import Check from '../ui/Check.svelte'
  import Dialog from '../ui/Dialog.svelte'
  import Disks from '../ui/Disks.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'
  import Preloads from '../ui/Preloads.svelte'
  const T = t.cache
  const d = $derived(app.draft!)
  const now = $derived(cacheOf(d))
  const s = $derived(app.status?.game_cache)
  const arm = $derived(!!app.status?.arch && app.status.arch !== 'amd64')
  const nets = $derived(vlans(d).map((n) => n.name))
  const size = (name: string) => { const k = d.disks.find((x) => x.name === name); return (k && disks.size(k)) || app.status?.disks?.find((x) => x.name === name)?.size || 0 }
  /** What fits, or 0 if the router does not know. */
  const room = (name: string) => (name ? size(name) && sensible(size(name)) : Math.floor(((app.status?.containers?.storage_limit ?? 0) / 2 ** 30) * 0.7))

  // The form follows the settings until something is typed.
  let form = $state({ disk: '', gb: '', networks: [] as string[], services: [] as string[], which: 'all', preload: [] as string[], daily: false, at: '04:00' })
  let typed = $state(false), errors = $state<{ gb?: string; networks?: string; services?: string }>({}), asking = $state(false)
  $effect(() => {
    if (typed) return
    const disk = now ? now.disk : (d.disks[0]?.name ?? '')
    form = { disk, gb: String((now?.gb ?? room(disk)) || 50), networks: now?.networks ?? d.networks.filter((n) => n.management && n.kind !== 'containers').map((n) => n.name), services: now?.services ?? [], which: choiceOf(now?.services ?? []), preload: now?.preload ?? [], daily: !!now?.at, at: now?.at || '04:00' }
  })
  const toggle = (list: string[], x: string, on: boolean) => { typed = true; return on ? [...list, x] : list.filter((y) => y !== x) }
  function pickDisk(name: string) { typed = true; form.disk = name; form.gb = String(room(name) || 50) }
  function save(e: SubmitEvent) {
    e.preventDefault()
    const gb = Number(form.gb), most = room(form.disk) ? Math.floor(room(form.disk) / (form.disk ? 0.9 : 0.7)) : 1_000_000
    const wanted = form.which === 'some' ? services.map((x) => x[0]).filter((n) => form.services.includes(n)) : (choices.find((x) => x[0] === form.which)?.[1] ?? [])
    errors = {
      ...(!Number.isInteger(gb) || gb < 10 || gb > most ? { gb: t.errors.number(10, most) } : {}),
      ...(!form.networks.length ? { networks: T.noNetwork } : {}),
      ...(form.which === 'some' && !form.services.length ? { services: T.noService } : {}),
    }
    if (Object.keys(errors).length) return
    // In the order of the page, so that the same choice is the same setting.
    setCache(d, { disk: form.disk, gb, networks: nets.filter((n) => form.networks.includes(n)), services: wanted, preload: preloaders.filter((n) => form.preload.includes(n) && can(n)), at: form.daily ? form.at : '' })
    typed = false
  }
  /** Only what the cache keeps can be loaded ahead. */
  const can = (n: string) => form.which === 'all' || (form.which === 'some' ? form.services : (choices.find((x) => x[0] === form.which)?.[1] ?? [])).includes(n)
  const x = $derived(d.containers.find((y) => y.name === d.game_cache?.container))
  const routers = $derived(d.networks.filter((n) => (now ? now.networks : form.networks).includes(n.name)).map((n) => `${n.name}: ${host(n.address)}`))
  /** The settings on this page are the ones that run. */
  const live = $derived(!!app.status?.game_cache && !!app.base?.game_cache?.preload?.from.length)
  const saying = $derived(!s ? T.planned : s.working ? T.works : s.problem === 'disk' ? T.noDisk : s.problem === 'names' ? T.noNames : T.starting)
  const rows = $derived(Object.entries(s?.traffic ?? {}).map(([name, x]) => ({ name: name === 'other' ? T.other : title(name), ...x })).sort((a, b) => b.hit + b.miss - a.hit - a.miss))
  const share = (x: { hit: number; miss: number }) => `${Math.round((100 * x.hit) / Math.max(1, x.hit + x.miss))} %`
</script>
<Page title={T.title} intro={T.intro}>
  {#if arm}<p class="note warn">{T.arm}</p>{/if}
  {#if disks.list?.some((x) => x.asks)}<p class="note">{t.disks.waits} <button class="link" onclick={() => document.getElementById('disks')?.scrollIntoView({ behavior: 'smooth' })}>{t.disks.decide}</button></p>{/if}
  {#if now}
    <section class="card pad stack" aria-label={t.containers.state}>
      <p role="status"><span class="state"><span class="dot" class:up={s?.working} class:down={s && !s.working}></span>{saying}</span></p>
      {#if rows.length}
        <table class="table"><thead><tr><th>{T.service}</th><th>{T.saved}</th><th>{T.loaded}</th><th>{T.share}</th></tr></thead>
          <tbody>{#each rows as r (r.name)}<tr><td>{r.name}</td><td data-label={T.saved} class="numbers">{bytes(r.hit)}</td><td data-label={T.loaded} class="numbers">{bytes(r.miss)}</td><td data-label={T.share} class="numbers">{share(r)}</td></tr>{/each}</tbody></table>
        {#if s?.since}<p class="soft small">{T.since(exact(s.since))}</p>{/if}
      {:else if s?.working}<p class="soft small">{T.nothing}</p>{/if}
      <p class="soft small">{T.container(d.game_cache!.container)}</p>
    </section>
  {/if}
  {#if live && now?.preload.length}<Preloads />{/if}
  {#if !arm || now}
    <details class="card pad" open={!now}><summary><h2>{T.how}</h2></summary>
      <ol>{#each T.steps as s (s)}<li>{s}</li>{/each}</ol>
      <h3>{T.main}</h3>
      <p>{T.mainText}</p>
      {#if routers.length}<p class="small">{T.mainAddress} <strong>{routers.join(', ')}</strong></p>{/if}
      <ul>{#each T.mainNotes as n (n)}<li>{n}</li>{/each}</ul>
      <h3>{T.test}</h3>
      <p>{T.testText(x?.address ?? '')}</p><p><code>nslookup lancache.steamcontent.com</code></p>
    </details>
    <form class="card pad stack" onsubmit={save} novalidate>
      <Field label={T.where} hint={form.disk ? '' : T.smallHint}>{#snippet children(a)}<select {...a} value={form.disk} onchange={(e) => pickDisk(e.currentTarget.value)}>
        {#each d.disks as k (k.name)}<option value={k.name}>{T.disk(k.name, size(k.name) ? bytes(size(k.name)) : '')}</option>{/each}<option value="">{T.own}</option>
      </select>{/snippet}</Field>
      <Field label={T.size} hint={T.sizeHint} error={errors.gb}>{#snippet children(a)}<input {...a} bind:value={form.gb} oninput={() => (typed = true)} inputmode="numeric" />{/snippet}</Field>
      <fieldset><legend>{T.networks}</legend><p class="soft small">{T.networksHint}</p>
        {#each nets as n (n)}<Check label={n} checked={form.networks.includes(n)} onchange={(on) => (form.networks = toggle(form.networks, n, on))} />{/each}
        {#if errors.networks}<p class="bad small" role="alert">{errors.networks}</p>{/if}
      </fieldset>
      <fieldset><legend>{T.which}</legend>
        <Check type="radio" value="all" label={T.every} hint={T.everyHint(services.length)} bind:group={form.which} onpick={() => (typed = true)} />
        {#each choices as [name] (name)}<Check type="radio" value={name} label={T.choices[name]} hint={T.choiceHints[name]} bind:group={form.which} onpick={() => (typed = true)} />{/each}
        <Check type="radio" value="some" label={T.some} bind:group={form.which} onpick={() => (typed = true)} />
        {#if form.which === 'some'}<div class="games">{#each services as [name, label] (name)}<Check {label} checked={form.services.includes(name)} onchange={(on) => (form.services = toggle(form.services, name, on))} />{/each}</div>{/if}
        {#if errors.services}<p class="bad small" role="alert">{errors.services}</p>{/if}
        <p class="soft small">{T.notAll}</p>
      </fieldset>
      <fieldset><legend>{T.ahead.title}</legend><p class="soft small">{T.ahead.about}</p>
        {#each preloaders.filter(can) as n (n)}<Check label={title(n)} checked={form.preload.includes(n)} onchange={(on) => (form.preload = toggle(form.preload, n, on))} />{:else}<p class="soft small">{T.ahead.cannot}</p>{/each}
        {#if form.preload.some(can)}<div class="row daily"><Check label={T.ahead.daily} checked={form.daily} onchange={(on) => { typed = true; form.daily = on }} />
          {#if form.daily}<input type="time" aria-label={T.ahead.at} required bind:value={form.at} oninput={() => (typed = true)} />{/if}</div>{/if}
      </fieldset>
      <div class="row"><button class="button primary" disabled={!!now && !typed}>{now ? T.save : T.make}</button>
        {#if now}<button type="button" class="button danger" onclick={() => (asking = true)}>{T.remove}</button>{/if}</div>
    </form>
    <Disks />
    <section class="card pad stack" aria-labelledby="know"><h2 id="know">{T.know}</h2><ul>{#each T.notes as n (n)}<li>{n}</li>{/each}</ul></section>
  {/if}
</Page>
{#if asking}
  <Dialog title={T.remove} onclose={() => (asking = false)}>
    <p>{T.removeAsk}</p>
    {#snippet footer()}<button class="button" onclick={() => (asking = false)}>{t.act.cancel}</button><button class="button danger" onclick={() => { removeCache(d); typed = false; asking = false }}>{T.remove}</button>{/snippet}
  </Dialog>
{/if}
<style>
  .pad { padding: 18px; } ul { margin: 0; padding-left: 20px; display: grid; gap: 6px; } legend { font-weight: 500; padding: 0; margin-bottom: 4px; }
  summary { cursor: pointer; } summary h2 { display: inline; } details h3 { font-size: 1em; margin: 16px 0 4px; } details p { margin: 4px 0; } ol { margin: 12px 0 0; padding-left: 20px; display: grid; gap: 6px; } .daily { flex-wrap: wrap; }
  .games { display: grid; grid-template-columns: repeat(auto-fill, minmax(190px, 1fr)); gap: 2px 16px; padding: 6px 0 0 26px; }
</style>
