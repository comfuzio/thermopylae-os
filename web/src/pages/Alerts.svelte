<script lang="ts">
  import { app } from '../lib/app.svelte.ts'
  import { ago, exact } from '../lib/format.ts'
  import { t } from '../texts.ts'
  import Icon from '../ui/Icon.svelte'
  import Page from '../ui/Page.svelte'

  // What was new when the page opened stays marked while it is open.
  const before = app.seenAlert
  $effect(() => { void app.refreshAlerts() })
  // While this page is open, what it lists is not new.
  $effect(() => { if (app.alerts.alerts.length) app.readAlerts() })
  const channels = $derived(app.alerts.channels)
</script>
<Page title={t.alerts.title} intro={t.alerts.intro}>
  {#snippet action()}<a class="button" href="/settings/channels">{t.alerts.setUp}</a>{/snippet}
  <section class="card pad" aria-label={t.alerts.channels}>
    {#if channels.length}
      <ul class="channels">
        {#each channels as c (c.name)}
          <li>
            <span class="state"><span class="dot" class:up={c.state === 'ok'} class:down={c.state === 'refused'} class:wait={c.state === 'retrying'}></span><b>{c.name}</b></span>
            <span class="soft small">{t.alerts.state[c.state]}{#if c.waiting}, {t.alerts.waiting(c.waiting)}{/if} · {c.last_sent ? t.alerts.lastSent(ago(c.last_sent)) : t.alerts.never}</span>
            {#if c.error && c.state !== 'ok'}<span class="small" class:bad={c.state === 'refused'} class:warn={c.state === 'retrying'}>{c.error}</span>{/if}
          </li>
        {/each}
      </ul>
    {:else}<p class="soft">{t.alerts.alone}</p>{/if}
  </section>
  <div class="card">
    {#if app.alerts.alerts.length}
      <table class="table">
        <thead><tr><th>{t.alerts.what}</th><th>{t.alerts.when}</th></tr></thead>
        <tbody>
          {#each app.alerts.alerts as a (a.id)}
            <tr class:unread={a.id > before}>
              <td><span class="what"><span class="level {a.level}"><Icon name={a.level === 'info' ? 'info' : 'warning'} size={18} /></span><span class="tag">{t.alerts.short[a.kind] ?? a.kind}</span><span>{a.text}</span></span></td>
              <td data-label={t.alerts.when} class="when"><time datetime={a.time} title={exact(a.time)}>{ago(a.time)}</time></td>
            </tr>
          {/each}
        </tbody>
      </table>
    {:else}<p class="empty">{t.alerts.empty}</p>{/if}
  </div>
</Page>
<style>
  .pad { padding: 14px 18px; }
  .channels { list-style: none; display: grid; gap: 10px; }
  .channels li { display: flex; flex-wrap: wrap; align-items: baseline; gap: 4px 14px; }
  .dot.wait { background: var(--warn); }
  .what { display: flex; align-items: center; gap: 10px; } .what .tag { min-width: 10em; text-align: center; }
  .level { display: flex; color: var(--soft); } .level.warning { color: var(--warn); } .level.error { color: var(--bad); }
  .when { white-space: nowrap; color: var(--soft); width: 1%; }
  tr.unread td:first-child { box-shadow: inset 3px 0 0 var(--accent); }
</style>
