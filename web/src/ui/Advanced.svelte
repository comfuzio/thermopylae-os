<script lang="ts">
  import type { Snippet } from 'svelte'
  import { t } from '../texts.ts'
  let { open = false, children }: { open?: boolean; children: Snippet } = $props()
</script>
<details {open}>
  <summary>{t.act.advanced}</summary>
  <div class="in">{@render children()}</div>
</details>
<style>
  details { border-top: 1px solid var(--line); padding-top: 14px; }
  summary { cursor: pointer; font-weight: 500; color: var(--accent); }
  .in { display: grid; gap: 18px; padding-top: 14px; }
</style>
