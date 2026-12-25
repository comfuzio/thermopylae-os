# Try it on a Raspberry Pi 5

**Nobody has started thermopylae-os on a Raspberry Pi yet.** This page is for someone who likes to experiment, with a Pi that may fail to start. It is too early to use one as your router. Keep the router you have.

State of this page: 25 December 2026, for version 0.2.0. Older versions don't start this way.

## Is it too early?

For daily use, yes. For a try, no: Fedora 45 starts on a Pi 5 since autumn 2026, and we use the same start-up files.

| Part | State |
|---|---|
| Start-up firmware | The Pi has no UEFI firmware of its own, which thermopylae-os needs. Fedora puts U-Boot on the SD card, and U-Boot offers what is needed. |
| Start from SD card or NVMe | Works with [Fedora 45](https://nullr0ute.com/2026/10/raspberry-pi-5-on-fedora/), on every variant of the Model 5B. The Pi 500 and the Compute Module 5 are not ready. |
| Start from a USB stick or USB disk | Does not work, says Fedora. So our installer cannot be used, and this page writes the disk directly. |
| Built-in network port | Works with Fedora 45. Our kernel has the same drivers, but it is the plain Linux kernel, and we don't know whether Fedora adds something that is missing here. |
| Network adapters on USB | The drivers and their firmware are in the image: Realtek RTL8153 (1 Gbit/s) and RTL8156 (2.5 Gbit/s), ASIX AX88179. |
| Our image with U-Boot | Starts in an emulated machine, from an NVMe disk. That says nothing about the Pi's own chips. On the Pi itself, U-Boot comes from the Fedora card (step 2), which is a different build. |

## What to buy

- Raspberry Pi 5, **Model B**, with 4 GB of memory or more. Not a Pi 500 or a Compute Module.
- The official 27 W power supply. Disks and adapters need the power.
- A cooler with a fan.
- An NVMe board for the Pi, and a small NVMe disk, 32 GB or more.
- An adapter to connect that NVMe disk to your PC by USB. You need it once.
- A microSD card, 16 GB or more.
- **One network adapter on USB 3**, with one of the chips above. The Pi has one network port, and a router needs two.
- A micro-HDMI cable, a screen, and a USB keyboard. The first setup is on the screen.

You also need a PC with Fedora Linux, or Fedora in a virtual machine that can use the card reader.

## 1. Check the Pi with Fedora

This shows whether the Pi, the card and the adapter work, before thermopylae-os comes into it.

1. Download the **Fedora 45 Minimal** image for **aarch64** from [fedoraproject.org](https://fedoraproject.org/).
2. Find the name of the SD card with `lsblk`, for example `/dev/sdb`. Look at the size. **Everything on the disk that you name in the next step is erased.**
3. Write the card. Put in your own file name and `/dev/` name:

       sudo dnf install arm-image-installer qemu-img
       sudo arm-image-installer --target=none --media=/dev/sdX --image=Fedora-Minimal-FILE.raw.xz

4. Start the Pi with this card, without the NVMe disk. Log in, and look at `ip link`: both the built-in port and the USB adapter should be there.

If Fedora does not start, stop here. thermopylae-os will not start either.

## 2. Make it a start-up card

The card keeps Fedora's start-up files, but must no longer start Fedora.

1. Turn off the Pi, and put the card back into the PC.
2. Open its first partition, a small one with `config.txt` in it.
3. Rename the folder `EFI` to `EFI.off`. Change nothing else.

U-Boot then finds nothing to start on the card, and goes on to the NVMe disk.

## 3. Write thermopylae-os to the NVMe disk

1. Get the file `thermopylae-os_VERSION_arm64.qcow2`, version 0.2.0 or newer, from [our releases](https://github.com/comfuzio/thermopylae-os/releases). Not the ISO: a Pi can't start it. Until 0.2.0 is published there, please wait for it.
2. Connect the NVMe disk to the PC, and find its name with `lsblk`. **It is erased.**
3. Write it, with your own names:

       sudo qemu-img convert -p -O raw thermopylae-os_VERSION_arm64.qcow2 /dev/sdX
       sync

4. Put the disk into the Pi, and the start-up card too. The card stays in.

## 4. First start

1. Connect the screen, the keyboard and the USB adapter (in a blue USB port). **Connect no network cable yet**, so that nothing at home is disturbed.
2. Turn the Pi on, and give it five minutes.
3. The screen should say **Welcome to thermopylae-os**. Press Enter and answer the questions. It asks which port goes to the internet.
4. Connect that port to a network of the router you have now. Connect a single PC to the other port, not your whole network.
5. Open the address that the screen shows.

## Send this back

If it works, the output of these commands. If you can't log in, photos.

    thermo status
    uname -r; cat /proc/device-tree/model; echo
    ip -br link
    journalctl -b -p warning --no-pager | tail -100

Remove your public address and the hardware addresses (like `d8:3a:dd:…`) if others will read it.

If it doesn't start:

- A photo of the **last thing on the screen**, and how long it stayed there. A short video of the start is even better.
- Whether step 1 with Fedora worked, and which version of Fedora.
- The text on the board that starts with "Raspberry Pi 5 Model B", and its memory size.
- The names of the NVMe board, the disk and the network adapter.
- The colour and the blinking of the small light on the Pi.

## Back to normal

Take out the card and the NVMe disk. Nothing is written to the Pi itself by these steps.

## What nobody has tried

- Everything on real hardware, above all: the start from NVMe, the picture on the screen, the built-in network port, the fan.
- An update, and the way back to the old version after a bad one.
- Whether the hardware address of the built-in port stays the same after a restart. The router knows its ports by it.
- The speed. Smart queues, a VPN and CrowdSec need a lot from the processor.

## Why not the "real" UEFI firmware?

There is one for the Pi 5, [rpi5-uefi](https://github.com/worproject/rpi5-uefi). Its authors no longer maintain it, the last version is from March 2024, and newer boards need a [copy by someone else](https://github.com/NumberOneGit/rpi5-uefi) that has only trial versions. With both, the built-in network port does not work.

## Sources

- Fedora on the Pi 5: [article of October 2026](https://nullr0ute.com/2026/10/raspberry-pi-5-on-fedora/), [discussion](https://discussion.fedoraproject.org/t/raspberry-pi-5-images-for-fedora-44/183204)
- U-Boot: [support for the Pi 5's PCIe](https://github.com/u-boot/u-boot/commit/de9ea19cf7), June 2026. It is in Fedora 45's version, 2026.10.
- Linux 7.3: [the Pi 5's device tree](https://git.kernel.org/pub/scm/linux/kernel/git/stable/linux.git/tree/arch/arm64/boot/dts/broadcom/bcm2712-rpi-5-b.dts?h=linux-7.3.y)
