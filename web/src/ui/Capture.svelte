<script lang="ts">
  // Records traffic and shows a part of it while it comes in.
  import { get, message, post, request } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { bytes, clock, exact } from '../lib/format.ts'
  import type { Capture, Captures } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Advanced from './Advanced.svelte'
  import Check from './Check.svelte'
  import Field from './Field.svelte'
  const T = t.capture
  const c = $derived(app.base!)
  const places = $derived(([
    [T.networks, 'network', c.networks.map((n) => n.name)], [T.wans, 'wan', c.wans.map((w) => w.name || w.port)],
    [T.vpns, 'vpn', (c.vpns ?? []).map((v) => v.name)], [T.ports, 'port', c.ports.map((p) => p.name)],
  ] as [string, string, string[]][]).filter((g) => g[2].length))
  let picked = $state(''), address = $state(''), protocol = $state(''), port = $state<number | null>(null), seconds = $state(60), mb = $state(50)
  let full = $state(false), own = $state(false), filter = $state('')
  const on = $derived(picked || (places[0] ? `${places[0][1]}:${places[0][2][0]}` : ''))
  const ports = $derived(!protocol || protocol === 'tcp' || protocol === 'udp')
  const where = (x: string) => x.slice(x.indexOf(':') + 1)

  let all = $state<Captures | null>(null), problem = $state(''), lost = $state(''), busy = $state(false)
  const running = $derived(all?.running ?? null)
  const left = $derived(running ? running.seconds - (Date.parse(running.updated) - Date.parse(running.started)) / 1000 : 0)
  async function load() {
    try { all = await get<Captures>('/api/captures', 20); lost = '' } catch (e) { lost = message(e) }
  }
  async function act(f: () => Promise<unknown>) {
    problem = ''; busy = true
    try { await f() } catch (e) { problem = message(e) }
    await load(); busy = false
  }
  const start = (e: SubmitEvent) => {
    e.preventDefault()
    void act(() => post('/api/captures', { on, address: address.trim(), protocol, port: ports ? (port ?? 0) : 0, filter: filter.trim(), full, own: own || !on.startsWith('network:'), seconds, mb }))
  }
  $effect(() => { void load() })
  $effect(() => {
    if (!all?.running) return
    const timer = setInterval(() => void load(), 1000)
    return () => clearInterval(timer)
  })
  const result = (x: Capture) => (x.state === 'failed' ? `${T.failed} ${x.problem ?? ''}` : [T.end[x.end ?? ''], x.packets ? '' : T.noFit, x.dropped ? T.dropped(x.dropped) : ''].filter(Boolean).join(', '))
</script>
<section class="card pad stack" aria-label={T.title}>
  <div class="text"><h2>{T.title}</h2><p class="soft">{T.intro}</p></div>
  {#if problem || lost}<p class="note bad" role="alert">{problem || lost}</p>{/if}
  {#if running}
    <div class="spread">
      <p role="status"><span class="dot live"></span> <strong>{running.state === 'starting' ? T.starting : T.running(where(running.on))}</strong>
        {#if running.state === 'running'}<span class="soft numbers">{T.packets(running.packets)} · {bytes(running.bytes)} · {T.left(clock(left))}</span>{/if}</p>
      <button class="button" disabled={busy} onclick={() => act(() => post('/api/captures/stop'))}>{T.stop}</button>
    </div>
    <div class="stack tight"><h3 id="live">{T.live}</h3>
      <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
      <pre class="mono" tabindex="0" aria-labelledby="live">{running.lines?.length ? running.lines.slice(-30).join('\n') : T.none}</pre>
      <p class="soft small">{T.some}</p></div>
  {:else}
    <form class="stack" onsubmit={start}>
      <div class="grid">
        <Field label={T.on}>{#snippet children(a)}<select {...a} value={on} onchange={(e) => (picked = e.currentTarget.value)}>{#each places as [name, kind, names] (kind)}<optgroup label={name}>{#each names as n (n)}<option value="{kind}:{n}">{n}</option>{/each}</optgroup>{/each}</select>{/snippet}</Field>
        <Field label={T.address} hint={T.addressHint}>{#snippet children(a)}<input {...a} bind:value={address} list="capture-devices" autocomplete="off" autocapitalize="off" spellcheck="false" />{/snippet}</Field>
        <Field label={T.protocol}>{#snippet children(a)}<select {...a} bind:value={protocol}><option value="">{T.any}</option><option value="tcp">TCP</option><option value="udp">UDP</option><option value="icmp">{T.ping}</option><option value="arp">ARP</option></select>{/snippet}</Field>
        <Field label={T.port} hint={T.portHint}>{#snippet children(a)}<input {...a} type="number" min="1" max="65535" bind:value={port} disabled={!ports} />{/snippet}</Field>
        <Field label={T.time}>{#snippet children(a)}<select {...a} bind:value={seconds}>{#each Object.entries(T.times) as [n, name] (n)}<option value={Number(n)}>{name}</option>{/each}</select>{/snippet}</Field>
        <Field label={T.size}>{#snippet children(a)}<select {...a} bind:value={mb}>{#each [10, 50, 200, 500] as n (n)}<option value={n}>{T.mb(n)}</option>{/each}</select>{/snippet}</Field>
      </div>
      <datalist id="capture-devices">{#each app.clients as x (x.ip)}<option value={x.ip}>{x.hostname}</option>{/each}</datalist>
      <Check label={T.full} hint={T.fullHint} bind:checked={full} />
      {#if full}<p class="note warn" role="status">{T.fullWarn}</p>{/if}
      <Advanced>
        {#if on.startsWith('network:')}<Check label={T.own} hint={T.ownHint} bind:checked={own} />{/if}
        <Field label={T.filter} hint={T.filterHint}>{#snippet children(a)}<input {...a} class="mono" bind:value={filter} maxlength="500" autocomplete="off" autocapitalize="off" spellcheck="false" />{/snippet}</Field>
      </Advanced>
      <div><button class="button primary" disabled={busy || !all || !on}>{T.start}</button></div>
    </form>
  {/if}
</section>
<section class="card" aria-label={T.files}>
  {#if all?.files.length}
    <table class="table">
      <thead><tr><th>{T.when}</th><th>{T.on}</th><th>{T.what}</th><th>{T.result}</th><th><span class="hidden">{T.download}</span></th></tr></thead>
      <tbody>
        {#each all.files as x (x.id)}
          <tr>
            <td data-label={T.when} class="numbers">{exact(x.started)}</td>
            <td data-label={T.on}>{where(x.on)}{#if x.filter}<br /><span class="mono soft">{x.filter}</span>{/if}</td>
            <td data-label={T.what}>{#if x.state !== 'failed'}{T.packets(x.packets)}, {bytes(x.bytes)}<br /><span class="small soft">{x.full ? T.whole : T.headers}</span>{/if}</td>
            <td data-label={T.result} class:bad={x.state === 'failed'}>{result(x)}</td>
            <td><div class="row end">
              {#if x.state !== 'failed'}<a class="button" href="/api/captures/{x.id}.pcap" download aria-label="{T.download}: {exact(x.started)}">{T.download}</a>{/if}
              <button class="button danger" disabled={busy} aria-label={T.remove(exact(x.started))} onclick={() => act(() => request('DELETE', `/api/captures/${x.id}`))}>{t.act.remove}</button></div></td>
          </tr>
        {/each}
      </tbody>
    </table>
  {:else if all}<p class="empty">{T.empty}</p>{/if}
</section>
<style>
  .pad { padding: 18px; } .text { max-width: 75ch; } .tight { gap: 6px; }
  .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(230px, 1fr)); gap: 14px 18px; align-items: start; }
  pre { height: 320px; margin: 0; padding: 10px 12px; overflow: auto; background: var(--hover); border-radius: 8px; font-size: 12px; line-height: 1.5; }
  .live { background: var(--bad-fill); }
  .end { justify-content: flex-end; flex-wrap: nowrap; }
</style>
