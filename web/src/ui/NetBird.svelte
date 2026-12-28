<script lang="ts">
  // Everything about NetBird: the login, which works at once, the settings,
  // which are part of the configuration, and what its server can still do.
  import { message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { TAILNET, badNetBirdRange, formatIP, parsePrefix } from '../lib/ip.ts'
  import { conflictsOf, freeRange, uses } from '../lib/ranges.ts'
  import type { NetBird } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Advanced from './Advanced.svelte'
  import Check from './Check.svelte'
  import Field from './Field.svelte'
  const d = $derived(app.draft!)
  const s = $derived(app.status?.netbird)
  const running = $derived(!!app.base?.packages.some((p) => p.name === 'netbird'))
  let key = $state(''), busy = $state(false), problem = $state(''), asked = $state(false)
  const link = $derived(/^https?:\/\//.test(s?.login_url ?? '') ? s!.login_url! : '')

  async function send(path: string, body?: unknown) {
    problem = ''; busy = true
    try { await post(path, body ?? {}, 130); return true } catch (e) { problem = message(e); return false } finally { busy = false }
  }
  async function login() { asked = await send('/api/netbird/login', { key: '' }) }
  async function useKey(e: SubmitEvent) { e.preventDefault(); if (await send('/api/netbird/login', { key: key.trim() })) key = '' }
  function logout() { if (confirm(t.netbird.logoutAsk)) { asked = false; void send('/api/netbird/logout') } }

  /** Empty settings are left out, so that nothing looks changed. */
  function set(change: NetBird) {
    const x: NetBird = { ...$state.snapshot(d.netbird), ...change }
    const next: NetBird = { ...(x.management_url ? { management_url: x.management_url } : {}), ...(x.hostname ? { hostname: x.hostname } : {}), ...(x.manage ? { manage: true } : {}), ...(x.networks?.length ? { networks: x.networks } : {}), ...(x.range ? { range: x.range } : {}) }
    if (Object.keys(next).length) d.netbird = next
    else delete d.netbird
  }
  const nets = $derived(d.netbird?.networks ?? [])
  const badUrl = $derived(!!d.netbird?.management_url && !/^https?:\/\/[^/@?#\s]+\/?$/.test(d.netbird.management_url))
  const badRange = $derived(!!d.netbird?.range && badNetBirdRange(d.netbird.range))
  /** What else uses NetBird's addresses, and a range that nothing uses. */
  const clash = $derived(badRange ? [] : conflictsOf(d, 'netbird'))
  const free = $derived(clash.length ? freeRange(uses(d), 'netbird', 16) : '')
  /** With no range entered: the one the router's own address is in, as NetBird gives a network a /16. */
  const now = $derived.by(() => {
    const p = d.netbird?.range || !s?.address ? null : parsePrefix(`${s.address.split('/')[0]}/16`)
    return p && clash.length ? `${formatIP(p.first)}/16` : ''
  })
  const badHost = $derived(!!d.netbird?.hostname && !/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(d.netbird.hostname))
</script>
<section class="card pad stack" aria-label="{t.netbird.title}: {t.nav.settings}">
  <h2>{t.netbird.title}</h2>
  {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
  {#if clash.length}<div class="note bad" role="alert"><p>{t.netbird.clash}</p><ul>{#each clash as c (c)}<li>{c}</li>{/each}</ul>
    {#if now}<p>{t.netbird.now(s!.address!, now)}</p><button class="button" onclick={() => set({ range: now })}>{t.netbird.useFree(now)}</button>
    {:else if free}<p>{t.netbird.free(free)}</p><button class="button" onclick={() => set({ range: free })}>{t.netbird.useFree(free)}</button>{/if}</div>{/if}
  {#if !running || !s}<p class="soft">{running ? t.netbird.states.starting : t.netbird.first}</p>
  {:else}
    <div class="spread"><span class="state" role="status"><span class="dot" class:up={s.state === 'up'} class:down={s.state === 'stopped'}></span>{t.netbird.states[s.state]}</span>
      {#if s.state === 'up' || s.state === 'connecting'}<button class="button danger" disabled={busy} onclick={logout}>{t.netbird.logout}</button>{/if}</div>
    {#if s.state === 'stopped'}<p class="note bad" role="alert">{t.netbird.stopped(s.problem ?? '')}</p>
    {:else if s.problem}<p class="note warn">{s.problem}</p>{/if}
    {#if s.state === 'up'}<dl><dt>{t.netbird.name}</dt><dd>{s.name}</dd><dt>{t.netbird.address}</dt><dd>{s.address}</dd><dt>{t.netbird.devices}</dt><dd>{s.devices}</dd></dl>{/if}
    {#if s.state === 'login'}
      <p class="soft">{t.netbird.loginHint}</p>
      <div class="row">
        {#if link && asked}<a class="button primary" href={link} target="_blank" rel="noopener noreferrer">{t.netbird.open}</a>
        {:else}<button class="button primary" disabled={busy || asked} onclick={login}>{asked ? t.netbird.waiting : t.netbird.login}</button>{/if}
      </div>
      <form class="key" onsubmit={useKey}><Field label={t.netbird.key} hint={t.netbird.keyHint}>{#snippet children(a)}<input {...a} type="password" autocomplete="off" bind:value={key} />{/snippet}</Field><button class="button" disabled={busy || !key.trim()}>{t.netbird.useKey}</button></form>
    {/if}
  {/if}
  <p class="note">{t.netbird.policies}</p>
  <Check toggle label={t.netbird.manage} hint={t.netbird.manageHint} checked={!!d.netbird?.manage} onchange={(manage) => set({ manage })} />
  <fieldset><legend>{t.netbird.networks}</legend><p class="soft small">{t.netbird.networksHint}</p>
    {#each d.networks as n (n.name)}<Check label={n.name} hint={n.address} checked={nets.includes(n.name)} onchange={(on) => set({ networks: on ? [...nets, n.name] : nets.filter((x) => x !== n.name) })} />{/each}</fieldset>
  <div class="server" role="group" aria-label={t.netbird.server}>
    <h3>{t.netbird.server}</h3>
    <ul>{#each t.netbird.serverList as line (line)}<li>{line}</li>{/each}</ul>
    <p class="soft small">{t.netbird.cannot}</p>
  </div>
  <Advanced open={badUrl || badHost || badRange || clash.length > 0}>
    <Field label={t.netbird.range} hint={t.netbird.rangeHint} error={badRange ? t.netbird.badRange : ''}>{#snippet children(a)}<input {...a} value={d.netbird?.range ?? ''} oninput={(e) => set({ range: e.currentTarget.value.trim() })} placeholder={TAILNET} spellcheck="false" />{/snippet}</Field>
    <Field label={t.netbird.url} hint={t.netbird.urlHint} error={badUrl ? t.netbird.badUrl : ''}>{#snippet children(a)}<input {...a} value={d.netbird?.management_url ?? ''} oninput={(e) => set({ management_url: e.currentTarget.value.trim() })} spellcheck="false" autocapitalize="none" inputmode="url" />{/snippet}</Field>
    <Field label={t.netbird.hostname} hint={t.netbird.hostnameHint} error={badHost ? t.system.badHost : ''}>{#snippet children(a)}<input {...a} value={d.netbird?.hostname ?? ''} oninput={(e) => set({ hostname: e.currentTarget.value.trim() })} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
  </Advanced>
</section>
<style>
  .pad { padding: 18px; } legend { font-weight: 500; padding: 0; } fieldset p { margin-bottom: 6px; }
  .key { display: grid; grid-template-columns: minmax(0, 360px) auto; gap: 10px; align-items: start; justify-content: start; } .key .button { margin-top: 25px; }
  dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 18px; overflow-wrap: anywhere; } dt { color: var(--soft); }
  h3 { font-size: 1em; font-weight: 500; margin: 0 0 6px; } ul { margin: 0 0 6px; padding-left: 1.2em; } li { margin-bottom: 4px; }
</style>
