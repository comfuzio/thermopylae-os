<script lang="ts">
  // Choose countries: by name, or a continent at once.
  import { byName, country } from '../lib/country.ts'
  import { countries } from '../lib/countries.svelte.ts'
  import { t } from '../texts.ts'
  import Check from './Check.svelte'
  import Field from './Field.svelte'
  let { codes = $bindable(), error = '' }: { codes: string[]; error?: string | undefined } = $props()
  const T = t.countries
  $effect(() => countries.watch())
  const groups = $derived(countries.status?.continents ?? [])
  const all = $derived(byName([...new Set([...groups.flatMap((g) => g.countries), ...codes])]))
  let search = $state('')
  const plain = (x: string) => x.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase()
  const shown = $derived(all.filter((c) => plain(country(c)).includes(plain(search.trim())) || c === search.trim().toUpperCase()))
  const has = (g: string[]) => g.every((c) => codes.includes(c))
  const set = (l: string[], on: boolean) => (codes = on ? [...new Set([...codes, ...l])] : codes.filter((c) => !l.includes(c)))
</script>
<div class="picker">
  <div class="spread"><span role="status" class="small" class:bad={error && !codes.length}>{(!codes.length && error) || T.chosen(codes.length)}</span>{#if codes.length}<button type="button" class="none small" onclick={() => (codes = [])}>{T.clear}</button>{/if}</div>
  {#if codes.length && codes.length <= 12}<div class="row chosen">{#each byName(codes) as c (c)}<button type="button" class="tag blue" aria-label={T.drop(country(c))} onclick={() => set([c], false)}>{country(c)} ×</button>{/each}</div>{/if}
  <div class="row groups" role="group" aria-label={T.groups}>{#each groups as g (g.name)}<button type="button" class="button small" aria-pressed={has(g.countries)} onclick={() => set(g.countries, !has(g.countries))}>{T.continents[g.name] ?? g.name}</button>{/each}</div>
  <Field label={T.search}>{#snippet children(a)}<input {...a} type="search" bind:value={search} autocomplete="off" spellcheck="false" onkeydown={(e) => { if (e.key === 'Enter') { e.preventDefault(); if (shown.length === 1) { set(shown, !has(shown)); search = '' } } }} />{/snippet}</Field>
  <div class="list" role="group" aria-label={T.title}>
    {#each shown as c (c)}<Check label={country(c)} checked={codes.includes(c)} onchange={(on) => set([c], on)} />{:else}<p class="soft small">{groups.length ? T.nothing : t.loading}</p>{/each}
  </div>
</div>
<style>
  .none { border: 0; padding: 0; background: none; color: var(--accent); cursor: pointer; text-decoration: underline; }
  .picker { display: grid; gap: 10px; } .chosen, .groups { flex-wrap: wrap; gap: 6px; } .chosen .tag { border: 0; cursor: pointer; }
  .groups .button { padding: 3px 10px; } .groups .button[aria-pressed='true'] { background: var(--accent-soft); color: var(--accent); border-color: var(--accent); }
  .list { max-height: 260px; overflow-y: auto; border: 1px solid var(--line); border-radius: 8px; padding: 8px 12px; }
</style>
