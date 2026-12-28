<script lang="ts">
  import { onMount } from 'svelte'
  import { get } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { inNetwork, inVPN, keyed, nameOf, oneAtATime, online, vpnKey } from '../lib/devices.ts'
  import { sayExit, sayReach } from '../lib/diff.ts'
  import { exitOf } from '../lib/edit.ts'
  import { ago, bytes, exact } from '../lib/format.ts'
  import type { VPNDevices } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Copy from '../ui/Copy.svelte'
  import Dialog from '../ui/Dialog.svelte'
  import Page from '../ui/Page.svelte'
  // "network:home" or "vpn:zerotier:family"; '' is everything.
  let search = $state(''), only = $state('')
  let chosen = $state<{ client: string } | { vpn: string; device: string } | null>(null)

  let vpns = $state.raw<VPNDevices[]>([])
  const load = oneAtATime(() => get<VPNDevices[]>('/api/vpn-devices', 20).then((l) => { vpns = l }).catch(() => {})) // asked again soon
  onMount(() => {
    const every = setInterval(() => { if (!document.hidden && app.live) void load() }, 10_000)
    return () => clearInterval(every)
  })
  // At first, and after a change of the configuration.
  $effect(() => { if (app.status?.gen) void load(true) })

  const title = (g: VPNDevices) => (g.name ? `${t.devices.kinds[g.kind]}: ${g.name}` : t.devices.kinds[g.kind]!)
  const networks = $derived((app.base?.networks ?? []).filter((n) => !only || only === `network:${n.name}`)
    .map((n) => ({ ...n, total: app.clients.filter((c) => c.network === n.name), shown: inNetwork(app.clients, n.name, search.trim(), app.base?.containers) }))
    .filter((n) => n.shown.length || !search.trim()))
  const groups = $derived(vpns.filter((g) => !only || only === `vpn:${vpnKey(g)}`).map((g) => ({ g, shown: inVPN(g, title(g), search.trim()) })).filter((x) => x.shown.length || !search.trim()))

  const c = $derived(chosen && 'client' in chosen ? app.clients.find((x) => x.ip === (chosen as { client: string }).client) : undefined)
  const inside = $derived(chosen && 'vpn' in chosen ? vpns.find((g) => vpnKey(g) === (chosen as { vpn: string }).vpn) : undefined)
  const v = $derived(inside && keyed(inside.devices).find((x) => x.key === (chosen as { device: string }).device))
  const peer = $derived(inside?.kind === 'wireguard' ? app.base?.wireguard?.find((w) => w.name === inside!.name)?.peers?.find((p) => p.name === v?.name) : undefined)
  const label = (name: string) => name || t.devices.unknown
</script>
<Page title={t.devices.title}>
  <div class="row">
    <label class="hidden" for="search">{t.devices.search}</label><input id="search" class="search" type="search" placeholder={t.devices.search} bind:value={search} />
    <label class="hidden" for="net">{t.devices.network}</label><select id="net" class="net" bind:value={only}><option value="">{t.devices.all}</option>
      <optgroup label={t.devices.networks}>{#each app.base?.networks ?? [] as n (n.name)}<option value="network:{n.name}">{n.name}</option>{/each}</optgroup>
      {#if vpns.length}<optgroup label={t.devices.vpns}>{#each vpns as g (vpnKey(g))}<option value="vpn:{vpnKey(g)}">{title(g)}</option>{/each}</optgroup>{/if}</select>
  </div>
  {#each networks as n (n.name)}
    <section class="card" aria-label={n.name}>
      <div class="spread head"><div class="row"><h2>{n.name}</h2><span class="tag">{n.kind === 'containers' ? t.devices.containers : t.devices.vlan(n.vlan)}</span><span class="soft small"><Copy text={n.address.split('/')[0]!} more="/{n.address.split('/')[1]}" what={t.devices.router} /></span></div><span class="soft small numbers">{t.devices.count(n.total.length, n.total.filter((x) => x.port).length)}</span></div>
      {#if n.shown.length}
        <table class="table">
          <thead><tr><th class="name">{t.devices.name}</th><th>{t.devices.ip}</th><th>{t.devices.macShort}</th><th class="port">{t.devices.port}</th><th class="seen">{t.devices.seen}</th></tr></thead>
          <tbody>
            {#each n.shown as x (x.ip)}
              <tr class="open" onclick={() => (chosen = { client: x.ip })}>
                <td><span class="row"><span class="dot" class:up={x.port}></span><button class="link">{label(nameOf(x, app.base?.containers))}</button>{#if x.you}<span class="tag blue">{t.devices.you}</span>{/if}</span></td>
                <td data-label={t.devices.ip}><Copy text={x.ip} /></td><td data-label={t.devices.macShort}><Copy text={x.mac} /></td><td data-label={t.devices.port}>{x.port || '–'}</td>
                <td data-label={t.devices.seen}><time datetime={x.last_seen} title={exact(x.last_seen)}>{ago(x.last_seen)}</time></td>
              </tr>
            {/each}
          </tbody>
        </table>
      {:else}<p class="none soft">{t.devices.none}</p>{/if}
    </section>
  {/each}
  {#each groups as { g, shown } (vpnKey(g))}
    <section class="card" aria-label={title(g)}>
      <div class="spread head"><div class="row"><h2>{title(g)}</h2><span class="tag blue">VPN</span></div>{#if g.up && !g.problem}<span class="soft small numbers">{t.devices.count(g.devices.length, g.devices.filter(online).length)}</span>{/if}</div>
      {#if g.problem}<p class="none warn">{t.devices.vpnProblem} {g.problem}</p>{:else if !g.up}<p class="none soft">{t.devices.vpnDown}</p>{/if}
      {#if shown.length}
        <table class="table">
          <thead><tr><th class="name">{t.devices.name}</th><th>{t.devices.ip}</th><th>{g.kind === 'zerotier' ? t.devices.macShort : t.devices.traffic}</th><th class="port">{t.devices.way}</th><th class="seen">{t.devices.seen}</th></tr></thead>
          <tbody>
            {#each shown as x (x.key)}
              <tr class="open" onclick={() => (chosen = { vpn: vpnKey(g), device: x.key })}>
                <td><span class="row"><span class="dot" class:up={online(x)}></span><button class="link">{label(x.name ?? '')}</button>{#if x.state === 'off' || x.state === 'idle'}<span class="tag">{t.devices.states[x.state]}</span>{/if}</span></td>
                <td data-label={t.devices.ip}>{#if x.addresses[0]}<Copy text={x.addresses[0]} />{:else}–{/if}</td>
                {#if g.kind === 'zerotier'}<td data-label={t.devices.macShort}>{#if x.mac}<Copy text={x.mac} />{:else}–{/if}</td>{:else}<td data-label={t.devices.traffic} class="numbers">{x.rx || x.tx ? t.wg.traffic(bytes(x.tx ?? 0), bytes(x.rx ?? 0)) : '–'}</td>{/if}
                <td data-label={t.devices.way}>{online(x) && x.way ? t.devices[x.way] : '–'}</td>
                <td data-label={t.devices.seen}>{#if x.seen}<time datetime={x.seen} title={exact(x.seen)}>{ago(x.seen)}</time>{:else}–{/if}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      {:else if g.up && !g.problem}<p class="none soft">{t.devices.none}</p>{/if}
      {#if g.kind === 'zerotier' && g.up}<p class="none soft small">{t.devices.only}</p>{/if}
    </section>
  {/each}
  {#if !networks.length && !groups.length}<p class="card empty">{t.devices.empty}</p>{/if}
</Page>
{#if c}
  <Dialog side title={label(nameOf(c, app.base?.containers))} onclose={() => (chosen = null)}>
    <dl>
      <dt>{t.devices.status}</dt><dd><span class="state"><span class="dot" class:up={c.port}></span>{c.port ? t.devices.connected : t.devices.quiet}</span></dd>
      <dt>{t.devices.ip}</dt><dd><Copy text={c.ip} /></dd>
      {#if c.ipv6?.length}<dt>{t.devices.ipv6}</dt><dd class="many">{#each c.ipv6 as a (a)}<Copy text={a} />{/each}</dd>{/if}
      <dt>{t.devices.mac}</dt><dd><Copy text={c.mac} /></dd>
      <dt>{t.devices.network}</dt><dd>{c.network}</dd>
      <dt>{t.devices.port}</dt><dd>{c.port || '–'}</dd>
      {#if app.base}<dt>{t.devices.via}</dt><dd>{sayExit(exitOf(app.base, c.network))}</dd>{/if}
      <dt>{t.devices.seen}</dt><dd>{exact(c.last_seen)}</dd>
    </dl>
  </Dialog>
{:else if v && inside}
  <Dialog side title={label(v.name ?? '')} onclose={() => (chosen = null)}>
    <dl>
      <dt>VPN</dt><dd>{title(inside)}</dd>
      <dt>{t.devices.status}</dt><dd><span class="state"><span class="dot" class:up={online(v)}></span>{t.devices.states[v.state]}</span></dd>
      <dt>{v.addresses.length > 1 ? t.devices.addresses : t.devices.address}</dt><dd class="many">{#each v.addresses as a (a)}<Copy text={a} />{:else}–{/each}</dd>
      {#if v.mac}<dt>{t.devices.mac}</dt><dd><Copy text={v.mac} /></dd>{/if}
      {#if v.id}<dt>{t.devices.id}</dt><dd><Copy text={v.id} /></dd>{/if}
      <dt>{t.devices.seen}</dt><dd>{v.seen ? exact(v.seen) : t.devices.never}</dd>
      {#if v.way}<dt>{t.devices.way}</dt><dd>{t.devices[v.way]}{#if v.relay} <span class="soft">({v.relay})</span>{/if}</dd>{/if}
      {#if v.from}<dt>{t.devices.from}</dt><dd><Copy text={v.from} /></dd>{/if}
      {#if v.latency_ms}<dt>{t.devices.latency}</dt><dd>{v.latency_ms.toFixed(v.latency_ms < 10 ? 1 : 0)} ms</dd>{/if}
      {#if v.rx || v.tx}<dt>{t.devices.down}</dt><dd>{bytes(v.tx ?? 0)}</dd><dt>{t.devices.up}</dt><dd>{bytes(v.rx ?? 0)}</dd>{/if}
      {#if peer}<dt>{t.devices.mayReach}</dt><dd>{sayReach(peer)}</dd>{/if}
      {#if v.networks?.length}<dt>{t.devices.behind}</dt><dd>{v.networks.join(', ')}</dd>{/if}
      {#if v.owner}<dt>{t.devices.owner}</dt><dd>{v.owner}</dd>{/if}
      {#if v.os}<dt>{t.devices.os}</dt><dd>{v.os}</dd>{/if}
      {#if v.version}<dt>{t.devices.version}</dt><dd>{v.version}</dd>{/if}
      {#if v.added}<dt>{t.devices.added}</dt><dd>{exact(v.added)}</dd>{/if}
      {#if v.expires}<dt>{t.devices.expires}</dt><dd>{exact(v.expires)}</dd>{/if}
    </dl>
  </Dialog>
{/if}
<style>
  .search { max-width: 280px; } .net { width: auto !important; max-width: 100%; }
  .card { min-width: 0; } .head { padding: 12px 14px; border-bottom: 1px solid var(--line); } .none { padding: 12px 14px; }
  .table { table-layout: fixed; } .name { width: 28%; } .port { width: 14%; } .seen { width: 16%; }
  dl { display: grid; grid-template-columns: minmax(auto, 40%) 1fr; gap: 12px 20px; align-items: baseline; } dt { color: var(--soft); } dd { min-width: 0; overflow-wrap: anywhere; }
  .many { display: grid; gap: 10px; justify-items: start; }
  @media (max-width: 640px) { .table td { align-items: center; } .search { max-width: none; } .net { width: 100% !important; } }
</style>
