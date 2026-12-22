<script lang="ts">
  // The optional AI assistant: its provider, and questions. What would leave the
  // router is shown before it does, and a proposal only becomes the draft.
  import { get, message, post } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { blocked, readable, size } from '../lib/assistant.ts'
  import { complete } from '../lib/edit.ts'
  import type { Assistant, AssistantAnswer, AssistantPreview, Proposal } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Check from '../ui/Check.svelte'
  import Field from '../ui/Field.svelte'
  import Page from '../ui/Page.svelte'

  let a = $state<Assistant | null>(null), problem = $state(''), busy = $state(false), saved = $state(false)
  // The form, apart from what is stored until Save.
  let provider = $state(''), model = $state(''), url = $state(''), key = $state(''), on = $state(false)
  let models = $state<string[]>([])
  let question = $state(''), devices = $state(false)
  let preview = $state.raw<AssistantPreview | null>(null)
  let talk = $state.raw<{ question: string; answer: AssistantAnswer }[]>([])
  let adopted = $state(false)

  const chosen = $derived(a?.providers.find((p) => p.id === provider))
  const hasKey = $derived(!!a?.keys.includes(provider))

  function fill(s: Assistant) {
    a = s
    provider = s.provider || s.providers[0]!.id
    model = s.model || (s.providers.find((p) => p.id === provider)?.model ?? '')
    url = s.url ?? ''
    on = s.on
    key = ''
  }
  async function act(f: () => Promise<void>) {
    problem = ''
    saved = false
    busy = true
    try { await f() } catch (e) { problem = message(e) }
    busy = false
  }
  $effect(() => { void act(async () => fill(await get<Assistant>('/api/assistant', 30))) })

  function pick(id: string) {
    provider = id
    model = a?.providers.find((p) => p.id === id)?.model ?? ''
    models = []
    on = false
  }
  const store = (extra: { forget?: boolean; on?: boolean } = {}) => post<Assistant>('/api/assistant/settings', { on, provider, model, url, key, forget: false, ...extra })
  const save = () => act(async () => { fill(await store()); saved = true; preview = null })
  const forget = () => { if (confirm(t.assistant.forgetAsk)) void act(async () => { on = false; fill(await store({ forget: true })) }) }
  // The list comes from the provider, with the key as stored: so store first.
  const list = () => act(async () => {
    if (key || provider !== a!.provider || url !== (a!.url ?? '')) {
      const keep = { provider, model, url }
      fill(await store({ on: a!.on && provider === a!.provider && !!model }))
      ;({ provider, model, url } = keep)
    }
    models = await post<string[]>('/api/assistant/models', undefined, 120)
    if (!models.length) problem = t.assistant.noModels
  })

  const prepare = () => act(async () => { preview = await post<AssistantPreview>('/api/assistant/preview', { question, devices }) })
  const send = () => act(async () => {
    const asked = question
    const answer = await post<AssistantAnswer>('/api/assistant/ask', { id: preview!.id }, 400)
    preview = null
    question = ''
    talk = [...talk, { question: asked, answer }]
  })
  function adopt(p: Proposal) {
    if (blocked(p, app.gen) || !p.config) return
    if (app.dirty && !confirm(t.assistant.replaceAsk)) return
    app.draft = complete(p.config)
    adopted = true
  }
</script>
<Page title={t.assistant.title} intro={t.assistant.intro}>
  {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
  {#if !a}{#if !problem}<p class="empty" role="status">{t.loading}</p>{/if}
  {:else}
    <form class="card pad stack" aria-label={t.assistant.setup} onsubmit={(e) => { e.preventDefault(); void save() }}>
      <div><h2>{t.assistant.setup}</h2><p class="soft">{t.assistant.setupHint}</p></div>
      <fieldset class="stack tight">
        <legend class="sr">{t.assistant.setup}</legend>
        {#each a.providers as p (p.id)}
          <div class="row wrap"><Check type="radio" label={p.name} value={p.id} group={provider} onpick={pick} />
            {#if p.local}<span class="tag blue">{t.assistant.local}</span>{:else if p.eu}<span class="tag blue">{t.assistant.eu}</span>{/if}</div>
        {/each}
      </fieldset>
      {#if chosen?.local}
        <Field label={t.assistant.url} hint={t.assistant.urlHint}>{#snippet children(x)}<input {...x} class="mono" bind:value={url} spellcheck="false" autocomplete="off" placeholder="http://192.168.1.20:11434/v1" />{/snippet}</Field>
      {/if}
      {#if chosen?.key || chosen?.local}
        <Field label={t.assistant.key} hint={hasKey ? t.assistant.keyStored : t.assistant.keyHint(chosen.where)}>{#snippet children(x)}<input {...x} type="password" class="mono" bind:value={key} spellcheck="false" autocomplete="off" />{/snippet}</Field>
      {/if}
      <Field label={t.assistant.model} hint={t.assistant.modelHint}>{#snippet children(x)}<input {...x} class="mono" bind:value={model} list="assistant-models" spellcheck="false" autocomplete="off" />{/snippet}</Field>
      <datalist id="assistant-models">{#each models as m (m)}<option value={m}></option>{/each}</datalist>
      <Check toggle label={t.assistant.turnOn} hint={t.assistant.turnOnHint} bind:checked={on} />
      <div class="row wrap">
        <button class="button primary" disabled={busy}>{t.assistant.save}</button>
        <button type="button" class="button" disabled={busy || (!hasKey && !key && !chosen?.local)} onclick={list}>{t.assistant.models}</button>
        {#if hasKey}<button type="button" class="button danger" disabled={busy} onclick={forget}>{t.assistant.forget}</button>{/if}
        {#if saved}<span class="soft" role="status">{t.assistant.saved}</span>{/if}
      </div>
    </form>

    {#each talk as x, i (i)}
      <section class="card pad stack" aria-label="{t.assistant.answer} {i + 1}">
        <p class="said"><strong>{t.assistant.you}:</strong> {x.question}</p>
        <p class="said"><strong>{t.assistant.answer}:</strong> {x.answer.text}</p>
        {#if x.answer.proposal}{@const p = x.answer.proposal}{@const why = blocked(p, app.gen)}
          <div class="proposal stack tight">
            <h3>{t.assistant.proposal}: {p.title}</h3>
            <p>{p.explanation}</p>
            {#if p.problem}<p class="note warn" role="status">{p.problem}</p>{/if}
            {#if why}<p class="soft small">{why}</p>
            {:else}<div><button class="button primary" onclick={() => adopt(p)}>{t.assistant.review}</button><p class="soft small">{t.assistant.reviewHint}</p></div>{/if}
          </div>
        {/if}
      </section>
    {/each}
    {#if adopted && app.dirty}<p class="note" role="status">{t.assistant.adopted}</p>{/if}

    {#if a.on}
      {#if preview}
        <section class="card pad stack" aria-label={t.assistant.leaves(preview.provider)}>
          <div><h2>{t.assistant.leaves(preview.provider)}</h2><p class="soft">{t.assistant.leavesHint}</p>
            <p class="small">{preview.eu ? t.assistant.euNote : t.assistant.outsideNote} {size(preview)}.</p></div>
          <pre class="mono" aria-label="Request">{preview.request.method} {preview.request.url}
{#each Object.entries(preview.request.header) as [k, v] (k)}{k}: {v}
{/each}
{readable(preview.request.body)}</pre>
          <div class="row wrap">
            <button class="button primary" disabled={busy} onclick={send}>{busy ? t.assistant.sending : t.assistant.send}</button>
            <button class="button" disabled={busy} onclick={() => { preview = null }}>{t.assistant.cancel}</button>
          </div>
        </section>
      {:else}
        <form class="card pad stack" aria-label={t.assistant.ask} onsubmit={(e) => { e.preventDefault(); void prepare() }}>
          <h2>{t.assistant.ask}</h2>
          <Field label={t.assistant.question} hint={t.assistant.questionHint}>{#snippet children(x)}<textarea {...x} class="plain" rows="3" bind:value={question} maxlength="4000"></textarea>{/snippet}</Field>
          <Check label={t.assistant.devices} hint={t.assistant.devicesHint} bind:checked={devices} />
          <div><button class="button primary" disabled={busy || !question.trim()}>{busy ? t.assistant.preparing : t.assistant.prepare}</button></div>
        </form>
      {/if}
    {/if}
  {/if}
</Page>
<style>
  .pad { padding: 18px; }
  .tight { gap: 4px; }
  fieldset { border: 0; margin: 0; padding: 0; }
  .sr { position: absolute; left: -9999px; }
  .wrap { flex-wrap: wrap; gap: 8px; }
  pre { margin: 0; padding: 12px; border-radius: 8px; background: var(--hover); white-space: pre-wrap; overflow-wrap: anywhere; max-height: 420px; overflow: auto; }
  .said { margin: 0; white-space: pre-wrap; }
  .proposal { padding: 12px; border: 1px solid var(--line); border-radius: 8px; }
  h3 { margin: 0; font-size: 15px; }
  textarea.plain { font-family: inherit; font-size: inherit; }
</style>
