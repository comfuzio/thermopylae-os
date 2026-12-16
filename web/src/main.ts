// SPDX-License-Identifier: AGPL-3.0-or-later
import { mount } from 'svelte'
import './app.css'
import './lib/theme.svelte.ts'
import App from './App.svelte'
import { app, takeLink } from './lib/app.svelte.ts'

takeLink()
mount(App, { target: document.body })
void app.begin()
