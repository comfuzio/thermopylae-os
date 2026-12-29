<script lang="ts">
  // The Zabbix agent: which server, how they talk, the key, and what to do in
  // Zabbix itself. SPDX-License-Identifier: AGPL-3.0-or-later
  import { app } from '../lib/app.svelte.ts'
  import type { Zabbix } from '../lib/types.ts'
  import { newKey, zabbixProblem } from '../lib/zabbix.ts'
  import { t } from '../texts.ts'
  import Check from './Check.svelte'
  import Copy from './Copy.svelte'
  import Field from './Field.svelte'
  const T = t.zabbix
  const d = $derived(app.draft!)
  const z = $derived(d.zabbix)
  const host = $derived(z?.host || d.hostname)
  const places = $derived([...d.networks.map((n) => n.name), ...d.vpns.map((v) => v.name)])
  const asks = $derived(!!z?.from?.length || !z?.send)
  const problem = $derived(z ? zabbixProblem(z) : '')

  function set(change: Partial<Zabbix>) {
    const x: Zabbix = { server: '', key: newKey(), ...$state.snapshot(d.zabbix), ...change }
    if (!x.from?.length) delete x.from
    if (!x.send) delete x.send
    if (!x.host) delete x.host
    if (x.server) d.zabbix = x
    else delete d.zabbix
  }
  const from = (name: string, on: boolean) => set({ from: places.filter((p) => (p === name ? on : z?.from?.includes(p))) })
</script>
<section class="card pad stack" aria-label="{T.title}: {t.nav.settings}">
  <Field label={T.server} hint={T.serverHint} error={problem === 'server' ? T.badServer : problem === 'name' ? T.needsAddress : ''}>{#snippet children(a)}<input {...a} value={z?.server ?? ''} oninput={(e) => set({ server: e.currentTarget.value.trim() })} placeholder="10.0.10.5" spellcheck="false" autocapitalize="none" />{/snippet}</Field>
  {#if z}
    <fieldset><legend>{T.ask}</legend><p class="soft small">{T.askHint}</p>
      {#each places as p (p)}<Check label={p} checked={!!z.from?.includes(p)} onchange={(on) => from(p, on)} />{/each}</fieldset>
    <Check label={T.send} hint={T.sendHint} checked={!!z.send} onchange={(on) => set({ send: on })} />
    {#if problem === 'way'}<p class="bad small" role="alert">{T.needsWay}</p>{/if}
    <Field label={T.host} hint={T.hostHint}>{#snippet children(a)}<input {...a} value={z.host ?? ''} placeholder={d.hostname} oninput={(e) => set({ host: e.currentTarget.value.trim() })} />{/snippet}</Field>
    <div><h3>{T.key}</h3>
      {#if z.key === 'hidden'}<p class="soft small">{T.keyKept}</p><button class="button" onclick={() => set({ key: newKey() })}>{T.keyNew}</button>
      {:else}<p class="note warn">{T.keyNow}</p><Copy text={z.key ?? ''} what={T.key} />{/if}</div>
    <div><h3>{T.how}</h3><ol>
      <li>{T.steps.template} <span class="row files">{#if asks}<a class="button" href="/api/zabbix/template" download>{T.asks}</a>{/if}{#if z.send}<a class="button" href="/api/zabbix/template?active=1" download>{T.sends}</a>{/if}</span></li>
      <li>{T.steps.host(host, asks, !!z.send)}</li><li>{z.from?.length ? T.steps.address : T.steps.noAddress}</li><li>{T.steps.key(host)}</li></ol></div>
    <p class="soft small">{T.sees}</p>
    <p class="soft small">{T.outside}</p>
    <div><button class="button danger" onclick={() => delete d.zabbix}>{T.off}</button></div>
  {/if}
</section>
<style>
  .pad { padding: 18px; } legend, h3 { font-weight: 500; font-size: inherit; padding: 0; margin: 0 0 4px; } fieldset p { margin: 0 0 6px; }
  ol { margin: 0; padding-left: 20px; display: grid; gap: 8px; } .files { margin-top: 6px; }
</style>
