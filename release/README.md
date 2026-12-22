# Signing releases

Releases are signed with keys that exist only on two encrypted USB sticks and on an offline computer while it signs. CI never has them. It builds the release **unsigned**, with only the public keys. The owner signs it offline, and publishes it.

| What | Signed with | Checked by |
|---|---|---|
| systemd-boot, and the boot file (UKI) with the root file system's verity hash on its command line | Secure Boot key | the firmware |
| `loader/keys/auto/{PK,KEK,db}.auth`, which enroll our certificates on first boot | Secure Boot primary key, once, when the keys are made | the firmware, in setup mode |
| the installer's boot file, which holds the disk's SHA-256 | Secure Boot key | the firmware |
| optional packages, such as Tailscale, and the list of them | package key | systemd at every start of the program; the router before it installs one |
| `SHA256SUMS` of the update payload and of the downloads | OpenPGP key | `systemd-sysupdate`; people who download |

There are two keys of each kind, a **primary** and a **backup**. Both Secure Boot certificates are in `db`, and both OpenPGP keys and both package certificates are in every image. If the primary keys are lost, the backup keys sign the next release, and routers in the field accept it without any change on them.

## What you need

- **The offline computer.** It has never been online and never will be, with the build container on it. Put the container there once, with a USB stick: `docker save thermopylae-builder:f45 > builder.tar` on the build machine, then `docker load < builder.tar` on the offline one. It signs, packages and checks, and needs no network for any of it.
- **Two USB sticks**, encrypted with LUKS, with a long passphrase. Label them "keys A" and "keys B", and keep them in different places.
- **One sheet of paper:** the passphrase, the fingerprints and the date. Keep it with neither stick.
- **Two more sticks** to carry builds to the offline computer and signed releases back. Format them before every use.

## Every time: prepare the offline computer

Before keys are made or used:

1. **Unplug the network cable and turn Wi-Fi off** (and Bluetooth). Don't rely on software for this: inside a container started with `--network none` there's never a route, whatever the computer itself is connected to.
2. **Turn swap off**, so that nothing in memory, keys included, is ever written to its disk: `sudo swapoff -a`, then `swapon --show` prints nothing.
3. **Check the clock** against a phone or a watch: `date -u`. Certificates and OpenPGP keys carry the date they were made, and a wrong clock makes keys that look expired, or not yet valid. Set it with `sudo date -u -s 'YYYY-MM-DD HH:MM'` if needed.
4. **Bring the repository over, and check it.** On the build machine: `git bundle create thermopylae.bundle v0.2.0` (the release tag, or `main` the first time), onto a transfer stick. On the offline computer: `git clone thermopylae.bundle thermopylae && cd thermopylae && git log -1 --format=%H`. That commit must be the one CI built (it prints it next to the build's hash), and the one on GitHub for the tag. Write it on the paper.

## Once: make the keys

On the offline computer, with stick A opened at `/mnt/keys-a`:

```
docker run --rm -it --network none -v /mnt/keys-a:/keys -v "$PWD":/src -w /src thermopylae-builder:f45 \
  bash release/create-keys /keys/thermopylae
```

`--network none`: the container has no network either. `release/create-keys` refuses to make release keys if it finds a route, but in such a container it never does, so that check proves nothing: the unplugged cable does. It refuses an existing directory too: release keys are made exactly once. The keys are written straight onto the encrypted stick.

1. **Write down what it prints**, the six fingerprints and the date until which they may sign, on the paper. They are generation 1: see "Keys over the years".
2. **Copy the whole directory to stick B**, then compare: `diff -r /mnt/keys-a/thermopylae /mnt/keys-b/thermopylae` prints nothing. Close both sticks.
3. **Put the public half into the repository**, with a third stick: copy `secureboot.crt`, `secureboot-backup.crt`, `packages.crt`, `packages-backup.crt`, `import-pubring.pgp`, `generation.json`, `auto/` and `FINGERPRINTS` into `release/keys/`. **Never** copy the `.key` files or `gnupg/`. Commit, and compare the fingerprints in the pull request with the paper.

From then on, CI builds every image with these public keys, so the image's keyring and enrollment files are the real ones.

## Each release

**0. Write what is new** in `release/notes/<version>.txt`, and commit it before the tag. It is plain text, at most 64 KiB, for people and not for developers: routers show it before they install the version. It is signed with the rest. Without it, CI refuses to build the release. In the same commit, set the last day this version is supported in `release/support-end`, six months ahead. Routers say it from 30 days before, and keep working after it.

**1. CI builds it**, for a tag `v<version>`. The workflow runs `SIGN=no build/image.sh` and `packaging/package.sh installer` with `PUBLIC_KEYS=release/keys`. It uploads the result as `thermopylae-os-<version>-<arch>-unsigned`, and prints the SHA-256 of its `BUNDLE.SHA256SUMS`, along with the commit.

**2. Check the build before it goes anywhere near the keys.** On the build machine:
- the commit is the one you mean to release;
- `sha256sum BUNDLE.SHA256SUMS` in the downloaded artifact matches the hash in the CI log;
- `sha256sum -c BUNDLE.SHA256SUMS` passes.

Copy the directory onto a freshly formatted transfer stick.

**3. Sign it, offline.** Open stick A, then:

```
mkdir -p /tmp/release && cp -r /media/transfer/0.2.0 /tmp/release/
docker run --rm -it --network none --tmpfs /tmp/keys:rw,size=16m,mode=0700 \
  -v /mnt/keys-a/thermopylae:/stick:ro -v /tmp/release:/out -v "$PWD":/src -w /src \
  thermopylae-builder:f45 bash -c 'cp -a /stick/. /tmp/keys/ &&
    release/sign /out/0.2.0 /tmp/keys && OUT=/out VERSION=0.2.0 KEYS_DIR=/tmp/keys packaging/package.sh'
```

The keys are mounted read-only and copied into `/tmp/keys`, a tmpfs: memory only, never the container's layer on the computer's disk, where deleted files can often be found again. OpenPGP needs to write next to its keys, which is why they're copied at all. With swap off, they never touch a disk unencrypted, and they're gone when the container ends.

`release/sign` shows the SHA-256 of `BUNDLE.SHA256SUMS` and asks whether it's the one in the CI log ("check before signing"). Compare it character by character, and answer `yes`. (Or set `BUNDLE_SHA256=<the hash from the log>`, and it compares for you.)

`release/sign`:
1. refuses anything that doesn't match `BUNDLE.SHA256SUMS`, any boot, disk, root, verity or installer file that isn't listed in it, more than one boot file, root or verity image, a list whose hash isn't the one you confirm, and a build that is signed already;
2. signs the boot files and writes them into the disk's boot partition, with the enrollment files;
3. makes and signs the update payload;
4. signs the installer last, after putting the signed disk's SHA-256 into it.

`packaging/package.sh` makes the qcow2, the Proxmox vma and the ISO, and signs their `SHA256SUMS`.

Close stick A **before** copying `/tmp/release/0.2.0/update` and `/tmp/release/0.2.0/dist` to the transfer stick. Then delete `/tmp/release`.

**Boot it before publishing.** On the build machine, restore the signed `vzdump-qemu-*.vma.zst` from `dist/` into a new Proxmox VM (or start the qcow2 under QEMU with OVMF's Secure Boot firmware) with **blank** firmware variables, the way a new router starts. It must enroll our keys on the first boot, start, and show `Secure Boot: enabled (user)` in `bootctl status`. If it doesn't, don't publish.

**4. Publish the source first.** The image contains programs under the GPL and the AGPL, so whoever can download it must be able to download its source from the same place. On the build machine, in the build container, with the build from step 2:

```
release/sources /work/release/0.2.0 /work/sources
server/updates/publish-sources /work/sources root@download.thermopylae-os.eu:/srv/download
```

`release/sources` collects about 2 GB: every source package of Fedora that the image, its boot file and the installer were made from, each with Fedora's signature; the kernel from kernel.org and its configuration; the two JavaScript libraries in the web interface; and our own source, exactly as it was built. It stops if anything is missing. CI does the same for a tag and keeps the result as `thermopylae-os-<tag>-<arch>-source`. Don't wait long: Fedora does not promise to keep every version. Files that didn't change since the last version are not uploaded again. Keep them for as long as the image can be downloaded.

**5. Publish**, from the build machine. `server/updates/publish` checks the signature again with the public key before anything goes online:

```
PUBRING=release/keys/import-pubring.pgp server/updates/publish 0.2.0/update user@updates.thermopylae-os.eu:/srv/updates stable x86-64
```

Upload `dist/` with its `SHA256SUMS.gpg` to a release on GitHub. That is free: each file must be smaller than 2 GB, and there is no limit for all of them together or for the downloads. It doesn't matter that GitHub is not in Europe: the files hold no personal data, and the signature shows whether they were changed. Do steps 1 to 5 once per architecture.

**Which versions stay online:** the newest and the one before it. Nothing older than 0.1.0 is ever published, because the link to the cloud starts there. Whoever needs an older version builds it from its tag. After a release:

1. On GitHub, delete the downloads of the version before the previous one. Keep its tag and its notes.
2. On our server, remove its snapshot in `/srv/updates/snapshots`, then the files in `/srv/updates/pool` that no snapshot uses any more: `find /srv/updates/pool -type f -links 1` lists them. Look at the list before you delete anything.
3. The same for its source in `/srv/download/source`, but only after its downloads are gone, and only files that are in no remaining `*_sources.sha256` list.

Wherever a release is announced, say that it is **early access**, as all versions before 1.0 are, and name `https://download.thermopylae-os.eu/source/` next to the downloads. The system says the first by itself: in the installer, during setup, on the console, in the web interface, and in the notes of the Proxmox VM.

## Keys over the years

Other systems have stopped updating because a key expired, or because a router that missed a few versions never got the new keys: Arch Linux and Manjaro users who hadn't updated in a while met "invalid or corrupted package" and had to repair the keyring by hand. Here a router never needs a person to get the newest keys, and an expired key never stops it.

**Generations.** The keys are made in generations. Each one is the same set as today: a primary and a backup key for updates (OpenPGP) and for packages (X.509), plus `generation.json`, which lists their public halves, the generation's number and the last day it may sign (`valid_until`). The first generation is 1.

**How long they last.**

| What | Lifetime | Why |
|---|---|---|
| a generation (`valid_until`) | **10 years**, to 31 December | Each new generation is a ceremony on the offline computer, so rarely is safer. A router lives 5 to 10 years. Ed25519 and RSA 4096 signatures are expected to stay strong for far longer. The limit is there so that a stick copied unnoticed long ago stops being useful, and so that the procedure gets practised. |
| new generation | **every 5 years**, at the latest when 2 years are left | Even a late rotation leaves years of margin. After expiry, the old keys can still introduce the new ones (see below). |
| OpenPGP keys themselves | **no expiry** (`never`) | gpg judges an expiry by the clock of the computer that checks. That is the trap that stopped other systems. Ours is the date in `generation.json`, judged by the date of each signature. |
| package certificates (X.509) | 100 years | systemd doesn't need a date on them. The generation's date counts, judged by the date inside the signed list of packages. |
| Secure Boot certificates | 100 years | The firmware ignores the date. A new Secure Boot key needs a signed update of `db`, which isn't built yet (issue #25). Generations don't change Secure Boot. |

**The chain.** A new generation is introduced by a statement, signed with the keys of the generation before it: `release/rotate-keys`. Every statement is kept in `release/keys/chain.json`, which goes into every image, into every update as `thermopylae-keys.json`, and onto the update server as `stable/keys.json`. A key can also be revoked by a statement, signed by a key of its own generation: `release/revoke-key`. Every statement carries its own signature, so the server needs no trust for it either.

**What a router does** (`internal/keys`), at every check for updates, before it looks at the new version:
1. It starts from the generation of the image it runs, or the newer one it reached before (kept in `/var/lib/thermopylae/keys/trust.json`).
2. It walks the chain: generation 2 if a key of 1 signed it, 3 if a key of 2 signed it, and so on, however many it missed. Statements that are damaged, or not signed with a key it trusts, are ignored, with a warning.
3. It writes what it trusts for systemd: `/etc/systemd/import-pubring.pgp`, which `systemd-sysupdate` then reads instead of the image's, and the package certificates in `/etc/verity.d/`.
4. It checks the signature of the new version. A signature counts if its key is in a trusted generation, was not revoked at the time, and the signature was made on or before that generation's `valid_until`, and before the next generation was introduced.

**Rules that keep it from getting stuck:**
- **The router's clock doesn't matter** for any of this. A signature is judged by its own date, so a router whose clock is wrong, or that was off for years, still checks correctly.
- **Expired keys can still introduce the next generation.** If the owner is late, the old keys sign the new ones anyway, and routers accept that, with a warning. Only revocation takes trust away.
- **What an expired or replaced key signs later is refused**, with a message that says so in words: "it was signed on 2032-03-01 with key …, which was valid only until 2031-12-31. Nothing was installed." No gpg error reaches the owner.
- **Older keys stay trusted for what they signed earlier**, so an update or a package list signed shortly before a rotation still installs.

**Revocation.** If a key may have been copied, the other key of its generation revokes it, from a date on (`since`). Signatures by it from that date on stop counting; if you don't know when it was copied, take the day it was made. A generation introduced by a revoked key is dropped again, and the router walks on with what remains. That covers the case where someone with a copied primary key published new keys of their own: once routers see the revocation, signed by the backup, they drop his keys and take the real ones. If both keys of a generation are revoked, or two different next generations are both signed by us, routers stop updating and say so, instead of guessing.

**Warnings** go where the owner sees them: on the console, in `thermo update`, in the notifications and on the Updates page. A wrong signature is the error of that check, in the same places.

**Limits.**
- Someone who controls the network between the server and a router can hide new statements. The router then just doesn't move on: it never trusts less than it did.
- A copied key can sign anything its generation may, until routers see its revocation. That is why the keys stay offline, and why the revocation goes out at once (`server/updates/publish-keys`), without waiting for a release.
- systemd checks a package image with every certificate in `/usr/lib/verity.d`, the image's own included, so a revoked package certificate of the running image stays usable for images already on the router. The router no longer accepts a list of packages signed with it, and the next image leaves it out.
- `systemd-sysupdate` only checks that the key is in its keyring, not the date. The router checks the date before, at every look for updates, and installs only what that check found.

### Making the next generation

On the offline computer, prepared as above, with stick A open at `/mnt/keys-a` and the repository there:

```
docker run --rm -it --network none -v /mnt/keys-a:/keys -v "$PWD":/src -w /src thermopylae-builder:f45 bash -c '
  GENERATION=2 release/create-keys /keys/thermopylae-2 &&
  release/rotate-keys /keys/thermopylae /keys/thermopylae-2 release/keys/chain.json'
```

1. Write the new fingerprints on the paper, with the generation's number and its date.
2. Copy `/mnt/keys-a/thermopylae-2` to stick B, and compare with `diff -r`. Keep the old generation on both sticks too: it signs revocations.
3. Put the public half of the new generation into `release/keys/` as in "Once: make the keys", with its `generation.json` and the changed `chain.json`. Commit. The next release is built with the new keys and signed with them: `release/sign /build /keys/thermopylae-2`.

If one key of the old generation is lost, sign with the other: `release/rotate-keys OLD NEW CHAIN backup`.

## Optional packages

They're signed the same way, but not with every release: only when a package gets a new version. On a machine with internet, `packages/build /tmp/packages` downloads and checks them, without a key. Compare `CONTENT` with a second person's, or with a second computer's, and write down its SHA-256. Carry the directory over, check that hash again, and prepare the offline computer as above. Then, with stick A open and the directory in `/tmp/release/packages`:

```
docker run --rm --network none --tmpfs /tmp/keys:rw,size=16m,mode=0700 \
  -v /mnt/keys-a/thermopylae:/stick:ro -v /tmp/release:/out -v "$PWD":/src -w /src \
  thermopylae-builder:f45 bash -c 'cp /stick/packages* /tmp/keys/ &&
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
| A stick is lost or broken | Open the other one, copy it to a new stick, check with `diff -r`. The keys never left your hands. |
| The passphrase is forgotten | The paper has it. Without it, both sticks are lost: see the last row. |
| The primary keys are lost or destroyed | Sign with the backup: `release/sign /build /keys backup` and `SIGNING_KEY=backup packaging/package.sh`. Routers in the field accept it. Make the next generation, signed with the backup: `release/rotate-keys OLD NEW CHAIN backup`. |
| A key may have been copied by someone else | Revoke it with the other key of its generation, and publish that at once: `release/revoke-key KEYS release/keys/chain.json FINGERPRINT SINCE "copied"`, then `server/updates/publish-keys release/keys/chain.json user@updates.thermopylae-os.eu:/srv/updates`. Then make the next generation, signed with the other key, and sign the next release with it. Don't publish the OpenPGP revocation certificate in `gnupg/openpgp-revocs.d/`: routers don't read it, and ours is enough. A stolen **Secure Boot** key stays trusted by routers that enrolled it, until a signed update of `db` removes it. That isn't built yet (issue #25). |
| A **package** key may have been copied | Revoke it as above, with its SHA-256 from `generation.json`, and sign the packages with the other key. |
| Both keys of one kind are lost | Routers can't verify what comes next. Updates: each router has to be installed again by hand. Secure Boot: Secure Boot has to be reset on each router. That is why there are two sticks in two places. |

**Replacing a key** means making the next generation, as in "Keys over the years": all keys for updates and packages are replaced together. Secure Boot keys stay as they are.

## Tests

`tests/vm/test_signing.py`, part of `tests/vm/run-all.sh`, does all of the above with **throwaway keys**. It:
1. makes throwaway twin keys, and a stranger's;
2. builds unsigned, as CI does, and checks that nothing in it is signed;
3. checks that a changed file is refused before signing, and that signing twice is refused;
4. signs and packages, and checks every signature against the right key and not the stranger's;
5. boots the signed disk with blank firmware variables, as Proxmox does with `pre-enrolled-keys=0`, and checks that Secure Boot is on;
6. accepts an update signed only with the backup keys, and refuses one signed by the stranger.

`tests/vm/test_keys.py` does the same for generations of keys, again with throwaway keys only: a router refuses a rotation signed by a stranger; two generations behind, it walks the chain and installs an update; it refuses an update signed with an expired key, with a clear message, but still accepts the next generation from that key; and it refuses a revoked key. `internal/keys` has the same cases as Go tests, and also runs `release/create-keys`, `rotate-keys` and `revoke-key`.

Development builds go the same way, `build/image.sh` signing with `release/sign` and the development keys of `build/genkeys.sh`, so every CI run exercises it.

Nothing in this repository makes, asks for, or stores real keys.
