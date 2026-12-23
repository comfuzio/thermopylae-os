<script lang="ts">
  import { message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { sayExit } from '../lib/diff.ts'
  import { exitOf, isService, freePath, isReserved, nameOf, networksVia, portName, sendNetwork, usesOfExit } from '../lib/edit.ts'
  import { conflictsOf } from '../lib/ranges.ts'
  import type { VPN } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Add from '../ui/Add.svelte'
  import Advanced from '../ui/Advanced.svelte'
  import Check from '../ui/Check.svelte'
  import Dialog from '../ui/Dialog.svelte'
  import Editor from '../ui/Editor.svelte'
  import Field from '../ui/Field.svelte'
  import Icon from '../ui/Icon.svelte'
  import NetBird from '../ui/NetBird.svelte'
  import Page from '../ui/Page.svelte'
  import State from '../ui/State.svelte'
  import Tailscale from '../ui/Tailscale.svelte'
  import ZeroTier from '../ui/ZeroTier.svelte'
  import WireGuardServers from '../ui/WireGuardServers.svelte'
  const d = $derived(app.draft!)
  const has = (name: string) => d.packages.some((p) => p.name === name)
  const meshes = ['tailscale', 'netbird', 'zerotier'] as const
  const live = (name: string) => app.status?.vpns.find((v) => v.name === name)
  const broken = $derived(d.vpns.filter((v) => live(v.name)?.up === false && app.base && networksVia(app.base, v.name).length))

  // Adding one: the key exists only in this form and in the draft, never on disk.
  let adding = $state(false), name = $state(''), text = $state(''), problem = $state(''), nameProblem = $state(''), busy = $state(false), over = $state(false)
  async function take(file?: File) {
    over = false
    if (!file) return
    if (file.size > 64 * 1024) { problem = t.vpn.tooLarge; return }
    text = await file.text()
    problem = ''
    name ||= file.name.replace(/\.[^.]*$/, '').toLowerCase().replace(/[^a-z0-9_-]+/g, '-').replace(/^[^a-z]+/, '').slice(0, 12).replace(/-+$/, '')
  }
  async function read(e: SubmitEvent) {
    e.preventDefault()
    const taken = [...d.ports.map((p) => p.name), ...d.vpns.map((v) => v.name), ...d.groups.map((g) => g.name)]
    nameProblem = !portName.test(name) ? t.errors.portName : isReserved(name) ? t.errors.reserved : taken.includes(name) ? t.errors.taken : ''
    if (nameProblem) return
    busy = true
    try {
      const a = await post<{ vpn: VPN; notes: string[] }>('/api/vpn/parse', { name, text })
      closeAdd()
      open({ ...a.vpn, path: freePath(d) }, a.notes)
    } catch (x) { problem = message(x) } finally { busy = false }
  }
  function closeAdd() { adding = false; name = text = problem = nameProblem = '' }

  let f = $state<{ v: VPN; fresh: boolean; notes: string[]; nets: string[]; mtu: string } | null>(null)
  let errors = $state<Record<string, string>>({})
  function open(v: VPN, notes: string[] | null = null) {
    errors = {}
    f = { v: { dns: '', via: '', ...$state.snapshot(v) }, fresh: !!notes, notes: notes ?? [], nets: networksVia(d, v.name), mtu: String(v.mtu ?? 1420) }
  }
  const leaving = $derived(f ? networksVia(d, f.v.name).filter((n) => !f!.nets.includes(n)) : [])
  /** Addresses of the tunnel that something else on the router uses, too. */
  const clash = $derived(f ? conflictsOf({ ...d, vpns: [...d.vpns.filter((x) => x.name !== f!.v.name), f.v] }, 'vpn', f.v.name) : [])
  const others = $derived(f ? usesOfExit({ ...d, rules: d.rules.filter((r) => !networksVia(d, f!.v.name).includes(r.network ?? '')) }, f.v.name) : [])
  function save(): boolean {
    const { v, fresh, nets, mtu } = f!
    errors = Number(mtu) >= 1280 && Number(mtu) <= 1500 ? {} : { mtu: t.errors.number(1280, 1500) }
    if (errors.mtu) return false
    const { via, dns, ...rest } = v
    const next: VPN = { ...$state.snapshot(rest) as VPN, mtu: Number(mtu), ...(via ? { via } : {}), ...(dns ? { dns } : {}) }
    if (fresh) d.vpns.push(next)
    else d.vpns[d.vpns.findIndex((x) => x.name === v.name)] = next
    const before = networksVia(d, v.name)
    for (const n of before) if (!nets.includes(n)) sendNetwork(d, n, null)
    for (const n of nets) if (!before.includes(n)) sendNetwork(d, n, v.name)
    return true
  }
</script>
<Page title={t.vpn.title} intro={t.vpn.intro}>
  {#snippet action()}<Add label={t.vpn.add} onclick={() => (adding = true)} />{/snippet}
  {#each broken as v (v.name)}<p class="note warn" role="status">{t.vpn.offline(networksVia(app.base!, v.name).join(', '))}</p>{/each}
  {#each d.vpns.flatMap((v) => conflictsOf(d, 'vpn', v.name)) as c (c)}<p class="note bad" role="alert">{c}</p>{/each}
  <div class="card">
    <h2>{t.vpn.providers}</h2>
    {#if d.vpns.length}<table class="table">
      <thead><tr><th>{t.vpn.name}</th><th>{t.vpn.status}</th><th>{t.vpn.server}</th><th>{t.vpn.networks}</th></tr></thead>
      <tbody>{#each d.vpns as v (v.name)}<tr class="open" onclick={() => open(v)}>
        <td><button class="link">{v.name}</button></td><td data-label={t.vpn.status}><State up={live(v.name)?.up} /></td><td data-label={t.vpn.server}>{v.endpoint}</td><td data-label={t.vpn.networks}>{networksVia(d, v.name).join(', ') || t.vpn.none}</td>
      </tr>{/each}</tbody></table>
    {:else}<p class="empty">{t.vpn.empty}</p>{/if}
  </div>
  <WireGuardServers />
  {#if has('tailscale')}<Tailscale />{/if}
  {#if has('netbird')}<NetBird />{/if}
  {#if has('zerotier')}<ZeroTier />{/if}
  {#if app.status?.system && meshes.some((n) => !has(n))}<p class="soft small">{t.vpn.more(meshes.filter((n) => !has(n)).map((n) => t[n].title).join(t.vpn.or))} <a href="/settings/packages">{t.nav.packages}</a></p>{/if}
</Page>
{#if adding}
  <Dialog side title={t.vpn.add} onclose={closeAdd}>
    <form id="add-vpn" class="stack" onsubmit={read} novalidate>
      <div class="drop" class:over role="group" ondragover={(e) => { e.preventDefault(); over = true }} ondragleave={() => (over = false)} ondrop={(e) => { e.preventDefault(); void take(e.dataTransfer?.files[0]) }}>
        <label class="button">{t.vpn.choose}<input type="file" accept=".conf,.txt" class="hidden" onchange={(e) => { void take(e.currentTarget.files?.[0]); e.currentTarget.value = '' }} /></label>
        <span class="soft small">{t.vpn.drop}</span>
      </div>
      <Field label={t.vpn.text} error={problem}>{#snippet children(a)}<textarea {...a} bind:value={text} rows="9" spellcheck="false" autocomplete="off" placeholder={'[Interface]\n…'}></textarea>{/snippet}</Field>
      <Field label={t.vpn.name} hint={t.vpn.nameHint} error={nameProblem}>{#snippet children(a)}<input {...a} bind:value={name} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
    </form>
    {#snippet footer()}<button class="button" onclick={closeAdd}>{t.act.cancel}</button><button class="button primary" form="add-vpn" disabled={busy || !text.trim()}>{t.vpn.read}</button>{/snippet}
  </Dialog>
{/if}
{#if f}
  <Editor title={t.diff.vpn(f.v.name)} onclose={() => (f = null)} onsave={save} uses={f.fresh ? [] : [...networksVia(d, f.v.name).map((n) => t.uses.network(n)), ...others]}
    onremove={f.fresh ? undefined : () => { d.vpns = d.vpns.filter((v) => v.name !== f!.v.name) }}>
    {#if clash.length}<div class="note bad" role="alert"><strong>{t.vpn.clash}</strong><ul>{#each clash as c (c)}<li>{c}</li>{/each}</ul></div>{/if}
    {#if f.notes.length}<div class="note"><strong>{t.vpn.notes}</strong><ul>{#each f.notes as n (n)}<li>{n}</li>{/each}</ul></div>{/if}
    <fieldset><legend>{t.vpn.networks}</legend><p class="soft small">{t.vpn.networksHint}</p>
      {#each d.networks as n (n.name)}{@const via = exitOf(d, n.name)}
        <Check label={n.name} checked={f.nets.includes(n.name)} hint={f.nets.includes(n.name) && via !== 'default' && via !== f.v.name ? t.vpn.replaces(n.name, sayExit(via)) : ''}
          onchange={(on) => (f!.nets = on ? [...f!.nets, n.name] : f!.nets.filter((x) => x !== n.name))} />
      {/each}</fieldset>
    {#if leaving.length}<p class="note warn" role="status">{t.vpn.leaving(leaving.join(', '))}</p>{/if}
    {#if f.nets.length}<p class="note row kill"><Icon name="lock" /> <span>{t.vpn.kill}</span></p>{/if}
    <Advanced open={!!errors.mtu}>
      <dl><dt>{t.vpn.server}</dt><dd>{f.v.endpoint}</dd><dt>{t.vpn.address}</dt><dd>{f.v.address}</dd><dt>{t.vpn.address6}</dt><dd>{f.v.address6 || t.vpn.no6}</dd><dt>{t.vpn.dns}</dt><dd>{f.v.dns || t.diff.none}</dd></dl>
      <Field label={t.vpn.via}>{#snippet children(a)}<select {...a} bind:value={f!.v.via}><option value="">{t.vpn.viaAuto}</option>{#each d.wans.filter((w) => !isService(w)) as w (nameOf(w))}<option>{nameOf(w)}</option>{/each}</select>{/snippet}</Field>
      <Field label={t.vpn.mtu} error={errors.mtu}>{#snippet children(a)}<input {...a} bind:value={f!.mtu} inputmode="numeric" />{/snippet}</Field>
    </Advanced>
  </Editor>
{/if}
<style>
  .card h2 { padding: 16px 14px 6px; }
  .drop { display: grid; justify-items: center; gap: 8px; padding: 22px; border: 1.5px dashed var(--line-strong); border-radius: 10px; } .over { background: var(--accent-soft); border-color: var(--accent); }
  .drop label:focus-within { outline: 2px solid var(--accent); outline-offset: 2px; }
  legend { font-weight: 500; padding: 0; } fieldset p { margin-bottom: 6px; } .kill { flex-wrap: nowrap; }
  dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 18px; overflow-wrap: anywhere; } dt { color: var(--soft); } ul { padding-left: 18px; }
</style>
