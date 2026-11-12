#!/bin/sh
# Builds every service image with the tag the demo overlay expects.
#   sh scripts/deploy/build-images.sh push            # push to GHCR (docker login ghcr.io first)
#   sh scripts/deploy/build-images.sh save images.tar # one archive to import on each node:
#                                                     #   sudo k3s ctr images import images.tar
set -eu

mode="${1:?usage: build-images.sh push|save <archive>}"
registry="${REGISTRY:-ghcr.io/wwzfwz}"
tag="${TAG:-milestone-2}"
root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
services="aggregator client-api auth-service bmkg-mock pvmbg-mock dashboard-updater notifier pemda-portal feed-connector fire-processor sensor-adapter analytics-dashboard"

images=""
for service in $services; do
  image="$registry/akuanaktehat-$service:$tag"
  docker build -t "$image" "$root/services/$service"
  images="$images $image"
done

case "$mode" in
  push)
    for image in $images; do docker push "$image"; done
    ;;
  save)
    archive="${2:?save needs an archive path}"
    # shellcheck disable=SC2086 # images is a list of separate names.
    docker save -o "$archive" $images
    echo "wrote $archive"
    ;;
  *)
    echo "unknown mode $mode" >&2
    exit 1
    ;;
esac
