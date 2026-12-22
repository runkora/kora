#!/usr/bin/env bash
# Extract the schemas for kora resources from the CRD chart.
# Output filenames match kubeconform's default -schema-location template:
#   <lowercase-kind>_<version>.json
set -euo pipefail

out="${1:?usage: gen-crd-schemas.sh <output-dir>}"
mkdir -p "${out}"

crds="${out}/_crds.yaml"
helm template kora-crds charts/kora-crds -n kora-system > "${crds}"

yq -N '
  select(.kind == "CustomResourceDefinition")
  | .spec.names.kind + " " + .spec.versions[].name
' "${crds}" | while read -r kind version; do
  lc="$(printf '%s' "${kind}" | tr '[:upper:]' '[:lower:]')"
  yq -N -o=json "
    select(.kind == \"CustomResourceDefinition\" and .spec.names.kind == \"${kind}\")
    | .spec.versions[] | select(.name == \"${version}\") | .schema.openAPIV3Schema
  " "${crds}" > "${out}/${lc}_${version}.json"
done

rm -f "${crds}"
