# Plan: choose the kernel, and restart less

**Status: a plan for v0.2.2. Nothing here is built. Two parts were tried in a virtual machine on 29 December 2026, and [the numbers](#measured) are from there.**

## In short

- **Two kernels to choose from**, in Settings: *Long-term* (now 7.3), which everybody has unless they choose otherwise, and *Newest* (7.4 and later), for new hardware.
- **An update without a new kernel no longer restarts the machine.** Only the programs start again. In the tests the internet was gone for 1.3 seconds instead of about a minute.
- **A new kernel comes about once a month**, or at once when it closes a serious hole.

## What restarts today

Nothing restarts by itself, and no setting and no optional package needs it. Only a new version of the system does, and then always the whole machine. On our test router (Intel N100) that took 62 seconds.

The reason is how a version is made: the kernel, the boot image and the checksum of the system are one signed file, and only a full start reads it.

## Restart less

systemd can end all programs, switch to another system and start again, while the kernel runs on ("soft reboot"). The kernel keeps what forwards the traffic: ports, addresses, routes, firewall rules and open connections.

### Measured

| | Internet gone | Devices reach the router |
|---|---|---|
| Full restart of the N100, with an update | 62 s until it could be reached again | the same |
| Soft reboot into the same version, in a VM | 0.9 s | no gap |
| Soft reboot into **another** version, in a VM | 1.3 s | no gap |

One ping every 0.1 seconds, two internet lines with fixed addresses. The programs, such as DNS and the web interface, were back after about 6 seconds. Settings and mode were the same, and a kernel module of the new version could be loaded.

**Not tried yet:** lines with DHCP and PPPoE, VPNs, containers, Suricata in IPS mode, IPv6, and any real hardware. PPPoE will probably dial again.

### How it works

1. The new version goes into the other slot, as today, and its signature is checked, as today.
2. The router compares the kernels. **Only if both have the very same build of the kernel**, it offers "Switch now, about a second". Otherwise it offers a restart. The same version number is not enough: the modules are signed with a key made for each build, and the kernel refuses those of another.
3. It opens the new system with the checksum from the signed boot file, never from anywhere else.
4. `/var` and `/etc` move over, and systemd starts from the new system.
5. The health check runs, as after a start. If it fails, the router goes back.

### What has to be solved

- **The way back must be as safe as today.** Today a version that fails three starts is given up by the boot loader. After a soft reboot the boot loader has seen nothing. Proposal: if the health check fails, or does not answer within three minutes, the machine restarts fully into the old version. A watchdog outside of the new system has to do that.
- **`/etc` was open twice** in the test, and the kernel warned about it. The old one has to be let go first.
- **What only runs in the first seconds of a full start** (checking the disk, giving files in `/etc` their old content back) must run here, too, or ask for a full restart.
- **The kernel must stay the same file** between versions. Today CI builds it again when its cache is gone. It has to be kept with the release.
- **Secure Boot:** the firmware only checks full starts. Here the running, checked version checks the next one. The chain holds, and the next full start checks it again.

The switch stays a button. The router does not do it by itself.

## Choose the kernel

| Choice | Kernel | For whom |
|---|---|---|
| **Long-term** (default) | 7.3.x, with fixes [until October 2028](https://www.kernel.org/category/releases.html) | almost everybody |
| **Newest** | 7.4 (out since 20 December 2026), then 7.5 and so on | hardware that the other does not know |

- **Not a list of versions.** Each kernel has to be tested with everything else, and an old one without fixes is a danger. Two is what we can keep up with.
- **Newest starts at its second or third fix release**, as [decided](phase-1-tech-stack.md#3-kernel), so not with 7.4.0.
- **Changing it needs one full restart**, as a trial: if the router does not come up well, it goes back to the other kernel by itself.
- **It is a setting of the machine**, not of the configuration. Restoring an older configuration never changes the kernel.
- **The next long-term kernel** becomes the default after it ran as *Newest* for some months.

### What it costs

| | Now | With two kernels |
|---|---|---|
| Download of an update | about 540 MB | about 675 MB |
| Boot files on the disk, for two versions | 160 MB of 1 GB | 320 MB of 1 GB |
| Signatures for each release and architecture | 5 | 6 |
| Tests | all, once | all on *Long-term*; start, network, VPN and update tests on *Newest* |

The system holds the modules of both kernels, so both have the same root and the same checksum. The names of the boot files must not confuse routers with older versions, which only know one for each version.

## Order

1. Keep the kernel's file with each release, and say in the update whether the kernel is new.
2. The soft reboot, with the way back and its test: power cut, a version that hangs, a version that fails.
3. The same on the N100, with a real line.
4. The second kernel and its setting.

Each is a pull request of its own. If the way back cannot be made as safe as today, part 2 is not released.

## Questions for the owner

1. **Long-term as the default, also for new routers?** Suggested: yes.
2. **A new kernel about once a month**, unless there is a serious hole? Suggested: yes.
3. **Both parts in v0.2.2?** Suggested: fewer restarts first. The second kernel follows when it is ready.
