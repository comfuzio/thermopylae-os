<script lang="ts">
  // Addresses from a provider: which there are, how a Proxmox host passes them on
  // to this router, and what arrives for each.
  import { get, message } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { extras, isService, nameOf, usedExtras, usesOfAddress } from '../lib/edit.ts'
  import { ago, bytes, exact } from '../lib/format.ts'
  import { host as bare, parseIP } from '../lib/ip.ts'
  import { interfaces, notPublic, parseBlocks, routes, rows, shared, wan, watched, type Plan, type Way } from '../lib/subnet.ts'
  import type { SubnetsStatus } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import AddressUse from './AddressUse.svelte'
  import Check from './Check.svelte'
  import Copy from './Copy.svelte'
  import Field from './Field.svelte'
  const T = t.subnets
  const d = $derived(app.draft!)
  const lines = $derived(d.wans.filter((w) => !isService(w)))
  // What the router watches already is where this begins.
  const known = app.base?.wans.find((w) => w.subnets?.length)
  let text = $state(app.base?.wans.flatMap((w) => w.subnets ?? []).join('\n') ?? '')
  let way = $state<string>('routed'), host = $state(known?.address?.endsWith('/32') ? known.gateway ?? '' : ''), gateway = $state(''), port = $state('')
  let line = $state(known ? nameOf(known) : ''), some = $state(false)

  const parsed = $derived(parseBlocks(text))
  const ok = (x: string) => parseIP(x.trim()) !== null
  const plan = $derived<Plan>({ way: way as Way, host: host.trim(), gateway: gateway.trim(), port: port.trim(), blocks: parsed.blocks })
  const list = $derived(rows(plan)), usable = $derived(list.filter((r) => r.role === 'free' || r.role === 'router').length)
  const odd = $derived([...new Set(parsed.blocks.map((b) => notPublic(b.first)).filter((x) => x !== ''))])
  const inBlock = $derived(way !== 'line' || (ok(gateway) && ok(host) && [gateway, host].every((x) => list.some((r) => r.ip === x.trim()))))
  const ready = $derived(ok(host) && ok(gateway) && (way !== 'line' || (parsed.blocks.length > 0 && inBlock)))
  const net = $derived(wan(plan))
  const target = $derived(lines.find((w) => nameOf(w) === line) ?? lines[0])
  const want = $derived(watched(plan))
  const watching = $derived(!!target && want.length > 0 && want.join() === (target.subnets ?? []).join())
  // Taking away an address that something uses would leave that without one.
  const inUse = $derived(d.wans.flatMap((w) => usedExtras(d, w)))
  const can = $derived(new Set(watching ? extras(target) : []))
  let open = $state('')
  const losing = $derived(watching ? [] : inUse.filter((a) => !list.some((r) => r.ip === a) || !target || !usedExtras(d, target).includes(a)))
  const purpose = (a: string) => { const u = usesOfAddress(d, target!, a); return [...u.forwards.map((f) => T.forwardsTo(`${f.protocol.toUpperCase()} ${f.port}`, f.to)), ...(u.from.length ? [T.out(u.from.join(', '))] : [])].join('; ') }
  function watch() {
    // Each address is watched once: it moves here from another connection.
    for (const w of d.wans) if (w !== target && w.subnets) { w.subnets = w.subnets.filter((x) => !want.includes(x)); if (!w.subnets.length) delete w.subnets }
    target!.subnets = [...want]
  }
  function unwatch() { for (const w of d.wans) delete w.subnets }

  let status = $state.raw<SubnetsStatus | null>(null), before: SubnetsStatus | null = null, at = 0, rate = $state.raw<Record<string, number>>({}), lost = $state('')
  const on = $derived(!!app.base?.wans.some((w) => w.subnets?.length))
  async function load() {
    try {
      const now = await get<SubnetsStatus>('/api/subnets', 10), time = Date.now(), s = (time - at) / 1000
      rate = before && before.since === now.since ? Object.fromEntries(now.addresses.map((x) => [x.address, Math.max(0, x.packets - (before!.addresses.find((o) => o.address === x.address)?.packets ?? 0)) / s])) : {}
      before = status = now; at = time; lost = ''
    } catch (e) { lost = message(e) }
  }
  $effect(() => {
    if (!on) { status = null; before = null; return }
    void load()
    const timer = setInterval(() => { if (!document.hidden) void load() }, 3000)
    return () => clearInterval(timer)
  })
  const arrived = $derived(new Map((status?.addresses ?? []).map((x) => [x.address, x])))
  const shown = $derived(some ? list.filter((r) => arrived.has(r.ip)) : list)
  const perSecond = (x: string) => { const r = rate[x] ?? 0; return r >= 10 ? Math.round(r).toLocaleString('en') : r.toFixed(1) }
</script>
<section class="card pad stack" aria-labelledby="subnets">
  <div><h2 id="subnets">{T.title}</h2><p class="soft text">{T.intro}</p></div>
  <Field label={T.yours} hint={T.yoursHint} error={parsed.wrong.length ? T.wrong(parsed.wrong.join(', ')) : ''}>{#snippet children(a)}<textarea {...a} bind:value={text} rows="3" spellcheck="false" placeholder={'203.0.113.40/29\n192.0.2.7'}></textarea>{/snippet}</Field>
  {#if parsed.moved.length}<p class="small soft">{T.moved(parsed.moved.join(', '))}</p>{/if}
  {#if parsed.six}<p class="note small">{T.six}</p>{/if}
  {#each odd as o (o)}<p class="note warn small">{T.odd[o]}</p>{/each}
  <fieldset><legend>{T.how}</legend>
    {#each ['routed', 'bridge', 'line'] as const as w (w)}<Check type="radio" value={w} label={T.ways[w][0]!} hint={T.ways[w][1]!} bind:group={way} />{/each}
  </fieldset>
  <div class="three">
    <Field label={T.host} hint={T.hostHint} error={host.trim() && !ok(host) ? t.errors.ip : ''}>{#snippet children(a)}<input {...a} bind:value={host} spellcheck="false" autocomplete="off" />{/snippet}</Field>
    <Field label={T.gateway} hint={T.gatewayHint} error={gateway.trim() && !ok(gateway) ? t.errors.ip : ''}>{#snippet children(a)}<input {...a} bind:value={gateway} spellcheck="false" autocomplete="off" />{/snippet}</Field>
    <Field label={T.port} hint={T.portHint}>{#snippet children(a)}<input {...a} bind:value={port} placeholder="eno1" spellcheck="false" autocapitalize="none" autocomplete="off" />{/snippet}</Field>
  </div>
  {#if way === 'line' && ok(host) && ok(gateway) && !inBlock}<p class="note warn small">{T.notInside}</p>{/if}

  {#if ready}
    <h3>{T.stepHost}</h3>
    {#if shared(plan)}<p>{T.shared}</p>{:else if way === 'routed'}<p>{T.routed}</p>{/if}
    <p class="note warn small">{T.careful}</p>
    <p>{T.file} <code>/etc/network/interfaces</code></p>
    <div class="code"><Copy block text={interfaces(plan)} what="/etc/network/interfaces" /></div>
    {#if way !== 'line'}<p>{T.file} <code>/etc/sysctl.d/90-forward.conf</code></p><div class="code"><Copy block text="net.ipv4.ip_forward = 1" what="/etc/sysctl.d/90-forward.conf" /></div>{/if}
    <p>{T.apply}</p>
    <div class="code"><Copy block text={way === 'line' ? 'ifreload -a' : 'sysctl --system && ifreload -a'} what={T.command} /></div>
    <h3>{net ? T.stepRouter : T.stepGuests}</h3>
    {#if net}
      <p>{T.card(net.bridge)} <a href="/settings/internet">{t.nav.internet}</a></p>
      <dl><dt>{T.address}</dt><dd><Copy text={net.address} what={T.address} /></dd><dt>{T.gatewayOf}</dt><dd><Copy text={net.gateway} what={T.gatewayOf} /></dd></dl>
    {:else}<p>{T.guests(plan.host)}</p>{/if}
    <details><summary>{T.more}</summary>
      <p>{T.moreText}</p>
      {#if routes(plan).length}<div class="code"><Copy block text={routes(plan).map((r) => `ip route replace ${r}`).join('\n')} what={T.command} /></div>{/if}
      <ul>{#each T.moreNotes as n (n)}<li>{n}</li>{/each}</ul>
    </details>
  {:else}<p class="soft">{T.fill}</p>{/if}
  <details><summary>Hetzner</summary><ul>{#each T.hetzner as n (n)}<li>{n}</li>{/each}</ul>
    <p class="small"><a href="https://docs.hetzner.com/robot/dedicated-server/ip/additional-ip-adresses/" target="_blank" rel="noreferrer">{T.hetznerIPs}</a>, <a href="https://community.hetzner.com/tutorials/install-and-configure-proxmox_ve" target="_blank" rel="noreferrer">{T.hetznerProxmox}</a></p></details>

  {#if list.length}
    <h3>{T.all}</h3>
    <p role="status">{T.count(usable, list.length)}</p>
    {#if way !== 'bridge' && want.length}
      <div class="row wrap">
        {#if lines.length > 1}<select aria-label={T.on} value={target ? nameOf(target) : ''} onchange={(e) => (line = e.currentTarget.value)}>{#each lines as w (nameOf(w))}<option>{nameOf(w)}</option>{/each}</select>{/if}
        {#if watching}<span class="soft small">{on ? T.watching(status?.since ? exact(status.since) : '') : T.planned}</span><button class="button" onclick={unwatch} disabled={inUse.length > 0}>{T.unwatch}</button>{#if inUse.length}<span class="soft small">{T.inUse(inUse.join(', '))}</span>{/if}
        {:else}<button class="button primary" onclick={watch} disabled={losing.length > 0}>{T.watch}</button><span class="soft small">{losing.length ? T.inUse(losing.join(', ')) : T.watchHint}</span>{/if}
      </div>
      {#if watching}<p class="soft small">{T.only}{#if way === 'line'} {T.onCable}{/if}</p>{/if}
    {:else if way === 'bridge'}<p class="soft small">{T.noWatch}</p>{/if}
    {#if lost}<p class="note bad small" role="alert">{lost}</p>{/if}
    {#if on && net && target && !target.address?.startsWith(bare(net.address) + '/')}<p class="note small">{T.notSet(bare(net.address))}</p>{/if}
    {#if on && list.length > 8}<Check label={T.some} bind:checked={some} />{/if}
    <div class="list"><table class="table"><thead><tr><th>{T.address}</th><th>{T.use}</th>{#if watching}<th>{T.used}</th>{/if}{#if on}<th>{T.last}</th><th>{T.packets}</th><th>{T.who}</th>{/if}</tr></thead>
      <tbody>{#each shown as r (r.ip)}{@const x = arrived.get(r.ip)}<tr>
        <td class="numbers">{#if can.has(r.ip)}<button class="link numbers" onclick={() => (open = r.ip)}>{r.ip}</button>{:else}{r.ip}{/if}</td>
        <td data-label={T.use}><span class="tag" class:blue={r.role === 'router'} class:warn={!['free', 'router'].includes(r.role)}>{T.roles[r.role]![0]}</span> <span class="soft small">{T.roles[r.role]![1]}</span></td>
        {#if watching}<td data-label={T.used}>{#if purpose(r.ip)}{purpose(r.ip)}{:else}<span class="soft">{can.has(r.ip) ? T.unusedYet : '–'}</span>{/if}</td>{/if}
        {#if on}<td data-label={T.last}>{#if x}<span class="state"><span class="dot" class:up={(rate[r.ip] ?? 0) > 0}></span><time datetime={x.last} title={exact(x.last)}>{ago(x.last)}</time></span>{:else}<span class="soft">{T.nothing}</span>{/if}</td>
          <td data-label={T.packets} class="numbers">{#if x}{x.packets.toLocaleString('en')} <span class="soft small">{bytes(x.bytes)}, {T.rate(perSecond(r.ip))}</span>{:else}–{/if}</td>
          <td data-label={T.who} class="numbers">{#if x?.from.length}<details><summary>{T.sender(x.from[0]!)}</summary>{#each x.from.slice(1) as f, i (i)}<div class="small soft">{T.sender(f)}, {ago(f.time)}</div>{/each}</details>{:else}–{/if}</td>{/if}
      </tr>{:else}<tr><td>{T.nothing}</td></tr>{/each}</tbody></table></div>
  {/if}
</section>
{#if open && target}<AddressUse wan={target} address={open} onclose={() => (open = '')} />{/if}
<style>
  .pad { padding: 16px 18px; min-width: 0; } .text { max-width: 75ch; } h3 { font-size: 1em; margin-top: 8px; } ul { padding-left: 20px; display: grid; gap: 6px; margin-top: 8px; }
  legend { font-weight: 500; padding: 0; margin-bottom: 4px; } summary { cursor: pointer; } .wrap { flex-wrap: wrap; } select { width: auto; } details .code, details p { margin-top: 8px; }
  .three { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 14px; align-items: start; }
  .code { background: var(--hover); border-radius: 8px; padding: 12px 14px; overflow-x: auto; font-family: ui-monospace, monospace; font-size: 13px; }
  dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 16px; } dt { color: var(--soft); }
  .list { max-height: 520px; overflow: auto; margin: 0 -18px -16px; border-top: 1px solid var(--line); }
</style>
