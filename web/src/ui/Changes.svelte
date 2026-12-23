<script lang="ts">
  import type { Release } from '../lib/types.ts'
  import { t } from '../texts.ts'
  let { releases }: { releases: Release[] } = $props()
</script>
{#each releases as r (r.version)}
  <section aria-label={t.updates.news(r.version)}>
    <h3>{t.updates.news(r.version)}</h3>
    {#if r.intro}<p class="intro">{r.intro}</p>{/if}
    {#each r.groups as g}
      {#if g.kind}<h4>{t.updates.kinds[g.kind]}</h4>{/if}
      <ul>{#each g.items as i}<li>{i}</li>{/each}</ul>
    {/each}
  </section>
{/each}
<style>
  section { max-width: 80ch; overflow-wrap: anywhere; }
  .intro { white-space: pre-line; margin: 6px 0; }
  h3 { font-size: 15px; }
  h4 { margin: 12px 0 0; font-size: 13px; color: var(--soft); }
  ul { margin: 4px 0 0; padding-left: 20px; }
  li { margin: 3px 0; }
</style>
