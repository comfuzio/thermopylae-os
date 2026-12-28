#!/bin/bash
# Run a project script inside the build container, from any host that has Docker:
#   build/in-container.sh bash tests/lint.sh
# Sources are copied in, not mounted: network drives cannot be mounted by Docker
# Desktop, and Windows mounts would leak wrong file modes into the image.
set -euo pipefail
export MSYS_NO_PATHCONV=1
cd "$(dirname "$0")/.."
name=thermopylae-build image=thermopylae-builder:f45
docker image inspect "$image" >/dev/null 2>&1 || docker build -t "$image" -f build/Containerfile build
if ! docker inspect "$name" >/dev/null 2>&1; then
  docker run -d --name "$name" --privileged --label project=thermopylae-os \
    -v thermopylae-work:/work "$image" sleep infinity >/dev/null
fi
[ "$(docker inspect -f '{{.State.Running}}' "$name")" = true ] || docker start "$name" >/dev/null
# A container never sees loop devices that appear after it started.
docker exec "$name" bash -c 'for i in {0..63}; do [ -e /dev/loop$i ] || mknod -m 660 /dev/loop$i b 7 $i; done'
docker exec "$name" bash -c 'rm -rf /work/src && mkdir -p /work/src'
tar --exclude=./.git --exclude=./out --exclude=./image/staged --exclude=./installer/staged --exclude=./web/node_modules --exclude=./web/dist --exclude=./.claude -cf - . | docker exec -i "$name" tar -C /work/src --no-same-owner --no-same-permissions -xf -
# Normalise modes: directories and scripts 755, everything else 644.
docker exec "$name" bash -c 'cd /work/src && find . -type d -exec chmod 755 {} + && find . -type f -exec chmod 644 {} + &&
  { grep -rlIZ "^#!" . | xargs -0r chmod 755; }'
[ $# -gt 0 ] || exit 0
exec docker exec -w /work/src "$name" "$@"
