# Plan: new versions of Tailscale and NetBird within days

**Status: a plan. Nothing here is built.** What it says about the makers was read in their source code, and checked on their real downloads, on 24 December 2026: Tailscale 1.106.6 and NetBird 0.85.2. The [last part](#decisions) says what the owner decided, and what is still open.

Today each new version waits for a person: we check it, carry it to the offline computer, sign it and publish it. That is right for the system, but slow for programs that talk to the internet all day. Tailscale published about 29 versions in the last 12 months. NetBird published 16 in the last ten weeks.

**In short:** the owner decided on 24 December 2026 that a program signed only by its maker may run on the router, for Tailscale and NetBird only, and that the router must refuse older versions. So the router checks **the maker's own signature** instead of ours, for these two programs only. It takes only a version that is newer than the one it has. It tries the new version, and goes back by itself if that fails. Our server only passes the files on: it can hold a version back, but it can't forge one. No new key of ours is needed.

## How the makers sign

| | Tailscale | NetBird |
|---|---|---|
| Signed for Linux | Every `.tgz`, and the RPMs | **Only the RPMs.** Not the `.tar.gz` we use today, nor its list of checksums |
| How | Ed25519, in two steps: a root key signs the signing keys, a signing key signs the file | One OpenPGP key (RSA 3072) |
| Where the trust starts | Two root keys, built into Tailscale's program; its source says they are kept offline | The public key on `pkgs.netbird.io`. The secret key is in NetBird's build system at GitHub |
| Can the key be replaced? | Signing keys yes, at any time. Root keys only with a new version of the program | Only by telling everybody the new one |
| Does the signature name the version? | **No**, but the folder inside the signed file does: `tailscale_1.106.6_amd64/` | Yes, the RPM's signed header does |
| Checked by us | The whole way from the root key to the file. A changed file is refused | Both RPMs, amd64 and arm64: valid |

### Tailscale, in detail

From [`clientupdate/distsign`](https://github.com/tailscale/tailscale/tree/v1.106.6/clientupdate/distsign):

1. Fetch `distsign.pub`, a list of signing keys, and `distsign.pub.sig`. One of the root keys must have signed it.
2. Fetch the file and `FILE.sig`, 64 bytes.
3. The signature is over the BLAKE2s-256 of the file followed by its length (8 bytes, little endian). One of the signing keys must have made it.

Three weaknesses to know, all of which the router can deal with:

- **Old versions stay valid.** The signature of 1.60.0 is good with the key of today. Whoever controls the download could offer an old version with known holes as if it were new. So the router reads the version from inside the signed file, and refuses one that is not newer than what it has.
- **The list of signing keys has no date.** If Tailscale takes a stolen signing key off the list, somebody on the way can still show the old list. Only our signed list of [unsafe versions](../packages/unsafe), or a new version of the system, can stop that.
- **The signature says who made it, not that it is good.** That is what the trial is for.

### NetBird, in detail

Until now we wrote that NetBird signs nothing. **That was wrong.** It is true for the `.tar.gz` files, the release page and the tag. But NetBird's build signs its RPMs, and both of 0.85.2 carry a valid signature of the key `AA9C 09AA 9DEA 2F58 112B 40DF DFFE AB2F D267 A61F` ("Wiretrustee", NetBird's former name, from 2021, without an end date).

What that is worth:

- **It protects against** a file that was swapped on the way, on a mirror, or on the release page by somebody who does not have the key.
- **It does not protect against** somebody who takes over NetBird's build system at GitHub: the key is there, too. There is no second, offline key above it, as Tailscale has.
- **The program in the RPM is not the one we ship today.** It is built with one more option, for keys on smart cards (`pkcs11`), which loads the system's C library. It must be tried on our image before we choose it.

NetBird has a second, better system, much like Tailscale's: root key, signing keys, dates, and a list of withdrawn keys ([`reposign`](https://github.com/netbirdio/netbird/tree/v0.85.2/client/internal/updater/reposign)). But it signs only the installers for Windows and macOS. In the five versions we looked at, from 0.70.0 to 0.85.2, there is no such signature for any Linux file. If NetBird also signed the Linux `.tar.gz` that way, it would solve all of this. It is worth asking them.

**What we have instead, and would lose:** today we rebuild NetBird from its source, and the result is the same, byte for byte. That notices a release that does not match its source. A router can't do that: it takes a compiler and gigabytes. Our server could, for every version, before it passes it on.

## Ways to do it

| | Who vouches | Speed | If it goes wrong |
|---|---|---|---|
| **A. The maker's signature** (decided) | Tailscale, NetBird | Hours, or as many days as we choose | A thief of the maker's key reaches our routers, like every other user of that program |
| **B. A "quick key" of ours, online**, that signs after automatic tests | Our build computer | Hours | A thief of that computer reaches all our routers. A new, tempting target |
| **C. A "quick key" of ours in a small hardware key**, that a person touches for each version | The owner | Days, if somebody is there. For NetBird about every five days | The best protection, but it depends on one person, also on holiday |
| **D. As today**, offline | The owner | Weeks | Known holes stay open for longer |
| **E. Only HTTPS and the checksum on the maker's page** | Whoever controls that page | Hours | Not acceptable: the checksum comes from the same place as the file |

**Why A:** whoever installs Tailscale or NetBird trusts its maker already, as the program carries their traffic. Checking the maker's signature adds nobody new. B adds a target of our own that is worth attacking, and C fails when nobody is there.

**What A costs:** today, no program runs on the router that we did not sign, and the kernel checks each block of it as it is read. With A that is no longer so for these two. Instead, the router checks the whole file each time the program starts. Everything else stays: the program sees only its own files, runs without the rights it does not need, and can write nowhere but in its own folder.

CrowdSec, ZeroTier and Suricata stay as they are: we build or collect them ourselves, so there is no maker's signature to check.

## From the maker to the router

1. **Our server looks** for new versions every hour, and fetches the files with their signatures.
2. **It tests them**, without any key: the signature, the version inside, for NetBird also the rebuild from source, and the package's VM tests, next to the newest system.
3. **It passes them on**, unchanged, with the maker's signature, once they are at least **three days** old. A version that its maker replaces the next day never arrives. An urgent fix can go out sooner.
4. **The router looks** once a day, as now. It checks everything itself, as if our server were hostile:
   - the maker's signature, with the maker's keys that are part of **our signed system**;
   - name, version and processor, from inside the signed file;
   - newer than every version that has worked on this router, and not in our signed list of unsafe versions (see [No older versions](#no-older-versions));
   - only the files we expect: no links, no scripts. The maker's install scripts are never run.

Fetching from us and not from the maker has one more reason: a router with its own Headscale or NetBird server never talks to the maker today, and that must stay so.

If our server is gone, nothing breaks: the installed version keeps running, and the page says how long ago the router last heard of news.

**On the disk**, the router keeps the file exactly as the maker signed it, with its signature. At each start it checks the file and unpacks the programs into memory, where nothing else can change them. That takes about 80 MB for Tailscale and 45 MB for NetBird. On routers with 2 GB that must be measured first. The alternative is to unpack them on the disk, which is protected only against everybody but the administrator.

## No older versions

The router must refuse a version that is older than what it has, also when the maker's signature on it is good. For Tailscale this matters most: old signatures stay valid, so a good signature alone says nothing about age.

- **The version is read from inside the signed file**, never from its name, from our server's list or from the address it came from. If the version inside and the one that was announced differ, the file is refused.
- **The router remembers the highest version that worked on it**, for each of the two programs. A download must be higher than that. The same version again is refused, too, unless the file is the same, byte for byte.
- **Removing the program does not reset this.** The number is kept apart from the program's data, and "Delete its data" leaves it alone. Otherwise, removing and installing again would be a way around it.
- **A new router has no such number.** It takes no version below the lowest one that our signed system names, which each new version of the system raises.
- **Going back is not a download.** After a failed trial, or with the button, the router returns to the version that is still on its own disk, whose signature it checks again. That is the only older version it ever starts, and not if our signed list calls it unsafe.
- **By hand, too:** `thermo package install NAME FILE` refuses an older file in the same way.
- **An undone change** may bring back the version before, from the disk, like going back. An older settings file may name a version that is no longer on the disk: then the router takes the newest one instead, and says so.

What this can't do: a router that was never told of a new version doesn't know that it is missing one. If our server is held back or gone, the router says how long ago it last heard of news.

## Trying a new version, and going back

1. Download and check it, while the old one keeps running. If something is wrong, stop here.
2. Note how it is now: logged in or not, its own address, which devices it reaches.
3. Stop the program, and copy its data (`/var/lib/tailscale`, `/var/lib/netbird`).
4. Start the new version.
5. **It works if**, within two minutes, it is as it was before: logged in, the same address, a connection to its server, its network interface there, and the firewall rules still right. And in the ten minutes after that, it must not crash.
6. If not, **go back**: the old version *and* the copied data, as a new version may change the data in a way that the old one can't read. The version is marked as failed on this router and not tried again. An alert says why.

Rules that hold for all of it:

- **Somebody may be connected through the program that is being replaced.** So the way back never waits for a click, and it also works after a power cut in the middle: the router notes each step first, and finishes going back at the next start.
- **No verdict without internet.** If the internet or the maker's service was already down before, the router does not start a trial. If it fails during one, the router goes back, but does not mark the version as bad.
- **The last version stays**, with a button to return to it.
- **The timed undo stays.** The version is part of the configuration today, so a new one with the button is a change like any other, undone after 60 seconds if nobody confirms. At night nobody can confirm. There, the check of step 5 would have to do it. That is new, so the owner decides.

## No update by the maker's server

The maker must never replace the program on the router by itself, past the checks above.

**Tailscale.** Its server can ask a device to update itself (`POST /update`). The program does it if its setting `AutoUpdate.Apply` is on. We never set it, and that leaves a gap: while it is unset, the administrator of the tailnet can switch it on for all devices from Tailscale's web page. Our static program counts as one that can update itself. We expect the attempt to fail on the router, as the program's files can't be written there, but **we have not tested that**. So, as the first step and apart from everything else:

- set `AutoUpdate.Apply` to `false` explicitly, and look at it regularly like the other settings;
- never set `TS_ALLOW_ADMIN_CONSOLE_REMOTE_UPDATE`;
- a VM test in which Headscale, or an imitation of Tailscale's server, asks for an update, and nothing changes.

**NetBird.** Its server can name a version that devices should have. On Linux the program answers "auto-update not supported on this platform" and installs nothing, as only Windows and macOS are supported. That can change with any version, so it gets the same test, repeated for every new version before our server passes it on.

## Settings and page

Packages get one more setting, for these two only:

| `updates` | |
|---|---|
| `notify` (proposed default) | The page and an alert say that there is a new version. One click installs it |
| `night` | By itself, at night, with the trial above |
| `off` | Only by hand |

The page shows the version, who signed it ("signed by Tailscale", "signed by NetBird", "signed by Thermopylae"), its age, and what the last trial said.

## Steps

Each is a pull request of its own.

1. **No update by the maker's server:** the setting and the test. Small, useful at once, and independent of all else.
2. **Trial and way back** for packages as they are today, with our signature. Useful at once, too.
3. **Tailscale by its maker's signature:** the check, no older versions, the keys in the image, the files in memory.
4. **NetBird by its RPM's signature**, after its other build was tried on our image.
5. **Our server fetches, tests and passes on.** Files for the owner to install.
6. **The setting `night`**, last, once the others have proved themselves.

Tests in VMs, with keys made for the test: a good update. A file changed by one bit. Signed by a stranger. An old version with a good signature, offered as new; the same after the program was removed and its data deleted; and as a file by hand. A version inside that is not the one announced. The wrong processor. A signing key that the root key did not sign. An unsafe version. A version that does not start, one that starts but does not connect, one that crashes after five minutes, a power cut at each step: each must end with the old version, its data and its login. No internet during the trial. And an administrator who is connected through Tailscale while it is updated.

## Not known yet

- Whether an older Tailscale or NetBird can still read the data of a newer one. That is why we copy it, but if the maker's server changes something about the device during the trial, the copy may be out of date.
- Whether NetBird's build with `pkcs11` runs inside the limits of our service.
- How the router should read an RPM. A small reader of our own would have to be tested very well, as it sees the file before the signature is checked. `rpmkeys` is a larger program that is not in the image today.
- How much memory it takes on small routers.

## Decisions

**Decided by the owner on 24 December 2026:** a program that only its maker signed may run on the router (way A), for **Tailscale and NetBird only**. The router must refuse older versions. All other packages, and the system itself, still need our own signature.

**Still open**, each with a suggestion:

| | Question | Suggestion | Why |
|---|---|---|---|
| 1 | **NetBird:** is its one key, kept in its build system at GitHub, good enough? | Yes, if our server also rebuilds each version from its source first, and passes it on only if the result is the same. Otherwise NetBird stays with our own signature, and only Tailscale becomes quick | The rebuild notices a release that does not match its source, which the key alone can't |
| 2 | **How long to wait** before a new version is passed on? | Three days. For an urgent security fix, as soon as our tests have passed | Makers replace a bad version within days |
| 3 | **What is the default**, `notify` or `night`? | `notify` | Nothing changes on the router unless its owner says so, as with the system |
| 4 | **At night, may the router's own check take the place of the person** who confirms a change? | Yes, but only for these two programs, only if their owner chose `night`, and only once the trial and the way back have proved themselves | Without it there is no `night`. The timed undo stays for every other change |
| 5 | **Our server:** may it fetch, test and pass on by itself? | Yes. It needs a computer that can run VMs, and gets no key | It can hold a version back, but can't forge one |
| 6 | **Ask NetBird** to sign its Linux files as it does those for Windows and macOS? | Yes. It is a public request in our name, so the owner makes it | It would bring an offline key and dates, and end the need for the RPM |
