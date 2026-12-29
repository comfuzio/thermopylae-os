<script lang="ts">
  import { app, place } from './lib/app.svelte.ts'
  import { day, exact } from './lib/format.ts'
  import { theme, type Choice } from './lib/theme.svelte.ts'
  import { t } from './texts.ts'
  import Icon, { type IconName } from './ui/Icon.svelte'
  import Apply from './ui/Apply.svelte'
  import Login from './pages/Login.svelte'
  import Dashboard from './pages/Dashboard.svelte'
  import Ports from './pages/Ports.svelte'
  import Devices from './pages/Devices.svelte'
  import Map from './pages/Map.svelte'
  import History from './pages/History.svelte'
  import Latency from './pages/Latency.svelte'
  import Networks from './pages/Networks.svelte'
  import Internet from './pages/Internet.svelte'
  import Vpn from './pages/Vpn.svelte'
  import Routing from './pages/Routing.svelte'
  import Firewall from './pages/Firewall.svelte'
  import Forwards from './pages/Forwards.svelte'
  import Lists from './pages/Lists.svelte'
  import Countries from './pages/Countries.svelte'
  import Blocking from './pages/Blocking.svelte'
  import Packages from './pages/Packages.svelte'
  import Containers from './pages/Containers.svelte'
  import Cloud from './pages/Cloud.svelte'
  import Controllers from './pages/Controllers.svelte'
  import Files from './pages/Files.svelte'
  import GameCache from './pages/GameCache.svelte'
  import Assistant from './pages/Assistant.svelte'
  import System from './pages/System.svelte'
  import TunnelPage from './pages/TunnelPage.svelte'
  import Tools from './pages/Tools.svelte'
  import Alerts from './pages/Alerts.svelte'
  import AlertChannels from './pages/AlertChannels.svelte'
  import Updates from './pages/Updates.svelte'
  import Security from './pages/Security.svelte'
  import Terminal from './pages/Terminal.svelte'
  import { shell } from './lib/shell.svelte.ts'

  const main: [string, string, IconName][] = [['/', t.nav.dashboard, 'dashboard'], ['/ports', t.nav.ports, 'ports'], ['/devices', t.nav.devices, 'devices'], ['/map', t.nav.map, 'map'], ['/vpn', t.nav.vpn, 'vpn'], ['/terminal', t.nav.terminal, 'terminal'], ['/alerts', t.nav.alerts, 'alerts'], ['/security', t.nav.security, 'shield'], ['/dns', t.nav.blocking, 'dns'], ['/cache', t.nav.cache, 'cache'], ['/controllers', t.nav.controllers, 'controllers'], ['/files', t.nav.files, 'files'], ['/settings', t.nav.settings, 'settings'], ['/history', t.nav.history, 'history']]
  const settings = [
    ['/settings/networks', t.nav.networks, Networks], ['/settings/internet', t.nav.internet, Internet], ['/settings/routing', t.nav.routing, Routing],
    ['/settings/firewall', t.nav.firewall, Firewall], ['/settings/forwards', t.nav.forwards, Forwards], ['/settings/tunnel', t.nav.tunnel, TunnelPage], ['/settings/lists', t.nav.lists, Lists], ['/settings/countries', t.nav.countries, Countries], ['/settings/channels', t.nav.channels, AlertChannels], ['/settings/packages', t.nav.packages, Packages], ['/settings/containers', t.nav.containers, Containers], ['/settings/updates', t.nav.updates, Updates], ['/settings/cloud', t.nav.cloud, Cloud], ['/settings/assistant', t.nav.assistant, Assistant], ['/settings/tools', t.nav.tools, Tools], ['/settings/system', t.nav.system, System],
  ] as const
  const pages: Record<string, typeof Dashboard> = { '/ports': Ports, '/devices': Devices, '/map': Map, '/vpn': Vpn, '/alerts': Alerts, '/security': Security, '/dns': Blocking, '/cache': GameCache, '/controllers': Controllers, '/files': Files, '/history': History, '/latency': Latency, '/terminal': Terminal }
  /** A phone has room for the first four. The others open above the bar. */
  const extra = main.slice(4)
  let more = $state(false)
  const inExtra = $derived(extra.some(([p]) => here(p)))
  const inSettings = $derived(place.path.startsWith('/settings'))
  const setting = $derived(settings.find((s) => s[0] === place.path) ?? settings[0])
  const Page = $derived(inSettings ? setting[2] : (pages[place.path] ?? Dashboard))
  const here = (p: string) => (p === '/settings' ? inSettings : p === place.path || (p === '/' && !inSettings && (!pages[place.path] || place.path === '/latency')))
  /** On a phone, the current tab may be outside the screen. */
  const reveal = (path: string) => (a: HTMLElement) => { if (setting[0] === path) a.scrollIntoView({ block: 'nearest', inline: 'center' }) }
  const themes: Choice[] = ['auto', 'light', 'dark']
  let ending = $state(false), endProblem = $state('')
  async function end() {
    ending = true; endProblem = ''
    try { await app.emergency(false) } catch (e) { endProblem = e instanceof Error ? e.message : String(e) } finally { ending = false }
  }
  const mode = $derived(app.status?.mode), system = $derived(app.status?.system)

  // After an update, this page is older than the router.
  let version = ''
  $effect(() => {
    const now = app.status?.system?.version
    if (!now) return
    if (version && version !== now && !app.dirty) location.reload()
    version ||= now
  })

  // Whoever logs in next must not see it.
  $effect(() => { if (app.session === 'out') shell.close() })

  // Links inside the page do not load it again. Downloads are no pages.
  function follow(e: MouseEvent) {
    const a = (e.target as Element).closest('a')
    if (!a || e.defaultPrevented || e.button || e.ctrlKey || e.metaKey || e.shiftKey || a.target || a.hasAttribute('download') || a.origin !== location.origin || a.hash) return
    e.preventDefault()
    place.go(a.pathname)
  }
  function leave(e: BeforeUnloadEvent) { if (app.dirty) e.preventDefault() }
</script>
<svelte:window onclick={(e) => { if (!(e.target as Element).closest('.more')) more = false; follow(e) }} onkeydown={(e) => { if (e.key === 'Escape') more = false }} onbeforeunload={leave} />

{#snippet badge()}<span class="badge" aria-label={t.nav.unread(app.unread)}>{app.unread > 99 ? '99+' : app.unread}</span>{/snippet}
{#snippet item(path: string, name: string, icon: IconName)}
  <a href={path} aria-current={here(path) ? 'page' : undefined}><span class="icon"><Icon name={icon} size={22} />{#if path === '/alerts' && app.unread}{@render badge()}{/if}</span><span>{name}</span></a>
{/snippet}
{#if app.session === 'out'}
  <Login />
{:else if app.session === 'unknown'}
  <p class="empty" role="status">{app.live ? t.loading : t.banner.offline}</p>
{:else}
  <a class="skip" href="#content">{t.nav.skip}</a>
  <div class="shell">
    <nav class="rail" aria-label={t.nav.main}>
      <img src="/icon.svg" alt="" width="32" height="32" />
      {#each main.slice(0, 4) as [path, name, icon] (path)}{@render item(path, name, icon)}{/each}
      <button class="more" type="button" class:current={inExtra} aria-expanded={more} aria-controls="extra" onclick={() => (more = !more)}><span class="icon"><Icon name="more" size={22} />{#if app.unread}{@render badge()}{/if}</span><span>{t.nav.more}</span></button>
      <div id="extra" class="extra" class:open={more}>{#each extra as [path, name, icon] (path)}{@render item(path, name, icon)}{/each}</div>
    </nav>
    <div class="right">
      <header>
        <div class="row"><strong class="host">{app.base?.hostname ?? t.product}</strong>{#if system?.early}<span class="tag warn" title={t.banner.earlyHint}>{t.banner.early}</span>{/if}</div>
        <div class="row tools">
          <button class="button plain icon" title="{t.nav.theme}: {t.nav.themes[theme.choice]}" aria-label="{t.nav.theme}: {t.nav.themes[theme.choice]}" onclick={() => theme.set(themes[(themes.indexOf(theme.choice) + 1) % 3]!)}><Icon name="theme" /></button>
          <button class="button plain icon" title={t.nav.logout} aria-label={t.nav.logout} onclick={() => app.logout()}><Icon name="logout" /></button>
        </div>
      </header>
      {#if inSettings}
        <nav class="sub" aria-label={t.nav.settings}>{#each settings as [path, name] (path)}<a href={path} {@attach reveal(path)} aria-current={setting[0] === path ? 'page' : undefined}>{name}</a>{/each}</nav>
      {/if}
      <main id="content" tabindex="-1" class:padded={app.dirty}>
        {#if !app.live}<p class="note warn" role="status">{t.banner.offline}</p>{/if}
        {#if app.status?.emergency}
          <div class="note bad spread" role="alert"><span class="row"><Icon name="warning" /> {t.emergency.on(exact(app.status.emergency.since), app.status.emergency.keeps ?? '')}</span> <button class="button" disabled={ending} onclick={end}>{t.emergency.end}</button></div>
          {#if endProblem}<p class="note bad" role="alert">{endProblem}</p>{/if}
        {/if}
        {#if mode === 'recovery' || mode === 'rescue' || mode === 'factory'}<p class="note bad row" role="alert"><Icon name="warning" /> {t.banner[mode]}</p>{/if}
        {#if system?.support && system.support_end}
          <div class="note spread" class:warn={system.support === 'soon'} class:bad={system.support === 'ended'} role="status">{t.banner[system.support](day(system.support_end))} {#if place.path !== '/settings/updates'}<a class="button" href="/settings/updates">{t.banner.update}</a>{/if}</div>
        {/if}
        {#if app.status?.pending && app.change.phase === 'idle'}
          <div class="note warn spread" role="status">{t.banner.other(app.otherLeft)} <button class="button" onclick={() => app.undoOther()}>{t.apply.undo}</button></div>
        {/if}
        {#if app.stale && app.dirty}<div class="note warn spread" role="alert">{t.banner.stale} <button class="button" onclick={() => app.load()}>{t.banner.reload}</button></div>{/if}
        {#if app.draft}<Page />
        {:else if app.problem}<p class="empty">{app.problem}</p>
        {:else}<p class="empty" role="status">{t.loading}</p>{/if}
      </main>
    </div>
  </div>
  <Apply />
{/if}
<style>
  .skip { position: absolute; left: -999px; top: 0; z-index: 9; padding: 8px 14px; background: var(--card); }
  .skip:focus { left: 0; }
  .shell { display: flex; min-height: 100dvh; }
  .rail { position: sticky; top: 0; height: 100dvh; width: 76px; flex: none; display: flex; flex-direction: column; align-items: center; gap: 4px; padding: 12px 0; background: var(--card); border-right: 1px solid var(--line); overflow-y: auto; scrollbar-width: none; }
  .rail > * { flex-shrink: 0; }
  .rail img { margin-bottom: 12px; }
  /* A low window has room for all of them without scrolling, down to 600 pixels. */
  @media (max-height: 740px) and (min-width: 641px) { .rail { gap: 0; padding: 6px 0; } .rail img { margin-bottom: 4px; width: 26px; height: 26px; } .rail a[href] { padding: 5px 0 3px; gap: 0; } }
  .extra { display: contents; }
  .rail a, .more { display: grid; justify-items: center; gap: 2px; width: 64px; padding: 8px 0 6px; border-radius: 8px; color: var(--soft); text-decoration: none; font-size: 11px; }
  .more { display: none; border: 0; background: none; }
  .rail a:hover { background: var(--hover); }
  .rail a[aria-current], .more.current { color: var(--accent); background: var(--accent-soft); }
  .icon { position: relative; display: flex; }
  .badge { position: absolute; top: -6px; left: 14px; min-width: 18px; padding: 0 5px; border-radius: 9px; background: var(--bad-fill); color: #fff; font-size: 11px; font-weight: 600; line-height: 18px; text-align: center; }
  .right { flex: 1; min-width: 0; display: flex; flex-direction: column; }
  header { display: flex; align-items: center; justify-content: space-between; height: 50px; padding: 0 12px 0 24px; background: var(--card); border-bottom: 1px solid var(--line); }
  .tools { gap: 2px; }
  .sub { display: flex; gap: 4px; padding: 0 18px; background: var(--card); border-bottom: 1px solid var(--line); overflow-x: auto; }
  .sub a { padding: 10px 8px 8px; border-bottom: 2px solid transparent; color: var(--soft); text-decoration: none; white-space: nowrap; }
  .sub a:hover { color: var(--ink); }
  .sub a[aria-current] { color: var(--accent); border-color: var(--accent); font-weight: 500; }
  main { width: 100%; max-width: 1240px; padding: 24px; display: grid; gap: 16px; align-content: start; outline: none; }
  .padded { padding-bottom: 100px; }
  .note { margin: 0; }
  @media (max-width: 640px) {
    .shell { flex-direction: column-reverse; }
    .rail { position: fixed; inset: auto 0 0; top: auto; width: auto; height: auto; flex-direction: row; justify-content: space-around; gap: 0; padding: 4px 4px max(4px, env(safe-area-inset-bottom)); border: 0; border-top: 1px solid var(--line); z-index: 3; overflow: visible; }
    .rail > * { flex-shrink: 1; }
    .rail img { display: none; }
    .more { display: grid; }
    .rail a, .more { flex: 1; width: auto; min-width: 0; }
    .extra { display: none; }
    .extra.open { display: grid; grid-template-columns: repeat(4, 1fr); gap: 4px; position: absolute; inset: auto 0 100%; padding: 8px; background: var(--raised); border-top: 1px solid var(--line); box-shadow: 0 -8px 20px rgb(20 30 45 / 0.12); }
    main { padding: 16px 12px 90px; }
    .padded { padding-bottom: 170px; }
    header { padding-left: 14px; }
    .sub { padding: 0 8px; }
  }
</style>
