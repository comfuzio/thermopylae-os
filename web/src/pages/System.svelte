<script lang="ts">
  import { app } from '../lib/app.svelte.ts'
  import { parseIP } from '../lib/ip.ts'
  import { t } from '../texts.ts'
  import Check from '../ui/Check.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'
  import Settings from '../ui/Settings.svelte'
  const d = $derived(app.draft!)
  const known: Record<string, string[]> = { eu: ['86.54.11.100@unfiltered.joindns4.eu', '86.54.11.200@unfiltered.joindns4.eu'], quad9: ['9.9.9.9@dns.quad9.net', '149.112.112.112@dns.quad9.net'], direct: [] }
  const servers = $derived(d.dns.tls_upstreams ?? [])
  const named = $derived(Object.keys(known).find((k) => known[k]!.join() === servers.join()) ?? 'custom')
  let custom = $state(false) // chosen, but nothing valid entered yet
  const choice = $derived(custom ? 'custom' : named)
  let text = $state('')
  const bad = $derived(text.split(/[\s,]+/).filter(Boolean).find((x) => { const [ip = '', name = ''] = x.split('@'); return parseIP(ip) === null || !/^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$/.test(name) }))
  const hostOK = $derived(/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(d.hostname))
  function choose(c: string) {
    custom = c === 'custom'
    if (custom) text = servers.join('\n')
    else d.dns.tls_upstreams = [...known[c]!]
  }
  function typed() {
    const all = text.split(/[\s,]+/).filter(Boolean)
    if (!bad && all.length) d.dns.tls_upstreams = all
  }
  $effect(() => { if (named === 'custom' && !custom) { custom = true; text = servers.join('\n') } })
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
    <Check type="radio" label={t.system.custom} value="custom" group={choice} onpick={choose} />
    {#if choice === 'custom'}<div class="in"><Field label={t.vpn.server} hint={t.system.customHint} error={bad ? t.system.badServer(bad) : ''}>{#snippet children(a)}<textarea {...a} bind:value={text} oninput={typed} rows="3" spellcheck="false"></textarea>{/snippet}</Field></div>{/if}
  </fieldset></div>
  <div class="card pad stack"><h2>{t.fast.title}</h2>
    <Check toggle label={t.fast.on} hint={t.fast.hint} checked={d.fast_path !== 'off'} onchange={(on) => { if (on) delete d.fast_path; else d.fast_path = 'off' }} /></div>
  <Settings />
  <div class="card pad stack"><h2>{t.system.source}</h2><p class="soft">{t.system.sourceHint}</p>
    <p><a href="https://download.thermopylae-os.eu/source/" target="_blank" rel="noopener noreferrer">{t.system.sourceLink}</a> · <a href="/licenses.txt" target="_blank" rel="noopener">{t.system.licences}</a></p></div>
</Page>
<style>.pad { padding: 18px; } .short { max-width: 320px; } legend { padding: 0; } fieldset { display: grid; gap: 6px; } .in { padding-left: 27px; max-width: 520px; }</style>
