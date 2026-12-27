<script lang="ts">
  // An address that one click copies. It works in a table row that opens on a
  // click, in a window on top of the page, and where the browser has no clipboard.
  import type { Snippet } from 'svelte'
  import { t } from '../texts.ts'
  import Icon from './Icon.svelte'
  let { text, what = '', more = '', block = false, children }: { text: string; /** Shown instead of the text. */ children?: Snippet; /** Several lines, such as a file. */ block?: boolean; what?: string; /** Shown behind it, not copied: the size of a network. */ more?: string } = $props()
  let result = $state<'' | 'done' | 'failed'>(''), timer: ReturnType<typeof setTimeout> | undefined
  $effect(() => () => clearTimeout(timer))

  function old(next: HTMLElement): boolean {
    const box = document.createElement('textarea')
    box.value = text
    box.readOnly = true
    box.style.cssText = 'position: fixed; top: 0; left: 0; width: 1px; min-height: 1px; height: 1px; opacity: 0'
    next.after(box) // beside the button: outside a window on top, nothing can be selected
    box.select()
    box.setSelectionRange(0, text.length)
    const ok = document.execCommand('copy')
    box.remove()
    next.focus({ preventScroll: true })
    return ok
  }
  async function copy(e: MouseEvent) {
    e.stopPropagation()
    const me = e.currentTarget as HTMLElement
    let ok = true
    try { await navigator.clipboard.writeText(text) } catch { ok = old(me) }
    result = ok ? 'done' : 'failed'
    clearTimeout(timer)
    timer = setTimeout(() => (result = ''), 1800)
  }
</script>
<span class="copy" class:block><button type="button" class="mono" title={t.copy.hint} aria-label="{what ? `${what} ` : ''}{block ? '' : text}, {t.copy.hint}" onclick={copy}><span class="text">{#if children}{@render children()}{:else}{text}{more}{/if}</span><span class="icon" class:good={result === 'done'}><Icon name={result === 'done' ? 'check' : 'copy'} size={15} /></span></button>{#if result}<span class="said small" role="status">{result === 'done' ? t.copy.done : t.copy.failed}</span>{/if}</span>
<style>
  .copy { position: relative; display: inline-flex; max-width: 100%; }
  button { display: inline-flex; align-items: center; gap: 6px; margin: -3px -6px; padding: 3px 6px; border: 0; border-radius: 6px; background: none; text-align: inherit; }
  button:hover { background: var(--accent-soft); color: var(--accent); }
  .text { overflow-wrap: anywhere; }
  .block { display: flex; } .block button { flex: 1; justify-content: space-between; align-items: start; } .block .text { white-space: pre-wrap; }
  .icon { display: inline-flex; color: var(--soft); opacity: 0.55; } button:hover .icon, button:focus-visible .icon { color: inherit; opacity: 1; } .icon.good { color: var(--good); opacity: 1; }
  .said { position: absolute; right: 0; bottom: calc(100% + 5px); z-index: 2; padding: 3px 9px; border: 1px solid var(--line); border-radius: 6px; background: var(--raised); box-shadow: var(--shadow); color: var(--ink); white-space: nowrap; pointer-events: none; }
  @media (max-width: 640px), (pointer: coarse) { button { min-height: 40px; } .icon { opacity: 0.8; } }
</style>
