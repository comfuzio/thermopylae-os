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

# sb_files DIR WHICH: the Secure Boot key and certificate of primary or backup.
sb_files() {
	case $2 in
	primary) echo "$1/secureboot.key $1/secureboot.crt" ;;
	backup) echo "$1/secureboot-backup.key $1/secureboot-backup.crt" ;;
	*) echo "unknown key $2: primary or backup" >&2; return 1 ;;
	esac
}

# sign_efi DIR WHICH FILE: sign a boot file in place.
sign_efi() {
	local key crt
	read -r key crt < <(sb_files "$1" "$2")
	sbsign --key "$key" --cert "$crt" --output "$3.signed" "$3" 2>/dev/null
	mv "$3.signed" "$3"
}

# sign_file DIR WHICH FILE: a detached OpenPGP signature, FILE.gpg.
sign_file() {
	GNUPGHOME=$1/gnupg gpg --batch --yes --quiet --local-user "$(cat "$1/gnupg/$2.fpr")" --detach-sign -o "$3.gpg" "$3"
}

# unsigned FILE: true if a boot file carries no signature. Nothing is ever signed twice.
unsigned() {
	! sbverify --list "$1" 2>/dev/null | grep -q "signature 1"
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
