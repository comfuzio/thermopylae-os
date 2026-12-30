# thermopylae-os Phase 1: Tech Stack and RAM Budget

Status: approved 2026-12-15. Project name: **thermopylae-os**. Domain: `thermopylae-os.eu`. Daemons and the command-line tool use the short prefix `thermo`. Phase 2 is in [phase-2-architecture.md](phase-2-architecture.md).

Version facts were checked against public sources on this date (listed at the end). RAM figures are **engineering estimates to be measured in Phase 3**, not benchmark results.

## 1. Key decisions

D2 and D3 were decided on 2026-12-15. The others followed with the approval of the design.

| # | Decision | Choice | Note |
|---|---|---|---|
| D1 | Image pipeline | `mkosi` + `systemd-sysupdate`, Fedora 45 packages | You listed `bootc` as an option; this rejects it for v1 |
| D2 | Firmware | **Decided:** UEFI only | SeaBIOS VMs are not supported |
| D3 | Kernel channel | **Decided:** 7.3 or newer, following the latest stable release | 7.3 has become a longterm kernel since. See the update policy in section 3 |
| D4 | Inline IPS | NFQUEUE for blocking, AF_PACKET for detection only | Changes your "AF_PACKET / XDP zero-copy" requirement |
| D5 | CrowdSec storage | Its own SQLite file, not our PostgreSQL | Keeps a ban flood from competing with config state |

### Requirements I changed, and why

1. **AF_PACKET inline IPS does not fit a router.** It copies frames between a pair of interfaces at layer 2, outside the firewall stack. NAT, policy routing and the kill-switches would all be skipped. A routed IPS has to use NFQUEUE.
2. **`x86-64-v3` gives the kernel little crypto speed.** Kernel crypto already picks AVX2/AVX-512/AES-NI code at runtime, whatever `-march` says. AES-NI is also not part of the v3 definition, so it is checked separately. We still build for v3 as you asked, but the gain to expect is small.
3. **Proxmox's new-VM wizard defaults to `x86-64-v2-AES`.** A v3 image will not run on that CPU type. The shipped VM template must set `cpu: x86-64-v3` or `host`, and the boot stub must print a readable error otherwise.
4. **Docker's default firewall mode breaks routers.** It sets the iptables FORWARD policy to DROP, which also drops routed LAN traffic. Section 6 covers the fix.
5. **SQM cannot be fully automatic.** CAKE only works if it knows the link rate. First-run setup must measure it or ask for it.

## 2. Base OS and image pipeline

### `mkosi` versus `bootc`

| Criterion | `mkosi` + `sysupdate` | `bootc` |
|---|---|---|
| Automatic fallback after a failed boot | Built in, through systemd-boot boot counting | Its composefs backend documents no boot counting; the ostree backend relies on GRUB and greenboot |
| Integrity | dm-verity root, hash embedded in a signed UKI | composefs; sealed UKI images are still test builds |
| A/B model | Two real partition slots | Deployments in a shared object store |
| Update size | Full image | Layered, smaller |
| Distribution | Any HTTPS server or CDN | OCI registry |

A remote router that cannot boot is the worst failure this product can have, so boot counting decides it. The cost is larger downloads: expect several hundred MB per update. Revisit `bootc` once its composefs backend gains boot counting.

**Why Fedora 45 as the package source:** it shipped with systemd 262 and glibc 2.44, has both architectures, and already carries 7.3.x kernels as updates. Each Fedora release has a short life, so we must rebase about every 6 to 12 months.

### Disk layout (16 GiB minimum, 32 GiB recommended)

| Partition | Size | Content |
|---|---|---|
| ESP | 1 GiB | systemd-boot, UKIs for slots A and B |
| `root-a`, `root-b` | 2.5 GiB each | Read-only erofs |
| `verity-a`, `verity-b` | 128 MiB each | dm-verity hash trees |
| `var` | Remainder | btrfs, grown on first boot |

`/var` uses btrfs for cheap snapshots, which the update flow needs. PostgreSQL and Docker data directories are set `nodatacow`, which also turns off btrfs checksums for them; PostgreSQL's own page checksums stay on.

### `/etc` overlay rules

`/etc` is an overlayfs with its upper layer in `/var/lib/thermopylae/etc`. A stale override can silently mask a fixed file from a new image, so:

- Files thermopylae-os manages are rendered under `/run/thermopylae/` and never enter the overlay.
- After each update, the UI lists every file in the overlay that shadows a changed base file.
- `thermo etc reset <path>` drops an override.

### Update and OS rollback

1. `systemd-sysupdate` writes the new image to the inactive slot and verifies its signature.
2. The database is snapshotted before the reboot (Phase 2, section 7).
3. The new UKI boots with a limited number of tries.
4. `thermo-health.service` must pass before systemd marks the boot good. It checks that the ruleset loaded, interfaces exist, the API answers and PostgreSQL accepts connections. It does **not** require internet access, or an ISP outage would undo a good update.
5. If the tries run out, systemd-boot selects the previous slot.

### Virtualization

- `qemu-guest-agent`, with filesystem freeze hooks so Proxmox snapshots are consistent.
- `cloud-init` runs on first boot only (NoCloud, ConfigDrive, Hetzner). It brings the user, the SSH key and the host name. Its network rendering is off, and it does not make a thermopylae-os configuration yet: the router stays closed until `thermo setup` ran on its console.
- Serial console on `ttyS0` and `ttyAMA0`, with recovery commands available there.
- Template defaults: `q35`, OVMF, `virtio-scsi-single`, VirtIO NICs with `queues` equal to vCPU count, ballooning off.
- The EFI disk must use `pre-enrolled-keys=0` until our boot chain is signed by a key the firmware trusts.

## 3. Kernel

**Target:** 7.3.x (7.3.11 is built now; 7.4 came out on 20 December 2026). Built from stable sources with Fedora's spec and our config fragments.

**Update policy:** 7.3 has become a longterm kernel, with fixes [until October 2028](https://www.kernel.org/category/releases.html). Whether routers stay on it, or may choose a newer one, is in [the plan for the kernel](plan-kernel.md). Until that is decided:

- A new kernel series ships after it passes the full VM test suite, normally at its second or third point release.
- The previous image stays in the other slot, so a regression means booting the last version, not an old series.
- A router that stops updating also stops getting kernel security fixes. The UI warns after 30 days without an update.

**Compiler flags:** `-march=x86-64-v3` through `KCFLAGS` on amd64, none on arm64, where the kernel itself builds for ARMv8.0. The arm64 floor is the oldest 64-bit ARM, so it includes processors such as the Cortex-A72 (NXP LS1046A, Raspberry Pi 4). Newer ones lose little, because the kernel picks faster atomics and crypto code at run time. Use 4 KiB pages on arm64, since 64 KiB pages waste RAM at this size.

| Fragment | Key options |
|---|---|
| Crypto | `WIREGUARD`, `CRYPTO_AES_NI_INTEL`, arm64 CE AES/GHASH, ChaCha20-Poly1305 library code |
| Firewall | `NF_TABLES`, `NF_TABLES_INET`, `NFT_FLOW_OFFLOAD`, `NF_FLOW_TABLE_INET`, `NFT_FIB_INET`, `NFT_QUEUE`, `NF_CONNTRACK_MARK`, `NF_CT_NETLINK` |
| eBPF/XDP | `BPF_SYSCALL`, `BPF_JIT_ALWAYS_ON`, `XDP_SOCKETS`, `DEBUG_INFO_BTF` |
| Routing | `IP_ADVANCED_ROUTER`, `IP_MULTIPLE_TABLES`, `IPV6_MULTIPLE_TABLES`, `IPV6_SUBTREES`, `IP_ROUTE_MULTIPATH`, `NET_VRF` |
| QoS | `NET_SCH_CAKE`, `NET_SCH_FQ_CODEL`, `IFB`, `NET_CLS_ACT`, `NET_ACT_MIRRED`, `TCP_CONG_BBR` |
| L2 | `BRIDGE_VLAN_FILTERING`, `VLAN_8021Q`, `BONDING`, `MACVLAN`, `NET_SWITCHDEV`, `PPPOE` |
| Virtual hardware | `VIRTIO_NET`, `VIRTIO_BLK`, `SCSI_VIRTIO`, `VIRTIO_BALLOON`, `HW_RANDOM_VIRTIO` |
| NICs (modules) | `e1000e`, `igb`, `igc`, `ixgbe`, `i40e`, `ice`, `iavf`, `mlx5_core`, `bnxt_en`, `r8169`, `atlantic`, plus VF drivers |
| Wi-Fi later (modules) | `CFG80211`, `MAC80211`, and `nl80211` AP-capable drivers. `hostapd` is packaged but disabled |
| Integrity | `DM_VERITY`, `EROFS_FS`, `MODULE_SIG_FORCE`, `SECURITY_LOCKDOWN_LSM` |

Linux 7.0 introduced `cake_mq`, which spreads one CAKE rate limit over several CPUs. That is a concrete benefit of the new kernel for this product.

### Offload modes are mutually exclusive

A packet handled in hardware never reaches CAKE or Suricata. The UI therefore offers one mode per WAN:

| Mode | Use when | Loses |
|---|---|---|
| **Shaped** (default) | Slower links with bufferbloat | Peak throughput |
| **Software fast path** (flowtable) | Mid to high speed | Per-packet firewall rules after the flow is established |
| **Hardware offload** | 25G+ with a capable NIC | CAKE, IDS/IPS, per-packet counters |

Shaping is off by default above 2.5 Gbit/s. The 40G and 100G ports are supported by drivers, but line rate at that speed needs hardware offload and is not a target for a 1 vCPU VM.

## 4. PostgreSQL profile

**Removed on 2026-12-29:** the configuration lives in files, and nothing ever used the database. What this document says about PostgreSQL is history.

**PostgreSQL 18** (18.7). PostgreSQL 19 was released on 2026-11-19, which is too recent for an appliance. Both majors will ship side by side when we migrate.

```ini
listen_addresses = ''              # Unix socket only, peer authentication
max_connections = 20
shared_buffers = 32MB              # 64MB on the 4GB profile
work_mem = 2MB
maintenance_work_mem = 16MB
effective_cache_size = 256MB
huge_pages = off
jit = off
io_method = sync                   # avoids extra I/O worker processes
max_parallel_workers_per_gather = 0
max_worker_processes = 2
autovacuum_max_workers = 1
wal_level = minimal
max_wal_senders = 0
min_wal_size = 32MB
max_wal_size = 128MB
wal_compression = lz4
checkpoint_timeout = 15min         # fewer writes on small SSDs
synchronous_commit = on            # telemetry sessions set this to off
```

Design rules that keep it small:

- thermopylae-os daemons share a pool of at most 8 connections.
- Live graphs come from a RAM ring buffer. Only 1-minute rollups reach the database.
- **Routing never depends on PostgreSQL.** The dataplane boots from compiled files on disk, so a corrupt database costs you the UI, not the network.

## 5. Homebrew layout

| Item | Choice |
|---|---|
| Location | Data in `/var/home/linuxbrew`; `/home` is a symlink to `/var/home` |
| Prefix | Admins see `/home/linuxbrew/.linuxbrew`, the default prefix that prebuilt bottles need |
| Owner | Dedicated `linuxbrew` user. Admins use a `brew` wrapper, because Homebrew refuses to run as root |
| Install | Opt-in on first use, not in the image |

- Fedora 45 meets Homebrew's glibc 2.39 floor, but secondary sources list only Ubuntu as a fully supported Linux host. Expect it to work without top-tier upstream support.
- **Security rule:** the Homebrew path never appears in the `PATH` of root or any system service. Otherwise a compromised `linuxbrew` account could plant a fake `nft` or `ip`.

## 6. Containers

| Item | Choice |
|---|---|
| Docker Engine 29 + Compose | In the image, **socket-activated**, so it costs no RAM until used |
| Podman | In the image, no daemon |
| Storage | `/var/lib/docker`, `/var/lib/containers` |
| Caddy | Optional module running as a system service, so it works without Docker |
| Limits | All containers sit in `containers.slice` with a memory cap, so they cannot starve routing |

**Firewall integration:** use Docker's `"firewall-backend": "nftables"`. In that mode Docker does not enable forwarding itself and adds no default-drop policy. Docker labels it experimental, so the version is pinned and tested. The fallback is `"iptables": false`, with thermopylae-os generating the NAT rules from the Docker API.

In both modes, our forward chain drops WAN traffic by default. Publishing a port with `-p 8080:80` therefore does **not** expose it to the internet until a firewall rule allows it.

## 7. Management plane

**Backend: Go.** The libraries this needs are strongest there: netlink, nftables, WireGuard control, the Docker SDK and Tailscale's local API. Rust would save perhaps 30 to 50 MB, but with much more integration code to own.

One static binary runs as separate processes:

| Process | Privilege | Job |
|---|---|---|
| `thermo-api` | None | Web UI, REST API, live stream, database access, cloud agent |
| `thermo-netd` | `CAP_NET_ADMIN`, `CAP_NET_RAW` | Applies compiled generations, runs health checks |
| `thermo-guard` | `CAP_NET_ADMIN` | Rollback timer. No database, HTTP or cloud code |

**Frontend:** Svelte 5 and TypeScript, built to static files and embedded in the binary. uPlot draws the throughput graphs, SVG the topology map. Live data uses server-sent events. The router runs no Node.js.

**Supporting daemons**

| Function | Choice | Reason |
|---|---|---|
| DNS | Unbound | Lower RAM than Blocky. RPZ blocklists and views give per-VLAN split DNS. Serves DoT/DoH and forwards over DoT |
| DHCP, router advertisements | Kea, radvd | Kea has an API and lease sync for HA |
| WAN DHCP and prefix delegation | `dhcpcd` per WAN | Scriptable, so `thermo-netd` owns the routes |
| PPPoE | `pppd` with the kernel plugin | `pppd` only logs in; the kernel carries the traffic, on all cores (RPS) |
| Dynamic routing | FRRouting, off by default | BGP/OSPF |
| HA | `keepalived` + `conntrackd`, off by default | VRRP and state sync |

Unbound cannot forward over DoH. If you need DoH upstreams, `dnscrypt-proxy` is added as an optional module.

## 8. RAM budget

"Used" means `MemTotal - MemAvailable`. A 2 GB VM reports roughly 1.9 GB of `MemTotal`, and a 4 GB VM roughly 3.8 GB.

### 2 GB base VM (1 vCPU)

| Component | Estimate (MB) |
|---|---:|
| Kernel, slab, page tables, network buffers | 170 |
| systemd, journald, udevd, logind, D-Bus | 55 |
| `thermo-api`, `thermo-netd`, `thermo-guard` | 78 |
| PostgreSQL | 95 |
| Unbound, about 100k blocked domains | 45 |
| Kea, radvd | 30 |
| chrony, guest agent, sshd | 15 |
| CrowdSec engine | 85 |
| CrowdSec firewall bouncer | 25 |
| **Default idle** | **598** |
| Docker and containerd, once started | +95 |
| Tailscale **or** NetBird | +50 |
| FRRouting | +50 |
| Caddy | +35 |
| **Everything above enabled** | **828** |

**First measurement (2026-12-16):** the base image with kernel, systemd, PostgreSQL, chrony, sshd and guest agent uses 282 MB on 1 vCPU / 2 GB, one minute after boot. The estimate for those parts was 335 MB. The rest of the table is still an estimate.

Both totals are inside your 700–900 MB ceiling, and the default is below it. About 1 GB stays free for page cache, connection tracking and small containers. Running several overlay VPNs at once adds about 50 MB each.

A full table of 262,144 connections would add roughly 80 MB. The 2 GB profile caps it at 131,072.

### 4 GB+ VM with Suricata and Docker (2+ vCPU)

| Component | Estimate (MB) |
|---|---:|
| 2 GB profile, everything enabled | 828 |
| Suricata with the full ET Open ruleset | +1,100 |
| PostgreSQL, larger buffers and cache | +65 |
| CrowdSec, parsing Suricata alerts | +20 |
| Larger connection table and packet rings | +60 |
| Unbound, larger blocklists | +60 |
| Allowance for user containers | +800 |
| **Total** | **2,933** |
| **Headroom** | **about 870** |

Reloading rules can briefly load a second copy of the ruleset. The update job must check free memory first, or restart Suricata instead.

### Suricata RAM gate

| `MemTotal` | Behavior |
|---|---|
| Below 2.5 GiB | Disabled. The API refuses to enable it |
| 2.5 to 3.5 GiB | Allowed with a warning and a reduced ruleset |
| 3.5 GiB and above | Full ruleset |

The top threshold is 3.5 GiB because a "4 GB" VM never reports a full 4 GiB.

### Protection under memory pressure

- `thermo-guard`, `thermo-netd` and `sshd` get `OOMScoreAdjust=-900` or lower.
- Kill order: user containers, Suricata, CrowdSec, Caddy, UI, PostgreSQL.
- zram swap at 25% of RAM. No disk swap.

## 9. Acceptance tests for Phase 3

1. Default idle use is at or below 700 MB on 1 vCPU / 2 GB after 30 minutes.
2. With all modules in the first table running, use stays at or below 900 MB.
3. A deliberately broken image returns to the old slot with no console access.
4. Stopping PostgreSQL causes no packet loss.
5. Throughput is measured and published per mode, and not promised before then.

## Sources

- Kernel: [7.3 release](https://www.phoronix.com/news/Linux-7.3-Released), [version history](https://en.wikipedia.org/wiki/Linux_kernel_version_history)
- `cake_mq`: [LWN](https://lwn.net/Articles/1053529/), [TU Berlin](https://inet.tu-berlin.de/news/cake-mq/)
- `bootc`: [composefs man page](https://www.mankier.com/7/bootc-composefs), [sealed test images](https://planet.kde.org/siosms-blog-2026-04-27-sealed-fedora-atomic-desktop-bootable-container-images/)
- Fedora 45: [release overview](https://computingforgeeks.com/what-is-new-in-fedora-45/), [kernel updates](https://devopen.io/fedora-45-release-date/)
- PostgreSQL: [18.7 notes](https://www.postgresql.org/docs/release/18.7.0/), [November releases](https://www.postgresql.org/about/news/postgresql-187-1712-1616-1520-and-1425-released-3442/)
- Homebrew: [Support Tiers](https://docs.brew.sh/Support-Tiers), [5.0.0 and ARM64](https://brew.sh/2025/11/12/homebrew-5.0.0)
- Docker: [nftables backend](https://docs.docker.com/engine/network/firewall-nftables/)
- Proxmox CPU default: [patch series](https://lore.proxmox.com/all/20230608095106.2238253-1-aderumier@odiso.com/t)
- Suricata: [inline setup](https://docs.suricata.io/en/latest/setting-up-ipsinline-for-linux.html)
- CrowdSec: [database support](https://docs.crowdsec.net/docs/next/local_api/database)
- UniFi and PostgreSQL: [report on UniFi Network 11](https://borncity.com/news/unifi-network-11-postgresql-migration-loescht-bisherige-statistikverlaeufe/)

Still unconfirmed: whether all Hetzner Cloud x86 plans can boot UEFI images. Plans that cannot are unsupported, so test this before advertising Hetzner Cloud.
