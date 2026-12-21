#!/bin/bash
# Create development signing keys in $KEYS_DIR, or add what an older set lacks.
# Release keys are made offline with release/create-keys and never by this script.
set -euo pipefail
exec bash "$(dirname "$0")/../release/create-keys" --test "${KEYS_DIR:-/work/keys}"
