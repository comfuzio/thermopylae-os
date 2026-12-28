#!/bin/bash
# Build one image. Runs inside the build container.
#   PROFILE=dev VERSION=0.1.1 build/image.sh
# Output: $OUT/<version>/  (raw disk, UKI, update payload, signed SHA256SUMS)
# The image is built unsigned, then signed by release/sign with KEYS_DIR, the
# development keys unless told otherwise. SIGN=no stops before that: this is
# what CI builds for a release, which the owner signs offline. PUBLIC_KEYS is
# where the image's keyring and the certificates for packages come from, KEYS_DIR
# by default.
set -euo pipefail
cd "$(dirname "$0")/.."
version=${VERSION:-$(cat VERSION)}; keys=${KEYS_DIR:-/work/keys}; rpms=${RPMS_DIR:-/work/rpms}
public=${PUBLIC_KEYS:-$keys}; sign=${SIGN:-yes}
out=${OUT:-/work/out}/$version${PROFILE:+-$PROFILE}
[[ $version =~ ^[0-9]+(\.[0-9]+)*$ ]] || { echo "bad version: $version" >&2; exit 1; }
[ -n "${CI_RELEASE:-}" ] || [ "$sign" = no ] || bash build/genkeys.sh
for f in import-pubring.pgp generation.json; do [ -s "$public/$f" ] || { echo "missing $public/$f" >&2; exit 1; }; done
# The keyring and the generation of keys it is the anchor of (internal/keys) must agree.
[ "$(gpg --show-keys --with-colons "$public/import-pubring.pgp" 2>/dev/null | awk -F: '$1 == "pub" {p=1} $1 == "fpr" && p {print $10; p=0}' | sort)" = \
  "$(jq -r '.updates[].fingerprint' "$public/generation.json" | sort)" ] || { echo "$public/import-pubring.pgp holds other keys than $public/generation.json" >&2; exit 1; }
chain=$public/chain.json; [ -s "$chain" ] || chain=/dev/null
# The image gets these files with the rights that they have here, and a copy of
# the source may have lost them: without x, not even the login on the console starts.
chmod -R u=rwX,go=rX image
{ grep -rlIZ '^#!' image || true; } | xargs -0r chmod 755
# Exactly the source this is built from, for release/sources.
source=$(mktemp)
tar --sort=name --owner=0 --group=0 --numeric-owner --transform "s|^\.|thermopylae-os-$version|" --exclude=./.git --exclude=./image/staged \
  --exclude=./web/node_modules --exclude=./web/dist --exclude=./out --exclude=./rpms --exclude=./dist --exclude=./unsigned --exclude=./sources -czf "$source" .
# mkosi only sees the image directory, so copy in what comes from elsewhere.
rm -rf image/staged; mkdir -p image/staged/{migrations,verity.d,keys} /work/cache /work/mkosi-cache "$rpms"
cp "$public/import-pubring.pgp" image/staged/; cp db/migrations/*.sql image/staged/migrations/
bash build/package-certs "$public/generation.json" "$chain" image/staged/verity.d
cp "$public/generation.json" image/staged/keys/; jq -s '.[0] // {statements: []}' "$chain" > image/staged/keys/chain.json
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$version" -o image/staged/thermo ./cmd/thermo
(cd web && npm ci --ignore-scripts --no-audit --no-fund --cache /work/npm-cache && npm run build)
cp -r web/dist image/staged/web
# What is new, as routers show it before they install this version, and after.
notes=release/notes/$version.txt
[ -s "$notes" ] || [ "$sign" != no ] || [ -n "${PROFILE:-}" ] || { echo "write $notes first: what is new in $version" >&2; exit 1; }
bash build/changelog "$version" > image/staged/changelog.txt
# The last day this version is supported, as routers say it (see release/README.md).
support=${SUPPORT_END:-$(cat release/support-end)}
[ "$(date -u -d "$support" +%F 2>/dev/null)" = "$support" ] || { echo "release/support-end must be a date like 2027-07-31, not: $support" >&2; exit 1; }
[ -n "${PROFILE:-}" ] || [[ $support > $(date -u +%F) ]] || { echo "release/support-end is in the past" >&2; exit 1; }
compgen -G "$rpms/kernel-*.rpm" >/dev/null || echo "WARNING: no kernel RPM in $rpms, using Fedora's kernel" >&2
rm -rf "$out"; mkdir -p "$out"

mkosi -C image ${PROFILE:+--profile "$PROFILE"} --image-version "$version" --output-directory "$out" \
  --package-cache-dir /work/cache --workspace-directory /work --package-directory "$rpms" --package kernel \
  --secure-boot=no --environment SUPPORT_END="$support" \
  ${BREAK:+--environment BREAK="$BREAK"} --incremental=yes --cache-directory /work/mkosi-cache --force "$@" build

# Nothing below 7.3 may ship (decision D3).
kver=$(objcopy -O binary --only-section=.uname "$out/thermopylae-os_$version.efi" /dev/stdout | tr -d '\0')
printf '7.3\n%s\n' "${kver%%-*}" | sort -VC || { echo "kernel $kver is below 7.3" >&2; exit 1; }

cp image/staged/changelog.txt "$out/thermopylae-os_$version.txt"

# The source packages it is made of. The initrd is an image of its own, whose
# list of packages is only left in mkosi's cache.
mkdir "$out/sources"; mv "$out/kernel.config" "$out/sources/"
{ cat "$out/sources.image"; rpm --root "$(echo /work/mkosi-cache/fedora~45~*~default-initrd.cache)" -qa --qf '%{SOURCERPM}\n' | grep '\.src\.rpm$'; } | sort -u > "$out/sources/image.txt"
mv "$source" "$out/sources/thermopylae-os_${version}_source.tar.gz"; chmod 644 "$out"/sources/*

# The chain of keys, shipped with the update (see internal/keys).
cp image/staged/keys/chain.json "$out/thermopylae-keys.json"

# What gets signed, and what the owner checks before signing it.
(cd "$out" && sha256sum -- thermopylae-os_"$version".raw thermopylae-os_"$version".efi thermopylae-os_"$version".txt thermopylae-keys.json ./*.root.raw ./*.verity.raw sources/* > BUNDLE.SHA256SUMS)
# A machine that enrolled a development image's keys must be able to move to a
# release later. The other way round never: a release trusts no development key.
releases=${RELEASE_KEYS:-release/keys}
if [ "$sign" != no ] && [ -s "$releases/secureboot.crt" ] && (. release/lib.sh; test_keys "$keys"); then
	ALSO_TRUST=$(cd "$releases" && pwd); export ALSO_TRUST
fi
# Signed right here, the list was made by this same run: there is no CI log to
# compare it with, so its hash is given, not asked for.
[ "$sign" = no ] || BUNDLE_SHA256=$(sha256sum "$out/BUNDLE.SHA256SUMS" | cut -d' ' -f1) bash release/sign "$out" "$keys" "${SIGNING_KEY:-primary}"
echo "kernel $kver"; du -h "$out"/*
