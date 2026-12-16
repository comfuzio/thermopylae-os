<script lang="ts">
  import type { Snippet } from 'svelte'
  let { title, intro = '', action, children }: { title: string; intro?: string; action?: Snippet; children: Snippet } = $props()
</script>
<svelte:head><title>{title} · thermopylae-os</title></svelte:head>
<section class="stack">
  <div class="spread">
    <div class="text"><h1>{title}</h1>{#if intro}<p class="soft">{intro}</p>{/if}</div>
    {@render action?.()}
  </div>
  {@render children()}
</section>
<style>.text { max-width: 70ch; }</style>
