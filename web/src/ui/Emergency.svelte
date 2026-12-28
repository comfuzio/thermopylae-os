<script lang="ts">
  // The red button: the router is under attack, cut everybody else off.
  import { app } from '../lib/app.svelte.ts'
  import { t } from '../texts.ts'
  import Dialog from './Dialog.svelte'
  const T = t.emergency
  let asking = $state(false), busy = $state(false), problem = $state('')
  async function go() {
    busy = true; problem = ''
    try { await app.emergency(true); asking = false } catch (e) { problem = e instanceof Error ? e.message : String(e) } finally { busy = false }
  }
</script>
{#if !app.status?.emergency}<button class="button danger" type="button" onclick={() => { problem = ''; asking = true }}>{T.button}</button>{/if}
{#if asking}
  <Dialog title={T.title} onclose={() => (asking = false)}>
    <p>{T.what}</p>
    <ul>{#each T.points as p (p)}<li>{p}</li>{/each}</ul>
    {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
    {#snippet footer()}
      <button class="button" type="button" onclick={() => (asking = false)}>{t.act.cancel}</button>
      <button class="button danger" type="button" disabled={busy} onclick={go}>{T.go}</button>
    {/snippet}
  </Dialog>
{/if}
<style>ul { margin: 0; padding-left: 20px; display: grid; gap: 6px; }</style>
