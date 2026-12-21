{{- define "kora.standalone.bootstrap" -}}
{{ include "kora.capture.check" . }}
{{ include "kora.workloadIdentity.helper" . }}
{{- end }}

{{- define "kora.standalone.init" -}}
{{- if .Values.standalone.enabled }}
{{ include "kora.standalone.bootstrap" . }}
{{ include "kora.envoy.containers" (dict "root" . "tenant" false) }}
{{- end }}
{{- end }}

{{- define "kora.standalone.initSpec" -}}
{{- with include "kora.standalone.init" . }}
      initContainers:
        {{- . | nindent 8 }}
{{- end }}
{{- end }}

{{- define "kora.standalone.injection" -}}
{{- dict
  "volumes" (include "kora.spireVolumes" . | fromYamlArray)
  "bootstrap" (include "kora.standalone.bootstrap" . | fromYamlArray)
  "service" (include "kora.envoy.containers" (dict "root" . "tenant" false) | fromYamlArray)
  "agent" (include "kora.envoy.containers" (dict "root" . "tenant" true) | fromYamlArray)
  "proxyEnv" (include "kora.workloadIdentity.proxyEnv" . | fromYamlArray)
  "proxyMounts" (include "kora.workloadIdentity.proxyMounts" . | fromYamlArray)
  | mustToJson }}
{{- end }}
