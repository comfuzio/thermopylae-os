<script lang="ts">
  import { placeOf } from '../lib/files.ts'
  import { app } from '../lib/app.svelte.ts'
  import { sayExit } from '../lib/diff.ts'
  import { carried, vlans, clone, exitOf, freeSubnet, isReserved, label, networkProblem, renameNetwork, suggestNetwork, usesOfNetwork } from '../lib/edit.ts'
  import { parseIP, parsePrefix, suggestRange } from '../lib/ip.ts'
  import type { Network } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Add from '../ui/Add.svelte'
  import Advanced from '../ui/Advanced.svelte'
  import Check from '../ui/Check.svelte'
  import Editor from '../ui/Editor.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'
  const d = $derived(app.draft!)
  interface Form { name: string; address: string; vlan: string; dhcp: boolean; start: string; end: string; lease: string; management: boolean; ipv6: boolean; subnet: string; was: string }
  let f = $state<Form | null>(null)
  let errors = $state<Record<string, string>>({})
  const portsOf = (n: string) => d.ports.filter((p) => p.network === n || p.tagged?.includes(n)).map((p) => p.name)
  const devices = (n: string) => app.clients.filter((c) => c.network === n && c.port).length
  /** What the router says about a network's IPv6, in words. */
  function ipv6(n: Network): string {
    if (!n.ipv6) return t.off
    const s = app.status?.networks?.find((x) => x.name === n.name)
    if (!s) return t.networks.waiting
    if (s.ipv6.length) return s.ipv6.join(', ')
    const why = s.no_ipv6 ?? ''
    const vpn = /uses the VPN (\S+), which has no IPv6/.exec(why), device = /use the VPN (\S+) by their IPv4/.exec(why)
    if (vpn) return t.networks.noIPv6Vpn(vpn[1]!)
    if (device) return t.networks.noIPv6Device(device[1]!)
    if (why.includes('does not fit')) return t.networks.noIPv6Fit
    return t.networks.noIPv6[why] ?? why
  }

  function open(n: Network | null) {
    errors = {}
    const x = n ?? suggestNetwork(d)
    const range = x.dhcp ?? suggestRange(x.address)
    f = { name: x.name, address: x.address, vlan: String(x.vlan), dhcp: !!x.dhcp, start: range?.start ?? '', end: range?.end ?? '', lease: String((x.dhcp?.lease_seconds ?? 43200) / 3600), management: !!x.management, ipv6: !!x.ipv6, subnet: String(x.ipv6?.subnet ?? freeSubnet(d)), was: n?.name ?? '' }
  }
  /** A new address takes the range along. */
  function moved() {
    const p = parsePrefix(f!.address), s = parseIP(f!.start), e = parseIP(f!.end)
    if (!p || (s !== null && e !== null && s >= p.first && e <= p.last)) return
    const r = suggestRange(f!.address)
    if (r) { f!.start = r.start; f!.end = r.end }
  }
  function save(): boolean {
    const x = f!, e: Record<string, string> = {}
    const self = d.networks.find((n) => n.name === x.was)
    const others = d.networks.filter((n) => n !== self)
    if (!label.test(x.name)) e.name = t.errors.name
    else if (isReserved(x.name)) e.name = t.errors.reserved
    else if (carried(d).some((n) => n.name === x.name && n.name !== x.was)) e.name = t.errors.taken
    const vlan = Number(x.vlan)
    if (!Number.isInteger(vlan) || vlan < 1 || vlan > 4094) e.vlan = t.errors.number(1, 4094)
    else if (carried(d).some((n) => n.vlan === vlan && n.name !== x.was)) e.vlan = t.errors.vlan
    const n: Network = { name: x.name, vlan, address: x.address.trim(), ...(x.management ? { management: true } : {}) }
    if (x.ipv6) {
      const subnet = Number(x.subnet)
      const other = others.find((o) => o.ipv6?.subnet === subnet)
      if (!Number.isInteger(subnet) || subnet < 0 || subnet > 65535) e.subnet = t.errors.number(0, 65535)
      else if (other) e.subnet = t.networks.subnetTaken(other.name)
      n.ipv6 = { subnet }
    }
    e.address = networkProblem(d, n, self)
    if (x.dhcp) {
      const p = parsePrefix(n.address), a = parseIP(x.start.trim()), b = parseIP(x.end.trim())
      if (p && (a === null || b === null || a > b || a < p.first || b > p.last || (p.ip >= a && p.ip <= b))) e.range = t.errors.range
      const lease = Number(x.lease), place = self && placeOf(d, self.name) // set on the page Files
      if (!(lease >= 0.1 && lease <= 8760)) e.lease = t.errors.number(1, 8760)
      n.dhcp = { start: x.start.trim(), end: x.end.trim(), lease_seconds: Math.round(lease * 3600), ...(place ? { tftp: place } : {}), ...(self?.dhcp?.fixed ? { fixed: clone(self.dhcp.fixed) } : {}) }
    }
    errors = e
    if (Object.values(e).some(Boolean)) return false
    if (self) {
      if (self.name !== x.name) renameNetwork(d, self.name, x.name)
      d.networks[d.networks.findIndex((o) => o.name === x.name)] = n
    } else d.networks.push(n)
    return true
  }
</script>
<Page title={t.networks.title} intro={t.networks.intro}>
  {#snippet action()}<Add label={t.networks.add} onclick={() => open(null)} />{/snippet}
  <div class="card"><table class="table">
    <thead><tr><th>{t.networks.name}</th><th>{t.networks.address}</th><th>{t.networks.vlan}</th><th>{t.networks.ports}</th><th>{t.networks.via}</th><th>{t.networks.ipv6}</th><th>{t.networks.devices}</th></tr></thead>
    <tbody>{#each vlans(d) as n (n.name)}{@const ports = portsOf(n.name)}
      <tr class="open" onclick={() => open(n)}>
        <td><span class="row"><button class="link">{n.name}</button>{#if n.management}<span class="tag">{t.networks.management}</span>{/if}</span></td>
        <td data-label={t.networks.address} class="numbers">{n.address}</td><td data-label={t.networks.vlan} class="numbers">{n.vlan}</td>
        <td data-label={t.networks.ports}>{#if ports.length}{ports.join(', ')}{:else}<span class="tag warn" title={t.networks.noPorts}>{t.diff.none}</span>{/if}</td>
        <td data-label={t.networks.via}>{sayExit(exitOf(d, n.name))}</td><td data-label={t.networks.ipv6} class="numbers small">{ipv6(n)}</td><td data-label={t.networks.devices} class="numbers">{devices(n.name)}</td>
      </tr>{/each}</tbody>
  </table></div>
</Page>
{#if f}
  <Editor title={f.was ? t.diff.network(f.was) : t.networks.add} onclose={() => (f = null)} onsave={save} uses={f.was ? usesOfNetwork(d, f.was) : []}
    onremove={f.was ? () => { d.networks = clone(d.networks).filter((n) => n.name !== f!.was) } : undefined}>
    <Field label={t.networks.name} hint={t.networks.nameHint} error={errors.name}>{#snippet children(a)}<input {...a} bind:value={f!.name} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
    <Field label={t.networks.address} hint={t.networks.addressHint} error={errors.address}>{#snippet children(a)}<input {...a} bind:value={f!.address} onchange={moved} spellcheck="false" />{/snippet}</Field>
    <Check toggle label={t.networks.dhcp} bind:checked={f.dhcp} />
    {#if !f.dhcp && d.networks.find((n) => n.name === f!.was)?.dhcp?.fixed}<p class="note warn small">{t.fixed.dhcpOff}</p>{/if}
    {#if f.dhcp}
      <div class="pair">
        <Field label={t.networks.start} error={errors.range}>{#snippet children(a)}<input {...a} bind:value={f!.start} />{/snippet}</Field>
        <Field label={t.networks.end}>{#snippet children(a)}<input {...a} bind:value={f!.end} />{/snippet}</Field>
      </div>
    {/if}
    <Check toggle label={t.networks.management} hint={t.networks.managementHint} bind:checked={f.management} />
    <Check toggle label={t.networks.ipv6} hint={t.networks.ipv6Hint} bind:checked={f.ipv6} />
    {#if f.was && !portsOf(f.was).length}<p class="note">{t.networks.noPorts}</p>{/if}
    <Advanced open={!!errors.vlan || !!errors.lease || !!errors.subnet}>
      <Field label={t.networks.vlan} error={errors.vlan}>{#snippet children(a)}<input {...a} bind:value={f!.vlan} inputmode="numeric" />{/snippet}</Field>
      {#if f.dhcp}<Field label={t.networks.lease} error={errors.lease}>{#snippet children(a)}<input {...a} bind:value={f!.lease} inputmode="decimal" />{/snippet}</Field>{/if}
      {#if f.ipv6}<Field label={t.networks.subnet} hint={t.networks.subnetHint} error={errors.subnet}>{#snippet children(a)}<input {...a} bind:value={f!.subnet} inputmode="numeric" />{/snippet}</Field>{/if}
    </Advanced>
  </Editor>
{/if}
<style>.pair { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; align-items: start; }</style>
