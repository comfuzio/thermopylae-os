<script lang="ts">
  // The side panel in which one thing is changed.
  import type { Snippet } from 'svelte'
  import { t } from '../texts.ts'
  import Dialog from './Dialog.svelte'
  let { title, onclose, onsave, onremove, uses = [], children }: { title: string; onclose: () => void; onsave: () => boolean; onremove?: (() => void) | undefined; uses?: string[]; children: Snippet } = $props()
  const id = $props.id()
  function save(e: SubmitEvent) {
    e.preventDefault()
    if (onsave()) onclose()
    else setTimeout(() => document.querySelector<HTMLElement>('dialog [aria-invalid="true"]')?.focus())
  }
</script>
<Dialog {title} side {onclose}>
  <form {id} class="form" onsubmit={save} novalidate>{@render children()}</form>
  {#if onremove && uses.length}<p class="small soft">{t.uses.inUse(uses.join(', '))}</p>{/if}
  {#snippet footer()}
    {#if onremove}<button type="button" class="button danger remove" disabled={uses.length > 0} onclick={() => { onremove(); onclose() }}>{t.act.remove}</button>{/if}
    <button type="button" class="button" onclick={onclose}>{t.act.cancel}</button>
    <button type="submit" form={id} class="button primary">{t.act.done}</button>
  {/snippet}
</Dialog>
<style>
  .form { display: grid; gap: 18px; }
  .remove { margin-right: auto; }
</style>
