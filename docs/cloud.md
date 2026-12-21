# The link to the cloud

A router can be linked to the thermopylae-os cloud. This is optional. A router without a link does everything a linked one does, and gets the same updates at the same time.

The cloud itself isn't open yet.

## What the cloud gets

| It gets | It never gets |
|---|---|
| The router's name, version and processor type | Settings, passwords, keys |
| A version that is installed and waits, or did not start | Your devices and their names |
| Each internet connection and provider service: its name, port, VLAN, priority, how it connects (DHCP, PPPoE, …), up or down, and since when | Websites, DNS names, traffic |
| How long the router has been running | Your network's addresses |
| Whether it may start updates, and how far one is | |
| A random text, another one at each start, to notice copied virtual machines | |

It also sees the internet address the router connects from, as every server does. The page Settings, Cloud shows the last message exactly as it was sent. So does `thermo cloud`.

## What the cloud may do

One thing: ask the router to install a version. The owner can turn that off, on the router. `thermo-netd` then decides, not the part that talks to the cloud:

- It must be newer than what runs, and must not have failed to start before.
- The router gets it from our update server as always, and checks the signature itself. The cloud sends no program, and can't make a router accept one.
- The cloud can cause one restart in 24 hours.
- If the new version does not start, the old one comes back by itself.

## How it works

`thermo-cloud` is a service with its own user and without any rights. It only opens connections to the outside, so no port is open for it. Without a link, it isn't running.

When you link a router, it makes an Ed25519 key that never leaves it. Every request is a `POST` with JSON over HTTPS, and these headers:

| Header | |
|---|---|
| `Thermo-Key` | the public key, base64 |
| `Thermo-Time` | seconds since 1970 |
| `Thermo-Signature` | base64, over these lines: `thermopylae-cloud 1`, the address of the cloud such as `https://cloud.example.eu`, the path, the time, and the SHA-256 of the body in hex |

| Request | Body | Answer |
|---|---|---|
| `/v1/link` | `{code, report}` | `{account}` |
| `/v1/sync` | `{report, boot, order, wait}` | `{account, copied, order}`, where `order` is `{id, version}`. With `wait`, it comes when there is something to do, or after five minutes |
| `/v1/unlink` | `{}` | 204 |

`410` means that the router was removed from its account: it then forgets the link. After any other error it tries again, with pauses that grow to 15 minutes.

If a virtual machine is copied, two routers have the same key. The cloud notices, says so, and starts no updates on them until they are linked again.
