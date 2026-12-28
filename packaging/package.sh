#!/bin/bash
# Turn a finished image into the files people download. Runs in the build container
# after build/image.sh, or after release/sign.   Usage: packaging/package.sh [qcow2] [vma] [iso]
#   packaging/package.sh installer   only build the installer, unsigned, into an
#                                    unsigned build (CI, for release/sign)
set -euo pipefail
cd "$(dirname "$0")/.."
. release/lib.sh
version=${VERSION:-$(cat VERSION)}; out=${OUT:-/work/out}/$version${PROFILE:+-$PROFILE}; keys=${KEYS_DIR:-/work/keys}
which=${SIGNING_KEY:-primary}; installer=$out/installer/thermopylae-installer.efi
raw=$out/thermopylae-os_$version.raw; dist=$out/dist; tmp=$out/tmp
arch=$(efi_arch "$out/thermopylae-os_$version.efi") # not this computer's: one PC signs both
case $arch in amd64) efi=BOOTX64.EFI;; arm64) efi=BOOTAA64.EFI;; esac
name=thermopylae-os_${version}_$arch
[ $# -gt 0 ] || set -- qcow2 vma iso
mkdir -p "$dist" "$tmp"; trap 'rm -rf "$tmp"' EXIT

# The installer's boot file, unsigned. Its command line has a placeholder for the
# checksum of the signed disk, which sign_installer fills in.
build_installer() {
  # As in build/image.sh: the source may have lost its rights, and the installer must start.
  chmod -R u=rwX,go=rX installer; { grep -rlIZ '^#!' installer || true; } | xargs -0r chmod 755
  mkosi -C installer --image-version "$version" --output-directory "$tmp" --workspace-directory /work \
    --package-cache-dir /work/cache --cache-directory /work/mkosi-cache --incremental=yes \
    --package-directory "${RPMS_DIR:-/work/rpms}" --package kernel --secure-boot=no --force build
  mkdir -p "$(dirname "$installer")"; mv "$tmp/thermopylae-installer.efi" "$installer"
  mkdir -p "$out/sources"; mv "$tmp/sources.installer" "$out/sources/installer.txt" # for release/sources
}

for kind in "$@"; do case $kind in
installer)
  build_installer
  (cd "$out" && sha256sum -- installer/thermopylae-installer.efi sources/installer.txt >> BUNDLE.SHA256SUMS);;
qcow2)
  qemu-img convert -c -O qcow2 "$raw" "$dist/$name.qcow2"
  qemu-img resize -q "$dist/$name.qcow2" 16G;;
vma)
  [ $arch = amd64 ] || { echo "skipping vma: Proxmox VE runs on amd64"; continue; }
  cp --sparse=always "$raw" "$tmp/disk.raw"; truncate -s 16G "$tmp/disk.raw"
  qemu-img convert -O raw /usr/share/edk2/ovmf/OVMF_VARS_4M.qcow2 "$tmp/efi.raw"
  [ "$(stat -c %s "$tmp/efi.raw")" = 540672 ] || { echo "unexpected EFI variable store size" >&2; exit 1; }
  python3 packaging/vma.py "$tmp/x.vma" --config packaging/proxmox.conf \
    --disk drive-efidisk0="$tmp/efi.raw" --disk drive-scsi0="$tmp/disk.raw"
  # qmrestore recognises this file name pattern.
  zstd -q -T0 -10 -f "$tmp/x.vma" -o "$dist/vzdump-qemu-$name.vma.zst";;
iso)
  # The checksum goes inside the signed boot file, so a swapped image is refused.
  # After release/sign it is there already; a development build does it here.
  if [ ! -e "$installer" ]; then build_installer; fi
  if unsigned "$installer"; then sign_installer "$keys" "$which" "$installer" "$raw"; fi
  uki=$installer; iso=$tmp/iso; mkdir -p "$iso/payload"
  size=$(( ($(stat -c %s "$uki") / 1048576 + 16) ))
  mkfs.vfat -C -n INSTALLER "$tmp/esp.img" $((size * 1024)) >/dev/null
  mmd -i "$tmp/esp.img" ::/EFI ::/EFI/BOOT; mcopy -i "$tmp/esp.img" "$uki" "::/EFI/BOOT/$efi"
  zstd -q -T0 -10 -f "$raw" -o "$iso/payload/image.raw.zst"
  echo "$version" > "$iso/payload/version"; stat -c %s "$raw" > "$iso/payload/size"
  sha256sum "$raw" | cut -d' ' -f1 > "$iso/payload/sha256" # finds the right ISO on a Ventoy stick; the signed one counts
  # One file that boots from a DVD drive and, written to a stick, from USB. UEFI only.
  # The boot partition is a file inside the ISO: firmware ignores one appended after its end.
  mv "$tmp/esp.img" "$iso/efi.img"
  xorriso -as mkisofs -quiet -V THERMOPYLAE_OS -iso-level 3 -r \
    -e efi.img -no-emul-boot -isohybrid-gpt-basdat -o "$dist/$name.iso" "$iso";;
*) echo "unknown format: $kind" >&2; exit 1;;
esac; echo "built $kind"; done
[ "$*" = installer ] && exit 0
(cd "$dist" && find . -maxdepth 1 -type f ! -name 'SHA256SUMS*' -printf '%P\n' | sort | xargs sha256sum > "SHA256SUMS_$arch")
sign_file "$keys" "$which" "$dist/SHA256SUMS_$arch"
ls -lh "$dist"
