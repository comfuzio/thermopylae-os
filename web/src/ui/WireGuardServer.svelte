<script lang="ts">
  // One WireGuard server: your own devices reach home from anywhere. Each
  // device's file comes from the router, as a QR code and as a download.
  import { get, message } from '../lib/api.ts'
  import { sayWho } from '../lib/country.ts'
  import { app } from '../lib/app.svelte.ts'
  import { sayReach } from '../lib/diff.ts'
  import { isService, nameOf, serverIn } from '../lib/edit.ts'
  import { ago, bytes } from '../lib/format.ts'
  import { badWgRange, nextPeerAddress } from '../lib/ip.ts'
  import { qr, qrPath } from '../lib/qr.ts'
  import { conflictsOf } from '../lib/ranges.ts'
  import type { Peer, WireGuard } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Add from './Add.svelte'
  import Advanced from './Advanced.svelte'
  import Check from './Check.svelte'
  import Editor from './Editor.svelte'
  import Field from './Field.svelte'
  let { at }: { at: number } = $props()
  const d = $derived(app.draft!)
  const w = $derived(d.wireguard![at]!)
  const others = $derived(d.wireguard!.filter((_, i) => i !== at))
  const peers = $derived(w.peers ?? [])
  const range = $derived(w.range ?? '')
  /** This server as the router runs it now, perhaps under another name. */
  const now = $derived(serverIn(w, app.base?.wireguard))
  const wans = $derived(d.wans.filter((x) => !isService(x) || w.wans?.includes(nameOf(x))))
  const live = $derived(now && app.status?.wireguard?.find((x) => x.name === now.name))
  const netbird = $derived(d.packages.some((p) => p.name === 'netbird'))

  function remove() {
    if (!confirm(t.wg.removeAsk(w.name))) return
    if (others.length) d.wireguard = others
    else delete d.wireguard
  }
  /** Empty settings are left out, so that nothing looks changed. */
  function set(change: Partial<WireGuard>) {
    const x = { ...$state.snapshot(w), ...change } as WireGuard
    for (const k of ['host', 'range', 'range6'] as const) if (!x[k]) delete x[k]
    if (!x.port) delete x.port
    if (!x.wans?.length) delete x.wans
    for (const k of ['off', 'quiet'] as const) if (!x[k]) delete x[k]
    d.wireguard![at] = x
  }
  const nameProblem = $derived(!/^[a-z0-9][a-z0-9-]{0,10}$/.test(w.name) ? t.wg.badServer : others.some((x) => x.name === w.name) ? t.errors.taken : '')
  const badPort = $derived(w?.port !== undefined && (!Number.isInteger(w.port) || w.port < 1 || w.port > 65535))
  const sharing = $derived(others.find((x) => (x.port ?? 51820) === (w.port ?? 51820))?.name)
  const portClash = $derived(netbird && (w.port ?? 51820) === 51820 ? t.wg.netbird : sharing !== undefined ? t.wg.portTaken(sharing) : '')
  const badHost = $derived(!!w?.host && !/^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$/.test(w.host) && !/^[0-9a-f:]+$/i.test(w.host))
  const rangeProblem = $derived(w?.range && badWgRange(w.range) ? t.wg.badRange : w ? conflictsOf(d, 'wgserver', w.name).join(' ') : '')
  const badRange6 = $derived(!!w?.range6 && !/^f[cd][0-9a-f]{2}(:[0-9a-f]{1,4}){0,3}::\/64$/i.test(w.range6))

  // Whether a device is on the router already: then its file is there.
  const applied = (p: Peer) => !!p.public_key && !!now?.peers?.some((x) => x.public_key === p.public_key && x.name === p.name)
  const peerStatus = (name: string) => live?.peers.find((p) => p.name === name)
  const seen = (name: string) => peerStatus(name)?.seen ?? 0
  const connected = (name: string) => Date.now() / 1000 - seen(name) < 180

  let f = $state<{ p: Peer; index: number } | null>(null)
  let errors = $state<Record<string, string>>({})
  let file = $state<{ name: string; text: string; note?: string } | null>(null), problem = $state(''), loading = $state(false)
  function open(p: Peer | null, index = -1) {
    errors = {}; file = null; problem = ''
    f = { p: p ? $state.snapshot(p) as Peer : { name: '', reach: 'all' }, index }
    if (p && applied(p)) void fetchFile(p.name)
  }
  async function fetchFile(name: string) {
    loading = true
    try { file = await get(`/api/wireguard/${encodeURIComponent(now!.name)}/${encodeURIComponent(name)}`) } catch (e) { problem = message(e) } finally { loading = false }
  }
  const code = $derived(file && /^PrivateKey = /m.test(file.text) ? qr(file.text) : null)
  const download = $derived(file ? URL.createObjectURL(new Blob([file.text], { type: 'text/plain' })) : '')
  $effect(() => { const u = download; return () => { if (u) URL.revokeObjectURL(u) } })

  function save(): boolean {
    const { p, index } = f!
    const rest = peers.filter((_, i) => i !== index)
    errors = {}
    if (!/^[a-z0-9][a-z0-9_-]{0,23}$/.test(p.name)) errors.name = t.wg.nameHint
    else if (rest.some((x) => x.name === p.name)) errors.name = t.errors.taken
    if (p.reach === 'networks' && !p.networks?.length) errors.networks = t.wg.needNets
    if (Object.keys(errors).length) return false
    const next: Peer = { ...p, ...(p.reach === 'networks' ? {} : { networks: undefined }) }
    if (!next.networks) delete next.networks
    next.address ||= nextPeerAddress(range, rest.map((x) => x.address ?? ''))
    const all = [...peers]
    if (index < 0) all.push(next)
    else all[index] = next
    set({ peers: all })
    return true
  }
</script>
<section class="card" aria-label={t.wg.titled(w.name)}>
  <div class="head spread">
    <div><h2>{t.wg.titled(w.name)}</h2>
      {#if at === 0}<p class="soft small">{t.wg.intro}</p>{/if}
      {#if live && !live.off && !w.off}<p class="small" class:soft={!live.flood} class:flood={live.flood}>{live.flood ? t.wg.flood : live.strangers ? t.wg.knocks(live.strangers) : t.wg.quietPort}</p>{/if}</div>
    <Add label={t.wg.add} onclick={() => open(null)} />
  </div>
    {#if peers.length}<table class="table">
      <thead><tr><th>{t.wg.name}</th><th>{t.wg.status}</th><th>{t.wg.address}</th><th>{t.wg.reach}</th></tr></thead>
      <tbody>{#each peers as p, i (p.public_key ?? p.name)}<tr class="open" onclick={() => open(p, i)}>
        <td><button class="link">{p.name}</button></td>
        <td data-label={t.wg.status}>{#if p.off || w.off}<span class="state"><span class="dot"></span>{t.wg.deviceOff}</span>{:else if !applied(p)}<span class="soft">{t.wg.fresh}</span>{:else}<span class="state"><span class="dot" class:up={connected(p.name)}></span>{connected(p.name) ? t.wg.connected : seen(p.name) ? t.wg.seen(ago(new Date(seen(p.name) * 1000).toISOString())) : t.wg.notConnected}</span>{' '}{#if (peerStatus(p.name)?.rx ?? 0) + (peerStatus(p.name)?.tx ?? 0) > 0}<span class="soft small numbers">{t.wg.traffic(bytes(peerStatus(p.name)!.tx ?? 0), bytes(peerStatus(p.name)!.rx ?? 0))}</span>{/if}{/if}</td>
        <td data-label={t.wg.address}>{p.address ?? ''}</td><td data-label={t.wg.reach}>{sayReach(p)}</td>
      </tr>{/each}</tbody></table>
    {:else}<p class="empty">{t.wg.empty}</p>{/if}
    <div class="pad stack">
      <Check toggle label={t.wg.serverOn} hint={t.wg.serverOnHint} checked={!w.off} onchange={(on) => set({ off: !on })} />
      <Field label={t.wg.host} hint={t.wg.hostHint} error={badHost ? t.wg.badHost : ''}>{#snippet children(a)}<input {...a} value={w.host ?? ''} oninput={(e) => set({ host: e.currentTarget.value.trim().toLowerCase() })} placeholder="home.example.eu" spellcheck="false" autocapitalize="none" />{/snippet}</Field>
      <p>{t.countries.who}: {sayWho(w.countries)}. <a href="/settings/countries">{t.wg.changeCountries}</a></p>
      <Advanced open={!!nameProblem || badPort || !!portClash || !!rangeProblem || badRange6}>
        <Field label={t.wg.serverName} hint={t.wg.badServer} error={nameProblem}>{#snippet children(a)}<input {...a} value={w.name} oninput={(e) => set({ name: e.currentTarget.value.trim().toLowerCase() })} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
        <Field label={t.wg.port} hint={t.wg.portHint} error={badPort ? t.errors.number(1, 65535) : portClash}>{#snippet children(a)}<input {...a} value={w.port ?? ''} placeholder="51820" inputmode="numeric" oninput={(e) => set({ port: e.currentTarget.value.trim() ? Number(e.currentTarget.value) : 0 })} />{/snippet}</Field>
        <Field label={t.wg.range} hint={t.wg.rangeHint} error={rangeProblem}>{#snippet children(a)}<input {...a} value={w.range ?? ''} placeholder={t.automatic} oninput={(e) => set({ range: e.currentTarget.value.trim() })} spellcheck="false" />{/snippet}</Field>
        <Field label={t.wg.range6} hint={t.wg.range6Hint} error={badRange6 ? t.wg.badRange6 : ''}>{#snippet children(a)}<input {...a} value={w.range6 ?? ''} placeholder={at ? t.automatic : 'fd3c:9e4b:1a07::/64'} oninput={(e) => set({ range6: e.currentTarget.value.trim().toLowerCase() })} spellcheck="false" />{/snippet}</Field>
        {#if wans.length > 1 || w.wans}<fieldset><legend>{t.wg.wans}</legend><p class="small soft">{t.wg.wansHint}</p>
          {#each wans as x (nameOf(x))}<Check label={nameOf(x)} checked={!!w.wans?.includes(nameOf(x))} onchange={(on) => set({ wans: on ? [...(w.wans ?? []), nameOf(x)] : (w.wans ?? []).filter((n) => n !== nameOf(x)) })} />{/each}
        </fieldset>{/if}
        <Check toggle label={t.wg.newPlace} hint={t.wg.newPlaceHint} checked={!w.quiet} onchange={(on) => set({ quiet: !on })} />
        <div><button class="button danger" onclick={remove}>{t.wg.remove}</button></div>
      </Advanced>
    </div>
</section>
{#if f}
  <Editor title={f.index < 0 ? t.wg.add : t.diff.peer(f.p.name)} onclose={() => (f = null)} onsave={save}
    onremove={f.index < 0 ? undefined : () => set({ peers: peers.filter((_, i) => i !== f!.index) })}>
    {#if f.index >= 0}
      <div class="file" role="group" aria-label={t.wg.file}>
        <h3>{t.wg.file}</h3>
        {#if !applied(f.p)}<p class="soft">{t.wg.first}</p>
        {:else if loading}<p class="soft">{t.wg.loading}</p>
        {:else if problem}<p class="note bad" role="alert">{problem}</p>
        {:else if file}
          {#if file.note}<p class="note warn">{file.note}</p>{/if}
          {#if code}<svg class="qr" viewBox="0 0 {code.length + 8} {code.length + 8}" role="img" aria-label={t.wg.scan} shape-rendering="crispEdges"><rect width="100%" height="100%" fill="#fff" /><path d={qrPath(code)} fill="#000" /></svg><p class="small soft">{t.wg.scan}</p>
          {:else if /^PrivateKey = /m.test(file.text)}<p class="soft">{t.wg.noQR}</p>
          {:else}<p class="soft">{t.wg.ownKey}</p>{/if}
          <a class="button" href={download} download={file.name}>{t.wg.download}</a>
          <p class="small soft">{t.wg.secret}</p>
        {/if}
      </div>
    {/if}
    <Field label={t.wg.name} hint={t.wg.nameHint} error={errors.name}>{#snippet children(a)}<input {...a} bind:value={f!.p.name} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
    <label class="toggle"><input type="checkbox" role="switch" checked={!f.p.off} onchange={(e) => (f!.p.off = !e.currentTarget.checked)} /><span><span class="on">{t.wg.on}</span><span class="soft small">{t.wg.onHint}</span></span></label>
    <fieldset><legend>{t.wg.reach}</legend>
      {#each ['router', 'networks', 'all'] as const as k (k)}<Check type="radio" label={t.wg.reachChoice[k][0]} hint={t.wg.reachChoice[k][1]} value={k} bind:group={f.p.reach as string} />{/each}
    </fieldset>
    {#if f.p.reach === 'networks'}<fieldset><legend>{t.wg.networks}</legend>{#if errors.networks}<p class="small bad" role="alert">{errors.networks}</p>{/if}
      {#each d.networks as n (n.name)}<Check label={n.name} hint={n.address} checked={!!f.p.networks?.includes(n.name)} onchange={(on) => (f!.p.networks = on ? [...(f!.p.networks ?? []), n.name] : (f!.p.networks ?? []).filter((x) => x !== n.name))} />{/each}
    </fieldset>{/if}
  </Editor>
{/if}
<style>
  .head { padding: 16px 14px 6px; align-items: flex-start; gap: 12px; } .head p { margin-top: 4px; } .flood { color: var(--warn); }
  .pad { padding: 14px; } legend { font-weight: 500; padding: 0; }
  .file { display: grid; gap: 10px; justify-items: start; } h3 { font-size: 1em; font-weight: 500; margin: 0; }
  .qr { width: min(100%, 280px); height: auto; border: 1px solid var(--line); border-radius: 8px; }
  .toggle { display: flex; gap: 10px; align-items: start; cursor: pointer; } .toggle input { margin-top: 2px; } .toggle .on { display: block; font-weight: 500; }
</style>
