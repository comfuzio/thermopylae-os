# The HTTPS API

This is what the web interface in `web/` uses. `internal/api` serves it on port 443, only to networks with `management: true`.

It can change without notice until version 1.0.

## Try it

```
curl -k -c jar -H 'Content-Type: application/json' -d '{"user":"admin","password":"..."}' https://192.168.10.1/api/login
curl -k -b jar https://192.168.10.1/api/status
```

## How it is protected

| What | How |
|---|---|
| Process | The user `thermo-api`, without privileges. It can ask `thermo-netd` and `thermo-guard` only for what is listed here, and cannot read stored keys or the password file |
| Passwords | The administrator's own. A separate program, started for each login, checks them with PAM's helper. Only members of `wheel` may log in, never root |
| Guessing | After 5 wrong passwords an address waits, up to 5 minutes |
| Sessions | A cookie that scripts cannot read. It ends after 12 hours without use, or 7 days, or when the service restarts |
| Other websites | Their requests are refused |
| Certificate | Made by the router itself, so the browser warns at the first visit |
| Keys | Replaced by `hidden` in every answer |
| Memory | At most 128 MB, and it is stopped before routing suffers |

Someone who takes over this process can still change the configuration, and see passwords and new keys while they are being entered, because all of that passes through it.

## Requests

JSON over HTTPS, same origin, session cookie. 401 means: show the login. 429 at login means: too many wrong passwords, wait. 503 means: busy, try again. Applying can take several seconds, so wait at least 60 for the answer. The security policy of the page allows scripts and connections only from the router itself, and no inline scripts. Errors are `{"error": "text for the user"}` with a 4xx/5xx status. A rejected configuration can contain several problems, one per line.

| Request | Body | Answer |
|---|---|---|
| `POST /api/login` | `{user, password}` | 204, sets the cookie |
| `POST /api/logout` | | 204 |
| `GET /api/status` | | status, see below |
| `GET /api/config` | | `{gen, config}` |
| `POST /api/config/check` | `{config}` | 204 or 422 |
| `POST /api/config` | `{base, config, seconds, nonce}`; `base` is the `gen` the draft started from, `seconds` is 30 to 600, `nonce` is yours | `{gen, nonce, seconds}`; 409 if `base` is outdated or another change is pending |
| `POST /api/config/confirm` | `{nonce}` | `{gen}` |
| `POST /api/config/rollback` | | 204 |
| `GET /api/history` | | `[{time, from, to, result, reason}]`, result is `confirmed`, `reverted` or `failed`; newest first, at most 100 |
| `GET /api/config/{gen}` | | `{gen, config}`, or 404 if it is too old; to go back, post this as a new configuration |
| `GET /api/lists` | | premade lists: `[{name, title, url, ranges}]`, `ranges` is a count |
| `GET /api/alerts` | | `{alerts, channels}`: the router's alerts, newest first, at most 500, `[{id, time, kind, subject, level, text}]`; and each channel's state, `[{name, state, error, last_sent, waiting, browsers}]`, state is `ok`, `retrying` or `refused`; `browsers` only for push channels |
| `POST /api/alerts/test` | `{channel}` | 204 when the channel took a test message; 422 with the channel's answer when it did not. Uses the running configuration |
| `POST /api/alerts/push` | `{endpoint}` | `{key, channels}`: the router's public VAPID key, base64url, for `pushManager.subscribe`; and the push channels this browser's endpoint signed up for (empty for `""`) |
| `POST /api/alerts/subscribe` | `{channel, subscription}` | 204: this browser gets the push channel's alerts. `subscription` is `PushSubscription.toJSON()`; the endpoint must be `https://`. 422 for a channel that is not a push channel of the running configuration |
| `POST /api/alerts/unsubscribe` | `{channel, endpoint}` | 204: this browser no longer gets that channel's alerts |
| `GET /api/dns` | | DNS blocking: `{on, paused_until, counting, counts, lists, presets}`, see below |
| `POST /api/dns/pause` | `{minutes}`, 1 to 1440, or 0 to block again | 204 |
| `POST /api/dns/update` | | 204. The lists are downloaded again in the background |
| `GET /api/countries` | | Countries: `{data, continents, rules, refused}`. `data` has `ready`, the `month` and an `error` of the last update; each of `rules` how often it `refused`; `refused` whom, in the last hour |
| `GET /api/subnets` | | What arrived for each address in `subnets` of a WAN: `{since, addresses}`, each with `address`, `packets`, `bytes`, `last` and the senders of the last hour in `from`. Addresses for which nothing came are missing |
| `POST /api/countries/find` | `{address}` | `{address, country, never, refused}`: where it is, and the rules that refuse it. `never` means that no rule looks at it |
| `POST /api/countries/update` | | 204. New data is downloaded in the background, if there is some |
| `GET /api/packages` | | `{supported, packages, checked, refresh, free_mb}`, see below |
| `POST /api/packages/fetch` | `{name}`, or `index` to only ask what there is | 204. The download goes on in the background; its progress is in `/api/packages`. Nothing that runs changes |
| `POST /api/packages/wipe` | `{name}` | 204: the data of a removed package is deleted. 409 while it is installed, or while a change is pending |
| `GET /api/update` | | a new version of the router itself, see below |
| `POST /api/update/check` | | 204. The router asks the update server in the background |
| `POST /api/update/install` | | 204. It downloads, checks and installs the version in `update` into the slot that does not run, in the background. 409 if there is none |
| `POST /api/restart` | | 204: the router restarts, into a new version if one is ready. 409 while a change is pending, or during an installation |
| `GET /api/cloud` | | the link to our cloud, see below |
| `POST /api/cloud/link` | `{code, updates}`: a code from the cloud, and whether it may start updates | 204. 422 if the cloud refuses the code or cannot be reached, 409 if the router is linked already |
| `POST /api/cloud/unlink` | | `{told}`: the link is over either way; `told` is false if the cloud could not be told |
| `POST /api/cloud/updates` | `{on}` | 204. Whether the cloud may start updates |
| `GET /api/assistant` | | the assistant's settings, without keys, see below |
| `POST /api/assistant/settings` | `{on, provider, model, url, key, forget}`: an empty key keeps the stored one | the settings. 422 if turning on lacks a key, address or model |
| `POST /api/assistant/models` | | the provider's models, asked with the stored key |
| `POST /api/assistant/preview` | `{question, devices}` | `{id, provider, eu, expires, request}`: the request exactly as it would be sent. Nothing is sent yet |
| `POST /api/assistant/ask` | `{id}` | `{text, proposal}`: sends that request, once. 410 if it is older than 15 minutes or was sent already |
| `POST /api/tailscale/login` | `{key}`, an auth key that is used once and not stored, or empty | 204. Without a key, the status gets a `login_url` after a moment |
| `POST /api/tailscale/logout` | | 204 |
| `POST /api/netbird/login` | `{key}`, a setup key that is used once and never stored or logged, or empty | 204. Without a key, the status gets a `login_url` after a moment |
| `POST /api/netbird/logout` | | 204 |
| `POST /api/crowdsec/block` | `{address, hours}`: an address or a network (at most a /16, or a /32 for IPv6), for 1 to 8760 hours | 204. Blocked at once by hand, and never reported. 422 for your own networks, your providers' gateways, VPN servers and your exceptions |
| `POST /api/crowdsec/unblock` | `{address}` | 204. Every block of it ends at once, also from shared lists. Whoever tries again is blocked again |
| `POST /api/crowdsec/enroll` | `{key}`, from the CrowdSec console, used once and never stored or logged | 204 once the router joined the console; CrowdSec restarts for it. On a paid plan, the console can then also block and unblock addresses here. 409 while the shared list is off, or if the console refuses the key |
| `GET /api/zabbix/template` | `?active=1`: for an agent that sends by itself | The template to import into Zabbix, as a JSON file |
| `POST /api/suricata/rules` | | 204: Suricata looks for new rules now |
| `POST /api/vpn/parse` | `{name, text}`, the provider's file | `{vpn, notes}`: the entry for `vpns` without `path`, and what was left out, for the user |
| `POST /api/containers/compose` | `{text, network, config}`: a compose file, the network for containers to use (empty: the first one), and the configuration it is for, such as the draft being edited | `{containers, notes}`: entries for `containers` with free addresses, and what was left out. 422 for what is refused, such as `privileged` or the Docker socket |
| `POST /api/containers/restart` | `{name}` | 204 |
| `POST /api/containers/update` | `{name}` | 204. The router downloads the image again in the background and restarts the container if it changed; the status says how it ended |
| `POST /api/containers/unifi` | `{name}`, the container of the UniFi controller | 204. The router installs the newest UniFi Network in it in the background; `controllers` in the status says how it ended |
| `GET /api/containers/logs?name=NAME` | | `{text}`: the last 200 lines it wrote |
| `GET /api/tftp` | | Files for devices: `{networks, on, until, running, files, most_file, most_all, requests}`. `networks` may fetch them. `on` without `until`: until it is turned off. `on` without `running`: it could not start. `files`: `[{name, size, time}]`. `requests`: who asked, the newest first, `[{time, address, file, result, bytes, size, other, count}]`, where `result` is `sending`, `sent`, `stopped` (the device did not take all of it), `missing`, `case` (`other` is there, with other capital letters or in another folder), `refused` (not a possible name), `write` (it wanted to store a file), `busy` or `failed` |
| `POST /api/tftp` | `{on, minutes}`, with 0 minutes until it is turned off | 204. At once and without a confirmation. 409 if no network of the running configuration may fetch files |
| `PUT /api/tftp/files/NAME` | the file itself, not JSON. The name may have folders | 204. Replaces one with that name. 422 if the name or the size cannot be, 409 while another one is stored |
| `DELETE /api/tftp/files/NAME` | | 204. Without a name, `DELETE /api/tftp/files`, all of them |
| `POST /api/tftp/unzip` | `{name}` of a stored `.zip` | `{files}`, how many. They replace those with the same names, and the `.zip` is deleted. 422 if something in it cannot be stored; nothing changes then |
| `GET /api/disks` | | The disks in the router: `[{path, size, model, serial, bus, spins, system, name, ready, label, holds, empty, parts, asks, data}]`. `system`: the router or something else uses it. `asks`: it was found, and nobody said yet what to do with it. `data`: it looks empty, but something is written on it. `parts`: its partitions, `[{size, holds}]`. `name`: what the configuration calls it. `ready`: the UUID of one that was made ready before, as `label`. `holds`: the file systems on it |
| `POST /api/disks/prepare` | `{path, serial, size, name}`, as `GET /api/disks` said them | **Erases that disk at once**, and answers the entry for `disks`: `{name, uuid}`. 409 if the router uses it, it is in the configuration, another one is at that path now, or a change waits for confirmation. It takes up to a few minutes |
| `POST /api/disks/leave` | `{path, serial, size}` | 204. Stops asking about this disk. Nothing on it is touched |
| `GET /api/preload` | | Services whose games are loaded into the cache ahead: `[{service, cache, login, signed_in, games, choice, what, state, progress, last}]`. `games` and `choice` (what can be chosen, if that is a fixed list) are `[{id, name}]`. `state` is `idle`, `waiting` or `running`. `last` is `{time, run: {games, failed, size}, stopped, problem}` |
| `POST /api/preload/games` | `{service, games}` | 204. Replaces the chosen games, at once and without a confirmation |
| `POST /api/preload/start` | `{service, what}`; `what` is one of those `GET` gives: `chosen` (as when left out), `recent`, `bought` or `all` | 204. It starts now, or after the one that is running. 422 without a login or without games |
| `POST /api/preload/stop` | `{service}` | 204 |
| `GET /api/wireguard/{server}/{peer}` | | `{name, text, note}`: the WireGuard file of a device of that server, from the running configuration, and the file name to save it under. It contains the device's private key. `note`, if there, tells about the address in it: the router's current one, which may change, or one behind another router. 409 while the router has no internet address and the configuration names none |
| `GET /api/captures` | | `{running, files}`: the recording of traffic that runs, or null, and the finished ones, newest first, see below |
| `POST /api/captures` | `{on, address, protocol, port, filter, full, own, seconds, mb}`, see below | 204: it starts. 409 if one is running, 422 with the reason if something in it is wrong |
| `POST /api/captures/stop` | | 204: it ends, and the file stays |
| `GET /api/captures/{id}.pcap` | | the file, for Wireshark or tcpdump |
| `DELETE /api/captures/{id}` | | 204. 409 while it is running |
| `GET /api/tools` | | `{last}`: what the tool that runs found so far, or the last one, or null, see below |
| `POST /api/tools` | `{tool, target, via, type, server, to, protocol, port}`, see below | 204: it starts. 409 if one is running, 422 with the reason if something in it is wrong |
| `POST /api/tools/stop` | | 204: it ends, and what it found stays |
| `POST /api/report` | `{hide}`: also hide names and addresses, true if left out | `{made, version, hardware, hidden, sections}`, see below. Takes a few seconds |
| `GET /api/clients` | | `[{mac, ip, ipv6, hostname, network, port, last_seen, you}]`; `hostname` and `port` can be empty, `you` is only there, and true, for the device that asks. `ipv6` lists the IPv6 addresses seen lately, and is left out if there are none |
| `GET /api/load?hours=24` | | `{now, step, to, cpu, memory, temperature}`. `now` is `{cpu, cores, memory_used, memory_total, temperature, up, measured}`: percent, bytes, °C, and seconds since the start; `temperature` is left out if no sensor tells it. The lists have one value per `step` seconds, the newest last, at `to` (Unix time), null where nothing was measured. `hours` is 24, with a value a minute, or 24 for each of up to 365 days, with a value for each hour or, for many days, for several hours: averages, and the highest temperature. They survive a restart of the router, but a power cut can cost the last 15 minutes. How long they stay is `statistics_days` in the configuration |
| `POST /api/statistics/clear` | | 204: the load, the traffic of devices, the latency and the counts of DNS questions are forgotten, also on disk. This cannot be undone |
| `GET /api/services` | | `[{name, state, since, restarts}]`: the parts that this configuration needs. `state` is `on`, `starting`, `failed` or `stopped`; `restarts` counts those after a failure |
| `POST /api/emergency` | `{on}` | 204. With `true`, every connection is cut at once and new ones are refused, except to the router from the device that asks; every other login ends. This lasts, also through a restart, until `false`. Meanwhile `GET /api/status` has `emergency: {since, keeps}`. 422 if the address may not manage the router |
| `POST /api/services` | `{name, action}`: `action` is `start`, `stop` or `restart` | 204: it is on its way, and the list above shows how it ends. One that is stopped stays so until it is started, a change of the settings needs it again, or the router restarts. 404 for a part that this configuration does not have, and for `wireguard`, which is not a program. 422 for stopping `undo` |
| `GET /api/usage?hours=24` | | `{counting, since, devices, others}`: which devices exchanged the most with the internet in the last hour, 24 hours, or as many days as `hours` is a multiple of 24, at most 10, most first. A device is `{mac, addresses, down, up}`, in bytes and with their headers; without `mac` it is in a VPN, and both addresses of a WireGuard device are one entry. `counting` is false while nothing is counted, as when the kernel's `net.netfilter.nf_conntrack_acct` is 0. `others` adds up the rest. Traffic between your networks and with the router is not counted. More than 24 hours are counted in whole days, the one that runs included, so `since` can be up to a day later than asked for. Kept as long as the load, and never with whom a device talks |
| `GET /api/vpn-devices` | | `[{kind, name, up, problem, devices}]`, one entry per VPN: `kind` is `wireguard`, `tailscale`, `netbird` or `zerotier`, and `name` is the ZeroTier network or the WireGuard server. A device has `addresses` and `state` (`online`, `offline`, `off`, or `idle` while the router finds out about a device that NetBird has no connection to at the moment: ask again after a few seconds), and what its VPN tells: `name`, `mac`, `seen`, `way` (`direct` or `relay`), `relay`, `from`, `latency_ms`, `rx`, `tx` (bytes from and to the device), `os`, `version`, `owner`, `id`, `added`, `expires`, `networks`. What is not known is left out. A VPN that does not answer within 5 seconds has a `problem`. ZeroTier tells only about devices that talked to the router lately |
| `GET /api/map` | | For the map: `{step, to, networks, wans, vpns, internet, devices}`. `step` is 300 seconds; the lists have one value per step for the last 24 hours, oldest first, ending at `to` (Unix time). `networks` and `wans` are `{name: {down, up}}` (bytes per step); `vpns` is `[{name, kind, series}]` with `kind` one of `client`, `wireguard`, `tailscale`, `netbird`, `zerotier`; `internet` is the WANs together. `devices` is `{mac-or-address: {down, up, down_now, up_now}}`: the 24-hour total and the newest step. Networks and devices come from the per-device counter (only how much, never with whom); WANs and VPNs from the interface counters |
| `GET /api/ping?range=1h` | | latency, jitter and loss over time, see below. `range` is `1h` (default), `1d`, `7d`, `30d` or `1y` |
| `GET /api/ping.csv?range=1h` | | the same as CSV, one row per path, target and step |
| `POST /api/terminal` | `{cols, rows}` | `{id}`. 409 if the terminal is turned off or too many are open, 422 if the login is not valid for a terminal any more, see below |
| `GET /api/terminal/{id}` | | Server-sent events: `data` (output, base64) and `end` (`exit`, `idle`, `off` or empty) |
| `POST /api/terminal/{id}` | `{data, cols, rows, seen}`: keys in base64, a new size, or the number of the last event that arrived | 204. 404 if it is closed |
| `DELETE /api/terminal/{id}` | | 204: it is closed |
| `GET /api/events` | | Server-sent events: `status` (same as `/api/status`, on change), `traffic` (every second, bits per second: `{port or VPN name: {rx_bps, tx_bps}}`), `event` (`{id, time, level, text}`, starting with the latest 100; level is `info`, `warning` or `error`) |

DNS blocking: `counts` covers the last 24 hours, `hours` is oldest first. A list's `entries` is 0 until its first download; `error` says why the last one failed, while the list in use stays. `problem` says why a downloaded list is not in use, for example because it is too large for the memory. `presets` are the well-known lists, with their licence and about how many `names` each has.

```json
{"on": true, "paused_until": "2026-12-22T10:05:00Z", "counting": true,
 "counts": {"questions": 5120, "blocked": 830, "hours": [{"questions": 200, "blocked": 31}],
            "top_blocked": [{"name": "ads.example.com", "count": 120}], "top_clients": [{"address": "10.0.10.100", "questions": 2100, "blocked": 400}]},
 "lists": [{"name": "ads", "title": "HaGeZi Light", "url": "https://...", "entries": 106417, "updated": "2026-12-22T04:12:00Z", "tried": "2026-12-22T04:12:00Z"}],
 "presets": [{"name": "hagezi_light", "title": "HaGeZi Light", "about": "...", "license": "GPL-3.0", "url": "https://...", "names": 110000}]}
```

Sending the same change again, with the same `nonce`, gives the same answer. Browsers do this by themselves if the connection breaks.

While a change waits for confirmation, the router closes the connection after each answer to `GET /api/status`. The next request therefore proves that new connections still work, which an old one does not.

Status:

```json
{"gen": 2, "confirmed": 1, "mode": "normal",
 "ports": [{"name": "wan1", "mac": "02:00:00:00:00:01", "state": "UP", "role": "wan"}],
 "wans": [{"name": "wan1", "port": "wan1", "address": "198.51.100.2/24", "gateway": "198.51.100.1", "up": true,
           "address6": "2001:db8:f1::100/128", "prefix6": "2001:db8:a00::/56", "up6": true}],
 "lines": [{"name": "wan1", "port": "wan1", "role": "internet", "vlan_id": 835, "mode": "pppoe", "pbit": 0, "state": "up", "up_since": "2026-12-21T08:00:00Z"},
           {"name": "voice", "port": "wan1", "role": "service", "vlan_id": 837, "mode": "dhcp", "pbit": 5, "state": "up", "up_since": "2026-12-21T08:00:04Z"},
           {"name": "tv", "port": "wan1", "role": "bridge", "vlan_id": 836, "mode": "bridge", "pbit": 0, "state": "up"}],
 "vpns": [{"name": "sweden", "address": "10.64.0.2", "endpoint": "se1.vpn.example:51820", "up": true}],
 "networks": [{"name": "lan", "ipv6": ["2001:db8:a00:a::/64"]}, {"name": "iot", "ipv6": [], "no_ipv6": "it uses the VPN sweden, which has no IPv6"}],
 "pending": {"from": 1, "to": 2}, "left": 41.2}
```

`mode` is `factory` (not set up), `normal`, `recovery` (an older configuration is running because the current one failed) or `rescue` (only the LAN side works). Show the last two as a prominent warning. `pending` is `null` when nothing waits for confirmation; the countdown `left` is sent once, so count down in the page. A WAN without a connection may have a `problem`, such as `the provider refused the user name or password`. A port without `role` is a card the configuration does not know yet.

A port that makes a loop with another one has `"loop": {"with": "lan1", "networks": ["lan"]}`: these networks are blocked on it until the loop is gone.

`lines` is every VLAN of every provider, without addresses, logins or anything secret, for programs that only watch. `role` is `internet`, `service` (voice or another service with its own addresses) or `bridge` (passed through to your ports); `mode` is `dhcp`, `static`, `pppoe` or `bridge`; `vlan_id` 0 means untagged; `state` is `up` or `down`; `up_since` is missing while it is down, and for a `bridge`, of which the router only sees the cable.

IPv6 in the status: `prefix6` is what the provider delegated, `address6` the WAN's own address, and `up6` whether IPv6 works through it now. They are missing for a WAN without IPv6, or before the provider answered. A network lists its /64s in `ipv6`, the current ones and, for two hours after a change of prefix, the old ones. If it has none, `no_ipv6` says why: `IPv6 is off for this network`, `no internet connection has IPv6`, `waiting for a prefix from the provider`, `the provider gave an address but no prefix` (common behind another router that doesn't delegate prefixes), `subnet N does not fit into the prefix the provider gave`, `it uses the VPN X, which has no IPv6`, or `some of its devices use the VPN X by their IPv4 address`.

Packages. Installing one takes two steps: fetch it, then apply a configuration that names its version in `packages`, with the usual time to confirm. Each package has `name`, `title`, `about`, `service` (whom it talks to), `license`, `memory_mb`, `version` (installed, or empty), `versions` (on the router, newest first), `latest` and its `size`, `unsafe` (versions with a known security problem), `data` (it has stored something), `fetch` (`{busy, done, size, error}`), and `problem` if it can't run.

Cloud. `/api/cloud` has `supported` (false in the Docker edition), `linked`, `account`, `since`, `contact` (when the cloud last answered), `problem`, `ended` (why there is no link any more, if the cloud ended it), `updates` (the owner's switch), `report` (what the cloud gets, or would get) and `sent` (the last message, exactly as it was sent). The link is not part of the configuration: undoing a change does not touch it. The protocol is in [cloud.md](cloud.md).

The assistant is off until the owner turns it on, and is explained in [assistant.md](assistant.md). `proposal` has `title`, `explanation`, `gen` (the configuration it starts from), `config` (with the placeholders put back, ready for `POST /api/config`) and `problem` (what the router's check says, or why it cannot be used at all, in which case `config` is missing). A proposal is never applied by the API: it becomes the page's draft, and goes through review, apply and confirm like any change.

Updates. `/api/update` has `supported` (false in the Docker edition), `version` (runs now), `update` (could be installed), `ready` (installed, starts at the next restart), `failed` (did not start three times, so the old one runs again; it is not offered again), `latest`, `news` (what is new in it and in every version since the one that runs, newest first, as `{version, intro, groups}`; a group is `{kind, items}`, and `kind` is `security`, `new`, `changed`, `fixed`, `removed` or empty; all of it is plain text: never show it as HTML), `history` (the same for the version that runs and those before it), `checked` (time), and `check` and `install` (`{busy, done, size, error}`; for `install`, `done` is in percent). `support_end` is the last day this version is supported, such as `2027-07-31`; `support` is `soon` in the last 30 days and `ended` after that, and nothing stops working. The status has `version`, `update`, `ready`, `failed`, `early` (an early-access version, for testing), `support_end` and `support` as `system`, for a notice on other pages. `development` is true for a development image anywhere but in our VM tests: it gets no updates, and asking for one gives 409. `/api/packages` has the same. The router asks once a day, unless the configuration says `"updates": {"check": "never"}`. It never installs or restarts by itself.

With Tailscale installed, the status has `tailscale`: `{state, name, tailnet, address, devices, login_url, health, problem}`, where `state` is `starting`, `login`, `approval`, `up` or `down`. Treat `login_url` as a secret. The configuration's part is `"tailscale": {"control_url": "https://headscale.example.eu", "hostname": "gate", "manage": true, "networks": ["lan"], "range": "100.64.0.0/16"}`; all of it is optional. `problem` names the devices whose address is outside `range`. `manage` opens SSH and this API to the tailnet, and `networks` are the ones it may reach.

With NetBird installed, the status has `netbird`: `{state, name, address, devices, login_url, problem}`, where `state` is `starting`, `login`, `connecting`, `up` or `stopped`. Treat `login_url` as a secret. `stopped` means the router found one of NetBird's settings not as it set them, and stopped it; `problem` says which, and it stays off until a configuration is applied again. The configuration's part is `"netbird": {"management_url": "https://netbird.example.eu", "hostname": "gate", "manage": true, "networks": ["lan"], "range": "10.100.0.0/16"}`; all of it is optional, and without `management_url` it uses NetBird's own server. `manage` opens SSH and this API to NetBird peers, and `networks` are the ones they may reach; both only from the addresses in `range` (default 100.64.0.0/10), and NetBird is stopped if its server gives the router another one. NetBird's own access policies do not apply on the router. A configuration with both Tailscale and NetBird is refused, unless `range` is outside 100.64.0.0/10.

With a network for containers, the status has `containers`: `{list, storage_limit}`. Each entry of `list` is `{name, state, memory, restarts, since, updating, update}`: `state` is `running`, `starting` (also while its image downloads), `stopping`, `stopped`, `failed` or `off` (turned off in the configuration); `memory` is in bytes; `update` is `{time, result, text}` of the last look for a newer image, with `result` `updated`, `newest` or `failed`. `storage_limit` is how many bytes images and volumes may use, 0 for no limit. See [configuration.md](configuration.md#containers).

With `controllers` in the configuration, the status has `controllers`: `[{kind, working, version, installing, installed}]`. `installing`: a newer UniFi Network is being installed. `installed` is how that ended last: `{time, result, text}`, where `result` is `updated`, `newest` (there was none) or `failed`, and `text` the version or the reason.

With WireGuard servers, the status has `wireguard`: `[{name, off, strangers, flood, peers: [{name, seen, off, rx, tx}]}]`. `strangers` is how many addresses tried its port in the last 24 hours that belong to none of its devices, and `flood` is true if there were so many in the last ten minutes that the router cut some off. `seen` is when the device last connected, in Unix seconds, or 0 if not since the router started. `off` is true for a device that is turned off. `rx` and `tx` are the bytes the router got from it and sent to it since the server started; they are left out while they are 0. A device that is in use connects again every two minutes.

With CrowdSec installed, the status has `crowdsec`: `{state, problem, noticed, community, refused, console}`. `state` is `starting` or `on`, `noticed` lists whom this router noticed or you blocked by hand, and blocks now (`{address, reason, until}`, at most 100; `reason` is `thermopylae/manual` for blocks by hand), `console` is when the router joined the CrowdSec console, if it did, `community` counts the addresses from shared lists, and `refused` the packets refused since the last change. The configuration's part is `"crowdsec": {"community": "off", "allow": ["203.0.113.5"]}`, see [configuration.md](configuration.md#crowdsec).

With Suricata installed, the status has `suricata`: `{state, mode, problem, rules, checked, update, packets, missed, blocked, alerts}`. `state` is `rules` (waiting for its first rules), `starting` or `on`. `rules` is the set in use, `{version, date, rules, failed}`; `checked` when the router last looked for new ones, and `update` why that failed, if it did. `alerts` are the latest 200, newest first: `{id, time, first, count, sid, rule, category, severity, proto, from, to, blocked}`; the same rule between the same addresses within 10 minutes counts up. Severity 1 and alerts that stopped a connection also become events, as warnings; severity 2 as information; at most 10 a minute. The configuration's part is `"suricata": {"mode": "ips", "ignore": [2100498]}`, see [configuration.md](configuration.md#suricata).

Ping history. The health check pings each WAN's and VPN's `check` targets (by default DNS4EU and Quad9) every 2 seconds, and a WAN's gateway too; the gateway does not count for health, because some providers' gateways do not answer. The router keeps every 2 s for an hour, every minute for 7 days and every 15 minutes for a year, in `/var/lib/thermopylae/ping`, which survives restarts and updates. Each path and target takes 1.1 MB, and there are at most 24 (27 MB): beyond that the one written longest ago goes. Reading the history writes it out; otherwise a crash loses the last minute at most.

```json
{"range": "1h", "step": 6, "from": 1798534806, "to": 1798538406,
 "series": [{"path": "wan1", "target": "gateway", "kind": "wan",
             "points": [{"t": 1798538400, "sent": 3, "lost": 1, "ms": 1.5, "jitter": 0.5, "max": 2}]}]}
```

`step` is the seconds per point, chosen so that a series has at most about 720; `t` is the start of a step in Unix seconds. Steps without pings (the path had no connection, or the router was off) are left out: draw a gap where two points are more than one `step` apart. `ms` is the average time of the answers, `jitter` the average change between two answers in a row, `max` the slowest; all three are missing when every ping was lost. A series is listed for every target of the configuration that runs, also before it has points. `kind` is `wan` or `vpn`; a VPN has no gateway.

Configuration. This example uses every field; everything after `wans` is optional. [configuration.md](configuration.md) describes each field, what it allows, and its default:

```json
{
  "version": 1,
  "hostname": "pass",
  "ports": [
    {"name": "wan1", "mac": "02:00:00:00:00:01", "role": "wan"},
    {"name": "wan2", "mac": "02:00:00:00:00:02", "role": "wan"},
    {"name": "lan1", "mac": "02:00:00:00:00:03", "role": "lan", "network": "lan", "mtu": 1500},
    {"name": "trunk1", "mac": "02:00:00:00:00:04", "role": "trunk", "network": "lan", "tagged": ["iot"]},
    {"name": "spare", "mac": "02:00:00:00:00:05", "role": "disabled"}
  ],
  "networks": [
    {"name": "lan", "vlan": 10, "address": "10.0.10.1/24", "management": true,
     "dhcp": {"start": "10.0.10.100", "end": "10.0.10.200", "lease_seconds": 43200}, "ipv6": {"subnet": 10}},
    {"name": "iot", "vlan": 20, "address": "10.0.20.1/24"}
  ],
  "wans": [
    {"port": "wan1", "path": 1, "addressing": "static", "address": "198.51.100.2/24", "gateway": "198.51.100.1",
     "tier": 1, "weight": 2, "check": ["9.9.9.9"], "down_kbit": 100000, "up_kbit": 20000, "ipv6": "auto"},
    {"port": "wan2", "path": 2, "addressing": "dhcp"},
    {"port": "wan3", "path": 3, "addressing": "pppoe", "username": "me@provider", "password": "hidden", "vlan": 7},
    {"port": "wan3", "name": "voice", "path": 4, "addressing": "dhcp", "vlan": 8, "pbit": 5, "only": ["10.99.0.0/16"],
     "domains": ["ims.example.gr"], "dns": ["10.99.7.53"], "dhcp": {"vendor_class": "box", "client_id": "hidden", "routes": true}}
  ],
  "through": [{"name": "tv", "port": "wan3", "vlan": 9, "as": 90, "pbit": 4}],
  "vpns": [
    {"name": "sweden", "path": 10, "via": "wan1", "endpoint": "se1.vpn.example:51820", "address": "10.64.0.2", "address6": "fc00:bbbb::2", "dns": "10.64.0.1",
     "public_key": "Z1XXLsKYkYxuiYjJIkRvtIKFepCYHTgON+GwPq7SOV4=", "private_key": "hidden", "preshared_key": "hidden", "mtu": 1420, "check": ["9.9.9.9"]}
  ],
  "groups": [{"name": "private", "members": [{"wan": "sweden", "tier": 1, "weight": 1}], "when_all_down": "block"}],
  "rules": [{"network": "iot", "source": "10.0.20.0/24", "dest": "192.0.2.0/24", "protocol": "tcp", "ports": ["443", "8000-8100"], "via": "private"}],
  "lists": [{"name": "web", "presets": ["cloudflare", "bunny"], "entries": ["192.0.2.7", "203.0.113.0/24"]}],
  "forwards": [{"wan": "wan1", "protocol": "tcp", "port": 443, "to": "10.0.10.5", "to_port": 443, "from": ["web"]}],
  "firewall": [{"from": "lan", "to": "iot", "protocol": "tcp", "ports": ["80"], "action": "accept"},
               {"from": "any", "to": "internet", "to_lists": ["web"], "action": "drop"}],
  "dns": {"tls_upstreams": ["9.9.9.9@dns.quad9.net"]},
  "alerts": {"channels": [{"name": "team", "type": "discord", "url": "https://discord.com/api/webhooks/…", "events": ["wan.down", "wan.up"]}]},
  "updates": {"check": "daily"}
}
```

Rules worth checking in the browser (the router checks all of them again):

- `role` is `wan`, `lan`, `trunk` or `disabled`. A `lan` port has exactly one untagged `network`. A `trunk` port has at least one `tagged` network and may have an untagged one.
- Port names: lower case, at most 12 characters. Network and group names: lower case, digits and `_`, at most 24. Addresses in networks, rules, lists and forwards are IPv4.
- IPv6: `"ipv6": "auto"` on a WAN asks the provider for an address and a prefix (DHCPv6 with prefix delegation, and router advertisements). `"ipv6": "static"` uses `prefix6`, `gateway6` and, if needed, `address6` instead. `"ipv6": {"subnet": N}` on a network gives it subnet N, 0 to 65535, of every delegated prefix; each network needs its own number, and a provider that delegates a /64 only serves subnet 0. Devices configure themselves (SLAAC). A VPN carries IPv6 only with `address6`; a network that uses a VPN without it gets no IPv6 at all, and neither does a network whose devices use a VPN by IPv4 `source`. Inbound IPv6 is closed, and port forwards are IPv4 only.
- At least one WAN. At least one LAN or trunk port must carry a network with `management: true`.
- `path` is 1 to 250, unique across WANs and VPNs, and must not change for an existing one.
- `addressing` is `dhcp`, `static` (needs `address` and `gateway`) or `pppoe` (needs `username` and `password`). `vlan` is optional for all three.
- The API always sends `password`, `private_key` and `preshared_key` as `"hidden"`. Send `"hidden"` back to keep one. Never show, log or store one in the browser beyond the import form.
- VPN names follow the rules for port names and must differ from them. `via` of a VPN is optional and names a WAN; without it the best WAN carries the tunnel.
- To send a whole network through a VPN, put `{"network": "iot", "via": "sweden"}` **first** in `rules`. Only rules without `dest`, `protocol` and `ports` also take the DNS questions along.
- Changing `rules` or `groups` ends all open connections. Say so before applying.
- `when_all_down` is `block` (default) or `default`. `via` of a rule is a WAN port name, a VPN name, a group name or `default`. Group members can be WANs and VPNs.
- Alert channels are off until one is added. `type` is `discord` (`url`, the webhook, `https://` only), `telegram` (`token`, `chat`), `email` (`server`, `port`, `security`, `user`, `password`, `from`, `to`) or `push`. `url`, `token` and `password` are shown as `hidden` like the other secrets; see configuration.md. `events` chooses from `wan.down`, `wan.up`, `vpn.down`, `vpn.up`, `port.unstable`, `config.failed` and `change.undone`. `details: true` allows addresses and device names in its messages. Repeats about the same WAN or VPN within 10 minutes become one summary, and a channel gets at most 20 messages an hour.
- `address` of a forward is one of the `subnets` of its WAN; without it, the forward answers on the WAN's own address only. `outgoing` of a WAN, `[{"address": "203.0.113.42", "from": ["guests", "10.0.10.5"]}]`, says which networks and devices go out with one of them.
- A forward without `from` accepts everyone. `from` names entries of `lists`. A list needs at least one preset or entry.
- Devices in your own networks reach a forward by the WAN's public address too (hairpin). Such connections reach the device from the router's address in its network. A forward without `from` is open to every network. One with `from` is open only to networks with `management: true`, and to addresses in its lists, so that a guest or IoT network cannot get around the limit.
- Networks cannot reach each other unless a firewall rule allows it. They can reach the internet unless a rule blocks it. The first matching rule wins.
- `to_lists` in a firewall rule limits it to destinations in one of these lists, for example to block known bad addresses, or to let a network reach only a few services (an accept with `to_lists`, then a drop). Lists hold IPv4 addresses, so such a rule does not match IPv6. A list in use by a rule cannot be deleted.

### `/api/captures`

`on` is `network:NAME`, `wan:NAME`, `vpn:NAME` or `port:NAME`. `seconds` is 5 to 3600 and `mb` 1 to 500: at the first of the two limits, the recording ends. The rest is optional: `address` (an IP address, a range or a hardware address), `protocol` (`tcp`, `udp`, `icmp` or `arp`), `port`, and `filter`, one more condition in tcpdump's language. Only the first 128 bytes of each packet are recorded, unless `full` is true. The connection between the browser and the router is left out unless `own` is true, except on a port, where packets carry VLAN tags.

A recording is `{id, on, dev, filter, full, seconds, mb, state, started, updated, packets, bytes, dropped, end, problem, lines}`. `state` is `starting`, `running`, `done` or `failed`, and then `problem` says why. `end` is `time`, `size`, `stopped`, or `gone` if the network or connection went away. `lines` are the last packets as text, at most 20 of each second. A filter that tcpdump does not understand is accepted, and the recording then fails with tcpdump's words.

One recording runs at a time. The router keeps 5, each for a day. Every start is noted among the events. The program that records has a user of its own, whose only right is to listen on the network; the one that turns packets into text has no rights at all.

### `/api/terminal`

A shell on the router, for an administrator who wants the command line without SSH. It is off until `terminal` is `on` in the configuration.

- **Who starts it:** not the web server, which has no rights. systemd starts `thermo terminal-run` for each terminal. It checks the setting itself, and a pass that only a login with the right password makes (`thermo auth`). The web server keeps the pass for the session: it cannot make one, or change the name in it. A pass ends after 7 days, with a new password, with the rights of the administrator, and when the router restarts. So whoever takes over the web server can open a terminal only as somebody who logged in, and `sudo` still asks for the password.
- **What it is:** a login of the administrator who is logged in, as over SSH. More rights need `sudo`.
- **Traces:** every opening is an alert (`terminal.opened`), and the journal has the name and the address. What is typed is never logged.
- **The end:** 15 minutes without a key press, logging out, turning it off, or a minute without the browser. What still runs in the foreground is stopped.
- **Whose it is:** only the session that opened it can read it or write to it. At most four are open at a time.

The output comes as events, so a browser whose connection broke goes on where it was, with `Last-Event-ID`. The router keeps what the browser has not confirmed, with `seen` or by coming back. After 256 KiB without that, the command waits. So whoever reads the stream has to send `seen` now and then; the web interface does it every 64 KiB. This also works for a minute after the end, if the browser did not get `end`. For a browser that has it, the terminal is closed: 404.

The 60 second undo covers only `thermo apply`. Other commands take effect at once and stay.

### `/api/tools`

One tool at a time. `via` is the way out, `wan:NAME` or `vpn:NAME`; without it, the router chooses as for its own connections. Every result has `state` (`running`, `done` or `failed`, and then `problem` says why), and `address` if `target` was a name. Lists that are empty are left out.

| `tool` | Needs | Result |
|---|---|---|
| `ping` | `target`, a name or address | `ping`: `{sent, received, min, avg, max, lines}`, in milliseconds |
| `trace` | `target` | `hops`: `[{address, name, sent, received, avg, best, worst}]`, without `address` where a router does not answer |
| `dns` | `target`, `type` (`A`, `AAAA`, `CNAME`, `MX`, `NS`, `SOA`, `SRV`, `TXT`, `CAA`); for an address, its name is looked up. Optional `server`, an address | `dns`: `{server, ms, status, secure, records}`. `status` is `ok`, `nothing` (no such record), `unknown` (no such name), `refused`, `failed`, or the number of the error |
| `port` | `target`, `port` | `open`: `open`, `refused`, `silent` or `unreachable`, and `ms`. TCP only |
| `scan` | `via`: `network:NAME`, up to 1024 addresses | `devices`: `[{address, macs, own}]`. More than one of `macs`: several devices use the address. `own`: another device uses the router's address |
| `speed` | `target`, a device in one of your networks that runs `iperf3 -s` | `speed`: `{down, up}` in bits per second, seen from the device |
| `neighbours` | | `neighbours`: `[{port, protocol, name, about, remote, address}]`, from LLDP and CDP, for 65 seconds |
| `blocked` | `via`: where it comes from, also `network:NAME`. Optional `target` (the device), `to` (both addresses), `protocol` (`tcp`, `udp`, `icmp`), `port` | `findings`, for 60 seconds, see below |

`blocked` marks new connections as they arrive, at most ten packets a second, and nftables tells which rules they meet. So it says what happened, not what the configuration should do. Each finding is `{protocol, from, to, port, result, why, rule, group, text, out, now, answered, count}`. `result` is `passed` (`out` is where to, `answered` whether the other side sent anything back), `router` (the router itself took it), `nowhere` (no way there) or `dropped`. `why` is then `rule` (`rule` is its number, from 1), `policy` (no rule allows it), `router` (not offered to this network), `path` (nothing in `group` works, and it blocks then), `guard` (it would have left by a wrong way), `source`, `invalid`, `crowdsec` or `other` (with the rule as `text`). `now` is the address behind a port forward. The connection between the browser and the router is left out.

The tools run as a user of their own, whose only right is to send and receive raw packets. Only `blocked` runs in the network daemon, because only that may see the firewall.

### `/api/speed-server`

The other end of a speed test: iperf3 on the router, TCP and UDP port 5201, one test at a time.

- `GET` gives `{places, on, until, port, running}`. `places` is where it can be reached: `[{id, name, address}]`, with `id` `network:NAME` or `wireguard:NAME`, and the router's address there. `on` lists the chosen ones, and is empty while it is off.
- `POST` takes `{on, minutes}`, 1 to 240 minutes. An empty `on` turns it off.

It never opens a port to the internet, and is not part of the configuration: it takes effect at once, is off after a restart, and other changes leave it alone. The firewall closes the port when the time is over, also if the server should still run. It runs as a user of its own without any capability.

### `/api/report`

What helps others to find a fault, as `sections`: `[{name, text}]`, with `name` one of `system`, `status`, `config`, `history`, `network`, `firewall`, `services`, `warnings`, `log`, `kernel` and `before` (the last warnings before the last restart). The router sends it to nobody, and keeps no copy. `thermo report` makes the same on the console, also while the network daemon does not run.

Taken out, always: every value that the configuration keeps as a secret, now or in a stored older version, wherever it turns up; PPPoE user names; and what looks like a private key, a token or a login link. Logs of logins are left out, because some people type their password where the name belongs, and so are serial numbers. With `hide`, also public addresses, hardware addresses, mail addresses, the router's name and machine ID, and the names of devices. The same address gets the same number everywhere. Names that no program recognises, such as those of websites or networks, stay: read a report before you give it to someone.
