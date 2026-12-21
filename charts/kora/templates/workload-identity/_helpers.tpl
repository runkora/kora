{{- define "kora.workloadIdentity.volumes" -}}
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
  image: {{ include "kora.imageRef" (dict "root" $ "image" .Values.standalone.identity.image) | quote }}
  imagePullPolicy: {{ include "kora.imagePullPolicy" (dict "root" . "image" .Values.standalone.identity.image) }}
  command: ["/app/kora", "helper"]
  restartPolicy: Always
  env:
    - name: ISSUER_ADDR
      value: "kora-workload-identity.{{ include "kora.systemNamespace" . }}.svc:8443"
    - name: TRUST_DOMAIN
      value: {{ include "kora.trustDomain" . | quote }}
  securityContext:
    runAsUser: 1350
    runAsGroup: 1350
    runAsNonRoot: true
    allowPrivilegeEscalation: false
    readOnlyRootFilesystem: true
    capabilities:
      drop: ["ALL"]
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
    - name: kora-proof
      mountPath: /var/run/kora/proof
      readOnly: true
    - name: kora-bundle
      mountPath: /var/run/kora/bundle
      readOnly: true
    - name: kora-sds
      mountPath: /var/run/kora/sds
    - name: kora-svid
      mountPath: /var/run/kora/svid
{{- end -}}

{{- define "kora.workloadIdentity.mounts" -}}
- name: kora-sds
  mountPath: /var/run/kora/sds
  readOnly: true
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
