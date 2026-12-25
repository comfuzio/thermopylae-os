<script lang="ts">
  import { message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { keeps } from '../lib/dashboard.ts'
  import { parseIP } from '../lib/ip.ts'
  import { languages } from '../lib/language.ts'
  import { t } from '../texts.ts'
  import Check from '../ui/Check.svelte'
  import Dialog from '../ui/Dialog.svelte'
  import Field from '../ui/Field.svelte'
  import Language from '../ui/Language.svelte'
  import Page from '../ui/Page.svelte'
  import Settings from '../ui/Settings.svelte'
  const d = $derived(app.draft!)
  const known: Record<string, string[]> = { eu: ['86.54.11.100@unfiltered.joindns4.eu', '86.54.11.200@unfiltered.joindns4.eu'], quad9: ['9.9.9.9@dns.quad9.net', '149.112.112.112@dns.quad9.net'], direct: [] }
  const servers = $derived(d.dns.tls_upstreams ?? []), mine = $derived(d.dns.servers ?? [])
  const named = $derived(mine.length ? 'own' : Object.keys(known).find((k) => known[k]!.join() === servers.join()) ?? 'custom')
  let picked = $state('') // chosen, but nothing valid entered yet
  const choice = $derived(picked || named)
  let text = $state('')
  const words = (x: string) => x.split(/[\s,]+/).filter(Boolean)
  const bad = $derived(words(text).find((x) => { const [ip = '', name = ''] = x.split('@'); return parseIP(ip) === null || (choice === 'own' ? x !== ip : !/^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$/.test(name) || !name.includes('.') || parseIP(name) !== null) }))
  const lengths = $derived([...new Set([1, 7, 30, 90, 365, keeps(d)])].sort((x, y) => x - y))
  let asks = $state(false), busy = $state(false), cleared = $state(false), problem = $state('')
  async function clear() {
    busy = true; problem = ''
    try { await post('/api/statistics/clear', {}, 40); cleared = true; asks = false } catch (e) { problem = message(e) } finally { busy = false }
  }
  const hostOK = $derived(/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(d.hostname))
  // One kind of server at a time, or some names would pass by your own.
  function use(own: string[], tls: string[]) {
    if (own.length) d.dns.servers = own; else delete d.dns.servers
    if (tls.length || !own.length) d.dns.tls_upstreams = tls; else delete d.dns.tls_upstreams
  }
  function choose(c: string) {
    picked = c === 'custom' || c === 'own' ? c : ''
    if (picked) text = (c === 'own' ? mine : servers).join('\n')
    else use([], [...known[c]!])
  }
  function typed() {
    const all = words(text)
    if (bad || !all.length) return
    if (choice === 'own') use(all, []); else use([], all)
  }
  $effect(() => { if ((named === 'custom' || named === 'own') && !picked) { picked = named; text = (named === 'own' ? mine : servers).join('\n') } })
</script>
<Page title={t.system.title}>
  <div class="card pad stack">
    <Field label={t.system.hostname} hint={t.system.hostnameHint} error={hostOK ? '' : t.system.badHost}>{#snippet children(a)}<input {...a} class="short" bind:value={d.hostname} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
    <p class="soft small">{t.system.generation}: <span class="numbers">{app.status?.gen}</span></p>
  </div>
  <div class="card pad"><fieldset><legend><h2>{t.system.resolver}</h2></legend><p class="soft">{t.system.resolverHint}</p>
    <Check type="radio" label={t.system.eu} hint={t.system.euHint} value="eu" group={choice} onpick={choose} />
    <Check type="radio" label={t.system.quad9} hint={t.system.quad9Hint} value="quad9" group={choice} onpick={choose} />
    <Check type="radio" label={t.system.direct} hint={t.system.directHint} value="direct" group={choice} onpick={choose} />
    <Check type="radio" label={t.system.own} hint={t.system.ownHint} value="own" group={choice} onpick={choose} />
    {#if choice === 'own'}<div class="in"><Field label={t.system.ownAddress} hint={t.system.ownAddressHint} error={bad ? t.system.badOwn(bad) : ''}>{#snippet children(a)}<textarea {...a} bind:value={text} oninput={typed} rows="2" spellcheck="false"></textarea>{/snippet}</Field></div>{/if}
    <Check type="radio" label={t.system.custom} value="custom" group={choice} onpick={choose} />
    {#if choice === 'custom'}<div class="in"><Field label={t.vpn.server} hint={t.system.customHint} error={bad ? t.system.badServer(bad) : ''}>{#snippet children(a)}<textarea {...a} bind:value={text} oninput={typed} rows="3" spellcheck="false"></textarea>{/snippet}</Field></div>{/if}
  </fieldset></div>
  <div class="card pad stack"><h2>{t.fast.title}</h2>
    <Check toggle label={t.fast.on} hint={t.fast.hint} checked={d.fast_path !== 'off'} onchange={(on) => { if (on) delete d.fast_path; else d.fast_path = 'off' }} /></div>
  <div class="card pad stack"><h2>{t.statistics.title}</h2>
    <Field label={t.statistics.keep} hint={t.statistics.hint}>{#snippet children(a)}<select {...a} class="short" value={keeps(d)} onchange={(e) => { const n = Number(e.currentTarget.value); if (n === 30) delete d.statistics_days; else d.statistics_days = n }}>{#each lengths as n (n)}<option value={n}>{t.dashboard.days(n)}</option>{/each}</select>{/snippet}</Field>
    <div class="row"><button type="button" class="button danger" onclick={() => { asks = true; cleared = false; problem = '' }}>{t.statistics.clear}</button>{#if cleared}<span role="status" class="soft">{t.statistics.cleared}</span>{/if}</div></div>
  {#if app.status?.system}<div class="card pad stack"><h2>{t.terminal.title}</h2>
    <Check toggle label={t.terminal.allow} hint={t.terminal.allowHint} checked={d.terminal === 'on'} onchange={(on) => { if (on) d.terminal = 'on'; else delete d.terminal }} /></div>{/if}
  <Settings />
  {#if languages.length > 1}<div class="card pad"><div class="short"><Language waits={app.dirty} /></div></div>{/if}
  <div class="card pad stack"><h2>{t.system.source}</h2><p class="soft">{t.system.sourceHint}</p>
    <p><a href="https://download.thermopylae-os.eu/source/" target="_blank" rel="noopener noreferrer">{t.system.sourceLink}</a> · <a href="/licenses.txt" target="_blank" rel="noopener">{t.system.licences}</a></p></div>
</Page>
{#if asks}
  <Dialog title={t.statistics.ask} onclose={() => (asks = false)}>
    <p>{t.statistics.what}</p>
    {#if problem}<p class="note warn" role="alert">{problem}</p>{/if}
    {#snippet footer()}
      <button class="button" type="button" onclick={() => (asks = false)}>{t.act.cancel}</button>
      <button class="button danger" type="button" disabled={busy} onclick={clear}>{t.statistics.sure}</button>
    {/snippet}
  </Dialog>
{/if}
<style>.pad { padding: 18px; } .short { max-width: 320px; } legend { padding: 0; } fieldset { display: grid; gap: 6px; } .in { padding-left: 27px; max-width: 520px; }</style>
