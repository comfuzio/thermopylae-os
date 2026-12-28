# thermopylae-os in a container

The same router as the OS image, in a container: `thermo-netd`, `thermo-guard`, DHCP, DNS, the database and the timed commits, run by systemd from the image's own unit files. Use it to try thermopylae-os on any Linux host with Docker, to develop without building an image, or to run a router next to other containers.

**Status:** for testing. [`tests/docker/run.sh`](../tests/docker/run.sh) passes on Docker 29. Real network cards and anything beyond that test are untested.

## Try it

From the repository root, on a host with Docker 28 or newer:

```
docker compose -f docker/compose.yaml --profile lab up -d --build
docker compose -f docker/compose.yaml exec router thermo status
docker compose -f docker/compose.yaml exec client ping -c3 9.9.9.9
```

The lab has two Docker networks in place of cables:

| Network | Router port | What is on it |
|---|---|---|
| `wan` 192.168.250.0/24 | `wan1`, 192.168.250.2 | The Docker host as "provider" (192.168.250.1), and `outside`, a container on the internet side |
| `lan` 10.0.10.0/24 | `lan1`, gateway 10.0.10.1 | `client`, which gets its address from the router by DHCP |

On first start, the router applies [`router.json`](router.json) and confirms it once it runs. After that it is configured like any thermopylae-os router: `thermo show`, `thermo apply`, `thermo confirm`. Configuration and database live in the volumes `state` and `pgsql`, so they survive restarts and image updates.

To answer the setup questions instead, leave the `router.json` line out of `compose.yaml` and run:

```
docker compose -f docker/compose.yaml exec router thermo setup
```

## Web interface

The web interface and its API listen on port 443 on networks with `management: true`, in the lab `https://10.0.10.1` from `client`. The lab has no browser; with real network cards, open it from any device on the LAN. Only members of `wheel` log in, with their own password:

```
docker compose -f docker/compose.yaml exec router sh -c 'useradd -m -G wheel admin && passwd admin'
```

The password check differs from the OS image in one way: Docker never grants `CAP_DAC_READ_SEARCH`, because with it a container can read the host's files. A drop-in, [`thermo-auth@.service.d/container.conf`](thermo-auth@.service.d/container.conf), gives the check `CAP_DAC_OVERRIDE` instead, which Docker does grant, and keeps the kernel settings and cgroups read-only for it.

## What the container needs, and why

| Setting | Reason |
|---|---|
| `cap_add: NET_ADMIN, NET_RAW` | Ports, routes, nftables, DHCP |
| `cap_add: SYS_ADMIN`, `apparmor=unconfined`, `cgroup: private` | systemd as PID 1, and the sandboxing in the unit files. The container makes its own cgroup tree writable at start ([container-start](container-start)); with a private cgroup namespace, that tree holds only the container's own groups |
| `sysctls` | The per-namespace part of the image's `sysctl.d` file. If the container does not start because of `net.netfilter.nf_conntrack_acct`, load the module on the host first: `modprobe nf_conntrack` |

**Treat root in this container like root on the host.** It does not run with `--privileged`, and `/proc/sys` and `/sys` start read-only, which prevents accidents. But `SYS_ADMIN` without AppArmor lets root in the container make them writable again, and from there reach the host. For a router that must be isolated from its host, use the OS image in a VM.

Because those settings are read-only, the image's `sysctl.d` file is left out: some of its settings, such as `kernel.kptr_restrict` and `nf_conntrack_max`, apply to the whole host.

**`br_netfilter`:** Docker and other software can load this module on the host. With it, a frame crossing the router's own bridge passes the IP hooks as `br0` instead of `br0.<vlan>`, misses path selection, and is dropped by the kill-switch. [container-start](container-start) therefore sets `net.bridge.bridge-nf-call-iptables=0` in the router's namespace. If the host loads the module later, restart the router's container. The OS image ships Docker too, but refuses to load this module: there, Docker loads it only for networks with `enable_icc=false`, which the OS image therefore does not support.

## Real network cards

Docker networks are fine for a lab. For a router in front of real devices, give the container whole network cards, as PCI passthrough does for a VM:

```
docker compose -f docker/compose.yaml up -d router
sudo docker/attach-nic thermopylae-router-1 enp2s0 enp3s0
docker compose -f docker/compose.yaml exec router thermo status
```

[attach-nic](attach-nic) moves the cards into the router's network namespace. It refuses a card that carries the host's own default route, also through a bridge (as on Proxmox), a bond or a VLAN. The router lists the cards as new ports within a few seconds; give them roles with `thermo apply`. When the container stops, the kernel returns them to the host. Run `attach-nic` again after each start, for example from a systemd unit on the host.

Docker's `macvlan` and `ipvlan` networks do not work as ports: `thermo-netd` only takes physical and veth links.

## Differences from the OS image

| | OS image | Container |
|---|---|---|
| Kernel | Ours, 7.3 or newer, with our config | The host's. It needs nftables, bridge, VLAN and WireGuard support |
| Updates | A/B slots with automatic fallback | Pull or build a new image; volumes keep the configuration |
| `thermo-health`, `thermo-boot-failed` | Decide whether an update is kept | Left out; the Docker health check runs `thermo health` |
| Kernel settings | `sysctl.d` | `sysctls` in compose. No BBR or connection table size, since those are host-wide |
| DNS for the router itself | systemd-resolved, asking Unbound | Docker's resolver |
| PPPoE | Yes | No: it would need the host's `/dev/ppp` |
| Console, SSH, cloud-init, Docker | Included | Not included: use `docker exec` |
| Password check for the web interface | `CAP_DAC_READ_SEARCH` | `CAP_DAC_OVERRIDE`, see above |

## Not done or not tested

- Real network cards with `attach-nic`: the move into the namespace was only tested with a veth pair.
- Podman, rootless Docker, arm64, and Docker Desktop on macOS.
- Hosts whose kernel lacks WireGuard or `nft_fib`.
- IPv6. The container has radvd and the IPv6 client, but the lab's Docker networks carry no IPv6, so none of it has run here.
- Proxmox: a VM with the OS image remains the supported way. An LXC container is not tested.
