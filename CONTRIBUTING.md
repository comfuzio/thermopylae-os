# Contributing

Pick something from the [open tasks](https://github.com/comfuzio/thermopylae-os/issues?q=is%3Aopen+label%3A%22help+wanted%22). [Good first issues](https://github.com/comfuzio/thermopylae-os/issues?q=is%3Aopen+label%3A%22good+first+issue%22) need little knowledge of the project, and some need no programming at all: testing on your hardware helps a lot.

1. **Claim it.** Comment on the issue, so that two people do not build the same thing.
2. **One task, one branch, one pull request.** Small ones get merged fast.
3. **Stay in your area.** Each task names the files it should touch. If you need to change others, say so in the issue first.
4. **Test it**, see below, and add a test that fails without your change.

People using AI assistants are welcome, under the same rules: you have read and understood what you send. Say in the commit which assistant it was, for example with a `Co-Authored-By` line. [Most of the project was made with one, too](README.md#how-it-is-made).

**A security hole** doesn't belong in an issue: see [SECURITY.md](SECURITY.md).

## Where things are

| Area | Files | Design |
|---|---|---|
| `area: web` | `web/` | Phase 2, section 13 |
| `area: network` | `internal/`, `cmd/thermo/` | Phase 2, sections 3 to 7 |
| `area: image` | `image/`, `kernel/`, `build/`, `installer/`, `packaging/` | Phase 1 |
| `area: server` | `server/` (new) | Phase 2, section 8 |
| `area: docs` | `docs/`, `README.md` | |

How a setting reaches the kernel: `internal/config` checks it, `internal/compile` turns it into files, `internal/store` saves them as a numbered generation, `internal/guard` arms the undo timer, and `internal/netd` applies them. A new feature usually needs a field in `config`, output in `compile`, and a case in `tests/vm/test_router.py`.

## Test

Everything runs in the build container, see the [README](README.md#build).

```
bash build/in-container.sh bash tests/lint.sh
bash build/in-container.sh go test ./...
bash build/in-container.sh bash tests/vm/run-all.sh    # needs KVM, about 25 minutes
bash tests/proxmox.sh    # on the PC itself, if you changed web/src/lib/proxmox.ts: needs Docker and Node.js, about a minute
```

CI runs the VM tests in parts, on several machines at the same time. A new test goes into `tests/vm/run-all.sh` and into one part in `tests/vm/parts`. If it is in no part, `tests/lint.sh` fails.

For the web interface, see `web/` in the [README](README.md#test). All its texts are in `web/src/texts.ts`.

**To translate it into your language**, add one file, no programming needed: see [`web/src/languages/`](web/src/languages/README.md).

For network changes, the router lab alone takes 5 minutes:

```
bash build/in-container.sh bash -c 'VERSION=0.1.0 PROFILE=dev bash build/image.sh && python3 tests/vm/test_router.py /work/out/0.1.0-dev/thermopylae-os_0.1.0.raw'
```

## Rules the code keeps

- Nothing is applied before the undo timer is armed. No feature may go around it.
- Traffic meant for one path never leaves through another. If a path is down, it stops.
- Routing must not depend on the web interface or the internet.
- Every byte of RAM counts: the target is a router with 1 CPU and 2 GB. Say what a new service costs.
- No programs, fonts or scripts loaded from third parties at run time.
- Ubiquiti's names, logos, icons, images, texts and code are never used, even though the interface follows a similar layout.

## License

Contributions are licensed under AGPL-3.0-or-later, like the rest. Sign off your commits with `git commit -s`: it states that you may contribute the code, as described in the [Developer Certificate of Origin](https://developercertificate.org/).
