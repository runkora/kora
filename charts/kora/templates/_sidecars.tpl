{{- define "kora.sidecars.bootstrap" -}}
{{ include "kora.capture.check" . }}
{{ include "kora.workloadIdentity.helper" . }}
{{- end }}

{{- define "kora.sidecars.init" -}}
{{ include "kora.sidecars.bootstrap" . }}
{{ include "kora.envoy.containers" (dict "root" . "tenant" false) }}
{{- end }}

{{- define "kora.sidecars.initSpec" -}}
initContainers:
  {{- include "kora.sidecars.init" . | nindent 2 }}
{{- end }}

{{- define "kora.sidecars.injection" -}}
{{- dict
  "volumes" (include "kora.sidecarVolumes" . | fromYamlArray)
  "bootstrap" (include "kora.sidecars.bootstrap" . | fromYamlArray)
  "service" (include "kora.envoy.containers" (dict "root" . "tenant" false) | fromYamlArray)
  "agent" (include "kora.envoy.containers" (dict "root" . "tenant" true) | fromYamlArray)
  "proxyEnv" (include "kora.workloadIdentity.proxyEnv" . | fromYamlArray)
  "proxyMounts" (include "kora.workloadIdentity.proxyMounts" . | fromYamlArray)
  | mustToJson }}
{{- end }}
