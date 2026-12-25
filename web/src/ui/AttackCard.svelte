<script lang="ts">
  // Is the router under attack? What CrowdSec and Suricata say, in plain words.
  import { app } from '../lib/app.svelte.ts'
  import { attack, who } from '../lib/dashboard.ts'
  import { ago, exact } from '../lib/format.ts'
  import { t } from '../texts.ts'
  import Emergency from './Emergency.svelte'
  import Icon from './Icon.svelte'
  const a = $derived(attack(app.status ?? {}, app.clients))
  const name = (x: string) => who(x, app.clients, app.base?.containers)
  const n = (x: number) => x.toLocaleString('en')
  const T = t.dashboard.attack
</script>
<section class="card pad stack" aria-label={T.title}>
  <div class="spread"><h2>{T.title}</h2><div class="row"><a href="/security">{T.more}</a><Emergency /></div></div>
  <div class="verdict {a.level}" role="status"><Icon name={a.level === 'look' || a.level === 'blind' ? 'warning' : 'shield'} size={22} /><div><strong>{T.says[a.level][0]}</strong><p class="small">{T.says[a.level][1]}</p></div></div>
  {#each a.problems as p (p)}<p class="note warn small">{p}</p>{/each}
  {#if a.look.length}
    <ul class="found">
      {#each a.look.slice(0, 3) as x (x.id)}<li><span>{(x.inside ? T.from : T.to)(name(x.inside ? x.from : x.to))}</span> <span class="soft small">{x.rule}, <time datetime={x.time} title={exact(x.time)}>{ago(x.time)}</time></span></li>{/each}
    </ul>
    {#if a.look.length > 3}<p class="soft small">{T.moreLook(a.look.length - 3)}</p>{/if}
  {/if}
  <dl>
    {#if a.crowdsec}<dt>CrowdSec</dt><dd>{T.blocked(n(a.crowdsec.blocked), a.crowdsec.blocked)} {T.refused(n(a.crowdsec.refused), a.crowdsec.refused)}{#if a.crowdsec.shared}{' '}{T.shared(n(a.crowdsec.shared))}{/if}</dd>
    {:else}<dt>CrowdSec</dt><dd class="soft">{T.noCrowdSec} <a href="/settings/packages">{T.install}</a></dd>{/if}
    {#if a.suricata}<dt>Suricata</dt><dd>{T.noticed(n(a.suricata.noticed), a.suricata.noticed)} {a.suricata.stops ? T.stopped(n(a.suricata.stopped), a.suricata.stopped) : T.only}</dd>
    {:else}<dt>Suricata</dt><dd class="soft">{T.noSuricata} <a href="/settings/packages">{T.install}</a></dd>{/if}
    {#if a.wireguard}<dt>WireGuard</dt><dd>{a.wireguard.flooded.length ? T.flooded(a.wireguard.flooded.join(', ')) : T.knocked(n(a.wireguard.strangers), a.wireguard.strangers)}</dd>{/if}
  </dl>
</section>
<style>
  .pad { padding: 16px 18px; min-width: 0; }
  .verdict { display: flex; gap: 12px; padding: 12px 14px; border-radius: 8px; background: var(--hover); } .verdict :global(svg) { flex: none; margin-top: 1px; }
  .verdict.quiet :global(svg), .verdict.tried :global(svg) { color: var(--good); }
  .verdict.look, .verdict.blind { background: var(--warn-soft); } .verdict.look :global(svg), .verdict.blind :global(svg) { color: var(--warn); }
  .found { list-style: none; margin: 0; padding: 0; display: grid; gap: 8px; } .found li { overflow-wrap: anywhere; }
  dl { display: grid; grid-template-columns: auto 1fr; gap: 8px 16px; } dt { font-weight: 600; } dd { min-width: 0; }
</style>
