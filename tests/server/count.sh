#!/bin/bash
# Checks for updates are counted, and nothing about who asked is written down.
# Runs server/host/caddy/Caddyfile in the real caddy:2 image. Needs Docker.
#   bash tests/server/count.sh
set -euo pipefail
export MSYS_NO_PATHCONV=1
cd "$(dirname "$0")/../.."
host() { if command -v cygpath >/dev/null; then cygpath -m "$1"; else echo "$1"; fi; }
d=$(mktemp -d) t=$(host "$d") c=thermopylae-count-test
trap 'docker rm -f $c >/dev/null 2>&1 || true; rm -rf "$d"' EXIT
fail() { echo "FAILED: $*" >&2; docker logs $c 2>&1 | tail -20 >&2; exit 1; }
mkdir -p "$d/caddy" "$d/srv/updates/stable/"{x86-64,arm64} "$d/srv/updates/pool"
# Plain HTTP on one port: there are no real names here for certificates.
sed 's/^updates\.thermopylae-os\.eu {/:8080 {/; s/^\([a-z.]*thermopylae-os\.eu\) {/http:\/\/\1 {/' server/host/caddy/Caddyfile > "$d/caddy/Caddyfile"
sed 's/^\([a-z.]*thermopylae-os\.eu\) {/http:\/\/\1 {/' server/host/caddy/site.caddy > "$d/caddy/site.caddy"
for a in x86-64 arm64; do echo "$a" > "$d/srv/updates/stable/$a/SHA256SUMS"; echo x > "$d/srv/updates/stable/$a/SHA256SUMS.gpg"; done
docker run -d --name $c --read-only --tmpfs /data --tmpfs /config --cap-drop ALL --cap-add NET_BIND_SERVICE -p 127.0.0.1:18085:8080 -v "$t/caddy:/etc/caddy:ro" -v "$t/srv:/srv:ro" caddy:2 >/dev/null
u=http://127.0.0.1:18085/stable
for _ in $(seq 30); do curl -s -o "$t/body" "$u/x86-64/SHA256SUMS" && break; sleep 0.5; done
ask() { curl -s -o "$t/body" -w '%{http_code}\n' -A "$2" -H 'X-Forwarded-For: 192.0.2.99' -H 'Cookie: secret=1' "$u/$1?private=1"; }
for _ in 1 2 3; do ask x86-64/SHA256SUMS Go-http-client/2.0; done; ask arm64/SHA256SUMS Go-http-client/1.1
# None of these is a check.
ask x86-64/SHA256SUMS.gpg Go-http-client/2.0; ask x86-64/SHA256SUMS systemd-pull/262; ask x86-64/SHA256SUMS Mozilla/5.0; ask nothing Go-http-client/2.0
sleep 1
docker exec $c cat /data/counts/updates.log > "$d/log"; cat "$d/log"
day=$(date -u +%F)
[ "$(sort "$d/log" | uniq -c | tr -s ' ')" = " 1 {\"ts\":\"$day\",\"for\":\"arm64\"}
 3 {\"ts\":\"$day\",\"for\":\"x86-64\"}" ] || fail "not four lines with only the day and the processor"
[ -z "$(docker logs $c 2>&1 | grep -E '192\.0\.2|172\.|SHA256SUMS')" ] || fail "visitors are logged"
echo "== the table"
# The script itself, with the test's container in place of the server's.
sed "s/docker compose exec -T caddy/docker exec -i $c/" server/host/count-updates | sh | tee "$d/table"
grep -q "^$day  *3  *1$" "$d/table" || fail "wrong numbers"
echo "COUNT TEST PASSED"
