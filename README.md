# thermopylae-os

An immutable router and firewall OS for Proxmox VE, amd64 and arm64.

**Status:** the base image builds, boots, updates itself and rolls back. It does **not** route traffic yet. The first daemon, `thermo guard` (the commit rollback timer, architecture section 7), is written and unit-tested but not in the image yet; the other daemons and the web interface come next. Until then a release image boots with its firewall closed, no network settings and no login, unless cloud-init adds a user.

| Document | Content |
|---|---|
| [Phase 1](docs/phase-1-tech-stack.md) | Stack and RAM budget |
| [Phase 2](docs/phase-2-architecture.md) | Architecture, including the interface (section 13) |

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
| `.iso` | Bare metal, from DVD or USB |

After restoring in Proxmox, pick the bridge for `net1` (the LAN) and connect it. `--unique 1` matters: without it every copy has the same MAC addresses.

## Test

```
bash build/in-container.sh bash tests/lint.sh
bash build/in-container.sh bash tests/db/run.sh
bash build/in-container.sh bash tests/go.sh
bash build/in-container.sh bash tests/vm/run-all.sh
```

The VM tests need `/dev/kvm`. On Windows, if it is missing, start any WSL distribution once and then run `docker restart thermopylae-build`.

## Layout

| Folder | Content |
|---|---|
| `build/` | Build container and image build |
| `kernel/` | Version, config fragments, build script |
| `image/` | The OS image |
| `installer/` | The ISO installer |
| `packaging/` | qcow2, vma and ISO |
| `db/` | Database schema |
| `cmd/thermo/` | The `thermo` binary: daemons and console commands |
| `internal/` | Go packages: `gen` (generations on disk), `guard` (commit rollback) |
| `tests/` | Database, network and VM tests |

## Signing keys

`build/genkeys.sh` creates **development** keys in the build container's volume. Anyone with that volume can sign images, so never ship what it signs. Release keys have to be created offline and passed in with `KEYS_DIR` and `CI_RELEASE=1`.

On bare metal, Secure Boot must be off, or our certificate enrolled by hand. In VMs with blank firmware variables it is enrolled automatically.

## Not done or not tested yet

- arm64 has never been built.
- The `.vma` passes Proxmox's own `vma verify`, but has not been restored on a Proxmox server.
- No test on real hardware, on Hetzner, or with cloud-init data.
- The update server `updates.thermopylae-os.eu` does not exist yet.
- The CI workflow has not run yet.
- CrowdSec, Suricata, NetBird, Tailscale, ZeroTier, Caddy and Homebrew are not in the image. CrowdSec, NetBird and ZeroTier need a package source outside Fedora.
- SELinux is off, because no policy is installed.
- Flowtable offload, Suricata queues and throughput are not measured.

## License

AGPL-3.0-or-later, see [LICENSE](LICENSE). Other software in the image keeps its own license. The name "thermopylae-os" is not covered by the license.
