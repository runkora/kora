{{- define "kora.envoy.volumes" -}}
- name: kora-envoy-config
  emptyDir:
    sizeLimit: 2Mi
- name: kora-envoy-mcp
  emptyDir:
    medium: Memory
    sizeLimit: 1Mi
- name: kora-envoy-admin
  emptyDir:
    medium: Memory
    sizeLimit: 1Mi
{{- end -}}

{{- define "kora.envoy.security" -}}
runAsUser: 1200
runAsGroup: 1200
runAsNonRoot: true
readOnlyRootFilesystem: true
allowPrivilegeEscalation: false
capabilities:
  drop: ["ALL"]
seccompProfile:
  type: RuntimeDefault
{{- end -}}

{{- define "kora.envoy.containers" -}}
{{- $r := .root }}
- name: kora-envoy-config
  image: {{ include "kora.imageRef" (dict "root" $r "image" $r.Values.standalone.renderer.image) | quote }}
  imagePullPolicy: {{ include "kora.imagePullPolicy" (dict "root" $r "image" $r.Values.standalone.renderer.image) }}
  command: ["/app/kora"]
  args:
    - {{ printf "--system-namespace=%s" (include "kora.systemNamespace" $r) | quote }}
    - {{ printf "--trust-domain=%s" (include "kora.trustDomain" $r) | quote }}
  env:
    {{- if .tenant }}
    - name: WORKLOAD_ROLE
      valueFrom:
        fieldRef:
          fieldPath: metadata.labels['runkora.io/role']
    - name: POOL
      valueFrom:
        fieldRef:
          fieldPath: metadata.labels['runkora.io/pool']
    - name: AGENT
      valueFrom:
        fieldRef:
          fieldPath: metadata.labels['spiffe.io/agent']
    {{- else }}
    {{- if .edge }}
    - name: EDGE_CONFIG
      value: {{ include "kora.edge.config" $r | quote }}
    {{- end }}
    - name: COMPONENT
      valueFrom:
        fieldRef:
          fieldPath: metadata.labels['spiffe.io/component']
    - name: MCP_SERVICE
      valueFrom:
        fieldRef:
          fieldPath: metadata.labels['spiffe.io/service']
    - name: MCP_PORT
      valueFrom:
        fieldRef:
          fieldPath: metadata.annotations['runkora.io/mcp-port']
    {{- end }}
  securityContext:
    {{- include "kora.envoy.security" . | nindent 4 }}
  resources:
    requests:
      cpu: 5m
      memory: 16Mi
    limits:
      memory: 64Mi
  volumeMounts:
    - name: kora-envoy-config
      mountPath: /etc/kora/envoy
- name: kora-envoy
  image: {{ include "kora.imageRef" (dict "root" $r "image" $r.Values.standalone.envoy.image) | quote }}
  imagePullPolicy: {{ include "kora.imagePullPolicy" (dict "root" $r "image" $r.Values.standalone.envoy.image) }}
  command: ["/usr/local/bin/envoy"]
  args: ["-c", "/etc/kora/envoy/bootstrap.json", "--concurrency", {{ $r.Values.standalone.envoy.concurrency | quote }}, "--log-level", "warning"]
  {{- if .edge }}
  # Keep serving in-flight requests while the Service removes this endpoint.
  lifecycle:
    preStop:
      sleep:
        seconds: 5
  ports:
    - name: edge-http
      containerPort: 8180
    {{- if $r.Values.gateway.tls.enabled }}
    - name: edge-https
      containerPort: 8443
    {{- end }}
  {{- else }}
  restartPolicy: Always
  {{- end }}
  startupProbe:
    httpGet:
      path: /healthz/ready
      port: 15021
    periodSeconds: 2
    failureThreshold: 60
  readinessProbe:
    httpGet:
      path: /healthz/ready
      port: 15021
    periodSeconds: 5
    failureThreshold: 1
  securityContext:
    {{- include "kora.envoy.security" . | nindent 4 }}
  resources:
    {{- $resources := $r.Values.standalone.envoy.resources }}
    {{- if .edge }}{{ $resources = $r.Values.ingressGateway.resources | default $resources }}{{ end }}
    {{- toYaml $resources | nindent 4 }}
  volumeMounts:
    {{- include "kora.workloadIdentity.mounts" $r | nindent 4 }}
    - name: kora-envoy-config
      mountPath: /etc/kora/envoy
      readOnly: true
    {{- if and .edge $r.Values.gateway.tls.enabled }}
    - name: kora-public-tls
      mountPath: /etc/kora/public
      readOnly: true
    {{- end }}
    - name: kora-envoy-admin
      mountPath: /tmp/envoy
    {{- if .tenant }}
    - name: id-proxy-sock
      mountPath: /run/kora-proxy
      readOnly: true
    {{- else }}
    - name: kora-envoy-mcp
      mountPath: /run/kora/mcp
    {{- end }}
{{- end -}}
