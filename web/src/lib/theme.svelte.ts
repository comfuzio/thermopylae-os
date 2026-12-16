// SPDX-License-Identifier: AGPL-3.0-or-later
export type Choice = 'auto' | 'light' | 'dark'
const dark = matchMedia('(prefers-color-scheme: dark)')

class Theme {
  choice = $state<Choice>((localStorage.getItem('theme') as Choice) || 'auto')
  system = $state(dark.matches)
  dark = $derived(this.choice === 'auto' ? this.system : this.choice === 'dark')
  constructor() {
    dark.addEventListener('change', (e) => { this.system = e.matches; this.show() })
    this.show()
  }
  set(c: Choice) { this.choice = c; localStorage.setItem('theme', c); this.show() }
  private show() { document.documentElement.dataset.theme = this.dark ? 'dark' : 'light' }
}
export const theme = new Theme()
