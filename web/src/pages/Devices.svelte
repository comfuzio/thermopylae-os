<script lang="ts">
  import { app } from '../lib/app.svelte.ts'
  import { sayExit } from '../lib/diff.ts'
  import { exitOf } from '../lib/edit.ts'
  import { ago, exact } from '../lib/format.ts'
  import type { Client } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Dialog from '../ui/Dialog.svelte'
  import Net from '../ui/Net.svelte'
  import Page from '../ui/Page.svelte'
  let search = $state(''), network = $state(''), chosen = $state('')
  const shown = $derived(app.clients.filter((c) => (!network || c.network === network) && [c.hostname, c.ip, c.mac, c.network, c.port].some((x) => x.toLowerCase().includes(search.trim().toLowerCase()))))
  const c = $derived(app.clients.find((x) => x.ip === chosen))
  const name = (x: Client) => x.hostname || t.devices.unknown
</script>
<Page title={t.devices.title} intro={t.devices.summary(app.clients.length, app.clients.filter((x) => x.port).length)}>
  <div class="row">
    <label class="hidden" for="search">{t.devices.search}</label><input id="search" class="search" type="search" placeholder={t.devices.search} bind:value={search} />
    <label class="hidden" for="net">{t.devices.network}</label><select id="net" class="net" bind:value={network}><option value="">{t.devices.all}</option>{#each app.base?.networks ?? [] as n (n.name)}<option>{n.name}</option>{/each}</select>
  </div>
  <div class="card">
    {#if shown.length}
      <table class="table">
        <thead><tr><th>{t.devices.name}</th><th>{t.devices.ip}</th><th>{t.devices.network}</th><th>{t.devices.port}</th><th>{t.devices.seen}</th></tr></thead>
        <tbody>
          {#each shown as x (x.ip)}
            <tr class="open" class:quiet={!x.port} onclick={() => (chosen = x.ip)}>
              <td><span class="row"><span class="dot" class:up={x.port}></span><button class="link">{name(x)}</button>{#if x.you}<span class="tag blue">{t.devices.you}</span>{/if}</span></td>
              <td data-label={t.devices.ip} class="numbers">{x.ip}</td><td data-label={t.devices.network}><Net name={x.network} /></td><td data-label={t.devices.port}>{x.port || '–'}</td>
              <td data-label={t.devices.seen}><time datetime={x.last_seen} title={exact(x.last_seen)}>{ago(x.last_seen)}</time></td>
            </tr>
          {/each}
        </tbody>
      </table>
    {:else}<p class="empty">{t.devices.empty}</p>{/if}
  </div>
</Page>
{#if c}
  <Dialog side title={name(c)} onclose={() => (chosen = '')}>
    <dl>
      <dt>{t.devices.status}</dt><dd><span class="state"><span class="dot" class:up={c.port}></span>{c.port ? t.devices.connected : t.devices.quiet}</span></dd>
      <dt>{t.devices.ip}</dt><dd class="mono">{c.ip}</dd>
      <dt>{t.devices.mac}</dt><dd class="mono">{c.mac}</dd>
      <dt>{t.devices.network}</dt><dd><Net name={c.network} /></dd>
      <dt>{t.devices.port}</dt><dd>{c.port || '–'}</dd>
      {#if app.base}<dt>{t.devices.via}</dt><dd>{sayExit(exitOf(app.base, c.network))}</dd>{/if}
      <dt>{t.devices.seen}</dt><dd>{exact(c.last_seen)}</dd>
    </dl>
  </Dialog>
{/if}
<style>
  .search { max-width: 280px; } .net { width: auto !important; }
  dl { display: grid; grid-template-columns: auto 1fr; gap: 10px 20px; } dt { color: var(--soft); }
</style>
