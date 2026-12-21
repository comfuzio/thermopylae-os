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

1. **Write down what it prints**, the six fingerprints, on the paper.
2. **Copy the whole directory to stick B**, then compare: `diff -r /mnt/keys-a/thermopylae /mnt/keys-b/thermopylae` prints nothing. Close both sticks.
3. **Put the public half into the repository**, with a third stick: copy `secureboot.crt`, `secureboot-backup.crt`, `packages.crt`, `packages-backup.crt`, `import-pubring.pgp`, `auto/` and `FINGERPRINTS` into `release/keys/`. **Never** copy the `.key` files or `gnupg/`. Commit, and compare the fingerprints in the pull request with the paper.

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
| The primary keys are lost or destroyed | Sign with the backup: `release/sign /build /keys backup` and `SIGNING_KEY=backup packaging/package.sh`. Routers in the field accept it. Make new keys, which become the backup in the next releases (see below). |
| A key may have been copied by someone else | Sign the next release with the other key of the same kind, and replace the stolen one (see below). For OpenPGP, publish its revocation certificate, `gnupg/openpgp-revocs.d/`. A stolen **Secure Boot** key stays trusted by routers that enrolled it, until a signed update of `db` removes it. That isn't built yet (issue #25). |
| A **package** key may have been copied | Sign the packages with the other key, and leave the stolen certificate out of the next release: routers trust it until they are updated. |
| Both keys of one kind are lost | Routers can't verify what comes next. Updates: each router has to be installed again by hand. Secure Boot: Secure Boot has to be reset on each router. That is why there are two sticks in two places. |

**Replacing a key.** Make a new pair, on the offline computer, into an empty directory, with `release/create-keys`. Take the **one new key** you need from it, and give it the name of the key it replaces. Then rebuild `import-pubring.pgp`, `auto/` and `FINGERPRINTS` with `release/create-keys --test` on a copy, which adds what is missing. Check the result against the paper, and update both sticks and `release/keys/`.

This step is not automated or tested yet, so do it slowly. Releases signed until then keep working, because routers trust both keys.

## Tests

`tests/vm/test_signing.py`, part of `tests/vm/run-all.sh`, does all of the above with **throwaway keys**. It:
1. makes throwaway twin keys, and a stranger's;
2. builds unsigned, as CI does, and checks that nothing in it is signed;
3. checks that a changed file is refused before signing, and that signing twice is refused;
4. signs and packages, and checks every signature against the right key and not the stranger's;
5. boots the signed disk with blank firmware variables, as Proxmox does with `pre-enrolled-keys=0`, and checks that Secure Boot is on;
6. accepts an update signed only with the backup keys, and refuses one signed by the stranger.

Development builds go the same way, `build/image.sh` signing with `release/sign` and the development keys of `build/genkeys.sh`, so every CI run exercises it.

Nothing in this repository makes, asks for, or stores real keys.
