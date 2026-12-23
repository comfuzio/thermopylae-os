<script lang="ts">
  import { app, place } from '../lib/app.svelte.ts'
  import { networksVia } from '../lib/edit.ts'
  import { ago, bits, exact } from '../lib/format.ts'
  import { t } from '../texts.ts'
  import Front from '../ui/Front.svelte'
  import Icon from '../ui/Icon.svelte'
  import Page from '../ui/Page.svelte'
  import PingCard from '../ui/PingCard.svelte'
  import State from '../ui/State.svelte'
  import Throughput from '../ui/Throughput.svelte'
  import AttackCard from '../ui/AttackCard.svelte'
  import BlockingStatus from '../ui/BlockingStatus.svelte'
  import Copy from '../ui/Copy.svelte'
  import LoadCard from '../ui/LoadCard.svelte'
  import ServicesCard from '../ui/ServicesCard.svelte'
  import UsageCard from '../ui/UsageCard.svelte'
  const wans = $derived(app.status?.wans ?? [])
  const vpns = $derived(app.status?.vpns ?? [])
  const internet = $derived(wans.filter((w) => !w.service))
  const up = $derived(internet.filter((w) => w.up).length)
  const active = $derived(app.clients.filter((c) => c.port))
  const networks = $derived((app.base?.networks ?? []).filter((n) => n.kind !== 'containers').map((n) => ({ name: n.name, count: active.filter((c) => c.network === n.name).length })))
  const most = $derived(Math.max(1, ...networks.map((n) => n.count)))
  const system = $derived(app.status?.system)
  const uses = (vpn: string) => (app.base ? networksVia(app.base, vpn) : [])
</script>
<Page title={t.dashboard.title}>
  {#snippet action()}
    <span class="state big"><span class="dot" class:up={up > 0} class:down={!up}></span><strong>{!up ? t.dashboard.offline : up < internet.length ? t.dashboard.part : t.dashboard.online}</strong></span>
  {/snippet}
  {#if system?.failed}<p class="note warn" role="status">{t.updates.failed(system.failed, system.version)}</p>{/if}
  {#if system?.ready}<p class="note spread" role="status"><span>{t.updates.ready(system.ready)}</span> <a href="/settings/updates">{t.updates.toRestart}</a></p>
  {:else if system?.update}<p class="note spread" role="status"><span>{t.updates.available(system.update)}</span> <a href="/settings/updates">{t.updates.show}</a></p>{/if}
  <div class="wans" role="group" aria-label={t.dashboard.connections}>
    {#each wans as w (w.name)}
      <article class="card pad">
        <div class="spread head"><h2>{w.name}</h2><State up={w.up} /></div>
        <p class="soft address">{#if w.address}<Copy text={w.address.split('/')[0]!} more={w.address.includes('/') ? `/${w.address.split('/')[1]}` : ''} />{:else}{t.dashboard.noAddress}{/if}</p>
        {#if w.problem}<p class="small warn">{t.dashboard.problems[w.problem] ?? w.problem}</p>{/if}
        {#if !w.service}<Throughput name={w.port} />{/if}
      </article>
    {/each}
  </div>
  <div class="two"><div class="column"><LoadCard /><UsageCard /></div><div class="column"><AttackCard /><ServicesCard /></div></div>
  <PingCard />
  <section class="card pad"><h2 class="title">{t.dashboard.ports}</h2><Front onopen={(mac) => { history.replaceState({ port: mac }, ''); place.go('/ports'); history.replaceState({ port: mac }, '') }} /></section>
  <div class="two">
    <section class="card pad">
      <div class="spread title"><h2>{t.dashboard.devices} <span class="soft numbers">{active.length}</span></h2><a href="/devices">{t.dashboard.allDevices}</a></div>
      <ul class="bars">
        {#each networks as n (n.name)}<li><span>{n.name}</span><span class="track"><span class="fill" style="width: {(n.count / most) * 100}%"></span></span><span class="numbers">{n.count}</span></li>{/each}
      </ul>
      {#if vpns.length}
        <h2 class="title second">{t.dashboard.vpn}</h2>
        <ul class="vpns">
          {#each vpns as v (v.name)}{@const n = uses(v.name)}
            <li><div class="spread"><span class="row"><State up={v.up} text={v.name} /> {#if n.length}<span class="soft small">{n.join(', ')}</span>{/if}</span><span class="numbers soft small">{bits(app.now[v.name]?.rx_bps ?? 0)}</span></div>
              {#if !v.up && n.length}<p class="small warn">{t.vpn.offline(n.join(', '))}</p>{/if}</li>
          {/each}
        </ul>
      {/if}
    </section>
    <section class="card pad">
      <h2 class="title">{t.dashboard.events}</h2>
      {#if app.events.length}
        <ul class="events">
          {#each app.events.slice(0, 12) as e (e.id)}<li><span class={e.level === 'error' ? 'bad' : e.level === 'warning' ? 'warn' : 'soft'}><Icon name={e.level === 'info' ? 'info' : 'warning'} size={17} /></span><span class="text">{e.text}</span><time class="soft small" datetime={e.time} title={exact(e.time)}>{ago(e.time)}</time></li>{/each}
        </ul>
      {:else}<p class="soft">{t.dashboard.noEvents}</p>{/if}
    </section>
    {#if app.base?.dns.blocking?.networks?.length}<BlockingStatus />{/if}
  </div>
</Page>
<style>
  .pad { padding: 16px 18px; min-width: 0; }
  .wans { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 340px), 1fr)); gap: 16px; }
  .two { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 340px), 1fr)); gap: 16px; align-items: start; }
  .column { display: grid; gap: 16px; min-width: 0; }
  .address { margin-bottom: 12px; } .title { margin-bottom: 12px; } .second { margin-top: 22px; }
  ul { list-style: none; display: grid; gap: 10px; }
  .bars li { display: grid; grid-template-columns: 90px 1fr 28px; gap: 10px; align-items: center; } .bars .numbers { text-align: right; }
  .track { height: 8px; border-radius: 4px; background: var(--hover); } .fill { display: block; height: 100%; border-radius: 4px; background: var(--download); }
  .events li { display: grid; grid-template-columns: 18px 1fr auto; gap: 8px; align-items: start; } .events span:first-child { margin-top: 2px; display: flex; }
  .events time { white-space: nowrap; }
</style>
