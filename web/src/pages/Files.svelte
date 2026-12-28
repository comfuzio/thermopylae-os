<script lang="ts">
  // Files for IP phones and other devices, over TFTP. SPDX-License-Identifier: AGPL-3.0-or-later
  import { app } from '../lib/app.svelte.ts'
  import { message, post, request } from '../lib/api.ts'
  import { vlans } from '../lib/edit.ts'
  import { isZip, mayHoldPasswords, pathOf, placeOf, setPlace, upload, type Files } from '../lib/files.ts'
  import { ago, bytes, exact } from '../lib/format.ts'
  import { parseIP } from '../lib/ip.ts'
  import { Poll } from '../lib/poll.svelte.ts'
  import type { Network } from '../lib/types.ts'
  import { t } from '../texts.ts'
  import Check from '../ui/Check.svelte'
  import Dialog from '../ui/Dialog.svelte'
  import Page from '../ui/Page.svelte'
  const T = t.files
  const d = $derived(app.draft!)
  const poll = new Poll<Files>(() => '/api/tftp')
  $effect(() => { void app.status?.gen; return poll.watch(3) })
  const s = $derived(poll.value)

  // The address of another server, while it is typed.
  let typed = $state<Record<string, string>>({}), errors = $state<Record<string, string>>({})
  const choice = (n: Network) => (n.name in typed ? 'other' : ['', 'router'].includes(placeOf(d, n.name)) ? placeOf(d, n.name) : 'other')
  function choose(n: Network, to: string) {
    delete errors[n.name]
    if (to === 'other') { typed[n.name] = ''; return }
    delete typed[n.name]
    setPlace(d, n.name, to)
  }
  function address(n: Network, text: string) {
    typed[n.name] = text
    if (parseIP(text.trim()) === null) { errors[n.name] = t.errors.ip; return }
    delete errors[n.name]; delete typed[n.name]
    setPlace(d, n.name, text.trim())
  }

  let time = $state('60'), problem = $state(''), said = $state(''), busy = $state(false)
  let sending = $state<{ name: string; part: number } | null>(null), clearing = $state(false), over = $state(false)
  async function act(f: () => Promise<unknown>) {
    problem = ''; said = ''; busy = true
    try { await f() } catch (e) { problem = message(e) }
    busy = false
    await poll.load()
  }
  const turn = (on: boolean) => act(() => post('/api/tftp', { on, minutes: on ? Number(time) : 0 }))
  const take = (list: FileList | null | undefined) => {
    const files = [...(list ?? [])] // before the browser empties it
    if (!files.length || busy) return
    void act(async () => {
      try {
        for (const f of files) {
          if (f.size > (s?.most_file ?? Infinity)) throw new Error(T.tooLarge(f.name, bytes(s!.most_file)))
          sending = { name: f.name, part: 0 }
          await upload(f, (part) => (sending = { name: f.name, part }))
        }
      } finally { sending = null }
    })
  }
  const unzip = (name: string) => act(async () => { said = T.unzipped((await post<{ files: number }>('/api/tftp/unzip', { name }, 900)).files) })
  const used = $derived(s?.files.reduce((n, f) => n + f.size, 0) ?? 0)
  const secrets = $derived(s?.files.some((f) => mayHoldPasswords(f.name)))
  const device = (a: string) => app.clients.find((c) => c.ip === a)?.hostname
</script>
<Page title={T.title} intro={T.intro}>
  {#if problem}<p class="note bad" role="alert">{problem}</p>{/if}
  {#if said}<p class="note" role="status">{said}</p>{/if}
  <details class="card pad" open={!d.tftp}><summary><h2>{T.how}</h2></summary><ol>{#each T.steps as x (x)}<li>{x}</li>{/each}</ol></details>

  <section class="card pad stack" aria-labelledby="where"><div><h2 id="where">{T.where}</h2><p class="soft small">{T.whereHint}</p></div>
    {#each vlans(d) as n (n.name)}
      <div class="net"><label for="f-{n.name}">{n.name}</label>
        <select id="f-{n.name}" value={choice(n)} onchange={(e) => choose(n, e.currentTarget.value)}>
          <option value="">{T.places.none}</option><option value="router">{T.places.router}</option>
          {#if n.dhcp}<option value="other">{T.places.other}</option>{/if}
        </select>
        {#if choice(n) === 'other'}<input aria-label={T.server(n.name)} placeholder="10.0.10.5" value={typed[n.name] ?? placeOf(d, n.name)} aria-invalid={!!errors[n.name]} onchange={(e) => address(n, e.currentTarget.value)} />{/if}
        {#if errors[n.name]}<p class="bad small" role="alert">{errors[n.name]}</p>{/if}
        {#if choice(n) === 'router' && !n.dhcp}<p class="soft small wide">{T.noDHCP(n.name, n.address.split('/')[0]!)}</p>{/if}
      </div>
    {/each}
  </section>

  <section class="card pad stack" aria-labelledby="state"><h2 id="state">{T.state}</h2>
    {#if !s}<p class="soft">{poll.failed ? t.errors.unreachable : '…'}</p>
    {:else if !s.networks.length}<p class="soft">{T.noNetwork}</p>
    {:else if s.on}
      <p role="status"><span class="state"><span class="dot" class:up={s.running} class:down={!s.running}></span>{s.running ? T.on(s.networks.join(', ')) : T.broken}</span>
        <span class="soft">{s.until ? T.until(exact(s.until)) : T.always}</span></p>
      <div><button class="button" disabled={busy} onclick={() => turn(false)}>{T.turnOff}</button></div>
    {:else}
      <fieldset><legend>{T.howLong}</legend>
        {#each Object.entries(T.times) as [v, [label, hint]] (v)}<Check type="radio" {label} {hint} value={v} bind:group={time} />{/each}</fieldset>
      <div><button class="button primary" disabled={busy} onclick={() => turn(true)}>{T.turnOn}</button></div>
    {/if}
  </section>

  <section class="stack" aria-labelledby="list"><div class="spread"><div><h2 id="list">{T.files}</h2>{#if s}<p class="soft small">{T.used(bytes(used), bytes(s.most_all), bytes(s.most_file))}</p>{/if}</div>
      {#if s?.files.length}<button class="button danger" disabled={busy} onclick={() => (clearing = true)}>{T.clear}</button>{/if}</div>
    <div class="card drop" class:over role="group" aria-label={T.files} ondragover={(e) => { e.preventDefault(); over = true }} ondragleave={() => (over = false)}
      ondrop={(e) => { e.preventDefault(); over = false; take(e.dataTransfer?.files) }}>
      {#if sending}<p role="status">{T.sending(sending.name, Math.floor(sending.part * 100))}</p><progress value={sending.part} aria-label={sending.name}></progress>
      {:else}<label class="button">{T.add}<input type="file" multiple class="hidden" disabled={busy} onchange={(e) => { take(e.currentTarget.files); e.currentTarget.value = '' }} /></label><p class="soft small">{T.drop}</p>{/if}
    </div>
    {#if secrets}<p class="note warn">{T.secrets}</p>{/if}
    {#if s?.files.length}<div class="card"><table class="table"><thead><tr><th>{T.name}</th><th>{T.size}</th><th>{T.stored}</th><th></th></tr></thead>
      <tbody>{#each s.files as f (f.name)}<tr><td class="mono">{f.name}</td><td data-label={T.size} class="numbers">{bytes(f.size)}</td><td data-label={T.stored} title={exact(f.time)}>{ago(f.time)}</td>
        <td><div class="row end">{#if isZip(f.name)}<button class="button" disabled={busy} aria-label={T.unzipOne(f.name)} onclick={() => unzip(f.name)}>{T.unzip}</button>{/if}<button class="button danger" disabled={busy} aria-label={T.removeOne(f.name)} onclick={() => act(() => request('DELETE', pathOf(f.name)))}>{t.act.remove}</button></div></td></tr>{/each}</tbody></table></div>{/if}
  </section>

  <section class="stack" aria-labelledby="asked"><div><h2 id="asked">{T.asked}</h2><p class="soft small">{T.askedHint}</p></div>
    <div class="card">{#if s?.requests.length}<table class="table"><thead><tr><th>{T.device}</th><th>{T.file}</th><th>{T.result}</th><th>{T.time}</th></tr></thead>
      <tbody>{#each s.requests.slice(0, 50) as r, i (i)}<tr><td>{device(r.address) || r.address}{#if device(r.address)}<span class="soft small block">{r.address}</span>{/if}</td><td data-label={T.file} class="mono">{r.file}</td>
        <td data-label={T.result}><div><span class={r.result === 'sent' ? 'good' : r.result === 'sending' ? '' : 'bad'}>{r.result === 'sending' ? T.part(r.size ? Math.floor(((r.bytes ?? 0) * 100) / r.size) : 0) : T.results[r.result]}</span>
          {#if r.other}<span class="soft small block">{T.other(r.other)}</span>{/if}</div></td>
        <td data-label={T.time} title={exact(r.time)}><div>{ago(r.time)}{#if r.count > 1}<span class="soft small block">{T.times_(r.count)}</span>{/if}</div></td></tr>{/each}</tbody></table>
      {:else}<p class="empty">{T.nobody}</p>{/if}</div>
  </section>
  <section class="card pad stack" aria-labelledby="know"><h2 id="know">{T.know}</h2><ul>{#each T.notes as n (n)}<li>{n}</li>{/each}</ul></section>
</Page>
{#if clearing}
  <Dialog title={T.clear} onclose={() => (clearing = false)}><p>{T.clearAsk}</p>
    {#snippet footer()}<button class="button" onclick={() => (clearing = false)}>{t.act.cancel}</button><button class="button danger" onclick={() => { clearing = false; void act(() => request('DELETE', '/api/tftp/files')) }}>{T.clear}</button>{/snippet}
  </Dialog>
{/if}
<style>
  .pad { padding: 18px; } ul, ol { margin: 0; padding-left: 20px; display: grid; gap: 6px; } ol { margin-top: 12px; } legend { font-weight: 500; padding: 0; margin-bottom: 4px; }
  summary { cursor: pointer; } summary h2 { display: inline; } .block { display: block; } .end { justify-content: flex-end; }
  .net { display: grid; grid-template-columns: minmax(80px, 140px) minmax(0, 260px) minmax(0, 180px); gap: 6px 12px; align-items: center; } .net label { font-weight: 500; overflow-wrap: anywhere; } .net p { grid-column: 2 / -1; margin: 0; }
  .drop { padding: 22px 16px; display: grid; gap: 8px; justify-items: center; text-align: center; border-style: dashed; } .drop p { margin: 0; overflow-wrap: anywhere; } .over { border-color: var(--accent); background: var(--accent-soft); } progress { width: min(320px, 100%); }
  @media (max-width: 640px) { .net { grid-template-columns: 1fr; } .net p { grid-column: 1; } }
</style>
