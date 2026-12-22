// Shows the router's alerts as notifications, also when no tab of the web
// interface is open. The router encrypts each one for this browser; the
// browser decrypts it before this runs. SPDX-License-Identifier: AGPL-3.0-or-later
self.addEventListener('push', (e) => {
  let d = {}
  try { d = e.data ? e.data.json() : {} } catch { d = { text: e.data ? e.data.text() : '' } }
  e.waitUntil(self.registration.showNotification('thermopylae-os', { body: d.text || '', icon: '/icon.svg', data: { url: d.url || '/alerts' } }))
})

self.addEventListener('notificationclick', (e) => {
  e.notification.close()
  const url = new URL(e.notification.data?.url || '/alerts', self.location.origin).href
  e.waitUntil(self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then((tabs) => {
    const tab = tabs.find((c) => new URL(c.url).origin === self.location.origin)
    return tab ? tab.navigate(url).then((c) => (c || tab).focus()) : self.clients.openWindow(url)
  }))
})
