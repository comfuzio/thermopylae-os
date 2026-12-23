// The assistant's side of the page, without the page. SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../texts.ts'
import type { AssistantPreview, Proposal } from './types.ts'

/** The size of what would leave the router, in words. */
export function size(p: AssistantPreview): string {
  const n = new TextEncoder().encode(p.request.body).length
  return n < 1024 ? `${n} bytes` : `${Math.round(n / 1024)} KB`
}

/** The body as it is sent, or broken into lines if it is JSON: the same text, easier to read. */
export function readable(body: string): string {
  try {
    return JSON.stringify(JSON.parse(body), null, 2)
  } catch {
    return body
  }
}

/** Why a proposal cannot become the draft, or '' if it can. */
export function blocked(p: Proposal, gen: number): string {
  if (!p.config) return t.assistant.unusable
  if (p.gen !== gen) return t.assistant.outdated
  return ''
}
