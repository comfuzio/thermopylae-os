<script lang="ts">
  // Dynamic DNS: names on the internet that follow the router's address.
  // SPDX-License-Identifier: AGPL-3.0-or-later
  import { message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { check, free, nameOfService, own, services, type Problem } from '../lib/dyndns.ts'
  import { clone, isService, nameOf } from '../lib/edit.ts'
  import { exact } from '../lib/format.ts'
  import { Poll } from '../lib/poll.svelte.ts'
  import type { DynDNS, DynDNSState } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Add from './Add.svelte'
  import Advanced from './Advanced.svelte'
  import Check from './Check.svelte'
  import Editor from './Editor.svelte'
  import Field from './Field.svelte'
  const T = t.dyndns
  const d = $derived(app.draft!)
  const names = $derived(d.dyndns ?? [])
  const wans = $derived(d.wans.filter((w) => !isService(w)).map(nameOf))
  const poll = new Poll<DynDNSState[]>(() => '/api/dyndns')
  const used = $derived(!!app.base?.dyndns?.length)
  $effect(() => { void app.status?.gen; return used ? poll.watch(5) : undefined })
  /** What the router says, unless the name was changed and not applied yet. */
  const live = (n: DynDNS) => (JSON.stringify(app.base?.dyndns?.find((x) => x.host === n.host)) === JSON.stringify(n) ? poll.value?.find((s) => s.host === n.host) : undefined)
  let f = $state<{ was: string; provider: string; host: string; user: string; password: string; url: string; wan: string; ipv6: boolean; kept?: DynDNS | undefined } | null>(null)
  let errors = $state<Partial<Record<'host' | 'user' | 'password' | 'url', Problem>>>({})
  let problem = $state(''), busy = $state('')
  const s = $derived(f ? services[f.provider] : undefined)
  // A stored secret stays only with the service, user and address that it was entered for.
  const keeps = $derived(!!f?.kept && f.kept.provider === f.provider && (f.kept.user ?? '') === (s && !s.login ? '' : f.user.trim()) && (!f.url.trim() || f.provider !== 'custom'))
  function open(n?: DynDNS) {
    errors = {}
    f = { was: n?.host ?? '', provider: n?.provider ?? 'desec', host: n?.host ?? '', user: n?.user ?? '', password: '', url: '', wan: n?.wan ?? '', ipv6: !!n?.ipv6, kept: n && clone(n) }
  }
  function save(): boolean {
    const x = f!, custom = x.provider === 'custom', user = custom || s?.login ? x.user.trim() : ''
    const password = x.password.trim() || (keeps ? x.kept!.password : undefined), url = custom ? x.url.trim() || (keeps ? x.kept!.url : undefined) : undefined
    // The router's IPv6 address goes where the address has a place for it.
    const ipv6 = custom ? (x.url.trim() ? x.url.includes('{ip6}') : !!x.kept?.ipv6) : x.ipv6 && !!s?.v6
    const n: DynDNS = { host: x.host.trim().toLowerCase().replace(/\.$/, ''), provider: x.provider, ...(user ? { user } : {}), ...(password ? { password } : {}), ...(url ? { url } : {}), ...(x.wan ? { wan: x.wan } : {}), ...(ipv6 ? { ipv6 } : {}) }
    errors = check(n, names.map((y) => y.host).filter((h) => h !== x.was))
    if (Object.keys(errors).length) return false
    d.dyndns = x.was ? names.map((y) => (y.host === x.was ? n : y)) : [...names, n]
    return true
  }
  function remove() {
    const left = names.filter((n) => n.host !== f!.was)
    if (left.length) d.dyndns = left
    else delete d.dyndns
  }
  async function again(host: string) {
    busy = host; problem = ''
    try { await post('/api/dyndns/update', { host }) } catch (e) { problem = message(e) }
    await poll.load(); busy = ''
  }
  const said = (e?: Problem) => (e ? T.problems[e] : '')
</script>
<h2>{T.title}</h2>
<p class="soft small hint">{T.intro}</p>
{#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
<div class="card">
  {#if names.length}<table class="table" aria-label={T.title}>
    <thead><tr><th>{T.host}</th><th>{T.service}</th><th>{T.state}</th><th></th></tr></thead>
    <tbody>{#each names as n (n.host)}{@const st = live(n)}
      <tr class="open" onclick={() => open(n)}>
        <td><button class="link">{n.host}</button>{#if n.wan}<br /><span class="small soft">{T.only(n.wan)}</span>{/if}</td>
        <td data-label={T.service}>{nameOfService(n.provider, T.custom)}</td>
        <td data-label={T.state}>
          {#if !st}<span class="soft small">{T.applyFirst}</span>
          {:else}<span class="state"><span class="dot" class:up={st.state === 'ok'} class:down={st.state === 'refused' || st.state === 'shared'}></span>{T.states[st.state]}</span>
            {#if st.ipv4 || st.ipv6}<br /><span class="small numbers">{[st.ipv4, st.ipv6].filter(Boolean).join(', ')}</span>{/if}
            {#if st.updated}<br /><span class="small soft">{T.updated(exact(st.updated))}</span>{/if}
            {#if st.error}<br /><span class="small warn">{st.error}</span>{/if}
            {#if st.state === 'shared'}<br /><span class="small">{T.shared} <a href="/settings/tunnel">{T.tunnelLink}</a>.</span>{/if}
            {#if st.outside}<br /><span class="small soft">{T.outside}</span>{/if}{/if}
        </td>
        <td class="end">{#if st && st.state !== 'offline' && st.state !== 'shared'}<button class="button" disabled={busy === n.host} onclick={(e) => { e.stopPropagation(); void again(n.host) }} aria-label={`${T.again}: ${n.host}`}>{T.again}</button>{/if}</td>
      </tr>{/each}</tbody>
  </table>{:else}<p class="empty">{T.empty}</p>{/if}
</div>
<div class="add"><Add label={T.add} onclick={() => open()} /></div>
{#if f}
  <Editor title={f.was || T.add} onclose={() => (f = null)} onsave={save} onremove={f.was ? remove : undefined}>
    <Field label={T.service} hint={T.serviceHint}>{#snippet children(a)}<select {...a} bind:value={f!.provider} onchange={() => (errors = {})}>
      <optgroup label={T.free}>{#each free as k (k)}<option value={k}>{services[k]!.name}</option>{/each}</optgroup>
      <optgroup label={T.own}>{#each own as k (k)}<option value={k}>{services[k]!.name}</option>{/each}</optgroup>
      <option value="custom">{T.custom}</option></select>{/snippet}</Field>
    {#if s}<p class="small"><a href={s.url} target="_blank" rel="noreferrer">{T.visit(s.name)}</a>{#if T.steps[f.provider]}<br /><span class="soft">{T.steps[f.provider]}</span>{/if}</p>{/if}
    <Field label={T.host} hint={T.hostHint} error={said(errors.host)}>{#snippet children(a)}<input {...a} bind:value={f!.host} placeholder={f!.provider === 'duckdns' ? 'home.duckdns.org' : f!.provider === 'desec' ? 'home.dedyn.io' : 'home.example.eu'} spellcheck="false" autocapitalize="none" autocomplete="off" />{/snippet}</Field>
    {#if !s}<Field label={T.url} hint={f.kept?.url ? `${T.keep} ${T.urlHint}` : T.urlHint} error={said(errors.url)}>{#snippet children(a)}<input {...a} bind:value={f!.url} placeholder={'https://example.com/update?key=…&ip={ip}'} spellcheck="false" autocapitalize="none" autocomplete="off" />{/snippet}</Field>{/if}
    {#if !s || s.login}<Field label={T.logins[s?.login ?? 'user']!} hint={s ? '' : T.optional} error={said(errors.user)}>{#snippet children(a)}<input {...a} bind:value={f!.user} spellcheck="false" autocapitalize="none" autocomplete="off" />{/snippet}</Field>{/if}
    <Field label={T.secrets[s?.secret ?? 'password']!} hint={keeps && f.kept?.password ? T.keep : s ? '' : T.optional} error={said(errors.password)}>{#snippet children(a)}<input {...a} type="password" bind:value={f!.password} autocomplete="new-password" />{/snippet}</Field>
    {#if s?.v6}<Check label={T.ipv6} hint={T.ipv6Hint} bind:checked={f.ipv6} />{/if}
    {#if wans.length > 1}<Advanced open={!!f.wan}><Field label={T.wan} hint={T.wanHint}>{#snippet children(a)}<select {...a} bind:value={f!.wan}><option value="">{T.inUse}</option>{#each wans as w (w)}<option>{w}</option>{/each}</select>{/snippet}</Field></Advanced>{/if}
    <p class="small soft">{T.seen}</p>
  </Editor>
{/if}
<style>.hint { margin-bottom: 10px; } .add { margin-top: 10px; } .end { text-align: right; width: 1%; white-space: nowrap; }</style>
