<script lang="ts">
  // Save the settings in an encrypted file, or load them from one into the editor.
  import { app } from '../lib/app.svelte.ts'
  import { message, post } from '../lib/api.ts'
  import { exact } from '../lib/format.ts'
  import { complete } from '../lib/edit.ts'
  import type { Config } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Field from './Field.svelte'
  interface Header { router: string; system: string; gen: number; made: string }
  let pw = $state(''), again = $state(''), saveError = $state(''), saving = $state(false)
  let file = $state(''), name = $state(''), openPw = $state(''), openError = $state(''), opening = $state(false)
  let opened = $state<{ header: Header; config: Config } | null>(null)

  async function save(e: SubmitEvent) {
    e.preventDefault()
    saveError = pw.length < 10 ? t.settings.short : pw !== again ? t.settings.notSame : ''
    if (saveError) return
    saving = true
    try {
      const r = await fetch('/api/settings/export', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ password: pw }) })
      if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || t.errors.unexpected(r.status))
      const url = URL.createObjectURL(await r.blob())
      const a = document.createElement('a')
      a.href = url; a.download = `${app.draft?.hostname || 'router'}-settings-${new Date().toISOString().slice(0, 10)}.json`
      a.click(); URL.revokeObjectURL(url)
      pw = again = ''
    } catch (x) { saveError = message(x) } finally { saving = false }
  }
  async function pick(e: Event) {
    const f = (e.currentTarget as HTMLInputElement).files?.[0]
    opened = null; openError = ''
    if (!f) return
    name = f.name
    file = f.size > 1 << 20 ? '' : await f.text()
    if (!file) openError = t.settings.tooLarge
  }
  async function open(e: SubmitEvent) {
    e.preventDefault()
    if (!file) { openError = t.settings.noFile; return }
    opening = true; openError = ''
    try { opened = await post<{ header: Header; config: Config }>('/api/settings/open', { file, password: openPw }); openPw = '' }
    catch (x) { openError = message(x) } finally { opening = false }
  }
  function use() {
    app.draft = complete(opened!.config)
    opened = null; file = ''; name = ''
  }
</script>
<div class="card pad stack">
  <h2>{t.settings.title}</h2><p class="soft">{t.settings.intro}</p>
  <form class="stack" onsubmit={save}>
    <h3>{t.settings.save}</h3>
    <Field label={t.settings.password} hint={t.settings.passwordHint}>{#snippet children(a)}<input {...a} type="password" bind:value={pw} autocomplete="new-password" />{/snippet}</Field>
    <Field label={t.settings.again} error={saveError}>{#snippet children(a)}<input {...a} type="password" bind:value={again} autocomplete="new-password" />{/snippet}</Field>
    <p><button class="button primary" disabled={saving}>{t.settings.download}</button></p>
  </form>
  <form class="stack" onsubmit={open}>
    <h3>{t.settings.load}</h3><p class="soft small">{t.settings.loadHint}</p>
    <Field label={t.settings.file}>{#snippet children(a)}<input {...a} type="file" accept=".json,application/json" onchange={pick} />{/snippet}</Field>
    <Field label={t.settings.filePassword} error={openError}>{#snippet children(a)}<input {...a} type="password" bind:value={openPw} autocomplete="off" />{/snippet}</Field>
    <p><button class="button" disabled={opening || !name}>{t.settings.open}</button></p>
  </form>
  {#if opened}<div class="stack" role="status">
    <p>{t.settings.from(opened.header.router, opened.header.gen, exact(opened.header.made), opened.header.system)}</p>
    {#if app.dirty}<p class="warn small">{t.settings.replaces}</p>{/if}
    <p><button class="button primary" onclick={use}>{t.settings.use}</button></p>
  </div>{/if}
</div>
<style>.pad { padding: 18px; } h3 { margin: 0; font-size: 1rem; } form { max-width: 520px; }</style>
