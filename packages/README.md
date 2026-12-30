# Optional packages

A package is one read-only image with its own signature. The router shows it to that program's own service and to nothing else, so a package can neither replace nor hide a file of the system. systemd checks the signature every time the program starts, also at boot. Nothing on the router runs a vendor's install script.

| File | What it does |
|---|---|
| `NAME/recipe` | Which version, from where, its checksums, and which files we take |
| `build` | Downloads and checks them. Needs the internet, and no key |
| `sign` | Makes the signed images and the signed list. Needs the key, and no internet |
| `unsafe` | Versions that routers should warn about and refuse to install |

## Change a version

1. Put the new version and checksums into `NAME/recipe`. For Tailscale, compare the programs with those in the signed RPM: import `https://pkgs.tailscale.com/stable/fedora/repo.gpg`, check the RPM with `rpmkeys -K`, unpack both, and compare `sha256sum`. For NetBird, which signs nothing, rebuild it from its tag with `packages/netbird/rebuild`: its programs must be the same, byte for byte. CrowdSec is built here from its source, without the parts a router does not need; if it changes, also choose the commit of its rules. ZeroTier is built here from its source with zig, for both architectures, and without its network controller, whose licence does not allow commercial use; put the new commit in its recipe. Zabbix's agent is built here from its source with the same zig, with OpenSSL and PCRE2 inside: compare the checksums with the `.sha256` files that Zabbix and OpenSSL publish next to their sources, and look for a new OpenSSL 3.5, as it holds the encryption. Beszel's agent is built here from its source, without what lets its hub read logs or open connections: for a new version, read `agent/handlers.go` again. Suricata comes from Fedora, with its libraries: `packages/suricata/lock VERSION-RELEASE` checks Fedora's signature on every RPM and prints the lists for the recipe, see [Suricata](#suricata).
2. `packages/build OUT` prints every file and its checksum. Two people can run it and compare `OUT/CONTENT`.
3. Sign and publish it with `release/make packages` and the YubiKey: see [signing](../release/README.md#optional-packages).
4. Publish it with `server/updates/publish-packages`.

The key signs packages only. Its certificate, and that of a second key kept elsewhere, are in the system image as `/usr/lib/verity.d/packages.crt` and `packages-backup.crt`. If one key is lost or stolen, the other signs the next packages.

## Add a package

Besides the recipe and the licence, it needs an entry in `internal/packages/packages.go`, its own service in `image/mkosi.extra/usr/lib/systemd/system/`, and whatever the configuration and the firewall need to know about it.

## Suricata

Suricata is C and Rust, with many libraries, for two kinds of processors. Rather than build all of that here, the package takes Fedora's own build: Suricata and every library it loads, except the C library, each RPM pinned by its checksum. Fedora signs them; `lock` checks that once, when the version changes. With its own libraries, the package keeps working when the system moves to a newer Fedora.

**What it watches.** Only traffic that the firewall lets through: between your networks, and between them and the internet, the VPNs and the tailnets. That is where your devices are, with their own addresses (before NAT), and where a port forward leads. What the firewall refused, it never sees, so it does not report the noise of the internet. TV is left out.

| | IDS (default) | IPS |
|---|---|---|
| How | A copy of the packets, by AF_PACKET, on each network (`br0.VLAN`) | The packets wait in a kernel queue (nfqueue) for its verdict, after the firewall |
| Stops | Nothing | Malware, its servers, attacks and stolen logins; other rules only tell |
| If it is slow | It misses packets, and counts them; traffic is never slowed down | Traffic slows down to what it can look at |
| If it stops | Nothing changes | The queue lets everything through ("bypass") |
| Throughput, 2 cores | Routing as without it; Suricata looks at about 600 Mbit/s to 1 Gbit/s, and misses some beyond that | About 300 to 600 Mbit/s (estimate, not measured on real hardware) |

Both throughputs are an estimate, not measured on real hardware. It comes from Suricata's own figures, for ET Open with Hyperscan, on an N100 or a Proxmox VM with 2 cores: about 300 to 500 Mbit/s for each core that it has for itself. Encrypted connections cost little: after their start, Suricata hands them back to the kernel, which then passes them by (`bypass`, a bit of the connection's mark). The VM test prints the memory; `tests/vm/throughput.py` measures speed.

**Memory.** ET Open, without the kinds of rules a router does not need, is about 40,000 rules, which take about 400 MB. The limits of its traffic (flows, streams) add at most 300 MB, and in practice little. The service may use 900 MB and goes first if memory runs out. On a VM with 2 GB, that leaves enough for the router.

**Rules.** ET Open, the free rules of Proofpoint's Emerging Threats, BSD and GPL-2.0. Never a paid feed. Once a day, at a random time, the router asks for the version; only a new one is downloaded (about 6 MB), checked against its MD5, loaded by Suricata in a test run (`suricata -T`), and taken only if Suricata reads nearly all of it and it is not much smaller than the one in use. Otherwise the router keeps the last good set and shows why. The previous set stays on disk. Left out: rules that only inform, hunting rules, retired ones, dynamic DNS, and ET Pro's numbers (2800000 to 2899999), should any appear. A rule we keep that needs a mark set by a rule we leave out gets that rule too, silent. Rules that only make such a mark (`noalert`) never stop anything, in IPS mode either.

**Normal traffic at home.** Seven rules that mean strangers on the internet also fire on what devices do all day: searches for a TV or speaker (SSDP: 2019102, 2064797), UPnP (2030272, 2101384) and NAT-PMP (2019490, 2019491, 2019492). In IPS mode, 2064797 would even stop such searches. For your own networks these rules are left out, for everybody else they stay (`inside` in `internal/suricata/rules.go`). They were found by running all of ET Open on recordings of normal SSDP, UPnP, NAT-PMP, mDNS and DHCP; the last two set off nothing. One gap: a device that searches from its public IPv6 address still counts as a stranger.

**Programs, not attacks.** ET Open ranks "somebody uses a torrent client, Tor or Dropbox" (`policy-violation`) as high as malware. The router still tells, with the lowest severity. What it does about four kinds is a setting: torrents, Tor, games and chat, each off, told, or stopped in IPS mode (`kinds`). The files for Tor, games and chat are kept next to the others, and loaded only if wanted. Single rules in other files go with their kind: six on Tor, and three that only say that somebody plays (Steam 2028650 and 2028651, WildTangent 2021384). Rules on malware always stay, whichever file they are in.

**VPNs.** Only forwarded traffic goes to Suricata, so its rules cannot cut the way to the router or the router's own tunnels. Tunnels of devices skip it in IPS mode (`internal/compile/ips.go`): the rules of ET Open for those ports (13 on 24 December 2026, nearly all on attacks against IPsec and OpenVPN servers) therefore only work in IDS mode.

**Left alone** (`except`). In IPS mode, the firewall does not hand these connections to Suricata at all, so they are also faster. In IDS mode, devices are left out by Suricata's own filter (BPF), and networks by not listening there.

**Alerts** go to the Security page, and as events of the router: severity 1, and what IPS stopped, as warnings.

