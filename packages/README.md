# Optional packages

A package is one read-only image with its own signature. The router shows it to that program's own service and to nothing else, so a package can neither replace nor hide a file of the system. systemd checks the signature every time the program starts, also at boot. Nothing on the router runs a vendor's install script.

| File | What it does |
|---|---|
| `NAME/recipe` | Which version, from where, its checksums, and which files we take |
| `build` | Downloads and checks them. Needs the internet, and no key |
| `sign` | Makes the signed images and the signed list. Needs the key, and no internet |
| `unsafe` | Versions that routers should warn about and refuse to install |

## Change a version

1. Put the new version and checksums into `NAME/recipe`. For Tailscale, compare the programs with those in the signed RPM: import `https://pkgs.tailscale.com/stable/fedora/repo.gpg`, check the RPM with `rpmkeys -K`, unpack both, and compare `sha256sum`.
2. `packages/build OUT` prints every file and its checksum. Two people can run it and compare `OUT/CONTENT`.
3. Copy `OUT` to the offline machine: `packages/sign OUT SIGNED packages.key packages.crt`.
4. `server/updates/publish-packages SIGNED user@host:/srv/updates`.

The key signs packages only. Its certificate, and that of a second key kept elsewhere, are in the system image as `/usr/lib/verity.d/packages*.crt`. If one key is lost or stolen, the other signs the next packages.

## Add a package

Besides the recipe and the licence, it needs an entry in `internal/packages/packages.go`, its own service in `image/mkosi.extra/usr/lib/systemd/system/`, and whatever the configuration and the firewall need to know about it.
