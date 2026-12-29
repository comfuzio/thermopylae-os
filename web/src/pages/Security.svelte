<script lang="ts">
  // Suricata: what it noticed, its rules, and whether it only tells or also stops.
  import { message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { change, kinds, watch } from '../lib/suricata.ts'
  import type { Suricata, Watch } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Check from '../ui/Check.svelte'
  import Emergency from '../ui/Emergency.svelte'
  import Page from '../ui/Page.svelte'
  const d = $derived(app.draft!)
  const s = $derived(app.status?.suricata)
  const planned = $derived(d.packages.some((p) => p.name === 'suricata'))
  const running = $derived(!!app.base?.packages.some((p) => p.name === 'suricata'))
  const mode = $derived(d.suricata?.mode ?? 'ids')
  const ignore = $derived(d.suricata?.ignore ?? [])
  let filter = $state<'all' | 'high' | 'stopped'>('all')
  let asked = $state(false), problem = $state('')
  const shown = $derived((s?.alerts ?? []).filter((a) => filter === 'all' || (filter === 'high' ? a.severity === 1 : a.blocked)))
  const names = $derived(new Map((s?.alerts ?? []).map((a) => [a.sid, a.rule])))

  function set(by: Suricata) {
    const next = change($state.snapshot(d.suricata), by)
    if (next) d.suricata = next
    else delete d.suricata
  }
  const devices = $derived(d.suricata?.except?.devices ?? []), alone = $derived(d.suricata?.except?.networks ?? [])
  const except = (by: Suricata['except']) => set({ except: { devices, networks: alone, ...by } })
  const known = $derived([...new Map(app.clients.filter((c) => c.mac).map((c) => [c.mac, c])).values()])
  const device = (mac: string) => { const c = known.find((x) => x.mac === mac); return c?.hostname || c?.ip || mac }
  const more = $derived(known.filter((c) => !devices.includes(c.mac)).sort((a, b) => device(a.mac).localeCompare(device(b.mac))))
  let adding = $state('')
  async function rules() {
    problem = ''
    try { await post('/api/suricata/rules'); asked = true } catch (e) { problem = message(e) }
  }
  const when = (x: string) => new Date(x).toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
  const date = (x: string) => new Date(x).toLocaleDateString([], { day: 'numeric', month: 'long', year: 'numeric' })
</script>
<Page title={t.security.title} intro={t.security.intro}>
  <div class="row"><Emergency /></div>
  {#if !planned}
    <section class="card pad stack"><p>{t.security.none}</p><div class="row"><a class="button primary" href="/settings/packages">{t.security.install}</a></div></section>
  {:else}
    <section class="card pad stack" aria-label="Suricata">
      {#if !running || !s}<p class="soft">{running ? t.security.states.starting : t.security.first}</p>
      {:else}
        <span class="state" role="status"><span class="dot" class:up={s.state === 'on'}></span>{t.security.states[s.state]}</span>
        {#if s.problem}<p class="note warn">{s.problem}</p>{/if}
        {#if s.update && s.rules}<p class="note warn">{t.security.keeps(s.update)}</p>{/if}
        <dl>
          <dt>{t.security.mode}</dt><dd>{t.security.modes[s.mode][0]}</dd>
          <dt>{t.security.rules}</dt><dd>{s.rules ? t.security.ruleSet(s.rules.rules, date(s.rules.date)) : t.security.noRules}</dd>
          <dt>{t.security.packets}</dt><dd>{s.packets.toLocaleString()}</dd>
          <dt>{t.security.missed}</dt><dd>{s.missed.toLocaleString()}</dd>
          {#if s.mode === 'ips'}<dt>{t.security.blocked}</dt><dd>{s.blocked.toLocaleString()}</dd>{/if}
        </dl>
        <div class="spread">
          <span class="soft small">{s.checked && !s.checked.startsWith('0001') ? t.security.checked(when(s.checked)) : ''}</span>
          <button class="button" onclick={rules} disabled={asked}>{t.security.update}</button>
        </div>
        {#if asked}<p class="note" role="status">{t.security.asked}</p>{/if}
        {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
      {/if}
    </section>

    <section class="card pad stack" aria-label={t.security.what}>
      <fieldset><legend>{t.security.what}</legend>
        {#each ['ids', 'ips'] as const as m (m)}<Check type="radio" label={t.security.modes[m][0]} hint={t.security.modes[m][1]} value={m} group={mode} onpick={() => set({ mode: m })} />{/each}</fieldset>
    </section>

    <section class="card pad stack" aria-label={t.security.kindsTitle}>
      <h2>{t.security.kindsTitle}</h2>
      <p class="soft small">{t.security.kindsAbout} {t.security.kindsMalware}</p>
      {#each kinds as k (k)}
        <label class="spread kind"><span><strong>{t.security.kinds[k][0]}</strong><span id="kind-{k}" class="soft small more">{t.security.kinds[k][1]}</span></span>
          <select value={watch(d.suricata, k)} aria-label={t.security.kinds[k][0]} aria-describedby="kind-{k}" onchange={(e) => set({ kinds: { ...d.suricata?.kinds, [k]: e.currentTarget.value as Watch } })}>
            {#each ['off', 'tell', 'stop'] as const as w (w)}<option value={w} disabled={w === 'stop' && mode !== 'ips'}>{t.security.watch[w]}</option>{/each}</select></label>
      {/each}
      {#if mode !== 'ips'}<p class="soft small">{t.security.needsIps}</p>{/if}
      <p class="soft small">{t.security.ads} <a href="/dns">{t.security.adsLink}</a>.</p>
    </section>

    <section class="card pad stack" aria-label={t.security.except}>
      <h2>{t.security.except}</h2>
      <p class="soft small">{t.security.exceptAbout}</p>
      <h3>{t.security.exceptDevices}</h3>
      {#if devices.length}<ul class="plain">{#each devices as m (m)}<li class="spread"><span>{device(m)} {#if device(m) !== m}<span class="mono small soft">{m}</span>{/if}</span>
        <button class="button" aria-label={t.security.exceptRemove(device(m))} onclick={() => except({ devices: devices.filter((x) => x !== m) })}>{t.security.remove}</button></li>{/each}</ul>{/if}
      {#if more.length}<label class="row"><span>{t.security.exceptDevice}</span>
        <select bind:value={adding} aria-label={t.security.exceptDevice} onchange={() => { if (adding) except({ devices: [...devices, adding] }); adding = '' }}><option value="">{t.security.choose}</option>{#each more as c (c.mac)}<option value={c.mac}>{device(c.mac)} ({c.ip})</option>{/each}</select></label>{/if}
      <p class="soft small">{t.security.exceptMac}</p>
      <h3>{t.security.exceptNetworks}</h3>
      <div role="group" aria-label={t.security.exceptNetworks}>{#each d.networks as n (n.name)}<Check label={n.name} checked={alone.includes(n.name)} onchange={(on) => except({ networks: on ? [...alone, n.name] : alone.filter((x) => x !== n.name) })} />{/each}</div>
      <p class="soft small">{t.security.exceptNetworksHint}</p>
    </section>

    {#if running && s}
      <section class="card pad stack" aria-label={t.security.alerts}>
        <div class="spread"><h2>{t.security.alerts}</h2>
          <div class="row" role="group" aria-label={t.security.alerts}>{#each (['all', 'high', 'stopped'] as const) as f (f)}<button class="button" class:primary={filter === f} aria-pressed={filter === f} onclick={() => (filter = f)}>{t.security[f]}</button>{/each}</div></div>
        {#if !shown.length}<p class="soft">{t.security.nothing}</p>
        {:else}
          <ul class="plain">{#each shown as a (a.id)}
            <li class="alert">
              <div class="spread"><span class="row"><span class="tag" class:bad={a.severity === 1} class:warn={a.severity === 2}>{t.security.severity[Math.min(a.severity, 3)]}</span>{#if a.blocked}<span class="tag bad">{t.security.stoppedTag}</span>{/if}<span class="soft small">{when(a.time)} · {t.security.times(a.count)}</span></span>
                {#if !ignore.includes(a.sid)}<button class="button plain" title={t.security.offHint} aria-label={t.security.offFor(a.sid)} onclick={() => set({ ignore: [...ignore, a.sid] })}>{t.security.off}</button>{/if}</div>
              <strong class="rule">{a.rule}</strong>
              <span class="mono small">{a.proto} {a.from} → {a.to}</span>
              <span class="soft small">{a.category} · {a.sid}</span>
            </li>{/each}</ul>
        {/if}
      </section>
    {/if}

    {#if ignore.length}
      <section class="card pad stack" aria-label={t.security.ignored}>
        <h2>{t.security.ignored}</h2>
        <ul class="plain">{#each ignore as sid (sid)}<li class="spread"><span><span class="mono">{sid}</span> <span class="soft small">{names.get(sid) ?? ''}</span></span>
          <button class="button" aria-label={t.security.onFor(sid)} onclick={() => set({ ignore: ignore.filter((x) => x !== sid) })}>{t.security.on}</button></li>{/each}</ul>
      </section>
    {/if}
  {/if}
</Page>
<style>
  .pad { padding: 18px; } legend { font-weight: 500; padding: 0; margin-bottom: 4px; } h2 { margin: 0; font-size: 16px; } h3 { margin: 4px 0 0; font-size: 14px; }
  .kind { display: flex; flex-wrap: nowrap; gap: 16px; } .kind .more { display: block; } .kind select { width: auto; flex: none; min-width: 110px; }
  dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 18px; } dt { color: var(--soft); }
  .plain { list-style: none; margin: 0; padding: 0; display: grid; gap: 10px; }
  .alert { display: grid; gap: 4px; padding-top: 10px; border-top: 1px solid var(--line); }
  .alert:first-child { border-top: 0; padding-top: 0; }
  .rule, .mono { overflow-wrap: anywhere; } .tag.bad { background: var(--bad-soft); color: var(--bad); }
</style>
