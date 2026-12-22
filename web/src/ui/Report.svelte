<script lang="ts">
  // Collects what helps to find a fault. The person reads it first, and the file
  // holds exactly what was on the screen.
  import { message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { bytes, exact } from '../lib/format.ts'
  import type { ProblemReport } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Check from './Check.svelte'
  import Field from './Field.svelte'
  const T = t.report
  let what = $state(''), hide = $state(true), busy = $state(false), problem = $state(''), saved = $state(false)
  let r = $state<ProblemReport | null>(null), left = $state<Record<string, boolean>>({})
  const name = (x: string) => T.parts[x] ?? x
  const picked = $derived(r?.sections.filter((s) => !left[s.name]) ?? [])
  async function make(e: SubmitEvent) {
    e.preventDefault()
    problem = ''; busy = true; saved = false
    try { r = await post<ProblemReport>('/api/report', { hide }, 130); left = {} } catch (x) { problem = message(x) }
    busy = false
  }
  function save() {
    if (!r) return
    const text = [T.head(r.version, r.hardware, exact(r.made)), what.trim() ? `===== ${T.what} =====\n${what.trim()}` : '', ...picked.map((s) => `===== ${name(s.name)} =====\n${s.text}`)].filter(Boolean).join('\n\n') + '\n'
    const url = URL.createObjectURL(new Blob([text], { type: 'text/plain' })), a = document.createElement('a')
    a.href = url; a.download = `${r.hidden ? 'router' : app.base?.hostname || 'router'}-report-${r.made.slice(0, 10)}.txt`
    a.click(); URL.revokeObjectURL(url); saved = true
  }
  // An address may not be endless.
  const issue = $derived(r ? `https://github.com/comfuzio/thermopylae-os/issues/new?${new URLSearchParams({ title: T.issueTitle, body: T.issueBody(r.version, r.hardware, what.trim().slice(0, 3000)) })}` : '')
</script>
<section class="card pad stack" aria-label={T.title}>
  <div class="text"><h2>{T.title}</h2><p class="soft">{T.intro}</p></div>
  {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
  <form class="stack" onsubmit={make}>
    <Field label={T.what} hint={T.whatHint}>{#snippet children(a)}<textarea {...a} rows="3" bind:value={what}></textarea>{/snippet}</Field>
    <Check label={T.hide} hint={T.hideHint} bind:checked={hide} disabled={busy} />
    <div class="row"><button class="button" class:primary={!r} disabled={busy}>{r ? T.again : T.make}</button>{#if busy}<span role="status" class="soft">{T.making}</span>{/if}</div>
  </form>
  {#if r}
    <div class="text"><h3>{T.read}</h3><p class="soft">{T.readHint} <strong>{r.hidden ? T.hidden : T.shown}</strong></p></div>
    <ul>{#each r.sections as s (s.name)}<li>
      <input type="checkbox" aria-label={T.include(name(s.name))} checked={!left[s.name]} onchange={(e) => { left[s.name] = !e.currentTarget.checked; saved = false }} />
      <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
      <details><summary>{name(s.name)} <span class="small soft numbers">{bytes(new Blob([s.text]).size)}</span></summary><pre class="mono" tabindex="0" aria-label={name(s.name)}>{s.text}</pre></details>
    </li>{/each}</ul>
    <div class="row">
      <button class="button primary" disabled={!picked.length} onclick={save}>{T.save}</button>
      <a class="button" href={issue} target="_blank" rel="noopener noreferrer">{T.issue}</a>
      <span role="status" class="soft">{saved ? T.saved : picked.length ? '' : T.nothing}</span>
    </div>
    <p class="soft small text">{T.issueHint}</p>
  {/if}
</section>
<style>
  .pad { padding: 18px; } .text { max-width: 75ch; } .text h2, .text h3 { margin-bottom: 4px; }
  textarea { width: 100%; resize: vertical; }
  ul { list-style: none; margin: 0; padding: 0; border-top: 1px solid var(--line); }
  li { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 10px; padding: 9px 0; border-bottom: 1px solid var(--line); align-items: start; } li input { margin-top: 4px; }
  summary { cursor: pointer; }
  pre { max-height: 340px; margin: 8px 0 0; padding: 10px 12px; overflow: auto; background: var(--hover); border-radius: 8px; font-size: 12px; line-height: 1.5; }
</style>
