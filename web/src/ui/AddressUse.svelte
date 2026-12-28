<script lang="ts">
  // What one of a provider's extra addresses is used for.
  import { app } from '../lib/app.svelte.ts'
  import { sendOut, usesOfAddress } from '../lib/edit.ts'
  import { parseIP, parsePrefix } from '../lib/ip.ts'
  import type { WAN } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Check from './Check.svelte'
  import Editor from './Editor.svelte'
  import Field from './Field.svelte'
  let { wan, address, onclose }: { wan: WAN; address: string; onclose: () => void } = $props()
  const T = t.subnets
  const d = $derived(app.draft!)
  const uses = $derived(usesOfAddress(d, wan, address))
  // svelte-ignore state_referenced_locally
  const now = usesOfAddress(app.draft!, wan, address).from
  let nets = $state(now.filter((x) => parseIP(x) === null)), devices = $state(now.filter((x) => parseIP(x) !== null).join('\n')), error = $state('')
  const elsewhere = (n: string) => wan.outgoing?.find((o) => o.address !== address && o.from.includes(n))?.address
  function save(): boolean {
    const l = [...new Set(devices.split(/[\s,;]+/).filter(Boolean))]
    const wrong = l.filter((x) => { const ip = parseIP(x); return ip === null || !d.networks.some((n) => { const p = parsePrefix(n.address); return p && ip > p.first && ip < p.last && ip !== p.ip }) })
    error = wrong.length ? T.notDevice(wrong.join(', ')) : ''
    if (error) return false
    sendOut(wan, address, [...nets, ...l])
    return true
  }
</script>
<Editor title={T.edit(address)} {onclose} onsave={save}>
  <fieldset><legend>{T.outTitle}</legend><p class="small soft">{T.outHint}</p>
    {#each d.networks as n (n.name)}<Check label={n.name} hint={elsewhere(n.name) ? T.movesFrom(elsewhere(n.name)!) : ''} checked={nets.includes(n.name)} onchange={(on) => (nets = on ? [...nets, n.name] : nets.filter((x) => x !== n.name))} />{/each}
  </fieldset>
  <Field label={T.devices} hint={T.devicesHint} {error}>{#snippet children(a)}<textarea {...a} bind:value={devices} rows="2" spellcheck="false"></textarea>{/snippet}</Field>
  <div><h3>{T.inTitle}</h3>
    {#if uses.forwards.length}<ul>{#each uses.forwards as f, i (i)}<li>{T.forwardsTo(`${f.protocol.toUpperCase()} ${f.port}`, `${f.to}:${f.to_port}`)}</li>{/each}</ul>{:else}<p class="small soft">{T.noForward}</p>{/if}
    <p class="small"><a href="/settings/forwards">{T.toForwards}</a></p></div>
</Editor>
<style>legend { font-weight: 500; padding: 0; margin-bottom: 4px; } h3 { font-size: 1em; } ul { padding-left: 20px; }</style>
