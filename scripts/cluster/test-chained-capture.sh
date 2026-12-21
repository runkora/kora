#!/usr/bin/env bash
# Exercise the shipped CNI binary, installer and init check on disposable Linux
# k3d nodes. See docs/contributing/standalone-enforcement.md for usage.
# CILIUM_CHART may point at a local copy of the pinned chart for offline tests.
set -euo pipefail
umask 077
provider=${1:-flannel}
root=$(cd "$(dirname "$0")/../.." && pwd)
case "$provider" in
  flannel|cilium) ;;
  *) echo "expected flannel or cilium" >&2; exit 2 ;;
esac
tmp=$(mktemp -d)
cluster=kora-capture-$(basename "$tmp" | tr '[:upper:]' '[:lower:]' | tr -dc 'a-z0-9')
node=k3d-$cluster-server-0
export TMPDIR=$tmp KUBECONFIG=$tmp/kubeconfig
image="ghcr.io/runkora/kora-cni:$cluster"
created=false
cleanup() {
  if [[ $created == true ]]; then
    k3d cluster delete "$cluster"
  fi
  docker image rm "$image" >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT
cd "$tmp"

docker build -f "$root/Dockerfile.cni" -t "$image" "$root"
images=(alpine:3.20)
args=()
bin=/var/lib/rancher/k3s/data/cni
conf=/var/lib/rancher/k3s/agent/etc/cni/net.d
file=10-flannel.conflist
if [[ $provider == cilium ]]; then
  version=1.20.5
  images+=("quay.io/cilium/cilium:v$version" "quay.io/cilium/operator-generic:v$version")
  args+=(--k3s-arg '--flannel-backend=none@server:0'
         --k3s-arg '--disable-network-policy@server:0'
         --k3s-arg '--disable-kube-proxy@server:0')
  bin=/opt/cni/bin
  conf=/etc/cni/net.d
  file=05-cilium.conflist
fi
for img in "${images[@]}"; do
  docker image inspect "$img" >/dev/null 2>&1 || docker pull "$img"
done

# Keep provider rollback tests on the single node whose conflist they inspect.
workers=0
if [[ ${2:-} == --platform ]]; then workers=${KORA_TEST_AGENTS:-0}; fi
[[ $workers =~ ^[0-9]+$ ]] || { echo 'expected a worker count' >&2; exit 2; }
created=true
k3d cluster create "$cluster" --agents "$workers" --image rancher/k3s:v1.34.6-k3s1 --api-port 127.0.0.1:0 --no-lb \
  --kubeconfig-update-default=false --kubeconfig-switch-context=false \
  --k3s-arg '--disable=traefik,servicelb,metrics-server,local-storage@server:0' \
  "${args[@]}" --wait --timeout 90s
addr=$(docker port "$node" 6443/tcp)
[[ $addr == 127.0.0.1:* ]]
k3d kubeconfig get "$cluster" | sed "s/127.0.0.1:0/$addr/g" > "$KUBECONFIG"
[[ $(kubectl config current-context) == "k3d-$cluster" ]]
# Both the provider and the platform need their local images on every worker.
import_test_images() {
  local target pid i
  local -a pids=() targets=("k3d-$cluster-server-0")
  for ((i=0; i<workers; i++)); do targets+=("k3d-$cluster-agent-$i"); done
  docker save "$@" > images.tar
  for target in "${targets[@]}"; do
    docker exec -i "$target" ctr images import - --platform linux/amd64 < images.tar &
    pids+=("$!")
  done
  for pid in "${pids[@]}"; do wait "$pid"; done
  rm images.tar
}
export workers
export -f import_test_images
import_test_images "${images[@]}" "$image"
if [[ $provider == cilium ]]; then
  [[ $(docker inspect "$node" -f '{{.HostConfig.CgroupnsMode}}') == private ]]
  ip=$(docker inspect "$node" -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}')
  helm install cilium "${CILIUM_CHART:-https://helm.cilium.io/cilium-$version.tgz}" \
    --namespace kube-system --set operator.replicas=1 --set image.useDigest=false \
    --set operator.image.useDigest=false --set envoy.enabled=false --set kubeProxyReplacement=true \
    --set socketLB.hostNamespaceOnly=true --set cni.exclusive=false --set ipam.mode=kubernetes \
    --set cni.binPath="$bin" --set cni.confPath="$conf" --set k8sServiceHost="$ip" \
    --set k8sServicePort=6443 --set routingMode=native --set autoDirectNodeRoutes=true \
    --set ipv4NativeRoutingCIDR=10.42.0.0/16
  kubectl -n kube-system rollout status ds/cilium --timeout=180s
fi
kubectl -n kube-system wait --for=create deployment/coredns --timeout=70s
kubectl -n kube-system rollout status deployment/coredns --timeout=120s
if [[ ${2:-} == --platform ]]; then
  bash "$root/scripts/cluster/standalone-platform.sh" "$cluster" "$image" "$bin" "$conf" "$file"
  exit 0
fi
docker exec "$node" cat "$conf/$file" > original
kubectl create namespace lab
kubectl label namespace lab pod-security.kubernetes.io/enforce=restricted
kubectl -n lab wait --for=create serviceaccount/default --timeout=45s

# Render just the networking component of the chart. The test also uses the
# production init container rather than a second implementation of its probe.
mkdir -p fixture/templates
cp "$root"/charts/kora/templates/{_helpers.tpl,capture/installer.yaml} fixture/templates/
cp "$root/charts/kora/values.yaml" fixture/
printf 'apiVersion: v2\nname: kora\nversion: 0.0.0\n' > fixture/Chart.yaml
cat > values.yaml <<YAML
standalone:
  enabled: true
  capture:
    namespace: kora-cni
    binDir: $bin
    confDir: $conf
    conflist: $file
    image:
      repository: kora-cni
      tag: $cluster
      pullPolicy: Never
    nodeSelector: {}
    resources: {}
YAML
helm install capture fixture -f values.yaml
kubectl -n kora-cni rollout status ds/kora-cni --timeout=120s || {
  kubectl -n kora-cni describe pods
  kubectl -n kora-cni logs ds/kora-cni
  exit 1
}
cp "$root/scripts/cluster/capture-test-pod.yaml" fixture/templates/probe.yaml
pod() {
  helm template capture fixture -s templates/probe.yaml -f values.yaml \
    --set probePod="$1" --set probeMode="$2" | kubectl -n lab create -f -
}
ready() {
  kubectl -n lab wait --for=condition=Ready "pod/$1" --timeout=60s || {
    kubectl -n lab describe pod "$1"
    exit 1
  }
}
verify() {
  pod "$1" agent
  ready "$1"
  kubectl -n lab exec "$1" -c probe -- nslookup kubernetes.default.svc.cluster.local
  kubectl -n lab exec -i "$1" -c probe -- sh -e <<'CHECK'
    # A TCP echo validates the TLS redirect independently of Envoy.
    (echo captured | nc -l -s 127.0.0.1 -p 16003 -w 3) &
    listener=$!
    sleep 0.2
    test "$(nc -w 2 192.0.2.1 443 </dev/null)" = captured
    wait "$listener"
    if nc -w 2 192.0.2.1 443 </dev/null; then exit 1; fi
    echo "TCP 443 captured and closed after listener exit"
CHECK
}

verify agent
pod service service
ready service
pod neighbor none
ready neighbor
kubectl -n lab expose pod service --port=18080
target=$(kubectl -n lab get svc service -o jsonpath='{.spec.clusterIP}')
reach_service() {
  [[ $(kubectl -n lab exec neighbor -- nc -w 2 "$target" 18080) == ready ]]
}
reached=false
for _ in {1..20}; do
  if reach_service; then reached=true; break; fi
  sleep 1
done
[[ $reached == true ]]
kubectl -n lab create -f - <<'YAML'
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: isolate-service
spec:
  podSelector:
    matchLabels:
      test: service
  policyTypes: [Ingress]
YAML
for _ in {1..20}; do
  if ! reach_service; then break; fi
  sleep 1
done
if reach_service; then
  echo 'primary network policy failed to isolate service' >&2
  exit 1
fi
kubectl -n lab exec neighbor -- nslookup kubernetes.default.svc.cluster.local
if [[ $provider == cilium ]]; then
  kubectl -n kube-system rollout restart ds/cilium
  kubectl -n kube-system rollout status ds/cilium --timeout=180s
  for _ in {1..30}; do
    docker exec "$node" grep -q kora-cni "$conf/$file" && break
    sleep 1
  done
  docker exec "$node" grep -q kora-cni "$conf/$file"
  verify restarted
fi

helm uninstall capture --wait --timeout=90s
docker exec "$node" cat "$conf/$file" | cmp original -
pod after agent
pod restored none
ready restored
kubectl -n lab wait --for=jsonpath='{.status.initContainerStatuses[0].lastState.terminated.exitCode}'=1 pod/after --timeout=45s
kubectl -n lab logs after -c kora-capture-check | grep 'missing outbound redirect'
[[ $(kubectl -n lab get pod after -o jsonpath='{.status.phase}') == Pending ]]
echo "$provider passed capture, isolation, provider restoration and startup denial"
