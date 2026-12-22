{{- define "kora.workloadIdentity.volumes" -}}
{{- if eq .Values.workloadIdentity.provider "spire" }}
{{ include "kora.spireSocket" . }}
{{- else -}}
- name: kora-proof
  projected:
    sources:
      - serviceAccountToken:
          audience: runkora.io/workload-identity
          expirationSeconds: 600
          path: token
- name: kora-bundle
  configMap:
    name: kora-workload-bundle
{{- end }}
- name: kora-sds
  emptyDir:
    medium: Memory
    sizeLimit: 1Mi
- name: kora-svid
  emptyDir:
    medium: Memory
    sizeLimit: 1Mi
{{- end -}}

{{- define "kora.workloadIdentity.helper" -}}
- name: workload-identity
  image: {{ include "kora.imageRef" (dict "root" $ "image" .Values.workloadIdentity.image) | quote }}
  imagePullPolicy: {{ include "kora.imagePullPolicy" (dict "root" . "image" .Values.workloadIdentity.image) }}
  command: ["/app/kora", "helper"]
  restartPolicy: Always
  env:
    {{- if eq .Values.workloadIdentity.provider "spire" }}
    - name: SPIFFE_ENDPOINT_SOCKET
      value: unix:///run/secrets/workload-spiffe-uds/socket
    {{- $fields := dict "NAMESPACE" "metadata.namespace" "NAME" "metadata.name"
          "COMPONENT" "metadata.labels['spiffe.io/component']" "SERVICE" "metadata.labels['spiffe.io/service']"
          "AGENT" "metadata.labels['spiffe.io/agent']" "POOL" "metadata.labels['runkora.io/pool']"
          "SLUG" "metadata.labels['runkora.io/agent-slug']" "RUN" "metadata.labels['runkora.io/run-id']" }}
    {{- range $name, $path := $fields }}
    - name: POD_{{ $name }}
      valueFrom:
        fieldRef:
          fieldPath: {{ $path | quote }}
    {{- end }}
    {{- else }}
    - name: ISSUER_ADDR
      value: "kora-workload-identity.{{ include "kora.systemNamespace" . }}.svc:8443"
    {{- end }}
    - name: TRUST_DOMAIN
      value: {{ include "kora.trustDomain" . | quote }}
  securityContext:
    runAsUser: 1350
    runAsGroup: 1350
    runAsNonRoot: true
    {{- include "kora.containerSecurityContext" (dict) | nindent 4 }}
    seccompProfile:
      type: RuntimeDefault
  resources:
    requests:
      cpu: 5m
      memory: 24Mi
    limits:
      memory: 96Mi
  startupProbe:
    httpGet:
      path: /readyz
      port: 15022
    periodSeconds: 2
    failureThreshold: 60
  readinessProbe:
    httpGet:
      path: /readyz
      port: 15022
    periodSeconds: 10
    failureThreshold: 1
  volumeMounts:
    {{- if eq .Values.workloadIdentity.provider "spire" }}
    {{- include "kora.spireSocketMount" . | nindent 4 }}
    {{- else }}
    - name: kora-proof
      mountPath: /var/run/kora/proof
      readOnly: true
    - name: kora-bundle
      mountPath: /var/run/kora/bundle
      readOnly: true
    {{- end }}
    - name: kora-sds
      mountPath: /var/run/kora/sds
    - name: kora-svid
      mountPath: /var/run/kora/svid
{{- end -}}

{{- define "kora.workloadIdentity.proxyMounts" -}}
- name: kora-svid
  mountPath: /var/run/kora-public
  readOnly: true
{{- end -}}

{{- define "kora.workloadIdentity.proxyEnv" -}}
- name: KORA_SVID_FILE
  value: /var/run/kora-public/leaf.pem
- name: KORA_IDENTITY_SERVICE_URL
  value: http://127.0.0.1:16002
{{- end -}}
