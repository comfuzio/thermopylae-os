# Configuration reference

The router's whole configuration is one JSON document. `thermo show` prints the running one, `thermo apply FILE` uses a new one with the timed undo, and the web interface edits the same document through the API (see [api.md](api.md)). The router checks everything below before anything changes. A document with several problems gets all of them back at once, one per line.

The definitions are in [`internal/config`](../internal/config). [`internal/config/testdata/full.json`](../internal/config/testdata/full.json) is a complete example that the tests use.

Unknown fields are refused, so a typo cannot be silently ignored. Names are written exactly as here, in small letters (`Management` is refused), and no object may have a name twice. Fields marked *optional* may be left out, and then take the default shown.

```json
{
  "version": 1,
  "hostname": "gate",
  "ports": [
    {"name": "wan1", "mac": "02:00:00:00:00:01", "role": "wan"},
    {"name": "lan1", "mac": "02:00:00:00:00:02", "role": "lan", "network": "lan"}
  ],
  "networks": [
    {"name": "lan", "vlan": 1, "address": "192.168.10.1/24", "management": true,
     "dhcp": {"start": "192.168.10.100", "end": "192.168.10.249"}, "ipv6": {"subnet": 0}}
  ],
  "wans": [{"port": "wan1", "path": 1, "addressing": "dhcp", "ipv6": "auto"}],
  "dns": {"tls_upstreams": ["86.54.11.100@unfiltered.joindns4.eu"]}
}
```

## Top level

| Field | What it is |
|---|---|
| `version` | Always `1`. |
| `hostname` | *Optional*, default `thermopylae`. Lower-case letters, digits and `-`, at most 63, not starting or ending with `-`. |
| `ports` | The network cards, see [Ports](#ports). |
| `networks` | Your networks, see [Networks](#networks). |
| `wans` | Internet connections, see [WANs](#wans). At least one. |
| `through` | *Optional.* VLANs of the provider that go to your own ports, see [Several VLANs from one provider](#several-vlans-from-one-provider). |
| `vpns` | *Optional.* WireGuard tunnels to a provider, see [VPNs](#vpns). |
| `wireguard` | *Optional.* WireGuard servers for your own phone or laptop, see [WireGuard servers](#wireguard-servers). |
| `groups` | *Optional.* Choices of WANs and VPNs, see [Groups](#groups). |
| `rules` | *Optional.* Which way traffic takes, see [Routing rules](#routing-rules). |
| `lists` | *Optional.* Named sets of addresses, see [Address lists](#address-lists). |
| `forwards` | *Optional.* Port forwards, see [Port forwards](#port-forwards). |
| `firewall` | *Optional.* Rules between networks, see [Firewall](#firewall). |
| `countries` | *Optional.* Countries that your networks cannot reach, see [Countries](#countries). |
| `dns` | *Optional.* How the router looks up names, see [DNS](#dns). |
| `dyndns` | *Optional.* Names on the internet that follow the router's address, see [Dynamic DNS](#dynamic-dns). |
| `tunnel` | *Optional.* Services on the internet without an open port, see [Cloudflare tunnel](#cloudflare-tunnel). |
| `alerts` | *Optional.* Where the router sends word when something happens, see [Alerts](#alerts). |
| `updates` | *Optional.* Whether to look for new versions of the system, see [Updates](#updates). |
| `fast_path` | *Optional.* `on` (the default) or `off`. Connections that your devices started and that got an answer skip the firewall rules, which saves processor time. Their first packets are checked as always. Not used for VPNs, port forwards, and WANs with `down_kbit` and `up_kbit`. A changed rule applies at once, with or without it: see [Firewall](#firewall). |
| `terminal` | *Optional.* `on` or `off` (the default). `on` allows a terminal in the web interface: a shell of the administrator who is logged in, without the password again. `sudo` in it still asks for it. See [the API](api.md#apiterminal). |
| `statistics_days` | *Optional.* For how many days the router keeps its load and how much each device exchanged with the internet: 1 to 365, or 30 if left out. Fewer days delete what is older, some minutes after you keep the change. With whom a device talks is never kept, and what it asks the DNS server stays in memory for 24 hours. The latency history has its own, fixed length of a year. |
| `packages` | *Optional.* Optional programs, see [Packages](#packages). |
| `tailscale` | *Optional*, with the package `tailscale` only, see [Tailscale](#tailscale). |
| `netbird` | *Optional*, with the package `netbird` only, see [NetBird](#netbird). |
| `zerotier` | *Optional*, with the package `zerotier` only, see [ZeroTier](#zerotier). |
| `crowdsec` | *Optional*, with the package `crowdsec` only, see [CrowdSec](#crowdsec). |
| `suricata` | *Optional*, with the package `suricata` only, see [Suricata](#suricata). |
| `zabbix` | *Optional*, with the package `zabbix` only, see [Zabbix agent](#zabbix-agent). |
| `beszel` | *Optional*, with the package `beszel` only, see [Beszel agent](#beszel-agent). |
| `containers` | *Optional.* Small services that run on the router, see [Containers](#containers). |
| `disks` | *Optional.* More disks, for the data of containers, see [Disks](#disks). |
| `game_cache` | *Optional.* Keeps downloads of games on the router, see [Game cache](#game-cache). |
| `controllers` | *Optional.* Programs that manage your access points and switches, see [Controllers](#controllers). |
| `tftp` | *Optional.* Files for IP phones, switches and other devices, see [Files for devices](#files-for-devices). |

Names are one of two kinds:
- **Port, VPN names:** lower-case letter first, then letters, digits, `-` or `_`; at most 12. Not allowed: `lo`, `br0`, `all`, `default`, or names starting with `ifb`, `docker`, `podman`, `veth`, `tailscale`, `wt`, `zt`, `thm`, `tmp`, `ct-`, which other software uses.
- **Network, group and list names:** lower-case letter first, then letters, digits or `_`; at most 24. Not allowed for networks: `any`, `internet`.

## Ports

One entry per network card, bound to it by its MAC address, so that the name stays when the kernel numbers cards differently.

| Field | What it is |
|---|---|
| `name` | The port's name, which becomes the interface name. See the name rules above. Unique. |
| `mac` | The card's permanent MAC address, `02:00:00:00:00:01`. Unique. Upper case is accepted and stored in lower case. |
| `role` | `wan`, `lan`, `trunk` or `disabled`. |
| `network` | For `lan`: the one network on this port, untagged. For `trunk`: *optional*, its untagged network. |
| `tagged` | For `trunk`: the networks it carries with their VLAN tag, at least one. Not the untagged one again. |
| `mtu` | *Optional*, default 1500 (1508 for PPPoE if the card allows it). 1280 to 9216. |
| `speed` | *Optional.* The only speed this port offers to the other side, in Mbit/s: 10, 100, 1000, 2500 and so on, as far as the card has it. Without it, both sides agree on the fastest one they share. |

- `wan` ports carry no networks of yours, and each needs an entry in `wans` or `through`.
- `network` and `tagged` may also name an entry in [`through`](#several-vlans-from-one-provider).
- `disabled` ports are down.
- Ports that carry the same network work as a switch: their devices reach each other directly, past the firewall. The processor carries this traffic. If two such ports are connected to each other, for example by two cables to one switch, the router blocks that network on the port that comes later in the list, until the loop is gone. To notice it, the router sends a small broadcast (Ethernet type 0x88B5) out of these ports every 5 seconds. It does not use the spanning tree protocol, and does not see loops inside your own switches.
- At least one `lan` or `trunk` port must carry a network with `management: true`, or you would lock yourself out.

## Networks

| Field | What it is |
|---|---|
| `name` | See the name rules above. Unique. |
| `vlan` | 1 to 4094, unique. Its gateway interface is `br0.<vlan>`. Left out for a network of containers. |
| `address` | The router's address in it, with the network's size: `10.0.20.1/24`. IPv4, a prefix from /8 to /30. It must not be the network's first or last address. It must not overlap anything else that has addresses, see [Addresses used twice](#addresses-used-twice). |
| `dhcp` | *Optional.* Hand out addresses, `{"start": "10.0.20.100", "end": "10.0.20.200"}`: `start` and `end` are the first and last address given out, inside the network, and the range does not contain the router's address. `lease_seconds` is *optional*, at least 120, default 43200 (12 hours). `tftp` is *optional* and tells devices where their files are, see [Files for devices](#files-for-devices). `fixed` is *optional*, see [Fixed addresses](#fixed-addresses). Without `dhcp`, devices need fixed addresses. |
| `management` | *Optional*, default `false`. Devices here may reach the router's SSH and web interface. |
| `kind` | *Optional.* Left out for a VLAN. `containers` for a network of [containers](#containers): a bridge of its own on the router, `ct-<name>`, with no port, no `vlan`, no `dhcp`, no `ipv6` and no `management`. Its name has 12 characters at most. |
| `ipv6` | *Optional.* `{"subnet": N}`: `subnet` gives the network subnet N, 0 to 65535, of every prefix that a WAN has (`ipv6` there). Unique per network. A provider that delegates a /64 only serves subnet 0. A network that uses a VPN without IPv6, or whose devices use a VPN by IPv4 `source`, gets no IPv6; the status says why. |

Networks cannot reach each other unless a [firewall rule](#firewall) allows it.

### Fixed addresses

A device can always get the same address from the router. On the page **Devices**, open a device and choose *Always give it the same address*, or add one that is not there yet.

```json
"dhcp": {"start": "10.0.10.100", "end": "10.0.10.200", "fixed": [
  {"mac": "0a:1b:2c:3d:4e:5f", "address": "10.0.10.20", "name": "Printer", "port": "lan2"}]}
```

| Field | What it is |
|---|---|
| `mac` | The device's hardware address, in lower case with colons. Once per network. |
| `address` | Inside the range or outside of it, but in the network, and not the router's. Nobody else gets it. |
| `name` | *Optional.* Shown instead of the name that the device gives itself. |
| `port` | *Optional.* The only port of the router where this device may be. At any other, the router drops everything it sends, to other devices too. Devices behind one switch can all have the same port. This keeps things where they belong, but it is no lock: a hardware address can be copied. |

**When a device moves.** No router can take an address back: a device keeps it until it asks again. So *Clear addresses* on the page **Devices** does three things:
- It forgets the devices that are not here now. Their addresses are free again.
- It turns the ports of the network off for 3 seconds, if you leave that on. A device on a cable then asks at once, and gets the address you chose.
- When a device asks for an address that no longer fits, the router says no and gives it the right one. This also works after you moved the range.

A device behind a switch or an access point does not notice that the port was off. It asks by itself within 15 minutes, or at once if you turn its Wi-Fi off and on. One that got its address before version 0.2.1 can take half of its lease time, 6 hours if you did not change that.

## WANs

One for each connection to a provider. A port with the role `wan` can have several, each with its own `vlan` and `name`: see [Several VLANs from one provider](#several-vlans-from-one-provider).

| Field | What it is |
|---|---|
| `port` | The port's name. |
| `name` | *Optional*, needed for a second WAN on the same port. What rules, groups and forwards call it. Port name rules, and different from every port. Left out: the port's name. |
| `path` | 1 to 250, unique among WANs and VPNs. Its packet mark and routing table (1000 + path). **Keep it** when you edit a WAN: open connections are remembered by it. |
| `addressing` | `dhcp`, `static` or `pppoe`. |
| `address`, `gateway` | For `static` only: `198.51.100.2/24` and `198.51.100.1`. IPv4, the gateway is not the address itself. |
| `username`, `password` | For `pppoe` only, both needed. Printable text, up to 200 characters. Shown as `"hidden"`; send `"hidden"` back to keep the password. |
| `vlan` | *Optional.* 1 to 4094, if the provider wants the internet tagged. Works with all three kinds of `addressing`. |
| `tier` | *Optional*, default 1, up to 100. The working WANs with the lowest tier carry the traffic, the others wait as backup. |
| `weight` | *Optional*, default 1, up to 100. The share of new connections among WANs of the same tier. |
| `check` | *Optional*, default `["86.54.11.100", "9.9.9.9"]`. IPv4 addresses pinged through this WAN only, every 2 s. Down after 3 failures, up after 5 successes. Their latency, jitter and loss, and the gateway's, are kept for a year: see [api.md](api.md). |
| `down_kbit`, `up_kbit` | *Optional*, both or neither, up to 40000000. What the provider really delivers. They turn on smart queues (CAKE), which shape at 90% of the download and 95% of the upload, see [Smart queues](#smart-queues). |
| `queues` | *Optional*, with `down_kbit` and `up_kbit`. `{"off": true}` keeps the speeds but turns smart queues off. `{"link": "vdsl"}` names the kind of line, see [Smart queues](#smart-queues). |
| `only` | *Optional.* Makes this a service of the provider, such as voice, instead of the internet: a list of IPv4 ranges, `["10.99.0.0/16"]`. Traffic from your networks to them always uses this WAN, and stops when it is down. Nothing else uses it, unless a rule names it. It is not pinged, unless you set `check`. |
| `tv` | *Optional.* The networks that get this connection's TV streams (multicast), `["lan"]`. One WAN at most. See [TV in your networks](#tv-in-your-networks). |
| `subnets` | *Optional.* IPv4 addresses that the provider sends here in addition to `address`: `["203.0.113.40/29", "198.51.100.7/32"]`. The router counts what arrives for each of them. A port forward can answer on one, and `outgoing` can use one. See [Addresses from your provider](#addresses-from-your-provider). |
| `outgoing` | *Optional.* Who goes out with an address of `subnets` instead of the WAN's own: `[{"address": "203.0.113.42", "from": ["guests", "10.0.10.5"]}]`. `from` names networks, and devices by their address. A device comes before its network. |
| `pbit` | *Optional*, default 0, with `vlan` only. The 802.1p priority, 0 to 7, of everything the router sends in this VLAN. |
| `domains` | *Optional*, for a service only. The provider's own names, `["ims.example.gr"]`. The router asks only this service's DNS servers for them, through this WAN. While it is down, such a question is refused, and never goes anywhere else. |
| `dns` | *Optional*, with `domains`. IPv4 addresses of the servers. Left out: the ones DHCP names. Needed with `static` and `pppoe`. |
| `dhcp` | *Optional*, for `dhcp` only: what the provider's server wants to hear, see [DHCP options](#dhcp-options). |
| `ipv6` | *Optional.* `auto` asks the provider for an address and a prefix (router advertisements and DHCPv6 with prefix delegation, also over PPPoE and VLANs). `static` uses the three values below, as hosting providers assign them; not with PPPoE. Left out: no IPv6 on this WAN. |
| `gateway6` | With `static`: the provider's router, often `fe80::1`. Otherwise an address in the subnet of `address6`. |
| `prefix6` | With `static`, *optional*: the subnet for your networks, `/32` to `/64`, such as `2001:db8:1::/64`. The provider must send it to this router. A `/64` is enough for one network, the one with `subnet` 0. |
| `address6` | With `static`, *optional*: the router's own address on this WAN, such as `2001:db8:9::2/64`, or one with `fe80` if the provider sends `prefix6` to that. Without it, the router goes out with its address in your networks. |

### Smart queues

When a download or upload fills the line, packets wait in a queue. Without smart queues that queue is in the provider's box, and every call, game and web page waits behind the download ("bufferbloat"). With them, the router sends a little slower than the line, so the queue is in the router. There CAKE gives every connection and every device its fair share, and short packets go first.

- Enter the speeds the line really delivers, for example from a speed test without anything else running. Too high, and the queue moves back to the provider. Too low, and you lose speed.
- Changing the speeds, the line or `off` does not interrupt the connection.
- `link` adds the bytes the line itself puts around each packet: `ethernet` (default: fibre, Ethernet and most others, 38 bytes), `docsis` (cable, 18), `vdsl` (VDSL2, 22, PTM) and `adsl` (ADSL, 32, in ATM cells). PPPoE adds 8 bytes and a `vlan` 4 by themselves.
- The web interface can measure the delay under load, before and after: **Internet**, the connection, **Test the delay**. It loads the line for about 20 seconds from speed.cloudflare.com.
- On a fast line, shaping costs processor time: an older or small router may not reach the full speed with smart queues on.

### Several VLANs from one provider

Many providers send internet, telephone and TV over one fibre, each in a VLAN of its own. All of them can come in on one `wan` port. Per VLAN there are four ways:

| You have | Use |
|---|---|
| The internet | A WAN with `vlan` |
| The provider's own telephone or TV box | `through`: the VLAN comes out at a port of yours, and the box works as if it were plugged into the fibre |
| Your own telephone or telephone system | A second WAN with `vlan`, `name` and `only` |
| TV on your own devices, without the provider's box | A WAN with `vlan`, `name`, `only` and `tv`: see [TV in your networks](#tv-in-your-networks) |

`through` entries:

| Field | What it is |
|---|---|
| `name` | What `lan` and `trunk` ports call it, in `network` or `tagged`. Network name rules, and different from every network. |
| `port` | The WAN port. |
| `vlan` | The provider's number, 1 to 4094. Nothing else on this port uses it. |
| `as` | *Optional.* The number on your side, on `trunk` ports, if one of your networks already has the provider's number. |
| `pbit` | *Optional*, default 0. The 802.1p priority, 0 to 7, of everything that goes to the provider in this VLAN. |

**The router's firewall does not see this traffic.** The router has no address in such a VLAN: the box belongs to the provider's network, and what is plugged in there is open to it. It cannot reach your networks, and they cannot reach it. Plug in nothing but the provider's box. Multicast, which TV uses, passes.

Internet over PPPoE in VLAN 835, voice in 837 for your own telephone, and TV in 836 for a box at `lan2`:

```json
"ports": [{"name": "wan1", "mac": "02:00:00:00:00:01", "role": "wan"},
          {"name": "lan2", "mac": "02:00:00:00:00:03", "role": "lan", "network": "tv"}],
"wans": [{"port": "wan1", "path": 1, "vlan": 835, "addressing": "pppoe", "username": "me@provider", "password": "..."},
         {"port": "wan1", "name": "voice", "path": 2, "vlan": 837, "pbit": 5, "addressing": "dhcp",
          "only": ["10.99.0.0/16"], "domains": ["ims.example.gr"]}],
"through": [{"name": "tv", "port": "wan1", "vlan": 836}]
```

The numbers are your provider's: ask there, or look at its router. The addresses for `only` are those of its telephone servers. If they have names that only the provider's DNS server knows, put those in `domains`, and let the telephone use the router as its DNS server.

A device that asks another DNS server than the router, or whose network uses a VPN, does not get the names in `domains` either.

Changing, adding or removing one VLAN leaves the others on its port alone: open connections go on. The whole port is interrupted when its untagged connection changes, or when it gets its first PPPoE connection or loses its last, which changes the size of its packets.

#### TV in your networks

With `tv`, a TV, a set-top box or a computer in your own networks can watch the provider's TV, without the provider's box in front of it. Such TV comes as multicast: a device asks for a channel (IGMP), and the router asks the provider for it in its place, then routes the stream to the networks that asked, and nowhere else. Inside a network, the router's switch sends it only to the ports where someone watches. When the last one stops, the router tells the provider, and the stream stops.

```json
{"port": "wan1", "name": "iptv", "path": 3, "vlan": 836, "addressing": "dhcp", "dhcp": {"routes": true},
 "only": ["10.36.0.0/16"], "tv": ["lan"]}
```

`only`, or `dhcp.routes`, are for the provider's other TV servers, such as the program guide: ask the provider, or let its DHCP server say them. `thermo tv` shows who watches which channel.

Good to know:

- What the provider's box needs besides the streams, such as a login of its own, a device of yours may not have. Many providers' TV apps and boxes work only with their own equipment.
- A stream of a channel comes into the router once, and goes once into each network that watches it. Wi-Fi carries multicast slowly: a TV on a cable is better.
- Streams are not protected by the router's VPN: a network that sends everything through a VPN still gets TV from the provider directly.
- Only IPv4, as almost every provider sends TV.

#### DHCP options

| Field in `dhcp` | What it is |
|---|---|
| `vendor_class` | *Optional.* Option 60. Plain text, up to 200 characters. |
| `client_id` | *Optional.* Option 61. Plain text, or bytes as `01:02:03`. Some providers use it as a login, so it is shown as `"hidden"`; send `"hidden"` back to keep it. |
| `routes` | *Optional*, default `false`. Makes this a service, like `only`, and takes its addresses from the provider: options 121 and 249, and the range of the WAN's own address. Ranges larger than /8, or that overlap your networks or anything else on the router (see [Addresses used twice](#addresses-used-twice)), are ignored. The router remembers them, so that nothing takes the internet instead while the service is down. |

Every DHCP WAN understands options 121 and 249 for its gateway. Not supported: options 77, 125 and 90 (authentication).

## VPNs

WireGuard tunnels to a provider. A VPN is a way out like a WAN, but only [rules](#routing-rules) send traffic into it, and when it is down, that traffic stops. `thermo vpn import` and the web interface make these entries from a provider's file.

| Field | What it is |
|---|---|
| `name` | Also the interface name. Port name rules, and different from every port. |
| `path` | As for WANs. |
| `via` | *Optional.* The WAN that carries the tunnel. Left out: the best working one. |
| `endpoint` | The server, `vpn.example.com:51820` or `203.0.113.5:51820`. IPv4 or a name. |
| `public_key` | The server's key, as the provider gives it. |
| `private_key` | Yours. Shown as `"hidden"`; send `"hidden"` back to keep it. |
| `preshared_key` | *Optional.* As `private_key`. |
| `address` | Your IPv4 address inside the tunnel, without size: `10.64.0.2`. Not inside one of your networks. |
| `address6` | *Optional.* Your IPv6 address inside the tunnel. Without it, the tunnel carries no IPv6, and networks that use it get none. |
| `dns` | *Optional.* The provider's DNS server, asked through the tunnel. IPv4, not inside one of your networks. Without it, DNS4EU is asked through the tunnel. |
| `mtu` | *Optional*, default 1420, from 1280 to 9000. |
| `check` | *Optional*, as for WANs, pinged through the tunnel. |

## WireGuard servers

Your own phone or laptop connects to the router from anywhere, and reaches home. Each device is a peer. The web interface shows each one's file as a QR code and as a download; `thermo vpn peer SERVER NAME` prints it.

There can be up to 16 servers, for groups of devices that have nothing to do with each other, such as family and work. Devices of one server do not reach those of another. The router opens each server's port by itself: there is nothing to forward.

| Field | What it is |
|---|---|
| `name` | Lower-case letters, digits or `-`, at most 11, starting with a letter or digit. Unique. The interface is `wgs-` and this name. |
| `off` | *Optional.* `true`: the server keeps its keys and devices, but its port is closed. |
| `port` | *Optional.* The UDP port. Left out: the first from 51820 on that no other server has. With the package `netbird`, whose own WireGuard uses 51820, from 51821 on. |
| `wans` | *Optional.* The names of the WANs on which the port is open. Left out: all of them. |
| `quiet` | *Optional.* `true`: no message when a device connects from a network it never used before. |
| `countries` | *Optional.* From which countries its port can be reached, see [Countries](#countries). |
| `host` | *Optional.* The name or address that devices connect to, `home.example.eu`. Left out: the router's internet address at the moment the file is made. If that address changes, as most home connections' do now and then, use a name that follows it (dynamic DNS). |
| `range` | *Optional.* Private IPv4 addresses for the devices, from /16 to /29. The router has the first. Left out: the first free /24 from `10.100.0.0/24` on, chosen once and then stored. Like every range, it must not overlap anything else, see [Addresses used twice](#addresses-used-twice). |
| `range6` | *Optional.* A private IPv6 /64 for the devices, `fd00::/8`. Left out: `fd3c:9e4b:1a07::/64`, or the next one that is free, `fd3c:9e4b:1a07:1::/64`. A device has the same host number as in `range`. It goes to the internet with the router's own IPv6 address. |
| `private_key` | The router's key. Left out: the router makes one. Shown as `"hidden"`; send `"hidden"` back to keep it. |
| `peers` | The devices, below. |

A peer:

| Field | What it is |
|---|---|
| `name` | Lower-case letters, digits, `-` or `_`, at most 24, starting with a letter or digit. Unique. |
| `address` | *Optional.* Its IPv4 address in `range`. Left out: the next free one. |
| `reach` | `router`: only the router itself (its web interface, SSH and DNS). `networks`: also the `networks` named. `all`: every network, and the internet through home. |
| `networks` | Only with `reach` `networks`: the networks it may reach. |
| `off` | *Optional.* `true`: the device keeps its name, address and keys, but the router does not let it connect. |
| `public_key` | *Optional.* The device's key. Left out: the router makes a key pair, and the file contains the private key. Given without `private_key`: the device keeps its own private key, and the file has none. |
| `private_key` | Made by the router. Shown as `"hidden"`, like the other keys. |
| `preshared_key` | *Optional.* A second key, as WireGuard allows. Shown as `"hidden"`. |

Up to version 0.1.6 there was one server, and `wireguard` was that one object. The router still reads this, as a server with the name `home`. After the next change of the settings, versions before this one cannot read them any more.

**Who tries to get in.** WireGuard gives no answer to anyone without a key. The router counts the addresses that tried in the last 24 hours, and lists nobody as an attacker: the sender of such a packet is easy to forge, and blocking it could lock out one of your own devices. When more than 1,000 unknown senders a second try one server, the router drops the rest and tells you (`wireguard.flood`). Devices that are connected are not affected. New connections of your own can take longer until it ends.

The router remembers for each device the networks from which it connected: the first two numbers of an IPv4 address, or a /32 of IPv6. When it connects from another one, the router tells you (`wireguard.place`), since somebody else may have its key. This list stays on the router.

Devices that reach `networks` or `all` ask the router for names. Traffic from a device to the internet takes the [routing rules](#routing-rules) without `network`, or the default group.

## Groups

A named choice among WANs and VPNs, for rules.

| Field | What it is |
|---|---|
| `name` | Group name rules. Not the name of a WAN, VPN or `default`. |
| `members` | At least one, each `{"wan": NAME, "tier": 1, "weight": 1}`. `wan` names a WAN port or a VPN. `tier` and `weight` work as for WANs, defaults 1. |
| `when_all_down` | *Optional.* `block` (default): the traffic stops, a kill-switch. `default`: it uses the default group. |

The **default group**, named `default`, always exists. It holds every WAN with its own tier and weight, and keeps trying when all of them are down.

## Routing rules

The first rule that matches a **new** connection decides its way out. Connections that no rule matches use the default group. Changing `rules` or `groups` ends all open forwarded connections, because they would keep their old way.

| Field | What it is |
|---|---|
| `via` | A WAN port, a VPN, a group, or `default`. |
| `network` | *Optional.* Only traffic from this network. |
| `source` | *Optional.* Only from these IPv4 addresses, `10.0.20.5/32`. |
| `dest` | *Optional.* Only to these IPv4 addresses, `192.0.2.0/24`. |
| `protocol` | *Optional.* `tcp`, `udp` or `icmp`. |
| `ports` | *Optional*, with `tcp` or `udp` only. Destination ports, `["443", "8000-8100"]`. |

A rule without `dest`, `protocol` and `ports` covers all traffic of its devices: their DNS questions to the router then follow it too, into a VPN for example. To send a whole network through a VPN, put `{"network": "iot", "via": "sweden"}` first.

## Address lists

| Field | What it is |
|---|---|
| `name` | List name rules, unique. |
| `presets` | *Optional.* Premade lists, refreshed daily: `betterstack`, `bunny`, `cloudflare`, `cloudfront`, `fastly`, `gcore`, `github` (webhooks), `mollie`, `pingdom`, `quiccloud`, `statuscake`, `stripe` (webhooks), `uptimerobot`. Only those in use are fetched. |
| `entries` | *Optional.* Your own IPv4 addresses and ranges, `"192.0.2.7"` or `"203.0.113.0/24"`. |

A list needs at least one preset or entry. A list in use cannot be deleted.

## Port forwards

| Field | What it is |
|---|---|
| `wan` | The WAN or VPN whose address is used. |
| `protocol` | `tcp` or `udp`. |
| `address` | *Optional.* An address of the WAN's [`subnets`](#addresses-from-your-provider). Left out: the WAN's own address, and only that. |
| `port` | The port from outside, 1 to 65535. Once per address and protocol. |
| `to` | A device in one of your networks, not the router itself: `10.0.10.5`. |
| `to_port` | Its port, 1 to 65535. |
| `from` | *Optional.* Names of address lists that may connect. Left out: everyone. |
| `countries` | *Optional.* From which countries it can be reached, see [Countries](#countries). With `from` as well, a visitor must pass both. |

Forwards are IPv4 only.

Devices in your own networks reach a forward by the WAN's public address too (hairpin), and the device sees such connections come from the router's address in its network. A forward without `from` is open to every network. One with `from` is open, from inside, only to networks with `management: true` and to addresses in its lists, so that a guest or IoT network can't get around the limit by using the public address.

## Firewall

Networks can reach the internet, but not each other. Rules change that; the first matching rule wins. Traffic from the internet only gets in through port forwards.

| Field | What it is |
|---|---|
| `from` | A network, or `any` for all of them. |
| `to` | A network, `internet`, or `any`. |
| `action` | `accept` or `drop`. |
| `protocol` | *Optional.* `tcp`, `udp` or `icmp`. |
| `ports` | *Optional*, with `tcp` or `udp` only. As for routing rules. |
| `to_lists` | *Optional.* Names of address lists: the rule then matches only destinations in one of them. For example, drop traffic to known bad addresses, or let a network reach only a few services (an accept with `to_lists`, then a drop). Lists hold IPv4 addresses, so such a rule doesn't match IPv6. |

A list in use by a rule cannot be deleted.

**Open connections.** A change works at once: connections that the old rules allowed and the new ones refuse are cut, and everything else goes on. The same happens after a port forward is removed or limited, after a network loses `management`, and when a change is undone. When an address list gets new entries by itself, they apply to new connections.

## Addresses from your provider

A provider can give you more than one public IPv4 address: a subnet such as a `/29`, or single ones. **Settings > Tools > Addresses from your provider** lists them, says which cannot be used and why, and changes the network file of a Proxmox VE host in front of the router.

The way it proposes is *routed*: the Proxmox host keeps its own address and passes all others on to the router. The router's own address is a private one between the two, `172.31.255.2/30`, and stays the same whatever you add later. No address of a subnet is lost. With only one public address, the host passes on every port of it, except those that it keeps for itself.

**IPv6** can go the same way. Hetzner, for example, sends a /64 to every rented server. Add it to the addresses: the host then keeps only one address of it for itself (`/128`), and sends the subnet on to the router, over a private link of its own, `fd5f:41c5:9e07::/64`. In the router, set `"ipv6": "static"`, `"prefix6"` to the subnet, `"gateway6": "fd5f:41c5:9e07::1"` and `"address6": "fd5f:41c5:9e07::2/64"`; the tool does that with one click. A /64 is enough for one network, the one with `"subnet": 0`. From behind the router, the host does not answer at its IPv6 address: use its private one, `172.31.255.1`. This does not work where the provider's gateway is an address of the subnet itself, because then the provider does not send the subnet to the host.

```json
{"port": "wan1", "path": 1, "addressing": "static", "address": "172.31.255.2/30", "gateway": "172.31.255.1", "subnets": ["203.0.113.40/29"]}
```

With `subnets`, the router counts what arrives for each address, also what the firewall refuses. The counters start again after a restart.

**Using them.** The router takes an address of `subnets` as its own as soon as a port forward names it as `address`, or `outgoing` of the WAN does. It then answers pings to it and, where the addresses are on the provider's cable, ARP. All others stay unused.

```json
{"port": "wan1", "path": 1, "addressing": "static", "address": "172.31.255.2/30", "gateway": "172.31.255.1", "subnets": ["203.0.113.40/29"],
 "outgoing": [{"address": "203.0.113.41", "from": ["10.0.10.5"]}, {"address": "203.0.113.42", "from": ["guests"]}]}
```

```json
"forwards": [
  {"wan": "wan1", "address": "203.0.113.41", "protocol": "tcp", "port": 443, "to": "10.0.10.5", "to_port": 443},
  {"wan": "wan1", "address": "203.0.113.42", "protocol": "tcp", "port": 443, "to": "10.0.20.6", "to_port": 443}
]
```

- `outgoing` counts only for what leaves through this WAN. If the device goes out through another one, for example because this one fails, it has the address of that one.
- The WAN's own address and its gateway cannot be used in this way, nor the first and the last address of a subnet that is on the cable.
- A change of `outgoing` is for new connections. Open ones keep their address until they end.
- WireGuard servers and the router's own connections use the WAN's own address.

## Countries

Choose from which countries your open ports can be reached, and which countries your networks cannot reach. A country is its two-letter code in capitals, such as `GR` or `DE` ([ISO 3166](https://www.iso.org/iso-3166-country-codes.html); `XK` is Kosovo).

**Coming in.** A port forward and a WireGuard server each have an optional `countries`, with one of these:

| Field | What it is |
|---|---|
| `only` | Only these countries: `{"only": ["GR", "CY"]}`. An address in no country is refused, too. |
| `except` | Everyone but these: `{"except": ["XX"]}`. |

**Going out.** The object `countries` of the configuration:

```json
"countries": {
  "networks": [{"network": "iot", "block": ["XX", "YY"]}],
  "allow": ["203.0.113.0/24"]
}
```

| Field | What it is |
|---|---|
| `networks` | *Optional.* For each `network`, the countries it cannot reach in `block`. IPv4 and IPv6. |
| `allow` | *Optional.* Addresses and networks that no country rule refuses, in either direction. At most 200. |

- **It is a filter, not a proof.** Anybody can rent a server or use a VPN in a country you allow. Passwords and keys must be as good as before.
- **It can lock you out abroad.** If a WireGuard server only accepts Greece, you cannot reach home from a hotel in Italy.
- **Blocking a country going out can break websites.** Large services answer from many countries, and the data is sometimes wrong. The device is told at once that the connection is refused.
- **Never refused:** your own networks, private addresses, the gateways of your providers, VPN servers given by address, and `allow`. The router's own traffic is not filtered, nor is what your WireGuard devices send to the internet through home.
- **Open connections:** when you change the countries, those that no longer fit are ended. New data applies to new connections.

**The data** is [IP Geolocation by DB-IP](https://db-ip.com), under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). The router downloads it once a month, and only if you use countries or ask for it; DB-IP then sees the router's address. Data that cannot be read, has shrunk or grown a lot, or lacks a country you chose is not used, and the last good one stays. **Until the first download, `only` refuses everyone from the internet**, and the other rules nobody. Without the internet, get `dbip-country-lite` as CSV [from DB-IP](https://db-ip.com/db/download/ip-to-country-lite) and use `thermo countries update FILE`.

`thermo countries` shows how much each rule refused, and whom in the last hour; `thermo countries find ADDRESS` in which country an address is, and which rules refuse it. Many countries at once take memory: the router says so if your choice does not fit.

## Emergency

If the router is under attack, one button cuts every connection at once and refuses new ones: **Under attack?** on the dashboard and the Security page, or on the console:

```
sudo thermo emergency on                    # over SSH: your own address stays connected
sudo thermo emergency on -keep 10.0.10.5    # this one does
sudo thermo emergency on -console           # nobody does
sudo thermo emergency off
```

On the monitor and the serial port of the router, and in the console window of Proxmox VE, nobody has to log in for it: press F9, then Y. Only the console is left then. Ending it needs a login. Whoever can reach that keyboard can do this, as they can also pull the plug, so give the console of the virtual machine only to people you trust.

- **Who stays connected:** the device that asked, and only with the router itself: its web interface, SSH and DNS. It may be in one of your networks, or come through a VPN. Every other login to the web interface ends. A device in your network is recognised by its hardware address (MAC), so stay on the same connection: over Wi-Fi instead of the cable, it is a stranger.
- **Everybody else is offline,** the internet for your own devices included. The router keeps its own connections, for its health checks, alerts, updates, and the VPN that you come through.
- **It lasts until you end it,** also through a restart.
- **What it cannot do:** devices in the same network reach each other through a switch, without the router. And a flood that fills your internet line still fills it; only your provider can stop that.

## DNS

| Field | What it is |
|---|---|
| `tls_upstreams` | *Optional.* Servers asked over DNS-over-TLS, each `address@name`: `9.9.9.9@dns.quad9.net`. Left out: the router asks the responsible servers itself, unencrypted. `thermo setup` chooses DNS4EU. |
| `servers` | *Optional.* Up to 4 DNS servers of your own, such as a Pi-hole: `["192.168.50.2"]`. IPv4 addresses, asked unencrypted, and nobody else is asked. Not together with `tls_upstreams`. The router trusts them: it does not check DNSSEC signatures itself, because a blocked name has none. Names that end in `.lan`, `.home`, `.internal`, `.localdomain` or `.home.arpa` may point into your networks. The server must not ask this router in turn. |

Every network asks the router, which validates answers with DNSSEC (unless you use `servers`), and refuses public names that point into your own networks. Networks that use a VPN ask through the VPN instead.

## Dynamic DNS

Most homes get a new internet address now and then. `dyndns` is a list of names, at most 20, that the router keeps pointing at itself, at a service where you have an account.

| Field | What it is |
|---|---|
| `host` | The complete name, in lower case: `home.example.eu`. Each once. |
| `provider` | The service, see below. |
| `user` | What the service asks for besides the password, see below. |
| `password` | The password, token or key. A secret, shown as `"hidden"`; `"hidden"` keeps it while `provider` and `user` stay the same. |
| `url` | `custom` only: an `https://` address with `{ip}` or `{ip6}` where the router's address goes, and `{host}` for the name. A secret, too, because many services put their key into it. |
| `wan` | *Optional.* The internet connection whose address the name gets. Left out: the one in use, so the name moves when another connection takes over. |
| `ipv6` | *Optional*, default `false`. `true` also keeps the IPv6 address (AAAA record): the router's own, not that of a device behind it. Otherwise that record is left alone. |

| `provider` | `user` | `password` |
|---|---|---|
| `cloudflare` | | An API token with the permissions Zone Read and DNS Write for the domain. The proxy setting of the record stays as it is |
| `desec` | | A token |
| `duckdns` | | The token |
| `dyn` | The user | The updater client key |
| `dynu` | The user | The password for IP updates |
| `dynv6` | | An HTTP token |
| `gandi` | | A personal access token |
| `he` (Hurricane Electric) | | The key of the record |
| `hetzner` | | An API token (Read & Write) of the project with the domain |
| `infomaniak`, `inwx`, `ovh` | The user of the dynamic DNS access | Its password. `inwx` takes IPv4 only |
| `ipv64` | | The update token of the domain |
| `namecheap` | The domain, `example.com` | The Dynamic DNS password. IPv4 only |
| `noip` | The user | The password |
| `porkbun` | The API key | The secret API key |
| `strato` | The domain | The DynDNS password |
| `custom` | *Optional* | *Optional* |

- The router writes to a service only when the address changes, and once in 28 days so that the name is not forgotten. If the service refuses, the router stops, because services block clients that go on. It tries again when the settings change, or when you ask for it on the page Internet.
- A name with several A or AAAA records is not touched at `cloudflare`, `gandi`, `hetzner` and `porkbun`.
- **Behind another router,** this router does not know its internet address. It then asks `checkipv4.dedyn.io`, which belongs to deSEC, a non-profit in Berlin, every 5 minutes. The other router must still forward the ports.
- **If your provider shares the address among customers** (100.64.0.0/10, also called CGNAT), nobody can reach you over IPv4, with or without a name. The router says so and sends nothing. IPv6 still works, or a VPN such as NetBird or Tailscale.
- A WireGuard server without a `host` uses the first name that leads to it.
- Everybody can look up a name, and with it where you are connected.

## Cloudflare tunnel

A tunnel puts web pages of yours on the internet under your own domain, without an open port, and also behind an address that your provider shares among customers. The program `cloudflared` connects from the router to Cloudflare, and visitors come through that connection. The page **Settings > Cloudflare tunnel** sets it up and has a guide with the steps at Cloudflare.

```json
"networks": [{ "name": "tunnel", "kind": "containers", "address": "10.89.255.1/24" }],
"containers": [{ "name": "cloudflared", "image": "docker.io/cloudflare/cloudflared:latest", "network": "tunnel", "address": "10.89.255.2", "command": ["tunnel", "run"] }],
"tunnel": { "container": "cloudflared", "token": "eyJ…", "to": [{ "address": "10.0.10.20", "port": 8123 }] }
```

| Field | What it is |
|---|---|
| `container` | The [container](#containers) that runs `cloudflared`. It is alone in its network, because containers of one network reach each other without the firewall, and it has no `from`. |
| `token` | The token of the tunnel, from Cloudflare. A secret, shown as `"hidden"`; `"hidden"` keeps it while the container's image stays the same, apart from its version. |
| `to` | *Optional.* What the tunnel may reach in your networks: at most 50 times an `address` and a TCP `port`. |

- **The tunnel reaches only what is in `to`,** and the internet. That comes before all rules of the firewall, so no rule opens more, and neither does a port forward or a setting at Cloudflare. The network in front of the router, such as a modem's page, is refused, too. The router itself answers only questions for names (DNS): use a VPN for its page.
- **A page in a tunnel is open to everybody** until an application in Cloudflare Access protects its name. Make that first, and the route after it.
- **Cloudflare can read all that goes through the tunnel,** and it is a company in the USA. If only you need a service, use a VPN: then nothing is on the internet.
- Your service sees the address of the container as its visitor. Suricata and [countries](#countries) see only Cloudflare.
- The router asks `cloudflared` every 10 seconds how many connections it has to Cloudflare, usually four. It needs port 7844 outwards, over UDP or TCP.
- On its free plan, Cloudflare takes at most 100 MB per upload, and it does not allow serving video or many large files this way.
- The router does not update the program by itself: use the page Containers.

## Alerts

The router always keeps its own list of alerts, for the web interface and `thermo alerts`. `channels` also sends them elsewhere. Without a channel, nothing leaves the router.

| Field | What it is |
|---|---|
| `name` | The channel's name, used once: lower-case letter first, then letters, digits or `_`; at most 24. |
| `type` | `discord`, `telegram`, `email`, or `push` (notifications in browsers that show the web interface). |
| `url` | `discord` only. The webhook that Discord shows for the channel. Whoever has it can post there, so it is shown as `"hidden"`; send `"hidden"` back to keep it. |
| `token` | `telegram` only. The bot's token, as BotFather gives it: `123456789:AA…`. A secret, shown as `"hidden"`. |
| `chat` | `telegram` only. Where the bot writes: a chat's number, such as `-1001234567890`, or a public channel's `@name`. The bot must be a member. |
| `server` | `email` only. The mail server that sends, such as `smtp.example.com`. Mail is always encrypted; the router checks the server's certificate. |
| `port` | `email` only. *Optional*: 587 with `starttls`, 465 with `tls`. |
| `security` | `email` only. *Optional*: `starttls` (default) or `tls` (encrypted from the start). There is no unencrypted choice. |
| `user`, `password` | `email` only. *Optional*: the login at the mail server, both or neither. The password is shown as `"hidden"`; `"hidden"` keeps it only while `server`, `port`, `security` and `user` stay the same, so it never goes to another server. |
| `from` | `email` only. The sender, such as `"Router <router@example.com>"`. Many servers accept only their own addresses. |
| `to` | `email` only. One to 10 addresses. |
| `events` | What to send, at least one: `wan.down`, `wan.up` (internet connections and provider services), `vpn.down`, `vpn.up`, `port.unstable` (the link of a port was lost 5 times within 10 minutes), `wireguard.flood` and `wireguard.place` (see [WireGuard servers](#wireguard-servers)), `config.failed` (the configuration did not start, so another one runs), `change.undone` (nobody confirmed a change), `terminal.opened` (someone opened the terminal in the web interface), `emergency` (someone cut every connection, or ended that), `dyndns.stuck` (a name no longer follows the address, see [Dynamic DNS](#dynamic-dns)). |
| `details` | *Optional*, default `false`. `true` allows addresses and device names in the messages. |

A `push` channel needs nothing more here. Browsers sign up for it in the web interface, under Settings, Alerts: the browser asks whether to allow notifications, and then gets them even with the tab closed. That needs a browser that trusts the router's certificate. The router makes its own key for this (VAPID) and keeps it; the push service of the browser's maker carries the messages, encrypted so that it cannot read them. A settings file (`thermo export`) holds the secrets of every channel, but not the browsers: after an import onto another router, turn notifications on again in each browser.

### Blocking

`blocking` keeps devices from reaching advertisers, trackers and the like: the router's DNS server answers "no such name" for the names on chosen lists. It works for every device, without anything installed on it. It decides by name only, so it cannot remove an ad that comes from the same name as the page.

```json
"dns": {"blocking": {
  "lists": [{"name": "ads", "preset": "hagezi_light"}, {"name": "school", "url": "https://example.org/blocked.txt"}],
  "allow": ["shop.example.com"], "block": ["games.example"],
  "networks": [{"network": "home", "lists": ["ads"], "force": true, "block_bypass": true}, {"network": "kids", "lists": ["ads", "school"]}]
}}
```

| Field | What it is |
|---|---|
| `lists` | Lists of names. Each has a `name` (lower case, up to 24 characters) and either `preset`, a well-known list, or `url`, a list of your own on the web. |
| `preset` | `hagezi_light` (ads, tracking and malware; breaks almost nothing), `hagezi_normal`, `hagezi_pro`, `hagezi_threats` (malware, scams and phishing only; very large), `stevenblack`, `adguard`. HaGeZi and AdGuard are GPL-3.0, Steven Black is MIT. |
| `url` | A web address. The list may be a hosts file (`0.0.0.0 name`), one name per line, `*.name`, or `\|\|name^` lines. Other lines are skipped. |
| `allow` | *Optional.* Names that always get their answer, with every name below them, whatever the lists say. |
| `block` | *Optional.* Your own names to block, with every name below them, on every network in `networks`. |
| `networks` | The networks that block. A network that is not here gets every answer. |
| `lists` (in `networks`) | The lists this network uses. |
| `force` | *Optional.* Devices that ask another DNS server get the router's answer anyway, and DNS over TLS (port 853) and IPv6 DNS are refused, so that they fall back to the router. |
| `block_bypass` | *Optional.* Blocks the known services for encrypted DNS (DNS over HTTPS), by name and by address, from [HaGeZi's list](https://github.com/hagezi/dns-blocklists). Firefox is also told not to use its own. |

The router downloads the lists it uses a few minutes after starting, then once a day, or now with `thermo dns update`. A list that fails to download, turns out to be a web page, or shrinks to less than half keeps its last good copy. Until the first download, a list blocks nothing. The DNS server keeps every name in memory, so a list that does not fit is left out, and the status says so: a router with 2 GB has room for about 350,000 names, one with 8 GB for four times as many. `hagezi_threats`, with almost a million names, needs 8 GB. If the DNS server runs out of memory all the same, it starts again without lists, until you choose others or restart the router. `thermo dns` shows the lists, how many questions each device asked in the last 24 hours, and the names that were blocked most; `thermo dns pause 5` turns blocking off for five minutes, `thermo dns pause off` on again.

An exception that a list makes for itself (`@@\|\|name^`) counts for that list only: another list can still block the name. Use `allow` for what you want to open. Prefer `https://` for a list of your own: with `http://`, anyone on the way can change what it blocks.

**With a DNS server of your own**, such as a Pi-hole in `servers`, both block. The router's lists come first and network by network, and the router asks your server for every other name. So a name in `allow` can still be blocked there. `force` and `block_bypass` do not apply to your server itself, which must be able to ask others on the internet; if it uses IPv6 for that, let it use IPv4. Names that your server blocks are not in the counters.

Where a VPN rule sends a network's DNS questions to the VPN's server, that server answers them, so the router's lists do not apply there.

## Updates

| Field | What it is |
|---|---|
| `check` | *Optional.* `daily` (default): the router asks our server once a day for a new version of itself and tells you. `never`: only when you ask. Our server counts these checks per day and kind of processor, to know about how many routers there are. It does not keep who asked. |

Installing a version, and restarting into it, is always up to you: see "Updates of the system" in the [README](../README.md).

## Addresses used twice

Many things bring addresses of their own: your networks, a WAN with a fixed address, what a service of the provider is for (`only`), the addresses of a VPN tunnel and its DNS server, and the packages Tailscale and NetBird (the `range` of each) and ZeroTier (the `range` of each network). The router refuses a configuration in which two of them overlap, and names both and which one to change. These may overlap:

- two VPN tunnels: providers often give every customer the same address;
- WANs and services of the provider, with each other;
- Tailscale and the provider's WANs and services: Tailscale gives each device a single address, so the provider's carrier-grade NAT can use the same range.

A configuration that the router stored before a rule here existed still starts, so that an update never leaves the router closed. It cannot be applied again until the conflict is gone.

Where the router chooses a range itself, it takes one that nothing uses, starting at `10.100.0.0`. For NetBird and ZeroTier, whose servers choose, the web interface shows such a free range to set there.

## Packages

| Field | What it is |
|---|---|
| `name` | The program: `beszel`, `crowdsec`, `netbird`, `tailscale`, `suricata`, `zabbix` or `zerotier`. Once each. For `netbird` and `tailscale` together, see [both](#tailscale-and-netbird-together). |
| `version` | Its version, such as `1.106.6`. The router must have it already: the web interface and `thermo package install NAME` fetch it first, then change the configuration. |

Leaving a package out removes it. Its data stays until `thermo package wipe NAME`. See [packages](../packages/README.md).

## Tailscale

| Field | What it is |
|---|---|
| `control_url` | *Optional.* Your own Headscale server, `https://headscale.example.eu`. Left out: Tailscale's. |
| `hostname` | *Optional.* This router's name in the tailnet. Left out: its own `hostname`. |
| `manage` | *Optional*, default `false`. The tailnet may reach SSH and the web interface of the router. |
| `networks` | *Optional.* Names of your networks that the tailnet may reach. Left out: none. |
| `range` | *Optional*, default `100.64.0.0/10`. The part of `100.64.0.0/10` that all devices of your tailnet have their addresses in, `/24` or larger, like `100.64.0.0/16`. Only for a tailnet with an [IP pool](https://tailscale.com/kb/1304/ip-pool). |

Logging in is not part of the configuration: use the web interface or `thermo tailscale login`. With this package, no network may use addresses in `range`. Devices in your networks cannot open connections to the tailnet. Only Tailscale's own addresses are let in: `range`, and `fd7a:115c:a1e0::/48` for IPv6. The status names devices with an address outside `range`: they do not reach the router over IPv4.

## NetBird

| Field | What it is |
|---|---|
| `management_url` | *Optional.* Your own NetBird server, `https://netbird.example.eu` or with a port. Left out: NetBird's, `https://api.netbird.io:443`. |
| `hostname` | *Optional.* This router's name in NetBird, used when it joins. Left out: its own `hostname`. |
| `manage` | *Optional*, default `false`. NetBird peers may reach SSH and the web interface of the router. |
| `networks` | *Optional.* Names of your networks that NetBird peers may reach. Left out: none. In NetBird, also add a network route for them through this router. |
| `range` | *Optional*, default `100.64.0.0/10`. Where your NetBird network takes its addresses from: the "Network Range" in its dashboard, under Settings, Networks. A private range of `/24` or larger, like `10.100.0.0/16`. |

Logging in is not part of the configuration, and a setup key is never stored: use the web interface or `thermo netbird login`. With this package, no network may use addresses in `range`, and only those addresses are let in from NetBird. If NetBird's server gives the router an address outside it, the router stops NetBird and says which range it saw.

NetBird's own access policies do not apply on the router: its own firewall, DNS, routes, SSH and remote desktop are off, and the router stops NetBird if any of them is not.

### Tailscale and NetBird together

Both take their addresses from `100.64.0.0/10`, which reaches from 100.64.0.0 to 100.127.255.255. If two devices, one in each, had the same address, the router could not tell them apart. So each needs a part of its own:

- **Give Tailscale a part.** In its admin console, set an [IP pool](https://tailscale.com/kb/1304/ip-pool) for all devices, and give devices that are outside it another address, under Machines. Then enter that part as the `range` of `tailscale`, and what NetBird's dashboard shows as the `range` of `netbird`. NetBird's addresses stay.
- **Or move NetBird** out of the way in its dashboard, under Settings, Networks, and enter the new range as the `range` of `netbird`. Every NetBird device then gets a new address. Until the router knows the new range, nobody reaches it through NetBird, so do this from your own network.

```json
"tailscale": {"manage": true, "range": "100.64.0.0/16"},
"netbird": {"manage": true, "range": "100.91.0.0/16"}
```

## ZeroTier

Only with the package `zerotier`. `zerotier` is a list of the ZeroTier networks the router is in, at most 8:

| Field | What it is |
|---|---|
| `name` | Ours, up to 12 lower-case letters and digits. Its interface is `zt-` and the name. |
| `id` | The network ID, 16 digits and letters `a` to `f`, as its controller shows it. |
| `range` | Where its controller gives out addresses, such as `10.147.17.0/24`: a private range of `/30` or larger. The web interface suggests one that nothing on the router uses. |
| `manage` | *Optional*, default `false`. Members of this network may reach SSH and the web interface of the router. |
| `networks` | *Optional.* Names of your networks that its members may reach. Left out: none. In the controller, also add a route for them through this router's ZeroTier address. |

Joining is part of the configuration; the network's controller then has to approve the router, by its node ID, which the web interface and `thermo status` show. The router takes the addresses the controller gives it, and nothing else: no routes to the internet or to public addresses, no DNS settings, no default route. If the controller gives it an address or a route outside `range`, the router leaves the network and says what it saw. Only addresses in `range` are let in from it, and no network may use them.

Removing a network from the list leaves it. Removing the package leaves every network. The router keeps its ZeroTier identity, and with it its node ID, until you delete the package's data.

## CrowdSec

Only with the package `crowdsec`. Without this section, CrowdSec talks to nobody and blocks whom the router itself notices.

| Field | What it is |
|---|---|
| `community` | *Optional.* The addresses that other users of CrowdSec noticed. `off` (default): not used. `receive`: the short list, up to 3,000 addresses; the router registers with CrowdSec, a French company. `share`: the router also reports who tried many ports, and gets the full list if it does so regularly. |
| `allow` | *Optional.* Up to 200 addresses or networks that are never blocked and never reported. |

Your own networks, private addresses, the gateways of your providers and VPN servers given by address are never blocked either. Only connections that start on the internet are refused.

Blocking an address by hand, lifting a block and joining the CrowdSec console are not part of the configuration: they work at once, in the web interface or with `thermo crowdsec`. Blocks by hand are never reported. The console works through the shared list, so `community` must not be `off`; once joined, the router also uses the blocklists you choose in the console. On a paid plan of the console, CrowdSec also takes orders from it to block and unblock addresses; the same limits apply, so your own networks are never blocked. To leave, remove the router in the console.

## Suricata

Only with the package `suricata`. Without this section, Suricata watches in IDS mode with every rule.

| Field | What it is |
|---|---|
| `mode` | *Optional.* `ids` (default): Suricata reads a copy of the traffic of your networks and tells what it notices; it never slows the traffic down. `ips`: the traffic that the firewall lets through waits for Suricata, which also stops connections of malware, of its servers, and of attacks. Slower: see [the package](../packages/README.md#suricata). |
| `ignore` | *Optional.* Up to 1,000 numbers (`sid`) of rules that are turned off, such as one that is wrong for your network. |
| `kinds` | *Optional.* What to do about traffic that is no attack, but that some do not want: `torrents` (file sharing between users, default `tell`), `tor`, `games` and `chat` (default `off`). Each is `off`, `tell` (an alert of low importance) or `stop`, which needs the mode `ips`: `{"torrents": "stop", "tor": "tell"}`. Suricata sees typical signs; a program that hides well gets past it. Rules on malware always work, also those about such programs. |
| `except` | *Optional.* What Suricata leaves alone, and does not protect. `devices`: up to 200 hardware addresses (MAC). `networks`: names; their traffic with networks that Suricata watches is still looked at. `{"devices": ["02:00:00:00:00:01"], "networks": ["guests"]}`. A connection that is open when you change this in IPS mode may keep the old setting until it ends. |

Suricata watches the networks: the traffic between them, and between them and the internet, the VPNs and the tailnets, but not TV. In IPS mode, only rules on malware, stolen logins and attacks stop a connection; the others only tell. What is stopped is that one connection, never the device, its address or a VPN. The way to the router itself (its page, SSH, and its own VPN tunnels) never goes through Suricata, so it cannot lock you out, also long after the 60 seconds in which a change can be undone. VPN tunnels of devices are not looked at in IPS mode: WireGuard, Tailscale and NetBird on any port, IPsec, and OpenVPN and ZeroTier on their usual ports. What comes out of the router's own VPNs into your networks is looked at like other traffic. If Suricata stops or crashes, traffic flows on without it. If it hangs in IPS mode, traffic waits for about ten seconds, until the router starts it again.

The rules are [ET Open](https://rules.emergingthreats.net/), the free rules of Emerging Threats. The router fetches them once a day, checks that Suricata reads them, and only then uses them; otherwise it goes on with the last good ones. What stops a connection is up to the router alone: a rule file can only add rules that tell, and rules that would hide traffic from the others are left out. A router without the internet takes them from a file: `thermo suricata-rules FILE`, with the file `emerging.rules.tar.gz` for Suricata 8.

## Zabbix agent

Only with the package `zabbix`. Without this section, the agent does not run.

| Field | What it is |
|---|---|
| `server` | The IPv4 address of your Zabbix server or proxy, version 7.0 or newer. With `send` alone, it may be a name. |
| `from` | *Optional.* Names of networks and VPNs from which the server may ask the agent, on TCP port 10050. The port opens for the address of the server only. |
| `send` | *Optional.* `true`: the agent connects to the server by itself, on TCP port 10051, for example across the internet or through a VPN. At least one of `from` and `send` is needed. |
| `host` | *Optional.* The name of the router in Zabbix. Default: `hostname`. It is also the identity of the key. |
| `key` | *Optional.* The key (PSK) that encrypts every connection, as 64 digits from 0 to f. Left out, the router makes one. It is shown as `hidden`; `thermo zabbix` shows it to root. |

The web interface has the template to import into Zabbix. The router tells whether its internet connections and VPNs are up, their delay and loss over the last five minutes, its ports, services, temperature, memory, space, the time it runs, whether a change waits for confirmation, and an update that waits. These values are renewed every 30 seconds. The server cannot ask for anything else, and cannot change or run anything. No addresses and no names of devices are among the values, but the names of your ports, connections and VPNs are.

A Zabbix server behind this router cannot tell you that the internet is down. For that, something outside must watch.

## Beszel agent

Only with the package `beszel`. Without this section, the agent does not run.

| Field | What it is |
|---|---|
| `hub` | The address of your Beszel hub, as in the browser: `https://beszel.example.org`, or `http://10.0.10.5:8090` inside your networks and VPNs. A public address needs `https`, with a certificate that browsers accept. |
| `key` | The public key that the hub shows under Add System, `ssh-ed25519` and 68 characters. The router answers only the hub that has its other half. |
| `token` | The token that the hub shows there. It is shown as `hidden`. If you change `hub`, enter the token again: the router gives it to no other hub. |

The router connects to the hub, and no port opens. The hub sees the name of the router, its kernel and processor, how busy it is, memory, the space on `/var`, temperatures, and the traffic of each port. What goes through the router counts twice in the total: once at the port where it comes in, and once where it goes out. For the internet connections and VPNs themselves, see [Zabbix agent](#zabbix-agent).

The agent is Beszel's own, built without the parts with which a hub could read logs, look at services and containers, or open connections into your networks ("network monitors"). Those pages of the hub stay empty for this router.

## Containers

Small services, such as a DNS filter or a home automation server, run on the router itself with Podman. Each container runs in a [network](#networks) with `"kind": "containers"`, which is like your other networks: it reaches the internet, it asks the router for names, and nothing reaches it unless a [firewall rule](#firewall), `from` below, or a [port forward](#port-forwards) to its address allows it. No container is ever reachable from the internet by itself, and none can reach the router's SSH or web interface.

```json
"networks": [{"name": "apps", "kind": "containers", "address": "10.89.0.1/24"}],
"containers": [
  {"name": "web", "image": "docker.io/library/nginx:1.27", "network": "apps", "address": "10.89.0.10",
   "ports": ["80"], "from": ["lan"], "volumes": ["html:/usr/share/nginx/html"], "memory_mb": 128}
]
```

| Field | What it is |
|---|---|
| `name` | Like a network name. Unique. Podman and the journal know the container by it, and its service is `thermo-container@<name>`. |
| `image` | The image with its registry, such as `docker.io/library/nginx:1.27` or `ghcr.io/home-assistant/home-assistant:stable`, so that Podman never has to guess where it comes from. Each part starts with a letter or a digit. May end in `@sha256:...`. It is downloaded the first time the container starts. |
| `network` | A network with `"kind": "containers"`. |
| `address` | Its fixed IPv4 address there: not the router's, and not used by another container. |
| `ports` | *Optional.* What the networks in `from` may reach: `"80"` (TCP), `"53/udp"`, `"8000-8100/tcp"`. |
| `from` | *Optional.* Names of other networks that may reach `ports`. Left out: none. |
| `command` | *Optional.* A list of words, instead of the image's own command. |
| `env` | *Optional.* Environment variables, `{"TZ": "Europe/Athens"}`. `thermo show` shows them, so they are no place for a password you want to keep from other administrators. No other user of the router can read them; a password in `command` could be read by all of them. |
| `volumes` | *Optional.* Data that is kept over restarts, updates of the image and of the router: `"name:/path"`, or `"name:/path:ro"` for read only. The folder is `/var/lib/containers/thermo/<container>/<name>`. `"name@disk:/path"` keeps it on one of your [disks](#disks) instead. Folders of the router cannot be given to a container. |
| `memory_mb` | *Optional*, default 256. The most memory it may use, 16 to 262144. A container that takes more is stopped and started again. |
| `shm_mb` | *Optional*, default 64. The size of `/dev/shm` in MB, the memory that the programs in the container share with each other. Video recorders and some databases need more, and otherwise stop with "Bus error". It counts towards `memory_mb`, and can't be more. |
| `cpus` | *Optional*, default 1. How many processor cores it may use, such as `0.5`. |
| `stopped` | *Optional*, default `false`. The container is kept, but does not run. |
| `systemd` | *Optional*, default `false`. For an image that starts systemd, like a whole small computer; others don't need it. It gets no more rights: only 65,536 users of its own and its own part of the control groups. Choose it before the first start: volumes made without it have other owners. |

How the router keeps routing:
- All containers together get at most half of the memory, and never swap. When they need more, the kernel stops one of them, never a part of the router.
- They get a small share of the processors whenever the router's own programs need them.
- Root in a container is an unprivileged user of the router (Podman's `--userns=auto`). Containers never get the router's devices, folders or network.
- Containers in one network reach each other, on every port, like devices of one network. Give a container that should be alone a network of its own.
- Images and volumes are on `/var`, which updates of the router leave alone. Where `/var` is btrfs, they may use at most half of it, downloads included, so that they cannot fill the disk under the configuration. That is set up at every start of the router, so it also counts what you download with Podman by hand. A container cannot make btrfs subvolumes or snapshots, which would be outside of that limit.

`thermo container` shows how each one is; `thermo container logs NAME` what it wrote; `thermo container update NAME` downloads its image again and restarts it if the image changed. Nothing is updated by itself. `thermo compose FILE` turns a compose file into entries for `containers`, and says what it left out; the web interface does the same.

## Disks

A second disk keeps the data of containers that need much room, such as a [game cache](#game-cache) or video recordings. What is on it does not count towards the limit for containers on the router's own disk.

```json
"disks": [{"name": "games", "uuid": "0f0e0d0c-0b0a-4908-8706-050403020100"}]
```

| Field | What it is |
|---|---|
| `name` | Like a network name. Unique. Volumes use it: `"cache@games:/data/cache"`. |
| `uuid` | The UUID of the disk's file system. `thermo disk prepare` and the web interface tell it. |

**A new, blank disk is taken into use by itself.** The router finds it, also while it runs, makes it ready, and adds it to the configuration as `data`, `data2` and so on. Blank means: no partitions and no file system, and only zeros (or only ones) at its start, at its end, and in 256 places between. A USB disk is never taken by itself.

**About every other disk, the router asks.** The page Game cache shows what is on it. You choose: use it as it is (if a router made it ready before), erase it and use it, or leave it alone. Until then nothing on it is touched. A disk that you take out of the settings is not taken again by itself.

**What erasing does.** On the page Game cache, or with `thermo disk prepare /dev/sdb games`, the router deletes everything on it and makes one btrfs file system. It never offers a disk that it uses itself, and asks for the name before it erases one. This happens at once, and undoing the configuration does not bring the data back. A disk that was made ready before, also by another router, can be used again without erasing it.

`thermo disk` lists the disks in the router. If a disk is missing, also when it is pulled out while in use, routing goes on, and only the containers that keep data on it wait for it. The disk is mounted under `/run/thermo-disks/<name>`; a container's data is in `containers/<container>/<volume>` there. There is no RAID and no copy: if the disk breaks, what is on it is lost. A backup of the settings does not contain it.

## Game cache

Keeps downloads of games on the router, so that a second PC, or a new installation, gets them from there and not from the internet. It is [LanCache](https://lancache.net), in a [container](#containers) that the page Game cache makes for you. `game_cache` tells the router's DNS server to answer the address of that container for the names of the game services.

```json
"disks": [{"name": "games", "uuid": "0f0e0d0c-0b0a-4908-8706-050403020100"}],
"containers": [{"name": "lancache", "image": "docker.io/lancachenet/monolithic:latest", "network": "apps", "address": "10.89.0.20",
  "ports": ["80", "443"], "from": ["lan"], "volumes": ["cache@games:/data/cache", "logs@games:/data/logs"], "memory_mb": 1024, "cpus": 2,
  "env": {"UPSTREAM_DNS": "10.89.0.1", "CACHE_DISK_SIZE": "900g", "MIN_FREE_DISK": "50g", "CACHE_INDEX_SIZE": "225m", "NGINX_WORKER_PROCESSES": "2"}}],
"game_cache": {"container": "lancache", "networks": ["lan"]}
```

| Field | What it is |
|---|---|
| `container` | The container with LanCache. It needs the ports 80 and 443, and every network below in its `from`. `UPSTREAM_DNS` must be the router's address in the container's own network: there, names have their real answers. |
| `networks` | The networks whose devices use the cache. Not one for containers. |
| `services` | *Optional.* Only these: `steam`, `epicgames`, `blizzard`, `riot`, `origin` (EA), `uplay`, `rockstar`, `cod`, `xboxlive`, `sony`, `nintendo`, `wsus` (Windows Update), `wargaming`, `warframe`, `pathofexile`, `square`, `arenanet`, `teso`, `bsg`, `frontier`, `daybreak`, `nexusmods`, `neverwinter`, `cityofheroes`, `renegadex`, `blur`. Left out: all. The page has ready-made choices: only games, only for PCs, only for consoles, only Windows updates. |
| `preload` | *Optional.* Loads games ahead, see below: `from` are the services, `steam`, `epicgames` and `blizzard` (Battle.net), and `at` is a time of day, such as `"04:00"`, to get new versions of the chosen games. Without `at`: only when you ask. |

The cache works through DNS, and the router's own DNS server does that part: you need no `lancache-dns` or other second server. The router must be the only DNS server of a device, as it is when the device gets its address from the router. A Pi-hole or AdGuard Home in between must ask the router. To test it, `nslookup lancache.steamcontent.com` on a PC must answer the address of the container.

What to know:
- **If the cache fails, games come from the internet.** The router asks it every five seconds. When it does not answer twice, or its disk is gone, names get their real answers again. Devices notice within about a minute; a download that is running may stop and must be continued.
- **Only the second download is faster,** and only what a service sends without encryption is kept. Encrypted downloads pass through unchanged and are not kept. Which is which is up to each service.
- Only these services can be kept, not all traffic: websites, videos and most apps are encrypted between the device and the server.
- Devices must ask the router for names. One with its own encrypted DNS does not use the cache; [`force` and `block_bypass`](#blocking) help there. A network whose DNS questions go to a VPN does not use it either.
- What the cache fetches leaves through the default WAN, also for a network with a [routing rule](#routing-rules) of its own.
- LanCache exists for x86-64 only, not for ARM. It gets its image from Docker Hub, and lists of names from [uklans/cache-domains](https://github.com/uklans/cache-domains) on GitHub, as the router does.
- A name in `allow` of [DNS blocking](#blocking) gets its real answer, so it bypasses the cache.

`thermo cache` shows whether it works, and how much came from the cache and from the internet, by service. The router reads that from LanCache's log, which also has the addresses of the devices and what they downloaded; it is emptied when it reaches 32 MB.

### Loading games ahead

The router can fill the cache with a game before anybody wants it: ask for it on the page Game cache, for example from a phone over your VPN, and your PC gets it from the router later. This uses programs of [tpill90](https://github.com/tpill90) (MIT), one for each service. They run in a container that shares the network of the cache, and throw away what they download, because the cache keeps it.

```json
"game_cache": {"container": "lancache", "networks": ["lan"], "preload": {"from": ["steam", "blizzard"], "at": "04:00"}}
```

- **Steam and Epic Games** give out only games that you own, so log in once, in a terminal of the router: `sudo thermo preload choose steam`. You also choose games there. What you type goes to that program. It keeps a key for the login in `/var/lib/containers/thermo-preload`, which only root can read; `sudo thermo preload forget steam` deletes it. A game of Steam can also be added on the page, with its address in the shop.
- **Battle.net** needs no login.
- The chosen games are not part of the configuration: a change works at once, and an exported configuration does not have them.
- One service loads at a time. What is new in a chosen game is loaded, the rest is skipped.
- What was loaded ahead counts as "from the internet" in the numbers of the cache.

`thermo preload` shows what is chosen and how the last run ended.

## Files for devices

IP phones, switches and access points fetch their firmware and settings from a TFTP server. The router can be that server, and its DHCP server tells the devices where to look. The page **Files for devices** does all of this: choose a network, add the files, turn it on.

```json
"networks": [{"name": "phones", "vlan": 30, "address": "10.0.30.1/24", "dhcp": {"start": "10.0.30.100", "end": "10.0.30.200", "tftp": "router"}}],
"tftp": {"networks": ["phones"]}
```

| Field | What it is |
|---|---|
| `networks` | In `tftp`: the networks that may fetch files from the router. No other network can, and never the internet. |
| `tftp` in a network's `dhcp` | *Optional.* `router`, or the IPv4 address of another server that has the files. Devices that ask for it get it in option 150 (addresses) and option 66 (a name or an address). They ask when they get their address, so restart one that was there before. |

**Turning it on is not part of the configuration.** The server is off until you turn it on, on the page or with `sudo thermo tftp on`, and turns itself off after an hour, a day, or the time you choose. Phones that fetch their settings at every start need it on all the time: `sudo thermo tftp on 0`. It finishes a file that it is sending when its time ends. It stays on through a restart of the router, until that time.

**The files** are not part of the configuration either, and an exported configuration does not have them. One can have 500 MB, all together 2 GB. A `.zip` can be unpacked. The names must be exactly those the devices ask for, also in capital letters and folders. The page, and `sudo thermo tftp`, show who asked for what and whether it was there.

Good to know:
- **TFTP has no password and no encryption.** Every device in the chosen networks can fetch every file whose name it knows. Settings of phones often hold the password of the telephone line: give phones a network of their own.
- Nobody can store or change a file over TFTP.
- We supply no firmware. It belongs to its maker, who also says which files a model needs and in which order. Do not cut the power of a device while it installs firmware.
- Starting computers over the network (PXE) is not supported: that needs more settings in DHCP.
- Tried with two real Cisco 6851 phones with multiplatform firmware: they found the router by DHCP and fetched their settings (`6851-3PCC.xml`) and new firmware, about 70 MB in 3 minutes. Other devices have not been tried.

**A used phone gets no address?** It may still send everything in the VLAN of its last telephone system, and the router drops a VLAN that a port does not have. Turn the VLAN off in the phone's menu, or reset the phone the way its maker describes. Or make a network with that VLAN on the port of the phone for as long as it takes: then its web page can be reached.

## Controllers

Access points and switches of UniFi and Omada are managed by a program, their controller. It can run on the router, in a [container](#containers), and the router tells the devices where it is. The page **Controllers** sets all of this up.

```json
"containers": [
  {"name": "omada", "image": "docker.io/mbentley/omada-controller:6", "network": "apps", "address": "10.89.0.21",
   "ports": ["8043", "8044", "8088", "8843", "19810/udp", "27001/udp", "29810/udp", "29811-29817"], "from": ["lan"],
   "env": {"MONGOD_EXTRA_ARGS": "--wiredTigerCacheSizeGB 0.25"},
   "volumes": ["data:/opt/tplink/EAPController/data", "logs:/opt/tplink/EAPController/logs"], "memory_mb": 2048, "cpus": 2}
],
"controllers": [{"kind": "omada", "container": "omada", "networks": ["lan"]}]
```

| Field | What it is |
|---|---|
| `kind` | `unifi` or `omada`. One of each at most. |
| `container` | The container it runs in. Devices must reach it at TCP port 8080 (`unifi`) or 29814 (`omada`), so that port is in its `ports`. The one for `unifi` needs `"systemd": true`. |
| `networks` | The networks with the devices, which are also in the container's `from`. |

How devices find it: the router's DHCP server gives its address to every device in `networks` that asks for it, in option 43 for UniFi and option 138 for Omada. For UniFi, the router also answers the name `unifi`. A device asks when it gets its address, so restart one that was there before. It then shows up in the controller, where you adopt it. A device that belongs to another controller must be reset first.

Good to know:
- Neither program is part of thermopylae-os, and neither maker is connected with it. The router downloads images that people of the community make from the makers' files: [mbentley/omada-controller](https://github.com/mbentley/docker-omada-controller) and [lemker/unifi-os-server](https://github.com/lemker/unifi-os-server). The makers' terms apply.
- They are large. UniFi OS Server gets 3 GB of memory and Omada 2 GB, and all containers together get at most half of the router's. A router with 8 GB has room for one of them, not for both at their limits.
- Their database, MongoDB, needs a processor with AVX, or on ARM one of the kind armv8.2-a. PCs since about 2012 have AVX, but some small ones with a Celeron or Pentium do not. A Raspberry Pi 5 is new enough, a Raspberry Pi 4 is not. In a VM, give it the processor type `host`.
- The controller is never reachable from the internet, unless you forward a port to it.
- UniFi Network 11 only exists in UniFi OS Server, and Ubiquiti offers it in stages: a new installation may start with version 10.6. The button **Install the newest version**, or `thermo container unifi NAME`, installs the newest release at once, with Ubiquiti's own installer and file. There is no way back to an older one. Version 11 deletes the statistics of older versions, and can no longer manage the gateways USG, USG-Pro-4 and USG-XG-8.
- An update of the image (`thermo container update NAME`) updates UniFi OS Server itself, or Omada. Make a backup in the controller before.
