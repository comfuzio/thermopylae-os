<script lang="ts">
  // Addresses from a provider: which there are, how a Proxmox host passes them on
  // to this router, and what arrives for each.
  import { get, message } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { extras, isService, nameOf, usedExtras, usesOfAddress } from '../lib/edit.ts'
  import { ago, bytes, exact } from '../lib/format.ts'
  import { host as bare, parseIP } from '../lib/ip.ts'
  import { alongside, bridgeFor, changes, commands, parseKeep, plainFile, readFile, routed, subnet6, taken, trouble6 } from '../lib/proxmox.ts'
  import { extra, interfaces, missing, notPublic, parseBlocks, rows, six, wan, wan6, watched, type Plan, type Way } from '../lib/subnet.ts'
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
  let way = $state<string>('routed'), old = $state(''), others = $state(''), host = $state(''), gateway = $state(''), port = $state(''), share = $state(true), keep = $state('22, 8006')
  let line = $state(known ? nameOf(known) : ''), some = $state(false)

  const parsed = $derived(parseBlocks(text))
  const ok = (x: string) => parseIP(x.trim()) !== null
  const plain = $derived(ok(host) && ok(gateway) ? plainFile(/^[\w.-]{1,15}$/.test(port.trim()) ? port.trim() : 'eno1', host.trim(), gateway.trim()) : '')
  const main = $derived(readFile(old.trim() ? old : plain)), file = $derived(main?.included ? alongside(main, others) : main), ports = $derived(parseKeep(keep))
  const plan = $derived<Plan>({ way: way as Way, blocks: parsed.blocks, file, share, keep: ports.keep, six: parsed.six })
  const list = $derived(rows(plan)), usable = $derived(list.filter((r) => r.role === 'free' || r.role === 'router').length)
  const odd = $derived([...new Set(parsed.blocks.map((b) => notPublic(b.first)).filter((x) => x !== ''))])
  const lack = $derived(missing(plan)), ready = $derived(!lack && !(way === 'routed' && share && ports.wrong.length))
  const next = $derived(ready ? interfaces(plan) : ''), marked = $derived(ready ? changes(old.trim() ? file!.pasted : '', next) : [])
  const gone = $derived(file?.before ? file.before.extras.filter((x) => { const l = parseBlocks(x).blocks[0]; return l && !parsed.blocks.some((y) => y.first <= l.first && l.last <= y.last) }) : [])
  const clash = $derived(file ? taken(file, extra(plan), parsed.six) : [])
  const route = $derived(file ? routed(file, extra(plan)) : { lose: [], miss: [] })
  const onBridge = (l: { ip: string; bridge: string }[]) => l.map((x) => T.onBridge(x.ip, x.bridge)).join(', ')
  // A file from here: what it has already is where it goes on.
  let seen = ''
  function pasted() {
    const was = readFile(old)?.before, id = JSON.stringify(was ?? '')
    if (!was || id === seen) return
    seen = id
    const now = parsed.blocks.map((x) => x.text), more = was.extras.filter((x) => !now.includes(x))
    if (was.six && !parsed.six) more.push(was.six)
    if (more.length) text = [...more, text.trim()].filter(Boolean).join('\n')
    if (was.way === 'routed') { share = was.share; if (was.keep) keep = was.keep }
    way = was.way
  }
  const net = $derived(wan(plan)), net6 = $derived(wan6(plan))
  const offer6 = $derived(file && !parsed.six && way !== 'line' ? subnet6(file) : ''), bad6 = $derived(file && parsed.six ? (way === 'line' ? 'cable' : trouble6(file, parsed.six)) : '')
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
  const has6 = $derived(!!net6 && target?.ipv6 === 'static' && target.prefix6 === net6.prefix && target.gateway6 === net6.gateway && target.address6 === net6.address)
  function use6() { Object.assign(target!, { ipv6: 'static', prefix6: net6!.prefix, gateway6: net6!.gateway, address6: net6!.address }) }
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
  <Field label={T.file} hint={T.fileHint} error={old.trim() && !file ? T.notFile : ''}>{#snippet children(a)}<textarea {...a} bind:value={old} oninput={pasted} rows="7" spellcheck="false" autocapitalize="none" class="mono" placeholder={'auto lo\niface lo inet loopback\n\nauto vmbr0\niface vmbr0 inet static\n        address …'}></textarea>{/snippet}</Field>
  {#if old.trim() && file}
    {#if file.uplink}<p class="small" role="status">{T.found(file.uplink.name, file.uplink.address, file.uplink.gateway)}{#if file.before} {T.foundBefore(file.before.name)}{/if}</p>{:else}<p class="note warn small">{T.noUplink}</p>{/if}
    {#if file.strange.length}<p class="note warn small">{T.strange(file.strange[0]!)}</p>{/if}
    {#each file.badDev as b (b.line + b.dev)}<p class="note warn small">{b.kind === 'rule' ? T.badRule(b.dev, b.line) : file.included ? T.badRouteSource(b.dev, b.line) : T.badRoute(b.dev, b.line)}</p>{/each}
    {#if file.forwards.length && way === 'routed'}<div class="note warn small"><p>{T.forwards}</p><ul>{#each file.forwards as f (f)}<li class="mono">{f}</li>{/each}</ul></div>{/if}
    {#if main?.included}<Field label={T.others} hint={T.othersHint} error={others.trim() && !readFile(others) ? T.notFile : ''}>{#snippet children(a)}<textarea {...a} bind:value={others} rows="3" spellcheck="false" autocapitalize="none" class="mono"></textarea>{/snippet}</Field>{/if}
  {:else if !old.trim()}
    <details><summary>{T.noFile}</summary><div class="three">
      <Field label={T.host} hint={T.hostHint} error={host.trim() && !ok(host) ? t.errors.ip : ''}>{#snippet children(a)}<input {...a} bind:value={host} spellcheck="false" autocomplete="off" />{/snippet}</Field>
      <Field label={T.gateway} hint={T.gatewayHint} error={gateway.trim() && !ok(gateway) ? t.errors.ip : ''}>{#snippet children(a)}<input {...a} bind:value={gateway} spellcheck="false" autocomplete="off" />{/snippet}</Field>
      <Field label={T.port} hint={T.portHint}>{#snippet children(a)}<input {...a} bind:value={port} placeholder="eno1" spellcheck="false" autocapitalize="none" autocomplete="off" />{/snippet}</Field>
    </div></details>
  {/if}
  <Field label={T.yours} hint={T.yoursHint} error={parsed.wrong.length ? T.wrong(parsed.wrong.join(', ')) : ''}>{#snippet children(a)}<textarea {...a} bind:value={text} rows="3" spellcheck="false" placeholder={'203.0.113.40/29\n192.0.2.7'}></textarea>{/snippet}</Field>
  {#if gone.length}<p class="note warn small">{T.lost(gone.join(', '))}</p>{/if}
  {#if clash.length}<p class="note warn small">{T.taken(clash.join(', '))}</p>{/if}
  {#if route.lose.length}<p class="note warn small">{T.inUseRouted(onBridge(route.lose))}</p>{/if}
  {#if route.miss.length}<p class="note warn small">{T.routedMiss(onBridge(route.miss))}</p>{/if}
  {#if parsed.moved.length}<p class="small soft">{T.moved(parsed.moved.join(', '))}</p>{/if}
  {#if parsed.badSix.length}<p class="small bad" role="alert">{T.badSix(parsed.badSix.join(', '))}</p>{/if}
  {#if bad6}<p class="note warn small">{T.trouble6[bad6]}</p>{/if}
  {#if offer6}<p class="small">{T.offer6(offer6)} <button class="link" onclick={() => (text = [text.trim(), offer6].filter(Boolean).join('\n'))}>{T.addSix}</button></p>{/if}
  {#each odd as o (o)}<p class="note warn small">{T.odd[o]}</p>{/each}
  <fieldset><legend>{T.how}</legend>
    {#each ['routed', 'bridge', 'line'] as const as w (w)}<Check type="radio" value={w} label={T.ways[w][0]!} hint={T.ways[w][1]!} bind:group={way} />{/each}
  </fieldset>
  {#if way === 'routed'}
    <Check label={T.share} hint={T.shareHint} bind:checked={share} />
    {#if share}<Field label={T.keep} hint={T.keepHint} error={ports.wrong.length ? T.badKeep(ports.wrong.join(', ')) : ''}>{#snippet children(a)}<input {...a} bind:value={keep} spellcheck="false" autocomplete="off" />{/snippet}</Field>
      {#if !ports.keep.tcp.length}<p class="note warn small">{T.noKeep}</p>{/if}{/if}
  {/if}

  {#if ready}
    <h3>{T.stepHost}</h3>
    {#if marked.every((l) => !l.mark)}<p>{T.same}</p>{:else}
      <p class="note warn small">{T.careful}</p>
      <p>{T.save}</p><div class="code"><Copy block text={commands.save} what={T.command} /></div>
      <p>{T.newFile}</p>
      <div class="code file"><Copy block text={next} what="/etc/network/interfaces">{#each marked as l, i (i)}<span class="line" class:new={l.mark === '+'} class:gone={l.mark === '-'}>{l.text || ' '}</span>{/each}</Copy></div>
      <p>{T.apply}</p><div class="code"><Copy block text={commands.apply} what={T.command} /></div>
      <p>{T.confirm}</p><div class="code"><Copy block text={commands.keep} what={T.command} /></div>
    {/if}
    <h3>{net ? T.stepRouter : T.stepGuests}</h3>
    {#if net}
      <p>{T.card(net.bridge)} <a href="/settings/internet">{t.nav.internet}</a></p>
      <dl><dt>{T.address}</dt><dd><Copy text={net.address} what={T.address} /></dd><dt>{T.gatewayOf}</dt><dd><Copy text={net.gateway} what={T.gatewayOf} /></dd></dl>
      {#if net6}<p>{T.sixRouter}</p>
        <dl><dt>{t.internet.six.prefix}</dt><dd><Copy text={net6.prefix} what={t.internet.six.prefix} /></dd><dt>{t.internet.six.gateway}</dt><dd><Copy text={net6.gateway} what={t.internet.six.gateway} /></dd><dt>{t.internet.six.address}</dt><dd><Copy text={net6.address} what={t.internet.six.address} /></dd></dl>
        <p class="soft small">{T.sixHost(net.gateway)}</p>
        {#if target}<div class="row wrap">{#if has6}<span class="soft small">{T.sixSet(nameOf(target))}</span>{:else}<button class="button" onclick={use6}>{T.sixUse(nameOf(target))}</button>{/if}</div>{/if}{/if}
    {:else}<p>{T.guests(bridgeFor(file!), file!.uplink!.address)}</p>{#if six(plan)}<p>{T.guests6(six(plan))}</p>{/if}{/if}
    <details><summary>{T.more}</summary><ul>{#each T.moreNotes.slice(0, way === 'routed' ? 4 : 1) as n (n)}<li>{n}</li>{/each}</ul></details>
    {#if way === 'routed'}<details><summary>{T.why}</summary><p>{T.whyText}</p></details>{/if}
  {:else if lack}<p class="soft">{T.missing[lack]}</p>{/if}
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
  .file { max-height: 460px; overflow: auto; } .line { display: block; } .new { background: color-mix(in srgb, var(--good) 20%, transparent); } .gone { text-decoration: line-through; opacity: 0.55; user-select: none; }
  dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 16px; } dt { color: var(--soft); }
  .list { max-height: 520px; overflow: auto; margin: 0 -18px -16px; border-top: 1px solid var(--line); }
</style>
