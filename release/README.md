# Signing releases

CI builds each release **unsigned**, with only the public keys. The owner signs it with two YubiKeys, on their own computer, and publishes it, with one command. The private keys exist in three places: in the YubiKeys, which never give them out; in one encrypted file; and in the memory of an offline computer when they are made or put into the YubiKeys. CI never has them, and neither has the computer that signs.

| What | Signed with | Checked by |
|---|---|---|
| systemd-boot, and the boot file (UKI) with the root file system's verity hash on its command line | Secure Boot key | the firmware |
| `loader/keys/auto/{PK,KEK,db}.auth`, which enroll our certificates on first boot | Secure Boot primary key, once, when the keys are made | the firmware, in setup mode |
| the installer's boot file, which holds the disk's SHA-256 | Secure Boot key | the firmware |
| optional packages, such as Tailscale, and the list of them | package key | systemd at every start of the program; the router before it installs one |
| `SHA256SUMS` of the update payload and of the downloads | OpenPGP key | `systemd-sysupdate`; people who download |

There are two keys of each kind, a **primary** and a **backup**. Both Secure Boot certificates are in `db`, and both OpenPGP keys and both package certificates are in every image. If the primary keys are lost, the backup keys sign the next release, and routers in the field accept it without any change on them.

## Each release: one command

Write what is new in `release/notes/<version>.txt`, set `VERSION` and `release/support-end`, merge, and tag (see "Each release, by hand", step 0). When CI is green, in a terminal in this repository:

```
release\make 0.2.1          on Windows, in PowerShell or cmd
release/make 0.2.1          elsewhere, or in Git Bash
```

It asks for the PIN of the YubiKeys once for each, and for a touch for every signature: 5 for each architecture. After a longer pause it waits until you press Enter, and a touch that came too late can be repeated. Then:

1. it checks that the tag is on `main`, that the whole CI run for it is green, and that the build it fetches has the hash in CI's log;
2. it signs in the build container, with the scripts of the tag. The container never sees a key: it puts what has to be signed into a folder, and `release/yubikey` has the YubiKey sign it;
3. it checks every signature against the public keys in the tag, and starts the signed version in a virtual machine with Secure Boot on;
4. it shows the notes, and **asks before anything is public**. Then it publishes the source, the downloads on GitHub, and the update for routers.

If it stops, for whatever reason, start it again: what is done is not done twice. Optional packages, when one has a new version: `release\make packages`. They need YubiKey two.

You need Docker, `gh` (logged in), SSH access to our server, and [GnuPG](https://gnupg.org) 2.4 or later. On Windows: `winget install GnuPG.GnuPG`. The text above the notes on GitHub is `release/page.md`.

### What the YubiKeys hold

Two YubiKeys of the series 5 with firmware 5.2.3 or later (4096-bit RSA and Ed25519 in their OpenPGP part). Passkeys, codes and logins on them live in other parts and are not touched. `release/yubikey check` shows what is in the OpenPGP part, and changes nothing.

| | Signature place | Authentication place |
|---|---|---|
| YubiKey one | updates (Ed25519) | Secure Boot |
| YubiKey two | optional packages | Secure Boot |

Only the primary keys are in them. The backup keys stay in the encrypted file, so one stolen or broken YubiKey never takes both keys of a kind.

- **Why this is safe enough on a computer that is online:** the keys cannot be read out of a YubiKey. A computer that somebody has taken over could at most have something else signed while the owner types the PIN and touches it, instead of taking the keys for good. `release/make` limits even that: it signs the build that CI made, and checks the result.
- **What it does not protect against:** such a computer can show one thing and sign another. Whoever fears that signs offline, as below: that still works.
- **A YubiKey is lost:** three wrong PINs lock it. Its keys count as copied only if the finder may know the PIN. Buy another one, and put the keys into it as below. Until then, sign offline.

### Once: put the keys into the YubiKeys

On the offline computer, with a kit (`release/kit KIT`, no build needed) and `thermopylae-keys.luks` on the transfer stick:

```
sudo bash offline yubikeys
```

It refuses a YubiKey whose OpenPGP part is in use, lets you choose the PINs, puts the keys in, requires a touch for each signature, and signs once with each key to check it.

**To rehearse** all of it with throwaway keys, on any computer: `release/create-keys --test DIR` in the build container, `release/yubikey fill DIR one` with an empty YubiKey, then `TEST_PUBLIC=<the public half of DIR> release/make 0.2.0`. It never publishes. A YubiKey with test keys may be filled again; one with real keys, not.

## Offline: what you need

Making the keys, putting them into YubiKeys, and signing without YubiKeys happen on an offline computer.

- **The offline computer.** Either one that has never been online and never will be, or any computer started from a USB stick with Fedora KDE Plasma Desktop 45 (check its signature first), with the network cable unplugged and Wi-Fi off. The second is weaker in one way: its firmware has been online before. Its own disks are not mounted, and nothing is written to them. Not a virtual machine or a container on a computer that is in use: whoever controls that computer can read the keys out of its memory. Everything stays in its memory, so signing needs 24 GB of it, and making the keys 8 GB.
- **The key file**, `thermopylae-keys.luks`: 32 MB, encrypted with LUKS2 (Argon2id). It's safe to keep where others might read it, such as a password manager or a cloud drive, because without the passphrase it's of no use. Keep it in at least three places that don't depend on each other, and not only in ones that sync with each other: a file deleted or damaged in one is soon gone from the other too.
- **The passphrase**, which `release/offline` makes: 24 random signs, about 119 bits. Whoever gets a copy of the file can try passphrases for as long as they like, so it must not be one that a person thought up. It's written on **two papers, in two places**, and never typed into a computer that has a network, nor stored in one. Whoever has the file and the passphrase has the keys; if the passphrase is lost, so are the keys.
- **One USB stick**, the transfer stick, at least 32 GB, to carry files to the offline computer and back.

## Offline, the short way: one script

`release/offline` does everything the following sections describe, on the Fedora live system, and stops at anything unexpected. On the build machine, `release/kit` fills a directory for the transfer stick, and prints a checksum for the paper:

```
release/kit KIT                                        # to make the keys, once
release/kit KIT amd64/0.2.0 arm64/0.2.0 [packages.tar]  # to sign a release: one build or both
```

`packages.tar` is made in the build container: `packages/build /tmp/p && tar cf packages.tar -C /tmp/p .` Copy what is in `KIT` onto the transfer stick. On the offline computer, open a terminal in the transfer stick's folder:

```
sudo bash offline keys       # once: makes the keys, and leaves them locked in thermopylae-keys.luks
sudo bash offline yubikeys   # puts the primary keys into two YubiKeys, with thermopylae-keys.luks on the stick
sudo bash offline sign       # a release without YubiKeys, with thermopylae-keys.luks on the stick: leaves the signed files in "signed/amd64" and "signed/arm64" on the transfer stick
```

It checks that there is no network and no swap, asks about the clock and the checksum, keeps everything in memory, reads the key file back from the stick, and tries every key in it once. `offline keys` leaves the public half in `public` on the transfer stick: that goes into `release/keys/`. The checksum on the paper protects the files on their way. It can't protect against a build machine that was already taken over when it made them.

The rest of this page explains the same steps one by one, by hand.

## Every time: prepare the offline computer

Before keys are made or used:

1. **Unplug the network cable and turn Wi-Fi off** (and Bluetooth). Don't rely on software for this: inside a container started with `--network none` there's never a route, whatever the computer itself is connected to.
2. **Turn swap off**, so that nothing in memory, keys included, is ever written to its disk: `sudo swapoff -a`, then `swapon --show` prints nothing.
3. **Check the clock** against a phone or a watch: `date -u`. Certificates and OpenPGP keys carry the date they were made, and a wrong clock makes keys that look expired, or not yet valid. Set it with `sudo date -u -s 'YYYY-MM-DD HH:MM'` if needed.
4. **Bring the repository over, and check it.** On the build machine: `git bundle create thermopylae.bundle v0.2.0` (the release tag, or `main` the first time), onto a transfer stick. On the offline computer: `git clone thermopylae.bundle thermopylae && cd thermopylae && git log -1 --format=%H`. That commit must be the one CI built (it prints it next to the build's hash), and the one on GitHub for the tag. Write it on the paper.

## Once: make the keys

On the offline computer, make the key file and open it at `/mnt/keys`. Use a random passphrase, as above:

```
cd /dev/shm
truncate -s 32M thermopylae-keys.luks
sudo cryptsetup luksFormat --type luks2 --pbkdf argon2id thermopylae-keys.luks
sudo cryptsetup open thermopylae-keys.luks thermo-keys
sudo mkfs.ext4 -O ^has_journal /dev/mapper/thermo-keys
sudo mkdir -p /mnt/keys && sudo mount /dev/mapper/thermo-keys /mnt/keys
docker run --rm -it --network none -v /mnt/keys:/keys -v "$PWD":/src -w /src thermopylae-builder:f45 \
  bash release/create-keys /keys/thermopylae
```

`--network none`: the container has no network either. `release/create-keys` refuses to make release keys if it finds a route, but in such a container it never does, so that check proves nothing: the unplugged cable does. It refuses an existing directory too: release keys are made exactly once. The keys are written straight into the encrypted file. That file is in memory (`/dev/shm`) while it is made.

1. **Write down what it prints**, the six fingerprints and the date until which they may sign, on the paper. They are generation 1: see "Keys over the years".
2. **Copy the public half** for step 4 to the transfer stick, then close the file: `sudo umount /mnt/keys && sudo cryptsetup close thermo-keys`.
3. **Copy `thermopylae-keys.luks` to the transfer stick**, compare it with `cmp`, and open the copy once with the passphrase from the paper. Then keep it in its places.
4. **Put the public half into the repository**: copy `secureboot.crt`, `secureboot-backup.crt`, `packages.crt`, `packages-backup.crt`, `import-pubring.pgp`, `generation.json`, `auto/` and `FINGERPRINTS` into `release/keys/`. **Never** copy the `.key` files or `gnupg/`. Commit, and compare the fingerprints in the pull request with the paper.

From then on, CI builds every image with these public keys, so the image's keyring and enrollment files are the real ones.

Development images change too: `release/sign` adds both release certificates to the `db` that they enroll (`ALSO_TRUST`), next to their own. So a test machine can move to a release with Secure Boot on. The other way round never: with release keys, `release/sign` refuses `ALSO_TRUST`, and a release trusts only the two release certificates. A machine that enrolled an older development image has to [enroll again](../docs/secure-boot.md#from-a-development-image-to-a-release).

## Each release, by hand

**0. Write what is new** in `release/notes/<version>.txt`, and commit it before the tag. It is plain text, for people and not for developers. Routers show it before they install the version, together with the notes of every version they skipped, and afterwards under "What changed in this version, and before". An introduction may come first, then lists under these headings, each only if it has something to say:

```
Security:
- What was unsafe, and what the owner should do.

New:
- What the router can do now.

Changed:
- What works in another way than before.

Fixed:
- What went wrong, as people noticed it.

Removed:
- What is gone, and what to use instead.
```

`build/changelog <version>` puts the notes of all versions together, at most 64 KiB. It is signed with the rest. Without it, CI refuses to build the release. In the same commit, set the last day this version is supported in `release/support-end`, six months ahead. Routers say it from 30 days before, and keep working after it. Also write the day of the release into `release/notes/dates`, and run `node web/build-site.ts`: it makes the changelog of the website from the same notes. Put the website on the server only after the release is public.

**1. CI builds it**, for a tag `v<version>`. The workflow runs `SIGN=no build/image.sh` and `packaging/package.sh installer` with `PUBLIC_KEYS=release/keys`. It stops at once if the tag and `VERSION` differ, or if `release/keys/` holds no release keys. It uploads the result as `thermopylae-os-v<version>-<arch>-unsigned`, and prints the SHA-256 of its `BUNDLE.SHA256SUMS`, along with the commit.

The build is ready long before the tests are, because they run side by side. A pull request from a branch named `release-...` rehearses it with throwaway keys; its results are named `REHEARSAL` and are never signed.

**2. Check the build before it goes anywhere near the keys.** On the build machine:
- **the whole run for the tag is green**, the tests included;
- the commit is the one you mean to release;
- `sha256sum BUNDLE.SHA256SUMS` in the downloaded artifact matches the hash in the CI log;
- `sha256sum -c BUNDLE.SHA256SUMS` passes.

Copy the directory onto a freshly formatted transfer stick.

**3. Sign it, offline.** Open the key file at `/mnt/keys`, read-only (`cryptsetup open --readonly`, `mount -o ro`), then:

```
mkdir -p /tmp/release && cp -r /media/transfer/0.2.0 /tmp/release/
docker run --rm -it --network none --tmpfs /tmp/keys:rw,size=16m,mode=0700 \
  -v /mnt/keys/thermopylae:/keys:ro -v /tmp/release:/out -v "$PWD":/src -w /src \
  thermopylae-builder:f45 bash -c 'cp -a /keys/. /tmp/keys/ &&
    release/sign /out/0.2.0 /tmp/keys && OUT=/out VERSION=0.2.0 KEYS_DIR=/tmp/keys packaging/package.sh'
```

The keys are mounted read-only and copied into `/tmp/keys`, a tmpfs: memory only, never the container's layer on the computer's disk, where deleted files can often be found again. OpenPGP needs to write next to its keys, which is why they're copied at all. With swap off, they never touch a disk unencrypted, and they're gone when the container ends.

`release/sign` shows the SHA-256 of `BUNDLE.SHA256SUMS` and asks whether it's the one in the CI log ("check before signing"). Compare it character by character, and answer `yes`. (Or set `BUNDLE_SHA256=<the hash from the log>`, and it compares for you.)

`release/sign`:
1. refuses anything that doesn't match `BUNDLE.SHA256SUMS`, any boot, disk, root, verity or installer file that isn't listed in it, more than one boot file, root or verity image, a list whose hash isn't the one you confirm, and a build that is signed already;
2. signs the boot files and writes them into the disk's boot partition, with the enrollment files;
3. makes and signs the update payload;
4. signs the installer last, after putting the signed disk's SHA-256 into it.

`packaging/package.sh` makes the qcow2, the Proxmox vma and the ISO, and signs their checksums, `SHA256SUMS_amd64` or `SHA256SUMS_arm64`. A PC can sign both: the architecture comes from the boot file, not from the computer.

Close the key file **before** copying `/tmp/release/0.2.0/update` and `/tmp/release/0.2.0/dist` to the transfer stick. Then delete `/tmp/release`.

**Boot it before publishing.** On the build machine, restore the signed `vzdump-qemu-*.vma.zst` from `dist/` into a new Proxmox VM (or start the qcow2 under QEMU with OVMF's Secure Boot firmware) with **blank** firmware variables, the way a new router starts. It must enroll our keys on the first boot, start, and show `Secure Boot: enabled (user)` in `bootctl status`. If it doesn't, don't publish.

**4. Publish the source first.** The image contains programs under the GPL and the AGPL, so whoever can download it must be able to download its source from the same place. On the build machine, in the build container, with the build from step 2:

```
release/sources /work/release/0.2.0 /work/sources
server/updates/publish-sources /work/sources root@download.thermopylae-os.eu:/srv/download
```

`release/sources` collects about 2 GB: every source package of Fedora that the image, its boot file and the installer were made from, each with Fedora's signature; the kernel from kernel.org and its configuration; the two JavaScript libraries in the web interface; and our own source, exactly as it was built. It stops if anything is missing. CI does the same for a tag and keeps the result as `thermopylae-os-<tag>-<arch>-source`. Don't wait long: Fedora does not promise to keep every version. Files that didn't change since the last version are not uploaded again. Keep them for as long as the image can be downloaded.

**5. Publish**, from the build machine. `server/updates/publish` checks the signature again with the public key before anything goes online:

```
PUBRING=release/keys/import-pubring.pgp server/updates/publish 0.2.0/update user@updates.thermopylae-os.eu:/srv/updates stable x86-64   # and the arm64 build: ... stable arm64
```

Upload `dist/` with its signed checksums to a release on GitHub. That is free: each file must be smaller than 2 GB, and there is no limit for all of them together or for the downloads. It doesn't matter that GitHub is not in Europe: the files hold no personal data, and the signature shows whether they were changed. Do steps 1 to 5 once per architecture.

**Which versions stay online:** the newest and the one before it. Nothing older than 0.1.0 is ever published, because the link to the cloud starts there. Whoever needs an older version builds it from its tag. After a release:

1. On GitHub, delete the downloads of the version before the previous one. Keep its tag and its notes.
2. On our server, remove its snapshot in `/srv/updates/snapshots`, then the files in `/srv/updates/pool` that no snapshot uses any more: `find /srv/updates/pool -type f -links 1` lists them. Look at the list before you delete anything.
3. The same for its source in `/srv/download/source`, but only after its downloads are gone, and only files that are in no remaining `*_sources.sha256` list.

Wherever a release is announced, say that it is **early access**, as all versions before 1.0 are, and name `https://download.thermopylae-os.eu/source/` next to the downloads. The system says the first by itself: in the installer, during setup, on the console, in the web interface, and in the notes of the Proxmox VM.

## Keys over the years

Other systems have stopped updating because a key expired, or because a router that missed a few versions never got the new keys: Arch Linux and Manjaro users who hadn't updated in a while met "invalid or corrupted package" and had to repair the keyring by hand. Here a router never needs a person to get the newest keys, and an expired key never stops it.

**Generations.** The keys are made in generations. Each one is the same set as today: a primary and a backup key for updates (OpenPGP) and for packages (X.509), plus `generation.json`, which lists their public halves, the generation's number and the last day it may sign (`valid_until`). The first generation is 1. The Secure Boot keys are not part of it: every generation takes them over from the one before.

**How long they last.**

| What | Lifetime | Why |
|---|---|---|
| a generation (`valid_until`) | **10 years**, to 31 December | Each new generation is a ceremony on the offline computer, so rarely is safer. A router lives 5 to 10 years. Ed25519 and RSA 4096 signatures are expected to stay strong for far longer. The date makes sure the keys are replaced and the procedure gets practised. It is no protection against a copied key: a thief writes any date into a signature. Revocation and the next generation are. |
| new generation | **every 5 years**, at the latest when 2 years are left | Even a late rotation leaves years of margin. After expiry, the old keys can still introduce the new ones (see below). |
| OpenPGP keys themselves | **no expiry** (`never`) | gpg judges an expiry by the clock of the computer that checks. That is the trap that stopped other systems. Ours is the date in `generation.json`, judged by the date of each signature. |
| package certificates (X.509) | 100 years | systemd doesn't need a date on them. The generation's date counts, judged by the date inside the signed list of packages. |
| Secure Boot certificates | 100 years | The firmware ignores the date. A new Secure Boot key needs a signed update of `db`, which isn't built yet (issue #25). So `release/create-keys` takes the Secure Boot keys of the generation before over as they are (`PREVIOUS`): routers only start what keys in their firmware signed. |

**The chain.** A new generation is introduced by a statement, signed with both keys of the generation before it: `release/rotate-keys`. Every statement is kept in `release/keys/chain.json`, which goes into every image, into every update as `thermopylae-keys.json`, and onto the update server as `stable/keys.json`. A key can also be revoked by a statement, signed by the keys of its own generation: `release/revoke-key`. Every statement carries its own signatures, so the server needs no trust for it either.

**What a router does** (`internal/keys`), at every check for updates, before it looks at the new version:
1. It starts from the generation of the image it runs, and the generations and revocations it found before (kept in `/var/lib/thermopylae/keys/trust.json`). It also reads the chain in its image, at once, so a revocation that came with the image counts before the first check.
2. It walks the chain: generation 2 if a key of 1 signed it, 3 if a key of 2 signed it, and so on, however many it missed. It judges every step again each time, by the rules below. Statements that are damaged, or not signed with a key that may sign them, are ignored, with a warning.
3. It writes what it trusts for systemd: the keys of the newest generation in `/etc/systemd/import-pubring.pgp`, which `systemd-sysupdate` then reads instead of the image's, and the package certificates of all generations, without revoked ones, in `/etc/verity.d/`.
4. It checks the signature of the new version. A signature counts if its key is of the newest generation it trusts, is not revoked, and the signature was made on or before that generation's `valid_until`.

**The rules.** The date in a signature is written by whoever signs. Once a key may have been copied, it says nothing, so no rule trusts it to limit a revocation or a generation.
1. **A revoked key counts for nothing**: no new generation, no revocation, no update, no list of packages, whatever date its signature carries. The date a revocation names is only shown to the owner.
2. **A generation stays while one key that introduced it is not revoked.** That is why both keys sign a rotation: it survives the revocation of either.
3. **The backup is above the primary.** The primary update key is revoked by itself or by the backup; the backup only by itself. A package key is revoked by an update key of its generation that is not revoked; the backup package key only by the backup update key. A stolen primary can't revoke the backup, and if the two keys revoke each other, the backup stays.
4. **A router is never left without a key.** A revocation that would take the last update key or the last package key of a generation doesn't count.
5. **Two different next generations**, both signed by keys that count, stop the walk with a warning, unless the router already trusts one of them: then it keeps that one. It never guesses.
6. **Only the newest generation signs what is installed.** Once a router trusts generation 3, a signature by generation 2 is refused, whatever its date. So after a rotation, the current version and the packages are signed again with the new keys (see "Making the next generation"). The package certificates of older generations stay in `/etc/verity.d/`, so packages installed before still start; which packages come at all, the signed list decides.
7. **Expiry never stops a router.** The router's clock is never used. A signature made after its generation's last day doesn't count for an update, with a message that says so in words: "it was signed on 2032-03-01 with key …, which was valid only until 2031-12-31. Nothing was installed." But the keys of an expired generation still introduce the next one, and routers accept that, with a warning. No gpg error reaches the owner.

**Revocation.** If a key may have been copied, revoke it at once and publish the revocation (`release/revoke-key`, then `server/updates/publish-keys`), signed with both keys, or with the backup if the primary is the one copied. From then on routers trust nothing it signs. A generation that only that key introduced is dropped again, with all after it, and the router walks on with what remains. That covers the case where someone with a copied primary key published new keys of their own: once routers see the revocation and the real next generation, signed by the backup, they drop the thief's keys and take the real ones. What the revoked key signed honestly before must be signed again: the current version and, for a package key, the packages, with the other key or the next generation.

**Warnings** go where the owner sees them: on the console, in `thermo update`, in the notifications and on the Updates page. A wrong signature is the error of that check, in the same places.

**Limits.**
- Someone who controls the network between the server and a router can hide new statements. The router then just doesn't move on: it never trusts less than it did. A router that never heard of a revocation, or of a newer generation, still trusts the old key, so a copied old key works against routers kept away from the server. That is why the keys stay offline, and why a revocation goes out at once, without waiting for a release.
- A copied key can sign anything its generation may, until routers see its revocation.
- If the backup itself is copied, its holder can revoke the primary and introduce keys of their own. Two keys can't protect against that; the backup is never outside the key file, except in the offline computer's memory.
- systemd checks a package image with every certificate in `/usr/lib/verity.d`, the image's own included, so a certificate revoked after an image was built stays usable for package images already on routers running it. The router no longer accepts a list of packages signed with it, and the next image leaves it out (`build/package-certs`).
- `systemd-sysupdate` only checks that the key is in its keyring, not the date. The router checks the date before, at every look for updates, and installs only what that check found.

### Making the next generation

On the offline computer, prepared as above, with a copy of the key file in `/dev/shm`, open at `/mnt/keys`, and the repository there:

```
docker run --rm -it --network none -v /mnt/keys:/keys -v "$PWD":/src -w /src thermopylae-builder:f45 bash -c '
  GENERATION=2 PREVIOUS=/keys/thermopylae release/create-keys /keys/thermopylae-2 &&
  release/rotate-keys /keys/thermopylae /keys/thermopylae-2 release/keys/chain.json'
```

1. Write the new fingerprints on the paper, with the generation's number and its date. The Secure Boot fingerprints are the same as before: compare them.
2. Close the key file, copy it to the transfer stick, and replace the copies in all its places. The old generation stays in it too: it signs revocations.
3. Put the public half of the new generation into `release/keys/` as in "Once: make the keys", with its `generation.json` and the changed `chain.json`. Commit.
4. **The new keys go out with the next release, and only then.** Build it with the new `chain.json`, sign it with the new keys (`release/sign /build /keys/thermopylae-2`) and publish it: `server/updates/publish` publishes the chain with it. Right after, sign the list of packages and the packages again with the new `packages.key`, and publish them. Don't publish the chain alone before: a router that reads it refuses what the old generation signs, the version on the server included.

If one key of the old generation is lost, sign with the other: `release/rotate-keys OLD NEW CHAIN backup`.

## Optional packages

They're signed the same way, but not with every release: only when a package gets a new version. `release/make packages` does all of it with YubiKey two. By hand, offline: On a machine with internet, `packages/build /tmp/packages` downloads and checks them, without a key. Compare `CONTENT` with a second person's, or with a second computer's, and write down its SHA-256. Carry the directory over, check that hash again, and prepare the offline computer as above. Then, with the key file open at `/mnt/keys` and the directory in `/tmp/release/packages`:

```
docker run --rm --network none --tmpfs /tmp/keys:rw,size=16m,mode=0700 \
  -v /mnt/keys/thermopylae:/keys:ro -v /tmp/release:/out -v "$PWD":/src -w /src \
  thermopylae-builder:f45 bash -c 'cp /keys/packages* /tmp/keys/ &&
    packages/sign /out/packages /out/packages-signed /tmp/keys/packages.key /tmp/keys/packages.crt'
```

Publish `packages-signed` from the build machine:

```
PKGCERT=release/keys/packages.crt server/updates/publish-packages packages-signed user@updates.thermopylae-os.eu:/srv/updates
```

If the primary package key is lost, use `packages-backup.key` and `packages-backup.crt` in both commands. See [packages](../packages/README.md).

## When something goes wrong

| What happened | What to do |
|---|---|
| A copy of the key file is lost or damaged | Take another one, and put a new copy in its place. Compare its SHA-256 with `thermopylae-keys.luks.sha256`. |
| Someone else may have a copy of the key file | Without the passphrase it's of no use to them. If they may have the passphrase too, the keys count as copied: see below. |
| The passphrase is forgotten | The papers have it. Without them, the key file can't be opened by anyone: see the last row. |
| The primary keys are lost or destroyed | Sign with the backup: `release/sign /build /keys backup` and `SIGNING_KEY=backup packaging/package.sh`. Routers in the field accept it. Make the next generation, signed with the backup: `release/rotate-keys OLD NEW CHAIN backup`. |
| A key may have been copied by someone else | Revoke it, and publish that at once: `release/revoke-key KEYS release/keys/chain.json FINGERPRINT SINCE "copied" backup` for a copied primary (both keys otherwise), then `server/updates/publish-keys release/keys/chain.json user@updates.thermopylae-os.eu:/srv/updates`. Routers then refuse everything that key signed, also what it signed honestly before: sign the current version again with the other key. Then make the next generation, signed with the other key, and sign the next release with it. Don't publish the OpenPGP revocation certificate in `gnupg/openpgp-revocs.d/`: routers don't read it, and ours is enough. A stolen **Secure Boot** key stays trusted by routers that enrolled it, until a signed update of `db` removes it. That isn't built yet (issue #25). |
| A **package** key may have been copied | Revoke it as above, with its SHA-256 from `generation.json`, and sign the list of packages and the packages again with the other key: routers refuse the list, and systemd the packages, signed with the revoked one. |
| Both keys of one kind are lost | Routers can't verify what comes next. Updates: each router has to be installed again by hand. Secure Boot: Secure Boot has to be reset on each router. That is why the key file is kept in several places, and the passphrase on two papers. |

**Replacing a key** means making the next generation, as in "Keys over the years": all keys for updates and packages are replaced together. Secure Boot keys stay as they are: `release/create-keys` takes them over from the generation before.

## Tests

`tests/vm/test_signing.py`, part of `tests/vm/run-all.sh`, does all of the above with **throwaway keys**. It:
1. makes throwaway twin keys, and a stranger's;
2. builds unsigned, as CI does, and checks that nothing in it is signed;
3. checks that a changed file is refused before signing, and that signing twice is refused;
4. signs and packages, and checks every signature against the right key and not the stranger's;
5. boots the signed disk with blank firmware variables, as Proxmox does with `pre-enrolled-keys=0`, and checks that Secure Boot is on; starts the same disk on a machine that enrolled a development image; and checks that a machine with only other keys refuses it;
6. accepts an update signed only with the backup keys, and refuses one signed by the stranger.

`tests/release-signing.sh` signs through `release/yubikey`, where test keys in files play the YubiKey, and checks that a wrong key is refused.

`tests/vm/test_keys.py` does the same for generations of keys, again with throwaway keys only: a router refuses a rotation signed by a stranger; two generations behind, it walks the chain and installs an update; it refuses an update signed with an expired key, with a clear message, but still accepts the next generation from that key; and it refuses a revoked key. `internal/keys` has the same cases as Go tests, those of a copied key too (backdated signatures, revocations by a revoked key, two keys revoking each other, never no key left), and also runs `release/create-keys`, `rotate-keys`, `revoke-key`, `build/package-certs` and `server/updates/publish-keys`.

Development builds go the same way, `build/image.sh` signing with `release/sign` and the development keys of `build/genkeys.sh`, so every CI run exercises it.

Nothing in this repository makes, asks for, or stores real keys.
