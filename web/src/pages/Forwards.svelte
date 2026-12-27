<script lang="ts">
  import { app } from '../lib/app.svelte.ts'
  import { fromWho, sayWho, toWho, type Who } from '../lib/country.ts'
  import { extras, nameOf } from '../lib/edit.ts'
  import { parseIP, parsePrefix } from '../lib/ip.ts'
  import type { Forward } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Add from '../ui/Add.svelte'
  import Check from '../ui/Check.svelte'
  import Editor from '../ui/Editor.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'
  import WhoCountries from '../ui/WhoCountries.svelte'
  const d = $derived(app.draft!)
  let f = $state<{ at: number; wan: string; address: string; protocol: string; port: string; to: string; toPort: string; who: string; from: string[]; countries: Who } | null>(null)
  let errors = $state<Record<string, string>>({})
  function open(at: number) {
    errors = {}
    const x = d.forwards[at]
    f = x ? { at, wan: x.wan, address: x.address ?? '', protocol: x.protocol, port: String(x.port), to: x.to, toPort: String(x.to_port), who: x.from?.length ? 'lists' : 'all', from: [...(x.from ?? [])], countries: toWho(x.countries) }
      : { at, wan: d.wans[0] ? nameOf(d.wans[0]) : '', address: '', protocol: 'tcp', port: '', to: '', toPort: '', who: 'all', from: [], countries: toWho() }
  }
  // The addresses of the chosen connection, besides its own.
  const more = $derived(f ? extras(d.wans.find((w) => nameOf(w) === f!.wan)) : [])
  function save(): boolean {
    const x = f!, e: Record<string, string> = {}
    const ok = (s: string) => /^\d+$/.test(s.trim()) && Number(s) >= 1 && Number(s) <= 65535
    const toPort = x.toPort.trim() || x.port, address = more.includes(x.address) ? x.address : ''
    if (!ok(x.port)) e.port = t.errors.number(1, 65535)
    else if (d.forwards.some((o, i) => i !== x.at && o.wan === x.wan && (o.address ?? '') === address && o.protocol === x.protocol && o.port === Number(x.port))) e.port = t.forwards.twice
    if (!ok(toPort)) e.toPort = t.errors.number(1, 65535)
    const ip = parseIP(x.to.trim())
    if (ip === null) e.to = t.errors.ip
    else if (!d.networks.some((n) => { const p = parsePrefix(n.address); return p && ip > p.first && ip < p.last && ip !== p.ip })) e.to = t.forwards.outside
    if (x.who === 'lists' && !x.from.length) e.from = t.forwards.choose
    if (x.countries.mode !== 'all' && !x.countries.codes.length) e.countries = t.countries.choose
    errors = e
    if (Object.keys(e).length) return false
    const next: Forward = { wan: x.wan, ...(address ? { address } : {}), protocol: x.protocol as 'tcp' | 'udp', port: Number(x.port), to: x.to.trim(), to_port: Number(toPort), ...(x.who === 'lists' ? { from: [...x.from] } : {}), ...fromWho(x.countries) }
    if (x.at < 0) d.forwards.push(next)
    else d.forwards[x.at] = next
    return true
  }
</script>
<Page title={t.forwards.title} intro={t.forwards.intro}>
  {#snippet action()}<Add label={t.forwards.add} onclick={() => open(-1)} />{/snippet}
  <div class="card">{#if d.forwards.length}<table class="table">
    <thead><tr><th>{t.forwards.port}</th><th>{t.forwards.wan}</th><th>{t.forwards.to}</th><th>{t.forwards.from}</th></tr></thead>
    <tbody>{#each d.forwards as x, i (i)}<tr class="open" onclick={() => open(i)}>
      <td><button class="link numbers">{x.protocol.toUpperCase()} {x.port}</button></td><td data-label={t.forwards.wan}>{x.wan}{#if x.address}<span class="numbers">, {x.address}</span>{/if}</td><td data-label={t.forwards.to} class="numbers">{x.to}:{x.to_port}</td>
      <td data-label={t.forwards.from}>{#if x.from?.length}{x.from.join(', ')}{:else if !x.countries}<span class="tag warn">{t.forwards.everyone}</span>{/if}{#if x.countries}{x.from?.length ? '; ' : ''}{sayWho(x.countries)}{/if}</td>
    </tr>{/each}</tbody></table>{:else}<p class="empty">{t.forwards.empty}</p>{/if}</div>
</Page>
{#if f}
  <Editor title={t.forwards.one} onclose={() => (f = null)} onsave={save} onremove={f.at >= 0 ? () => { d.forwards.splice(f!.at, 1) } : undefined}>
    <Field label={t.forwards.wan}>{#snippet children(a)}<select {...a} bind:value={f!.wan}>{#each [...d.wans.map(nameOf), ...d.vpns.map((v) => v.name)] as w (w)}<option>{w}</option>{/each}</select>{/snippet}</Field>
    {#if more.length}<Field label={t.forwards.address} hint={t.forwards.addressHint}>{#snippet children(a)}<select {...a} bind:value={f!.address}><option value="">{t.forwards.own}</option>{#each more as x (x)}<option>{x}</option>{/each}</select>{/snippet}</Field>{/if}
    <div class="pair">
      <Field label={t.forwards.protocol}>{#snippet children(a)}<select {...a} bind:value={f!.protocol}><option value="tcp">TCP</option><option value="udp">UDP</option></select>{/snippet}</Field>
      <Field label={t.forwards.port} error={errors.port}>{#snippet children(a)}<input {...a} bind:value={f!.port} inputmode="numeric" />{/snippet}</Field>
    </div>
    <Field label={t.forwards.to} error={errors.to}>{#snippet children(a)}<input {...a} bind:value={f!.to} list="devices" autocomplete="off" />{/snippet}</Field>
    <datalist id="devices">{#each app.clients as c (c.ip)}<option value={c.ip}>{c.hostname}</option>{/each}</datalist>
    <Field label={t.forwards.toPort} error={errors.toPort}>{#snippet children(a)}<input {...a} bind:value={f!.toPort} inputmode="numeric" placeholder={f!.port} />{/snippet}</Field>
    <fieldset><legend>{t.forwards.from}</legend>
      <Check type="radio" label={t.forwards.everyone} hint={t.forwards.everyoneHint} value="all" bind:group={f.who} />
      <Check type="radio" label={t.forwards.lists} value="lists" bind:group={f.who} />
      {#if f.who === 'lists'}<div class="in">
        {#each d.lists as l (l.name)}<Check label={l.name} checked={f.from.includes(l.name)} onchange={(on) => (f!.from = on ? [...f!.from, l.name] : f!.from.filter((x) => x !== l.name))} />
        {:else}<p class="small">{t.forwards.noLists} <a href="/settings/lists">{t.forwards.makeList}</a></p>{/each}
        {#if errors.from}<p class="bad small" role="alert">{errors.from}</p>{/if}</div>{/if}
    </fieldset>
    <WhoCountries bind:who={f.countries} hint={f.who === 'lists' ? t.countries.both : ''} error={errors.countries} />
  </Editor>
{/if}
<style>.pair { display: grid; grid-template-columns: 110px 1fr; gap: 12px; align-items: start; } legend { font-weight: 500; padding: 0; margin-bottom: 4px; } .in { padding-left: 27px; }</style>
