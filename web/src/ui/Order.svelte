<script lang="ts" generics="T">
  // Moves an entry of a list in which the first match wins.
  import { t } from '../texts.ts'
  import Icon from './Icon.svelte'
  let { list, i }: { list: T[]; i: number } = $props()
  function move(e: MouseEvent, by: number) {
    e.stopPropagation()
    const x = list[i]!
    list[i] = list[i + by]!
    list[i + by] = x
  }
</script>
<span class="order">
  <button class="button plain icon" aria-label={t.act.up} disabled={i === 0} onclick={(e) => move(e, -1)}><Icon name="up" size={16} /></button>
  <button class="button plain icon" aria-label={t.act.down} disabled={i === list.length - 1} onclick={(e) => move(e, 1)}><Icon name="down" size={16} /></button>
</span>
<style>.order { display: inline-flex; } .order .button { min-height: 28px; min-width: 28px; padding: 2px; }</style>
