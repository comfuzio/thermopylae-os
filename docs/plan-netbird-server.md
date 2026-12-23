# Plan: NetBird's server on the router

**Status: a plan for v0.2.1. Nothing here is built, and nothing has been measured.** The numbers and rules about NetBird come from its documentation and releases, as they were on 23 December 2026.

Today the router can join a NetBird network as a client, also one with a server of your own (`management_url`). This plan makes the router that server: your devices find each other through your own box, without NetBird's cloud.

It is an option that you turn on, next to the [WireGuard server](configuration.md), which stays the simple way to reach home.

## What runs

| Part | What it does | Reachable from |
|---|---|---|
| `netbirdio/netbird-server` | Devices, rules, logins (built in), signalling, relay, STUN, in one container | Through the proxy; UDP 3478 directly |
| `netbirdio/dashboard` | NetBird's own web page | Through the proxy |
| A web proxy (Caddy) | HTTPS and its certificate; sends each path to the right part | TCP 443 |

All three are containers in a network of their own, with the limits every container has: no access to the router's files, devices or network. Caddy is proposed because it gets and renews certificates itself, passes gRPC on, and NetBird's own setup script writes a configuration for it.

## What it needs

- **An internet address of your own.** Behind a provider's shared address (CGNAT) it cannot work directly. The router can see that and say so before anything is installed.
- **A name** that points to that address, such as `vpn.example.eu`, and follows it when it changes.
- **TCP 443 and UDP 3478** from the internet. The router opens both itself, and closes them when you turn the server off. TCP 80 is not needed if the certificate is checked over 443.
- **Memory.** NetBird asks for a machine with 1 CPU and 2 GB. All containers together get at most half of the router's memory, so the start is a router with 4 GB or more, until we have measured it.

## Easy updates

NetBird released 36 regular versions in the 168 days up to 17 December 2026: about one every five days, and once two on the same day. So updating must be a click, and a bad version must not cost anybody their VPN.

**These updates do not wait for a version of the router.** The router asks NetBird's registry, not us.

1. **It tells you.** Once a day the router looks for a newer version. The page shows the version you have, the new one, and a link to what changed.
2. **One button, "Update".** The router then:
   1. downloads the new images while the old ones keep running, and stops here if that fails;
   2. stops the server and copies its data and settings;
   3. starts the new version;
   4. checks that it works: the server's health check, the page, and that a client can reach the management service;
   5. keeps it, or **goes back by itself** to the old images *and* the copied data, and tells you why.
3. **By itself, if you like.** Off by default. When on: at night, and only versions that are at least three days old, so that a version that is replaced the day after never arrives. No jump over a version that failed.
4. **A way back by hand.** The last two copies stay, with a button to return to them. What changed in NetBird since the copy is then lost, and the button says so.

The data must go back together with the program: a new version may change the database in a way that the old one cannot read. NetBird's guide, too, starts every update with a backup.

Connections that are already up should survive the short stop, as they run directly between the devices. The trial has to show that, and how long the stop is.

**What our containers cannot do yet.** `thermo container update NAME` downloads the same tag again and restarts. It does not look for a newer version, copies no data, does not check that the new one works, and deletes the old image. The four steps above are therefore new. They should be made for *every* container, so that Home Assistant and others get the same safe update; NetBird's server is the first to use them.

**Exact versions.** The configuration names a version, and the router stores the digest of the image that it got for it. A tag that is changed later cannot bring in something else unnoticed.

**The client** is a package that we check and sign offline, so it cannot follow every release. That stays, as it runs on the router itself and not in a container. The trial must show how far client and server may be apart.

## Safety

- **Nobody else may become the owner.** A new NetBird server has no users, and its setup page asks for no password: the first visitor creates the owner. So the router must create the owner, or see that one exists, *before* it opens any port to the internet.
- **The admin page stays at home.** NetBird documents which paths its clients need from the internet: `/management.ManagementService/`, `/signalexchange.SignalExchange/`, `/relay` and `/oauth2`. Only these are open. The dashboard, `/api` and `/ws-proxy/` answer only your own networks and VPNs. Opening them to the internet is a choice with a warning.
- **Keys.** The router makes the relay secret and the database key itself. They are secrets like all others: never shown, and in no log or report.
- **The database key belongs in the backup.** Without it, a copy of the data is worthless.
- **Attacks.** Refused logins and requests for closed paths go to CrowdSec, if it is installed.

## Settings

```json
"netbird_server": {"host": "vpn.example.eu", "version": "0.85.2", "updates": "notify"}
```

`updates` is `notify` or `night`. Everything else is chosen by the router: containers, addresses, ports, certificate. Undo after 60 seconds works as for every change, but data that NetBird stored meanwhile stays.

In the web interface it is one card on the VPN page: turn on, name, owner, then the state, the version, and "Update".

## Weak points to know

- **If the router is off, so is the server.** Devices that are connected directly stay connected for a while, but new connections, logins and changes wait.
- **The router as a client of itself.** The name must lead to the proxy from inside, too, also while the internet is down.
- **Port 443** may already be used by a port forward. The router must find that and say so.

## Licence

NetBird's server parts are AGPLv3, the rest BSD-3-Clause. The router would run NetBird's unchanged images, downloaded from NetBird, and link to their source. Until now we took only the client on purpose (`packages/netbird/recipe`), so this is a new decision. The page says plainly that this is NetBird's software; we use no logo of theirs.

## Steps

Each is a pull request of its own. They build on the containers, which are not in `main` yet.

1. **Trial on a real router** (Intel N100, 8 GB), by hand: does it run within the limits of our containers, how much memory does it use, how long does an update stop it, do connections survive?
2. **Safe updates for all containers:** newer version, copy, check, way back, at night.
3. **The server:** configuration, proxy, certificate, firewall, first owner.
4. **The card** in the web interface, and the guide.

Tests in VMs: two devices behind different routers connect through it; a good update; an update that does not start, one that starts but does not answer, and one cut off by a power failure, each of which must end with the old version and its data; the setup page and `/api` refused from the internet; no address of its own.

## To decide

| | Question | Proposal |
|---|---|---|
| 1 | Where do versions come from? | NetBird's registry directly. A list signed by us would be safer, but somebody would have to sign every five days |
| 2 | Updates at night | Offered, off by default, three days' wait |
| 3 | Admin page from the internet | Closed |
| 4 | AGPL server parts | Yes, as NetBird's unchanged images |
| 5 | Without an address of one's own (CGNAT) | Not in the first version; the page explains why |

## Sources

- [Self-hosting guide](https://docs.netbird.io/selfhosted/selfhosted-guide) and the [setup script](https://github.com/netbirdio/netbird/releases/latest/download/getting-started.sh)
- [Upgrade](https://docs.netbird.io/selfhosted/maintenance/upgrade), [backup and restore](https://docs.netbird.io/selfhosted/maintenance/backup)
- [Which paths must be public](https://docs.netbird.io/selfhosted/maintenance/private-management-plane), [local users and first setup](https://docs.netbird.io/selfhosted/identity-providers/local)
- [Releases](https://github.com/netbirdio/netbird/releases), [licence](https://github.com/netbirdio/netbird/blob/main/LICENSE)
