<script lang="ts">
  // One device that always gets the same address.
  import { app } from '../lib/app.svelte.ts'
  import { fixedFor, freeOutside, holder, portsWith, problems, removeFixed, setFixed, type FixedForm } from '../lib/fixed.ts'
  import type { Client } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Editor from './Editor.svelte'
  import Field from './Field.svelte'
  let { network, mac = '', client, onclose }: { network: string; mac?: string; client?: Client | undefined; onclose: () => void } = $props()
  const T = t.fixed, d = app.draft!
  // They stay the same while the panel is open.
  // svelte-ignore state_referenced_locally
  const n = d.networks.find((x) => x.name === network)!, has = fixedFor(n, mac), who = client
  const free = freeOutside(n, app.clients)
  let f = $state<FixedForm>({ mac: has?.mac ?? who?.mac ?? '', address: has?.address ?? who?.ip ?? free ?? '', name: has?.name ?? who?.hostname ?? '', port: has?.port ?? '' })
  let tried = $state(false)
  const errors = $derived(tried ? problems(d, n, f, has?.mac ?? '') : {})
  const other = $derived(holder(app.clients, f.address, f.mac))
  const ports = $derived(portsWith(d, network))
  function save() {
    tried = true
    if (Object.keys(errors).length) return false
    setFixed(n, f, has?.mac ?? '')
    return true
  }
</script>
<Editor title={has ? T.edit : T.add} {onclose} onsave={save} onremove={has ? () => removeFixed(n, has.mac) : undefined}>
  <p class="soft">{T.intro(network)}</p>
  <Field label={t.devices.mac} hint={T.macHint} error={errors.mac}>{#snippet children(a)}<input {...a} bind:value={f.mac} spellcheck="false" autocomplete="off" placeholder="0a:1b:2c:3d:4e:5f" />{/snippet}</Field>
  <Field label={t.devices.ip} hint={T.addressHint(n.dhcp!.start, n.dhcp!.end)} error={errors.address}>{#snippet children(a)}<input {...a} bind:value={f.address} spellcheck="false" autocomplete="off" />{/snippet}</Field>
  {#if free && f.address.trim() !== free}<button type="button" class="button free" onclick={() => (f.address = free)}>{T.useFree(free)}</button>{/if}
  {#if other && !errors.address}<p class="note warn small">{T.inUse(other.hostname || other.mac)}</p>{/if}
  <Field label={t.devices.name} hint={T.nameHint} error={errors.name}>{#snippet children(a)}<input {...a} bind:value={f.name} autocomplete="off" />{/snippet}</Field>
  <Field label={T.port} hint={T.portHint} error={errors.port}>{#snippet children(a)}<select {...a} bind:value={f.port}><option value="">{T.anyPort}</option>{#each ports as p (p)}<option>{p}</option>{/each}{#if f.port && !ports.includes(f.port)}<option>{f.port}</option>{/if}</select>{/snippet}</Field>
  {#if f.port && who?.port && f.port !== who.port}<p class="note warn small">{T.otherPort(who.port, f.port)}</p>{/if}
</Editor>
<style>.free { justify-self: start; margin-top: -8px; }</style>
