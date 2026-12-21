{{/* Translate the same ordered matches as the API VirtualService. */}}
{{- define "kora.edge.config" -}}
{{- $vs := include "kora.api.routes" . | fromYaml -}}
{{- $routes := list -}}
{{- range $rule := $vs.spec.http -}}
  {{- $action := dict -}}
  {{- if $rule.directResponse -}}
    {{- if ne (int $rule.directResponse.status) 404 -}}
      {{- fail "unsupported API direct response" -}}
    {{- end -}}
    {{- $_ := set $action "deny" true -}}
  {{- else -}}
    {{- $dst := (first $rule.route).destination -}}
    {{- $_ := set $action "host" $dst.host -}}
    {{- $_ := set $action "port" $dst.port.number -}}
    {{- with $rule.rewrite -}}
      {{- $_ := set $action "rewrite" .uri -}}
    {{- end -}}
    {{- with $rule.timeout -}}
      {{- $_ := set $action "timeout" . -}}
    {{- end -}}
  {{- end -}}
  {{- range $match := $rule.match | default (list (dict "uri" (dict "prefix" "/"))) -}}
    {{- $routes = append $routes (mustMerge (deepCopy $action) $match.uri) -}}
  {{- end -}}
{{- end -}}
{{- dict "apiHost" (include "kora.apiHost" .) "frontendHost" (include "kora.frontendHost" .) "routes" $routes "tls" .Values.gateway.tls.enabled "terminated" .Values.gateway.ingress.enabled | mustToJson -}}
{{- end -}}
