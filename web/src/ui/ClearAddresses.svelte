<script lang="ts">
  // Forgets who is not here, and lets the others ask for their address again.
  import { message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { portsWith } from '../lib/fixed.ts'
  import { t } from '../texts.ts'
  import Check from './Check.svelte'
  import Dialog from './Dialog.svelte'
  let { network, onclose }: { network: string; onclose: () => void } = $props()
  const T = t.clearing
  let reconnect = $state(true), busy = $state(false), problem = $state(''), done = $state<{ forgotten: number; ports: string[] } | null>(null)
  // Only what is applied counts: whoever forgets that sees nothing happen.
  const dhcp = (c: typeof app.base) => JSON.stringify(c?.networks.find((n) => n.name === network)?.dhcp)
  const waiting = $derived(dhcp(app.base) !== dhcp(app.draft))
  const ports = $derived(app.base ? portsWith(app.base, network) : [])
  async function clear() {
    busy = true; problem = ''
    try { done = await post('/api/dhcp/clear', { network, clear: true, ...(reconnect ? { reconnect: true } : {}) }) } catch (e) { problem = message(e) } finally { busy = false }
  }
</script>
<Dialog title={T.title(network)} locked={busy} {onclose}>
  {#if done}
    <p role="status">{T.done(done.forgotten)}{done.ports.length ? ` ${T.reconnecting(done.ports.join(', '))}` : ''}</p>
    <p class="soft small">{T.wifi}</p>
  {:else}
    <p>{T.what}</p>
    {#if waiting}<p class="note warn">{T.applyFirst}</p>{/if}
    <Check label={T.reconnect(ports.join(', '))} hint={T.reconnectHint} bind:checked={reconnect} />
    <p class="soft small">{T.wifi}</p>
    {#if problem}<p class="bad" role="alert">{problem}</p>{/if}
  {/if}
  {#snippet footer()}
    {#if done}<button type="button" class="button primary" onclick={onclose}>{t.act.close}</button>
    {:else}<button type="button" class="button" disabled={busy} onclick={onclose}>{t.act.cancel}</button><button type="button" class="button primary" disabled={busy} onclick={clear}>{T.go}</button>{/if}
  {/snippet}
</Dialog>
