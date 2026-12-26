<script lang="ts">
  // From which countries something can be reached.
  import type { Who } from '../lib/country.ts'
  import { t } from '../texts.ts'
  import Check from './Check.svelte'
  import CountryPicker from './CountryPicker.svelte'
  let { who = $bindable(), hint = '', error = '' }: { who: Who; hint?: string; error?: string | undefined } = $props()
</script>
<fieldset><legend>{t.countries.who}</legend>
  {#if hint}<p class="soft small">{hint}</p>{/if}
  {#each ['all', 'only', 'except'] as m (m)}<Check type="radio" label={t.countries.modes[m]![0]} hint={t.countries.modes[m]![1]} value={m} bind:group={who.mode} />{/each}
  {#if who.mode !== 'all'}<div class="in">{#if who.mode === 'only'}<p class="note small">{t.countries.away}</p>{/if}<CountryPicker bind:codes={who.codes} {error} /></div>{/if}
</fieldset>
<style>legend { font-weight: 500; padding: 0; margin-bottom: 4px; } .in { padding-top: 10px; display: grid; gap: 10px; }</style>
