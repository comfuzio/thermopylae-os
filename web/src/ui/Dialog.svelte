<script lang="ts">
  // A window (or a panel at the side) on top of the page. The browser keeps the
  // keyboard inside it, and Escape closes it.
  import type { Snippet } from 'svelte'
  import { t } from '../texts.ts'
  import Icon from './Icon.svelte'
  let { title, side = false, locked = false, onclose, children, footer }: { title: string; side?: boolean; locked?: boolean; onclose: () => void; children: Snippet; footer?: Snippet } = $props()
  const id = $props.id()
  let down = false // pressing outside and dragging a selection there are different things
  const open = (d: HTMLDialogElement) => { d.showModal(); return () => d.close() }
</script>
<dialog class:side aria-labelledby={id} {@attach open}
  oncancel={(e) => { e.preventDefault(); if (!locked) onclose() }}
  onpointerdown={(e) => (down = e.target === e.currentTarget)}
  onclick={(e) => { if (down && e.target === e.currentTarget && !locked) onclose() }}>
  <div class="box">
    <header>
      <h2 {id}>{title}</h2>
      {#if !locked}<button class="button plain icon" type="button" aria-label={t.act.close} onclick={onclose}><Icon name="close" /></button>{/if}
    </header>
    <div class="body">{@render children()}</div>
    {#if footer}<footer>{@render footer()}</footer>{/if}
  </div>
</dialog>
<style>
  dialog { padding: 0; border: 0; color: var(--ink); background: none; width: min(560px, calc(100vw - 24px)); max-height: calc(100dvh - 24px); }
  dialog::backdrop { background: rgb(10 15 22 / 0.45); }
  .box { display: flex; flex-direction: column; max-height: calc(100dvh - 24px); background: var(--raised); border: 1px solid var(--line); border-radius: 12px; box-shadow: var(--shadow); }
  .side { margin: 0 0 0 auto; width: min(440px, 100vw); height: 100dvh; max-height: none; }
  .side .box { height: 100%; max-height: none; border-radius: 0; border-width: 0 0 0 1px; }
  .side[open] { animation: slide 0.16s ease-out; }
  @keyframes slide { from { transform: translateX(40px); opacity: 0; } }
  header { display: flex; align-items: center; justify-content: space-between; min-height: 54px; padding: 8px 12px 8px 20px; border-bottom: 1px solid var(--line); }
  .body { flex: 1; overflow: auto; padding: 20px; display: grid; gap: 18px; align-content: start; }
  footer { display: flex; gap: 8px; justify-content: flex-end; flex-wrap: wrap; padding: 12px 20px; padding-bottom: max(12px, env(safe-area-inset-bottom)); border-top: 1px solid var(--line); }
</style>
