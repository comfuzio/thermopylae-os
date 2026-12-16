#!/bin/bash
# Loads the schema into a throwaway PostgreSQL using the shipped profile, then runs constraints.sql.
set -euo pipefail
cd "$(dirname "$0")/../.."
tmp=$(mktemp -d); chown postgres "$tmp"
as_pg() { setpriv --reuid postgres --regid postgres --clear-groups env HOME="$tmp" "$@"; }
trap 'as_pg pg_ctl -D "$tmp/data" -m immediate stop >/dev/null 2>&1 || true; rm -rf "$tmp"' EXIT
as_pg initdb -D "$tmp/data" --auth=peer --encoding=UTF8 --locale=C.UTF-8 >/dev/null
install -o postgres -m 0600 image/mkosi.extra/usr/share/thermopylae/postgresql/thermopylae.conf "$tmp/thermopylae.conf"
echo "include '$tmp/thermopylae.conf'" >> "$tmp/data/postgresql.conf"
as_pg pg_ctl -D "$tmp/data" -w -l "$tmp/log" -o "-k $tmp" start >/dev/null || { cat "$tmp/log"; exit 1; }
for f in db/migrations/*.sql; do as_pg psql -h "$tmp" -qX1 -v ON_ERROR_STOP=1 -d postgres < "$f"; done
as_pg psql -h "$tmp" -qXAt -d postgres < tests/db/constraints.sql
