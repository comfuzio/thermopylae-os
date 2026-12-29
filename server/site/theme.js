// The colours of every page: dark, light or as on the device. SPDX-License-Identifier: AGPL-3.0-or-later
// Dark if nobody chose. It runs before the page is drawn, so that nothing flashes.
'use strict'
{
  const icons = {
    auto: ['As on this device', '<rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/>'],
    light: ['Light', '<circle cx="12" cy="12" r="4"/><path d="M12 2v3M12 19v3M2 12h3M19 12h3M5 5l2 2M17 17l2 2M5 19l2-2M17 7l2-2"/>'],
    dark: ['Dark', '<path d="M20 14.5A8.5 8.5 0 0 1 9.5 4 8.5 8.5 0 1 0 20 14.5Z"/>'],
  }
  const buttons = new Map()
  // A browser may refuse to keep anything. Then the choice is only for this page.
  const stored = () => { try { return localStorage.getItem('theme') } catch { return null } }
  const show = (choice) => {
    if (choice !== 'light' && choice !== 'auto') choice = 'dark'
    document.documentElement.style.colorScheme = choice === 'auto' ? 'light dark' : choice
    for (const [name, b] of buttons) b.setAttribute('aria-pressed', String(name === choice))
  }
  const choose = (choice) => { show(choice); try { localStorage.setItem('theme', choice) } catch { /* see above */ } }
  show(stored())
  addEventListener('storage', (e) => { if (e.key === 'theme' || e.key === null) show(stored()) })
  addEventListener('pageshow', (e) => { if (e.persisted) show(stored()) })
  addEventListener('DOMContentLoaded', () => {
    const style = document.createElement('style')
    style.textContent = `#theme { display: inline-flex; align-items: center; align-self: center; }
#theme button { display: grid; place-items: center; width: 38px; height: 38px; min-height: 0; padding: 0; border: 1px solid transparent; border-radius: 8px; background: none; color: var(--soft); cursor: pointer; }
#theme button:hover { color: var(--ink); } #theme button[aria-pressed=true] { color: var(--blue); border-color: var(--line); }
#theme button:focus-visible { outline: 3px solid var(--go); outline-offset: 1px; }
#theme svg { width: 20px; height: 20px; fill: none; stroke: currentColor; stroke-width: 1.8; stroke-linecap: round; stroke-linejoin: round; }`
    document.head.append(style)
    const place = document.getElementById('theme')
    place.setAttribute('role', 'group'); place.setAttribute('aria-label', 'Colours')
    for (const [name, [title, icon]] of Object.entries(icons)) {
      const b = document.createElement('button')
      b.type = 'button'; b.title = title; b.setAttribute('aria-label', title)
      b.innerHTML = `<svg viewBox="0 0 24 24" aria-hidden="true">${icon}</svg>`
      b.addEventListener('click', () => choose(name))
      buttons.set(name, b); place.append(b)
    }
    show(stored())
  })
}
