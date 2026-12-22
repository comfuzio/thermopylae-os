#!/bin/bash
# Formatting, vet and unit tests for the Go code (cmd/, internal/).
set -euo pipefail
cd "$(dirname "$0")/.."
export GOTOOLCHAIN=local
unformatted=$(gofmt -l cmd internal)
[ -z "$unformatted" ] || { echo "gofmt needed: $unformatted" >&2; exit 1; }
go vet ./...
go test -race -count=1 ./...
CGO_ENABLED=0 go build -trimpath -o /dev/null ./cmd/thermo
echo GO TESTS PASSED
