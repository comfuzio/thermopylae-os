> [!WARNING]
> **Early access: for testing only.** Keep your old router ready. It comes as it is, without any warranty. Supported until @SUPPORT@.

## Which file?

| Your computer | File |
|---|---|
| Proxmox VE | `vzdump-qemu-thermopylae-os_@VERSION@_amd64.vma.zst`, with [this guide](https://github.com/comfuzio/thermopylae-os/blob/main/docs/proxmox.md) |
| A PC or mini PC with two or more network ports | `thermopylae-os_@VERSION@_amd64.iso`, on a USB stick or a DVD. **It erases the disk you choose** |
| Another virtual machine host (KVM) | `thermopylae-os_@VERSION@_amd64.qcow2` |
| An ARM computer with UEFI | `thermopylae-os_@VERSION@_arm64.iso`. Never tried on a real one yet |
| Raspberry Pi 5 Model B | `thermopylae-os_@VERSION@_arm64.qcow2`, only with [this guide](https://github.com/comfuzio/thermopylae-os/blob/main/docs/raspberry-pi-5.md). Never tried on a real one yet |

The PC needs UEFI, a 64-bit processor of about 2015 or newer (x86-64-v3), and 16 GB of disk. How to check a download: [README](https://github.com/comfuzio/thermopylae-os#download). Source code of everything in the images: <https://download.thermopylae-os.eu/source/>. A router that runs an older version finds this one under Updates: it needs no download.

Did it work, or not? Please [tell us](https://github.com/comfuzio/thermopylae-os/issues), with your computer and its network cards. Never post passwords or your public address.

## What is in it

