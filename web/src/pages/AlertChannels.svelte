<script lang="ts">
  import { message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { label } from '../lib/edit.ts'
  import { mine, turnOff, turnOn, unsupported } from '../lib/push.ts'
  import { alertKinds, channelTypes, type AlertChannel, type AlertKind, type ChannelType } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Add from '../ui/Add.svelte'
  import Check from '../ui/Check.svelte'
  import Editor from '../ui/Editor.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'

  const d = $derived(app.draft!)
  const channels = $derived(d.alerts?.channels ?? [])
  interface Form {
    was: string; type: ChannelType; name: string; events: AlertKind[]; details: boolean
    // Secrets: what was typed, and what the channel had (usually "hidden").
    url: string; keptUrl: string; token: string; keptToken: string; password: string; keptPassword: string
    // Where the kept password belongs: it is never sent to another server, port, security or user.
    keptFor: string
    chat: string; server: string; port: string; security: 'starttls' | 'tls'; user: string; from: string; to: string
  }
  let f = $state<Form | null>(null)
  let errors = $state<Record<string, string>>({})
  // The answer to the last "send test" or notification switch, per channel.
  let tests = $state<Record<string, { busy?: boolean; ok?: boolean; text: string }>>({})
  // The push channels this browser signed up for.
  let here = $state<string[]>([])
  $effect(() => { if (channels.some((c) => c.type === 'push')) mine().then((l) => (here = l), () => {}) })

  /** A test uses the running configuration, so it is offered only for a channel that runs unchanged. */
  const applied = (c: AlertChannel) => JSON.stringify(app.base?.alerts?.channels?.find((x) => x.name === c.name)) === JSON.stringify(c)
  const status = (name: string) => app.alerts.channels.find((c) => c.name === name)

  function open(c: AlertChannel | null) {
    errors = {}
    f = {
      was: c?.name ?? '', type: c?.type ?? 'discord', name: c?.name ?? '', events: [...(c?.events ?? ['wan.down', 'wan.up', 'vpn.down', 'port.unstable', 'wireguard.flood', 'wireguard.place', 'graphics.heat', 'config.failed', 'change.undone'])], details: !!c?.details,
      url: '', keptUrl: c?.url ?? '', token: '', keptToken: c?.token ?? '', password: '', keptPassword: c?.password ?? '',
      chat: c?.chat ?? '', server: c?.server ?? '', port: c?.port ? String(c.port) : '', security: c?.security ?? 'starttls', user: c?.user ?? '', from: c?.from ?? '', to: (c?.to ?? []).join('\n'),
      keptFor: '',
    }
    f.keptFor = mailTarget(f)
  }
  /** Where a mail password goes, as the router compares it. */
  const mailTarget = (x: Form) => [x.server.trim().toLowerCase(), Number(x.port || 0) || (x.security === 'tls' ? 465 : 587), x.security, x.user.trim()].join(' ')
  /** The kept password stays behind when the mail server, port, security or user changes. */
  const moved = $derived(!!f && f.type === 'email' && !!f.keptPassword && mailTarget(f) !== f.keptFor)
  const mailRe = /^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]+$/
  /** An address, alone or as "Name <address>". */
  const isMail = (s: string) => mailRe.test(s.match(/<([^>]*)>\s*$/)?.[1] ?? s)
  function save(): boolean {
    const x = f!, e: Record<string, string> = {}
    if (!label.test(x.name)) e.name = t.errors.name
    else if (x.name !== x.was && channels.some((c) => c.name === x.name)) e.name = t.errors.taken
    if (!x.events.length) e.events = t.channels.eventsNeeded
    const next: AlertChannel = { name: x.name, type: x.type, events: alertKinds.filter((k) => x.events.includes(k)), ...(x.details ? { details: true } : {}) }
    if (x.type === 'discord') {
      const url = x.url.trim() || x.keptUrl
      if (!url) e.url = t.channels.urlNeeded
      else if (url !== 'hidden' && !url.startsWith('https://')) e.url = t.channels.urlBad
      next.url = url
    } else if (x.type === 'telegram') {
      const token = x.token.trim() || x.keptToken
      if (token !== 'hidden' && !/^\d{1,20}:[\w-]{20,100}$/.test(token)) e.token = t.channels.tokenBad
      if (!/^(-?\d{1,20}|@[A-Za-z]\w{3,31})$/.test(x.chat.trim())) e.chat = t.channels.chatBad
      Object.assign(next, { token, chat: x.chat.trim() })
    } else if (x.type === 'email') {
      const server = x.server.trim(), user = x.user.trim(), password = x.password || (moved ? '' : x.keptPassword), port = Number(x.port || 0), to = x.to.split(/[\n,]/).map((s) => s.trim()).filter(Boolean)
      if (!server || /[\s:/@]/.test(server)) e.server = t.channels.serverBad
      if (!Number.isInteger(port) || port < 0 || port > 65535) e.port = t.channels.portBad
      if (user && !password && moved) e.password = t.channels.passwordMoved
      else if (!user !== !password) e.user = t.channels.login
      if (!isMail(x.from.trim())) e.from = t.channels.addressBad(x.from.trim())
      const wrong = to.find((a) => !isMail(a))
      if (wrong !== undefined) e.to = t.channels.addressBad(wrong)
      else if (!to.length || to.length > 10) e.to = t.channels.toNeeded
      Object.assign(next, { server, ...(port ? { port } : {}), ...(x.security === 'tls' ? { security: 'tls' } : {}), ...(user ? { user, password } : {}), from: x.from.trim(), to })
    }
    errors = e
    if (Object.keys(e).length) return false
    d.alerts ??= {}
    d.alerts.channels ??= []
    const i = d.alerts.channels.findIndex((c) => c.name === x.was)
    if (x.was && i >= 0) d.alerts.channels[i] = next
    else d.alerts.channels.push(next)
    return true
  }
  function remove() {
    d.alerts!.channels = d.alerts!.channels!.filter((c) => c.name !== f!.was)
    if (!d.alerts!.channels.length) delete d.alerts
  }
  async function act(name: string, busy: string, work: () => Promise<string>) {
    tests[name] = { busy: true, text: busy }
    try {
      tests[name] = { ok: true, text: await work() }
    } catch (e) {
      tests[name] = { ok: false, text: message(e) }
    }
    void app.refreshAlerts()
  }
  const test = (name: string) => act(name, t.channels.testing, async () => { await post('/api/alerts/test', { channel: name }, 40); return t.channels.sent(name) })
  const notify = (name: string, on: boolean) => act(name, '', async () => {
    if (on) await turnOn(name)
    else await turnOff(name)
    here = on ? [...here, name] : here.filter((x) => x !== name)
    return on ? t.channels.push.done : t.channels.push.stopped
  })
  const secretHint = (kept: string, keep: string, hint: string) => (kept ? `${keep} ${hint}` : hint)
</script>
<Page title={t.channels.title} intro={t.channels.intro}>
  {#snippet action()}<Add label={t.channels.add} onclick={() => open(null)} />{/snippet}
  <div class="card">{#if channels.length}<table class="table">
    <thead><tr><th>{t.channels.name}</th><th>{t.channels.service}</th><th>{t.channels.sends}</th><th>{t.channels.state}</th><th></th></tr></thead>
    <tbody>{#each channels as c (c.name)}{@const st = status(c.name)}{@const ready = applied(c)}
      <tr class="open" onclick={() => open(c)}>
        <td><button class="link">{c.name}</button></td>
        <td data-label={t.channels.service}>{t.channels.types[c.type]}</td>
        <td data-label={t.channels.sends}>{t.channels.kinds(c.events.length, alertKinds.length)}{#if c.details}, <span class="soft">{t.fields.details}</span>{/if}</td>
        <td data-label={t.channels.state}>{#if ready && st}<span class="state"><span class="dot" class:up={st.state === 'ok'} class:down={st.state === 'refused'}></span>{t.alerts.state[st.state]}</span>{#if st.browsers !== undefined}<span class="soft small">, {t.channels.push.browsers(st.browsers)}</span>{/if}{:else}<span class="soft small">{t.channels.applyFirst}</span>{/if}</td>
        <td class="end">
          {#if ready && c.type === 'push'}
            {@const on = here.includes(c.name)}
            <button class="button" disabled={tests[c.name]?.busy} onclick={(e) => { e.stopPropagation(); void notify(c.name, !on) }}>{on ? t.channels.push.off : t.channels.push.on}</button>
          {/if}
          {#if ready}<button class="button" disabled={tests[c.name]?.busy} onclick={(e) => { e.stopPropagation(); void test(c.name) }}>{t.channels.test}</button>{/if}
        </td>
      </tr>
      {#if tests[c.name] && !tests[c.name]!.busy}<tr class="answer"><td colspan="5"><p class="note" class:bad={!tests[c.name]!.ok} role="status">{tests[c.name]!.text}</p></td></tr>{/if}
    {/each}</tbody></table>{:else}<p class="empty">{t.channels.empty}</p>{/if}</div>
</Page>
{#if f}
  <Editor title={f.was ? t.channels.one(f.was) : t.channels.add} onclose={() => (f = null)} onsave={save} onremove={f.was ? remove : undefined}>
    <Field label={t.channels.service}>{#snippet children(a)}<select {...a} bind:value={f!.type}>{#each channelTypes as k (k)}<option value={k}>{t.channels.types[k]}</option>{/each}</select>{/snippet}</Field>
    <Field label={t.channels.name} hint={t.networks.nameHint} error={errors.name}>{#snippet children(a)}<input {...a} bind:value={f!.name} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
    {#if f.type === 'discord'}
      <Field label={t.channels.url} hint={secretHint(f.keptUrl, t.channels.urlKeep, t.channels.urlHint)} error={errors.url}>{#snippet children(a)}<input {...a} type="url" bind:value={f!.url} spellcheck="false" autocomplete="off" placeholder="https://discord.com/api/webhooks/…" />{/snippet}</Field>
    {:else if f.type === 'telegram'}
      <Field label={t.channels.token} hint={secretHint(f.keptToken, t.channels.tokenKeep, t.channels.tokenHint)} error={errors.token}>{#snippet children(a)}<input {...a} type="password" bind:value={f!.token} spellcheck="false" autocomplete="off" placeholder="123456789:AA…" />{/snippet}</Field>
      <Field label={t.channels.chat} hint={t.channels.chatHint} error={errors.chat}>{#snippet children(a)}<input {...a} bind:value={f!.chat} spellcheck="false" autocomplete="off" />{/snippet}</Field>
    {:else if f.type === 'email'}
      <Field label={t.channels.server} hint={t.channels.serverHint} error={errors.server}>{#snippet children(a)}<input {...a} bind:value={f!.server} spellcheck="false" autocapitalize="none" placeholder="smtp.example.com" />{/snippet}</Field>
      <div class="two">
        <Field label={t.channels.security}>{#snippet children(a)}<select {...a} bind:value={f!.security}><option value="starttls">{t.channels.starttls}</option><option value="tls">{t.channels.tls}</option></select>{/snippet}</Field>
        <Field label={t.channels.port} hint={t.channels.portHint} error={errors.port}>{#snippet children(a)}<input {...a} inputmode="numeric" bind:value={f!.port} placeholder={f!.security === 'tls' ? '465' : '587'} />{/snippet}</Field>
      </div>
      <div class="two">
        <Field label={t.channels.user} error={errors.user}>{#snippet children(a)}<input {...a} bind:value={f!.user} spellcheck="false" autocapitalize="none" autocomplete="off" />{/snippet}</Field>
        <Field label={t.channels.password} hint={moved ? t.channels.passwordMoved : f.keptPassword ? t.channels.passwordKeep : ''} error={moved ? errors.password : undefined}>{#snippet children(a)}<input {...a} type="password" bind:value={f!.password} autocomplete="new-password" />{/snippet}</Field>
      </div>
      <Field label={t.channels.from} hint={t.channels.fromHint} error={errors.from}>{#snippet children(a)}<input {...a} type="email" bind:value={f!.from} spellcheck="false" placeholder="router@example.com" />{/snippet}</Field>
      <Field label={t.channels.to} hint={t.channels.toHint} error={errors.to}>{#snippet children(a)}<textarea {...a} rows="2" bind:value={f!.to} spellcheck="false"></textarea>{/snippet}</Field>
    {:else}
      <p class="soft small">{t.channels.pushHint}</p>
      {#if unsupported()}<p class="small warn">{unsupported()}</p>{/if}
    {/if}
    <fieldset><legend>{t.channels.events}</legend>
      {#each alertKinds as k (k)}<Check label={t.alerts.kinds[k]!} checked={f.events.includes(k)} onchange={(on) => (f!.events = on ? [...f!.events, k] : f!.events.filter((x) => x !== k))} />{/each}
      {#if errors.events}<p class="small bad">{errors.events}</p>{/if}
    </fieldset>
    <Check label={t.channels.details} hint={t.channels.detailsHint} bind:checked={f.details} />
  </Editor>
{/if}
<style>
  legend { font-weight: 500; padding: 0; margin-bottom: 4px; } fieldset { display: grid; gap: 6px; }
  .two { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
  .end { text-align: right; width: 1%; white-space: nowrap; } .end .button + .button { margin-left: 6px; }
  tr.answer td { padding-top: 0; } tr.answer:hover { background: none; }
</style>
