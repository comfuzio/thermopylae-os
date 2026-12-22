<script lang="ts">
  // Asks one question about the network at a time, and shows the answer.
  import { get, message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import type { Tool, ToolResult } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Field from './Field.svelte'
  import Found from './Found.svelte'
  const T = t.finder
  const c = $derived(app.base!)
  let tool = $state<Tool>('ping'), target = $state(''), device = $state(''), only = $state(''), via = $state(''), from = $state(''), network = $state('')
  let type = $state('A'), server = $state(''), to = $state(''), protocol = $state(''), port = $state<number | null>(null)
  const nets = $derived(c.networks.map((n) => `network:${n.name}`)), outs = $derived([...c.wans.map((w) => `wan:${w.name || w.port}`), ...(c.vpns ?? []).map((v) => `vpn:${v.name}`)])
  const name = (x: string) => x.slice(x.indexOf(':') + 1)
  const isAddress = (x: string) => /^[\d.]+$/.test(x) || x.includes(':')

  let last = $state<ToolResult | null>(null), loaded = $state(false), problem = $state(''), lost = $state(''), busy = $state(false)
  const running = $derived(last?.state === 'running')
  async function load(first = false) {
    try {
      last = (await get<{ last: ToolResult | null }>('/api/tools', 20)).last; lost = ''
      if (first && last) tool = last.tool
    } catch (e) { lost = message(e) }
    loaded = true
  }
  async function act(path: string, body?: unknown) {
    problem = ''; busy = true
    try { await post(path, body) } catch (e) { problem = message(e) }
    await load(); busy = false
  }
  function start(e: SubmitEvent) {
    e.preventDefault()
    const place = tool === 'scan' ? network || nets[0] : tool === 'blocked' ? from || nets[0] : tool === 'dns' && !server.trim() ? '' : ['ping', 'trace', 'dns', 'port'].includes(tool) ? via : ''
    void act('/api/tools', {
      tool, via: place ?? '', target: (tool === 'speed' ? device : tool === 'blocked' ? only : ['scan', 'neighbours'].includes(tool) ? '' : target).trim(),
      type: tool === 'dns' ? type : '', server: tool === 'dns' ? server.trim() : '', to: tool === 'blocked' ? to.trim() : '', protocol: tool === 'blocked' ? protocol : '',
      port: tool === 'port' || (tool === 'blocked' && protocol !== 'icmp') ? (port ?? 0) : 0,
    })
  }
  $effect(() => { void load(true) })
  $effect(() => {
    if (!running) return
    const timer = setInterval(() => void load(), 700)
    return () => clearInterval(timer)
  })
</script>
{#snippet out()}<Field label={T.via}>{#snippet children(a)}<select {...a} bind:value={via}><option value="">{T.auto}</option>{#each outs as x (x)}<option value={x}>{name(x)}</option>{/each}</select>{/snippet}</Field>{/snippet}
{#snippet number(hint: string, need: boolean)}<Field label={T.port} {hint}>{#snippet children(a)}<input {...a} type="number" min="1" max="65535" required={need} bind:value={port} disabled={tool === 'blocked' && protocol === 'icmp'} />{/snippet}</Field>{/snippet}
<section class="card pad stack" aria-label={T.title}>
  <h2>{T.title}</h2>
  {#if problem || lost}<p class="note bad" role="alert">{problem || lost}</p>{/if}
  <form class="stack" onsubmit={start}>
    <div class="what"><Field label={T.what}>{#snippet children(a)}<select {...a} bind:value={tool} disabled={running}>{#each Object.entries(T.tools) as [x, text] (x)}<option value={x}>{text}</option>{/each}</select>{/snippet}</Field></div>
    <p class="soft text">{T.about[tool]}</p>
    {#if tool !== 'neighbours'}
      <fieldset class="grid" disabled={running}>
        {#if ['ping', 'trace', 'dns', 'port'].includes(tool)}
          <Field label={T.target} hint={T.targetHint}>{#snippet children(a)}<input {...a} bind:value={target} required list="finder-devices" autocomplete="off" autocapitalize="off" spellcheck="false" />{/snippet}</Field>
        {/if}
        {#if tool === 'port'}{@render number('', true)}{/if}
        {#if tool === 'dns'}
          {#if !isAddress(target.trim())}<Field label={T.type}>{#snippet children(a)}<select {...a} bind:value={type}>{#each ['A', 'AAAA', 'CNAME', 'MX', 'TXT', 'NS', 'SOA', 'SRV', 'CAA'] as x (x)}<option>{x}</option>{/each}</select>{/snippet}</Field>{/if}
          <Field label={T.server} hint={T.serverHint}>{#snippet children(a)}<input {...a} bind:value={server} autocomplete="off" />{/snippet}</Field>
        {/if}
        {#if ['ping', 'trace', 'port'].includes(tool) || (tool === 'dns' && server.trim())}{@render out()}{/if}
        {#if tool === 'scan'}<Field label={T.network}>{#snippet children(a)}<select {...a} value={network || nets[0]} onchange={(e) => (network = e.currentTarget.value)}>{#each nets as x (x)}<option value={x}>{name(x)}</option>{/each}</select>{/snippet}</Field>{/if}
        {#if tool === 'speed'}<Field label={T.device} hint={T.deviceHint}>{#snippet children(a)}<input {...a} bind:value={device} required list="finder-devices" autocomplete="off" />{/snippet}</Field>{/if}
        {#if tool === 'blocked'}
          <Field label={T.from}>{#snippet children(a)}<select {...a} value={from || nets[0]} onchange={(e) => (from = e.currentTarget.value)}>{#each [...nets, ...outs] as x (x)}<option value={x}>{name(x)}</option>{/each}</select>{/snippet}</Field>
          <Field label={T.only} hint={T.onlyHint}>{#snippet children(a)}<input {...a} bind:value={only} list="finder-devices" autocomplete="off" />{/snippet}</Field>
          <Field label={T.to} hint={T.toHint}>{#snippet children(a)}<input {...a} bind:value={to} autocomplete="off" />{/snippet}</Field>
          <Field label={T.protocol}>{#snippet children(a)}<select {...a} bind:value={protocol}><option value="">{T.any}</option><option value="tcp">TCP</option><option value="udp">UDP</option><option value="icmp">{T.ping}</option></select>{/snippet}</Field>
          {@render number(T.portEmpty, false)}
        {/if}
      </fieldset>
    {/if}
    <datalist id="finder-devices">{#each app.clients as x (x.ip)}<option value={x.ip}>{x.hostname}</option>{/each}</datalist>
    <div class="row">
      {#if running}<button type="button" class="button" disabled={busy} onclick={() => act('/api/tools/stop')}>{T.stop}</button><span role="status" class="soft">{T.running}</span>
      {:else}<button class="button primary" disabled={busy || !loaded}>{T.start}</button>{/if}
    </div>
  </form>
  {#if last && last.tool === tool}<Found r={last} />{/if}
</section>
<style>
  .pad { padding: 18px; } .text { max-width: 75ch; margin: 0; } .what { max-width: 420px; }
  .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(230px, 1fr)); gap: 14px 18px; align-items: start; border: 0; padding: 0; margin: 0; min-width: 0; }
</style>
