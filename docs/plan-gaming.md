# Plan: gaming, pictures of devices, and an API for WireGuard

**Status: a plan for v0.2.2, asked for by the owner on 30 December 2026. The owner has [decided the open questions](#decisions). Nothing here is built.** What it says about today was read in the code and the documents of v0.2.1.

| Part | What you get |
|---|---|
| [Gaming](#gaming) | A page of its own: choose a device, a game and a service, and press Boost |
| [The gamer](#the-gamer) | An account that sees this page and nothing else, for the devices that an administrator allows |
| [What is this device?](#what-is-this-device) | The maker and the kind of each device, with a picture: ours, your own, or one that an AI draws |
| [WireGuard for programs](#wireguard-for-programs) | Another program makes and deletes WireGuard devices, with a key that can do only that |

It builds on [users with rights](plan-users.md), which comes first.

## Gaming

### What such a service can do, and what not

A game feels slow because of distance, a detour that the provider takes, or a line at home that is busy. A VPN helps **only with the detour**. It never shortens the distance, and a VPN through the wrong city makes things worse. So the page measures, and does not promise:

- **Before and after, side by side:** delay, jitter and loss to the region of the game, over your own line and through the service.
- **"No gain" is an answer.** Then the page says so, and suggests leaving it off.
- **A busy line** is often the real reason. The page says so when the delay rises under load. Then "Game" as the priority of the device helps more than any service, and the page offers it. That priority is planned for v0.2.2 as well.

### The page

Four steps on one screen, large enough for a phone:

1. **Device**, with its picture: "Living room PS5".
2. **Game**, with a search field. Or "Everything this device does".
3. **Service**, and its place if it has several. "Find the best" measures all of them.
4. **Boost.** The card then shows the delay live, against your own line.

It may be more colourful than the rest: large cards, a needle for the delay, dark. It uses no logos, names in their lettering, or pictures of games, because those belong to their makers. The name of a game as plain text is enough.

### Which services

The router can use every service that gives a **WireGuard file**: that works today, with a kill switch. Services made for games mostly want their own closed program:

| Service | On a router | For us |
|---|---|---|
| Any VPN with WireGuard files, or your own server | Yes | **First step.** Nothing new runs on the router |
| Mudfish | Has a program for Linux on x86-64, and packages for OpenWrt | Worth a trial, in a container. Its licence must allow it, or the owner of the router downloads it from Mudfish |
| WTFast | Has packages for OpenWrt. We found none for x86-64 | Ask them |
| GearUP | "Compatible routers" and a router of its own; no program for Linux found | Ask them |
| ExitLag | For PCs and phones only, by its own word | Not possible today |

We don't take such a program apart or copy how it talks to its servers. If a maker wants to work with us, the page has a place for it.

### Which traffic is "the game"

This is the hard part, and it decides how good the feature is.

- **Everything of the device** always works, and is the choice for consoles. Downloads then go through the service too, unless the [game cache](configuration.md#game-cache) has them.
- **Only the game** needs to know its servers and ports. Some publishers name them. Many rent servers in large clouds, where the addresses change and belong to others as well.
- So we keep **a list of games**, signed like our packages and updated without a new version of the router. Each entry says how sure it is: *named by the publisher*, *seen in tests*, or *ports only*. A game without a good entry is offered with "Everything".
- We start with about 20 games that we can check, and no number that sounds better. Anybody can propose one on GitHub, with a recording that shows it.

The page also says: some games or services forbid VPNs, or may lock an account that suddenly plays from another country.

### How it works inside

- A boost is **not part of the configuration**. It is a state of its own, like the pause of DNS blocking: no new entry in the history, no 60 seconds, and an end: when you stop it, or after 12 hours.
- It is a mark on the traffic of one hardware address, set before the [routing rules](configuration.md#routing-rules). So it covers IPv4 and IPv6. If the service has no IPv6, IPv6 of the boosted traffic is refused, so that nothing goes around it.
- Starting or stopping one ends only the connections of that device, and no others.
- **If the service fails**, the game goes over your own line again, and the page says so. This is for speed, not for hiding. Whoever needs a kill switch uses a rule for a VPN, as today.
- A rule that an administrator made for a device, such as "always through this VPN", comes first. A boost never opens a way out of it.
- The firewall, countries and DNS blocking stay as they are.

## The gamer

A fourth role, below the viewer. It fits the decision that only administrators change the configuration, because a boost is not part of it.

| | Gamer |
|---|---|
| The page Gaming, with the devices on the gamer list | yes |
| Start and stop a boost for these, choose game and service, measure | yes |
| Their own password and second factor | yes |
| Any other device, its name, address or use | – |
| The dashboard, settings, history, alerts, tools | – |
| Add a service or see its keys | – |

### Two lists

| List | What it does |
|---|---|
| **For gamers** | Devices that gamers see and may boost: PCs, consoles, phones |
| **Never** | Devices that nobody can boost, also not an administrator by mistake: VoIP phones, servers, NAS |

- **Everything else is closed to gamers.** A new device is on neither list, so a gamer does not even see it.
- **Never wins** if a device could be on both. To change that, an administrator takes it off this list first.
- The router **suggests** from the kind of device: it proposes consoles for the first list, and phones for calls, NAS and servers for the second. It never decides alone, because a kind is a guess.
- **Checked by the service that sets the route**, not only by the page. A test tries every request with a device that is not allowed.
- **By hardware address.** Phones may use a new random one for a network. Then the phone falls off the list, which is the safe side, and the page says how to turn that off for your own Wi-Fi.
- A limit for each gamer: how many devices at once, and if you like, hours of the day.

## What is this device?

### Maker and kind

- **The maker** comes from the first half of the hardware address, with the public list of the IEEE. It asserts no copyright in it, and it goes into the image. **Nothing is asked on the internet**, so no service learns what you have at home.
- **The kind** (phone, PC, console, printer, TV, camera, NAS, VoIP phone, server) is a guess from the maker, the name that the device gives itself, and what it says when it asks for an address. The page says "probably", and you can correct it. Your answer stays.
- **A random address has no maker.** The router sees that from the address itself and says "private address". It does not guess.
- A device can lie about all of this. So the kind is for people and for suggestions, and **never for a rule of the firewall**.

### Pictures

| Source | How |
|---|---|
| **Ours**, at first | One drawing for each kind, in the style of the interface. No photos of products and no logos |
| **Your own** | JPEG, PNG or WebP. The browser makes it small (256 × 256) before it is sent, which also removes the place where a photo was taken. The router checks it again, in a process without rights. No SVG, because it can carry a program |
| **Drawn by an AI** | Uses the [assistant](assistant.md)'s provider and your key, if it can make pictures. Your own model can, too. Claude cannot make such pictures today |

For the AI, the same rules as for the assistant: off at first, you see exactly what is sent, and only when you press the button. The description is *yours*, with a suggestion such as "a game console, flat, dark". The router adds no name, address or maker. It says before that the provider charges for each picture.

Pictures are kept on the router, about 20 KB each. They are not part of the configuration, but the settings file can take them along. Administrators set them; a gamer may choose one for the devices on the gamer list only if you allow it.

## WireGuard for programs

For companies: a program for staff or customers makes a VPN access when somebody starts, and deletes it when they leave. Today a program has to sign in as an administrator and send the whole configuration.

| Request | What it does |
|---|---|
| `GET /api/v1/wireguard/SERVER/devices` | The devices: name, address, last seen, end date. Never keys |
| `POST /api/v1/wireguard/SERVER/devices` | Makes one: name, what it may reach, an end date if you like. The answer has the file and the text for the QR code, **once** |
| `DELETE /api/v1/wireguard/SERVER/devices/ID` | Deletes it, and its connection ends at once |
| `PATCH /api/v1/wireguard/SERVER/devices/ID` | Turns it off or on, changes the end date |

- **Access keys** are made by an administrator, with an end date. Each works for chosen servers only, and for nothing else on the router. It is shown once and stored as a hash.
- **The key sets the limit** of what its devices may reach. A program with a key for "office" cannot make a device that reaches everything.
- **Only from addresses you name.** Never from the internet unless you say so: better through the VPN itself.
- **The program can bring its own public key.** Then the router never knows the private one.
- **The same request twice makes one device**, if it has the same number (`Idempotency-Key`), so a lost answer does no harm.
- **No 60 seconds here**: nobody is there to confirm. It is safe, because such a request can add or remove devices of one server and change nothing else. While a change of an administrator waits for its answer, the program is told to try again.
- Other devices stay connected. A limit for each minute, and at most 250 devices for each server.
- The log says which key did what.
- A description in the usual format (OpenAPI), with examples for curl, PowerShell and Python.

## Steps

Each is a pull request of its own, with tests. The order follows what needs what.

| Step | What | Needs |
|---|---|---|
| 1 | Maker, kind and our own pictures on the page Devices | – |
| 2 | Your own pictures | 1 |
| 3 | Access keys, and WireGuard for programs | Steps 1 and 6 of [users](plan-users.md#steps) |
| 4 | Boost for "everything this device does", with any WireGuard service, and the measuring | – |
| 5 | The two lists, and the role gamer | 1, 4, and steps 1 and 2 of [users](plan-users.md#steps) |
| 6 | The list of games, and "only the game" | 4 |
| 7 | Pictures by an AI | 2 |
| 8 | A trial of Mudfish in a container. It is released only if it is allowed and brings a gain | 4 |

**What the tests cannot show:** a simulated provider with a detour proves that the router chooses the right way. Whether a real service makes a real game faster, only people with that game can say. Until then the page and the notes say "not tried with a real service".

## Decisions

The owner decided these on 30 December 2026.

1. **Services:** any that gives a WireGuard file comes first, and a trial of Mudfish later. The others only if their makers work with us.
2. **If the service fails,** the game goes back to your own line.
3. **A gamer cannot add a service.** Whoever adds one can send a device's whole traffic to a stranger.
4. **A boost ends after 12 hours,** and a gamer can start it again.
5. **"Never" is also for administrators.** They have to take the device off the list first.
6. **Pictures by an AI** are for administrators only, because each one costs money on their key.
7. **WireGuard for programs** can be reached from your own networks and VPNs only, unless you name an address on the internet.
8. **All of it is for v0.2.2, in the order of the [steps](#steps).** If something is not ready, 4 to 6 can follow as one piece without holding back the rest.
