# Translations of the web interface

Every text is in [`../texts.ts`](../texts.ts), in English. A translation is one file here, named after the [code of the language](https://en.wikipedia.org/wiki/List_of_ISO_639_language_codes): `de.ts` for German, `fr.ts` for French.

```ts
// SPDX-License-Identifier: AGPL-3.0-or-later
import type { Translation } from '../lib/language.ts'

export default {
  loading: 'Wird geladen …',
  nav: { devices: 'Geräte', unread: (n) => `${n} neu` },
} satisfies Translation
```

- **Begin small.** What you leave out stays in English, so a file with only the menu already works. The menus and the login page are a good start.
- Keep the names on the left as they are, and translate only what is on the right. Where the English text is a function, write a function too: this is how a language gets its own plurals.
- Nothing else needs to change. The language appears by itself on the login page and in Settings → System.
- Write as you would explain it to a friend, in short sentences. Leave names such as WireGuard, DHCP and DNS.

See your work with a pretend router, no real one needed: `npm ci`, then `npm run dev` in `web/`. Before you send it, `npm run check` finds misspelled names on the left.

Messages that come from the router itself, such as the reason why a setting was refused, are still in English only.
