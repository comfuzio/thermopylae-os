#!/bin/bash
# Build one image. Runs inside the build container.
#   PROFILE=dev VERSION=0.1.1 build/image.sh
# Output: $OUT/<version>/  (raw disk, UKI, update payload, signed SHA256SUMS)
set -euo pipefail
cd "$(dirname "$0")/.."
version=${VERSION:-$(cat VERSION)}; keys=${KEYS_DIR:-/work/keys}; rpms=${RPMS_DIR:-/work/rpms}
out=${OUT:-/work/out}/$version${PROFILE:+-$PROFILE}
[[ $version =~ ^[0-9]+(\.[0-9]+)*$ ]] || { echo "bad version: $version" >&2; exit 1; }
[ -n "${CI_RELEASE:-}" ] || bash build/genkeys.sh
for f in secureboot.key secureboot.crt import-pubring.pgp packages.crt; do [ -s "$keys/$f" ] || { echo "missing $keys/$f" >&2; exit 1; }; done
# mkosi only sees the image directory, so copy in what comes from elsewhere.
rm -rf image/staged; mkdir -p image/staged/{migrations,verity.d} /work/cache /work/mkosi-cache "$rpms"
cp "$keys/import-pubring.pgp" image/staged/; cp "$keys"/packages*.crt image/staged/verity.d/; cp db/migrations/*.sql image/staged/migrations/
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$version" -o image/staged/thermo ./cmd/thermo
(cd web && npm ci --ignore-scripts --no-audit --no-fund --cache /work/npm-cache && npm run build)
cp -r web/dist image/staged/web
compgen -G "$rpms/kernel-*.rpm" >/dev/null || echo "WARNING: no kernel RPM in $rpms, using Fedora's kernel" >&2
rm -rf "$out"; mkdir -p "$out"

mkosi -C image ${PROFILE:+--profile "$PROFILE"} --image-version "$version" --output-directory "$out" \
  --package-cache-dir /work/cache --workspace-directory /work --package-directory "$rpms" --package kernel \
  --secure-boot-key "$keys/secureboot.key" --secure-boot-certificate "$keys/secureboot.crt" \
  ${BREAK:+--environment BREAK="$BREAK"} --incremental=yes --cache-directory /work/mkosi-cache --force "$@" build

# Nothing below 7.3 may ship (decision D3).
kver=$(objcopy -O binary --only-section=.uname "$out/thermopylae-os_$version.efi" /dev/stdout | tr -d '\0')
printf '7.3\n%s\n' "${kver%%-*}" | sort -VC || { echo "kernel $kver is below 7.3" >&2; exit 1; }

# Update payload, named as sysupdate.d expects.
mkdir -p "$out/update"; cp "$out/thermopylae-os_$version.efi" "$out/update/"
for kind in root verity; do
  f=$(ls "$out"/*."$kind".raw); uuid=$(basename "$f" ".$kind.raw"); uuid=${uuid##*.}
  zstd -q -T0 -10 -f "$f" -o "$out/update/thermopylae-os_${version}_$uuid.$kind.zst"; rm "$f"
done
(cd "$out/update" && sha256sum -- * > SHA256SUMS &&
  GNUPGHOME=$keys/gnupg gpg --batch --yes --detach-sign -o SHA256SUMS.gpg SHA256SUMS)
echo "kernel $kver"; du -h "$out"/* "$out"/update/*
