#!/bin/bash

# Prints the default operand images of the operator chart as a Markdown table, for the
# release notes. The chart values are kept in sync with the Default*Image constants in
# api/v1alpha1/clusterpolicy_webhook.go.

set -euo pipefail

VALUES=${1:-charts/gpu-base-operator/values.yaml}

echo "| Component | Image |"
echo "|---|---|"
yq -r '.operandImages | to_entries | .[] | "| " + .key + " | `" + .value + "` |"' "$VALUES" |
    sed -e 's/^| devicePlugin /| Device plugin /' \
        -e 's/^| dra /| DRA driver /' \
        -e 's/^| xpuManager /| XPU Manager /'
