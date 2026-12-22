// Browser notifications: this browser signs up with the router for a push
// channel. SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../texts.ts'
import { post } from './api.ts'

interface PushInfo { key: string; channels: string[] }

/** Why this browser cannot get notifications, or '' if it can. */
export function unsupported(): string {
  if (!window.isSecureContext || !('serviceWorker' in navigator)) return t.channels.push.untrusted
  if (!('PushManager' in window) || !('Notification' in window)) return t.channels.push.noPush
  return ''
}

const registration = () => navigator.serviceWorker.register('/sw.js', { scope: '/' })

/** This browser's push subscription, if it has one. */
async function current(): Promise<PushSubscription | null> {
  if (unsupported()) return null
  const r = await navigator.serviceWorker.getRegistration('/')
  return (await r?.pushManager.getSubscription()) ?? null
}

/** The push channels this browser signed up for. */
export async function mine(): Promise<string[]> {
  const s = await current()
  if (!s) return []
  return (await post<PushInfo>('/api/alerts/push', { endpoint: s.endpoint })).channels
}

const bytes = (b64: string) => Uint8Array.from(atob(b64.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0))

/** Signs this browser up for a channel. Throws an Error with words for the person. */
export async function turnOn(channel: string) {
  const why = unsupported()
  if (why) throw new Error(why)
  if (await Notification.requestPermission() !== 'granted') throw new Error(t.channels.push.denied)
  let s: PushSubscription
  try {
    const r = await registration()
    await navigator.serviceWorker.ready
    const { key } = await post<PushInfo>('/api/alerts/push', { endpoint: '' })
    const want = bytes(key)
    const had = await r.pushManager.getSubscription()
    // A subscription made for another key of the router (it was reset) no longer works.
    const same = had?.options.applicationServerKey && new Uint8Array(had.options.applicationServerKey).every((b, i) => b === want[i])
    if (had && !same) await had.unsubscribe()
    s = had && same ? had : await r.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: want })
  } catch (e) {
    throw new Error(t.channels.push.failed(e instanceof Error ? e.message : String(e)))
  }
  const j = s.toJSON()
  await post('/api/alerts/subscribe', { channel, subscription: { endpoint: j.endpoint, keys: { p256dh: j.keys?.p256dh, auth: j.keys?.auth } } })
}

/** Takes this browser off a channel. The browser keeps its subscription for other channels. */
export async function turnOff(channel: string) {
  const s = await current()
  if (s) await post('/api/alerts/unsubscribe', { channel, endpoint: s.endpoint })
}
