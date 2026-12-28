// Files for IP phones and other devices, over TFTP: who may have them, and
// sending them to the router. SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../texts.ts'
import { Refused, Unreachable } from './api.ts'
import { vlans, type Draft } from './edit.ts'

export interface FileRequest { time: string; address: string; file: string; result: 'sending' | 'sent' | 'stopped' | 'missing' | 'case' | 'refused' | 'write' | 'busy' | 'failed'; bytes?: number; size?: number; other?: string; count: number }
export interface Files {
  networks: string[]; on: boolean; until?: string; running: boolean
  files: { name: string; size: number; time: string }[]; most_file: number; most_all: number; requests: FileRequest[]
}

/** Where the devices of a network find their files: nowhere, on the router, or on a server with this address. */
export function placeOf(c: Draft, name: string): string {
  if (c.tftp?.networks.includes(name)) return 'router'
  return c.networks.find((n) => n.name === name)?.dhcp?.tftp ?? ''
}
export function setPlace(c: Draft, name: string, place: string) {
  const n = c.networks.find((x) => x.name === name)!
  const now = c.tftp?.networks ?? []
  const want = vlans(c).map((x) => x.name).filter((x) => (x === name ? place === 'router' : now.includes(x)))
  if (want.length) c.tftp = { networks: want }
  else delete c.tftp
  if (!n.dhcp) return
  if (place) n.dhcp.tftp = place
  else delete n.dhcp.tftp
}
/** Files that often hold the password of a telephone line. */
export const mayHoldPasswords = (name: string) => /\.(cnf|cfg|conf|ini|xml)$/i.test(name)
export const isZip = (name: string) => /\.zip$/i.test(name)
export const pathOf = (name: string) => `/api/tftp/files/${name.split('/').map(encodeURIComponent).join('/')}`

/** Sends one file. fetch cannot tell how far it is, so this is the older way. */
export function upload(file: File, progress: (part: number) => void): Promise<void> {
  return new Promise((done, failed) => {
    const x = new XMLHttpRequest()
    x.open('PUT', pathOf(file.name))
    x.upload.onprogress = (e) => progress(e.total ? e.loaded / e.total : 1)
    x.onerror = () => failed(new Unreachable())
    x.onload = () => {
      if (x.status < 300) return done()
      let message: string = t.errors.unexpected(x.status)
      try { message = JSON.parse(x.responseText).error || message } catch { /* not from the router's API */ }
      failed(new Refused(x.status, message))
    }
    x.send(file)
  })
}
