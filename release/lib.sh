# Signing, shared by release/sign, packaging/package.sh and the tests. Source it.
# A key directory holds, for each kind, a primary and a backup key:
#   secureboot.key, secureboot.crt                 Secure Boot, primary
#   secureboot-backup.key, secureboot-backup.crt   Secure Boot, backup
#   packages.key, packages.crt                     optional packages, primary
#   packages-backup.key, packages-backup.crt       optional packages, backup
#   gnupg/, gnupg/primary.fpr, gnupg/backup.fpr    updates (OpenPGP)
#   import-pubring.pgp                              both public OpenPGP keys, for the image
#   auto/PK.auth, auto/KEK.auth, auto/db.auth       enrollment on first boot; db holds both certificates
# Only the last two, with the .crt files, are public.
# If the primary keys are in YubiKeys, the directory has only the public half, as
# release/keys does, and SIGNER names an empty directory: each signature is asked
# for there, and release/yubikey answers from the computer with the YubiKey.

# sb_files DIR WHICH: the Secure Boot key and certificate of primary or backup.
sb_files() {
	case $2 in
	primary) echo "$1/secureboot.key $1/secureboot.crt" ;;
	backup) echo "$1/secureboot-backup.key $1/secureboot-backup.crt" ;;
	*) echo "unknown key $2: primary or backup" >&2; return 1 ;;
	esac
}

# elsewhere DIR WHICH: true if the private keys are in a YubiKey.
elsewhere() {
	[ ! -e "$1/secureboot.key" ] || return 1
	[ -n "${SIGNER:-}" ] || { echo "$1 has no private keys, and SIGNER is not set" >&2; exit 1; }
	[ "$2" = primary ] || { echo "the YubiKeys hold the primary keys only: use the key file, see release/README.md" >&2; exit 1; }
}

# ask_yubikey KEY FILE OUT: have FILE signed with secureboot, packages (both RSA,
# PKCS#1 with SHA-256) or updates (OpenPGP, detached). Whoever calls it checks
# the answer against the public half.
ask_yubikey() {
	rm -rf "$SIGNER/request" "$SIGNER/request.new" "$SIGNER/answer" "$SIGNER/refused"
	mkdir "$SIGNER/request.new"
	cp "$2" "$SIGNER/request.new/data"; echo "$1" > "$SIGNER/request.new/key"
	mv "$SIGNER/request.new" "$SIGNER/request"
	until [ -e "$SIGNER/answer" ]; do
		[ ! -e "$SIGNER/refused" ] || { echo "not signed: $(cat "$SIGNER/refused")" >&2; return 1; }
		sleep 0.2
	done
	mv "$SIGNER/answer" "$3"
}

# ask_rsa KEY CERTIFICATE FILE OUT: the same, and the signature fits the certificate.
ask_rsa() {
	ask_yubikey "$1" "$3" "$4"
	openssl dgst -sha256 -verify <(openssl x509 -in "$2" -pubkey -noout) -signature "$4" "$3" >/dev/null || { echo "the YubiKey's signature does not fit $2" >&2; return 1; }
}

# test_keys DIR: true for throwaway keys of development and tests.
test_keys() {
	openssl x509 -in "$1/secureboot.crt" -noout -subject | grep -qE 'TEST, NOT FOR RELEASES|DEVELOPMENT'
}

# db_auth DIR OUT CERT...: the enrollment file for db, with the certificates
# given, signed by DIR's primary Secure Boot key.
db_auth() {
	local dir=$1 out=$2 t c
	shift 2
	t=$(mktemp -d)
	for c in "$@"; do
		openssl x509 -in "$c" -outform DER -out "$t/der"
		sbsiglist --owner 00000000-0000-0000-0000-000000000000 --type x509 --output "$t/esl" "$t/der"
		cat "$t/esl" >> "$t/all"
	done
	sbvarsign --attr NON_VOLATILE,BOOTSERVICE_ACCESS,RUNTIME_ACCESS,TIME_BASED_AUTHENTICATED_WRITE_ACCESS \
		--key "$dir/secureboot.key" --cert "$dir/secureboot.crt" --output "$out" db "$t/all" >/dev/null
	rm -rf "$t"
}

# sign_efi DIR WHICH FILE: sign a boot file in place.
sign_efi() {
	local key crt t
	read -r key crt < <(sb_files "$1" "$2")
	if elsewhere "$1" "$2"; then
		# In two steps: what has to be signed, and the file with that signature in it.
		t=$(mktemp -d)
		certutil -N -d "$t" --empty-password
		certutil -A -d "$t" -n sb -t ,, -i "$crt"
		pesign -n "$t" -c sb -i "$3" -E "$t/attributes" --force
		ask_rsa secureboot "$crt" "$t/attributes" "$t/signature"
		pesign -n "$t" -c sb -i "$3" -o "$3.signed" -I "$t/attributes" -R "$t/signature" --force
		rm -rf "$t"
		sbverify --cert "$crt" "$3.signed" >/dev/null || { echo "$3 was not signed correctly" >&2; return 1; }
		mv "$3.signed" "$3"
		return
	fi
	sbsign --key "$key" --cert "$crt" --output "$3.signed" "$3" 2>/dev/null
	mv "$3.signed" "$3"
}

# sign_file DIR WHICH FILE: a detached OpenPGP signature, FILE.gpg.
sign_file() {
	if elsewhere "$1" "$2"; then
		ask_yubikey updates "$3" "$3.gpg"
		gpgv --quiet --keyring "$(realpath "$1/import-pubring.pgp")" "$3.gpg" "$3" 2>/dev/null || { echo "the signature of $3 is not from a key in $1" >&2; return 1; }
		return
	fi
	GNUPGHOME=$1/gnupg gpg --batch --yes --quiet --local-user "$(cat "$1/gnupg/$2.fpr")" --detach-sign -o "$3.gpg" "$3"
}

# unsigned FILE: true if a boot file carries no signature. Nothing is ever signed twice.
unsigned() {
	! sbverify --list "$1" 2>/dev/null | grep -q "signature 1"
}

# efi_arch FILE: what a boot file is for, amd64 or arm64, as our downloads name
# it. Never ask the computer instead: offline, one PC signs both.
efi_arch() {
	local at machine
	at=$(od -An -tu4 -j60 -N4 "$1" | tr -d ' ')
	machine=$(od -An -tx2 -j$((at + 4)) -N2 "$1" | tr -d ' ')
	case $machine in
	8664) echo amd64 ;;
	aa64) echo arm64 ;;
	*) echo "$1 is not a boot file for amd64 or arm64" >&2; return 1 ;;
	esac
}

# esp_mtools RAW: point mtools at the boot partition of a disk image, as drive e:.
esp_mtools() {
	local start
	start=$(sfdisk -J "$1" | jq '.partitiontable.partitions[] | select(.type == "C12A7328-F81F-11D2-BA4B-00A0C93EC93B") | .start')
	[ -n "$start" ] || { echo "$1 has no boot partition" >&2; return 1; }
	export MTOOLSRC; MTOOLSRC=$(mktemp)
	echo "drive e: file=\"$1\" offset=$((start * 512))" > "$MTOOLSRC"
	export MTOOLS_SKIP_CHECK=1
}

# sign_installer DIR WHICH EFI RAW: put the disk's SHA-256 into the installer's
# command line, where a placeholder of the same length waits, then sign it.
# The installer only writes a disk with exactly that checksum.
sign_installer() {
	local sum
	sum=$(sha256sum "$4" | cut -d' ' -f1)
	python3 - "$3" "$sum" <<'PY'
import sys
path, digest = sys.argv[1], sys.argv[2].encode()
data = open(path, "rb").read()
placeholder = b"thermopylae.image_sha256=" + b"0" * 64
if data.count(placeholder) != 1:
    sys.exit("the installer has no placeholder for the image checksum, or it is filled in already")
open(path, "wb").write(data.replace(placeholder, b"thermopylae.image_sha256=" + digest))
PY
	sign_efi "$1" "$2" "$3"
}

# add_statement KEYS CHAIN STATEMENT WHICH...: sign a statement about keys (see
# internal/keys) with the named OpenPGP keys, and add it to the chain.
add_statement() {
	local keys=$1 chain=$2 statement=$3 sigs=() which t
	shift 3
	t=$(mktemp -d)
	printf '%s' "$statement" > "$t/statement"
	for which in "$@"; do
		[ -s "$keys/gnupg/$which.fpr" ] || { echo "$keys has no $which key" >&2; rm -rf "$t"; return 1; }
		GNUPGHOME=$keys/gnupg gpg --batch --yes --quiet --local-user "$(cat "$keys/gnupg/$which.fpr")" --detach-sign -o "$t/$which.sig" "$t/statement"
		sigs+=("$(base64 -w0 "$t/$which.sig")")
	done
	jq --arg s "$(base64 -w0 "$t/statement")" '.statements += [{statement: $s, signatures: $ARGS.positional}]' "$chain" --args "${sigs[@]}" > "$t/chain"
	cp "$t/chain" "$chain"
	rm -rf "$t"
}
