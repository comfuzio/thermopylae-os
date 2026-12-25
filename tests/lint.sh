#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
grep -rlI '^#!/bin/bash' . --exclude-dir=.git | xargs shellcheck --severity=warning --exclude=SC1090,SC1091
python3 -m compileall -q packaging tests
# CI runs the VM tests in parts: each test in exactly one.
python3 tests/vm/parts.py
for a in image/mkosi.extra/usr/lib/systemd/system installer/mkosi.extra/usr/lib/systemd/system; do
  # Missing programs are expected here; broken syntax is not.
  if systemd-analyze verify --man=no "$a"/*.service 2>&1 | grep -iE 'unknown|invalid|failed to parse'; then exit 1; fi
done
[ -z "$(gofmt -l cmd internal)" ] || { echo "run gofmt" >&2; exit 1; }
go vet ./...
# The firewall example in the design must be the one we test.
diff <(awk '/^```nft/{f=1;next} /^```/{f=0} f' docs/phase-2-architecture.md) tests/net/example.nft
echo LINT PASSED
