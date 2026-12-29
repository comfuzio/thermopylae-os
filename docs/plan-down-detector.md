# Plan: is it down for everyone, or just me?

**Status: a plan, no code yet.** When a popular service misbehaves, the dashboard should say whether **the service** is having trouble or **your own internet** is down — so you stop rebooting the router when the problem is at Netflix. The router checks a short, fixed list by itself, uses each service's **official** status where there is one, and never scrapes Downdetector.

## What you see

A small panel on the dashboard:

- **All good** — the internet works and every service on the list answers.
- **Your internet is down** — the router's own health checks fail (it already knows this). Then it does *not* blame any service.
- **Service X reports problems** — X's official status page says so.
- **Service X looks unreachable from here** — X does not answer, but the internet and the other services do.

The last two are the useful ones: they tell you the problem is not your router.

## How it tells "the service" from "your internet"

The router already measures its internet connections (the WAN health checks and the latency page). The detector adds a thin layer on top:

1. **Is the internet up?** The WANs' own checks pass, **and** at least one neutral anchor answers (a couple of big, always-on addresses, e.g. public DNS resolvers). If not → *your internet is down*, and nothing per-service is shown.
2. **Is a service up?** For each service on the list:
   - If it has an **official status page**, read it: any major component "degraded" or "outage" → *reports problems*.
   - Otherwise, a plain **reachability check** (a small HTTPS request to the service's own domain). Fails while the internet is up and other services answer → *unreachable from here*.
3. If **many** services fail at once while the anchors answer, that points at your connection (or DNS), not at all of them — the panel says so instead of listing ten outages.

## The short list (a proposal — see the questions)

Keep it small; this is not a monitoring suite. For each service: how it is checked.

| Service | How it is checked |
|---|---|
| Cloudflare | status page (Statuspage JSON) |
| GitHub | status page (Statuspage JSON) |
| Discord | status page (Statuspage JSON) |
| Microsoft 365 / Xbox | status page where machine-readable, else reachability |
| Google / YouTube | reachability (no simple machine-readable status) |
| Netflix | reachability |
| Meta (WhatsApp, Instagram) | reachability |
| Steam | reachability |
| PlayStation Network | status page where available, else reachability |

Many services publish status through **Statuspage.io** at a fixed JSON path, which is cheap and precise. The exact endpoints must be confirmed before building (a question below); the table is the starting point, not the final list.

## How often it asks

- **Every 2 minutes** in the background, for every service on the list. One small request each; a status-page JSON is a few KB, a reachability check is a `HEAD`.
- When a service first looks down, re-check it **once after ~15 seconds** before showing it, so a single dropped packet is not an outage.
- The neutral anchors and the WAN checks run as they do today; no new load there.

So the whole list costs about **ten small requests every two minutes**, far less than one web page.

## What leaves the router

- Outbound requests go **only** to the fixed list of status pages and service domains, plus the neutral anchors. The list is **built in** (and, if the owner wants, editable); it is **never** derived from what your devices visit.
- Those endpoints, and your ISP, can see that *this router checks service X's status*. They cannot learn anything about your devices from it.
- **Downdetector is never contacted**, and nothing is scraped.

## Privacy

- The detector **never** looks at, keys off, or stores **which sites your devices visit**. It works from the fixed list alone, so turning it on reveals nothing about anyone's browsing.
- It stores only a tiny per-service up/down history (for "down for the last N minutes"), a few bytes each — never tied to a device.

## What it costs (rough)

- **Memory:** a handful of services × a small up/down ring ≈ a few KB.
- **Processor:** ten small HTTPS requests every two minutes; negligible, and it never blocks routing.
- **Storage:** nothing new of note; the short history can stay in memory, or ride in the existing statistics file.

## What it will not do

- No history of *your devices'* site visits — on purpose.
- Not a full uptime monitor: a short, curated list, not hundreds of endpoints.
- It cannot tell *why* a service is down, only that it is (from the service's own status or from here).

## Questions for the owner

1. **The list:** which services belong on the default list, and may the user add or remove some (stored in the configuration, under the 60-second undo), or is it fixed?
2. **Reachability probes:** for services with no machine-readable status, is a small HTTPS request to the service's own domain acceptable? It shows this router's address to that service.
3. **How often:** every 2 minutes as above, or less often to send even less?
4. **Always, or only when watched:** check in the background always (so it is ready and could raise an alert), or only while someone has the dashboard open?
5. **Alerts:** should a service outage also raise an alert through the existing channels, or only show on the dashboard?
6. **IPv4 and IPv6:** check over both, so an IPv6-only breakage shows?
7. **Status-page endpoints:** confirm the exact official status URLs per service before building (some change; some have none).
8. **"Down" threshold:** from a status page, does any component count, or only a major outage?
