<script lang="ts">
  // A Cloudflare tunnel, with a guide. SPDX-License-Identifier: AGPL-3.0-or-later
  import { app } from '../lib/app.svelte.ts'
  import type { TunnelTarget } from '../lib/types.ts'
  import { check, removeTunnel, setTargets, setTunnel, tokenIn, urlOf } from '../lib/tunnel.ts'
  import { t } from '../texts.ts'
  import Add from '../ui/Add.svelte'
  import Dialog from '../ui/Dialog.svelte'
  import Editor from '../ui/Editor.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'
  const T = t.tunnel
  const d = $derived(app.draft!)
  const to = $derived(d.tunnel?.to ?? [])
  let token = $state(''), problem = $state(''), changing = $state(false), asking = $state(false)
  let f = $state<{ at: number; address: string; port: string } | null>(null), error = $state<ReturnType<typeof check>>('')
  const live = $derived.by(() => {
    const s = app.status?.tunnel, c = app.status?.containers?.list.find((x) => x.name === d.tunnel?.container)
    if (!s || !app.base?.tunnel || !c) return 'planned' as const
    return c.state === 'off' ? 'off' as const : s.connections ? 'connected' as const : c.state === 'failed' ? 'failed' as const : c.state === 'running' ? 'trying' as const : 'starting' as const
  })
  function save(e: SubmitEvent) {
    e.preventDefault()
    const found = tokenIn(token)
    problem = !found ? T.noToken : setTunnel(d, found) ? '' : T.noRange
    if (!problem) { token = ''; changing = false }
  }
  function open(at: number) { error = ''; f = { at, address: to[at]?.address ?? '', port: String(to[at]?.port ?? '') } }
  function keep(): boolean {
    const x: TunnelTarget = { address: f!.address.trim(), port: /^\d+$/.test(f!.port.trim()) ? Number(f!.port) : 0 }
    error = check(d, x, to.filter((_, i) => i !== f!.at))
    if (error) return false
    setTargets(d, f!.at < 0 ? [...to, x] : to.map((o, i) => (i === f!.at ? x : o)))
    return true
  }
  const nameOf = (ip: string) => app.clients.find((c) => c.ip === ip)?.hostname ?? d.containers.find((x) => x.address === ip)?.name ?? ''
  const at = $derived(error && error !== 'port' ? T.problems[error] : ''), atPort = $derived(error === 'port' ? T.problems.port : '')
</script>
<Page title={T.title} intro={T.intro}>
  <details class="card pad" open={!d.tunnel}><summary><h2>{T.before}</h2></summary>
    <p>{T.beforeText}</p>
    <ul>{#each T.instead as x (x.text)}<li>{x.text} <a href={x.path}>{x.link}</a></li>{/each}</ul>
  </details>
  <details class="card pad" open={!d.tunnel || live !== 'connected' || !to.length}><summary><h2>{T.how}</h2></summary>
    <ol>{#each T.steps as s (s.title)}<li><strong>{s.title}</strong> {s.text}</li>{/each}</ol>
    <p><a href="https://dash.cloudflare.com/" target="_blank" rel="noreferrer">{T.dashboard}</a></p>
  </details>
  <section class="card pad stack" aria-labelledby="connection"><h2 id="connection">{T.connection}</h2>
    {#if d.tunnel}
      <p role="status"><span class="state"><span class="dot" class:up={live === 'connected'} class:down={live === 'failed'}></span>{T.states[live]}</span></p>
      {#if live === 'trying' || live === 'failed'}<p class="soft small">{T.stuck}</p>{/if}
    {/if}
    {#if !d.tunnel || changing}
      <form class="stack" onsubmit={save} novalidate>
        <Field label={T.token} hint={T.tokenHint} error={problem}>{#snippet children(a)}<input {...a} type="password" bind:value={token} autocomplete="off" spellcheck="false" />{/snippet}</Field>
        <div class="row"><button class="button primary">{d.tunnel ? T.save : T.make}</button>{#if d.tunnel}<button type="button" class="button" onclick={() => { changing = false; token = problem = '' }}>{t.act.cancel}</button>{/if}</div>
      </form>
    {:else}
      <div class="row"><button class="button" onclick={() => (changing = true)}>{T.change}</button><button class="button danger" onclick={() => (asking = true)}>{T.remove}</button></div>
      <p class="soft small">{T.container(d.tunnel.container, d.containers.find((x) => x.name === d.tunnel?.container)?.address ?? '')}</p>
    {/if}
  </section>
  {#if d.tunnel}
    <section class="card" aria-labelledby="services"><div class="pad head"><div><h2 id="services">{T.services}</h2><p class="soft small">{T.servicesHint}</p></div><Add label={T.add} onclick={() => open(-1)} /></div>
      {#if to.length}<table class="table"><thead><tr><th>{T.service}</th><th>{T.url}</th></tr></thead>
        <tbody>{#each to as x, i (`${x.address}:${x.port}`)}<tr class="open" onclick={() => open(i)}><td><button class="link numbers">{x.address}, {x.port}</button>{#if nameOf(x.address)}<span class="soft">&nbsp;{nameOf(x.address)}</span>{/if}</td><td data-label={T.url}><code>{urlOf(x)}</code></td></tr>{/each}</tbody></table>
      {:else}<p class="empty">{T.empty}</p>{/if}
    </section>
  {/if}
  <details class="card pad"><summary><h2>{T.wrong}</h2></summary>
    <dl>{#each T.mistakes as m (m.see)}<div><dt>{m.see}</dt><dd>{m.fix}</dd></div>{/each}</dl></details>
  <section class="card pad stack" aria-labelledby="know"><h2 id="know">{T.know}</h2><ul>{#each T.notes as n (n)}<li>{n}</li>{/each}</ul></section>
</Page>
{#if f}
  <Editor title={T.one} onclose={() => (f = null)} onsave={keep} onremove={f.at >= 0 ? () => setTargets(d, to.filter((_, i) => i !== f!.at)) : undefined}>
    <Field label={T.address} hint={T.addressHint} error={at}>{#snippet children(a)}<input {...a} bind:value={f!.address} list="devices" autocomplete="off" />{/snippet}</Field>
    <datalist id="devices">{#each app.clients as c (c.ip)}<option value={c.ip}>{c.hostname}</option>{/each}{#each d.containers.filter((x) => x.name !== d.tunnel?.container) as x (x.name)}<option value={x.address}>{x.name}</option>{/each}</datalist>
    <Field label={T.port} hint={T.portHint} error={atPort}>{#snippet children(a)}<input {...a} bind:value={f!.port} inputmode="numeric" />{/snippet}</Field>
  </Editor>
{/if}
{#if asking}
  <Dialog title={T.remove} onclose={() => (asking = false)}>
    <p>{T.removeAsk}</p>
    {#snippet footer()}<button class="button" onclick={() => (asking = false)}>{t.act.cancel}</button><button class="button danger" onclick={() => { removeTunnel(d); asking = false }}>{T.remove}</button>{/snippet}
  </Dialog>
{/if}
<style>
  .pad { padding: 18px; } .head { display: flex; justify-content: space-between; align-items: start; gap: 12px; } summary { cursor: pointer; } summary h2 { display: inline; } details p { margin: 12px 0 0; }
  ol, ul { margin: 0; padding-left: 20px; display: grid; gap: 8px; } details ol, details ul { margin-top: 12px; }
  dl { margin: 12px 0 0; display: grid; gap: 12px; } dt { font-weight: 500; } dd { margin: 2px 0 0; }
</style>
