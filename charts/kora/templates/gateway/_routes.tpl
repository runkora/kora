{{/* First match wins. Keep internal paths ahead of service prefixes. */}}
{{- define "kora.api.routes" -}}
{{- $ns := include "kora.systemNamespace" . }}
- exact: /.well-known/oauth-protected-resource
  host: kora-tool-gateway.{{ $ns }}.svc.cluster.local
  port: 80
  rewrite: /v1/.well-known/oauth-protected-resource
- exact: /.well-known/oauth-authorization-server
  host: kora-identity.{{ $ns }}.svc.cluster.local
  port: 80
  rewrite: /api/v1/identity/.well-known/oauth-authorization-server
- prefix: /internal/declared/
  deny: true
- prefix: /v1/internal/declared/
  deny: true
- prefix: /api/v1/internal/declared/
  deny: true
- prefix: /v1/mcp
  host: kora-tool-gateway.{{ $ns }}.svc.cluster.local
  port: 80
- prefix: /api/v1/identity/internal/
  deny: true
- prefix: /api/v1/identity/exchange
  deny: true
- prefix: /api/v1/identity/delegation/run/
  deny: true
- prefix: /api/v1/webhooks/
  host: kora-triggers.{{ $ns }}.svc.cluster.local
  port: 80
- prefix: /api/v1/identity/
  host: kora-identity.{{ $ns }}.svc.cluster.local
  port: 80
{{- range $path := list "agent-types" "agent-type-drafts" "runs" "run-outcomes" "run-stats/" "environments" "sandbox-images" "environment-sizes" "integrations" }}
- prefix: /api/v1/{{ $path }}
  host: kora-agents.{{ $ns }}.svc.cluster.local
  port: 80
  timeout: 3600s
{{- end }}
{{- range $path := list "triggers" "trigger-sources" "trigger-deliveries" "trigger-providers" "trigger-retention" "trigger-fires/" }}
- prefix: /api/v1/{{ $path }}
  host: kora-triggers.{{ $ns }}.svc.cluster.local
  port: 80
{{- end }}
{{- range $path := list "marketplaces" "bundles" }}
- exact: /v1/{{ $path }}
  host: kora-skills-service.{{ $ns }}.svc.cluster.local
  port: 8098
- prefix: /v1/{{ $path }}/
  host: kora-skills-service.{{ $ns }}.svc.cluster.local
  port: 8098
{{- end }}
- exact: /v1/events
  host: kora-events.{{ $ns }}.svc.cluster.local
  port: 8099
  timeout: 3600s
- prefix: /v1/events/
  host: kora-events.{{ $ns }}.svc.cluster.local
  port: 8099
  timeout: 3600s
- prefix: /
  host: kora-inference-gateway.{{ $ns }}.svc.cluster.local
  port: 80
  timeout: 3600s
{{- end -}}

{{- define "kora.edge.config" -}}
{{- $routes := include "kora.api.routes" . | fromYamlArray -}}
{{- dict "apiHost" (include "kora.apiHost" .) "frontendHost" (include "kora.frontendHost" .) "routes" $routes "tls" .Values.gateway.tls.enabled "terminated" .Values.gateway.ingress.enabled | mustToJson -}}
{{- end -}}
