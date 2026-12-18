#!/bin/bash
# Create development signing keys in $KEYS_DIR if there are none yet.
# Release keys are made offline and must never be created by this script.
set -euo pipefail
d=${KEYS_DIR:-/work/keys}; umask 077; mkdir -p "$d/gnupg"
if [ ! -e "$d/secureboot.key" ]; then
  openssl req -new -x509 -newkey rsa:3072 -nodes -sha256 -days 3650 \
    -subj "/CN=thermopylae-os DEVELOPMENT secure boot/" -keyout "$d/secureboot.key" -out "$d/secureboot.crt"
fi
# Signs optional packages, see packages/.
if [ ! -e "$d/packages.key" ]; then
  openssl req -new -x509 -newkey rsa:3072 -nodes -sha256 -days 3650 \
    -subj "/CN=thermopylae-os DEVELOPMENT packages/" -keyout "$d/packages.key" -out "$d/packages.crt"
fi
export GNUPGHOME=$d/gnupg
if [ ! -e "$d/import-pubring.pgp" ]; then
  gpg --batch --quiet --passphrase '' --quick-generate-key "thermopylae-os DEVELOPMENT updates" rsa3072 sign 10y
  gpg --batch --export > "$d/import-pubring.pgp"
fi
