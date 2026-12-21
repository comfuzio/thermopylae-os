// Smart queues and the test of the delay under load. SPDX-License-Identifier: AGPL-3.0-or-later
import type { Link, QueueTest } from './types.ts'

/** Bytes each kind of line adds to a packet, as in internal/config/wan.go. */
export const links: Record<Link, number> = { ethernet: 38, docsis: 18, vdsl: 22, adsl: 32 }

/** What the router counts in addition to every IP packet. */
export const overhead = (link: Link, pppoe: boolean, vlan: boolean) => links[link] + (pppoe ? 8 : 0) + (vlan ? 4 : 0)

/** How much the delay grows under load, in the worse direction. */
export const added = (x: QueueTest) => Math.max(0, x.down_ms - x.idle_ms, x.up_ms - x.idle_ms)

/** Up to 30 ms more is hardly noticed in a call or a game; above 100 ms everyone notices. */
export const grade = (x: QueueTest): 'good' | 'fair' | 'bad' => (added(x) < 30 ? 'good' : added(x) < 100 ? 'fair' : 'bad')
