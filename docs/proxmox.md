# Install on Proxmox VE

thermopylae-os is an early-access version, for testing. Keep the router you have now, ready to take over again.

You need Proxmox VE 8 or newer, two network bridges, and the Proxmox backup file of a release (`vzdump-qemu-*.vma.zst`). The virtual machine needs 2 cores, 2 GB of memory and 16 GB of disk.

## 1. Two bridges: internet and your network

The router has two network cards:

| Card | Meant for | Connect it to |
|---|---|---|
| `net0` | The internet (WAN) | A bridge that reaches your modem, or the network of the router in front of it |
| `net1` | Your network (LAN) | The bridge of your devices |

**Never put both on the same bridge or the same network.** The router would then give out addresses on the internet side, and your provider or your old router would answer on the LAN side.

Most Proxmox hosts have one bridge, `vmbr0`, with the host's own address on it. That is usually your LAN. For the WAN, make a second bridge on another physical port:

1. In Proxmox: your node → **System** → **Network** → **Create** → **Linux Bridge**.
2. **Bridge ports**: the port with the cable to your modem, for example `enp2s0`. Leave **IPv4/CIDR** and **IPv6/CIDR** empty: the host itself must not be on the internet side.
3. **Create**, then **Apply Configuration**.

Check the port name twice before you apply. The wrong one can cut the host off its network, and then only a screen and a keyboard on the host bring it back.

A host with one port can take the WAN as a VLAN from a switch that supports VLANs: make `vmbr0` **VLAN aware**, and give `net0` the VLAN's number as its **VLAN Tag** in step 3.

**Only one public address, for example on a rented server?** The host keeps it, and passes every port on to the router except those that it needs itself. [thermopylae-os.eu/proxmox](https://thermopylae-os.eu/proxmox/) writes the network file for that from the one you have, and adds extra addresses or a subnet later. The router has the same page under **Settings** → **Tools**.

## 2. Restore the virtual machine

Copy the file to the host, into `/var/lib/vz/dump/`, for example from your PC with `scp vzdump-qemu-*.vma.zst root@HOST:/var/lib/vz/dump/`.

Then, on the host's shell:

```
qmrestore /var/lib/vz/dump/vzdump-qemu-*.vma.zst 200 --unique 1 --storage local-lvm
```

`200` is the number of the new VM: use one that is free. `local-lvm` is the storage for its disks. Keep `--unique 1`: without it, every copy has the same MAC addresses.

In the web interface the same is: storage **local** → **Backups** → the file → **Restore**, with **Unique** ticked.

## 3. Choose the bridges

The VM's **Hardware**:

1. `net0`: **Edit**, choose the WAN bridge (for example `vmbr1`).
2. `net1`: **Edit**, choose the LAN bridge (for example `vmbr0`), and untick **Disconnect**. It comes unplugged, so that nothing happens on your network before you chose.

Leave the model at **VirtIO** and **Multiqueue** at 2.

## 4. First start

Start the VM and open its **Console**. It asks, in this order:

1. To press Enter, after the early-access notice.
2. Which port goes to the internet: the one with the MAC address that **Hardware** shows for `net0`.
3. The internet address: `auto` (DHCP) for most modems and for a router in front of it, a fixed address, or `pppoe` with the user name and password from your provider.
4. A VLAN number, if your provider needs one: `none` otherwise.
5. The router's address on your network, for example `192.168.10.1/24`. Choose a network that your old router does not use.
6. An administrator account, and, if you like, your SSH key from GitHub or Codeberg.

At the end it says where the web interface is. Open `https://` and that address from a device on the LAN bridge, and log in with the account. The browser warns once about the certificate, because the router made it itself.

If the host and your PC are on the LAN bridge, the router's DHCP now gives them addresses too. Give the Proxmox host a fixed address, so that it stays where you expect it.

## 5. A way back

Move over in steps, and keep the old router as it is until the new one has run for a while:

- Your old router, whether a device or a VM, stays configured. Unplug it, or stop the VM, rather than deleting it.
- Only one router may run on the same networks at a time. Two DHCP servers on one network hand out addresses that don't work.
- To go back: stop thermopylae-os (**Shutdown**), and start or plug in the old router again. Devices get their old addresses after their DHCP lease ends, or at once if you reconnect them.
- Before larger changes, save the settings in a file: **Settings** → **System** → **Settings file**. A new VM restored from the same file takes them back.

Inside the VM, a change that nobody confirms within a minute is undone, and a system update that does not start brings back the version before it. Neither needs Proxmox.

Not tested yet: Proxmox backups and snapshots of a running router, and live migration. Use them only with the way back above at hand.

## Updates

The router looks for a new version once a day and tells you in the web interface. You install it and restart when it suits you. The VM keeps its number, its MAC addresses and its settings.
