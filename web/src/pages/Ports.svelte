<script lang="ts">
  import { onMount } from 'svelte'
  import { app } from '../lib/app.svelte.ts'
  import { carried, vlans, clone, freeName, freePath, isReserved, onPort, portName, renameExit, slow, usesOfExit, usesOfNetwork } from '../lib/edit.ts'
  import { bits, link } from '../lib/format.ts'
  import type { Port, Role } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Advanced from '../ui/Advanced.svelte'
  import Check from '../ui/Check.svelte'
  import Editor from '../ui/Editor.svelte'
  import Field from '../ui/Field.svelte'
  import Front from '../ui/Front.svelte'
  import Page from '../ui/Page.svelte'
  const d = $derived(app.draft!)
  const roles: Role[] = ['wan', 'lan', 'trunk', 'disabled']
  let edit = $state<{ p: Port; was: Port | null; mtu: string } | null>(null)
  let speed = $state('0')
  let errors = $state<Record<string, string>>({})
  const seen = $derived(app.status?.ports.find((p) => p.mac === edit?.p.mac))
  /** Also the chosen one, if the card is missing now. */
  const speeds = $derived([...new Set([...(seen?.speeds ?? []), ...(edit?.p.speed ? [edit.p.speed] : [])])].sort((a, b) => a - b))
  const loops = $derived((app.status?.ports ?? []).filter((p) => p.loop))
  /** Networks on more than one port: between those, the router is a switch. */
  const switched = $derived(carried(d).map((n) => ({ name: n.name, ports: d.ports.filter((p) => (p.role === 'lan' || p.role === 'trunk') && (p.network === n.name || p.tagged?.includes(n.name))).map((p) => p.name) })).filter((n) => n.ports.length > 1))
  const uses = $derived(edit?.was?.role === 'wan' && edit.p.role !== 'wan' ? usesOf(edit.was.name) : [])
  /** Who needs what this port brings. */
  function usesOf(port: string): string[] {
    const { wans, through } = onPort(d, port)
    return [...wans.flatMap((w) => usesOfExit(d, w)), ...through.flatMap((x) => usesOfNetwork(d, x))]
  }

  function open(mac: string) {
    errors = {}
    const was = d.ports.find((p) => p.mac === mac)
    const found = app.status?.ports.find((p) => p.mac === mac)
    speed = String(was?.speed ?? 0)
    const p: Port = was ? clone(was) : { name: portName.test(found?.name ?? '') ? found!.name : freeName(d.ports.map((x) => x.name), 'port'), mac, role: 'lan', network: vlans(d)[0]?.name ?? '' }
    edit = { p: { tagged: [], network: '', ...p }, was: was ?? null, mtu: p.mtu ? String(p.mtu) : '' }
  }
  onMount(() => {
    const mac = history.state?.port
    if (mac) { history.replaceState(null, ''); open(mac) }
  })
  function role(r: string) {
    if (r === 'lan' && !edit!.p.network) edit!.p.network = vlans(d)[0]?.name ?? ''
  }
  function tag(n: string, on: boolean) { edit!.p.tagged = carried(d).map((x) => x.name).filter((x) => (x === n ? on : edit!.p.tagged!.includes(x))) }

  function save(): boolean {
    const { p, was, mtu } = edit!
    const e: Record<string, string> = {}
    const others = [...d.ports.filter((x) => x.mac !== p.mac).map((x) => x.name), ...d.vpns.map((v) => v.name), ...d.groups.map((g) => g.name), ...d.wans.flatMap((w) => w.name ?? [])]
    if (!portName.test(p.name)) e.name = t.errors.portName
    else if (isReserved(p.name)) e.name = t.errors.reserved
    else if (others.includes(p.name)) e.name = t.errors.taken
    if (p.role === 'lan' && !p.network) e.network = t.ports.needsNetwork
    const tagged = p.tagged!.filter((n) => n !== p.network)
    if (p.role === 'trunk' && !tagged.length) e.tagged = t.ports.needsTagged
    if (mtu && !(Number(mtu) >= 1280 && Number(mtu) <= 9216)) e.mtu = t.errors.number(1280, 9216)
    if (uses.length) e.role = t.ports.inUse(uses.join(', '))
    errors = e
    if (Object.keys(e).length) return false
    if (was && was.name !== p.name) renameExit(d, was.name, p.name)
    const carries = p.role === 'lan' || p.role === 'trunk'
    const next: Port = { name: p.name, mac: p.mac, role: p.role, ...(carries && p.network ? { network: p.network } : {}), ...(p.role === 'trunk' ? { tagged } : {}), ...(mtu ? { mtu: Number(mtu) } : {}), ...(p.speed ? { speed: p.speed } : {}) }
    const i = d.ports.findIndex((x) => x.mac === p.mac)
    if (i >= 0) d.ports[i] = next
    else d.ports.push(next)
    if (p.role === 'wan' && ![...d.wans, ...d.through].some((x) => x.port === p.name)) {
      // Choosing another role and coming back must give the same connection again.
      const before = app.base!.wans.find((w) => w.port === (app.base!.ports.find((x) => x.mac === p.mac)?.name ?? ''))
      d.wans.push(before ? { ...clone(before), port: p.name } : { port: p.name, path: freePath(d), addressing: 'dhcp' })
    }
    if (p.role !== 'wan') {
      d.wans = d.wans.filter((w) => w.port !== p.name)
      d.through = d.through.filter((x) => x.port !== p.name)
    }
    return true
  }
</script>
<Page title={t.ports.title} intro={t.ports.intro}>
  <Front onopen={open} selected={edit?.p.mac ?? ''} />
  {#each loops as p (p.mac)}<p class="note warn" role="alert">{t.ports.loop(p.name, p.loop!.with, p.loop!.networks.join(', '))}</p>{/each}
  {#if switched.length}
    <section class="note" aria-labelledby="switch">
      <h2 id="switch">{t.ports.switch}</h2>
      <p>{t.ports.switchIntro}</p>
      <ul class="plain">{#each switched as n (n.name)}<li><b>{n.name}</b>: {n.ports.join(', ')}</li>{/each}</ul>
      <details><summary>{t.ports.switchMore}</summary><ul>{#each t.ports.switchHints as h (h)}<li>{h}</li>{/each}</ul></details>
    </section>
  {/if}
  {#if edit}
    <Editor title={t.diff.port(edit.was?.name ?? edit.p.name)} onclose={() => (edit = null)} onsave={save}>
      <dl>
        <dt>{t.ports.link}</dt><dd><span class="state"><span class="dot" class:up={seen?.state === 'UP'}></span>{!seen ? t.ports.missing : seen.state === 'UP' ? (seen.speed ? t.ports.speedNow(link(seen.speed), !!seen.half) : t.ports.up) : t.ports.down}</span></dd>
        {#if seen}<dt>{t.ports.now}</dt><dd class="numbers">↓ {bits(app.now[seen.name]?.rx_bps ?? 0)} &nbsp; ↑ {bits(app.now[seen.name]?.tx_bps ?? 0)}</dd>{/if}
        <dt>{t.ports.mac}</dt><dd class="mono">{edit.p.mac}</dd>
      </dl>
      {#if slow(seen) && !edit.p.speed}<p class="note small">{t.ports.slow(link(seen!.speed!), link(Math.max(...seen!.speeds!)))}</p>{/if}
      <Field label={t.ports.name} hint={t.errors.portName} error={errors.name}>{#snippet children(a)}<input {...a} bind:value={edit!.p.name} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
      <fieldset>
        <legend>{t.ports.role}</legend>
        {#each roles as r (r)}<Check type="radio" label={t.roles[r]} hint={t.ports.roleHint[r]} value={r} bind:group={edit.p.role as string} onpick={role} />{/each}
        {#if errors.role}<p class="bad small" role="alert">{errors.role}</p>{/if}
      </fieldset>
      {#if edit.p.role === 'lan'}
        <Field label={t.ports.network} error={errors.network}>{#snippet children(a)}<select {...a} bind:value={edit!.p.network}>{#each carried(d) as n (n.name)}<option value={n.name}>{n.name} (VLAN {n.vlan})</option>{/each}</select>{/snippet}</Field>
      {:else if edit.p.role === 'trunk'}
        <Field label={t.ports.untagged}>{#snippet children(a)}<select {...a} bind:value={edit!.p.network}><option value="">{t.ports.noUntagged}</option>{#each carried(d) as n (n.name)}<option value={n.name}>{n.name} (VLAN {n.vlan})</option>{/each}</select>{/snippet}</Field>
        <fieldset><legend>{t.ports.tagged}</legend>
          {#each carried(d).filter((n) => n.name !== edit!.p.network) as n (n.name)}<Check label="{n.name} (VLAN {n.vlan})" checked={edit.p.tagged!.includes(n.name)} onchange={(on) => tag(n.name, on)} />{/each}
          {#if errors.tagged}<p class="bad small" role="alert">{errors.tagged}</p>{/if}
        </fieldset>
      {/if}
      {#if speeds.length > 1 && edit.p.role !== 'disabled'}
        <Field label={t.ports.speed} hint={t.ports.speedHint}>{#snippet children(a)}<select {...a} bind:value={speed} onchange={() => (edit!.p.speed = Number(speed))}><option value="0">{t.ports.speedAuto}</option>{#each speeds as s (s)}<option value={String(s)}>{t.ports.speedOnly(link(s))}</option>{/each}</select>{/snippet}</Field>
      {/if}
      <Advanced open={!!errors.mtu}>
        <Field label={t.ports.mtu} hint={t.ports.mtuHint} error={errors.mtu}>{#snippet children(a)}<input {...a} bind:value={edit!.mtu} inputmode="numeric" placeholder="1500" />{/snippet}</Field>
      </Advanced>
    </Editor>
  {/if}
</Page>
<style>
  .note { margin: 0; } h2 { font-size: 14px; margin: 0 0 4px; } .note p { margin: 0; }
  ul { margin: 4px 0; padding-left: 18px; } .plain { list-style: none; padding: 0; } summary { cursor: pointer; margin-top: 6px; } details li { margin: 4px 0; }
  dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 18px; } dt { color: var(--soft); }
  legend { font-weight: 500; margin-bottom: 6px; padding: 0; }
</style>
