<script lang="ts">
  // Shown once there is something to choose from. The page is loaded anew, so it
  // waits while there are changes that are not applied.
  import { choose, language, languages } from '../lib/language.ts'
  import { t } from '../texts.ts'
  import Field from './Field.svelte'
  let { waits = false }: { waits?: boolean } = $props()
</script>
{#if languages.length > 1}
  <Field label={t.language.title} hint={waits ? t.language.waits : t.language.hint}>{#snippet children(a)}<select {...a} disabled={waits} value={language} onchange={(e) => choose(e.currentTarget.value)}>{#each languages as [code, name] (code)}<option value={code} lang={code}>{name}</option>{/each}</select>{/snippet}</Field>
{/if}
