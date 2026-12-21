<script lang="ts">
  // The draft's way to the router: review, apply, count down, keep or undo.
  import { message, post, Refused } from '../lib/api.ts'
  import { app } from '../lib/app.svelte.ts'
  import { NOTHING, type Saved } from '../lib/commit.ts'
  import { impact } from '../lib/diff.ts'
  import type { Draft } from '../lib/edit.ts'
  import { t } from '../texts.ts'
  import Dialog from './Dialog.svelte'
  import Icon from './Icon.svelte'

  let reviewing = $state(false), discarding = $state(false)
  let plan = $state.raw<Saved | null>(null)
  let problems = $state<string[] | null>(null) // null: still checking
  let seconds = $state(60), copied = $state(false)
  const result = $derived(reviewing && app.base && app.draft ? impact(app.base, app.draft, location.hostname, app.me) : null)
  const times = [60, 120, 300, 600]
  const link = (moves: string, nonce: string) => `https://${moves}/#confirm=${nonce}`

  async function review() {
    reviewing = true
    copied = false
    plan = problems = null
    seconds = impact(app.base!, app.draft!, location.hostname, app.me).seconds
    try {
      // The router knows every rule, so it decides, and we only show what it says.
      const [p] = await Promise.all([app.plan(), post('/api/config/check', { config: $state.snapshot(app.draft) as Draft })])
      plan = p
      problems = []
    } catch (e) {
      problems = message(e).split('\n')
      if (e instanceof Refused && e.status === 401) reviewing = false
    }
  }
  function apply() {
    const moves = result?.moves ?? null
    reviewing = false
    app.apply({ ...plan!, seconds, moves })
  }
  async function copy(text: string) {
    try { await navigator.clipboard.writeText(text); copied = true } catch { /* it can be selected by hand */ }
  }

  const c = $derived(app.change)
  let clock = $state(Date.now())
  $effect(() => {
    if (c.phase === 'idle') return
    const timer = setInterval(() => (clock = Date.now()), 250)
    return () => clearInterval(timer)
  })
  const left = $derived(Math.max(0, Math.ceil((c.deadline - Math.max(clock, 0)) / 1000)))
  const late = $derived(c.phase === 'waiting' && left === 0)
  const stuck = $derived(c.phase === 'waiting' && clock - c.deadline > 20_000)
  const part = $derived(c.seconds ? Math.min(1, left / c.seconds) : Math.min(1, left / 300))
  const why = $derived(
    c.reason === 'undone by the administrator' ? t.apply.asked
    : c.reason === 'not confirmed in time' ? (c.lost && !c.moves ? t.apply.cut : t.apply.timeout)
    : t.apply.because(c.reason))
  const close = () => app.commit.close()
  /** The router itself still answers, but no way to the internet works. */
  const offline = $derived(c.reachable && !!app.status?.lines.some((l) => l.role === 'internet') && !app.status.lines.some((l) => l.role === 'internet' && l.state === 'up'))
</script>

{#if app.dirty && c.phase === 'idle'}
  <div class="bar" role="region" aria-label={t.apply.notApplied}>
    <span><strong>{t.apply.count(Math.max(1, app.lines.length))}</strong> <span class="soft">{t.apply.notApplied}</span></span>
    <span class="row">
      <button class="button plain" onclick={() => (discarding = true)}>{t.apply.discard}</button>
      <button class="button primary" disabled={!!app.status?.pending || app.stale} onclick={review}>{t.apply.review}</button>
    </span>
  </div>
{/if}

{#if discarding}
  <Dialog title={t.apply.discard} onclose={() => (discarding = false)}>
    <p>{t.apply.discardAsk}</p>
    {#snippet footer()}
      <button class="button" onclick={() => (discarding = false)}>{t.act.cancel}</button>
      <button class="button danger" onclick={() => { app.discard(); discarding = false }}>{t.apply.discard}</button>
    {/snippet}
  </Dialog>
{/if}

{#if reviewing && result}
  <Dialog title={t.apply.title} onclose={() => (reviewing = false)}>
    <ul class="lines">
      {#each app.lines as l, i (i)}<li><span class="kind {l.kind}">{t.diff.kinds[l.kind]}</span><span>{l.text}</span></li>{/each}
    </ul>
    {#if result.moves}
      <div class="note warn stack moves">
        <p><strong>{t.apply.moves(result.moves)}</strong></p>
        <ol>{#each t.apply.movesSteps as s (s)}<li>{s}</li>{/each}</ol>
        {#if plan}<div><label class="small" for="move-link">{t.apply.movesLink}</label>
          <div class="copy"><input id="move-link" class="mono" readonly value={link(result.moves, plan.nonce)} onfocus={(e) => e.currentTarget.select()} /><button class="button" onclick={() => copy(link(result.moves!, plan!.nonce))}>{copied ? t.apply.copied : t.apply.copy}</button></div></div>{/if}
      </div>
    {:else if result.risky}<p class="note warn">{t.apply.risky}</p>{/if}
    {#if result.resets}<p class="note warn">{t.apply.resets}</p>{/if}
    {#if problems === null}<p class="soft" role="status">{t.apply.checking}</p>
    {:else if problems.length}
      <div class="note bad" role="alert"><p><strong>{t.apply.problems}</strong></p><ul class="problems">{#each problems as p, i (i)}<li>{p}</li>{/each}</ul></div>
    {:else}
      <div class="spread"><label for="time">{t.apply.time}</label><select id="time" class="time" bind:value={seconds}>{#each times as n (n)}<option value={n}>{t.apply.minutes(n)}</option>{/each}</select></div>
      <p class="soft small">{t.apply.safe(t.apply.minutes(seconds))}</p>
    {/if}
    {#snippet footer()}
      <button class="button" onclick={() => (reviewing = false)}>{t.act.cancel}</button>
      <button class="button primary" disabled={!plan || !!problems?.length} onclick={apply}>{t.apply.go}</button>
    {/snippet}
  </Dialog>
{/if}

{#if c.phase === 'sending'}
  <Dialog title={t.apply.sending} locked onclose={close}>
    <div class="center" role="status"><div class="spin"></div><p>{c.reachable ? t.apply.sendingText : t.apply.sendingLost}</p>{#if !c.reachable && !c.moves}<p class="small soft">{t.apply.unreachableHint}</p>{/if}</div>
    {#if c.moves}<p class="note warn">{t.apply.moved}<br /><a href={link(c.moves, c.nonce)} target="_blank" rel="noopener">https://{c.moves}</a></p>{/if}
  </Dialog>
{:else if c.phase === 'waiting' || c.phase === 'confirming' || c.phase === 'undoing'}
  <Dialog title={t.apply.waiting} locked onclose={close}>
    <div class="center">
      <div class="count">
        <svg viewBox="0 0 120 120" aria-hidden="true"><circle cx="60" cy="60" r="54" class="track" /><circle cx="60" cy="60" r="54" class="run" class:low={left <= 10} pathLength="1" stroke-dasharray="1" stroke-dashoffset={1 - part} /></svg>
        <div><span class="big numbers" role="timer">{left}</span><span class="small soft">{t.apply.left}</span></div>
      </div>
      {#if late}<p role="status">{stuck && !c.reachable ? t.apply.stuck : t.apply.late}</p>
        {#if c.moves}<p class="soft">{t.apply.movedLate}</p>{/if}
      {:else}
        <p>{t.apply.waitingText}</p>
        <p role="status" class="state wrap" class:good={c.proven} class:warn={!c.reachable}>
          <Icon name={c.proven ? 'check' : c.reachable ? 'info' : 'warning'} size={18} />
          {c.proven ? t.apply.reachable : c.reachable ? t.apply.testing : t.apply.unreachable}</p>
        {#if offline}<p class="note warn" role="status">{t.apply.offline}</p>{/if}
        {#if c.moves}<p class="note warn">{t.apply.moved}<br /><a href={link(c.moves, c.nonce)} target="_blank" rel="noopener">https://{c.moves}</a></p>
        {:else if !c.reachable}<p class="small soft">{t.apply.unreachableHint}</p>{/if}
      {/if}
      {#if c.error}<p class="bad" role="alert">{c.error}</p>{/if}
    </div>
    {#snippet footer()}
      <button class="button wide" disabled={c.phase !== 'waiting' || !c.reachable || late} onclick={() => app.commit.undo()}>{c.phase === 'undoing' ? t.apply.undoing : t.apply.undo}</button>
      <button class="button primary wide" disabled={c.phase !== 'waiting' || !c.proven || late} onclick={() => app.commit.keep()}>{c.phase === 'confirming' ? t.apply.keeping : t.apply.keep}</button>
    {/snippet}
  </Dialog>
{:else if c.phase === 'kept' || c.phase === 'undone' || c.phase === 'refused'}
  <Dialog title={c.code === NOTHING ? t.apply.nothingTitle : t.apply[c.phase]} onclose={close}>
    <div class="row outcome"><span class={c.phase === 'kept' ? 'good' : 'warn'}><Icon name={c.phase === 'kept' ? 'check' : 'warning'} size={28} /></span>
      <div class="text" role="status">
        {#if c.phase === 'kept'}<p>{t.apply.keptText}</p>
        {:else if c.phase === 'undone'}<p>{why}</p>{#if app.dirty}<p class="soft">{t.apply.stillThere}</p>{/if}
        {:else}{#each (c.error || (c.code === NOTHING ? t.apply.nothing : t.apply.never)).split('\n') as line, i (i)}<p>{line}</p>{/each}{/if}
      </div></div>
    {#snippet footer()}
      {#if c.phase === 'refused' && c.code === 409 && app.outdated}<button class="button" onclick={() => { close(); void app.load() }}>{t.banner.reload}</button>{/if}
      <button class="button primary" onclick={close}>{t.act.close}</button>
    {/snippet}
  </Dialog>
{/if}
<style>
  .bar { position: fixed; z-index: 4; left: calc(50% + 38px); bottom: 20px; transform: translateX(-50%); display: flex; align-items: center; justify-content: space-between; gap: 24px; width: min(560px, calc(100vw - 110px)); padding: 10px 12px 10px 18px; background: var(--raised); border: 1px solid var(--line-strong); border-radius: 12px; box-shadow: var(--shadow); }
  .lines { list-style: none; display: grid; gap: 8px; }
  .lines li { display: grid; grid-template-columns: 70px 1fr; gap: 8px; overflow-wrap: anywhere; }
  .kind { font-size: 12px; line-height: 21px; color: var(--accent); } .kind.add { color: var(--good); } .kind.remove { color: var(--bad); }
  .moves { gap: 10px; } .moves ol, .problems { padding-left: 20px; }
  .copy { display: flex; gap: 6px; margin-top: 4px; }
  .time { width: auto; }
  .center { display: grid; justify-items: center; gap: 12px; text-align: center; }
  .wrap { white-space: normal; text-align: left; }
  .count { position: relative; width: 150px; height: 150px; display: grid; place-items: center; }
  .count svg { position: absolute; inset: 0; transform: rotate(-90deg); }
  .count div { display: grid; justify-items: center; }
  .big { font-size: 46px; font-weight: 600; line-height: 1; }
  circle { fill: none; stroke-width: 7; } .track { stroke: var(--line); } .run { stroke: var(--accent); transition: stroke-dashoffset 0.3s linear; } .run.low { stroke: var(--bad-fill); }
  .spin { width: 40px; height: 40px; border: 4px solid var(--line); border-top-color: var(--accent); border-radius: 50%; animation: spin 0.9s linear infinite; }
  @keyframes spin { to { transform: rotate(1turn); } }
  .outcome { flex-wrap: nowrap; align-items: flex-start; } .outcome .text { display: grid; gap: 6px; }
  @media (max-width: 640px) {
    .bar { left: 12px; right: 12px; bottom: calc(72px + env(safe-area-inset-bottom)); transform: none; width: auto; gap: 8px; }
    .bar .row { gap: 4px; flex-wrap: nowrap; }
    .wide { flex: 1; min-height: 48px; }
  }
</style>
