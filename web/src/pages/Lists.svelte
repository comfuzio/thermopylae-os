<script lang="ts">
  import { app } from '../lib/app.svelte.ts'
  import { label, renameList, usesOfList } from '../lib/edit.ts'
  import { parseIP, parsePrefix } from '../lib/ip.ts'
  import type { List } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Add from '../ui/Add.svelte'
  import Check from '../ui/Check.svelte'
  import Editor from '../ui/Editor.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'
  const d = $derived(app.draft!)
  let f = $state<{ was: string; name: string; presets: string[]; entries: string } | null>(null)
  let errors = $state<Record<string, string>>({})
  const title = (n: string) => app.presets.find((p) => p.name === n)?.title ?? n
  function open(x: List | null) {
    errors = {}
    f = { was: x?.name ?? '', name: x?.name ?? '', presets: [...(x?.presets ?? [])], entries: (x?.entries ?? []).join('\n') }
  }
  function save(): boolean {
    const x = f!, e: Record<string, string> = {}
    const entries = x.entries.split(/[\s,;]+/).filter(Boolean)
    if (!label.test(x.name)) e.name = t.errors.name
    else if (x.name !== x.was && d.lists.some((l) => l.name === x.name)) e.name = t.errors.taken
    const bad = entries.find((s) => parseIP(s) === null && !(parsePrefix(s) && parsePrefix(s)!.bits > 0))
    if (bad) e.entries = t.lists.bad(bad)
    else if (!entries.length && !x.presets.length) e.entries = t.lists.needs
    errors = e
    if (Object.keys(e).length) return false
    if (x.was && x.was !== x.name) renameList(d, x.was, x.name)
    const next: List = { name: x.name, ...(x.presets.length ? { presets: [...x.presets] } : {}), ...(entries.length ? { entries } : {}) }
    if (x.was) d.lists[d.lists.findIndex((l) => l.name === x.name)] = next
    else d.lists.push(next)
    return true
  }
</script>
<Page title={t.lists.title} intro={t.lists.intro}>
  {#snippet action()}<Add label={t.lists.add} onclick={() => open(null)} />{/snippet}
  <div class="card">{#if d.lists.length}<table class="table">
    <thead><tr><th>{t.lists.name}</th><th>{t.lists.contains}</th><th>{t.lists.used}</th></tr></thead>
    <tbody>{#each d.lists as l (l.name)}<tr class="open" onclick={() => open(l)}>
      <td><button class="link">{l.name}</button></td><td data-label={t.lists.contains}>{[...(l.presets ?? []).map(title), ...(l.entries?.length ? [t.lists.own(l.entries.length)] : [])].join(', ')}</td><td data-label={t.lists.used}>{usesOfList(d, l.name).join(', ') || t.lists.unused}</td>
    </tr>{/each}</tbody></table>{:else}<p class="empty">{t.lists.empty}</p>{/if}</div>
</Page>
{#if f}
  <Editor title={f.was ? t.diff.list(f.was) : t.lists.add} onclose={() => (f = null)} onsave={save} uses={f.was ? usesOfList(d, f.was) : []} onremove={f.was ? () => { d.lists = d.lists.filter((l) => l.name !== f!.was) } : undefined}>
    <Field label={t.lists.name} hint={t.networks.nameHint} error={errors.name}>{#snippet children(a)}<input {...a} bind:value={f!.name} spellcheck="false" autocapitalize="none" />{/snippet}</Field>
    <fieldset><legend>{t.lists.presets}</legend><p class="soft small">{t.lists.presetsHint}</p>
      {#each app.presets as p (p.name)}<Check label={p.title} hint={t.lists.ranges(p.ranges)} checked={f.presets.includes(p.name)} onchange={(on) => (f!.presets = on ? [...f!.presets, p.name] : f!.presets.filter((x) => x !== p.name))} />{/each}</fieldset>
    <Field label={t.lists.entries} hint={t.lists.entriesHint} error={errors.entries}>{#snippet children(a)}<textarea {...a} bind:value={f!.entries} rows="6" spellcheck="false"></textarea>{/snippet}</Field>
  </Editor>
{/if}
<style>legend { font-weight: 500; padding: 0; } fieldset p { margin-bottom: 6px; }</style>
