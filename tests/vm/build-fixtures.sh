#!/bin/bash
# Build the four dev images that test_boot.py and test_update.py need.
set -euo pipefail
cd "$(dirname "$0")/../.."; export PROFILE=dev
for v in 0.1.0: 0.1.1: 0.1.2:health 0.1.3:early; do
  VERSION=${v%:*} BREAK=${v#*:} bash build/image.sh > "/work/build-${v%:*}.log" 2>&1 || { tail -30 "/work/build-${v%:*}.log"; exit 1; }
  echo "built $v"
done
