<script lang="ts">
  // The WireGuard servers: each has its own port, addresses and devices.
  import { app } from '../lib/app.svelte.ts'
  import { freeRange, uses } from '../lib/ranges.ts'
  import { t } from '../texts.ts'
  import Add from './Add.svelte'
  import WireGuardServer from './WireGuardServer.svelte'
  const d = $derived(app.draft!)
  const all = $derived(d.wireguard ?? [])
  const MOST = 16

  function add() {
    // A free range and port, chosen here so that the devices' addresses are known at once.
    const r = freeRange(uses(d), 'wgserver', 24), ports = all.map((w) => w.port ?? 51820), names = all.map((w) => w.name)
    if (d.packages.some((p) => p.name === 'netbird')) ports.push(51820)
    let port = 51820, n = 1
    while (ports.includes(port)) port++
    const name = () => (n === 1 ? 'home' : `home-${n}`)
    while (names.includes(name())) n++
    d.wireguard = [...all, { name: name(), ...(r ? { range: r } : {}), ...(port === 51820 ? {} : { port }) }]
  }
</script>
{#if all.length}
  {#each all as _, i (i)}<WireGuardServer at={i} />{/each}
  {#if all.length < MOST}<div class="spread more"><p class="soft small">{t.wg.several}</p><Add label={t.wg.server} onclick={add} /></div>{/if}
{:else}
  <section class="card" aria-label={t.wg.title}>
    <div class="head spread"><div><h2>{t.wg.title}</h2><p class="soft small">{t.wg.intro}</p></div><button class="button primary" onclick={add}>{t.wg.turnOn}</button></div>
    <p class="empty">{t.wg.off}</p>
  </section>
{/if}
<style>
  .head { padding: 16px 14px 6px; align-items: flex-start; gap: 12px; } .head p { margin-top: 4px; }
  .more { gap: 12px; }
</style>
