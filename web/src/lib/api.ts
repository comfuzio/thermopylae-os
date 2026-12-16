// Requests to the router. SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../texts.ts'

/** The router answered, and said no. */
export class Refused extends Error {
  constructor(readonly status: number, text: string) { super(text) }
}
/** The router did not answer. */
export class Unreachable extends Error {
  constructor() { super(t.errors.unreachable) }
}

let onLogout = () => {}
export const whenLoggedOut = (f: () => void) => { onLogout = f }

export async function request<T>(method: string, path: string, body?: unknown, seconds = 60): Promise<T> {
  let r: Response
  let text: string
  try {
    r = await fetch(path, {
      method,
      signal: AbortSignal.timeout(seconds * 1000),
      ...(body === undefined ? {} : { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }),
    })
    text = await r.text()
  } catch {
    throw new Unreachable()
  }
  if (r.ok) return (text ? JSON.parse(text) : undefined) as T
  let message: string = t.errors.unexpected(r.status)
  try {
    message = JSON.parse(text).error || message
  } catch { /* not from the router's API */ }
  if (r.status === 401 && path !== '/api/login') onLogout()
  throw new Refused(r.status, message)
}

export const get = <T>(path: string, seconds?: number) => request<T>('GET', path, undefined, seconds)
export const post = <T>(path: string, body?: unknown, seconds?: number) => request<T>('POST', path, body, seconds)
export const message = (e: unknown) => (e instanceof Error ? e.message : String(e))
