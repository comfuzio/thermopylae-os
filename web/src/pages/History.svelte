<script lang="ts">
  import { onMount } from 'svelte'
  import { get, message } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { diff, type Line } from '../lib/diff.ts'
  import { complete, type Draft } from '../lib/edit.ts'
  import { ago, exact } from '../lib/format.ts'
  import type { Change, Config } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Dialog from '../ui/Dialog.svelte'
  import Page from '../ui/Page.svelte'
  let list = $state.raw<Change[] | null>(null), error = $state('')
  let chosen = $state.raw<{ gen: number; config: Draft | null; lines: Line[]; error: string } | null>(null)
  const load = async () => { try { list = await get<Change[]>('/api/history'); error = '' } catch (e) { error = message(e) } }
  onMount(load)
  $effect(() => { void app.status?.gen; void app.status?.confirmed; void load() })
  async function open(gen: number) {
    chosen = { gen, config: null, lines: [], error: '' }
    try {
      const config = complete((await get<{ config: Config }>(`/api/config/${gen}`)).config)
      if (chosen?.gen === gen) chosen = { gen, config, lines: app.base ? diff(app.base, config) : [], error: '' }
    } catch (e) { if (chosen?.gen === gen) chosen = { gen, config: null, lines: [], error: message(e) } }
  }
  const color = { confirmed: 'up', reverted: '', failed: 'down' }
</script>
<Page title={t.history.title} intro={t.history.intro}>
  <div class="card">
    {#if error}<p class="empty">{error}</p>
    {:else if !list}<p class="empty" role="status">{t.loading}</p>
    {:else if !list.length}<p class="empty">{t.history.empty}</p>
    {:else}
      <table class="table">
        <thead><tr><th>{t.history.number}</th><th>{t.history.when}</th><th>{t.history.outcome}</th></tr></thead>
        <tbody>
          {#each list as c, i (i)}
            <tr class="open" onclick={() => open(c.to)}>
              <td><span class="row"><button class="link numbers">{c.to}</button>{#if c.to === app.status?.gen && c.result === 'confirmed'}<span class="tag blue">{t.history.running}</span>{/if}</span></td>
              <td data-label={t.history.when}><time datetime={c.time} title={exact(c.time)}>{ago(c.time)}</time></td>
              <td data-label={t.history.outcome}><span><span class="state"><span class="dot {color[c.result]}"></span>{t.history.result[c.result]}</span>{#if c.reason} <span class="soft small">{t.history.reasons[c.reason] ?? c.reason}</span>{/if}</span></td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </div>
</Page>
{#if chosen}
  <Dialog side title="{t.history.number} {chosen.gen}" onclose={() => (chosen = null)}>
    {#if chosen.error}<p class="note warn">{chosen.error}</p>
    {:else if !chosen.config}<p class="soft" role="status">{t.loading}</p>
    {:else if !chosen.lines.length}<p>{t.history.same}</p>
    {:else}<p>{t.history.differences(chosen.gen)}</p><ul>{#each chosen.lines as l, i (i)}<li>{l.text}</li>{/each}</ul>{#if app.dirty}<p class="note warn">{t.history.replaces}</p>{/if}{/if}
    {#snippet footer()}
      <button class="button" onclick={() => (chosen = null)}>{t.act.close}</button>
      <button class="button primary" disabled={!chosen?.lines.length} onclick={() => { app.draft = chosen!.config; chosen = null }}>{t.history.back}</button>
    {/snippet}
  </Dialog>
{/if}
<style>ul { padding-left: 18px; display: grid; gap: 6px; overflow-wrap: anywhere; }</style>
