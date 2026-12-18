<script lang="ts">
  import { app } from '../lib/app.svelte.ts'
  import { sayPlace } from '../lib/diff.ts'
  import { parsePorts } from '../lib/ip.ts'
  import type { FirewallRule } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Add from '../ui/Add.svelte'
  import Check from '../ui/Check.svelte'
  import Editor from '../ui/Editor.svelte'
  import Field from '../ui/Field.svelte'
  import Net from '../ui/Net.svelte'
  import Order from '../ui/Order.svelte'
  import Page from '../ui/Page.svelte'
  const d = $derived(app.draft!)
  let f = $state<{ at: number; from: string; to: string; protocol: string; ports: string; action: string; lists: string[] } | null>(null)
  let error = $state('')
  function open(at: number) {
    error = ''
    const x: FirewallRule = d.firewall[at] ?? { from: d.networks[0]?.name ?? 'any', to: d.networks[1]?.name ?? 'internet', action: 'accept' }
    f = { at, from: x.from, to: x.to, protocol: x.protocol ?? '', ports: x.ports?.join(', ') ?? '', action: x.action, lists: [...(x.to_lists ?? [])] }
  }
  function save(): boolean {
    const x = f!
    const ports = x.protocol === 'tcp' || x.protocol === 'udp' ? parsePorts(x.ports) : []
    error = ports ? '' : t.errors.ports
    if (!ports) return false
    const rule: FirewallRule = { from: x.from, to: x.to, ...(x.protocol ? { protocol: x.protocol } : {}), ...(ports.length ? { ports } : {}), action: x.action as FirewallRule['action'], ...(x.lists.length ? { to_lists: d.lists.map((l) => l.name).filter((n) => x.lists.includes(n)) } : {}) }
    if (x.at < 0) d.firewall.push(rule)
    else d.firewall[x.at] = rule
    return true
  }
</script>
<Page title={t.firewall.title} intro={t.firewall.intro}>
  {#snippet action()}<Add label={t.firewall.add} onclick={() => open(-1)} />{/snippet}
  <div class="card">{#if d.firewall.length}<table class="table">
    <thead><tr><th>{t.firewall.action}</th><th>{t.firewall.from}</th><th>{t.firewall.to}</th><th>{t.rules.match}</th><th>{t.rules.order}</th></tr></thead>
    <tbody>{#each d.firewall as x, i (i)}<tr class="open" onclick={() => open(i)}>
      <td><button class="link"><span class="state"><span class="dot" class:up={x.action === 'accept'} class:down={x.action === 'drop'}></span>{i + 1}. {t.firewall[x.action]}</span></button></td>
      <td data-label={t.firewall.from}>{#if d.networks.some((n) => n.name === x.from)}<Net name={x.from} />{:else}{sayPlace(x.from)}{/if}</td><td data-label={t.firewall.to}>{#if d.networks.some((n) => n.name === x.to)}<Net name={x.to} />{:else}{sayPlace(x.to)}{/if}</td>
      <td data-label={t.rules.match}>{x.protocol ? `${x.protocol.toUpperCase()} ${x.ports?.join(', ') ?? ''}` : t.rules.everything}{#if x.to_lists?.length} {t.rules.to(x.to_lists.join(', '))}{/if}</td><td data-label={t.rules.order}><Order list={d.firewall} {i} /></td>
    </tr>{/each}</tbody></table>{:else}<p class="empty">{t.firewall.empty}</p>{/if}</div>
</Page>
{#if f}
  <Editor title={t.firewall.one} onclose={() => (f = null)} onsave={save} onremove={f.at >= 0 ? () => { d.firewall.splice(f!.at, 1) } : undefined}>
    <fieldset><legend>{t.firewall.action}</legend><Check type="radio" label={t.firewall.accept} value="accept" bind:group={f.action} /><Check type="radio" label={t.firewall.drop} value="drop" bind:group={f.action} /></fieldset>
    <Field label={t.firewall.from}>{#snippet children(a)}<select {...a} bind:value={f!.from}><option value="any">{t.rules.anywhere}</option>{#each d.networks as n (n.name)}<option>{n.name}</option>{/each}</select>{/snippet}</Field>
    <Field label={t.firewall.to}>{#snippet children(a)}<select {...a} bind:value={f!.to}><option value="any">{t.rules.anywhere}</option><option value="internet">{t.rules.internet}</option>{#each d.networks as n (n.name)}<option>{n.name}</option>{/each}</select>{/snippet}</Field>
    <Field label={t.rules.protocol}>{#snippet children(a)}<select {...a} bind:value={f!.protocol}><option value="">{t.rules.all}</option><option value="tcp">TCP</option><option value="udp">UDP</option><option value="icmp">ICMP</option></select>{/snippet}</Field>
    {#if f.protocol === 'tcp' || f.protocol === 'udp'}<Field label={t.rules.ports} hint={t.rules.portsHint} {error}>{#snippet children(a)}<input {...a} bind:value={f!.ports} />{/snippet}</Field>{/if}
    {#if d.lists.length}<fieldset><legend>{t.firewall.lists}</legend><p class="soft small">{t.firewall.listsHint}</p>
      {#each d.lists as l (l.name)}<Check label={l.name} checked={f.lists.includes(l.name)} onchange={(on) => { f!.lists = on ? [...f!.lists, l.name] : f!.lists.filter((n) => n !== l.name) }} />{/each}
    </fieldset>{/if}
  </Editor>
{/if}
<style>legend { font-weight: 500; padding: 0; margin-bottom: 4px; }</style>
