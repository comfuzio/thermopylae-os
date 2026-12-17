#!/bin/bash
# Build the kernel RPM: upstream stable source + Fedora's config + our fragments.
# Usage: kernel/build.sh [output-dir]      Runs natively for the machine's architecture.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd); . "$here/version.env"
arch=$(uname -m); out=$(realpath -m "${1:-/work/rpms}"); work=/work/kernel
mkdir -p "$out" "$work"; cd "$work"

case $KERNEL_VERSION in [0-6].*|7.[0-2]|7.[0-2].*) echo "kernel $KERNEL_VERSION is below 7.3" >&2; exit 1;; esac
[ -n "$KERNEL_SHA256" ] || { echo "KERNEL_SHA256 is empty in version.env" >&2; exit 1; }
tarball=linux-$KERNEL_VERSION.tar.xz
echo "$KERNEL_SHA256  $tarball" | sha256sum -c --quiet 2>/dev/null ||
  curl -fL --retry 3 -o "$tarball" "https://cdn.kernel.org/pub/linux/kernel/v${KERNEL_VERSION%%.*}.x/$tarball"
echo "$KERNEL_SHA256  $tarball" | sha256sum -c --quiet
rm -rf fedora; mkdir fedora
# KEEP_TREE=1 reuses compiled objects while working on the config. Never use it for releases.
if [ "${KEEP_TREE:-0}" = 0 ] || [ ! -e src/Makefile ]; then
  rm -rf src; mkdir src
  tar -C src --strip-components=1 -xf "$tarball"
fi

# Fedora's config, from its own signed kernel package.
dnf -q -y download --destdir fedora --arch "$arch" kernel-core
rpm -K fedora/kernel-core-*.rpm
(cd fedora && rpm2cpio kernel-core-*.rpm | cpio -idm --quiet './lib/modules/*/config')
cp fedora/lib/modules/*/config src/.config

cd src
scripts/kconfig/merge_config.sh -m .config "$here/common.config" "$here/$arch.config" >/dev/null
# Fedora's build signs with keys we do not have; use a key generated for this build.
scripts/config --set-str SYSTEM_TRUSTED_KEYS "" --set-str MODULE_SIG_KEY certs/signing_key.pem
make olddefconfig >/dev/null

# Every requested option must have survived. Asked for =m but got =y is fine.
bad=0
while IFS= read -r line; do
  case $line in
    CONFIG_*=m) k=${line%%=*}; grep -qE "^$k=[ym]$" .config || { echo "LOST: $line"; bad=1; };;
    CONFIG_*)   grep -qxF "$line" .config || { echo "LOST: $line"; bad=1; };;
    "# CONFIG_"*" is not set") k=${line#\# }; k=${k%% *}; ! grep -q "^$k=" .config || { echo "STILL ON: $k"; bad=1; };;
  esac
done < <(cat "$here/common.config" "$here/$arch.config")
[ $bad = 0 ] || exit 1
[ "${CONFIG_ONLY:-0}" = 0 ] || exit 0

case $arch in
  x86_64)  flags=-march=x86-64-v3;;
  # None: the kernel builds for ARMv8.0 itself, such as the Cortex-A72, and
  # allows newer instructions only in files it uses after checking for them.
  # A -march here comes last, and would override those files' own.
  aarch64) flags=;;
esac
rm -rf "$work/rpmbuild/RPMS"
make -j"$(nproc)" KCFLAGS="$flags" INSTALL_MOD_STRIP=1 KBUILD_BUILD_USER=thermopylae KBUILD_BUILD_HOST=build \
  RPMOPTS="--define '_topdir $work/rpmbuild' --without debuginfo --without devel" binrpm-pkg
rm -f "$out"/kernel-*.rpm
find "$work/rpmbuild/RPMS" -name "kernel-$(tr - _ <<<"$KERNEL_VERSION")*.rpm" ! -name '*headers*' ! -name '*debug*' -exec cp -v {} "$out/" \;
