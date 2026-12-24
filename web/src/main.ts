// SPDX-License-Identifier: AGPL-3.0-or-later
import { mount } from 'svelte'
import './app.css'
import './lib/theme.svelte.ts'
import { speak } from './lib/language.ts'

await speak()
const [{ default: App }, { app, takeLink }] = await Promise.all([import('./App.svelte'), import('./lib/app.svelte.ts')])
takeLink()
mount(App, { target: document.body })
void app.begin()
