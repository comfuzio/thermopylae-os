<script lang="ts">
  import { app } from '../lib/app.svelte.ts'
  import { sayExit } from '../lib/diff.ts'
  import { isReserved, label, nameOf, renameExit, usesOfExit } from '../lib/edit.ts'
  import { parseIP, parsePorts, parsePrefix } from '../lib/ip.ts'
  import type { Group, Rule } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Add from '../ui/Add.svelte'
  import Advanced from '../ui/Advanced.svelte'
  import Check from '../ui/Check.svelte'
  import Editor from '../ui/Editor.svelte'
  import Field from '../ui/Field.svelte'
  import Icon from '../ui/Icon.svelte'
  import Order from '../ui/Order.svelte'
  import Page from '../ui/Page.svelte'
  const d = $derived(app.draft!)
  let errors = $state<Record<string, string>>({})

  let r = $state<{ at: number; network: string; source: string; dest: string; protocol: string; ports: string; via: string } | null>(null)
  function openRule(at: number) {
    errors = {}
    const x: Rule = d.rules[at] ?? { via: 'default' }
    r = { at, network: x.network ?? '', source: x.source ?? '', dest: x.dest ?? '', protocol: x.protocol ?? '', ports: x.ports?.join(', ') ?? '', via: x.via }
  }
  /** A single address is a range of one. */
  const range = (s: string) => (parseIP(s.trim()) !== null ? `${s.trim()}/32` : s.trim())
  function saveRule(): boolean {
    const x = r!, e: Record<string, string> = {}, source = range(x.source), dest = range(x.dest)
    if (source && !parsePrefix(source)) e.source = t.errors.prefix
    if (dest && !parsePrefix(dest)) e.dest = t.errors.prefix
    const withPorts = x.protocol === 'tcp' || x.protocol === 'udp'
    const ports = withPorts ? parsePorts(x.ports) : []
    if (!ports) e.ports = t.errors.ports
    errors = e
    if (Object.keys(e).length) return false
    const rule: Rule = { ...(x.network ? { network: x.network } : {}), ...(source ? { source } : {}), ...(dest ? { dest } : {}), ...(x.protocol ? { protocol: x.protocol } : {}), ...(ports!.length ? { ports: ports! } : {}), via: x.via }
    if (x.at < 0) d.rules.push(rule)
    else d.rules[x.at] = rule
    return true
  }

  let g = $state<{ was: string; name: string; down: string; members: { wan: string; on: boolean; tier: string; weight: string }[] } | null>(null)
  function openGroup(x: Group | null) {
    errors = {}
    g = { was: x?.name ?? '', name: x?.name ?? '', down: x?.when_all_down ?? 'block', members: [...d.wans.map(nameOf), ...d.vpns.map((v) => v.name)].map((wan) => {
      const m = x?.members.find((y) => y.wan === wan)
      return { wan, on: !!m, tier: String(m?.tier ?? 1), weight: String(m?.weight ?? 1) }
    }) }
  }
  function saveGroup(): boolean {
    const x = g!, e: Record<string, string> = {}
    const on = x.members.filter((m) => m.on)
    if (!label.test(x.name)) e.name = t.errors.name
    else if (isReserved(x.name)) e.name = t.errors.reserved
    else if (x.name !== x.was && [...d.ports.map((p) => p.name), ...d.vpns.map((v) => v.name), ...d.groups.map((o) => o.name)].includes(x.name)) e.name = t.errors.taken
    if (!on.length) e.members = t.groups.needs
    const whole = (s: string) => Number.isInteger(Number(s)) && Number(s) >= 1 && Number(s) <= 100
    if (on.some((m) => !whole(m.tier) || !whole(m.weight))) e.members = t.errors.number(1, 100)
    errors = e
    if (Object.keys(e).length) return false
    if (x.was && x.was !== x.name) renameExit(d, x.was, x.name)
    const next: Group = { name: x.name, members: on.map((m) => ({ wan: m.wan, tier: Number(m.tier), weight: Number(m.weight) })), when_all_down: x.down as 'block' | 'default' }
    if (x.was) d.groups[d.groups.findIndex((o) => o.name === x.name)] = next
    else d.groups.push(next)
    return true
  }
  const says = (x: Rule) => [x.source, x.dest && t.rules.to(x.dest), x.protocol && x.protocol.toUpperCase() + (x.ports?.length ? ` ${x.ports.join(', ')}` : '')].filter(Boolean).join(', ') || t.rules.everything
</script>
<Page title={t.rules.title} intro={t.rules.intro}>
  {#snippet action()}<Add label={t.rules.add} onclick={() => openRule(-1)} />{/snippet}
  <div class="card">{#if d.rules.length}<table class="table">
    <thead><tr><th>{t.rules.network}</th><th>{t.rules.match}</th><th>{t.rules.via}</th><th>{t.rules.order}</th></tr></thead>
    <tbody>{#each d.rules as x, i (i)}<tr class="open" onclick={() => openRule(i)}>
      <td><button class="link">{i + 1}. {x.network ?? t.rules.any}</button></td><td data-label={t.rules.match}>{says(x)}</td><td data-label={t.rules.via}>{sayExit(x.via)}</td><td data-label={t.rules.order}><Order list={d.rules} {i} /></td>
    </tr>{/each}</tbody></table>{:else}<p class="empty">{t.rules.empty}</p>{/if}</div>
  <div class="spread top"><div><h2>{t.groups.title}</h2><p class="soft">{t.groups.intro}</p></div><Add label={t.groups.add} onclick={() => openGroup(null)} /></div>
  <div class="card">{#if d.groups.length}<table class="table">
    <thead><tr><th>{t.groups.name}</th><th>{t.groups.members}</th><th>{t.groups.down}</th></tr></thead>
    <tbody>{#each d.groups as x (x.name)}<tr class="open" onclick={() => openGroup(x)}>
      <td><button class="link">{x.name}</button></td><td data-label={t.groups.members}>{x.members.map((m) => `${m.wan} (${t.groups.share(m.tier ?? 1, m.weight ?? 1)})`).join('; ')}</td>
      <td data-label={t.groups.down}>{#if x.when_all_down !== 'default'}<span class="state"><Icon name="lock" size={16} /> {t.groups.kill}</span>{:else}{t.groups.fallback}{/if}</td>
    </tr>{/each}</tbody></table>{:else}<p class="empty">{t.groups.empty}</p>{/if}</div>
</Page>
{#if r}
  <Editor title={t.rules.one} onclose={() => (r = null)} onsave={saveRule} onremove={r.at >= 0 ? () => { d.rules.splice(r!.at, 1) } : undefined}>
    <Field label={t.rules.network}>{#snippet children(a)}<select {...a} bind:value={r!.network}><option value="">{t.rules.any}</option>{#each d.networks as n (n.name)}<option>{n.name}</option>{/each}</select>{/snippet}</Field>
    <Field label={t.rules.via} hint={t.rules.dnsHint}>{#snippet children(a)}<select {...a} bind:value={r!.via}><option value="default">{t.rules.automatic}</option>
      <optgroup label={t.rules.exits.wans}>{#each d.wans as w (nameOf(w))}<option>{nameOf(w)}</option>{/each}</optgroup>
      {#if d.vpns.length}<optgroup label={t.rules.exits.vpns}>{#each d.vpns as v (v.name)}<option>{v.name}</option>{/each}</optgroup>{/if}
      {#if d.groups.length}<optgroup label={t.rules.exits.groups}>{#each d.groups as x (x.name)}<option>{x.name}</option>{/each}</optgroup>{/if}</select>{/snippet}</Field>
    <Advanced open={!!(r.source || r.dest || r.protocol)}>
      <Field label={t.rules.source} hint={t.rules.sourceHint} error={errors.source}>{#snippet children(a)}<input {...a} bind:value={r!.source} />{/snippet}</Field>
      <Field label={t.rules.dest} hint={t.rules.destHint} error={errors.dest}>{#snippet children(a)}<input {...a} bind:value={r!.dest} />{/snippet}</Field>
      <Field label={t.rules.protocol}>{#snippet children(a)}<select {...a} bind:value={r!.protocol}><option value="">{t.rules.all}</option><option value="tcp">TCP</option><option value="udp">UDP</option><option value="icmp">ICMP</option></select>{/snippet}</Field>
      {#if r.protocol === 'tcp' || r.protocol === 'udp'}<Field label={t.rules.ports} hint={t.rules.portsHint} error={errors.ports}>{#snippet children(a)}<input {...a} bind:value={r!.ports} />{/snippet}</Field>{/if}
    </Advanced>
  </Editor>
{/if}
{#if g}
  <Editor title={g.was ? t.diff.group(g.was) : t.groups.add} onclose={() => (g = null)} onsave={saveGroup} uses={g.was ? usesOfExit(d, g.was) : []} onremove={g.was ? () => { d.groups = d.groups.filter((x) => x.name !== g!.was) } : undefined}>
    <Field label={t.groups.name} hint={t.errors.name} error={errors.name}>{#snippet children(a)}<input {...a} bind:value={g!.name} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
    <fieldset><legend>{t.groups.members}</legend><p class="soft small">{t.internet.tierHint}</p>
      {#each g.members as m (m.wan)}<div class="member"><Check label={m.wan} bind:checked={m.on} />
        {#if m.on}<label><span class="soft small">{t.groups.tier}</span><input bind:value={m.tier} inputmode="numeric" /></label><label><span class="soft small">{t.groups.weight}</span><input bind:value={m.weight} inputmode="numeric" /></label>{/if}</div>{/each}
      {#if errors.members}<p class="bad small" role="alert">{errors.members}</p>{/if}</fieldset>
    <fieldset><legend>{t.groups.down}</legend><Check type="radio" label={t.groups.block} value="block" bind:group={g.down} /><Check type="radio" label={t.groups.fallback} value="default" bind:group={g.down} /></fieldset>
  </Editor>
{/if}
<style>
  .top { margin-top: 14px; } legend { font-weight: 500; padding: 0; margin-bottom: 4px; }
  .member { display: grid; grid-template-columns: 1fr 80px 80px; gap: 10px; align-items: center; min-height: 58px; } .member label { display: grid; }
</style>
