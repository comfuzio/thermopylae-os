<script lang="ts">
  // A checkbox, radio button or switch with its text.
  let { label, hint = '', checked = $bindable(false), group = $bindable(), value, type = 'checkbox', toggle = false, disabled = false, onchange, onpick }: {
    label: string; hint?: string; checked?: boolean; group?: string; value?: string; type?: 'checkbox' | 'radio'; toggle?: boolean; disabled?: boolean; onchange?: (on: boolean) => void; onpick?: (value: string) => void } = $props()
  const id = $props.id()
  // Radio buttons of one fieldset belong together, so that the arrow keys work.
  const join = (e: HTMLInputElement) => { const f = e.closest('fieldset'); if (f) e.name = f.dataset.group ||= id }
</script>
<label class="check" class:toggle>
  {#if type === 'radio'}<input type="radio" {@attach join} checked={group === value} {value} {disabled} aria-describedby={hint ? id : undefined} onchange={() => { group = value; onpick?.(value!) }} />
  {:else}<input type="checkbox" role={toggle ? 'switch' : undefined} bind:checked {disabled} aria-describedby={hint ? id : undefined} onchange={(e) => onchange?.(e.currentTarget.checked)} />{/if}
  <span><span class="name">{label}</span>{#if hint}<span {id} class="small soft more">{hint}</span>{/if}</span>
</label>
<style>
  .check { display: flex; gap: 10px; align-items: flex-start; cursor: pointer; padding: 3px 0; }
  .check input { margin-top: 2px; }
  .more { display: block; }
  .toggle { flex-direction: row-reverse; justify-content: space-between; }
  .toggle .name { font-weight: 500; }
  .toggle input { appearance: none; width: 36px; height: 20px; border-radius: 20px; background: var(--line-strong); position: relative; cursor: pointer; transition: background 0.15s; }
  .toggle input::after { content: ''; position: absolute; inset: 2px auto 2px 2px; width: 16px; border-radius: 50%; background: #fff; transition: transform 0.15s; }
  .toggle input:checked { background: var(--accent); }
  .toggle input:checked::after { transform: translateX(16px); }
  .toggle input:disabled { opacity: 0.5; }
</style>
