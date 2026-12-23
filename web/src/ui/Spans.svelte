<script lang="ts">
  // How far back a card looks.
  import { t } from '../texts.ts'
  let { options, value = $bindable(), label }: { options: number[]; value: number; label: string } = $props()
</script>
<div class="spans" role="group" aria-label={label}>{#each options as h (h)}<button type="button" class="small" aria-pressed={value === h} onclick={() => (value = h)}>{t.dashboard.hoursShort(h)}</button>{/each}</div>
<style>
  .spans { display: inline-flex; border: 1px solid var(--line-strong); border-radius: 6px; overflow: hidden; }
  button { border: 0; background: none; color: var(--soft); padding: 4px 10px; } button + button { border-left: 1px solid var(--line-strong); }
  button[aria-pressed='true'] { background: var(--accent-soft); color: var(--accent); font-weight: 600; }
  button:focus-visible { outline-offset: -2px; }
  @media (max-width: 640px), (pointer: coarse) { button { min-height: 36px; } }
</style>
