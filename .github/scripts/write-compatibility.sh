#!/usr/bin/env bash
# Writes compatibility.yaml. Istio minors come from the kora chart's preflight
# list and the SPIRE chart from the reference install; tooling comes from
# versions.env. Keep the Kubernetes list in step with the charts CI render
# matrix. Env: TAG.
set -euo pipefail
: "${TAG:?}"
source scripts/cluster/versions.env
istio=$(yq -o=json -I=0 '.operator.preflight.supportedIstioMinors' charts/kora/values.yaml)
spire=$(yq '.versions.spire' deploy/reference/environments/example.yaml)
cat > compatibility.yaml <<YAML
release: ${TAG}
kubernetes:
  tested: ["1.34", "1.35", "1.36", "1.37"]
istio:
  supported: ${istio}
  mode: sidecar
  cni: required
spire:
  chart: "${spire}"
postgresql:
  supported: ["14", "15", "16", "17", "18"]
tooling:
  helm: "${HELM_VERSION}"
  helmfile: "${HELMFILE_VERSION}"
YAML
