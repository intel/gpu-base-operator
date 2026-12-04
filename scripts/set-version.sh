#!/bin/bash

# Sets version tags in various places, and optionally the registry of the operator image.
#
# The release workflow runs this on its own checkout (nothing is committed), so the built
# image, the Helm charts and the manifests all carry the version of the pushed git tag.
#
# Usage: set-version.sh <version> [<image-registry>]
#   <version>         e.g. 0.5.0 or 0.5.0-internal-1 (no leading 'v')
#   <image-registry>  registry and namespace, e.g. ghcr.io/intel. Default: keep the current one.

set -euo pipefail

VERSION=${1:-}
REGISTRY=${2:-}

[ -z "$VERSION" ] && {
    echo "Usage: $0 <version-tag> [<image-registry>]"
    exit 1
}

case "$VERSION" in
    v*) echo "error: version must not start with 'v': $VERSION" >&2; exit 1 ;;
esac

ROOT=$PWD

# Makefile
sed -i "s/^TAG ?= .*/TAG ?= $VERSION/" "$ROOT/Makefile"

# Charts
for chart in gpu-base-operator gpu-base-operator-policy; do
    sed -i "s/^version: .*/version: $VERSION/" "$ROOT/charts/$chart/Chart.yaml"
    sed -i "s/^appVersion: .*/appVersion: \"$VERSION\"/" "$ROOT/charts/$chart/Chart.yaml"
done
sed -i "s|\(repository: .*/intel-gpu-base-operator:\).*|\1$VERSION|" \
    "$ROOT/charts/gpu-base-operator/values.yaml"

# Manager yaml
sed -i "s|\(image: .*/intel-gpu-base-operator:\).*|\1$VERSION|" "$ROOT/config/manager/manager.yaml"
# The kustomize image override in config/manager takes precedence over manager.yaml.
sed -i "s|^  newTag: .*|  newTag: $VERSION|" "$ROOT/config/manager/kustomization.yaml"

# Operator image version label
sed -i "s/^ARG VERSION=.*/ARG VERSION=$VERSION/" "$ROOT/build/operator/Dockerfile"

if [ -n "$REGISTRY" ]; then
    REGISTRY=${REGISTRY%/}
    sed -i "s|\(repository: \).*/intel-gpu-base-operator:|\1$REGISTRY/intel-gpu-base-operator:|" \
        "$ROOT/charts/gpu-base-operator/values.yaml"
    sed -i "s|\(image: \).*/intel-gpu-base-operator:|\1$REGISTRY/intel-gpu-base-operator:|" \
        "$ROOT/config/manager/manager.yaml"
    # Only newName: 'name' is the placeholder kustomize matches and must stay as is.
    sed -i "s|^  newName: .*|  newName: $REGISTRY/intel-gpu-base-operator|" \
        "$ROOT/config/manager/kustomization.yaml"
fi
