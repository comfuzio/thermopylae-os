<script lang="ts">
  // Countries: from where open ports can be reached, and where networks cannot go.
  import { message } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { countries } from '../lib/countries.svelte.ts'
  import { country, fromWho, sayCodes, sayWho, tidy, toWho, type Who } from '../lib/country.ts'
  import { list } from '../lib/diff.ts'
  import { nameOf } from '../lib/edit.ts'
  import { ago, exact } from '../lib/format.ts'
  import type { CountryAnswer, CountryRuleStatus } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import CountryPicker from '../ui/CountryPicker.svelte'
  import Editor from '../ui/Editor.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'
  import WhoCountries from '../ui/WhoCountries.svelte'
  const T = t.countries
  const d = $derived(app.draft!), s = $derived(countries.status)
  $effect(() => countries.watch())

  const refused = (kind: string, name: string) => s?.rules.find((r) => r.kind === kind && r.name === name)?.refused
  const blocked = (network: string) => d.countries?.networks?.find((n) => n.network === network)?.block ?? []
  const used = $derived(d.forwards.some((f) => f.countries) || !!d.wireguard?.some((w) => w.countries) || !!d.countries?.networks?.length)
  /** Every port that is open to the internet. */
  const ports = $derived([
    ...d.forwards.map((x, at) => ({ kind: 'forward' as const, at, name: t.uses.forward(x.port), more: `${x.protocol.toUpperCase()}, ${x.address ?? x.wan}, ${x.to}`, who: x.countries, key: `${x.wan} ${x.address ? `${x.address} ` : ''}${x.protocol.toUpperCase()} ${x.port}`, off: false })),
    ...(d.wireguard ?? []).map((x, at) => ({ kind: 'wireguard' as const, at, name: t.wg.titled(x.name), more: `UDP ${x.port ?? 51820}, ${x.wans?.length ? x.wans.join(', ') : d.wans.map(nameOf).join(', ')}`, who: x.countries, key: x.name, off: !!x.off })),
  ])

  let port = $state<{ kind: 'forward' | 'wireguard'; at: number; title: string; who: Who } | null>(null)
  let net = $state<{ name: string; codes: string[] } | null>(null)
  let error = $state('')
  function savePort(): boolean {
    const p = port!
    if (p.who.mode !== 'all' && !p.who.codes.length) { error = T.choose; return false }
    const x = p.kind === 'forward' ? d.forwards[p.at]! : d.wireguard![p.at]!
    delete x.countries
    Object.assign(x, fromWho($state.snapshot(p.who)))
    return true
  }
  function put(change: NonNullable<typeof d.countries>) {
    const next = tidy({ ...$state.snapshot(d.countries), ...change })
    if (next) d.countries = next
    else delete d.countries
  }
  function saveNet(): boolean {
    const { name, codes } = $state.snapshot(net)!, had = $state.snapshot(d.countries?.networks) ?? [], block = [...codes].sort()
    put({ networks: had.some((n) => n.network === name) ? had.map((n) => (n.network === name ? { network: name, block } : n)) : [...had, { network: name, block }] })
    return true
  }

  // What is typed stays as it is until it says something else.
  let typed = $state<string | null>(null)
  const entries = (x: string) => x.split(/[\s,;]+/).filter(Boolean)
  const looksRight = (x: string) => /^\d{1,3}(\.\d{1,3}){3}(\/\d{1,2})?$/.test(x) || (/^[0-9a-f:]+(\/\d{1,3})?$/i.test(x) && x.includes(':'))
  const wrong = $derived(entries(typed ?? '').find((x) => !looksRight(x)))
  const allow = $derived((d.countries?.allow ?? []).join('\n'))

  let address = $state(''), answer = $state<CountryAnswer | null>(null), problem = $state(''), asked = $state(false), failed = $state('')
  async function find(e: SubmitEvent) {
    e.preventDefault(); answer = null; problem = ''
    try { answer = await countries.find(address.trim()) } catch (x) { problem = message(x) }
  }
  async function update() {
    failed = ''
    try { await countries.update(); asked = true } catch (x) { failed = message(x) }
  }
  const month = (x: string) => new Date(`${x}-15`).toLocaleDateString('en', { month: 'long', year: 'numeric' })
  const rule = (r: CountryRuleStatus) => T.kinds[r.kind](r.name)
</script>
<Page title={T.title} intro={T.intro}>
  <section class="card" aria-labelledby="coming">
    <div class="pad"><h2 id="coming">{T.coming}</h2><p class="soft small">{T.comingHint}</p></div>
    {#if ports.length}<table class="table"><thead><tr><th>{T.what}</th><th>{T.from}</th><th>{T.refused}</th></tr></thead>
      <tbody>{#each ports as p (p.kind + p.at)}{@const edit = () => { error = ''; port = { kind: p.kind, at: p.at, title: p.name, who: toWho($state.snapshot(p.who)) } }}<tr class="open" onclick={edit}>
        <td><button class="link">{p.name}</button> <span class="soft small">{p.off ? T.off : p.more}</span></td><td data-label={T.from}>{sayWho(p.who)}</td><td data-label={T.refused} class="numbers">{refused(p.kind, p.key)?.toLocaleString('en') ?? '–'}</td>
      </tr>{/each}</tbody></table>{:else}<p class="empty">{T.noPorts}</p>{/if}
  </section>
  <section class="card" aria-labelledby="going">
    <div class="pad"><h2 id="going">{T.going}</h2><p class="soft small">{T.goingHint}</p></div>
    <table class="table"><thead><tr><th>{T.network}</th><th>{T.cannot}</th><th>{T.refused}</th></tr></thead>
      <tbody>{#each d.networks as n (n.name)}<tr class="open" onclick={() => (net = { name: n.name, codes: [...blocked(n.name)] })}>
        <td><button class="link">{n.name}</button></td><td data-label={T.cannot}>{#if blocked(n.name).length}{sayCodes(blocked(n.name))}{:else}<span class="soft">{T.nowhere}</span>{/if}</td><td data-label={T.refused} class="numbers">{refused('network', n.name)?.toLocaleString('en') ?? '–'}</td>
      </tr>{/each}</tbody></table>
  </section>
  <section class="card pad stack" aria-labelledby="data">
    <h2 id="data">{T.data}</h2>
    {#if s}
      <p role="status"><span class="state"><span class="dot" class:up={s.data.ready} class:down={used && !s.data.ready}></span>{s.data.ready ? (s.data.month ? T.loaded(s.data.countries, month(s.data.month)) : T.byHand(s.data.countries)) : used ? T.waiting : T.unused}</span></p>
      {#if s.data.error}<p class="note warn">{T.failed(s.data.error)}{s.data.ready ? ` ${T.keeps}` : ''}</p>{/if}
    {:else}<p class="soft">{t.loading}</p>{/if}
    <div class="spread"><span class="soft small">{T.monthly} <a href="https://db-ip.com" target="_blank" rel="noreferrer">{T.credit}</a></span><button class="button" onclick={update} disabled={asked}>{T.update}</button></div>
    {#if asked}<p class="note" role="status">{T.asked}</p>{/if}
    {#if failed}<p class="note bad" role="alert">{failed}</p>{/if}
    <form class="find" onsubmit={find}>
      <Field label={T.find}>{#snippet children(a)}<input {...a} bind:value={address} placeholder="192.0.2.7" spellcheck="false" autocapitalize="none" autocomplete="off" required />{/snippet}</Field>
      <button class="button" disabled={!s?.data.ready}>{T.ask}</button>
    </form>
    {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
    {#if answer}<p class="note" role="status">{answer.country ? T.isIn(answer.address, country(answer.country)) : T.inNone(answer.address)} {answer.never ? T.neverRefused : answer.refused.length ? T.refusedBy(answer.refused.map(rule).join(', ')) : T.passes}</p>{/if}
  </section>
  <section class="card pad">
    <Field label={T.allow} hint={T.allowHint} error={wrong ? T.badAllow(wrong) : ''}>{#snippet children(a)}<textarea {...a} rows="3" spellcheck="false" value={typed !== null && list(entries(typed)) === list(d.countries?.allow) ? typed : typed !== null && wrong ? typed : allow} oninput={(e) => { typed = e.currentTarget.value; const l = entries(typed); if (l.every(looksRight)) put({ allow: l }) }}></textarea>{/snippet}</Field>
  </section>
  <section class="card" aria-labelledby="last">
    <div class="pad"><h2 id="last">{T.last}</h2></div>
    {#if s?.refused.length}<table class="table"><thead><tr><th>{T.time}</th><th>{T.address}</th><th>{T.country}</th><th>{T.direction}</th><th>{T.port}</th></tr></thead>
      <tbody>{#each s.refused.slice(0, 50) as x, i (i)}<tr>
        <td><time datetime={x.time} title={exact(x.time)}>{ago(x.time)}</time></td><td data-label={T.address} class="numbers">{x.address}</td><td data-label={T.country}>{x.country ? country(x.country) : T.unknown}</td>
        <td data-label={T.direction}>{x.device ? T.to(app.clients.find((c) => c.ip === x.device)?.hostname || x.device) : T.inward}</td><td data-label={T.port} class="numbers">{x.protocol.toUpperCase()} {x.port}</td>
      </tr>{/each}</tbody></table>{:else}<p class="empty">{T.none}</p>{/if}
  </section>
  <section class="card pad stack" aria-labelledby="know"><h2 id="know">{T.know}</h2><ul>{#each T.notes as n (n)}<li>{n}</li>{/each}</ul></section>
</Page>
{#if port}
  <Editor title={port.title} onclose={() => (port = null)} onsave={savePort}><WhoCountries bind:who={port.who} {error} /></Editor>
{:else if net}
  <Editor title={T.edit(net.name)} onclose={() => (net = null)} onsave={saveNet}><p>{T.cannot}:</p><CountryPicker bind:codes={net.codes} /></Editor>
{/if}
<style>
  .pad { padding: 16px 18px; } ul { padding-left: 20px; display: grid; gap: 6px; }
  .find { display: grid; grid-template-columns: minmax(0, 320px) auto; gap: 10px; align-items: end; justify-content: start; }
</style>
