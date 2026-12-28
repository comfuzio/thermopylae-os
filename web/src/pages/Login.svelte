<script lang="ts">
  import { message } from '../lib/api.ts'
  import { app, hasSaved } from '../lib/app.svelte.ts'
  import { t } from '../texts.ts'
  import Field from '../ui/Field.svelte'
  import Language from '../ui/Language.svelte'
  let user = $state(''), password = $state(''), error = $state(''), busy = $state(false)
  const confirming = hasSaved()
  async function go(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    error = ''
    try { await app.login(user, password) } catch (x) { error = message(x) } finally { busy = false; password = '' }
  }
</script>
<svelte:head><title>{t.login.title} · thermopylae-os</title></svelte:head>
<main>
  <form class="card stack" onsubmit={go}>
    <div class="row"><img src="/icon.svg" alt="" width="36" height="36" /><h1>{t.product}</h1></div>
    {#if confirming}<p class="note">{t.login.confirm}</p>{/if}
    <Field label={t.login.user}>{#snippet children(a)}<input {...a} bind:value={user} name="user" autocomplete="username" autocapitalize="none" spellcheck="false" required />{/snippet}</Field>
    <Field label={t.login.password}>{#snippet children(a)}<input {...a} type="password" bind:value={password} name="password" autocomplete="current-password" required />{/snippet}</Field>
    {#if error}<p class="bad" role="alert">{error}</p>{/if}
    <button class="button primary" disabled={busy}>{busy ? t.login.busy : t.login.go}</button>
    <p class="small soft">{t.login.hint}</p>
    <Language />
  </form>
</main>
<style>
  main { min-height: 100dvh; display: grid; place-items: center; padding: 16px; }
  form { width: min(360px, 100%); padding: 28px; }
</style>
