<script lang="ts">
  import { message } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { shell } from '../lib/shell.svelte.ts'
  import { t } from '../texts.ts'
  import Dialog from '../ui/Dialog.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'
  const on = $derived(app.base?.terminal === 'on')
  let password = $state(''), error = $state('')
  async function open(e: SubmitEvent) {
    e.preventDefault()
    error = ''
    try { await shell.open(password) } catch (x) { error = message(x) } finally { password = '' }
  }
  const show = (e: HTMLElement) => { e.append(shell.box); shell.fit(); shell.focus(); return () => shell.box.remove() }
  const start = (e: HTMLInputElement) => e.focus()
  const keys = [['Esc', '\x1b'], ['Tab', '\t'], ['Ctrl+C', '\x03'], ['↑', '\x1b[A'], ['↓', '\x1b[B']] as const
</script>
<Page title={t.terminal.title} intro={shell.state === 'open' ? '' : t.terminal.intro}>
  {#if shell.state === 'open' || shell.state === 'ended'}
    {#if shell.state === 'ended'}
      <div class="note spread" role="status">{t.terminal.ended[shell.why] ?? t.terminal.ended.unknown} <button class="button" onclick={() => shell.close()}>{t.terminal.again}</button></div>
    {:else if shell.lost}<p class="note warn" role="status">{t.terminal.lost}</p>{/if}
    <div class="card all">
      <div class="bar" role="toolbar" aria-label={t.terminal.title}>
        <button class="button" disabled={!shell.selected} onclick={() => shell.copy()}>{t.terminal.copy}</button>
        {#if shell.state === 'open'}
          <button class="button" onclick={() => shell.pasteFromClipboard()}>{t.terminal.paste}</button>
          <span class="keys">{#each keys as [name, code] (name)}<button class="button" onclick={() => shell.press(code)}>{name}</button>{/each}</span>
          <button class="button end" onclick={() => shell.close()}>{t.terminal.close}</button>
        {/if}
      </div>
      <div class="screen" {@attach show}></div>
    </div>
    <p class="soft small">{shell.noClipboard ? t.terminal.noClipboard : t.terminal.hint}</p>
  {:else if on}
    <form class="card pad stack" onsubmit={open}>
      <Field label={t.login.password} hint={t.terminal.passwordHint} {error}>{#snippet children(a)}<input {...a} {@attach start} type="password" bind:value={password} autocomplete="current-password" required />{/snippet}</Field>
      <div><button class="button primary" disabled={shell.state === 'opening' || !password}>{shell.state === 'opening' ? t.login.busy : t.terminal.open}</button></div>
    </form>
    <p class="soft small">{t.terminal.undo}</p>
  {:else}
    <div class="card pad stack"><p>{t.terminal.off}</p><div><a class="button" href="/settings/system">{t.terminal.turnOn}</a></div></div>
  {/if}
</Page>
{#if shell.asking}
  <Dialog title={t.terminal.several(shell.asking.lines)} onclose={() => shell.answer(false)}>
    <p>{t.terminal.severalHint}</p>
    <pre class="mono">{shell.asking.text}</pre>
    {#snippet footer()}<button class="button" onclick={() => shell.answer(false)}>{t.act.cancel}</button><button class="button primary" onclick={() => shell.answer(true)}>{t.terminal.paste}</button>{/snippet}
  </Dialog>
{/if}
<style>
  .pad { padding: 18px; max-width: 520px; }
  .all { display: flex; flex-direction: column; height: calc(100dvh - 200px); min-height: 260px; overflow: hidden; }
  .bar { display: flex; gap: 6px; padding: 8px; border-bottom: 1px solid var(--line); overflow-x: auto; }
  .bar .button { flex: none; }
  .end { margin-left: auto; }
  .keys { display: none; gap: 6px; }
  .screen { flex: 1; min-height: 0; padding: 8px; background: #0b0d10; }
  .screen :global(.terminal-box) { height: 100%; }
  pre { margin: 0; max-height: 40dvh; overflow: auto; padding: 10px; background: var(--hover); border-radius: 6px; }
  @media (pointer: coarse), (max-width: 640px) { .keys { display: flex; } }
  @media (max-width: 640px) { .all { height: calc(100dvh - 270px); } }
</style>
