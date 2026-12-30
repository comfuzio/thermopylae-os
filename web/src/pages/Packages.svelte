<script lang="ts">
  import { get, message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { older, removePackage, setPackage } from '../lib/edit.ts'
  import { conflictsOf, freeTailnet, uses } from '../lib/ranges.ts'
  import type { Package, Packages } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Page from '../ui/Page.svelte'
  import CrowdSecCard from '../ui/CrowdSec.svelte'
  import ZabbixCard from '../ui/Zabbix.svelte'
  import BeszelCard from '../ui/Beszel.svelte'
  const d = $derived(app.draft!)
  let all = $state<Packages | null>(null), problem = $state('')
  // What to put into the draft once it has arrived.
  let wanted = $state<Record<string, boolean>>({})
  const planned = (p: Package) => d.packages.find((x) => x.name === p.name)?.version ?? ''
  const busy = $derived(!!all && (all.refresh.busy || all.packages.some((p) => p.fetch.busy)))

  async function load() {
    try {
      all = await get<Packages>('/api/packages', 30)
      for (const p of all.packages) {
        if (!wanted[p.name] || p.fetch.busy) continue
        wanted[p.name] = false
        if (!p.fetch.error && p.latest && p.versions.includes(p.latest)) setPackage(d, p.name, p.latest)
      }
    } catch (e) { problem = message(e) }
  }
  async function act(path: string, name: string) {
    problem = ''
    try { await post(path, { name }); await load() } catch (e) { problem = message(e); wanted[name] = false }
  }
  function install(p: Package) {
    if (!p.latest || !p.versions.includes(p.latest)) { wanted[p.name] = true; void act('/api/packages/fetch', p.name) }
    else setPackage(d, p.name, p.latest)
  }
  /** What uses the addresses of a VPN: without this, only applying would tell. */
  const clash = (name: string) => name === 'tailscale' || name === 'netbird' ? conflictsOf(d, name) : []
  const part = $derived(freeTailnet(uses(d)))
  function wipe(p: Package) { if (confirm(t.packages.wipeAsk(p.title))) void act('/api/packages/wipe', p.name) }

  $effect(() => { void app.status?.gen; void load() })
  $effect(() => {
    if (!busy) return
    const timer = setInterval(() => void load(), 1000)
    return () => clearInterval(timer)
  })
  let asked = false
  $effect(() => { if (all?.supported && !all.development && !asked) { asked = true; void act('/api/packages/fetch', 'index') } })
</script>
<Page title={t.packages.title} intro={t.packages.intro}>
  {#snippet action()}{#if all?.supported && !all.development}<button class="button" disabled={busy} onclick={() => act('/api/packages/fetch', 'index')}>{all.refresh.busy ? t.packages.checking : t.packages.check}</button>{/if}{/snippet}
  {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
  {#if !all}<p class="empty" role="status">{t.loading}</p>
  {:else if !all.supported}<p class="card empty">{t.packages.unsupported}</p>
  {:else}
    {#if all.development}<p class="note warn" role="status">{t.packages.development}</p>
    {:else if all.refresh.error}<p class="note warn" role="status">{all.refresh.error}</p>{/if}
    {#each all.packages as p (p.name)}{@const plan = planned(p)}{@const loading = p.fetch.busy}
      <section class="card pad stack" aria-label={p.title}>
        <div class="spread">
          <div><h2>{p.title}</h2><p class="soft">{p.about}</p></div>
          <div class="row">
            {#if plan !== p.version}<span class="tag blue">{t.packages.planned}</span>{:else if p.version && p.latest && older(p.version, p.latest)}<span class="tag warn">{t.packages.newer}</span>{/if}
            <span class="state"><span class="dot" class:up={!!p.version && !p.problem} class:down={!!p.problem}></span>{p.version ? t.packages.installed(p.version) : t.packages.not}</span>
          </div>
        </div>
        {#if p.problem}<p class="note bad" role="alert">{t.packages.problem(p.problem)}</p>{/if}
        {#if p.unsafe.includes(p.version)}<p class="note bad" role="alert">{t.packages.unsafe(p.version)}</p>{/if}
        <dl>
          <dt>{t.packages.talks}</dt><dd>{p.service}</dd>
          <dt>{t.packages.memory}</dt><dd>{t.packages.memoryNow(p.memory_mb, all.free_mb)}</dd>
          {#if p.size}<dt>{t.packages.size}</dt><dd>{t.packages.mb(p.size)}</dd>{/if}
          <dt>{t.packages.license}</dt><dd>{p.license}</dd>
        </dl>
        {#if !p.version && all.free_mb < p.memory_mb * 4}<p class="note warn">{t.packages.tight}</p>{/if}
        {#if loading}<p role="status" class="soft">{p.fetch.size ? t.packages.loading(p.fetch.done ?? 0, p.fetch.size) : t.packages.preparing}</p><progress max={p.fetch.size || undefined} value={p.fetch.size ? p.fetch.done : undefined} aria-label={p.title}></progress>
        {:else if p.fetch.error}<p class="note bad" role="alert">{p.fetch.error}</p>{/if}
        {#if !plan && !p.latest && !all.development}<p class="note">{t.packages.unknown}</p>{/if}
        {#if plan && clash(p.name).length}<div class="note bad stack" role="alert"><p>{t.packages.clash}</p>{#each clash(p.name) as c (c)}<p>{c}</p>{/each}
          {#if p.name === 'tailscale' && part}<p>{t.tailscale.free(part)}</p><div><button class="button" onclick={() => (d.tailscale = { ...d.tailscale, range: part })}>{t.tailscale.useFree(part)}</button></div>
          {:else}<div><a class="button" href="/vpn">{t.packages.clashSettings}</a></div>{/if}</div>
        {:else if plan && plan !== p.version}<p class="note" role="status">{t.packages.ready}{#if p.latest && older(plan, p.latest)} {t.packages.old(plan)}{/if}</p>{/if}
        <div class="row">
          {#if !plan}<button class="button primary" disabled={loading || !p.latest} onclick={() => install(p)}>{t.packages.install}</button>
          {:else if p.latest && older(plan, p.latest)}<button class="button primary" disabled={loading} onclick={() => install(p)}>{t.packages.update(p.latest)}</button>{/if}
          {#if plan}{#each p.versions.filter((v) => older(v, plan) && !p.unsafe.includes(v)) as v (v)}<button class="button" onclick={() => setPackage(d, p.name, v)}>{t.packages.back(v)}</button>{/each}
            <button class="button danger" onclick={() => removePackage(d, p.name)}>{t.packages.remove}</button>
            {#if p.name === 'suricata'}<a class="button" href="/security">{t.packages.settings}</a>{:else if p.name !== 'crowdsec' && p.name !== 'zabbix' && p.name !== 'beszel'}<a class="button" href="/vpn">{t.packages.settings}</a>{/if}{/if}
        </div>
        {#if !p.version && !plan && p.data}<div class="note spread"><span>{t.packages.data}</span><button class="button danger" onclick={() => wipe(p)}>{t.packages.wipe}</button></div>{/if}
      </section>
      {#if p.name === 'crowdsec' && plan}<CrowdSecCard />{:else if p.name === 'zabbix' && plan}<ZabbixCard />{:else if p.name === 'beszel' && plan}<BeszelCard />{/if}
    {/each}
    <p class="soft small">{all.checked ? t.packages.checked(all.checked) : t.packages.never}</p>
  {/if}
</Page>
<style>
  .pad { padding: 18px; } progress { width: 100%; accent-color: var(--accent); }
  dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 18px; overflow-wrap: anywhere; } dt { color: var(--soft); }
</style>
