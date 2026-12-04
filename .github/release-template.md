## Intel GPU Base Operator ${VERSION}

### Container images

| Image | Reference |
|---|---|
| Operator | `${IMAGE_REPO}:${VERSION}` |
| Operator (by digest) | `${IMAGE_REPO}@${IMAGE_DIGEST}` |

Use the digest reference for disconnected installs and pinned deployments.

### Helm charts

| Chart | Reference | Version |
|---|---|---|
| Operator | `oci://${CHART_REPO}/intel-gpu-base-operator-chart` | `${VERSION}` |
| Policy | `oci://${CHART_REPO}/intel-gpu-base-operator-policy-chart` | `${VERSION}` |

### Install

```
helm install --create-namespace --namespace intel-gpu-base-operator --version ${VERSION} gpu-operator \
  oci://${CHART_REPO}/intel-gpu-base-operator-chart --wait
helm install --namespace intel-gpu-base-operator --version ${VERSION} gpu-policy \
  oci://${CHART_REPO}/intel-gpu-base-operator-policy-chart --set resourceRegistration=dra
```

### Upgrade

```
kubectl apply --server-side -f ${RELEASE_URL}/download/${GIT_TAG}/crds.yaml
helm upgrade --namespace intel-gpu-base-operator --version ${VERSION} gpu-operator \
  oci://${CHART_REPO}/intel-gpu-base-operator-chart --wait
```
> Helm does not upgrade CRDs, so apply `crds.yaml` first.
${SIGNATURE_SECTION}

### Assets

| File | Contents |
|---|---|
| `crds.yaml` | CRDs, for upgrades |${PLUGIN_ASSET_ROW}
| `SHA256SUMS` | Checksums for the files above |

### Bundled component versions

Default operand images, unless overridden in the ClusterPolicy or the chart's `operandImages`:

${COMPONENT_IMAGES}

---
Built from `${GIT_SHA}` on `${GIT_BRANCH}`.
