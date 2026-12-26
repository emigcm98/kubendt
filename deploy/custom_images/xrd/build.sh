#!/bin/sh
# Builds the XRd node image under the tag the driver names: the XRd version
# the Dockerfile takes and the revision it carries, localhost/xrd-router:24.4.2-3.
#
#   ./build.sh                       # on Cisco's image loaded as localhost/xrd-control-plane:<version>
#   BASE=some/name:tag ./build.sh    # on Cisco's image under another name
set -e
cd "$(dirname "$0")"

version=$(sed -n 's/^ARG XRD_VERSION=//p' Dockerfile)
revision=$(sed -n 's/^LABEL org.kubendt.revision="\(.*\)"$/\1/p' Dockerfile)
tag="localhost/xrd-router:$version-$revision"

tool=$(command -v podman || command -v docker)
[ -n "$tool" ] || {
  echo "podman or docker is needed" >&2
  exit 1
}
if [ -n "$BASE" ]; then
  "$tool" build --build-arg BASE="$BASE" -t "$tag" .
else
  "$tool" build -t "$tag" .
fi
echo "built $tag"
