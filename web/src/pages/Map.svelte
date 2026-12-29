<script lang="ts">
  // A map of the network: the internet, the router, the networks and VPNs, and
  // the devices in each, with traffic now and a slider back through 24 hours.
  // Everything is drawn here. SPDX-License-Identifier: AGPL-3.0-or-later
  import { onMount } from 'svelte'
  import { get } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { nameOf } from '../lib/devices.ts'
  import { bytes } from '../lib/format.ts'
  import type { Load, MapSeries, MapTraffic, VPNDevices } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Page from '../ui/Page.svelte'

  const STEPS = 288
  let data = $state.raw<MapTraffic | null>(null)
  let vpnDev = $state.raw<VPNDevices[]>([])
  let busy = $state.raw<Load | null>(null)
  let step = $state(STEPS - 1) // the newest step
  let chosen = $state('') // "net:home", "vpn:tailscale", "wan:wan1", or ''

  const load = () => get<MapTraffic>('/api/map', 20).then((m) => { data = m; if (live) step = STEPS - 1 }).catch(() => {})
  const loadVPN = () => get<VPNDevices[]>('/api/vpn-devices', 20).then((l) => { vpnDev = l }).catch(() => {})
  const loadBusy = () => get<Load>('/api/load?hours=1', 20).then((l) => { busy = l }).catch(() => {})
  const live = $derived(step === STEPS - 1)
  onMount(() => {
    void load(); void loadVPN(); void loadBusy()
    const every = setInterval(() => { if (!document.hidden && app.live) { void load(); void loadVPN(); void loadBusy() } }, 5000)
    return () => clearInterval(every)
  })

  const at = (s: MapSeries | undefined) => (s ? (s.down[step] ?? 0) + (s.up[step] ?? 0) : 0)
  const atDU = (s: MapSeries | undefined) => ({ down: s?.down[step] ?? 0, up: s?.up[step] ?? 0 })
  /** Bytes in one 5-minute step as a rate. */
  function rate(b: number): string {
    const bits = (b * 8) / (data?.step ?? 300)
    for (const [size, unit] of [[1e9, 'Gbit/s'], [1e6, 'Mbit/s'], [1e3, 'kbit/s']] as const)
      if (bits >= size) return `${(bits / size).toFixed(bits / size < 10 ? 1 : 0)} ${unit}`
    return `${Math.round(bits)} bit/s`
  }
  const when = $derived.by(() => {
    if (!data) return ''
    if (live) return t.map.now
    const d = new Date((data.to - (STEPS - 1 - step) * data.step) * 1000)
    return d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
  })

  // The nodes of each tier.
  type Node = { id: string; title: string; sub: string; series?: MapSeries; up?: boolean; count?: number }
  const wans = $derived.by<Node[]>(() => (app.status?.wans ?? []).map((w) => ({
    id: `wan:${w.name}`, title: w.name, sub: w.up ? t.map.up : t.map.down, series: data?.wans[w.name], up: w.up,
  })))
  const networks = $derived.by<Node[]>(() => (app.base?.networks ?? []).map((n) => ({
    id: `net:${n.name}`, title: n.name, sub: n.kind === 'containers' ? t.map.containers : t.map.vlan(n.vlan),
    series: data?.networks[n.name], count: app.clients.filter((c) => c.network === n.name).length,
  })))
  const vpns = $derived.by<Node[]>(() => (data?.vpns ?? []).map((v) => ({
    id: `vpn:${v.name}`, title: v.name, sub: t.map.vpnKind[v.kind] ?? v.kind, series: v.series,
    count: vpnDev.find((g) => g.name === v.name || (!g.name && g.kind === v.name))?.devices.length,
  })))
  const lower = $derived([...networks, ...vpns])

  // Layout: internet on top, the router in the middle, networks and VPNs below.
  const W = $derived(Math.max(1000, wans.length * 190, lower.length * 180))
  const H = 440
  const MARGIN = 95
  const spread = (i: number, n: number) => MARGIN + ((W - 2 * MARGIN) * (i + 0.5)) / Math.max(1, n)
  const maxEdge = $derived(Math.max(1, ...wans.map((w) => at(w.series)), ...lower.map((n) => at(n.series))))
  const width = (v: number) => 2 + 9 * Math.sqrt(v / maxEdge)

  const chosenDevices = $derived.by(() => {
    if (!data) return []
    if (chosen.startsWith('net:')) {
      const net = chosen.slice(4)
      return app.clients.filter((c) => c.network === net)
        .map((c) => ({ key: c.mac, name: nameOf(c, app.base?.containers) || c.ip, meta: c.ip, bytes: (data!.devices[c.mac]?.down ?? 0) + (data!.devices[c.mac]?.up ?? 0) }))
        .sort((a, b) => b.bytes - a.bytes)
    }
    if (chosen.startsWith('vpn:')) {
      const name = chosen.slice(4)
      const g = vpnDev.find((x) => x.name === name || (!x.name && x.kind === name))
      return (g?.devices ?? []).map((v, i) => ({ key: v.name || v.addresses[0] || String(i), name: v.name || v.addresses[0] || '?', meta: v.addresses[0] ?? '', bytes: v.addresses.reduce((s, a) => s + (data!.devices[a]?.down ?? 0) + (data!.devices[a]?.up ?? 0), 0) }))
        .sort((a, b) => b.bytes - a.bytes)
    }
    return []
  })
  let showAll = $state(false)
  $effect(() => { void chosen; showAll = false })
  const chosenNode = $derived([...wans, ...lower].find((n) => n.id === chosen))

  function pick(id: string) { chosen = chosen === id ? '' : id }
  function keyPick(e: KeyboardEvent, id: string) { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); pick(id) } }
</script>

<Page title={t.map.title} intro={t.map.intro}>
  {#if !data}
    <p class="empty" role="status">{t.loading}</p>
  {:else}
    <div class="card">
      <div class="scroll">
        <svg viewBox="0 0 {W} {H}" role="group" aria-label={t.map.title} class="map" style="max-width: {W}px">
          <!-- edges: the router to each node -->
          {#each wans as w, i (w.id)}
            <line x1={spread(i, wans.length)} y1="80" x2={W / 2} y2="200" stroke="var(--accent)" stroke-opacity="0.5" stroke-width={width(at(w.series))} stroke-linecap="round" />
          {/each}
          {#each lower as n, i (n.id)}
            <line x1={W / 2} y1="256" x2={spread(i, lower.length)} y2="340" stroke="var(--accent)" stroke-opacity="0.5" stroke-width={width(at(n.series))} stroke-linecap="round" />
          {/each}

          <!-- internet / WAN nodes -->
          {#each wans as w, i (w.id)}
            {@const x = spread(i, wans.length)}
            <g class="node" class:chosen={chosen === w.id} class:off={!w.up} role="button" tabindex="0" aria-pressed={chosen === w.id}
              aria-label="{t.map.wanLabel(w.title)}, {w.up ? t.map.up : t.map.down}, {rate(at(w.series))}" onclick={() => pick(w.id)} onkeydown={(e) => keyPick(e, w.id)}>
              <rect x={x - 70} y="32" width="140" height="48" rx="10" />
              <text x={x} y="54" class="label">{w.title}</text>
              <text x={x} y="70" class="sub">{rate(at(w.series))}</text>
            </g>
          {/each}

          <!-- the router -->
          <g class="router">
            <rect x={W / 2 - 85} y="200" width="170" height="56" rx="12" />
            <text x={W / 2} y="224" class="label">{app.base?.hostname ?? t.product}</text>
            <text x={W / 2} y="242" class="sub">{busy ? t.map.load(Math.round(busy.now.cpu), Math.round((busy.now.memory_used / busy.now.memory_total) * 100)) : ''}</text>
          </g>

          <!-- networks and VPNs -->
          {#each lower as n, i (n.id)}
            {@const x = spread(i, lower.length)}
            <g class="node" class:chosen={chosen === n.id} role="button" tabindex="0" aria-pressed={chosen === n.id}
              aria-label="{n.title}, {n.sub}{n.count != null ? ', ' + t.map.devices(n.count) : ''}, {rate(at(n.series))}" onclick={() => pick(n.id)} onkeydown={(e) => keyPick(e, n.id)}>
              <rect x={x - 75} y="340" width="150" height="56" rx="10" />
              <text x={x} y="362" class="label">{n.title}</text>
              <text x={x} y="378" class="sub">{n.sub}{n.count != null ? ` · ${t.map.devices(n.count)}` : ''}</text>
              <text x={x} y="392" class="sub soft">{rate(at(n.series))}</text>
            </g>
          {/each}
        </svg>
      </div>

      <div class="controls">
        <label class="hidden" for="slider">{t.map.sliderLabel}</label>
        <input id="slider" type="range" min="0" max={STEPS - 1} bind:value={step} aria-valuetext={when} />
        <span class="at" aria-live="polite">{when}</span>
        {#if !live}<button class="button plain" onclick={() => (step = STEPS - 1)}>{t.map.toNow}</button>{/if}
      </div>
      <p class="legend soft small">{t.map.legend(rate(at(data.internet)))}</p>
    </div>

    {#if chosenNode}
      <section class="card" aria-label={chosenNode.title}>
        <div class="spread head">
          <div><h2>{chosenNode.title}</h2><p class="soft small">{chosenNode.sub}</p></div>
          <div class="nums">
            <span>↓ {bytes(atDU(chosenNode.series).down)}</span>
            <span>↑ {bytes(atDU(chosenNode.series).up)}</span>
            <span class="soft">{t.map.inStep}</span>
          </div>
        </div>
        {#if chosen.startsWith('wan:')}
          <p class="soft small">{t.map.wanHint}</p>
        {:else if chosenDevices.length === 0}
          <p class="soft small">{t.map.noDevices}</p>
        {:else}
          <ul class="devices">
            {#each (showAll ? chosenDevices : chosenDevices.slice(0, 12)) as d (d.key)}
              <li><span class="name">{d.name}</span><span class="soft small">{d.meta}</span><span class="dbytes">{d.bytes ? bytes(d.bytes) : '–'}</span></li>
            {/each}
          </ul>
          {#if chosenDevices.length > 12 && !showAll}
            <button class="button plain" onclick={() => (showAll = true)}>{t.map.more(chosenDevices.length - 12)}</button>
          {/if}
          <p class="soft small">{t.map.sizedBy}</p>
        {/if}
      </section>
    {/if}
  {/if}
</Page>

<style>
  .scroll { min-width: 0; }
  .map { display: block; width: 100%; height: auto; }
  .map text { text-anchor: middle; fill: var(--ink); font-size: 13px; }
  .map .label { font-weight: 600; }
  .map .sub { font-size: 11px; fill: var(--soft); }
  .map .sub.soft { fill: var(--accent); }
  .node rect { fill: var(--raised); stroke: var(--line); stroke-width: 1; cursor: pointer; }
  .node:hover rect { stroke: var(--accent); }
  .node:focus-visible { outline: none; }
  .node:focus-visible rect { stroke: var(--accent); stroke-width: 2.5; }
  .node.chosen rect { fill: var(--accent-soft); stroke: var(--accent); stroke-width: 2; }
  .node.off rect { stroke: var(--bad-fill); stroke-dasharray: 4 3; }
  .node.off text.label { fill: var(--soft); }
  .router rect { fill: var(--accent); }
  .router text { fill: #fff; }
  .router .sub { fill: rgb(255 255 255 / 0.85); }
  .controls { display: flex; align-items: center; gap: 12px; margin-top: 12px; }
  .controls input[type='range'] { flex: 1; accent-color: var(--accent); }
  .at { min-width: 56px; font-variant-numeric: tabular-nums; text-align: right; }
  .legend { margin: 8px 0 0; }
  .head h2 { margin: 0; }
  .nums { display: flex; gap: 10px; align-items: baseline; font-variant-numeric: tabular-nums; }
  .devices { list-style: none; margin: 10px 0 0; padding: 0; display: grid; gap: 2px; max-height: 360px; overflow-y: auto; }
  .devices li { display: grid; grid-template-columns: 1fr auto auto; gap: 10px; align-items: baseline; padding: 6px 4px; border-bottom: 1px solid var(--line); }
  .devices .name { font-weight: 500; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .dbytes { font-variant-numeric: tabular-nums; }
  @media (max-width: 640px) { .nums { flex-direction: column; gap: 0; } }
</style>
