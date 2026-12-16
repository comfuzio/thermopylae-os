<script lang="ts">
  // A labelled input. The input gets its id and description from here.
  import type { Snippet } from 'svelte'
  let { label, hint = '', error = '', children }: { label: string; hint?: string; error?: string | undefined; children: Snippet<[{ id: string; 'aria-describedby'?: string; 'aria-invalid'?: 'true' }]> } = $props()
  const id = $props.id()
  const a = $derived({ id, ...(hint || error ? { 'aria-describedby': `${id}-more` } : {}), ...(error ? { 'aria-invalid': 'true' as const } : {}) })
</script>
<div class="field">
  <label for={id}>{label}</label>
  {@render children(a)}
  {#if error || hint}<p id="{id}-more" class="small" class:bad={error} class:soft={!error}>{error || hint}</p>{/if}
</div>
<style>
  .field { display: grid; gap: 5px; min-width: 0; }
  label { font-weight: 500; }
</style>
