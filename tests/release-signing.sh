#!/bin/bash
# Signing with keys that are in a YubiKey: the scripts ask for each signature, and
# release/yubikey answers. Here test keys in files play the YubiKey. In the build
# container, in a few seconds. The real thing is tried by hand: see release/README.md.
set -euo pipefail
cd "$(dirname "$0")/.."; src=$PWD
t=$(mktemp -d); trap 'rm -rf "$t"' EXIT; cd "$t"
quiet() { "$@" > log 2>&1 || { cat log; exit 1; }; }
refused() { # MESSAGE COMMAND...
	! "${@:2}" > log 2>&1 || { echo "not refused: ${*:2}"; exit 1; }
	grep -q "$1" log || { cat log; echo "refused, but not with: $1"; exit 1; }
}
quiet bash "$src/release/create-keys" --test keys
quiet bash "$src/release/create-keys" --test stranger
mkdir public; cp -r keys/{*.crt,import-pubring.pgp,generation.json,FINGERPRINTS,auto} public/
export PUBLIC_KEYS=$t/public TEST_SOFT_KEYS=$t/keys
ask() { bash "$src/release/yubikey" run - bash -ec '. "$0/release/lib.sh"; '"$1" "$src"; }

echo "== a boot file, a list, and an optional package"
case $(uname -m) in x86_64) arch=amd64 efi=x64 ;; *) arch=arm64 efi=aa64 ;; esac
cp /usr/lib/systemd/boot/efi/systemd-boot$efi.efi boot.efi; echo list > list
p=demo_1.0_$arch; mkdir -p in/$p/usr/lib/extension-release.d
echo ID=_any > in/$p/usr/lib/extension-release.d/extension-release.$p; head -c 3000000 /dev/urandom > in/$p/usr/data
(cd in; find . -mindepth 2 -type f | LC_ALL=C sort | xargs sha256sum > CONTENT)
quiet ask 'sign_efi public primary boot.efi; sign_file public primary list; bash "$0/packages/sign" in out yubikey public/packages.crt'
sbverify --cert public/secureboot.crt boot.efi > /dev/null
! sbverify --cert stranger/secureboot.crt boot.efi > /dev/null 2>&1
gpgv --quiet --keyring "$t/public/import-pubring.pgp" list.gpg list 2>/dev/null
openssl dgst -sha256 -verify <(openssl x509 -in public/packages.crt -pubkey -noout) -signature out/index.json.sig out/index.json > /dev/null

echo "== the package is the same as with a key in a file"
quiet bash "$src/packages/sign" in file keys/packages.key keys/packages.crt
[ "$(stat -c %s out/$p.raw)" = "$(stat -c %s file/$p.raw)" ]
sig() { # the signature partition holds the hash, the certificate's fingerprint and the signature
	local start size; read -r start size < <(sfdisk -J "$1" | jq -r '.partitiontable.partitions[-1] | "\(.start) \(.size)"')
	dd if="$1" skip="$start" count="$size" status=none | tr -d '\0'
}
[ "$(sig out/$p.raw | jq -r .certificateFingerprint)" = "$(sig file/$p.raw | jq -r .certificateFingerprint)" ]
for f in out file; do
	sig $f/$p.raw | jq -j .rootHash > $f.hash; sig $f/$p.raw | jq -r .signature | base64 -d > $f.p7s
	openssl cms -verify -binary -inform DER -in $f.p7s -content $f.hash -certfile public/packages.crt -CAfile public/packages.crt -purpose any -out /dev/null 2>/dev/null || { echo "$f: the signature of the package is wrong"; exit 1; }
done

echo "== what must fail, fails"
refused "primary keys only" ask 'sign_file public backup list'
refused "SIGNER is not set" bash -ec '. "$0/release/lib.sh"; sign_file public primary list' "$src"
for what in 'sign_efi public primary boot.efi' 'sign_file public primary list' 'bash "$0/packages/sign" in out2 yubikey public/packages.crt'; do
	TEST_SOFT_KEYS=$t/stranger refused "did not sign" ask "$what"
done
echo "RELEASE SIGNING PASSED"
