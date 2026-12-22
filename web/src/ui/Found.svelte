<script lang="ts">
  // What a tool found so far.
  import { app } from '../lib/app.svelte.ts'
  import { bits } from '../lib/format.ts'
  import type { Finding, ToolResult } from '../lib/types.ts'
  import { t } from '../texts.ts'
  let { r }: { r: ToolResult } = $props()
  const T = t.finder
  const host = (ip: string) => app.clients.find((x) => x.ip === ip)?.hostname ?? ''
  const who = (ip: string) => { const h = host(ip); return h ? `${h} (${ip})` : ip }
  const running = $derived(r.state === 'running')
  function said(f: Finding): string {
    if (f.result === 'router') return T.reached
    if (f.result === 'nowhere') return T.nowhere
    if (f.result === 'passed') return [T.passed(f.out || '–'), f.answered === true ? T.passedYes : f.answered === false ? T.passedNo : ''].filter(Boolean).join(' ')
    if (f.why === 'rule') return `${T.rule(f.rule ?? 0)}.`
    if (f.why === 'path') return T.group(f.group ?? '')
    return T.why[f.why ?? ''] ?? `${T.other} ${f.text ?? ''}`
  }
</script>
<div class="stack" aria-live="polite" role="region" aria-label={T.tools[r.tool]}>
  {#if r.state === 'failed'}<p class="note bad" role="alert">{r.problem || T.stopped}</p>{/if}
  {#if r.address}<p class="soft">{T.is(r.target, r.address)}</p>{/if}
  {#if r.ping}
    {#if r.ping.sent}<p><strong>{T.pings(r.ping.received, r.ping.sent, r.ping.avg)}</strong></p>{/if}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <pre class="mono" tabindex="0" aria-label={T.answers}>{r.ping.lines.join('\n')}</pre>
  {:else if r.hops}
    {#if r.hops.length}
      <table class="table"><thead><tr><th>{T.hop}</th><th>{T.router}</th><th>{T.answers}</th><th>{T.delay}</th><th>{T.range}</th></tr></thead>
        <tbody>{#each r.hops as h, i (i)}<tr><td data-label={T.hop} class="numbers">{i + 1}</td>
          {#if h.address}<td data-label={T.router}>{h.name || h.address}{#if h.name}<br /><span class="small soft">{h.address}</span>{/if}</td><td data-label={T.answers} class="numbers">{h.received} / {h.sent}</td><td data-label={T.delay} class="numbers">{h.received ? T.ms(h.avg) : '–'}</td><td data-label={T.range} class="numbers">{h.received ? `${T.ms(h.best)} – ${T.ms(h.worst)}` : '–'}</td>
          {:else}<td data-label={T.router} class="soft" colspan="4">{T.silent}</td>{/if}</tr>{/each}</tbody></table>
      {#if !running && r.hops.at(-1)?.address !== (r.address || r.target)}<p class="note warn">{T.ended}</p>{/if}
    {:else if !running}<p>{T.noHops}</p>{/if}
  {:else if r.dns}
    <p><strong>{T.dns[r.dns.status] ?? T.code(r.dns.status)}</strong> <span class="soft">{T.by(r.dns.server, T.ms(r.dns.ms))}{r.dns.secure ? `, ${T.secure}` : ''}</span></p>
    {#if r.dns.records.length}<table class="table"><thead><tr><th>{T.name}</th><th>{T.record}</th><th>{T.value}</th><th>{T.ttl}</th></tr></thead>
      <tbody>{#each r.dns.records as x, i (i)}<tr><td data-label={T.name}>{x.name}</td><td data-label={T.record}>{x.type}</td><td data-label={T.value} class="mono">{x.value}</td><td data-label={T.ttl} class="numbers">{T.seconds(x.ttl)}</td></tr>{/each}</tbody></table>{/if}
  {:else if r.open}
    <p><strong class:good={r.open === 'open'}>{r.open === 'open' ? T.open(r.port, T.ms(r.ms ?? 0)) : r.open === 'refused' ? T.refused(r.port) : r.open === 'silent' ? T.noAnswer(r.port) : T.unreachable}</strong></p>
  {:else if r.tool === 'scan' && r.state !== 'failed'}
    {#if r.devices?.length}<p><strong>{T.found(r.devices.length)}</strong></p>
      <table class="table"><thead><tr><th>{T.address}</th><th>{T.name}</th><th>{T.mac}</th></tr></thead>
        <tbody>{#each r.devices as x (x.address)}<tr><td data-label={T.address} class="numbers">{x.address}</td><td data-label={T.name} class:soft={!host(x.address)}>{host(x.address) || T.fixed}</td><td data-label={T.mac} class="mono">{x.macs.join(', ')}
          {#if x.own || x.macs.length > 1}<br /><strong class="bad">{x.own ? T.twiceOwn : T.twice}</strong>{/if}</td></tr>{/each}</tbody></table>
    {:else if !running}<p>{T.noDevices}</p>{/if}
  {:else if r.speed && r.state !== 'failed'}
    <dl><dt>{T.down}</dt><dd class="numbers">{r.speed.down ? bits(r.speed.down) : T.measuring}</dd><dt>{T.up}</dt><dd class="numbers">{r.speed.up ? bits(r.speed.up) : running ? T.measuring : '–'}</dd></dl>
  {:else if r.tool === 'neighbours' && r.state !== 'failed'}
    {#if r.neighbours?.length}<table class="table"><thead><tr><th>{T.here}</th><th>{T.name}</th><th>{T.remote}</th><th>{T.address}</th><th>{T.about2}</th></tr></thead>
      <tbody>{#each r.neighbours as x, i (i)}<tr><td data-label={T.here}>{x.port}</td><td data-label={T.name}>{x.name} <span class="tag">{x.protocol}</span></td><td data-label={T.remote}>{x.remote || '–'}</td><td data-label={T.address} class="numbers">{x.address || '–'}</td><td data-label={T.about2}>{x.about || '–'}</td></tr>{/each}</tbody></table>
    {:else}<p>{running ? T.nobody : T.nobodyEnd}</p>{/if}
  {:else if r.tool === 'blocked' && r.state !== 'failed'}
    {#if r.findings?.length}<table class="table"><thead><tr><th>{T.flow}</th><th>{T.happened}</th></tr></thead>
      <tbody>{#each r.findings as f, i (i)}<tr><td data-label={T.flow}>{who(f.from)} → {who(f.to)}<br /><span class="small soft">{f.protocol.toUpperCase()}{f.port ? ` ${f.port}` : ''}, {T.times(f.count)}</span></td>
        <td data-label={T.happened}><span class:bad={f.result === 'dropped' || f.result === 'nowhere'} class:good={f.result === 'router' || (f.result === 'passed' && f.answered !== false)}>{said(f)}</span>{#if f.now} {T.now(who(f.now))}{/if}
          {#if f.why === 'rule' || f.why === 'policy'}<br /><a class="small" href="/settings/firewall">{T.toRule}</a>{/if}</td></tr>{/each}</tbody></table>
    {:else}<p>{running ? T.waiting : T.nothing}</p>{/if}
  {/if}
</div>
<style>
  pre { max-height: 260px; margin: 0; padding: 10px 12px; overflow: auto; background: var(--hover); border-radius: 8px; font-size: 12px; line-height: 1.5; }
  p { margin: 0; max-width: 80ch; }
  dl { display: grid; grid-template-columns: max-content 1fr; gap: 6px 18px; margin: 0; } dt { color: var(--soft); } dd { margin: 0; font-weight: 600; }
</style>
