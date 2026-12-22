<script lang="ts">
  import { message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { label } from '../lib/edit.ts'
  import { alertKinds, type AlertChannel, type AlertKind } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Add from '../ui/Add.svelte'
  import Check from '../ui/Check.svelte'
  import Editor from '../ui/Editor.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'

  const d = $derived(app.draft!)
  const channels = $derived(d.alerts?.channels ?? [])
  interface Form { was: string; name: string; url: string; kept: string; events: AlertKind[]; details: boolean }
  let f = $state<Form | null>(null)
  let errors = $state<Record<string, string>>({})
  // The answer to the last "send test", per channel.
  let tests = $state<Record<string, { busy?: boolean; ok?: boolean; text: string }>>({})

  /** A test uses the running configuration, so it is offered only for a channel that runs unchanged. */
  const applied = (c: AlertChannel) => JSON.stringify(app.base?.alerts?.channels?.find((x) => x.name === c.name)) === JSON.stringify(c)
  const status = (name: string) => app.alerts.channels.find((c) => c.name === name)

  function open(c: AlertChannel | null) {
    errors = {}
    f = { was: c?.name ?? '', name: c?.name ?? '', url: '', kept: c?.url ?? '', events: [...(c?.events ?? ['wan.down', 'wan.up', 'vpn.down', 'config.failed', 'change.undone'])], details: !!c?.details }
  }
  function save(): boolean {
    const x = f!, e: Record<string, string> = {}
    const url = x.url.trim() || x.kept
    if (!label.test(x.name)) e.name = t.errors.name
    else if (x.name !== x.was && channels.some((c) => c.name === x.name)) e.name = t.errors.taken
    if (!url) e.url = t.channels.urlNeeded
    else if (url !== 'hidden' && !url.startsWith('https://')) e.url = t.channels.urlBad
    if (!x.events.length) e.events = t.channels.eventsNeeded
    errors = e
    if (Object.keys(e).length) return false
    const next: AlertChannel = { name: x.name, type: 'discord', url, events: alertKinds.filter((k) => x.events.includes(k)), ...(x.details ? { details: true } : {}) }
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
  async function test(name: string) {
    tests[name] = { busy: true, text: t.channels.testing }
    try {
      await post('/api/alerts/test', { channel: name }, 40)
      tests[name] = { ok: true, text: t.channels.sent(name) }
    } catch (e) {
      tests[name] = { ok: false, text: message(e) }
    }
    void app.refreshAlerts()
  }
</script>
<Page title={t.channels.title} intro={t.channels.intro}>
  {#snippet action()}<Add label={t.channels.add} onclick={() => open(null)} />{/snippet}
  <div class="card">{#if channels.length}<table class="table">
    <thead><tr><th>{t.channels.name}</th><th>{t.channels.service}</th><th>{t.channels.sends}</th><th>{t.channels.state}</th><th></th></tr></thead>
    <tbody>{#each channels as c (c.name)}{@const st = status(c.name)}{@const ready = applied(c)}
      <tr class="open" onclick={() => open(c)}>
        <td><button class="link">{c.name}</button></td>
        <td data-label={t.channels.service}>{t.channels.discord}</td>
        <td data-label={t.channels.sends}>{t.channels.kinds(c.events.length)}{#if c.details}, <span class="soft">{t.fields.details}</span>{/if}</td>
        <td data-label={t.channels.state}>{#if ready && st}<span class="state"><span class="dot" class:up={st.state === 'ok'} class:down={st.state === 'refused'}></span>{t.alerts.state[st.state]}</span>{:else}<span class="soft small">{t.channels.applyFirst}</span>{/if}</td>
        <td class="end">
          {#if ready}<button class="button" disabled={tests[c.name]?.busy} onclick={(e) => { e.stopPropagation(); void test(c.name) }}>{t.channels.test}</button>{/if}
        </td>
      </tr>
      {#if tests[c.name] && !tests[c.name]!.busy}<tr class="answer"><td colspan="5"><p class="note" class:bad={!tests[c.name]!.ok} role="status">{tests[c.name]!.text}</p></td></tr>{/if}
    {/each}</tbody></table>{:else}<p class="empty">{t.channels.empty}</p>{/if}</div>
</Page>
{#if f}
  <Editor title={f.was ? t.channels.one(f.was) : t.channels.add} onclose={() => (f = null)} onsave={save} onremove={f.was ? remove : undefined}>
    <Field label={t.channels.name} hint={t.networks.nameHint} error={errors.name}>{#snippet children(a)}<input {...a} bind:value={f!.name} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
    <Field label={t.channels.url} hint={f.kept ? `${t.channels.urlKeep} ${t.channels.urlHint}` : t.channels.urlHint} error={errors.url}>{#snippet children(a)}<input {...a} type="url" bind:value={f!.url} spellcheck="false" autocomplete="off" placeholder="https://discord.com/api/webhooks/…" />{/snippet}</Field>
    <fieldset><legend>{t.channels.events}</legend>
      {#each alertKinds as k (k)}<Check label={t.alerts.kinds[k]!} checked={f.events.includes(k)} onchange={(on) => (f!.events = on ? [...f!.events, k] : f!.events.filter((x) => x !== k))} />{/each}
      {#if errors.events}<p class="small bad">{errors.events}</p>{/if}
    </fieldset>
    <Check label={t.channels.details} hint={t.channels.detailsHint} bind:checked={f.details} />
  </Editor>
{/if}
<style>
  legend { font-weight: 500; padding: 0; margin-bottom: 4px; } fieldset { display: grid; gap: 6px; }
  .end { text-align: right; width: 1%; white-space: nowrap; }
  tr.answer td { padding-top: 0; } tr.answer:hover { background: none; }
</style>
