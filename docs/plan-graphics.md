# Plan: the graphics chip in containers

Status: **decided by the owner on 2026-12-23, nothing is built yet.** It is planned for v0.2.0, and a trial on the N100 decides whether it is released. The answers are [at the end](#decisions-of-the-owner). Written for kernel 7.3.9 and Podman 6.2.1. The example is [Frigate](https://docs.frigate.video/), a recorder for cameras that recognizes people and cars. The test machine is an Intel N100 with 8 GB, without a fan (graphics chip `8086:46d1`, no NPU).

Each fact here is marked by where it comes from: a link, **measured** (tried for this plan), **source** (read in the source of kernel 7.3.9), or **estimate**.

## In short

- **It is possible, and small.** The driver and its firmware make an update about 2.5 MB larger, out of 540 MB.
- **The price is security, not space.** A container with the graphics chip talks directly to a large driver inside the router's kernel. A bug there can stop the router or give it away. Limits of the container do not help against that.
- **Recommendation:** build it as one switch per container, off by default, for Intel chips only, with the driver not loaded until a container needs it. It goes into v0.2.0, but is only released after a good trial on the N100. If security matters most to you, run Frigate on another machine.
- **Not tested:** decoding video and OpenVINO. The PC used for this plan runs Windows and has no `/dev/dri` ([section g](#g-what-was-tested)).

## a) Kernel and firmware

**The driver.** Intel has two: `i915` and the newer `xe`. For the N100, `i915` is the one that takes the chip by itself; `xe` only does so if it is forced to (source: [i915_pci.c](https://raw.githubusercontent.com/torvalds/linux/master/drivers/gpu/drm/i915/i915_pci.c), [xe_pci.c](https://raw.githubusercontent.com/torvalds/linux/master/drivers/gpu/drm/xe/xe_pci.c), [pciids.h](https://raw.githubusercontent.com/torvalds/linux/master/include/drm/intel/pciids.h)).

`MEDIA_SUPPORT` can stay off. It is for webcams and TV cards. Intel's video decoding goes through the graphics driver itself (source: [Kconfig](https://raw.githubusercontent.com/torvalds/linux/master/drivers/gpu/drm/i915/Kconfig)). The programs that use it are in the container, not on the router.

**Which chip needs what** (source: [intel_uc.c](https://raw.githubusercontent.com/torvalds/linux/master/drivers/gpu/drm/i915/gt/uc/intel_uc.c), [intel_uc_fw.c](https://raw.githubusercontent.com/torvalds/linux/master/drivers/gpu/drm/i915/gt/uc/intel_uc_fw.c)):

| Chips | Driver | Firmware |
|---|---|---|
| 5th to 11th generation, and Celeron/Pentium of that time (J4125, N5105) | `i915` | None is needed by default |
| 12th generation desktop | `i915` | `tgl_huc` |
| **N95, N97, N100, N200, i3-N305**, and 13th generation desktop | `i915` | `tgl_guc_70`, `tgl_huc`. Without the first one the graphics chip does not work at all |
| 12th and 13th generation laptop | `i915` | `adlp_guc_70`, `tgl_huc` |
| Core Ultra, 1st generation | `i915` | Three files of its own (`mtl_…`) |
| Core Ultra 200V and newer, Arc B cards | `xe` only | Files of its own |

One more file, `adlp_dmc`, only saves power. If it is missing, the chip still works.

**How much larger** (measured: a trial build of our kernel with both drivers, without debug data, compressed with zstd; firmware from Fedora's `intel-gpu-firmware` 20261124):

| Part | Added to the image | Note |
|---|---|---|
| `i915` | 2.1 MB | 12.4 MB when unpacked. The parts it shares with other drivers are already in the image |
| `xe` | 1.9 MB | Plus about 0.05 MB of helpers. Not in the first version |
| Firmware for the N100 and the 12th/13th generation | 0.4 MB | Four files |
| All Intel firmware | 14.6 MB | 9.2 MB for `i915`, 5.3 MB for `xe` |

So `i915` with four firmware files adds about **2.5 MB**. An update is 540 MB today (457 MB system, 82 MB boot file). The boot file must not grow: neither driver nor firmware belongs in it. Today's image has no Intel graphics firmware at all (measured).

**Can the driver stay unloaded?** Yes. A `blacklist` line stops Linux from loading it by itself when it sees the chip. The router then loads it by name, right before it starts the first container that needs it. A router without such a container never runs a line of the driver.

- With a test driver, loading it late worked. It could not be unloaded while a container used it, and could be afterwards (measured, with `vgem`, not with `i915`).
- For `i915` we should not count on unloading: plan that it stays until the next restart, and say so.
- When `i915` loads, it takes over the screen. The option `disable_display` exists (source), but what a connected monitor then shows must be tried on the N100. The console on the screen is a way to rescue a router, so it must keep working.

## b) Security

### What the container gets

It would get one file, `/dev/dri/renderD128`. This "render node" is made for programs without rights: it cannot change the screen, and it cannot open the memory of other programs by guessing its number ([kernel documentation](https://docs.kernel.org/gpu/drm-uapi.html)). `/dev/dri/card0`, which controls the screen, is never given.

### What can go wrong

| What | How bad | What helps |
|---|---|---|
| A bug in the driver gives the container the rights of the kernel | **The whole router is lost**: keys, settings, all networks | Only fast kernel updates, and giving the chip only to containers you trust |
| A bug in the driver stops the kernel | No internet until the restart, which comes by itself after 10 s when the kernel panics (`panic=10`) | The same |
| The container hangs the chip | Its own work stops. The driver notices, resets that part of the chip, and refuses more work from the program that did it | Built into the driver: it checks every 2.5 s ([Kconfig.profile](https://raw.githubusercontent.com/torvalds/linux/master/drivers/gpu/drm/i915/Kconfig.profile)) |
| The chip does not come back after a reset | Graphics are gone until a restart. Routing should go on | Must be tested; the page of the container must say it |
| The container keeps the chip busy all the time | Heat, and less speed for everything | [Section d](#d-speed-and-heat) |

The first row is not theory. Since 2024 several bugs of this kind were found in `i915`, all usable by a local program without rights. The four that we looked at are all fixed in the kernel we build today, 7.3.9:

| Bug | Fixed in | Also fixed in the older series |
|---|---|---|
| [CVE-2024-41092](https://www.cve.org/CVERecord?id=CVE-2024-41092) | 6.10 | 6.9.8, 6.6.37, 6.1.97, 5.15.162, 5.10.221 |
| [CVE-2026-63884](https://www.cve.org/CVERecord?id=CVE-2026-63884) | 7.1 | 7.0.12, 6.18.35, 6.12.93, 6.6.143, 6.1.176 |
| [CVE-2026-99006](https://www.cve.org/CVERecord?id=CVE-2026-99006) | 7.3 | 7.2.11, 6.18.57, 6.12.113, 6.6.160, 6.1.191, 5.15.224, 5.10.273 |
| A race when a buffer is closed. We found no CVE number for it ([fix](https://github.com/torvalds/linux/commit/4cd3c5bdf16789fc8c8736ed1a1a645b8cecb3b6)) | **7.3.8** | 6.18.67, 6.12.121, 6.6.164 |

The versions of the first three come from their CVE records, those of the last one from the [change logs of the kernel](https://cdn.kernel.org/pub/linux/kernel/v7.x/ChangeLog-7.3.8). For the last one we also checked that the fix is in our source.

The last row is the one to remember: 7.3 itself still had that bug, and only the eighth small update fixed it. The next one is already there: 7.3.10 brings [another fix](https://github.com/torvalds/linux/commit/236c9d89ca546c554ba19ee5b2caa66ec236b0b1) for `i915` that 7.3.9 does not have. Today that does not matter, because we do not build the driver. Once we do, **a small kernel update with a fix for `i915` is a reason for a release of its own.**

The walls we have around containers do not help here. Own user numbers, the list of allowed system calls, and limits on memory and processor all work *in front of* the kernel. The render node is a door *into* the kernel. SELinux is not in use on the router (measured).

Frigate also reads video from cameras, and cheap cameras are often the weakest devices in a house. The path is: a bad camera, a bug in Frigate's video code, a bug in the driver, the router. Each step is hard, but nothing after the third stops it.

### How it works with `--userns=auto`

Tested in a VM of the router, with Podman as the router calls it and a real render node of a test driver (`vgem`):

| Tried | Result |
|---|---|
| Container without the setting | There is no `/dev/dri`. Making the device file itself is refused |
| `--device=/dev/dri/renderD128` | Opens, also with all special rights taken away (`--cap-drop=all`) |
| The same, read only (`:r`) | Refused for reading and writing, which graphics programs need |
| Giving it as a folder or file (`--volume`) | Refused |
| Changing the rights of the file inside the container | The router's own file stays as it is |
| Starting when the driver is not loaded | Podman refuses to start the container |

So `--userns=auto` stays, and no special mapping of groups is needed. Two details:

- **The router's own file is open to every program** (`crw-rw-rw-`, measured). That is systemd's usual rule. We should change it to the group `render` only (`0660`), so that a small service of the router that is broken into cannot use the driver.
- With `0660`, a program that does not run as root inside the container also needs `--group-add` with the number of the group `render`. Tested with a stand-in device: refused without it, opened with it. The router can always add it.

## c) Settings

One field per container:

```json
{"name": "frigate", "image": "ghcr.io/blakeblackshear/frigate:0.18.4", "network": "apps",
 "address": "10.89.0.20", "memory_mb": 3072, "cpus": 2, "graphics": true}
```

- `graphics` is `true` or `false`, and `false` if left out. There is no list of devices and no path, now or later.
- The router finds the right file itself, by asking which render node belongs to the Intel driver. The number 128 is not always the right one.
- If the machine has no supported chip, the settings are still accepted, because a backup must also work on another machine. That one container does not start, and its page says why.
- The timed undo works as for every other setting.

**The warning**, in the web interface next to the switch, and in the text of `thermo apply`:

> This container may use the graphics chip. It then talks directly to a driver in the heart of the router. If the container is broken into, a bug in that driver could give away the whole router. Turn this on only for a program you trust, and keep the router up to date.

In the web interface the switch is only shown when the router has a supported chip. Turning it on asks once.

**`thermo compose`.** Today it refuses `devices`. New rules:

| In the compose file | What happens |
|---|---|
| `/dev/dri`, `/dev/dri:/dev/dri`, `/dev/dri/renderD128`, or the same with the same path on both sides | `"graphics": true`, and the warning above in the notes |
| `/dev/dri/card0` alone | Refused: it controls the screen |
| Any other device, or `/dev/dri` together with another one | Refused as today, and the message names the device |
| `privileged: true` | Refused as today, also for Frigate, whose documentation says it may not be needed |
| `group_add: [render]`, `[video]` or a number | Left out with a note: the router does it itself |
| `shm_size` | New field, see [section e](#e-what-else-frigate-needs) |

`thermo compose` only writes a proposal. Nothing is on until you apply it.

## d) Speed and heat

The graphics chip, the processor and the network cards share one memory channel, and on the N100 a budget of [6 W](https://www.intel.com/content/www/us/en/products/sku/231803/intel-processor-n100-6m-cache-up-to-3-40-ghz/specifications.html). If the graphics chip takes more of it, less is left for routing. Linux has limits for processor and memory per container, but **none for time on the graphics chip** ([cgroups](https://docs.kernel.org/admin-guide/cgroup-v2.html)).

What we have already: all containers together get at most half of the memory and a small share of the processor when the router needs it.

What we would add:

1. **A top speed for the graphics chip.** The driver has a setting for it (`rps_max_freq_mhz`, source: [intel_gt_sysfs_pm.c](https://raw.githubusercontent.com/torvalds/linux/master/drivers/gpu/drm/i915/gt/intel_gt_sysfs_pm.c)). The N100 goes up to 750 MHz. Start with about 450 MHz (estimate) and choose the number after the trial.
2. **A guard for the temperature.** The chip protects itself at 105 °C by slowing *everything* down, routing too. We should act earlier. From 95 °C the router stops the containers that use the graphics chip (decided). Before that, from about 85 °C, it sets the lowest graphics speed (proposal, to be checked in the trial). Both with an alert that says what happened.
3. **A power limit for the whole chip** only if 1 and 2 are not enough. Linux can do it ([powercap](https://docs.kernel.org/power/powercap/powercap.html)), but it slows down routing as well.

For orientation: a similar box without a fan took [10.5 to 12 W when idle and 22 to 23 W under load](https://www.servethehome.com/fanless-intel-n100-firewall-and-virtualization-appliance-review/4/). That page of the review gives no temperatures. A box that is fine as a router may be too hot as a router with cameras, above all in a closed cabinet in summer.

**The rule for the release:** with Frigate running, routing must keep at least 95 % of its speed, and the ping under load must not grow by more than 2 ms. If the trial on the N100, of at least three days, does not reach that, we do not ship it.

## e) What else Frigate needs

| Need | How much | Do we have it? |
|---|---|---|
| Shared memory | About 15 MB per camera at 640×360, 39 MB at 1280×720, plus 50 MB ([formula](https://docs.frigate.video/frigate/installation)). Too little ends in "Bus error" | **No.** Containers get 64 MB (measured). New field `shm_mb`; `--shm-size=256m` worked in the VM |
| Memory | [4 GB for a simple system, 8 GB with extras](https://docs.frigate.video/frigate/planning_setup) such as face recognition | On 8 GB, all containers together get 4 GB. Enough for the simple system only |
| A fast place for short pieces of video | Frigate's example keeps 1 GB of it in memory | On 8 GB we would rather leave it on the disk. That writes more to the SSD. Decide after the trial |
| OpenVINO | Comes with Frigate's detector; needs an Intel chip of the [6th generation or newer](https://docs.frigate.video/configuration/object_detectors) | Needs only the render node |
| Ports | 8971 with login. 5000 has **no login** and must stay closed | Yes, with `ports` and `from` |
| Reaching the cameras | From the container's network to the cameras' network | Yes, with a firewall rule. Cameras should have a network without internet |

**Storage is the larger gap.** One camera that records all day at 4 Mbit/s fills 43 GB a day; four cameras fill 1.2 TB in a week. Today, data of containers can only be on the router's own disk. On btrfs they may use half of it at most, so recordings cannot fill up the router, but they do wear the disk out.

- **Another disk** is the right answer: a disk inside the box, set up and named in the settings, that a volume can be placed on. It is useful for other containers too, so it deserves its own plan.
- **A NAS** works with Frigate, but [its makers recommend a local disk](https://docs.frigate.video/frigate/planning_setup), because a NAS adds delay and depends on the network. If the share is missing when the container starts, [Frigate may write to the local disk instead](https://docs.frigate.video/configuration/record). The router would have to refuse to start the container then. Our kernel has the drivers (NFS and SMB). Later.
- Until then: keep only events, not whole days, and a few days of them.

### How many cameras on an N100?

Frigate's makers measured [15 ms per picture with the small standard model, and about 25 to 30 ms with better ones](https://docs.frigate.video/frigate/hardware) on an N100, and say that only one detector fits. They describe such a box as good for "several" 1080p cameras with low to medium activity.

On paper, 30 ms are 33 pictures a second. With 5 a second for each camera with movement, and a quarter in reserve, that is 5 cameras that all see movement at the same time, or 10 with the small model.

That is for a machine that does nothing else. **For our box (8 GB, no fan, also a router) plan with 2 to 4 cameras** (estimate), each with a small second stream for recognition. More only if the trial shows it. Some users of the N100 also report trouble with video decoding ([1](https://github.com/blakeblackshear/frigate/discussions/16609), [2](https://community.home-assistant.io/t/vaapi-on-n100-stops-working-after-2-hours-requires-reboot/844954)), so the trial must run for days, not minutes.

## f) Other hardware

| What | When | Why |
|---|---|---|
| Newer Intel chips (`xe`) | Later | Small, but we have no machine to test it on. Same field, no new setting |
| Intel NPU (Core Ultra) | Later | The N100 has none. Its driver is already built with our kernel, but the firmware is missing, and it is [another device](https://github.com/intel/linux-npu-driver) (`/dev/accel/accel0`) with its own driver, so its own risk |
| AMD | Later, if users ask | The firmware alone is 31 MB. Recognition needs a special image of Frigate and a second device, `/dev/kfd`, that opens more of the kernel. We have no machine to test it on |
| Coral, M.2 or PCIe | **Never** | Frigate [no longer recommends it for new systems](https://docs.frigate.video/frigate/hardware). The driver is not part of Linux, its [project was closed in April 2026](https://github.com/google/gasket-driver), and there are open reports that it does not build with newer kernels. We would have to keep and sign it ourselves |
| Coral, USB | No | Same advice from Frigate, and the [software for it is closed too](https://github.com/google-coral/libedgetpu). It would also need USB devices in containers, which is a free list of devices by another name |
| Hailo | No, look again in a year | Fast, but its [driver](https://github.com/hailo-ai/hailort-drivers) has to be built separately for each kernel, and must fit Frigate's version exactly |

## g) What was tested

**Decoding and OpenVINO in a rootless container were not tested.** The PC runs Windows 11. Its Linux is a virtual machine without `/dev/dri`. There are no numbers of our own for decoding, OpenVINO, heat or the number of cameras; those above come from Frigate's makers or are marked as estimates.

Tested instead, on 2026-12-23:

- The size of the drivers, with a trial build of our kernel, and of the firmware.
- Podman with `--userns=auto` and a render node, in a VM of the router ([section b](#how-it-works-with---usernsauto)). The driver was `vgem`, which has no real chip behind it, so this says who may open the file, not whether graphics work.

Note that the router does not use rootless Podman: Podman runs as root there, and root *inside* the container is a user without rights. A test on the router itself therefore says more than one on a PC.

## Recommendation

1. **Build it for v0.2.0**, and release it only with a good result from the N100.
2. **`i915` only**, four firmware files, not loaded until needed.
3. **One switch per container**, off, with the warning.
4. **Start from the newest small update of the kernel**, 7.3.10 or later, and follow the fixes for `i915` from then on.
5. **Say honestly in the documentation** that Frigate on another machine is the safer choice, and that this is for people who want one box.

### The steps, in order

Each one is a pull request of its own.

1. **Shared memory:** `shm_mb`, and `shm_size` in `thermo compose`. Useful without graphics too.
2. **Kernel and image:** `i915`, four firmware files, the `blacklist` line, `0660` for the render node.
3. **The field `graphics`:** checks, loading the driver, starting the container, `thermo compose`, documentation.
4. **Speed limit and temperature guard**, with their alerts.
5. **Web interface:** the switch with its warning, and the state of the graphics chip.

Steps 2 to 5 are released together, never the switch without the guard.

**The gate before the release: the trial on the N100**, with a test version (0.1.6.x). Frigate runs for at least three days, with two and then four cameras; recorded video may stand in for them. Measured are routing speed, ping, temperature, power, pictures per second, and what the screen shows. The rule in [section d](#d-speed-and-heat) must be met. A short guide for the trial comes with the last step.

**In v0.2.1:** a second disk for volumes, with its own plan first. Until then, Frigate can only keep a few days of events.

### The tests

In VMs, on every pull request:

- Without the setting there is no `/dev/dri` in any container, and the driver is not loaded.
- With it: only the render node, never `card0`, and only in that container. As root and as another user.
- The driver is loaded only when the first such container starts.
- No supported chip: the settings apply, the router routes, only that container is down, and the reason is shown.
- The timed undo takes the setting back.
- `thermo compose`: every row of the table in section c.
- `shm_mb`: the size is right, and it counts towards the container's memory.
- The temperature guard, with made-up temperatures: slower, stop, alert, and back again.
- The boot file is not larger, and the update grows by less than 4 MB.

On the N100, by hand before each release that changes the kernel:

- Decoding H.264 and H.265, and recognition with OpenVINO.
- Routing speed and ping with and without Frigate.
- One hour under full load: the temperature, and what the guard does.
- A program that hangs the graphics chip on purpose: routing goes on.
- Whether the memory that the graphics chip uses counts towards the container's limit. We expect it, but have not checked it.
- The console on a connected screen, before and after the driver is loaded.

## Decisions of the owner

Answered on 2026-12-23:

1. **The risk is accepted:** one switch per container, off by default, with the warning.
2. **It goes into v0.2.0**, and so does shared memory.
3. **The trial on the N100 is the gate before the release:** at least three days, at least 95 % of the routing speed, and at most 2 ms more ping. Recorded video may stand in for cameras.
4. **The router may stop a container at 95 °C**, with an alert.
5. **Graphics first.** The second disk for volumes comes in v0.2.1.
6. **No `xe` at first**, so no Core Ultra 200V and newer, and no Arc B cards.
