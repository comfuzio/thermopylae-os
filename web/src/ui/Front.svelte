<script lang="ts">
  // The router seen from the front: one socket for each port.
  import { app } from '../lib/app.svelte.ts'
  import { slow } from '../lib/edit.ts'
  import { bits, link } from '../lib/format.ts'
  import type { Role } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Icon from './Icon.svelte'
  let { onopen, selected = '' }: { onopen: (mac: string) => void; selected?: string } = $props()

  interface Socket { mac: string; name: string; role?: Role; up: boolean; missing: boolean; sub: string; you: boolean; busy: number; loop?: boolean; speed: string; slow: boolean }
  /** The VLANs of a provider, if it uses any. */
  function vlans(port: string): string {
    const all = [...app.draft!.wans, ...app.draft!.through].flatMap((x) => (x.port === port && x.vlan ? [x.vlan] : []))
    return all.length ? `VLAN ${all.sort((a, b) => a - b).join(', ')}` : ''
  }
  const sockets = $derived.by(() => {
    const seen = new Map((app.status?.ports ?? []).map((p) => [p.mac, p]))
    const out: Socket[] = (app.draft?.ports ?? []).map((p) => {
      const s = seen.get(p.mac)
      const r = s && app.now[s.name]
      return { mac: p.mac, name: p.name, role: p.role, up: s?.state === 'UP', missing: !!app.status && !s, sub: p.role === 'wan' ? vlans(p.name) : p.role === 'trunk' ? [p.network, ...(p.tagged ?? [])].filter(Boolean).join(', ') : p.network ?? '', you: !!s && app.me?.port === s.name, busy: r ? r.rx_bps + r.tx_bps : 0, loop: !!s?.loop, speed: s?.speed ? link(s.speed) : '', slow: slow(s) && !p.speed }
    })
    for (const s of app.status?.ports ?? []) if (!app.draft?.ports.some((p) => p.mac === s.mac)) out.push({ mac: s.mac, name: s.name, up: s.state === 'UP', missing: false, sub: t.ports.new, you: false, busy: 0, speed: '', slow: false })
    return out
  })
  const says = (s: Socket) => [t.diff.port(s.name), t.roles[s.role ?? 'none'], s.sub, s.missing ? t.ports.missing : s.up ? s.speed || t.ports.up : t.ports.down, s.loop ? t.ports.looped : '', s.you ? t.ports.you : ''].filter(Boolean).join(', ')
</script>
<div class="front" role="group" aria-label={t.ports.front}>
  {#each sockets as s (s.mac)}
    <button type="button" class="port" class:selected={selected === s.mac} aria-label={says(s)} title={says(s)} onclick={() => onopen(s.mac)}>
      <svg viewBox="0 0 48 40" class={['socket', s.role, s.up && 'up', s.missing && 'missing', s.loop && 'loop']} aria-hidden="true">
        <rect x="1.500" y="1.500" width="45" height="37" rx="5" class="frame" />
        <path d="M9 32V14h7v-5h16v5h7v18z" class="hole" />
        <path d="M15 32v-5M19 32v-5M23 32v-5M27 32v-5M31 32v-5" class="pins" />
        <circle cx="7" cy="7" r="2.600" class="light" />
      </svg>
      <span class="name">{s.name}{#if s.you}<span class="you" title={t.ports.you}><Icon name="check" size={13} /></span>{/if}</span>
      {#if s.loop}<span class="sub warn">{t.ports.looped}</span>{:else}<span class="sub">{t.roles[s.role ?? 'none']}</span>{/if}
      {#if s.speed}<span class="sub" class:warn={s.slow}>{s.speed}</span>{/if}
      <span class="sub">{s.sub || (s.up && s.role === 'wan' ? bits(s.busy) : '') || '–'}</span>
    </button>
  {/each}
</div>
<style>
  .front { display: flex; flex-wrap: wrap; gap: 6px; padding: 14px; border-radius: 10px; background: var(--chassis); border: 1px solid var(--line); }
  .port { display: grid; justify-items: center; gap: 1px; width: 92px; padding: 10px 4px 8px; border: 2px solid transparent; border-radius: 8px; background: none; }
  .port:hover { background: var(--card); }
  .selected { background: var(--card); border-color: var(--accent); }
  .socket { width: 54px; margin-bottom: 5px; }
  .frame { fill: var(--card); stroke: var(--line-strong); stroke-width: 2; }
  .hole { fill: var(--socket); }
  .pins { stroke: #c9a13b; stroke-width: 1.600; }
  .light { fill: var(--line-strong); }
  .up .light { fill: var(--good-fill); }
  .loop .frame { stroke: var(--warn); } .loop .light { fill: var(--warn); }
  .wan .frame { stroke: var(--accent); }
  .disabled, .missing { opacity: 0.45; }
  .missing .frame { stroke-dasharray: 4 3; }
  .name { font-weight: 600; display: inline-flex; align-items: center; gap: 2px; }
  .you { color: var(--good); display: inline-flex; }
  .sub:not(.warn) { color: var(--soft); }
  .sub { font-size: 12px; max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  @media (max-width: 640px) { .port { width: calc(33.3% - 4px); } }
</style>
