#!/usr/bin/env bash
# Build the benzhi image for one architecture.
#
# Usage: ./build_benzhi_docker.sh [image] [platform]
#   image     image name without a tag, default benzhi-logspine
#   platform  linux/arm64 or linux/amd64, default the host architecture
#
# Each architecture gets its own tag ($IMAGE:arm64 / $IMAGE:amd64). Sharing a
# single tag between two --load builds makes the second overwrite the first,
# and the verification run then pulls the missing one from the registry.
set -euo pipefail

IMAGE="${1:-benzhi-logspine}"
PLATFORM="${2:-}"

if [ -z "$PLATFORM" ]; then
  case "$(uname -m)" in
    x86_64 | amd64) PLATFORM="linux/amd64" ;;
    arm64 | aarch64) PLATFORM="linux/arm64" ;;
    *)
      echo "cannot infer a platform from $(uname -m); pass linux/amd64 or linux/arm64" >&2
      exit 1
      ;;
  esac
fi

case "$PLATFORM" in
  linux/amd64) ARCH="amd64" ;;
  linux/arm64) ARCH="arm64" ;;
  *)
    echo "unsupported platform: $PLATFORM (use linux/amd64 or linux/arm64)" >&2
    exit 1
    ;;
esac

TAG="$IMAGE:$ARCH"
cd "$(dirname "$0")"

echo "== building $TAG for $PLATFORM =="
docker buildx build \
  --platform "$PLATFORM" \
  -f benzhi.Dockerfile \
  -t "$TAG" \
  --load \
  .

echo "== image =="
docker images --format '{{.Repository}}:{{.Tag}}  {{.Size}}' | grep "^${IMAGE}:${ARCH}" || {
  echo "the build reported success but $TAG is not present locally" >&2
  exit 1
}

echo "== verifying inside the container =="
docker run --rm --pull=never --platform "$PLATFORM" "$TAG" \
  bash -c "cd /src && go build ./... && go vet ./... && go test ./... && logspine -once -dir /tmp/logspine-verify && echo CONTAINER_OK"

echo "== done: $TAG =="
