# Signing releases

Releases are signed with keys that exist only on two encrypted USB sticks and on an offline computer while it signs. CI never has them. It builds the release **unsigned**, with only the public keys. The owner signs it offline, and publishes it.

| What | Signed with | Checked by |
|---|---|---|
| systemd-boot, and the boot file (UKI) with the root file system's verity hash on its command line | Secure Boot key | the firmware |
| `loader/keys/auto/{PK,KEK,db}.auth`, which enroll our certificates on first boot | Secure Boot primary key, once, when the keys are made | the firmware, in setup mode |
| the installer's boot file, which holds the disk's SHA-256 | Secure Boot key | the firmware |
| `SHA256SUMS` of the update payload and of the downloads | OpenPGP key | `systemd-sysupdate`; people who download |

There are two keys of each kind, a **primary** and a **backup**. Both certificates are in `db`, and both OpenPGP keys are in every image's keyring. If the primary keys are lost, the backup keys sign the next release, and routers in the field accept it without any change on them.

## What you need

- **The offline computer.** It has never been online and never will be, with the build container on it. Put the container there once, with a USB stick: `docker save thermopylae-builder:f45 > builder.tar` on the build machine, then `docker load < builder.tar` on the offline one. It signs, packages and checks, and needs no network for any of it.
- **Two USB sticks**, encrypted with LUKS, with a long passphrase. Label them "keys A" and "keys B", and keep them in different places.
- **One sheet of paper:** the passphrase, the fingerprints and the date. Keep it with neither stick.
- **Two more sticks** to carry builds to the offline computer and signed releases back. Format them before every use.

## Once: make the keys

On the offline computer, with stick A opened at `/mnt/keys-a`:

```
docker run --rm -it --network none -v /mnt/keys-a:/keys -v "$PWD":/src -w /src thermopylae-builder:f45 \
  bash release/create-keys /keys/thermopylae
```

`--network none`: the container has no network either, and `release/create-keys` refuses to make release keys if it finds a route. It refuses an existing directory too: release keys are made exactly once.

1. **Write down what it prints**, the four fingerprints, on the paper.
2. **Copy the whole directory to stick B**, then compare: `diff -r /mnt/keys-a/thermopylae /mnt/keys-b/thermopylae` prints nothing. Close both sticks.
3. **Put the public half into the repository**, with a third stick: copy `secureboot.crt`, `secureboot-backup.crt`, `import-pubring.pgp`, `auto/` and `FINGERPRINTS` into `release/keys/`. **Never** copy the `.key` files or `gnupg/`. Commit, and compare the fingerprints in the pull request with the paper.

From then on, CI builds every image with these public keys, so the image's keyring and enrollment files are the real ones.

## Each release

**1. CI builds it**, for a tag `v<version>`. The workflow runs `SIGN=no build/image.sh` and `packaging/package.sh installer` with `PUBLIC_KEYS=release/keys`. It uploads the result as `thermopylae-os-<version>-<arch>-unsigned`, and prints the SHA-256 of its `BUNDLE.SHA256SUMS`, along with the commit.

**2. Check the build before it goes anywhere near the keys.** On the build machine:
- the commit is the one you mean to release;
- `sha256sum BUNDLE.SHA256SUMS` in the downloaded artifact matches the hash in the CI log;
- `sha256sum -c BUNDLE.SHA256SUMS` passes.

Copy the directory onto a freshly formatted transfer stick.

**3. Sign it, offline.** Open stick A, then:

```
mkdir -p /tmp/release && cp -r /media/transfer/0.2.0 /tmp/release/
docker run --rm -it --network none -v /mnt/keys-a/thermopylae:/keys:ro -v /tmp/release:/out -v "$PWD":/src -w /src \
  thermopylae-builder:f45 bash -c 'cp -a /keys /tmp/keys &&
    release/sign /out/0.2.0 /tmp/keys && OUT=/out VERSION=0.2.0 KEYS_DIR=/tmp/keys packaging/package.sh'
```

The keys are mounted read-only and copied into the container's own temporary storage, which disappears with it: OpenPGP needs to write next to its keys.

`release/sign`:
1. refuses anything that doesn't match `BUNDLE.SHA256SUMS`, or that is signed already;
2. signs the boot files and writes them into the disk's boot partition, with the enrollment files;
3. makes and signs the update payload;
4. signs the installer last, after putting the signed disk's SHA-256 into it.

`packaging/package.sh` makes the qcow2, the Proxmox vma and the ISO, and signs their `SHA256SUMS`.

Close stick A **before** copying `/tmp/release/0.2.0/update` and `/tmp/release/0.2.0/dist` to the transfer stick. Then delete `/tmp/release`.

**4. Publish**, from the build machine. `server/updates/publish` checks the signature again with the public key before anything goes online:

```
PUBRING=release/keys/import-pubring.pgp server/updates/publish 0.2.0/update user@updates.thermopylae-os.eu:/srv/updates stable x86-64
```

Upload `dist/` with its `SHA256SUMS.gpg` wherever the downloads live. Do steps 1 to 4 once per architecture.

## When something goes wrong

| What happened | What to do |
|---|---|
| A stick is lost or broken | Open the other one, copy it to a new stick, check with `diff -r`. The keys never left your hands. |
| The passphrase is forgotten | The paper has it. Without it, both sticks are lost: see the last row. |
| The primary keys are lost or destroyed | Sign with the backup: `release/sign /build /keys backup` and `SIGNING_KEY=backup packaging/package.sh`. Routers in the field accept it. Make new keys, which become the backup in the next releases (see below). |
| A key may have been copied by someone else | Sign the next release with the other key of the same kind, and replace the stolen one (see below). For OpenPGP, publish its revocation certificate, `gnupg/openpgp-revocs.d/`. A stolen **Secure Boot** key stays trusted by routers that enrolled it, until a signed update of `db` removes it. That isn't built yet (issue #25). |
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
