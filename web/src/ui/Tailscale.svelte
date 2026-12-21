<script lang="ts">
  // Everything about Tailscale: the login, which works at once, and the
  // settings, which are part of the configuration.
  import { message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import type { Tailscale } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Advanced from './Advanced.svelte'
  import Check from './Check.svelte'
  import Field from './Field.svelte'
  const d = $derived(app.draft!)
  const s = $derived(app.status?.tailscale)
  const running = $derived(!!app.base?.packages.some((p) => p.name === 'tailscale'))
  let key = $state(''), busy = $state(false), problem = $state(''), asked = $state(false)
  const link = $derived(/^https?:\/\//.test(s?.login_url ?? '') ? s!.login_url! : '')

  async function send(path: string, body?: unknown) {
    problem = ''; busy = true
    try { await post(path, body ?? {}, 70); return true } catch (e) { problem = message(e); return false } finally { busy = false }
  }
  async function login() { asked = await send('/api/tailscale/login', { key: '' }) }
  async function useKey(e: SubmitEvent) { e.preventDefault(); if (await send('/api/tailscale/login', { key: key.trim() })) key = '' }
  function logout() { if (confirm(t.tailscale.logoutAsk)) { asked = false; void send('/api/tailscale/logout') } }

  /** Empty settings are left out, so that nothing looks changed. */
  function set(change: Tailscale) {
    const x: Tailscale = { ...$state.snapshot(d.tailscale), ...change }
    const next: Tailscale = { ...(x.control_url ? { control_url: x.control_url } : {}), ...(x.hostname ? { hostname: x.hostname } : {}), ...(x.manage ? { manage: true } : {}), ...(x.networks?.length ? { networks: x.networks } : {}) }
    if (Object.keys(next).length) d.tailscale = next
    else delete d.tailscale
  }
  const nets = $derived(d.tailscale?.networks ?? [])
  const badServer = $derived(!!d.tailscale?.control_url && !/^https?:\/\/[^/@?#\s]+\/?$/.test(d.tailscale.control_url))
  const badHost = $derived(!!d.tailscale?.hostname && !/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(d.tailscale.hostname))
</script>
<section class="card pad stack" aria-label="{t.tailscale.title}: {t.nav.settings}">
  <h2>{t.tailscale.title}</h2>
  {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
  {#if !running || !s}<p class="soft">{running ? t.tailscale.states.starting : t.tailscale.first}</p>
  {:else}
    <div class="spread"><span class="state" role="status"><span class="dot" class:up={s.state === 'up'} class:down={s.state === 'down'}></span>{t.tailscale.states[s.state]}</span>
      {#if s.state === 'up' || s.state === 'approval'}<button class="button danger" disabled={busy} onclick={logout}>{t.tailscale.logout}</button>{/if}</div>
    {#if s.health}<p class="note warn">{s.health}</p>{/if}
    {#if s.state === 'approval'}<p class="note">{t.tailscale.approval}</p>{/if}
    {#if s.state === 'up'}<dl><dt>{t.tailscale.name}</dt><dd>{s.name}</dd>{#if s.tailnet}<dt>{t.tailscale.tailnet}</dt><dd>{s.tailnet}</dd>{/if}<dt>{t.tailscale.address}</dt><dd>{s.address.join(', ')}</dd><dt>{t.tailscale.devices}</dt><dd>{s.devices}</dd></dl>{/if}
    {#if s.state === 'login'}
      <p class="soft">{t.tailscale.loginHint}</p>
      <div class="row">
        {#if link && asked}<a class="button primary" href={link} target="_blank" rel="noopener noreferrer">{t.tailscale.open}</a>
        {:else}<button class="button primary" disabled={busy || asked} onclick={login}>{asked ? t.tailscale.waiting : t.tailscale.login}</button>{/if}
      </div>
      <form class="key" onsubmit={useKey}><Field label={t.tailscale.key} hint={t.tailscale.keyHint}>{#snippet children(a)}<input {...a} type="password" autocomplete="off" bind:value={key} />{/snippet}</Field><button class="button" disabled={busy || !key.trim()}>{t.tailscale.useKey}</button></form>
    {/if}
  {/if}
  <Check toggle label={t.tailscale.manage} hint={t.tailscale.manageHint} checked={!!d.tailscale?.manage} onchange={(manage) => set({ manage })} />
  <fieldset><legend>{t.tailscale.networks}</legend><p class="soft small">{t.tailscale.networksHint}</p>
    {#each d.networks as n (n.name)}<Check label={n.name} hint={n.address} checked={nets.includes(n.name)} onchange={(on) => set({ networks: on ? [...nets, n.name] : nets.filter((x) => x !== n.name) })} />{/each}</fieldset>
  <Advanced open={badServer || badHost}>
    <Field label={t.tailscale.server} hint={t.tailscale.serverHint} error={badServer ? t.tailscale.badServer : ''}>{#snippet children(a)}<input {...a} value={d.tailscale?.control_url ?? ''} oninput={(e) => set({ control_url: e.currentTarget.value.trim() })} spellcheck="false" autocapitalize="none" inputmode="url" />{/snippet}</Field>
    <Field label={t.tailscale.hostname} hint={t.tailscale.hostnameHint} error={badHost ? t.system.badHost : ''}>{#snippet children(a)}<input {...a} value={d.tailscale?.hostname ?? ''} oninput={(e) => set({ hostname: e.currentTarget.value.trim() })} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
  </Advanced>
</section>
<style>
  .pad { padding: 18px; } legend { font-weight: 500; padding: 0; } fieldset p { margin-bottom: 6px; }
  .key { display: grid; grid-template-columns: minmax(0, 360px) auto; gap: 10px; align-items: start; justify-content: start; } .key .button { margin-top: 25px; }
  dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 18px; overflow-wrap: anywhere; } dt { color: var(--soft); }
</style>
