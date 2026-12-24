<script lang="ts">
  // Containers on the router itself. SPDX-License-Identifier: AGPL-3.0-or-later
  import { get, message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { clone, freeContainerAddress, imageName, makeContainerNetwork, vlans } from '../lib/edit.ts'
  import type { Container, ContainerState } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Add from '../ui/Add.svelte'
  import Check from '../ui/Check.svelte'
  import Editor from '../ui/Editor.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'
  const c = t.containers
  const d = $derived(app.draft!)
  const net = $derived(d.networks.find((n) => n.kind === 'containers'))
  const live = $derived(app.status?.containers)
  const stateOf = (name: string): ContainerState | undefined => live?.list.find((x) => x.name === name)
  const others = $derived(vlans(d).map((n) => n.name))

  type Form = { at: number; name: string; image: string; address: string; ports: string; from: string[]; memory: string; shm: string; graphics: boolean; cpus: string; command: string; env: string; volumes: string; stopped: boolean }
  let f = $state<Form | null>(null)
  let errors = $state<Record<string, string>>({})
  let problem = $state(''), busy = $state(''), logs = $state<{ name: string; text: string } | null>(null)
  let compose = $state<{ text: string; notes: string[]; error: string } | null>(null)

  function open(at: number) {
    errors = {}
    const x = d.containers[at]
    f = x ? { at, name: x.name, image: x.image, address: x.address, ports: (x.ports ?? []).join(', '), from: [...(x.from ?? [])], memory: String(x.memory_mb ?? 256), shm: String(x.shm_mb ?? 64), graphics: !!x.graphics, cpus: String(x.cpus ?? 1),
      command: (x.command ?? []).join(' '), env: Object.entries(x.env ?? {}).map(([k, v]) => `${k}=${v}`).join('\n'), volumes: (x.volumes ?? []).join('\n'), stopped: !!x.stopped }
      : { at, name: '', image: '', address: freeContainerAddress(d) ?? '', ports: '', from: d.networks.filter((n) => n.management && n.kind !== 'containers').map((n) => n.name), memory: '256', shm: '64', graphics: false, cpus: '1', command: '', env: '', volumes: '', stopped: false }
  }
  const lines = (s: string) => s.split('\n').map((l) => l.trim()).filter(Boolean)
  function save(): boolean {
    const x = f!, e: Record<string, string> = {}
    const name = x.name.trim()
    if (!/^[a-z][a-z0-9_]{0,23}$/.test(name)) e.name = t.errors.name
    else if (d.containers.some((o, i) => i !== x.at && o.name === name)) e.name = t.errors.taken
    const image = x.image.trim()
    if (!imageName.test(image)) e.image = c.badImage
    if (!x.address.trim()) e.address = c.full
    const ports = x.ports.split(/[\s,]+/).filter(Boolean)
    const bad = ports.find((p) => !/^\d{1,5}(-\d{1,5})?(\/(tcp|udp))?$/.test(p))
    if (bad) e.ports = c.badPort(bad)
    const memory = Number(x.memory), shm = Number(x.shm), cpus = Number(x.cpus)
    if (!Number.isInteger(memory) || memory < 16 || memory > 262144) e.memory = t.errors.number(16, 262144)
    // Without one of its own it is always 64, also with less memory.
    else if (!Number.isInteger(shm) || shm < 1 || (shm !== 64 && shm > memory)) e.shm = t.errors.number(1, memory)
    if (!(cpus >= 0.05 && cpus <= 256)) e.cpus = t.errors.number(0.05, 256)
    const env: Record<string, string> = {}
    for (const l of lines(x.env)) {
      const m = /^([A-Za-z_][A-Za-z0-9_]{0,63})=(.*)$/.exec(l)
      if (!m) { e.env = c.badEnv(l); break }
      env[m[1]!] = m[2]!
    }
    const volumes = lines(x.volumes)
    const badVol = volumes.find((v) => !/^[a-z0-9][a-z0-9_.-]{0,62}:\/\S*?(:ro)?$/.test(v))
    if (badVol) e.volumes = c.badVolume(badVol)
    errors = e
    if (Object.keys(e).length) return false
    const next: Container = {
      name, image, network: net!.name, address: x.address.trim(),
      ...(ports.length ? { ports, from: [...x.from] } : {}),
      ...(x.command.trim() ? { command: x.command.trim().split(/\s+/) } : {}),
      ...(Object.keys(env).length ? { env } : {}), ...(volumes.length ? { volumes } : {}),
      memory_mb: memory, ...(shm !== 64 ? { shm_mb: shm } : {}), cpus, ...(x.graphics ? { graphics: true } : {}), ...(x.stopped ? { stopped: true } : {}),
    }
    if (x.at < 0) d.containers.push(next)
    else d.containers[x.at] = next
    return true
  }

  // Said once more before it is turned on: this is the one door through the walls of a container.
  function allowGraphics(on: boolean) { if (on && !confirm(`${c.graphicsWarning}\n\n${c.graphicsAsk}`)) f!.graphics = false }

  async function act(what: 'restart' | 'update', name: string) {
    problem = ''; busy = name
    try { await post(`/api/containers/${what}`, { name }) } catch (e) { problem = message(e) } finally { busy = '' }
  }
  async function showLogs(name: string) {
    problem = ''
    try { logs = { name, text: (await get<{ text: string }>(`/api/containers/logs?name=${encodeURIComponent(name)}`)).text } } catch (e) { problem = message(e) }
  }
  // The editor wants an answer at once, so it stays open until the router has read the file.
  function readCompose(): boolean {
    const x = compose!
    x.error = ''
    post<{ containers: Container[]; notes: string[] }>('/api/containers/compose', { text: x.text, network: net!.name, config: clone(d) }).then((r) => {
      d.containers.push(...r.containers)
      notesAfter = r.notes
      compose = null
    }, (e) => { x.error = message(e) })
    return false
  }
  let notesAfter = $state<string[]>([])
  const mb = (bytes: number) => Math.round(bytes / 1048576)
</script>
<Page title={c.title} intro={c.intro}>
  {#snippet action()}{#if net}<div class="row"><button class="button" onclick={() => (compose = { text: '', notes: [], error: '' })}>{c.import}</button><Add label={c.add} onclick={() => open(-1)} /></div>{/if}{/snippet}
  {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
  {#if notesAfter.length}<div class="note warn" role="status"><strong>{c.notes}</strong><ul>{#each notesAfter as n (n)}<li>{n}</li>{/each}</ul></div>{/if}
  {#if !net}
    <div class="card pad stack"><p>{c.off}</p><div><button class="button primary" onclick={() => makeContainerNetwork(d)}>{c.turnOn}</button></div></div>
  {:else}
    <p class="soft small">{c.network(net.name, net.address)} {live ? (live.storage_limit ? c.limit((live.storage_limit / 1e9).toFixed(1)) : c.noLimit) : ''}</p>
    {#if live?.graphics}{@const g = live.graphics}<div class="card pad" role="status" aria-label={c.graphicsChip}>
      <span class="state"><span class="dot" class:up={g.state === 'normal'} class:down={g.state === 'stopped'}></span>{c.graphicsChip}: {c.graphicsStates[g.state]}</span> <span class="soft small numbers">{c.graphicsNow(g.mhz, g.temperature)}</span>
      <p class="soft small">{g.problem ? `${g.problem[0]!.toUpperCase()}${g.problem.slice(1)}.` : c.graphicsLimits(g.slow, g.stop)}</p></div>{/if}
    <div class="card">{#if d.containers.length}<table class="table">
      <thead><tr><th>{c.name}</th><th>{c.image}</th><th>{c.address}</th><th>{c.state}</th><th>{c.memory}</th><th></th></tr></thead>
      <tbody>{#each d.containers as x, i (x.name)}{@const s = stateOf(x.name)}<tr class="open" onclick={() => open(i)}>
        <td><button class="link">{x.name}</button></td><td data-label={c.image} class="numbers">{x.image}</td>
        <td data-label={c.address} class="numbers">{x.address}{#if x.ports?.length} · {x.ports.join(', ')}{/if}</td>
        <td data-label={c.state}><span class="state"><span class="dot" class:up={s?.state === 'running'} class:down={s?.state === 'failed'}></span>{s ? c.states[s.state] : c.states.planned}</span>
          {#if s?.restarts}<span class="soft small"> · {c.restarts(s.restarts)}</span>{/if}
          {#if s?.update && !s.updating}<span class="soft small"> · {c.results[s.update.result]}</span>{/if}
          {#if s?.problem}<br /><span class="soft small">{s.problem}</span>{/if}</td>
        <td data-label={c.memory} class="numbers">{s?.state === 'running' ? c.used(mb(s.memory), x.memory_mb ?? 256) : ''}</td>
        <td><div class="row">
          {#if s && s.state !== 'off'}
            <button class="button" disabled={busy === x.name || s.updating} onclick={(e) => { e.stopPropagation(); void act('update', x.name) }}>{s.updating || busy === x.name ? c.updating : c.update}</button>
            <button class="button" disabled={busy === x.name} onclick={(e) => { e.stopPropagation(); void act('restart', x.name) }}>{c.restart}</button>
            <button class="button" onclick={(e) => { e.stopPropagation(); void showLogs(x.name) }}>{c.logs}</button>
          {/if}</div></td>
      </tr>{/each}</tbody></table>{:else}<p class="empty">{c.empty}</p>{/if}</div>
  {/if}
</Page>
{#if f}
  <Editor title={f.at < 0 ? c.add : f.name} onclose={() => (f = null)} onsave={save} onremove={f.at >= 0 ? () => { d.containers.splice(f!.at, 1) } : undefined}>
    <Field label={c.name} error={errors.name}>{#snippet children(a)}<input {...a} bind:value={f!.name} autocomplete="off" />{/snippet}</Field>
    <Field label={c.image} hint={c.imageHint} error={errors.image}>{#snippet children(a)}<input {...a} bind:value={f!.image} autocomplete="off" spellcheck="false" />{/snippet}</Field>
    <Field label={c.address} error={errors.address}>{#snippet children(a)}<input {...a} bind:value={f!.address} inputmode="decimal" />{/snippet}</Field>
    <Field label={c.ports} hint={c.portsHint} error={errors.ports}>{#snippet children(a)}<input {...a} bind:value={f!.ports} placeholder="80, 53/udp" />{/snippet}</Field>
    {#if f.ports.trim()}<fieldset><legend>{c.from}</legend><p class="soft small">{c.fromHint}</p>
      {#each others as n (n)}<Check label={n} checked={f.from.includes(n)} onchange={(on) => (f!.from = on ? [...f!.from, n] : f!.from.filter((x) => x !== n))} />{/each}
    </fieldset>{/if}
    <div class="pair">
      <Field label={c.memoryLimit} error={errors.memory}>{#snippet children(a)}<input {...a} bind:value={f!.memory} inputmode="numeric" />{/snippet}</Field>
      <Field label={c.cpus} error={errors.cpus}>{#snippet children(a)}<input {...a} bind:value={f!.cpus} inputmode="decimal" />{/snippet}</Field>
    </div>
    <Field label={c.shm} hint={c.shmHint} error={errors.shm}>{#snippet children(a)}<input {...a} bind:value={f!.shm} inputmode="numeric" />{/snippet}</Field>
    {#if app.status?.graphics_chip || f.graphics}<div class="stack">
      <Check toggle label={c.graphics} hint={app.status && !app.status.graphics_chip ? c.graphicsNone : c.graphicsHint} bind:checked={f.graphics} onchange={allowGraphics} />
      {#if f.graphics}<p class="note warn">{c.graphicsWarning}</p>{/if}
    </div>{/if}
    <Field label={c.env} hint={c.envHint} error={errors.env}>{#snippet children(a)}<textarea {...a} bind:value={f!.env} rows="3" spellcheck="false"></textarea>{/snippet}</Field>
    <Field label={c.volumes} hint={c.volumesHint} error={errors.volumes}>{#snippet children(a)}<textarea {...a} bind:value={f!.volumes} rows="2" spellcheck="false"></textarea>{/snippet}</Field>
    <Field label={c.command} hint={c.commandHint}>{#snippet children(a)}<input {...a} bind:value={f!.command} spellcheck="false" />{/snippet}</Field>
    <Check label={c.stopped} hint={c.stoppedHint} bind:checked={f.stopped} />
  </Editor>
{/if}
{#if compose}
  <Editor title={c.import} onclose={() => (compose = null)} onsave={readCompose}>
    <Field label={c.compose} hint={c.composeHint} error={compose.error}>{#snippet children(a)}<textarea {...a} bind:value={compose!.text} rows="14" spellcheck="false" class="numbers"></textarea>{/snippet}</Field>
  </Editor>
{/if}
{#if logs}
  <Editor title={`${c.logs}: ${logs.name}`} onclose={() => (logs = null)} onsave={() => true}>
    <pre class="logs">{logs.text || c.noLogs}</pre>
  </Editor>
{/if}
<style>.pad { padding: 12px 14px; } .pad p { margin-top: 4px; } .pair { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; align-items: start; } legend { font-weight: 500; padding: 0; margin-bottom: 4px; } .logs { max-height: 60vh; overflow: auto; white-space: pre-wrap; font-size: 12px; margin: 0; } textarea { width: 100%; }</style>
