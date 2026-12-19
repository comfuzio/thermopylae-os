<script lang="ts">
  import { app } from '../lib/app.svelte.ts'
  import { host, parseIP, parsePrefix } from '../lib/ip.ts'
  import type { WAN } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Advanced from '../ui/Advanced.svelte'
  import Check from '../ui/Check.svelte'
  import Editor from '../ui/Editor.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'
  import State from '../ui/State.svelte'
  const d = $derived(app.draft!)
  let f = $state<{ port: string; addressing: string; address: string; gateway: string; username: string; password: string; vlan: string; down: string; up: string; tier: string; weight: string; check: string; ipv6: boolean } | null>(null)
  let errors = $state<Record<string, string>>({})
  const live = (port: string) => app.status?.wans.find((w) => w.port === port)
  const automatic = '86.54.11.100, 9.9.9.9'
  function open(w: WAN) {
    errors = {}
    const check = (w.check ?? []).join(', ')
    f = { port: w.port, addressing: w.addressing, address: w.address ?? '', gateway: w.gateway ?? '', username: w.username ?? '', password: '', vlan: w.vlan ? String(w.vlan) : '', down: w.down_kbit ? String(w.down_kbit / 1000) : '', up: w.up_kbit ? String(w.up_kbit / 1000) : '', tier: String(w.tier ?? 1), weight: String(w.weight ?? 1), check: check === automatic ? '' : check, ipv6: w.ipv6 === 'auto' }
  }
  function save(): boolean {
    const x = f!, e: Record<string, string> = {}
    if (x.addressing === 'static') {
      if (!parsePrefix(x.address.trim())) e.address = t.errors.prefix
      if (parseIP(x.gateway.trim()) === null || host(x.address.trim()) === x.gateway.trim()) e.gateway = t.errors.ip
    }
    // The router never shows a password. An empty field keeps the one it has.
    const password = x.password || (d.wans.find((w) => w.port === x.port)?.password ?? '')
    if (x.addressing === 'pppoe') {
      if (!x.username.trim()) e.username = t.internet.needed
      if (!password) e.password = t.internet.needed
    }
    const vlan = x.vlan.trim() ? Number(x.vlan) : 0
    if (x.vlan.trim() && !(Number.isInteger(vlan) && vlan >= 1 && vlan <= 4094)) e.vlan = t.errors.number(1, 4094)
    const rate = (s: string) => Math.round(Number(s.replace(',', '.')) * 1000)
    const down = rate(x.down), up = rate(x.up)
    if (Number.isNaN(down) || Number.isNaN(up) || down < 0 || up < 0 || down > 0 !== up > 0) e.speed = t.internet.both
    const whole = (s: string) => Number.isInteger(Number(s)) && Number(s) >= 1 && Number(s) <= 100
    if (!whole(x.tier)) e.tier = t.errors.number(1, 100)
    if (!whole(x.weight)) e.weight = t.errors.number(1, 100)
    const check = x.check.split(/[\s,]+/).filter(Boolean)
    if (check.some((c) => parseIP(c) === null)) e.check = t.errors.ip
    errors = e
    if (Object.keys(e).length) return false
    const i = d.wans.findIndex((w) => w.port === x.port)
    const was = d.wans[i]!
    const same = !check.length && (was.check ?? []).join(', ') === automatic
    d.wans[i] = {
      port: was.port, path: was.path, addressing: x.addressing as WAN['addressing'],
      ...(x.addressing === 'static' ? { address: x.address.trim(), gateway: x.gateway.trim() } : {}),
      ...(x.addressing === 'pppoe' ? { username: x.username.trim(), password } : {}), ...(vlan ? { vlan } : {}),
      tier: Number(x.tier), weight: Number(x.weight), ...(same ? { check: was.check! } : check.length ? { check } : {}), ...(down ? { down_kbit: down, up_kbit: up } : {}),
      ...(x.ipv6 ? { ipv6: 'auto' as const } : {}),
    }
    return true
  }
</script>
<Page title={t.internet.title} intro={t.internet.intro}>
  <div class="card"><table class="table">
    <thead><tr><th>{t.internet.port}</th><th>{t.internet.status}</th><th>{t.internet.addressing}</th><th>{t.internet.speed}</th><th>{t.internet.role}</th></tr></thead>
    <tbody>{#each d.wans as w (w.port)}
      <tr class="open" onclick={() => open(w)}>
        <td><button class="link">{w.port}</button></td>
        <td data-label={t.internet.status}><State up={live(w.port)?.up} /></td>
        <td data-label={t.internet.addressing} class="numbers">{live(w.port)?.address || w.address || t.dashboard.noAddress}{#if live(w.port)?.problem}<br /><span class="small warn">{t.dashboard.problems[live(w.port)!.problem!] ?? live(w.port)!.problem}</span>{/if}{#if w.ipv6}<br /><span class="small soft" title={t.internet.prefix}>{live(w.port)?.prefix6 ?? (live(w.port)?.address6 ? t.internet.noPrefix : t.internet.noIPv6)}</span>{/if}</td>
        <td data-label={t.internet.speed} class="numbers">{w.down_kbit ? `↓ ${w.down_kbit / 1000}  ↑ ${(w.up_kbit ?? 0) / 1000} Mbit/s` : t.off}</td>
        <td data-label={t.internet.role}>{t.groups.share(w.tier ?? 1, w.weight ?? 1)}</td>
      </tr>{/each}</tbody>
  </table></div>
</Page>
{#if f}
  <Editor title={t.diff.wan(f.port)} onclose={() => (f = null)} onsave={save}>
    <fieldset><legend>{t.internet.addressing}</legend>
      <Check type="radio" label={t.internet.dhcp} value="dhcp" bind:group={f.addressing} /><Check type="radio" label={t.internet.pppoe} value="pppoe" bind:group={f.addressing} /><Check type="radio" label={t.internet.static} value="static" bind:group={f.addressing} />
    </fieldset>
    {#if f.addressing === 'static'}
      <Field label={t.internet.address} hint={t.internet.addressHint} error={errors.address}>{#snippet children(a)}<input {...a} bind:value={f!.address} />{/snippet}</Field>
      <Field label={t.internet.gateway} error={errors.gateway}>{#snippet children(a)}<input {...a} bind:value={f!.gateway} />{/snippet}</Field>
    {:else if f.addressing === 'pppoe'}
      <Field label={t.internet.username} hint={t.internet.login} error={errors.username}>{#snippet children(a)}<input {...a} bind:value={f!.username} autocomplete="off" autocapitalize="none" spellcheck="false" />{/snippet}</Field>
      <Field label={t.internet.password} error={errors.password}>{#snippet children(a)}<input {...a} type="password" bind:value={f!.password} autocomplete="new-password" placeholder={d.wans.find((w) => w.port === f!.port)?.password ? t.internet.keep : ''} />{/snippet}</Field>
      <Field label={t.internet.vlan} hint={t.internet.vlanHint} error={errors.vlan}>{#snippet children(a)}<input {...a} bind:value={f!.vlan} inputmode="numeric" placeholder={t.internet.noVlan} />{/snippet}</Field>
    {/if}
    <Check toggle label={t.internet.ipv6} hint={t.internet.ipv6Hint} bind:checked={f.ipv6} />
    <fieldset><legend>{t.internet.speed}</legend><p class="soft small hint">{t.internet.speedHint}</p>
      <div class="pair">
        <Field label={t.internet.down} error={errors.speed}>{#snippet children(a)}<input {...a} bind:value={f!.down} inputmode="decimal" />{/snippet}</Field>
        <Field label={t.internet.up}>{#snippet children(a)}<input {...a} bind:value={f!.up} inputmode="decimal" />{/snippet}</Field>
      </div></fieldset>
    <Field label={t.internet.tier} hint={t.internet.tierHint} error={errors.tier}>{#snippet children(a)}<input {...a} bind:value={f!.tier} inputmode="numeric" />{/snippet}</Field>
    <Field label={t.internet.weight} hint={t.internet.weightHint} error={errors.weight}>{#snippet children(a)}<input {...a} bind:value={f!.weight} inputmode="numeric" />{/snippet}</Field>
    <Advanced open={!!errors.check || !!errors.vlan}>
      {#if f.addressing !== 'pppoe'}<Field label={t.internet.vlan} hint={t.internet.vlanHint} error={errors.vlan}>{#snippet children(a)}<input {...a} bind:value={f!.vlan} inputmode="numeric" placeholder={t.internet.noVlan} />{/snippet}</Field>{/if}
      <Field label={t.internet.check} hint={t.internet.checkHint} error={errors.check}>{#snippet children(a)}<input {...a} bind:value={f!.check} placeholder={automatic} />{/snippet}</Field>
    </Advanced>
  </Editor>
{/if}
<style>.pair { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; align-items: start; } legend { font-weight: 500; padding: 0; margin-bottom: 4px; } .hint { margin-bottom: 10px; }</style>
