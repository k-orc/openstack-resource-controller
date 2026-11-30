#!/usr/bin/env bash
#
# Compare the CRDs in config/crd/bases against the CRDs at a base git ref and
# report changes that can break existing clients or stored objects, such as
# removed fields, tightened validation, or new CEL rules.
#
# Usage: hack/verify-crd-compat.sh [BASE_REF]
#
# BASE_REF defaults to the most recent release tag reachable from HEAD.
# CRDIFY is the path to the crdify binary.

set -o errexit
set -o nounset
set -o pipefail

CRDIFY=${CRDIFY:-crdify}
CRD_DIR=config/crd/bases
CONFIG=hack/crdify-config.yaml

base_ref=${1:-$(git describe --tags --abbrev=0 --match 'v[0-9]*')}
echo "Comparing CRDs in ${CRD_DIR} against ${base_ref}"

tmpdir=$(mktemp -d)
trap 'rm -rf "${tmpdir}"' EXIT

failed=()
for path in $(git ls-tree --name-only "${base_ref}" "${CRD_DIR}/"); do
    if [[ ! -f "${path}" ]]; then
        echo "::error file=${path}::CRD removed since ${base_ref}"
        failed+=("${path}")
        continue
    fi

    old="${tmpdir}/$(basename "${path}")"
    git show "${base_ref}:${path}" > "${old}"

    if ! output=$("${CRDIFY}" --config "${CONFIG}" "file://${old}" "file://${path}" 2>&1); then
        echo "::group::${path}"
        echo "${output}"
        echo "::endgroup::"
        failed+=("${path}")
    fi
done

if [[ ${#failed[@]} -gt 0 ]]; then
    echo
    echo "Potentially incompatible changes since ${base_ref} in:"
    printf '  %s\n' "${failed[@]}"
    echo
    echo "Spec changes in a served API version must be additive or loosen"
    echo "validation. See website/docs/development/coding-standards.md."
    exit 1
fi

echo "No incompatible CRD changes since ${base_ref}"
