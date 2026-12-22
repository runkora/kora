#!/usr/bin/env bash
# Keep the Kubernetes versions aligned with the chart render matrix.
set -euo pipefail
: "${TAG:?}"
source scripts/cluster/versions.env
cat > compatibility.yaml <<YAML
release: ${TAG}
kubernetes:
  tested: ["1.34", "1.35", "1.36", "1.37"]
workloadIdentity:
  providers: ["kora", "spire"]
postgresql:
  supported: ["14", "15", "16", "17", "18"]
tooling:
  helm: "${HELM_VERSION}"
  helmfile: "${HELMFILE_VERSION}"
YAML
