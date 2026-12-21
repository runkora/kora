#!/usr/bin/env bash
# Invoked inside test-chained-capture.sh with a fresh k3d context.
set -euo pipefail
cluster=$1
node=k3d-$cluster-server-0
root=$(cd "$(dirname "$0")/../.." && pwd)
[[ $cluster == kora-capture-* && $(kubectl config current-context) == "k3d-$cluster" ]]
tag=${KORA_TEST_TAG:?Build the platform images and set KORA_TEST_TAG}
cleanup() {
  if [[ -n ${forward:-} ]]; then kill "$forward" 2>/dev/null || true; fi
  docker rm -f "$cluster-db" "$cluster-cache" >/dev/null 2>&1 || true
}
trap cleanup EXIT
images=(envoyproxy/envoy:v1.36.4 openpolicyagent/opa:1.21.0-envoy-static ghcr.io/dexidp/dex:v2.45.1)
for img in "${images[@]}"; do
  docker image inspect "$img" >/dev/null 2>&1 || docker pull "$img"
done
for svc in agents egress-gateway envoy-config events frontend identity identity-proxy inference-gateway \
  mcp migrate operator policy-service session-manager skills-service slack-mcp tool-gateway triggers workload-identity; do
  images+=("kora-$svc:$tag")
done
docker save "${images[@]}" | docker exec -i "$node" ctr images import - --platform linux/amd64
p=$(openssl rand -hex 24)
docker run --rm -d --name "$cluster-db" --network "k3d-$cluster" -e POSTGRES_DB=kora -e POSTGRES_USER=kora -e POSTGRES_PASSWORD="$p" postgres:18-alpine
docker run --rm -d --name "$cluster-cache" --network "k3d-$cluster" redis:8-alpine redis-server --requirepass "$p"
kubectl create ns kora-system
db=$(docker inspect "$cluster-db" -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}')
cache=$(docker inspect "$cluster-cache" -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}')
system() { kubectl -n kora-system "$@"; }
tenant() { kubectl -n kora-tenant-example "$@"; }
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout ca.key -subj /CN=lab -days 1 -out ca.crt -addext 'basicConstraints=critical,CA:true' -addext 'keyUsage=critical,keyCertSign,cRLSign'
openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout tls.key -out bootstrap.csr -subj /CN=issuer -addext 'subjectAltName=DNS:kora-workload-identity.kora-system.svc'
openssl x509 -req -in bootstrap.csr -days 1 -CA ca.crt -CAkey ca.key -CAcreateserial -out tls.crt -copy_extensions copy
openssl genrsa -out signing.key 4096
system create configmap kora-workload-bundle --from-file=bundle.pem=ca.crt
system create secret generic kora-workload-issuer --from-file=ca.crt --from-file=ca.key --from-file=tls.crt --from-file=tls.key
system create secret generic kora-secrets --from-file=KORA_TOKEN_SIGNING_KEY=signing.key --from-literal=KORA_TRIGGERS_ENCRYPTION_KEY="$(openssl rand -base64 32)" --from-literal=REDIS_PASSWORD="$p" --from-literal=DB_PASSWORD="$p"
system create secret generic kora-frontend-secrets --from-literal=BFF_SESSION_SECRET="$(openssl rand -hex 32)"
# Use a separate test certificate for public HTTPS.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout edge.key \
  -subj /CN=example.com -days 1 -out edge.crt -addext 'subjectAltName=DNS:example.com,DNS:api.example.com'
system create secret tls kora-gateway-tls --cert=edge.crt --key=edge.key
helm install kora-crds "$root/charts/kora-crds" -n kora-system
args=("$root/charts/kora" -n kora-system -f "$root/charts/kora/ci/default-values.yaml"
  -f "$root/charts/kora/ci/standalone-values.yaml"
  --set global.imageRegistry=docker.io/library --set global.imageTag="$tag"
  --set standalone.envoy.image.digest= --set standalone.capture.image.registry=ghcr.io/runkora
  --set standalone.capture.image.tag="${2##*:}" --set standalone.capture.image.pullPolicy=Never
  --set standalone.capture.binDir="$3" --set standalone.capture.confDir="$4" --set standalone.capture.conflist="$5"
  --set ingressGateway.service.type=ClusterIP --set gateway.tls.enabled=true
  --set global.postgres.sslMode=disable --set config.redis.tls.enabled=false
  --set config.db.host="$db" --set config.redis.host="$cache"
  --set "networkPolicy.externalServices[0].cidr=$db/32" --set 'networkPolicy.externalServices[0].ports[0]=5432'
  --set "networkPolicy.externalServices[1].cidr=$cache/32" --set 'networkPolicy.externalServices[1].ports[0]=6379'
  --set global.metrics.exporter=none)
# Stage capture on the disposable cluster before creating application pods.
helm template kora "${args[@]}" --show-only templates/capture/installer.yaml | kubectl create -f -
kubectl rollout status ds/kora-cni -n kora-cni --timeout=120s
helm install kora "${args[@]}" --timeout=3m
system wait --for=condition=Available deploy --all --timeout=180s || {
  system get pods
  system get events --field-selector type=Warning | tail -12
  exit 1
}
helm test kora -n kora-system --timeout=60s
system port-forward svc/kora-gateway :443 >forward.log 2>&1 &
forward=$!
for _ in {1..30}; do
  if grep -q '127.0.0.1:' forward.log; then break; fi
  sleep 1
done
port=$(sed -n 's/^Forwarding from 127.0.0.1:\([0-9]*\) .*/\1/p' forward.log)
http_status() {
  curl -sS --max-time 8 --cacert edge.crt --noproxy '*' --connect-to "$1:443:127.0.0.1:$port" -H 'X-Forwarded-Client-Cert: URI=spiffe://example.com/system/operator' \
    -o /dev/null -w '%{http_code}' "https://$1$2"
}
[[ $(http_status api.example.com /health) == 200 ]]
[[ $(http_status example.com /api/health) == 200 ]]
[[ $(http_status api.example.com /api/v1/identity/.well-known/jwks.json) == 200 ]]
[[ $(http_status api.example.com /v1/models) == 403 ]]
kubectl create ns lab
cat >dex.yaml <<'YAML'
issuer: http://dex.lab.svc:5556/dex
storage:
  type: memory
web:
  http: 0.0.0.0:5556
oauth2:
  skipApprovalScreen: true
staticClients:
  - id: kora-local
    name: local
    public: true
    redirectURIs:
      - /device/callback
enablePasswordDB: true
YAML
kubectl -n lab create configmap dex --from-file=dex.yaml
kubectl create -f - <<'YAML'
apiVersion: v1
kind: Pod
metadata:
  name: dex
  namespace: lab
  labels:
    app: dex
spec:
  containers:
    - name: dex
      image: ghcr.io/dexidp/dex:v2.45.1
      args: ["dex", "serve", "/config/dex.yaml"]
      volumeMounts:
        - name: config
          mountPath: /config
  volumes:
    - name: config
      configMap:
        name: dex
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: lab-oidc
  namespace: kora-system
spec:
  podSelector:
    matchLabels:
      app: kora-identity
  policyTypes: [Egress]
  egress:
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: lab
      ports:
        - port: 5556
YAML
kubectl -n lab expose pod dex --port=5556
kubectl -n lab wait --for=condition=Ready pod/dex --timeout=20s
sed 's|https://dex.local.runkora.io:5556/dex|http://dex.lab.svc:5556/dex|' \
  "$root/deploy/local/tenants/example.yaml" | kubectl create -f -
kubectl wait --for=jsonpath='{.status.phase}'=Ready koratenant/example --timeout=90s
# Seed one live registry row. Exercise the same API admission and SPIFFE
# transition as a scheduler bind, independently of model credentials.
docker exec "$cluster-db" psql -U kora -d kora -v ON_ERROR_STOP=1 -c \
  "INSERT INTO agent_types(id,tenant_id,name,slug,state) VALUES(gen_random_uuid(),'example','example','example','active')"
actor=--as=system:serviceaccount:kora-system:kora-agents
tenant create serviceaccount session-manager-pool
tenant create "$actor" -f - <<YAML
apiVersion: apps/v1
kind: Deployment
metadata:
  name: session-manager-pool
  namespace: kora-tenant-example
spec:
  replicas: 1
  selector:
    matchLabels:
      runkora.io/pool: "true"
  template:
    metadata:
      labels:
        runkora.io/pool: "true"
        runkora.io/managed-agent: "true"
        runkora.io/tenant: example
    spec:
      automountServiceAccountToken: false
      serviceAccountName: session-manager-pool
      securityContext:
        runAsNonRoot: true
        runAsUser: 100
        fsGroup: 100
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: session-manager
          image: docker.io/library/kora-session-manager:$tag
          imagePullPolicy: Never
          env:
            - name: KORA_LANDLOCK
              value: bestEffort
            - name: OTEL_METRICS_EXPORTER
              value: none
          readinessProbe:
            httpGet:
              path: /health
              port: 8090
            periodSeconds: 2
          securityContext:
            allowPrivilegeEscalation: false
            capabilities:
              drop: ["ALL"]
YAML
tenant rollout status deploy/session-manager-pool --timeout=130s || {
  tenant get events --sort-by=.lastTimestamp | tail -10
  tenant logs deploy/session-manager-pool -c session-manager --tail=6
  exit 1
}
pool=$(tenant get pod -l runkora.io/pool=true -o jsonpath='{.items[0].metadata.name}')
uid=$(tenant get pod "$pool" -o jsonpath='{.metadata.uid}')
tenant_uid=$(kubectl get koratenant example -o jsonpath='{.metadata.uid}')
tenant logs "$pool" -c identity-proxy | grep 'pool pod with no token'
tenant patch pod "$pool" "$actor" --type=merge -p "$(cat <<JSON
{"metadata":{"ownerReferences":[{"apiVersion":"runkora.io/v1alpha1","kind":"KoraTenant","name":"example","controller":true,"uid":"$tenant_uid"}],
 "labels":{"app":"example","spiffe.io/agent":"example","runkora.io/agent-type":"example","runkora.io/agent-config":"hash","runkora.io/pool":null}}}
JSON
)"
if tenant patch pod "$pool" "$actor" --type=merge -p '{"metadata":{"labels":{"spiffe.io/agent":"other"}}}' 2>denied; then
  echo 'second bind unexpectedly allowed' >&2
  exit 1
fi
grep -E "ValidatingAdmissionPolicy '(kora-agent-bind|kora-agents-pod-updates)'.*denied request" denied || { cat denied >&2; exit 1; }
cat >sandbox.yaml <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: sandbox-run1
  ownerReferences:
    - apiVersion: v1
      kind: Pod
      name: $pool
      uid: $uid
  labels:
    runkora.io/role: sandbox
    runkora.io/run-id: run1
    runkora.io/agent-slug: example
spec:
  automountServiceAccountToken: false
  serviceAccountName: sandbox
  securityContext:
    runAsNonRoot: true
    runAsUser: 100
    fsGroup: 100
    seccompProfile:
      type: RuntimeDefault
  containers:
    - name: sandbox-exec
      image: alpine:3.20
      imagePullPolicy: Never
      command: ["sleep", "900"]
      securityContext:
        allowPrivilegeEscalation: false
        capabilities:
          drop: ["ALL"]
YAML
if tenant create -f sandbox.yaml 2>denied; then exit 1; fi
grep 'kora-workload-identity' denied || { cat denied >&2; exit 1; }
tenant create -f sandbox.yaml "$actor"
tenant wait --for=condition=Ready pod/sandbox-run1 --timeout=120s || {
  tenant get events --sort-by=.lastTimestamp | tail -10
  exit 1
}
for pod in "$pool" sandbox-run1; do
  for _ in {1..30}; do
    tenant logs "$pod" -c identity-proxy >proxy.log
    if grep -Eq 'token cache refreshed|initial token cached' proxy.log; then break; fi
    sleep 1
  done
  grep -E 'token cache refreshed|initial token cached' proxy.log
done
system logs -l app.kubernetes.io/name=kora-workload-identity --tail=-1 >issued.log
for path in "pool/$pool" agent/example agent/example/sandbox/run1; do
  grep -F "spiffe://example.com/tenant/kora-tenant-example/$path\"" issued.log
done
if tenant patch configmap kora-workload-bundle --dry-run=server --type=merge \
    -p '{"data":{"extra":"denied"}}' 2>denied; then exit 1; fi
grep 'kora-workload-bundle' denied || { cat denied >&2; exit 1; }
tenant exec -i sandbox-run1 -c sandbox-exec -- sh -e <<'CHECK'
check_status() {
  wget -T 5 -S -O /dev/null "$1" 2>&1 | grep -F "HTTP/1.1 $2 "
}
check_status http://192.0.2.1:80/ 404
check_status http://192.0.2.1:9095/ 404
check_status http://kora-policy-service.kora-system/api/v1/policy/bundles/gateway 403
check_status http://kora-identity.kora-system/api/v1/identity/.well-known/jwks.json 200
if nc -w 2 127.0.0.1 16002 </dev/null; then exit 1; fi
CHECK
echo "Platform preflight, edge, admission, workload identity and traffic checks passed"
