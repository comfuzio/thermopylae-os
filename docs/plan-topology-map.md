# Plan: a map of your network

**Status: a plan for v0.2.2, with the parts below.** This document is the plan the pull request shows first; the page is then built on the same branch. Figures marked *measured* are from the Intel N100 router with 8 GB; the rest are counted from the data the router already keeps.

A new page, **Map**, draws your whole network on one picture: the internet connections at the top, the router in the middle, then your networks (with their VLANs) and your VPNs, and the devices inside each. Lines between them show how much traffic flows **now**, and a slider goes back through the **last 24 hours**. The layout and the flow feel like a network map people know, but every shape, icon and line is drawn here.

## What it shows

- **Internet connections**: one node for each WAN, up or down, with its traffic now.
- **The router** in the centre, with how busy it is (processor and memory, which the router already measures).
- **Ports**: which cable or SFP carries which network, from the configuration.
- **Networks and VLANs**: one node each, its address range and VLAN number, and how much its devices use.
- **VPNs**: the router's own WireGuard servers, and the tunnels it dials out through (Tailscale, NetBird, ZeroTier, WireGuard, the VPN client), each with the devices in it.
- **Devices**: inside their network or VPN, the busy ones larger, the quiet ones small. A network with many devices shows a few by name and the rest as a group; open it to see all.

## Where the numbers come from

The router **already** counts how much each device exchanges, in `internal/traffic`: the last 24 hours in 5-minute steps, and sums of the days before. It keeps **only how much, never with whom** — the destination of a connection is never stored. That is exactly what this page needs, so the map reuses it and adds no new counting.

- **Per network and per device, over 24 hours**: rolled up from the existing per-device ring (a device belongs to a network by its address, as the Devices page already shows). This drives the slider.
- **Internet, over 24 hours**: the sum of what all devices exchanged with the outside. This is the line between the router and the internet.
- **Per WAN and per VPN, now**: read live from the interface counters, the same ones the dashboard and the status use.

### One honest limit

The per-device counter does not record *which* WAN or *which* VPN carried the traffic (that would come close to recording with whom a device talks). So:

- The **internet↔router** line has a full 24-hour history (the sum of devices); the **individual WAN** nodes show their traffic **now** only.
- **VPN** lines show traffic **now**; their 24-hour history is not split out today.

Two ways to get full per-WAN and per-VPN history, for the owner to choose (see [Questions](#questions)):

- **(a) Keep it as above** — reuse only what is already collected. *Recommended.*
- **(b) Add a small per-interface ring**: up to ~16 interfaces × 288 steps × (down, up) ≈ **74 KB of memory** and a few KB in `statistics.json.gz`. Still only how much, never with whom.

## What is stored

**Nothing new**, for choice (a). The map reads the per-device ring that is already saved in `statistics.json.gz` every 15 minutes and kept for `statistics_days` (default 7). Choice (b) would add the small per-interface ring above.

## How much memory

- The existing ring is already in memory: at most 288 steps × 500 devices, about **6–9 MB** worst case, and far less in a home. The map adds nothing to it.
- The API rolls the ring up to **per network** on each request: about 10 networks × 288 steps × (down, up) ≈ **under 50 KB** of JSON, sent once. The browser holds this plus the device list.
- The page itself is SVG the browser draws; no image files are loaded.

## What it costs the processor

- **No continuous cost**: the counting already happens for the Devices and Dashboard pages. The map starts nothing new in the background for choice (a).
- **Per request**: rolling up the ring is a walk over at most ~144,000 small entries, a few milliseconds worst case, once when the page opens and when it refreshes (every few seconds, like the dashboard). Drawing is done in the browser.

## Privacy

The map shows **how much**, never **with whom**. It inherits the traffic counter's rule: no destination, no peer, no name of a site is stored or sent. The API returns totals per device, per network and per interface only. What devices ask the DNS server is not used here (that stays in memory and is never written, as today).

## The slider

A native range control at the bottom, 24 hours wide in 5-minute steps, keyboard-operable (arrow keys, Home/End). At the far right it is "now" and the map follows live; drag left to see any earlier 5 minutes.

It animates every **line** of the map (internet↔router, router↔each network, router↔each VPN) and the **network** nodes, from the per-network 5-minute series. **Device** nodes are sized by their 24-hour total, so the heavy users stand out; the device that is busiest *now* is highlighted live. Devices do not each scrub with the slider — that keeps 200 of them smooth on a phone (see [Questions](#questions) for the heavier alternative).

## On a phone, with a keyboard, with 200 devices

- **Phone**: the map fits the width and can be pinched and dragged; the slider sits above the bottom bar. Tested at phone and desktop size, light and dark, as every page is.
- **Keyboard**: Tab moves between nodes, arrow keys move the focus along the map, Enter opens a network to show its devices, Escape closes it. Every node has a text label (its name and traffic) for screen readers. The slider is a normal range input.
- **200 devices**: devices are grouped by network. A network shows its busiest few and a "+N more" group; opening it lists all, scrollable. The map draws simple shapes and never animates 200 nodes at once, so it stays smooth.

## Drawn here

Every shape, icon, line and the layout are drawn in this project (SVG and CSS), with none of another product's names, icons, pictures or code. The mock router (`web/mock`) serves **made-up** data — a few WANs, several networks and VLANs, a VPN, and about 200 devices with invented 24-hour traffic — so the page and its tests need no real network.

## What it cannot do (for now)

- Split 24-hour history per WAN or per VPN, unless choice (b) is taken.
- Scrub each device individually along the 24 hours (choice in [Questions](#questions)).
- Show *with whom* a device talks — on purpose; that is never stored.

## Questions

1. **Per-WAN and per-VPN 24-hour history**: keep to what is already collected (a, recommended), or add the small per-interface ring (b, ~74 KB memory)?
2. **Per-device scrubbing**: size devices by their 24-hour total (light, recommended), or ship each device's 5-minute series so every device scrubs with the slider (~50 KB more over the LAN, heavier on a phone)?
3. **Where in the menu**: its own top-level item ("Map"), or next to the Dashboard?
