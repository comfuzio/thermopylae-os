# Plan: NetBird's server on the router

**Status: a plan for v0.2.2, with its [questions decided](#decided). Nothing here is built, and nothing has been measured.** The numbers and rules about NetBird come from its documentation and releases, as they were on 23 December 2026.

Today the router can join a NetBird network as a client, also one with a server of your own (`management_url`). This plan makes the router that server: your devices find each other through your own box, without NetBird's cloud. The router is then three things, each with its own switch: the **server**, a **member** of the network, and an **exit node**.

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

## The router as a member

A server only introduces devices to each other. It has no address in the NetBird network, so nobody reaches the router or your home through it. For that, the router also runs the client, the package `netbird` that exists today. Turning the server on therefore does all of this, without a trip to NetBird's page:

1. It installs the client, if it is not there.
2. It starts the server, still closed to the internet, and creates the owner through NetBird's setup interface, which can return an access token.
3. With the token it makes a key that works once, and the client joins with it.
4. Only then does it open the ports.

What the others may reach stays in the router's own settings, as today: `manage` for its web interface and SSH, `networks` for the networks at home that you choose. Both are off until you turn them on. For each network, NetBird must know the way too; today you add that by hand in its dashboard. On its own server, the router adds and removes it itself.

You can turn the member off and keep the server. The web interface then says that home is not reachable.

## Exit node

Your phone in a hotel sends all its internet traffic home through the VPN, and uses your connection and your DNS blocking.

This does not work yet: the router refuses traffic from NetBird to the internet, whatever the server says, and a VM test makes sure of it. The [WireGuard server](configuration.md) already does the same job for its devices (`reach` `all`), so the firewall part exists. New:

- **A switch, `exit_node`, off by default**, with one sentence on what it means: what these devices do on the internet comes from your address.
- **Only the internet.** NetBird warns that its exit route also opens the local network of the exit node. Here the router's firewall decides: a device gets the internet, and at home only what `networks` allows.
- **Your routing rules apply**, as for the WireGuard server: the best working WAN, or one of your VPNs, whose kill switch holds here, too.
- **DNS** goes to the router, so that names at home and the blocking work. Port 53 opens for NetBird's devices only while this is on.
- **IPv6.** The client runs without it. NetBird says that it then blocks a device's IPv6 while it uses the exit node, so that nothing passes beside the tunnel. A test must show it.
- **Who uses it.** On its own server, the router offers the exit node to all devices, and each one turns it on in its NetBird menu (NetBird's "Auto Apply" stays off). Otherwise every device would send everything through home at once.

It also works with NetBird's cloud or a server elsewhere. The router has no token there, so its page shows the two steps to do in NetBird's dashboard.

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

**The client** is a package that we check and sign ourselves, so it cannot follow every release. That stays, as it runs on the router itself and not in a container. The trial must show how far client and server may be apart.

## Safety

- **Nobody else may become the owner.** A new NetBird server has no users, and its setup page asks for no password: the first visitor creates the owner. So the router must create the owner, or see that one exists, *before* it opens any port to the internet.
- **The admin page stays at home.** NetBird documents which paths its clients need from the internet: `/management.ManagementService/`, `/signalexchange.SignalExchange/`, `/relay` and `/oauth2`. Only these are open. The dashboard, `/api` and `/ws-proxy/` answer only your own networks and VPNs. Opening them to the internet is a choice with a warning.
- **Keys.** The router makes the relay secret and the database key itself, and keeps an access token of a user of its own, to add routes. The first token expires after a day. They are secrets like all others: never shown, and in no log or report.
- **The database key belongs in the backup.** Without it, a copy of the data is worthless.
- **Attacks.** Refused logins and requests for closed paths go to CrowdSec, if it is installed.

## Settings

```json
"netbird_server": {"host": "vpn.example.eu", "version": "0.85.2", "updates": "notify"},
"netbird": {"manage": true, "networks": ["lan"], "exit_node": true}
```

`updates` is `notify` or `night`. `netbird` is the client that exists today; `exit_node` is new. Without a `management_url` it joins the router's own server, if there is one. Everything else is chosen by the router: containers, addresses, ports, certificate. Undo after 60 seconds works as for every change, but data that NetBird stored meanwhile stays.

In the web interface it is one card on the VPN page: turn on, name, owner, then the state, the version, and "Update". Below it are the three switches for the member: manage the router, reach these networks, use the internet through home.

## Weak points to know

- **If the router is off, so is the server.** Devices that are connected directly stay connected for a while, but new connections, logins and changes wait.
- **The router as a client of itself.** The name must lead to the proxy from inside, too, also while the internet is down, and the client must wait for the server at every start.
- **Port 443** may already be used by a port forward. The router must find that and say so.

## Licence

NetBird's server parts are AGPLv3, the rest BSD-3-Clause. The router would run NetBird's unchanged images, downloaded from NetBird, and link to their source. Until now we took only the client on purpose (`packages/netbird/recipe`), so this is a new decision. The page says plainly that this is NetBird's software; we use no logo of theirs.

## Steps

Each is a pull request of its own. They build on the containers, which are not in `main` yet.

1. **Trial on a real router** (Intel N100, 8 GB), by hand: does it run within the limits of our containers, how much memory does it use, how long does an update stop it, do connections survive?
2. **Safe updates for all containers:** newer version, copy, check, way back, at night.
3. **Exit node** for the client that exists today. It needs neither the containers nor the server.
4. **The server:** configuration, proxy, certificate, firewall, first owner.
5. **The router joins its own server**, and adds its networks and the exit node there.
6. **The card** in the web interface, and the guide.

Tests in VMs: two devices behind different routers connect through it; a good update; an update that does not start, one that starts but does not answer, and one cut off by a power failure, each of which must end with the old version and its data; the setup page and `/api` refused from the internet; no address of its own; the router joins by itself, and again after a restart without internet; a device reaches a chosen network and not the others; with the exit node on, it reaches the internet from the router's address and still not the other networks, with it off neither, and nothing leaves over IPv6 or when the chosen VPN is down.

## Decided

By the owner, on 23 December 2026:

| | Question | Answer |
|---|---|---|
| 1 | Where do versions come from? | NetBird's registry directly. A list signed by us would be safer, but somebody would have to sign every five days |
| 2 | Updates at night | Offered, off by default, three days' wait |
| 3 | Admin page from the internet | Closed |
| 4 | AGPL server parts | Yes, as NetBird's unchanged images |
| 5 | Without an address of one's own (CGNAT) | Not in the first version; the page explains why |
| 6 | The router in its own network | It joins by itself, and can be an exit node |

## Sources

- [Self-hosting guide](https://docs.netbird.io/selfhosted/selfhosted-guide) and the [setup script](https://github.com/netbirdio/netbird/releases/latest/download/getting-started.sh)
- [Upgrade](https://docs.netbird.io/selfhosted/maintenance/upgrade), [backup and restore](https://docs.netbird.io/selfhosted/maintenance/backup)
- [Which paths must be public](https://docs.netbird.io/selfhosted/maintenance/private-management-plane), [local users and first setup](https://docs.netbird.io/selfhosted/identity-providers/local)
- [Exit nodes](https://docs.netbird.io/use-cases/remote-access/exit-nodes), [routing peers](https://docs.netbird.io/manage/networks/how-routing-peers-work), [automatic setup](https://docs.netbird.io/selfhosted/automated-setup)
- [Releases](https://github.com/netbirdio/netbird/releases), [licence](https://github.com/netbirdio/netbird/blob/main/LICENSE)
