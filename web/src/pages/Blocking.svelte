<script lang="ts">
  // DNS blocking: which networks block, with which lists, and what was blocked.
  import { app } from '../lib/app.svelte.ts'
  import { message } from '../lib/api.ts'
  import { BIG, dns, isName, tidy } from '../lib/dns.svelte.ts'
  import { label } from '../lib/edit.ts'
  import type { Blocking, BlockingNetwork } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import BlockingStatus from '../ui/BlockingStatus.svelte'
  import Check from '../ui/Check.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'

  $effect(() => dns.watch())
  const d = $derived(app.draft!)
  const b = $derived<Blocking>(d.dns.blocking ?? {})
  const lists = $derived(b.lists ?? [])
  const s = $derived(dns.status)
  const presets = $derived(s?.presets ?? [])
  const snap = (): Blocking => $state.snapshot(d.dns.blocking ?? {}) as Blocking
  function set(next: Blocking) {
    const x = tidy(next)
    if (x) d.dns.blocking = x
    else delete d.dns.blocking
  }
  const net = (name: string) => b.networks?.find((n) => n.network === name)
  /** Its DNS questions go to a VPN's server. */
  const viaVpn = (name: string) => d.rules.some((r) => r.network === name && !r.dest && !r.source && !r.protocol && d.vpns.some((v) => v.name === r.via))

  function block(name: string, on: boolean) {
    const x = snap()
    if (!on) return set({ ...x, networks: (x.networks ?? []).filter((n) => n.network !== name) })
    // The first network gets the light list, which breaks almost nothing.
    if (!x.lists?.length) x.lists = [{ name: 'hagezi_light', preset: 'hagezi_light' }]
    set({ ...x, networks: [...(x.networks ?? []), { network: name, lists: x.lists.map((l) => l.name) }] })
  }
  function change(name: string, c: Partial<BlockingNetwork>) {
    const x = snap()
    set({ ...x, networks: (x.networks ?? []).map((n) => (n.network === name ? { ...n, ...c } : n)) })
  }
  function useList(name: string, list: string, on: boolean) {
    const now = net(name)?.lists ?? []
    change(name, { lists: on ? [...now, list] : now.filter((l) => l !== list) })
  }
  /** A new list goes to every network that blocks; one that goes leaves them all. */
  function addList(l: { name: string; preset?: string; url?: string }) {
    const x = snap()
    set({ ...x, lists: [...(x.lists ?? []), l], networks: (x.networks ?? []).map((n) => ({ ...n, lists: [...(n.lists ?? []), l.name] })) })
  }
  function removeList(name: string) {
    const x = snap()
    set({ ...x, lists: (x.lists ?? []).filter((l) => l.name !== name), networks: (x.networks ?? []).map((n) => ({ ...n, lists: (n.lists ?? []).filter((l) => l !== name) })) })
  }
  const preset = (name: string) => lists.find((l) => l.preset === name)
  function usePreset(name: string, on: boolean) {
    if (!on) return removeList(preset(name)!.name)
    addList({ name: lists.some((l) => l.name === name) ? `${name}_2`.slice(0, 24) : name, preset: name })
  }
  const users = (list: string) => (b.networks ?? []).filter((n) => n.lists?.includes(list)).map((n) => n.network)
  const report = (list: string) => s?.lists.find((l) => l.name === list)
  const day = (x?: string) => (x ? new Date(x).toLocaleString([], { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '')

  // Your own lists on the web.
  let own = $state({ name: '', url: '' })
  let ownErrors = $state<{ name?: string; url?: string }>({})
  function addOwn(e: SubmitEvent) {
    e.preventDefault()
    const name = own.name.trim(), url = own.url.trim()
    ownErrors = {
      ...(!label.test(name) ? { name: t.errors.name } : lists.some((l) => l.name === name) ? { name: t.errors.taken } : {}),
      ...(!/^https?:\/\/[^\s/@]+(\/\S*)?$/.test(url) ? { url: t.blocking.badUrl } : {}),
    }
    if (Object.keys(ownErrors).length) return
    addList({ name, url })
    own = { name: '', url: '' }
  }

  // The allowed and blocked names, as text that may be half typed.
  const entries = (v: string) => v.split(/[\s,]+/).map((x) => x.toLowerCase().replace(/\.$/, '')).filter(Boolean)
  const allow = $derived(b.allow ?? []), mine = $derived(b.block ?? [])
  // svelte-ignore state_referenced_locally
  let allowText = $state(allow.join('\n'))
  // svelte-ignore state_referenced_locally
  let blockText = $state(mine.join('\n'))
  $effect(() => { const now = allow.join('\n'); if (entries(allowText).join('\n') !== now) allowText = now })
  $effect(() => { const now = mine.join('\n'); if (entries(blockText).join('\n') !== now) blockText = now })
  const badAllow = $derived(entries(allowText).find((x) => !isName(x)))
  const badBlock = $derived(entries(blockText).find((x) => !isName(x)))
  const unique = (v: string[]) => [...new Set(v)]
  let problem = $state('')
  async function update() {
    try { problem = ''; await dns.update() } catch (e) { problem = message(e) }
  }
</script>
<Page title={t.blocking.title} intro={t.blocking.intro}>
  <BlockingStatus full />

  <section class="card pad stack" aria-labelledby="nets">
    <div><h2 id="nets">{t.blocking.networks}</h2><p class="soft small">{t.blocking.networksHint}</p></div>
    {#each d.networks as n (n.name)}{@const x = net(n.name)}
      <div class="net">
        <Check toggle label={t.blocking.blocks(n.name)} checked={!!x} onchange={(on) => block(n.name, on)} />
        {#if x}
          {#if viaVpn(n.name)}<p class="note warn small">{t.blocking.viaVpn}</p>{/if}
          {#if lists.length}<fieldset><legend class="small soft">{t.blocking.lists}</legend><div class="row wrap">
            {#each lists as l (l.name)}<Check label={l.name} checked={!!x.lists?.includes(l.name)} onchange={(on) => useList(n.name, l.name, on)} />{/each}
          </div></fieldset>{:else if !mine.length}<p class="small warn">{t.blocking.noLists}</p>{/if}
          <Check label={t.blocking.force} hint={t.blocking.forceHint} checked={!!x.force} onchange={(on) => change(n.name, { force: on })} />
          <Check label={t.blocking.bypass} hint={t.blocking.bypassHint} checked={!!x.block_bypass} onchange={(on) => change(n.name, { block_bypass: on })} />
        {/if}
      </div>
    {/each}
  </section>

  <section class="card pad stack" aria-labelledby="lists">
    <div class="spread"><div><h2 id="lists">{t.blocking.lists}</h2><p class="soft small">{t.blocking.listsHint}</p></div>
      {#if s?.on}<button class="button" onclick={update}>{t.blocking.update}</button>{/if}</div>
    {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
    <fieldset class="stack"><legend><h3>{t.blocking.presets}</h3></legend>
      {#each presets as p (p.name)}{@const l = preset(p.name)}{@const st = l && report(l.name)}
        <div>
          <Check label={p.title} hint="{p.about} {t.blocking.about(p.names)}. {t.blocking.license(p.license)}." checked={!!l} onchange={(on) => usePreset(p.name, on)} />
          {#if p.names >= BIG}<p class="small warn in">{t.blocking.big}</p>{/if}
          {#if l}<p class="small soft in">{st?.entries ? t.blocking.entries(st.entries) : st?.problem ? t.blocking.none : t.blocking.notYet}{#if st?.updated}, {t.blocking.updated(day(st.updated))}{/if} · {t.blocking.usedBy}: {users(l.name).join(', ') || t.blocking.unused}</p>
            {#if st?.error}<p class="small warn in">{t.blocking.failed(st.error)}</p>{/if}{#if st?.problem}<p class="small warn in">{t.blocking.idle(st.problem)}</p>{/if}{/if}
        </div>
      {/each}
    </fieldset>
    <div class="stack"><h3>{t.blocking.own}</h3><p class="soft small">{t.blocking.ownHint}</p>
      {#each lists.filter((l) => l.url) as l (l.name)}{@const st = report(l.name)}
        <div class="spread own"><div><strong>{l.name}</strong> <span class="soft small mono">{l.url}</span>
          <p class="small soft">{st?.entries ? t.blocking.entries(st.entries) : st?.problem ? t.blocking.none : t.blocking.notYet}{#if st?.updated}, {t.blocking.updated(day(st.updated))}{/if} · {t.blocking.usedBy}: {users(l.name).join(', ') || t.blocking.unused}</p>
          {#if st?.error}<p class="small warn">{t.blocking.failed(st.error)}</p>{/if}{#if st?.problem}<p class="small warn">{t.blocking.idle(st.problem)}</p>{/if}</div>
          <button class="button danger" onclick={() => removeList(l.name)} aria-label="{t.act.remove}: {l.name}">{t.act.remove}</button></div>
      {/each}
      <form class="add" onsubmit={addOwn} novalidate>
        <Field label={t.blocking.name} error={ownErrors.name}>{#snippet children(a)}<input {...a} bind:value={own.name} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
        <Field label={t.blocking.url} error={ownErrors.url}>{#snippet children(a)}<input {...a} bind:value={own.url} type="url" spellcheck="false" autocapitalize="none" placeholder="https://" />{/snippet}</Field>
        <button class="button" type="submit">{t.blocking.add}</button>
      </form>
    </div>
  </section>

  <section class="card pad two">
    <Field label={t.blocking.allowList} hint={t.blocking.allowHint} error={badAllow ? t.blocking.badName(badAllow) : ''}>{#snippet children(a)}<textarea {...a} value={allowText} rows="5" spellcheck="false"
      oninput={(e) => { allowText = e.currentTarget.value; if (!badAllow) set({ ...snap(), allow: unique(entries(allowText)) }) }}></textarea>{/snippet}</Field>
    <Field label={t.blocking.blockList} hint={t.blocking.blockHint} error={badBlock ? t.blocking.badName(badBlock) : ''}>{#snippet children(a)}<textarea {...a} value={blockText} rows="5" spellcheck="false"
      oninput={(e) => { blockText = e.currentTarget.value; if (!badBlock) set({ ...snap(), block: unique(entries(blockText)) }) }}></textarea>{/snippet}</Field>
  </section>
</Page>
<style>
  .pad { padding: 18px; } legend { padding: 0; } h3 { font-size: 1em; }
  .net { display: grid; gap: 6px; padding-top: 12px; border-top: 1px solid var(--line); }
  .net:first-of-type { border-top: 0; padding-top: 0; }
  .wrap { flex-wrap: wrap; gap: 4px 18px; } .in { padding-left: 27px; }
  .own { align-items: flex-start; } .mono { overflow-wrap: anywhere; }
  .add { display: grid; grid-template-columns: minmax(120px, 200px) 1fr auto; gap: 12px; align-items: end; }
  .two { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 300px), 1fr)); gap: 18px; }
  @media (max-width: 640px) { .add { grid-template-columns: 1fr; } }
</style>
