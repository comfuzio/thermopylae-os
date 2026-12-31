# Plan: open the router by name

**Status: a plan for v0.2.2, asked for by the owner on 31 December 2026. Nothing here is built, and the owner has [decided the open questions](#decisions).** It is the first part of [#55](https://github.com/comfuzio/thermopylae-os/issues/55).

The aim: type `https://router` and see the router, without looking for its address.

## What you get

**Settings → System → Names of this router:**

- **Use the usual names**, a tick, on by default: `thermopylae`, `thermo`, `router`, `firewall`.
- **Your own names**, up to 8, such as `gate`. They work together with the usual ones, or alone if you remove the tick.
- The router's `hostname` always works too, and so does its address, whatever you choose.

Each name works in three forms:

| You type | Works with |
|---|---|
| `https://router` | devices that use the router's DNS and got their address from it |
| `https://router.home.arpa` | devices that use the router's DNS |
| `https://thermopylae.local` (the `hostname`) | devices in the same network, also when the browser uses its own encrypted DNS |

## How it works

1. **DNS.** Unbound answers each name with the router's address in the network that asks.
2. **A home domain.** Many devices do not ask DNS for a single word as it is. They add the domain that DHCP gave them. Today the router gives none. It would give `home.arpa`, which [RFC 8375](https://www.rfc-editor.org/rfc/rfc8375) reserves for homes, or a domain of your own.
3. **`.local`.** A small mDNS responder answers for the `hostname`, inside each management network. It passes nothing between networks.
4. **Port 80** opens on management networks only, and does one thing: send the browser to `https` under the same name.
5. **The certificate** covers only the `hostname` and the address today (`internal/api/cert.go`). It would cover every name. A router that updates would need a new certificate for that, so browsers would ask once more whether to trust it.

**Only networks with `management: true`, and WireGuard devices that may manage the router, get an answer.** Others, such as guests, get "no such name". Nothing changes towards the internet.

```json
"names": { "usual": true, "own": ["gate"], "domain": "home.arpa" }
```

## What it cannot do

- **The browser still warns about the certificate.** No public authority signs a name like `router`. A domain of your own with a trusted certificate is the second part of #55.
- **Browsers search for a single word** the first time. Type `router/` or `https://router`.
- **A browser or phone with its own encrypted DNS** does not ask the router. `.local` or the address works.

## Risks

- **Another device may have the name `router` or `firewall`.** Ours would answer instead. The page names such a device if it sees one, and the tick removes the usual names.
- **DNS blocking also tells networks apart**, and Unbound gives each client one view. The two must be built and tested together.
- **Behind another router** that also uses `home.arpa`, that router's names stop resolving here. Then choose another domain.

## Steps

| Step | What | Size |
|---|---|---|
| 1 | Names and domain in the configuration, DNS and DHCP | medium |
| 2 | Port 80 sends to `https` | small |
| 3 | The settings page | small |
| 4 | `.local` | medium |

**Tests in VMs:** every name from a management network, from guests (must fail), from the WAN (must fail) and through WireGuard; with DNS blocking on; with the tick removed. Then by hand with Windows, macOS, Android and an iPhone, because each looks up single words in its own way.

## Decisions

The owner decided these on 31 December 2026.

1. **The usual names are on by default, also for routers that update.** The changelog says so.
2. **The home domain is `home.arpa`**, unless you choose another.
3. **`.local` in v0.2.2 only if there is time.** The rest works without it.
