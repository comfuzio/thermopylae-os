<script lang="ts">
  import { get, message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { exact } from '../lib/format.ts'
  import { address, carried, vlans, clone, freePath, isReserved, isService, label, nameOf, portName, renameExit, renameNetwork, unplug, usesOfExit } from '../lib/edit.ts'
  import { drafts, unknown } from '../lib/providers.ts'
  import { host, parseIP, parsePrefix } from '../lib/ip.ts'
  import { contains6, formatIP6, isLinkLocal, isUsual, parseIP6, parsePrefix6 } from '../lib/ip6.ts'
  import { conflictsOf } from '../lib/ranges.ts'
  import { grade, overhead } from '../lib/queues.ts'
  import type { Link, QueueTest, QueueTests, Through, WAN } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Add from '../ui/Add.svelte'
  import Advanced from '../ui/Advanced.svelte'
  import Check from '../ui/Check.svelte'
  import DynDNS from '../ui/DynDNS.svelte'
  import Editor from '../ui/Editor.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'
  import State from '../ui/State.svelte'
  const d = $derived(app.draft!)
  /** box: a VLAN passed through to a port. voice: a WAN for the provider's telephone servers only. tv: one for its TV, to your own devices. */
  type Kind = 'internet' | 'voice' | 'tv' | 'box'
  let f = $state<{ kind: Kind; was: string; port: string; name: string; out: string; only: string; as: string; pbit: string; domains: string; dns: string; tv: string[]; vendor: string; client: string; learn: boolean; addressing: string; address: string; gateway: string; username: string; password: string; vlan: string; queues: boolean; link: Link; down: string; up: string; tier: string; weight: string; check: string; ipv6: boolean; fixed6: string; prefix6: string; gateway6: string; address6: string } | null>(null)
  let errors = $state<Record<string, string>>({})
  const live = (w: WAN) => app.status?.wans.find((x) => x.name === nameOf(w))
  const automatic = '86.54.11.100, 9.9.9.9'
  const wanPorts = $derived(d.ports.filter((p) => p.role === 'wan').map((p) => p.name))
  const connections = $derived(d.wans.filter((w) => !isService(w)))
  const services = $derived(d.wans.filter(isService))
  const outlets = (name: string) => d.ports.filter((p) => p.network === name || p.tagged?.includes(name)).map((p) => p.name)
  /** This connection has its port's name, and goes only with the port. */
  const plain = $derived(wanPorts.includes(f?.was ?? ''))
  const uses = $derived(f?.was && f.kind !== 'box' ? usesOfExit(d, f.was) : [])

  function open(w: WAN, isNew = false) {
    errors = {}
    const check = (w.check ?? []).join(', ')
    f = {
      kind: w.tv?.length ? 'tv' : isService(w) ? 'voice' : 'internet', was: isNew ? '' : nameOf(w), port: w.port, name: w.name ?? '', out: '', only: (w.only ?? []).join(', '), as: '', pbit: String(w.pbit ?? 0), domains: (w.domains ?? []).join(', '), dns: (w.dns ?? []).join(', '), tv: [...(w.tv ?? [])], vendor: w.dhcp?.vendor_class ?? '', client: '', learn: !!w.dhcp?.routes,
      addressing: w.addressing, address: w.address ?? '', gateway: w.gateway ?? '', username: w.username ?? '', password: '', vlan: w.vlan ? String(w.vlan) : '', queues: !!w.down_kbit && !w.queues?.off, link: w.queues?.link ?? 'ethernet', down: w.down_kbit ? String(w.down_kbit / 1000) : '', up: w.up_kbit ? String(w.up_kbit / 1000) : '', tier: String(w.tier ?? 1), weight: String(w.weight ?? 1), check: check === automatic ? '' : check, ipv6: !!w.ipv6,
      fixed6: w.ipv6 === 'static' ? 'static' : 'auto', prefix6: w.prefix6 ?? '', gateway6: w.gateway6 ?? 'fe80::1', address6: w.address6 ?? '',
    }
  }
  function add() {
    open({ port: wanPorts[0]!, path: 0, addressing: 'dhcp' }, true)
    f!.kind = 'box'
  }
  function openBox(x: Through) {
    open({ port: x.port, path: 0, addressing: 'dhcp', vlan: x.vlan, ...(x.pbit ? { pbit: x.pbit } : {}) })
    Object.assign(f!, { kind: 'box', was: x.name, name: x.name, as: x.as ? String(x.as) : '', out: d.ports.find((p) => p.role === 'lan' && p.network === x.name)?.name ?? '' })
  }

  /** Fill in what the provider publishes. Everything can still be changed. */
  function start(label: string) {
    const x = drafts.find((o) => o.label === label && o.kind === f!.kind)
    if (!x) return
    // Networks typed by hand stay, those of another draft go.
    const only = x.only ?? (drafts.some((o) => o.only === f!.only) ? '' : f!.only)
    Object.assign(f!, { only, vlan: String(x.vlan), pbit: String(x.pbit), domains: x.domains ?? '', ...(x.addressing ? { addressing: x.addressing } : {}), ...(plain || f!.name ? {} : { name: x.name }), learn: (x.kind === 'voice' || x.kind === 'tv') && !only })
  }
  const isPbit = (s: string) => /^[0-7]$/.test(s.trim() || '0')
  const since = (name: string) => app.status?.lines.find((l) => l.name === name)?.up_since
  const isVlan = (n: number) => Number.isInteger(n) && n >= 1 && n <= 4094
  /** What stands in the way of this name and VLAN. */
  function identity(e: Record<string, string>, vlan: number) {
    const x = f!, box = x.kind === 'box'
    const names = [...d.ports.map((p) => p.name), ...d.wans.map(nameOf), ...d.vpns.map((v) => v.name), ...d.groups.map((g) => g.name), ...carried(d).map((c) => c.name)]
    if (!plain) {
      if (!(box ? label : portName).test(x.name)) e.name = box ? t.errors.name : t.errors.portName
      else if (isReserved(x.name)) e.name = t.errors.reserved
      else if (x.name !== x.was && names.includes(x.name)) e.name = t.errors.taken
    }
    const others = [...d.wans.map((w) => ({ name: nameOf(w), port: w.port, vlan: w.vlan ?? 0 })), ...d.through]
    if (others.some((o) => o.port === x.port && o.vlan === vlan && o.name !== x.was)) e.vlan ??= vlan ? t.errors.vlan : t.internet.needsVlan
  }
  function saveBox(): boolean {
    const x = f!, e: Record<string, string> = {}
    const vlan = Number(x.vlan), as = x.as.trim() ? Number(x.as) : 0
    if (!isVlan(vlan)) e.vlan = t.errors.number(1, 4094)
    if (as && !isVlan(as)) e.as = t.errors.number(1, 4094)
    else if (carried(d).some((c) => c.vlan === (as || vlan) && c.name !== x.was)) e.as = t.internet.asTaken
    if (!isPbit(x.pbit)) e.pbit = t.errors.number(0, 7)
    identity(e, vlan)
    errors = e
    if (Object.keys(e).length) return false
    const next: Through = { name: x.name, port: x.port, vlan, ...(as && as !== vlan ? { as } : {}), ...(Number(x.pbit) ? { pbit: Number(x.pbit) } : {}) }
    if (x.was) {
      if (x.was !== x.name) renameNetwork(d, x.was, x.name)
      d.through[d.through.findIndex((o) => o.name === x.name)] = next
    } else d.through.push(next)
    const before = d.ports.find((p) => p.role === 'lan' && p.network === x.name)
    if (x.out !== (before?.name ?? '')) {
      if (before) { delete before.network; before.role = 'disabled' }
      const p = d.ports.find((o) => o.name === x.out)
      if (p) { p.role = 'lan'; p.network = x.name; delete p.tagged }
    }
    return true
  }
  function check6(x: { prefix6: string; gateway6: string; address6: string }) {
    const e: Record<string, string> = {}, S = t.internet.six
    const p = parsePrefix6(x.prefix6), g = parseIP6(x.gateway6), a = parsePrefix6(x.address6)
    if (x.prefix6.trim() && (!p || p.bits < 32 || p.bits > 64 || !isUsual(p.ip))) e.prefix6 = S.badPrefix
    else if (p && p.ip !== p.first) e.prefix6 = S.start(`${formatIP6(p.first)}/${p.bits}`)
    if (x.address6.trim() && (!a || !(isUsual(a.ip) || isLinkLocal(a.ip)) || a.ip === g)) e.address6 = S.badAddress
    if (g === null || !(isUsual(g) || isLinkLocal(g))) e.gateway6 = S.badGateway
    else if (!isLinkLocal(g) && !(a && contains6(a, g))) e.gateway6 = S.outside
    if (!x.prefix6.trim() && !(a && isUsual(a.ip))) e.prefix6 ??= S.needed
    return e
  }
  function save(): boolean {
    if (f!.kind === 'box') return saveBox()
    const x = f!, e: Record<string, string> = {}
    const voice = x.kind === 'voice', tv = x.kind === 'tv', service = voice || tv
    if (x.addressing === 'static') {
      if (!parsePrefix(x.address.trim())) e.address = t.errors.prefix
      if (parseIP(x.gateway.trim()) === null || host(x.address.trim()) === x.gateway.trim()) e.gateway = t.errors.ip
    }
    const six = x.ipv6 && !service && x.fixed6 === 'static' && x.addressing !== 'pppoe'
    if (six) Object.assign(e, check6(x))
    const i = d.wans.findIndex((w) => nameOf(w) === x.was)
    const was: WAN = d.wans[i] ?? { port: x.port, path: freePath(d), addressing: 'dhcp' }
    // The router never shows a password. An empty field keeps the one it has.
    const password = x.password || (was.password ?? '')
    if (x.addressing === 'pppoe') {
      if (!x.username.trim()) e.username = t.internet.needed
      if (!password) e.password = t.internet.needed
    }
    const vlan = x.vlan.trim() ? Number(x.vlan) : 0
    if (x.vlan.trim() && !isVlan(vlan)) e.vlan = t.errors.number(1, 4094)
    identity(e, vlan)
    const only = x.only.split(/[\s,]+/).filter(Boolean)
    const words = (s: string) => s.split(/[\s,]+/).filter(Boolean)
    const domains = voice ? words(x.domains.toLowerCase()) : [], dns = voice ? words(x.dns) : []
    const dhcp = x.addressing === 'dhcp', learn = service && dhcp && x.learn
    if (!isPbit(x.pbit)) e.pbit = t.errors.number(0, 7)
    if (domains.some((o) => !/^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$/.test(o))) e.domains = t.internet.badDomain
    if (dns.some((o) => parseIP(o) === null)) e.dns = t.errors.ip
    else if (domains.length && !dns.length && !dhcp) e.dns = t.internet.dnsNeeded
    if (dhcp && [x.vendor, x.client].some((o) => o && !/^[ -~]{1,200}$/.test(o))) e.option = t.internet.plainText
    if (service && ((!only.length && !learn) || only.some((o) => !address(o) || o.includes(':')))) e.only = t.internet.onlyNeeded
    const other = d.wans.find((w) => w.tv?.length && nameOf(w) !== x.was)
    if (tv && !x.tv.length) e.tv = t.internet.tvNeeded
    else if (tv && other) e.tv = t.internet.tvTaken(nameOf(other))
    const rate = (s: string) => Math.round(Number(s.replace(',', '.')) * 1000)
    const down = service ? 0 : rate(x.down), up = service ? 0 : rate(x.up)
    if (Number.isNaN(down) || Number.isNaN(up) || down < 0 || up < 0 || down > 0 !== up > 0 || (x.queues && !service && !down) || Math.max(down, up) > 40_000_000) e.speed = t.internet.both
    // Turned off, the speeds stay for later.
    const queues = down && (!x.queues || x.link !== 'ethernet') ? { queues: { ...(x.queues ? {} : { off: true }), ...(x.link !== 'ethernet' ? { link: x.link } : {}) } } : {}
    const whole = (s: string) => Number.isInteger(Number(s)) && Number(s) >= 1 && Number(s) <= 100
    if (!whole(x.tier)) e.tier = t.errors.number(1, 100)
    if (!whole(x.weight)) e.weight = t.errors.number(1, 100)
    const check = x.check.split(/[\s,]+/).filter(Boolean)
    if (check.some((c) => parseIP(c) === null)) e.check = t.errors.ip
    errors = e
    if (Object.keys(e).length) return false
    const client = x.client || was.dhcp?.client_id || ''
    const options = dhcp ? { ...(x.vendor ? { vendor_class: x.vendor } : {}), ...(client ? { client_id: client } : {}), ...(learn ? { routes: true } : {}) } : {}
    const same = !service && !check.length && (was.check ?? []).join(', ') === automatic
    const next: WAN = {
      port: x.port, ...(plain ? {} : { name: x.name }), path: was.path, addressing: x.addressing as WAN['addressing'],
      ...(x.addressing === 'static' ? { address: x.address.trim(), gateway: x.gateway.trim() } : {}),
      ...(x.addressing === 'pppoe' ? { username: x.username.trim(), password } : {}), ...(vlan ? { vlan } : {}),
      ...(vlan && Number(x.pbit) ? { pbit: Number(x.pbit) } : {}), ...(domains.length ? { domains } : {}), ...(domains.length && dns.length ? { dns } : {}), ...(Object.keys(options).length ? { dhcp: options } : {}),
      ...(service ? (only.length ? { only: only.map((o) => (o.includes('/') ? o : `${o}/32`)) } : {}) : { tier: Number(x.tier), weight: Number(x.weight) }),
      ...(tv ? { tv: d.networks.map((n) => n.name).filter((n) => x.tv.includes(n)) } : {}),
      ...(same ? { check: was.check! } : check.length ? { check } : {}), ...(down ? { down_kbit: down, up_kbit: up, ...queues } : {}),
      ...(six ? { ipv6: 'static' as const, gateway6: x.gateway6.trim(), ...(x.prefix6.trim() ? { prefix6: x.prefix6.trim() } : {}), ...(x.address6.trim() ? { address6: x.address6.trim() } : {}) } : x.ipv6 && !service ? { ipv6: 'auto' as const } : {}),
      ...(was.subnets && !service ? { subnets: was.subnets } : {}), ...(was.outgoing && !service ? { outgoing: was.outgoing } : {}), // changed under Tools
    }
    // Shown where it can be fixed: here, if this connection is the one to change.
    const trial = { ...d, wans: i < 0 ? [...d.wans, next] : d.wans.map((w, j) => (j === i ? next : w)) }
    const clash = (k: 'wan' | 'service') => conflictsOf(trial, k, nameOf(next)).join(' ')
    if (x.addressing === 'static' && clash('wan')) e.address = clash('wan')
    if (service && clash('service')) e.only = clash('service')
    if (Object.keys(e).length) { errors = e; return false }
    if (i < 0) d.wans.push(next)
    else {
      if (x.was !== nameOf(next)) renameExit(d, x.was, nameOf(next))
      d.wans[i] = next
    }
    return true
  }
  // The test of the delay measures what runs, not the draft.
  let tests = $state<QueueTests | null>(null), testing = $state(''), testProblem = $state('')
  const tested = $derived(connections.filter((w) => live(w)))
  const busy = $derived(testing || tests?.running || '')
  const result = (wan: string, shaped: boolean) => tests?.last.find((x) => x.wan === wan && x.shaped === shaped)
  const ms = (n: number) => String(Math.round(n)), mbit = (kbit: number) => (kbit / 1000).toFixed(1)
  async function loadTests() {
    try { tests = await get<QueueTests>('/api/queues/test', 30) } catch { /* the section stays empty */ }
  }
  $effect(() => { void loadTests() })
  async function runTest(wan: string) {
    testing = wan; testProblem = ''
    try { await post<QueueTest>('/api/queues/test', { wan }, 120) } catch (e) { testProblem = message(e) }
    testing = ''
    await loadTests()
  }
  function remove() {
    const { kind, was } = f!
    if (kind === 'box') {
      unplug(d, was)
      d.through = clone(d.through).filter((x) => x.name !== was)
    } else d.wans = clone(d.wans).filter((w) => nameOf(w) !== was)
  }
</script>
<Page title={t.internet.title} intro={t.internet.intro}>
  {#snippet action()}{#if wanPorts.length}<Add label={t.internet.add} onclick={add} />{/if}{/snippet}
  <div class="card"><table class="table">
    <thead><tr><th>{t.internet.port}</th><th>{t.internet.status}</th><th>{t.internet.addressing}</th><th>{t.internet.speed}</th><th>{t.internet.role}</th></tr></thead>
    <tbody>{#each connections as w (nameOf(w))}
      <tr class="open" onclick={() => open(w)}>
        <td><button class="link">{nameOf(w)}</button>{@render where(w)}</td>
        <td data-label={t.internet.status}><State up={live(w)?.up} />{#if since(nameOf(w))}<br /><span class="small soft">{t.internet.since(exact(since(nameOf(w))!))}</span>{/if}</td>
        <td data-label={t.internet.addressing} class="numbers">{live(w)?.address || w.address || t.dashboard.noAddress}{#if live(w)?.problem}<br /><span class="small warn">{t.dashboard.problems[live(w)!.problem!] ?? live(w)!.problem}</span>{/if}{#if w.ipv6}<br /><span class="small soft" title={t.internet.prefix}>{live(w)?.prefix6 ?? (live(w)?.address6 ? t.internet.noPrefix : t.internet.noIPv6)}</span>{/if}</td>
        <td data-label={t.internet.speed} class="numbers">{w.down_kbit && !w.queues?.off ? `↓ ${w.down_kbit / 1000}  ↑ ${(w.up_kbit ?? 0) / 1000} Mbit/s` : t.off}</td>
        <td data-label={t.internet.role}>{t.groups.share(w.tier ?? 1, w.weight ?? 1)}</td>
      </tr>{/each}</tbody>
  </table></div>
  {#if tested.length}
    <h2>{t.internet.delay}</h2>
    <p class="soft small hint">{t.internet.delayIntro}</p>
    {#if testProblem}<p class="note bad" role="alert">{testProblem}</p>{/if}
    <div class="card"><table class="table" aria-label={t.internet.delay}>
      <thead><tr><th>{t.internet.port}</th><th>{t.internet.without}</th><th>{t.internet.with}</th><th></th></tr></thead>
      <tbody>{#each tested as w (nameOf(w))}
        <tr>
          <td>{nameOf(w)}</td>
          <td data-label={t.internet.without}>{@render outcome(result(nameOf(w), false))}</td>
          <td data-label={t.internet.with}>{@render outcome(result(nameOf(w), true))}</td>
          <td>{#if busy === nameOf(w)}<span class="soft small" role="status">{t.internet.testing}</span>{:else}<button class="button" disabled={!!busy || !live(w)?.up} onclick={() => runTest(nameOf(w))} aria-label={`${t.internet.test}: ${nameOf(w)}`}>{t.internet.test}</button>{/if}</td>
        </tr>{/each}</tbody>
    </table></div>
  {/if}
  {#if services.length || d.through.length}
    <h2>{t.internet.services}</h2>
    <div class="card"><table class="table">
      <thead><tr><th>{t.internet.name}</th><th>{t.internet.status}</th><th>{t.internet.goes}</th></tr></thead>
      <tbody>
        {#each d.through as x (x.name)}{@const out = outlets(x.name)}
          <tr class="open" onclick={() => openBox(x)}>
            <td><button class="link">{x.name}</button>{@render where(x)}</td>
            <td data-label={t.internet.status} class="soft">{t.internet.passed}</td>
            <td data-label={t.internet.goes}>{#if out.length}{out.join(', ')}{:else}<span class="tag warn">{t.internet.nowhere}</span>{/if}</td>
          </tr>{/each}
        {#each services as w (nameOf(w))}
          <tr class="open" onclick={() => open(w)}>
            <td><button class="link">{nameOf(w)}</button>{@render where(w)}</td>
            <td data-label={t.internet.status}><State up={live(w)?.up} />{#if since(nameOf(w))}<br /><span class="small soft">{t.internet.since(exact(since(nameOf(w))!))}</span>{/if}{#if live(w)?.address}<br /><span class="numbers small soft">{live(w)!.address}</span>{/if}</td>
            <td data-label={t.internet.goes} class="numbers">{w.only?.join(', ') ?? ''}{#if w.dhcp?.routes}<span class="small soft"> {t.diff.learned}</span>{/if}{#if w.domains}<br /><span class="small soft">{w.domains.join(', ')}</span>{/if}{#if w.tv?.length}<br /><span class="small">{t.internet.tvTo(w.tv.join(', '))}</span>{/if}</td>
          </tr>{/each}
      </tbody>
    </table></div>
  {/if}
  <DynDNS />
</Page>
{#snippet outcome(x: QueueTest | undefined)}{#if x}<span class="tag {grade(x)}">{t.internet.grades[grade(x)]}</span>
  <br /><span class="small numbers">{t.internet.idle(ms(x.idle_ms))}</span><br /><span class="small numbers">{t.internet.loaded(ms(Math.max(0, x.down_ms - x.idle_ms)), ms(Math.max(0, x.up_ms - x.idle_ms)))}</span>
  <br /><span class="small soft numbers">{t.internet.reached(mbit(x.down_kbit), mbit(x.up_kbit))}, {exact(x.time)}</span>{:else}<span class="soft small">{t.internet.notYet}</span>{/if}{/snippet}
{#snippet where(x: { port: string; vlan?: number; pbit?: number })}{#if x.vlan}<br /><span class="small soft">{x.port}, VLAN {x.vlan}{x.pbit ? `, ${t.internet.pbitOf(x.pbit)}` : ''}</span>{/if}{/snippet}
{#if f}
  <Editor title={!f.was ? t.internet.add : f.kind === 'internet' ? t.diff.wan(f.was) : t.diff.through(f.was)} onclose={() => (f = null)} onsave={save} {uses} onremove={!f.was || plain ? undefined : remove}>
    {#if !f.was}
      <fieldset><legend>{t.internet.kind}</legend>
        {#each ['box', 'voice', 'tv', 'internet'] as const as k (k)}<Check type="radio" label={t.internet.kinds[k][0]} hint={t.internet.kinds[k][1]} value={k} bind:group={f.kind as string} />{/each}
      </fieldset>
    {/if}
    {#if f.kind === 'internet' || !f.was}
      <Field label={t.internet.start} hint={t.internet.startHint}>{#snippet children(a)}<select {...a} onchange={(e) => start(e.currentTarget.value)}><option value="">{t.internet.none}</option>{#each drafts.filter((x) => x.kind === f!.kind) as x (x.label)}<option>{x.label}</option>{/each}{#each unknown as n (n)}<option disabled>{t.internet.unknown(n)}</option>{/each}</select>{/snippet}</Field>
    {/if}
    {#if !plain}
      {#if wanPorts.length > 1}<Field label={t.internet.on}>{#snippet children(a)}<select {...a} bind:value={f!.port}>{#each wanPorts as p (p)}<option>{p}</option>{/each}</select>{/snippet}</Field>{/if}
      <Field label={t.internet.vlan} hint={t.internet.vlanAsk} error={errors.vlan}>{#snippet children(a)}<input {...a} bind:value={f!.vlan} inputmode="numeric" />{/snippet}</Field>
      <Field label={t.internet.name} hint={t.internet.nameHint} error={errors.name}>{#snippet children(a)}<input {...a} bind:value={f!.name} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
    {/if}
    {#if f.kind === 'box'}
      <p class="note warn">{t.internet.bypass}</p>
      <Field label={t.internet.out} hint={t.internet.outHint}>{#snippet children(a)}<select {...a} bind:value={f!.out}><option value="">{t.internet.outNone}</option>{#each d.ports.filter((p) => p.role === 'lan' || p.role === 'disabled') as p (p.name)}<option value={p.name}>{p.name}{p.network && p.network !== f!.was ? ` (${t.internet.instead(p.network)})` : ''}</option>{/each}</select>{/snippet}</Field>
      <Advanced open={!!errors.as || !!errors.pbit}>{@render priority()}<Field label={t.internet.as} hint={t.internet.asHint} error={errors.as}>{#snippet children(a)}<input {...a} bind:value={f!.as} inputmode="numeric" placeholder={f!.vlan} />{/snippet}</Field></Advanced>
    {:else}
      {#if f.kind === 'tv'}<fieldset><legend>{t.internet.tv}</legend><p class="soft small">{t.internet.tvHint}</p>
          {#each vlans(d) as n (n.name)}<Check label={n.name} checked={f.tv.includes(n.name)} onchange={(on) => { f!.tv = on ? [...f!.tv, n.name] : f!.tv.filter((x) => x !== n.name) }} />{/each}
          {#if errors.tv}<p class="small bad" role="alert">{errors.tv}</p>{/if}
        </fieldset>{/if}
      {#if f.kind === 'voice' || f.kind === 'tv'}<Field label={f.kind === 'tv' ? t.internet.onlyTv : t.internet.only} hint={f.kind === 'tv' ? t.internet.onlyTvHint : t.internet.onlyHint} error={errors.only}>{#snippet children(a)}<input {...a} bind:value={f!.only} spellcheck="false" />{/snippet}</Field>
        {#if f.addressing === 'dhcp'}<Check label={t.internet.learn} hint={t.internet.learnHint} bind:checked={f.learn} />{/if}{/if}
      {#if f.kind === 'voice'}
        <Field label={t.internet.domains} hint={t.internet.domainsHint} error={errors.domains}>{#snippet children(a)}<input {...a} bind:value={f!.domains} spellcheck="false" autocapitalize="none" />{/snippet}</Field>{/if}
      <fieldset><legend>{t.internet.addressing}</legend>
        <Check type="radio" label={t.internet.dhcp} value="dhcp" bind:group={f.addressing} /><Check type="radio" label={t.internet.pppoe} value="pppoe" bind:group={f.addressing} /><Check type="radio" label={t.internet.static} value="static" bind:group={f.addressing} />
      </fieldset>
      {#if f.addressing === 'static'}
        <Field label={t.internet.address} hint={t.internet.addressHint} error={errors.address}>{#snippet children(a)}<input {...a} bind:value={f!.address} />{/snippet}</Field>
        <Field label={t.internet.gateway} error={errors.gateway}>{#snippet children(a)}<input {...a} bind:value={f!.gateway} />{/snippet}</Field>
      {:else if f.addressing === 'pppoe'}
        <Field label={t.internet.username} hint={t.internet.login} error={errors.username}>{#snippet children(a)}<input {...a} bind:value={f!.username} autocomplete="off" autocapitalize="none" spellcheck="false" />{/snippet}</Field>
        <Field label={t.internet.password} error={errors.password}>{#snippet children(a)}<input {...a} type="password" bind:value={f!.password} autocomplete="new-password" placeholder={d.wans.find((w) => nameOf(w) === f!.was)?.password ? t.internet.keep : ''} />{/snippet}</Field>
        {#if plain}{@render vlan()}{/if}
      {/if}
      {#if f.kind === 'internet'}
        <Check toggle label={t.internet.ipv6} hint={t.internet.ipv6Hint} bind:checked={f.ipv6} />
        {#if f.ipv6 && f.addressing !== 'pppoe'}
          <fieldset><legend>{t.internet.six.how}</legend>
            <Check type="radio" label={t.internet.six.auto} hint={t.internet.six.autoHint} value="auto" bind:group={f.fixed6} /><Check type="radio" label={t.internet.six.fixed} hint={t.internet.six.fixedHint} value="static" bind:group={f.fixed6} />
          </fieldset>
          {#if f.fixed6 === 'static'}
            <Field label={t.internet.six.prefix} hint={t.internet.six.prefixHint} error={errors.prefix6}>{#snippet children(a)}<input {...a} bind:value={f!.prefix6} placeholder="2001:db8:1:2::/64" spellcheck="false" autocapitalize="none" autocomplete="off" />{/snippet}</Field>
            <Field label={t.internet.six.gateway} hint={t.internet.six.gatewayHint} error={errors.gateway6}>{#snippet children(a)}<input {...a} bind:value={f!.gateway6} spellcheck="false" autocapitalize="none" autocomplete="off" />{/snippet}</Field>
            <Field label={t.internet.six.address} hint={t.internet.six.addressHint} error={errors.address6}>{#snippet children(a)}<input {...a} bind:value={f!.address6} spellcheck="false" autocapitalize="none" autocomplete="off" />{/snippet}</Field>
          {/if}
        {/if}
        <Check toggle label={t.internet.queues} hint={t.internet.queuesHint} bind:checked={f.queues} />
        {#if f.queues}
          <div><p class="soft small hint">{t.internet.speedsHint}</p>
            <div class="pair">
              <Field label={t.internet.down} error={errors.speed}>{#snippet children(a)}<input {...a} bind:value={f!.down} inputmode="decimal" />{/snippet}</Field>
              <Field label={t.internet.up}>{#snippet children(a)}<input {...a} bind:value={f!.up} inputmode="decimal" />{/snippet}</Field>
            </div></div>
          <Field label={t.internet.link} hint={t.internet.linkHint(overhead(f.link, f.addressing === 'pppoe', !!f.vlan.trim()))}>{#snippet children(a)}<select {...a} bind:value={f!.link}>{#each Object.entries(t.internet.links) as [k, name] (k)}<option value={k}>{name}</option>{/each}</select>{/snippet}</Field>
        {/if}
        <Field label={t.internet.tier} hint={t.internet.tierHint} error={errors.tier}>{#snippet children(a)}<input {...a} bind:value={f!.tier} inputmode="numeric" />{/snippet}</Field>
        <Field label={t.internet.weight} hint={t.internet.weightHint} error={errors.weight}>{#snippet children(a)}<input {...a} bind:value={f!.weight} inputmode="numeric" />{/snippet}</Field>
      {/if}
      <Advanced open={!!errors.check || !!errors.pbit || !!errors.dns || !!errors.option || (plain && !!errors.vlan)}>
        {#if plain && f.addressing !== 'pppoe'}{@render vlan()}{/if}
        {#if f.vlan}{@render priority()}{/if}
        {#if f.kind === 'voice' && f.domains}<Field label={t.internet.dns} hint={t.internet.dnsHint} error={errors.dns}>{#snippet children(a)}<input {...a} bind:value={f!.dns} />{/snippet}</Field>{/if}
        {#if f.addressing === 'dhcp'}
          <Field label={t.internet.vendor} hint={t.internet.optionHint} error={errors.option}>{#snippet children(a)}<input {...a} bind:value={f!.vendor} spellcheck="false" />{/snippet}</Field>
          <Field label={t.internet.client} hint={t.internet.optionHint}>{#snippet children(a)}<input {...a} bind:value={f!.client} spellcheck="false" autocomplete="off" placeholder={d.wans.find((w) => nameOf(w) === f!.was)?.dhcp?.client_id ? t.internet.keep : ''} />{/snippet}</Field>
        {/if}
        <Field label={t.internet.check} hint={f.kind !== 'internet' ? t.internet.checkNone : t.internet.checkHint} error={errors.check}>{#snippet children(a)}<input {...a} bind:value={f!.check} placeholder={f!.kind !== 'internet' ? '' : automatic} />{/snippet}</Field>
      </Advanced>
    {/if}
  </Editor>
{/if}
{#snippet priority()}<Field label={t.internet.pbit} hint={t.internet.pbitHint} error={errors.pbit}>{#snippet children(a)}<input {...a} bind:value={f!.pbit} inputmode="numeric" />{/snippet}</Field>{/snippet}
{#snippet vlan()}<Field label={t.internet.vlan} hint={t.internet.vlanHint} error={errors.vlan}>{#snippet children(a)}<input {...a} bind:value={f!.vlan} inputmode="numeric" placeholder={t.internet.noVlan} />{/snippet}</Field>{/snippet}
<style>.pair { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; align-items: start; } legend { font-weight: 500; padding: 0; margin-bottom: 4px; } .hint { margin-bottom: 10px; } .tag.good { color: var(--good); } .tag.fair { background: var(--warn-soft); color: var(--warn); } .tag.bad { background: var(--bad-soft); color: var(--bad); }</style>
