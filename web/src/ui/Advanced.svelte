<script lang="ts">
  import type { Snippet } from 'svelte'
  import { t } from '../texts.ts'
  // open: something inside needs a look. Only a person closes it again: it must not
  // close under their hands once they have corrected it.
  let { open = false, children }: { open?: boolean; children: Snippet } = $props()
  let shown = $state(false)
  $effect.pre(() => { if (open) shown = true })
</script>
<details bind:open={shown}>
  <summary>{t.act.advanced}</summary>
  <div class="in">{@render children()}</div>
</details>
<style>
  details { border-top: 1px solid var(--line); padding-top: 14px; }
  summary { cursor: pointer; font-weight: 500; color: var(--accent); }
  .in { display: grid; gap: 18px; padding-top: 14px; }
</style>
