# thermopylae-os

An immutable router and firewall OS for Proxmox VE and bare metal, amd64 and arm64. Made in Europe.

**Website: [thermopylae-os.eu](https://thermopylae-os.eu)** · Source, also hosted in the EU: [git.thermopylae-os.eu](https://git.thermopylae-os.eu/comfuzio/thermopylae-os), a read-only copy updated every hour

**Internet, telephone and TV on one fibre port, on hardware you choose.** Many providers send each of them in a VLAN of its own over the same line. thermopylae-os takes [as many as your provider uses](#several-vlans-from-one-provider), with the numbers you enter, on Proxmox VE or an ordinary PC:

- **Routed and firewalled one by one:** telephone gets its own route, its own priority (802.1p) and its own DNS servers. Its names are never asked over the internet, and nothing in its VLAN can open a connection to your networks.
- **Or passed through** to a port for the provider's box.
- **Changed one by one:** edit or restart telephone while a download over the internet VLAN keeps running. A change nobody confirms is undone, without any cloud.
- **Visible one by one:** each VLAN has its own status. For one that is passed through, the router only sees the cable.

No account, no licence to buy, and the source is open. All of this is tested in a lab with a simulated provider, **not on a real provider's line yet**.

Based on **Fedora 45**, built with mkosi, with our own build of the upstream Linux kernel (7.3).

> [!WARNING]
> **Early access: for testing only.** Do not put it in front of anything you depend on, and keep another router ready. It has run on one real mini PC so far, and only for a short time. Every version before 1.0 is early access. Version 0.2.1 will be supported until 31 July 2027, and keeps working after that.

**Status:** It routes IPv4 and IPv6, shares and switches between several internet connections, serves DHCP and DNS, undoes changes nobody confirms, and can update itself. Optional programs, such as Tailscale, NetBird and CrowdSec, can be added as packages. The newest version is [0.2.1](https://github.com/comfuzio/thermopylae-os/releases/tag/v0.2.1). You set it up on the console, and then use the web interface.

![The dashboard of a real router](docs/images/dashboard.png)

| | |
|---|---|
| ![Devices by network and by VPN](docs/images/devices.png) | ![Latency, jitter and packet loss of the last hour](docs/images/latency.png) |
| ![The four ports and their speed](docs/images/ports.png) | ![The dashboard on a phone](docs/images/dashboard-phone.png) |

The pictures show the readings of a real router: a mini PC with an Intel N100, running a test version on 24 December 2026. Addresses and the names of devices are replaced.

| Document | Content |
|---|---|
| [Phase 1](docs/phase-1-tech-stack.md) | Stack and RAM budget |
| [Phase 2](docs/phase-2-architecture.md) | Architecture, including the interface (section 13) |

## How it is made

**Most of the code, the tests and the documents were written with an AI assistant** (Claude, by Anthropic). One person leads the project: they decide what is built, and try it on a real router. The commits say where the AI took part.

What that means for you:

- **Not every line has been read by a person**, and no independent security expert has reviewed it. We want such a review before version 1.0.
- **Tests carry more weight.** Each change must pass them before it is merged, and [more than 50 of them](tests/vm) start the whole system in virtual machines, with failing lines, power cuts and attacks. They find many faults, and not all.
- **You can check it.** The source, the tests and their results are public.
- **The router needs no AI** and sends nothing to one. The [assistant](docs/assistant.md) is optional, and off until you turn it on.

Found a security hole? [Tell us privately](SECURITY.md).

## What works

Everything here passes automated tests in virtual machines, with simulated providers. It has also run on one real Proxmox server: Proxmox VE 9.3, restored from the backup file, with Secure Boot on, online by DHCP behind another router, and serving a Linux VM. On real hardware it has run on one mini PC (Intel N100), online by DHCP, for a short time. Nothing has run with a real PPPoE provider yet.

| Area | What it does |
|---|---|
| Setup | Questions on the console at first boot, then the web interface. Before login, the monitor and the serial port show live figures (processor, memory, storage, disk, traffic), the addresses and the web address. F9 there cuts every connection, after asking |
| **Several VLANs on one WAN port** | Internet, telephone and TV from one line, each in its own VLAN, with its own priority (802.1p), DHCP options (60, 61, 121 and 249) and DNS servers. Your own phone can use the telephone service through the firewall, your own TVs can watch the provider's TV, or a VLAN passes through to a port for the provider's box, past the firewall and apart from your networks. A change of one leaves the others running. LAN ports carry several VLANs, too |
| Internet | DHCP, static and PPPoE, with or without a VLAN. Several connections, shared or as backup, with a health check that notices a silent fault |
| Routing | IPv4, and IPv6 with a prefix from the provider, or with a fixed subnet as rented servers have. Each network can be sent through a chosen connection or VPN |
| VPN to a provider | WireGuard, imported from the provider's file. A kill switch, so a network that must use the VPN never leaks when it fails |
| WireGuard servers | Reach home from anywhere, with a QR code or a file for each device. Several servers, each with its own port, keys and devices. Each device reaches the router, some networks, or everything and the internet through home. The router cuts off a flood of strange packets, and tells about it |
| Alerts | Connections, VPNs, undone changes and more, in the web interface, by Discord, Telegram, email or as notifications of the browser |
| Dashboard | Load, services, attacks, latency, and which devices use the most traffic. Never with whom they talk |
| DNS blocking | Ads and other names, for each network, with lists you choose |
| Your networks | VLANs, DHCP and DNS. Networks can't reach each other unless a rule allows it |
| Firewall | Rules between networks and to the internet. Port forwards, which can accept only addresses on a list, such as Cloudflare's, and work from inside by the public address too. Address lists in rules. A new rule also cuts the open connections it refuses |
| Status | What works and what doesn't, in the web interface and with `thermo status`, for example why a network has no IPv6. Members of a group can look without changing anything |
| Packet capture | Record the traffic of a network, connection, VPN or port as a file for Wireshark, and watch a part of it live. It ends by itself, records only the start of each packet unless you want everything, and deletes the files after a day |
| Fault finding | Ping, route trace, DNS and port checks over any connection or VPN; a list of the devices in a network that also finds addresses used twice; speed to a device; a speed test server (iperf3) that turns itself off, with the commands for Windows, Mac and Linux; the switches plugged in. "Why is this blocked?" follows real packets through the firewall and names the rule that stops them |
| Problem report | One button collects version, hardware, status, settings and logs, without passwords, keys and tokens, and on request without names and addresses. You read it before you save it, and nothing is sent |
| Safety | A change that nobody confirms is undone after 60 seconds. It survives crashes, power loss and a damaged configuration. Under attack, one button cuts every connection except the administrator's |
| Settings file | The whole configuration, with its passwords and keys, in a file encrypted with your own password, for a reinstall or a new router |
| Updates | A read-only system in two slots. The router looks for a new version once a day and tells you. You install it and restart when it suits you, in the web interface or on the console, and the old version returns if the new one doesn't start. |
| End of support | Each early version says until when it is supported, from 30 days before. Nothing stops working after that |
| Cloud link | Optional, and not open yet. A linked router can be seen and updated from anywhere. It sends only its name, version and state, and shows you each message ([what exactly](docs/cloud.md)) |
| Packages | Optional programs as signed images, apart from the system, installed and undone like any other change. Tailscale, also with your own Headscale server, NetBird, ZeroTier, CrowdSec, Suricata, and the agents of Zabbix and Beszel. Signed like the releases |
| Containers | Small services on the router itself, such as a DNS filter or home automation, with Podman. Each runs in a network of its own behind the firewall, reachable only from the networks you choose, and from the internet only through a port forward. Memory and processors are capped, so the router keeps routing. A docker-compose file can be read in |
| Game cache | Keeps downloads of games and Windows updates on the router, for the next PC that wants them, with [LanCache](https://lancache.net) in a container. Games can be loaded ahead, for example from your phone over your VPN. On x86-64 only. |
| Controllers | UniFi (UniFi OS Server, with UniFi Network 11) and Omada for your access points and switches, in a container on the router. Their devices find them by themselves. Not tried with real access points yet. |
| Files for devices | A TFTP server for IP phones, switches and access points, with uploads in the web interface. The router's DHCP server tells devices where it is, and the page shows who asked for which file and why it did not work. Off until you turn it on, for the networks you choose. Tried with two real Cisco 6851 phones: they found the router by themselves, and fetched their settings and new firmware. No other device has been tried. |
| Second disk | More room for the data of containers. If it is pulled out, only the containers that need it stop. |
| Signing | Releases and packages are signed on a computer that is never online, each with a main and a backup key ([how](release/README.md)). |
| Speed | Measured in virtual machines on one laptop: one processor core routed 14 to 19 Gbit/s with large packets, about 300,000 small packets a second, and 2 to 3 Gbit/s through WireGuard ([how and all numbers](https://github.com/comfuzio/thermopylae-os/pull/32)) |
| Images | Proxmox backup (`.vma.zst`), `.qcow2`, an ISO installer, and a Docker edition for trying it out |

## Being worked on

| What | Where |
|---|---|
| The cloud that routers may be linked to. It will have a paid part; the router stays free and open source, and works without it | |
| The graphics chip for a container, such as a video server: off by default, and only after a trial on a real mini PC | [the plan](docs/plan-graphics.md) |

Planned for v0.2.2:

- people with their own rights, a second step at the login, and a log of who did what ([the plan](docs/plan-users.md));
- updates without a restart of the machine, unless the kernel is new, and a choice of two kernels ([the plan](docs/plan-kernel.md));
- a live demo on the website: the real pages, with made-up data;
- pausing a device: one click, and it is offline;
- approving new devices: an unknown one gets no network until you agree. It keeps order, and is no strong protection: a hardware address can be copied. Phones that change theirs are recognised as such, and the page says how to keep one address for your network;
- hiding addresses and names on every page, for a picture that you want to show;
- another hardware address (MAC) for an internet port, for providers that only accept the router they know;
- "Game", "Normal" or "Background" for each device: who goes first when the line is full;
- a network for IP phones: enter the address of your telephone system once, and a new or wiped phone finds its settings by itself ([the plan](docs/plan-voip.md));
- ready-made networks for guests, a smart home or cameras: you say what a network is for, and see the rules before they apply ([the plan](docs/plan-voip.md#networks-by-purpose));
- a page for gaming: choose a device, a game and a VPN, see whether it is faster, and press Boost. With an account for gamers that sees only that page and the devices you allow ([the plan](docs/plan-gaming.md));
- what each device is, with a picture: ours, your own, or drawn by an AI ([the plan](docs/plan-gaming.md#what-is-this-device));
- private container images: logins for Docker Hub, GitHub or your own registry, one for each project ([the plan](docs/plan-registries.md));
- an API with access keys, so that another program can make and delete WireGuard devices ([the plan](docs/plan-gaming.md#wireguard-for-programs));
- the router by name: `https://router`, or a name of your own ([the plan](docs/plan-names.md));
- at the first start: load a settings file, and update an old ISO to the newest version, both optional; later a configurator that makes one without a router ([the plan](docs/plan-configurator.md));
- a map of the network, and a down detector: is it your line, or the service?
- NetBird's server on the router ([the plan](docs/plan-netbird-server.md));
- a Zabbix proxy or server, and Wazuh ([#37](https://github.com/comfuzio/thermopylae-os/issues/37)).

What is not ready goes into a later version. v0.3 is thermopylae-os on Fedora 46 ([the plan](docs/plan-fedora.md)).

## Download

**[Version 0.2.1](https://github.com/comfuzio/thermopylae-os/releases/tag/v0.2.1)**, early access. Choose one file:

| Your computer | File |
|---|---|
| Proxmox VE | `vzdump-qemu-thermopylae-os_0.2.1_amd64.vma.zst`, then [Install on Proxmox VE](docs/proxmox.md) |
| A PC or mini PC with two or more network ports | `thermopylae-os_0.2.1_amd64.iso`, on a USB stick or a DVD. **It erases the disk you choose** |
| Another virtual machine host (KVM) | `thermopylae-os_0.2.1_amd64.qcow2` |
| An ARM computer with UEFI | `thermopylae-os_0.2.1_arm64.iso`. Never tried on a real one yet |
| Raspberry Pi 5 Model B | `thermopylae-os_0.2.1_arm64.qcow2`, only with [this guide](docs/raspberry-pi-5.md). Never tried on a real one yet |

To check a download on Linux, take `SHA256SUMS_amd64` and `SHA256SUMS_amd64.gpg` (or `_arm64`) from the same page, and our [public keys](release/keys/import-pubring.pgp):

```
gpgv --keyring ./import-pubring.pgp SHA256SUMS_amd64.gpg SHA256SUMS_amd64
sha256sum --ignore-missing -c SHA256SUMS_amd64
```

The first must say "Good signature", the second "OK". The source of everything in the image is at <https://download.thermopylae-os.eu/source/>.

## Use

On Proxmox VE, follow [Install on Proxmox VE](docs/proxmox.md).

On first boot, the console (screen or serial) asks for an administrator account, the internet port and your network address. After that, open `https://` and the router's address in a browser, and log in with that account. The browser warns once, because the router makes its own certificate.

Changes are collected until you choose "Review and apply". The router then runs them for a minute and undoes them, unless you confirm that everything still works. So a mistake that locks you out repairs itself.

The same works on the console or over SSH:

```
sudo thermo status
sudo thermo show > router.json     # edit it, then:
sudo thermo apply router.json      # undone after 60 seconds...
sudo thermo confirm                # ...unless you confirm
```

SSH accepts keys only, never a password. The setup offers to fetch yours from GitHub or Codeberg. Later: `sudo thermo ssh-key add github:NAME`. It shows the keys and asks before it lets them in.

The web interface has a terminal, too. It is off until you allow it under Settings, System, opens without your password again (`sudo` still asks for it), and tells you with an alert whenever someone opens it.

To let someone look without changing anything, add them to the group `thermo-view` (`sudo usermod -aG thermo-view NAME`): they can run `thermo status` without root, and nothing else.

To keep the settings for a reinstall or another router, save them in a file under System in the web interface, or with `sudo thermo export settings.json`. The file holds the passwords of your internet connections and the keys of your VPNs, encrypted with a password you choose (AES-256-GCM). `sudo thermo import settings.json` puts them back, undone after 60 seconds like any change unless you confirm. Packages and their logins are not in the file.

`thermo help` lists the other commands. [full.json](internal/config/testdata/full.json) shows most settings. Ports belong to their network card by MAC address, so cards can change slots.

### Only accept some addresses

A port forward can be limited to lists of addresses. This one accepts visitors who come through Cloudflare, and one address of your own:

```json
"lists": [{"name": "web", "presets": ["cloudflare"], "entries": ["203.0.113.7"]}],
"forwards": [{"wan": "wan1", "protocol": "tcp", "port": 443, "to": "10.0.10.5", "to_port": 443, "from": ["web"]}]
```

`thermo lists` shows the premade lists:

- **CDNs:** bunny.net, Cloudflare, CloudFront, Fastly, Gcore and QUIC.cloud
- **Uptime monitors:** Better Stack, Pingdom, StatusCake and UptimeRobot
- **Webhooks:** GitHub, Mollie and Stripe. Your web server still has to check the signature of each message.

They are refreshed daily from the provider, but only the ones you use. Leave out `presets` for a list of only your own entries. Keep in mind that other customers of the same provider also arrive from these addresses, so let your web server check that requests really come from your account (Cloudflare calls this Authenticated Origin Pulls).

### VPN with a kill-switch

Download a WireGuard file from your VPN provider, copy it to the router, and choose the network that should use it:

```
sudo thermo vpn import -for iot sweden provider.conf
sudo thermo confirm
```

That network now uses nothing but the VPN, including its DNS questions. If the tunnel fails, its devices are offline until it returns: they never fall back to your normal connection. All other networks stay as they were. If the internet connection under the tunnel fails, the tunnel moves to another one.

Without `-for`, the VPN is only added. Use its name in `rules`, or put it in a group with others. Import a new file under the same name to change the server. `thermo show` prints `hidden` in place of keys, and `thermo apply` understands that, so a shown configuration can be edited and applied. `-secrets` shows the keys. For a backup, a settings file is safer: it is encrypted.

The kill-switch covers everything the devices send to the internet. Other things still see your normal address: the router's own traffic, such as updates, and devices that a rule limited to some ports or destinations sends elsewhere. With such a limited rule, DNS also stays with the router.

### Tailscale, NetBird and CrowdSec

Optional programs are packages. Install, update and remove them under Settings, Packages. Then log in to Tailscale and NetBird, and choose what they may reach, under VPN. On the console:

```
sudo thermo package                    # what there is
sudo thermo package install tailscale
sudo thermo confirm
sudo thermo tailscale login            # prints a link
sudo thermo netbird login              # the same for NetBird, after: thermo package install netbird
```

A package is one image with our signature, which the router checks every time the program starts. The program runs apart from the rest of the system. Packages stay when the system is updated or goes back to an older version, and `thermo package install NAME FILE` installs one without internet. See [packages](packages/README.md).

At first, nothing is open to your tailnet. You decide whether it may manage the router (SSH and the web interface only) and which of your networks it may reach. To use your own Headscale server instead of Tailscale's, set `"tailscale": {"control_url": "https://..."}` before you log in. Tailscale sends no logs to its makers, and does not change the router's DNS or firewall.

NetBird works the same way, with `"netbird": {"management_url": "https://..."}` for your own server. The router turns off NetBird's own firewall, DNS and routes, NetBird SSH, remote desktop and remote jobs, checks this at every start and every login, and stops NetBird if anything is not as it set it. So NetBird's access policies do not apply on the router: only the router's settings decide what NetBird peers reach, and only from NetBird's addresses. What a NetBird server can still do: collect traffic logs of the router's NetBird connections (this cannot be switched off on the router), check whether files or programs it names exist, and disconnect the router. Both use the addresses 100.64.0.0/10. To run them together, give NetBird another range in its dashboard, then set [the same range](docs/configuration.md#netbird) on the router.

CrowdSec notices who tries many ports of the router from the internet, and the router refuses new connections from that address for four hours. It needs no login: `thermo package install crowdsec`, and `thermo status` shows whom it blocks. CrowdSec itself runs without any rights: it reads which connections the firewall refused, and the router does the blocking, in a firewall table of its own. Your own networks, your providers' gateways and the addresses you name are never blocked, and your devices still reach a blocked address. Since all ports are closed anyway, it helps mostly if you have port forwards. At first it talks to nobody. You can also choose to receive the list of addresses that other users of CrowdSec noticed, or to share what your router notices: see [the settings](docs/configuration.md#crowdsec) for what that means.

You can also block an address or a network by hand, or end a block at once: on the Packages page, or with `thermo crowdsec block -h 24 203.0.113.9` and `thermo crowdsec unblock 203.0.113.9`. With the shared list on, `thermo crowdsec enroll KEY` joins the [CrowdSec console](https://app.crowdsec.net) with a key from there; the router then also uses the blocklists you choose in the console, and still shares nothing more than you set. On a paid plan of the console, it can also block and unblock addresses on the router, with the same limits.

### Containers

Small services can run on the router itself, under Settings, Containers. The first click makes a network for them (`apps`, 10.89.0.1/24). Each container gets a fixed address there and says which ports which of your networks may reach. Nothing else reaches it, and the internet only through a port forward to its address. Images and volumes are kept on the data partition, so they stay when the system is updated, and together they may use half of it.

```
sudo thermo container                  # what runs, and how much memory it uses
sudo thermo compose docker-compose.yml # a compose file as containers, to add with thermo apply
sudo thermo container update web       # look for a newer image, and restart it if there is one
sudo thermo container logs web
```

Containers run with Podman, as nobody on the router: root inside is an unused user outside. All of them together get at most half the memory and a small share of the processors when the router is busy, and one that takes more is stopped and started again. Settings that would give a container power over the router, such as `privileged`, host networking, devices or the Docker socket, are refused. Images are updated only when you ask. See [the settings](docs/configuration.md#containers).

### Updates of the system

Once a day, the router asks our server which version is the newest. If there is a new one, the web interface and the console say so. Under Settings, Updates, you see what is new, install it and restart, or on the console:

```
thermo update            # look now, and show what is new
thermo update install    # put it into the other slot; the router keeps working
thermo restart           # start it, when it suits you
```

Nothing is installed, and the router never restarts, unless you say so, here or in the cloud if you linked the router to it. Only versions with our signature are accepted. Your settings stay. If the new version doesn't start properly three times, the old one comes back by itself and says which version failed. You can turn off the daily question on the same page. The Docker edition is updated with Docker instead.

An older version does not know the settings that a newer one added. If you go back yourself after you used one, first restore a configuration from before it, under History or with `thermo restore`. Otherwise the older version runs the last configuration it understands (recovery mode). It looks through all that are stored, up to 50; 0.2.0 and older only look at the current one and the three before it. If it understands none, no network works until you start the newer version again.

### Several VLANs from one provider

Under Settings, Internet:

1. Open the connection and enter the VLAN of the internet, for example 835, with your user name and password if the provider uses PPPoE.
2. Choose "Add a VLAN", then "Telephone or TV, for the provider's box", its number, a name, and the port where the box is plugged in.
3. For a telephone of your own instead, choose "Telephone, for your own phone" and enter the addresses of the provider's telephone servers, or let the provider send them over DHCP. If the servers have names, such as ims.example.gr, enter those too: the router then asks only the provider's DNS server in that VLAN for them.
4. For TV on your own devices instead of the provider's box, choose "TV, for your own devices" and the networks that get it. A TV there asks for a channel, the router asks the provider, and only the networks that watch get the stream (an IGMP proxy). `thermo tv` shows who watches what. Not every provider's TV works without its box: some need a login of their own, or their own app.

Your provider knows the numbers, and its router usually shows them. They differ between providers, and even between lines of the same one. For Vodafone in Greece there are drafts to start from, taken from the settings it publishes for [home lines](https://assets.ctfassets.net/b79acpktwvj7/6TagyAA4h803w6pWHH2oQK/095e1ba4c86e5a8a804ef8c46ab89cfb/vasikes-rithmiseis-eksoplismou.pdf) and for [One Net](https://assets.ctfassets.net/b79acpktwvj7/6Hy0R00kTHKKmohvDqpqXk/dad6602637ec9e3a170ae3d19322f853/vasikes-rythmiseis-exoplismou.pdf), its service for businesses: 835 for the internet, 836 for TV, and for telephone 837 at home or 838 with One Net, which has a user name and password of its own (PPPoE). Check every value. For Nova in Greece we know no numbers yet. A telephone of your own also needs the login the provider set up for it, which not every provider gives out.

**The firewall does not see a VLAN that is passed through.** What you plug in there is open to the provider's network, so plug in only the provider's box.

Tested in a lab with a simulated provider: PPPoE in one VLAN, telephone and TV in two more, and a multicast TV stream, for the provider's box and for devices in your own networks. Not tested yet on a real line, at Vodafone, Nova or anyone else. [All fields](docs/configuration.md#several-vlans-from-one-provider)

### PPPoE

Under Settings, Internet, choose "With a user name and password (PPPoE)" and enter what your provider gave you, with the VLAN number if there is one. The console setup asks the same. In the JSON file:

```json
{"port": "wan1", "path": 1, "addressing": "pppoe", "username": "me@provider", "password": "...", "vlan": 7}
```

`vlan` also works with DHCP and fixed addresses. Such a connection can be shared, replaced by another and shaped like any other.

- **Speed:** most network cards deliver all PPPoE packets to one core. The router spreads them over all of them. In a virtual machine with 8 cores and 16 downloads, that raised the throughput from 1.9 to 7.3 Gbit/s or more. A single download still mostly uses one core.
- **Packet size:** the router asks for full 1500-byte packets and uses 1492 if the provider or network card cannot do that. If large transfers stall, set the MTU of the port to 1500, which leads to 1492 for PPPoE.

### HTTPS API

The router answers on `https://` at its own address, for networks that may manage it. The web interface uses this, and so can your own scripts. Log in with the administrator's name and password. [docs/api.md](docs/api.md) describes every request.

### DNS

The router is the DNS server for your networks. Setup configures it to ask DNS4EU, a European service, over an encrypted connection (`dns.tls_upstreams`). Leave that list empty and the router looks names up itself, without any service in between. That fails on networks that intercept plain DNS, because altered answers do not pass the signature check. For a DNS server of your own, such as a Pi-hole, choose "Your own server" under Settings, System (`dns.servers`).

The router can also block ads, trackers and malware by name, network by network, with well-known free lists or your own, an allow list, and a pause button. It can make devices use it instead of their own DNS. See [blocking](docs/configuration.md#blocking).

## Build

You need Docker with x86-64 Linux containers, about 60 GB of space, and Git Bash on Windows. Everything else is inside the build container. Run from this folder:

```
bash build/in-container.sh bash kernel/build.sh /work/rpms
bash build/in-container.sh bash build/image.sh
bash build/in-container.sh bash packaging/package.sh
docker cp thermopylae-build:/work/out/0.1.0/dist out
```

The first command compiles the kernel and is only needed when `kernel/` changes.

| File | Use |
|---|---|
| `.qcow2` | Any KVM host, or `qm importdisk` |
| `vzdump-qemu-*.vma.zst` | Proxmox: copy to `/var/lib/vz/dump/`, then `qmrestore <file> <vmid> --unique 1 --storage <storage>` |
| `.iso` | Bare metal, from a DVD, a USB stick (Rufus: both of its modes work), or as a file on a Ventoy stick (in its normal mode) |

To try it without building an image, run it in Docker: see [docker/README.md](docker/README.md).

**[Install on Proxmox VE](docs/proxmox.md)**, step by step: the two bridges, restoring, the first start, and a way back to your old router.

## Test

```
bash build/in-container.sh bash tests/lint.sh
bash build/in-container.sh go test ./...
bash build/in-container.sh bash tests/vm/run-all.sh
```

The web interface needs Node 24 and Chrome, but no router. `npm run dev` shows it with a pretend one (log in as `admin` with any password), or with a real one if you set `ROUTER=https://192.168.10.1`:

```
cd web && npm ci
npm run dev
npm test && npm run test:browser
```

The VM tests need `/dev/kvm`. On Windows, if it is missing, start any WSL distribution once and then run `docker restart thermopylae-build`.

## Layout

| Folder | Content |
|---|---|
| `build/` | Build container and image build |
| `cmd/thermo/`, `internal/` | The daemons and the `thermo` command, in Go |
| `web/` | The web interface: Svelte, TypeScript, and a pretend router for tests |
| `kernel/` | Version, config fragments, build script |
| `image/` | The OS image |
| `installer/` | The ISO installer |
| `packaging/` | qcow2, vma and ISO |
| `docker/` | The router as a container |
| `server/updates/` | The update server, and how releases are published |
| `server/host/`, `server/site/` | The project's own server, and the website |
| `tests/` | Network and VM tests |

## Signing keys

`build/genkeys.sh` creates **development** keys in the build container's volume. Anyone with that volume can sign images, so never ship what it signs. Release keys are made on an offline computer and kept in YubiKeys: see [signing releases](release/README.md).

In VMs with blank firmware variables, our Secure Boot certificates are enrolled automatically. On bare metal, install with Secure Boot off, then enroll them once by hand: see [Secure Boot on a real computer](docs/secure-boot.md).

## Not done or not tested yet

- Several ports in one network work as a switch, and the router stops loops between its own ports. This was tested in VMs only, and how fast it is on real hardware has not been measured.
- Docker networks with `enable_icc=false` are refused on the router: the kernel module they need takes the LAN offline.
- The web interface is tested automatically in Chrome only. In Firefox on Linux it has been used by hand, and worked; other browsers have not been tried. The first setup is on the console only.
- PPPoE has only been tested with a simulated provider.
- Tailscale and NetBird can be installed as packages. They were tested in VMs, with a Headscale server and a self-hosted NetBird server; NetBird's own service and its login link were not tried. Devices in your networks cannot open connections to them, and the router is no exit node. With Tailscale over IPv6, only Tailscale's own addresses (fd7a:115c:a1e0::/48) are let in, so a Headscale server with other IPv6 addresses works over IPv4 only.
- ZeroTier is a package built here from its source, without its network controller. It was tested in VMs, without a controller so far: ZeroTier's own service was not tried.
- Dynamic routing (FRR), VRRP and inbound IPv4 blocks are designed but not built.
- IPv6: the firewall refuses every new connection from the internet to your networks, and has no rules yet to allow one. A fixed IPv6 subnet was tested with a simulated provider and with the network tools of Proxmox VE, not at a real provider. There is no DHCPv6 server in your networks.
- Containers: no IPv6 in their network yet, and images are not updated by themselves. The VM test makes its own image; pulling from a registry was not tried in a test.
- The cloud is not online yet, so a router cannot be linked. Our cloud server exists and was tested with routers in VMs.
- `thermo etc reset` does not exist yet.
- arm64 is only installed and booted emulated, as a Cortex-A72. It has not run on a real machine, and the router tests run on amd64 only. For a Raspberry Pi 5 there is [a page for the brave](docs/raspberry-pi-5.md).
- Proxmox: tested on one server only (Proxmox VE 9.3), with DHCP for the internet.
- Real hardware: installed and used on one mini PC only (Intel N100 with four Intel i226-V ports), with DHCP for the internet. No test on Hetzner; cloud-init is tested with an imitation of its metadata service.
- Caddy and Homebrew are not in the image. Tailscale, NetBird, ZeroTier, CrowdSec, Suricata and the agents of Zabbix and Beszel are packages.
- CrowdSec notices scans of many TCP ports only, not slow scans, attempts to guess passwords, or attacks on what you forward to. Its shared list and the console were tested with a copy of its server's interface; CrowdSec's own service was not tried.
- SELinux is off, because no policy is installed.
- Throughput has been measured in virtual machines on a laptop, and on one mini PC (Intel N100): 2.2 to 2.35 Gbit/s with NAT each way over a 2.5 Gbit/s line, at under half of its processor. There, the device in the network was simulated on the router itself, and small packets were not measured. Flowtable offload and Suricata queues are not measured.

## No warranty

thermopylae-os is a free project in development, **not a finished product**, and will be for a long time. You use it at your own risk:

- It comes as it is, without any warranty. Nobody promises that it works, that it is secure, or that it fits your purpose.
- As far as the law allows, nobody who works on it is liable for damage from using it, such as a lost connection, lost data or a break-in. Sections 15 and 16 of the [license](LICENSE) say this in full.
- There is no promise of support, of answers, or of further versions.
- Don't use it where a failure can hurt people or cost a lot, such as emergency calls or medical devices. **If your telephone runs through this router, keep another way to call for help.**

This takes away no right that the law gives you and that cannot be taken away.

## Contributing

Help is welcome: see [CONTRIBUTING.md](CONTRIBUTING.md) and the [open tasks](https://github.com/comfuzio/thermopylae-os/issues?q=is%3Aopen+label%3A%22help+wanted%22).

## License

AGPL-3.0-or-later, see [LICENSE](LICENSE). Other software in the image keeps its own license. The name "thermopylae-os" is not covered by the license.
