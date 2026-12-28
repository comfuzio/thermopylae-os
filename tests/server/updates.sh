#!/bin/bash
# Runs server/updates/compose.yaml with the real caddy:2 image, as published,
# and as behind a reverse proxy. Needs Docker, and the build container with its
# development keys (build/in-container.sh makes both).
#   bash tests/server/updates.sh
set -euo pipefail
export MSYS_NO_PATHCONV=1
cd "$(dirname "$0")/../.."
p=thermopylae-updates-test vol=thermopylae-updates-test
# Paths as Docker sees them, also from Git Bash on Windows.
host() { if command -v cygpath >/dev/null; then cygpath -m "$1"; else echo "$1"; fi; }
t=$(host "$(mktemp -d)")
compose() { docker compose -p "$p" -f server/updates/compose.yaml "$@"; }
fail() { echo "FAILED: $*" >&2; docker logs "$(compose ps -q caddy 2>/dev/null)" 2>&1 | tail -20 >&2 || true; exit 1; }
trap 'compose down -v >/dev/null 2>&1 || true; docker volume rm -f $vol >/dev/null 2>&1 || true; rm -rf "$t"' EXIT

echo "== a signed release, published with server/updates/publish"
docker volume rm -f $vol >/dev/null 2>&1 || true
docker volume create $vol >/dev/null
# Signed with the build container's development key, published with the
# script under test, and moved into the volume the server reads.
docker cp server/updates/publish thermopylae-build:/tmp/publish-under-test
docker cp server/updates/publish-keys thermopylae-build:/tmp/publish-keys
docker exec thermopylae-build bash -c '
    set -e; r=$(mktemp -d) root=$(mktemp -d); cd "$r"
    echo "{\"statements\": [{\"statement\": \"e30=\", \"signatures\": []}]}" > thermopylae-keys.json
    for arch in x86-64 arm64; do # the boot file has the same name for both
      echo "boot $arch" > thermopylae-os_0.2.0.efi && sha256sum thermopylae-os_0.2.0.efi > SHA256SUMS
      GNUPGHOME=/work/keys/gnupg gpg --batch --yes --detach-sign -o SHA256SUMS.gpg SHA256SUMS 2>/dev/null
      PUBRING=/work/keys/import-pubring.pgp bash /tmp/publish-under-test "$r" "$root" stable $arch >&2
    done
    tar -C "$root" -cf - . ; rm -rf "$r" "$root" /tmp/publish-under-test /tmp/publish-keys' |
  docker run --rm -i -v "$vol:/srv/updates" alpine:3 tar -C /srv/updates -xf -

# Only for this test: the published release in place of /srv/updates.
cat > $t/test.yaml <<EOF
services:
  caddy:
    volumes: !override
      - ./Caddyfile:/etc/caddy/Caddyfile:ro
      - $vol:/srv/updates:ro
      - certificates:/data
      - config:/config
volumes:
  $vol: {external: true}
EOF

check() {  # check URL-BASE: what routers fetch is there, and nothing else
  local base=$1 code
  for _ in $(seq 30); do curl -s -o "$t/body" "$base/" && break; sleep 1; done
  for u in stable/keys.json stable/x86-64/SHA256SUMS stable/x86-64/SHA256SUMS.gpg stable/{x86-64,arm64}/thermopylae-os_0.2.0.efi pool/{x86-64,arm64}/thermopylae-os_0.2.0.efi; do
    code=$(curl -s -o "$t/body" -w '%{http_code}' "$base/$u"); [ "$code" = 200 ] || fail "$u: $code"
  done
  for u in x86-64 arm64; do [ "$(curl -s "$base/stable/$u/thermopylae-os_0.2.0.efi")" = "boot $u" ] || fail "$u has the boot file of the other one"; done
  for u in "" stable/ snapshots/ Caddyfile ../../etc/passwd; do
    code=$(curl -s -o "$t/body" -w '%{http_code}' --path-as-is "$base/$u"); [ "$code" = 404 ] || fail "/$u should be 404, is $code"
  done
  local id; id=$(compose ps -q caddy)
  [ "$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}} {{.HostConfig.CapDrop}}' "$id")" = "true [ALL]" ] || fail "not read-only, or capabilities left"
  docker exec "$id" sh -c 'touch /etc/x' 2>/dev/null && fail "the root file system is writable"
  docker exec "$id" sh -c 'touch /srv/updates/x' 2>/dev/null && fail "the releases are writable"
  docker logs "$id" 2>&1 | grep -q 'SHA256SUMS\|172\.\|127\.0\.0\.1\|"uri"' && fail "visitors are logged"
  echo "ok: $(docker inspect -f 'capabilities added: {{.HostConfig.CapAdd}}' "$id")"
}

echo "== on its own: ports 80 and 443 in the container, with NET_BIND_SERVICE only"
# Plain HTTP on port 80 inside: there is no real name here for a certificate.
cat > $t/direct.yaml <<'EOF'
services:
  caddy:
    ports: !override ["127.0.0.1:18081:80"]
    environment:
      UPDATES_SITE: http://:80
EOF
compose -f $t/test.yaml -f $t/direct.yaml up -d --quiet-pull 2>&1 | tail -1
check http://127.0.0.1:18081
compose down >/dev/null 2>&1

echo "== behind a reverse proxy: compose.proxy.yaml"
UPDATES_PORT=18080 compose -f server/updates/compose.proxy.yaml -f $t/test.yaml up -d --quiet-pull 2>&1 | tail -1
check http://127.0.0.1:18080
echo "UPDATE SERVER TESTS PASSED"
