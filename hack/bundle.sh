#!/bin/bash

set -eo pipefail

REGISTRY=${REGISTRY:-quay.io/orc}
IMAGE=${BASE_IMAGE:-openstack-resource-controller}
TAG=${BASE_IMAGE:-$(git describe --abbrev=0 --tags)}
IMG=${REGISTRY}/${IMAGE}:${TAG}

# Update config/manifests/bases/orc.clusterserviceversion.yaml if needed
operator-sdk generate kustomize manifests -q --plugins=go.kubebuilder.io/v4

# Create an overlay for customizing the controller image
TMP_OVERLAY="${PWD}/config/manifests_overlay"
mkdir "${TMP_OVERLAY}"
trap 'rm -rf "${TMP_OVERLAY}"' EXIT
pushd "${TMP_OVERLAY}"
kustomize create --resources ../manifests
kustomize edit set image controller="${IMG}"

kustomize edit add patch --kind ClusterServiceVersion --name "orc.*" --patch '[{"op": "replace", "path": "/spec/version", "value": "'"${TAG}"'"}]'
kustomize edit add patch --kind ClusterServiceVersion --name "orc.*" --patch '[{"op": "replace", "path": "/metadata/name", "value": "orc.'"${TAG}"'"}]'
popd

# Generate bundle and bundle.Dockerfile
kustomize build "${TMP_OVERLAY}" | operator-sdk generate bundle --plugins=go.kubebuilder.io/v4 --use-image-digests

# OperatorHub checks containerImage separately from the deployment image.
# Copy the manager image after Operator SDK has pinned it to a digest.
CSV_FILE="bundle/manifests/orc.clusterserviceversion.yaml"
cp "${CSV_FILE}" "${TMP_OVERLAY}/"
cat > "${TMP_OVERLAY}/kustomization.yaml" <<'EOF'
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
- orc.clusterserviceversion.yaml
replacements:
- source:
    kind: ClusterServiceVersion
    fieldPath: spec.install.spec.deployments.[name=orc-controller-manager].spec.template.spec.containers.[name=manager].image
  targets:
  - select:
      kind: ClusterServiceVersion
    fieldPaths:
    - metadata.annotations.containerImage
EOF
kustomize build "${TMP_OVERLAY}" > "${TMP_OVERLAY}/csv.yaml"
mv "${TMP_OVERLAY}/csv.yaml" "${CSV_FILE}"

# Remove sample CRs from bundle/manifests/. They are already captured in the
# CSV's alm-examples annotation and should not be installed as standalone
# resources by OLM.
find bundle/manifests -name '*sample*' -delete

# Inject the operator logo into the generated CSV
LOGO_FILE="logos/orc-logo-color.svg"
if [ -f "${LOGO_FILE}" ]; then
  LOGO_BASE64=$(base64 -w0 "${LOGO_FILE}")
  sed -i "s|__ORC_LOGO_BASE64__|${LOGO_BASE64}|" "${CSV_FILE}"
fi
