#!/bin/sh
# Proves the port bridge and terminal sessions on Kubernetes, on a kind
# cluster with gVisor:
#
#   a. a fresh install of the chart, with the exec policy on, and the API
#      service reached through a NodePort from a container on the network of
#      kind. That way passes a reset of TCP to the client, which the checks
#      of a cut need: kubectl port-forward does not, and the forward of
#      Podman to the machine it runs on does not either;
#   b. the exec policy: with the token of the API service's account, the
#      API server refuses an exec into the pod of the operator, of the API
#      service, of a node agent and of the registry, and permits one into
#      the pod of a sandbox that the API made and of one that kubectl made;
#   c. scripts/proof/ports.sh, with PLATFORM=kubernetes;
#   d. scripts/proof/shell.sh, with PLATFORM=kubernetes, a rollout of the
#      API service as the restart, and the connections of the API pod for
#      the check of TCP keep-alive.
#
# The pods land where the scheduler puts them, on a cluster of one node or
# of more. A measure of the API service runs on the node of its pod at the
# time of the measure, through a probe pod of that node (PROBE_NS): it reads
# the network of the API pod there. A measure in a sandbox goes through
# kubectl exec to the pod, wherever it runs.
#
# It prints PASS or FAIL for each check and exits 1 if one failed. It leaves
# the chart installed and removes the container of the client.
#
#   KUBECONFIG=~/.kube/kind-boxfork scripts/proof/k8s-sessions.sh
#
# With Podman, also KIND_EXPERIMENTAL_PROVIDER=podman and CONTAINER_CONNECTION.
# Make the cluster first with scripts/kind-gvisor.sh. Settings: CLUSTER (kind
# cluster, default boxfork), NS (namespace, default boxfork), RELEASE
# (default bf), TAG (image tag, default dev), BUILD (no: use the images in
# the nodes), CLIENT (the name of the container of the client, default
# boxfork-proof-client), ONLY (ports or shell: run that proof alone).
set -u
cd "$(dirname "$0")/../.." || exit 2

CLUSTER="${CLUSTER:-boxfork}"
NS="${NS:-boxfork}"
RELEASE="${RELEASE:-bf}"
TAG="${TAG:-dev}"
BUILD="${BUILD:-yes}"
CLIENT="${CLIENT:-boxfork-proof-client}"
ONLY="${ONLY:-}"
PROBE_NS="${PROBE_NS:-boxfork-proof-probe}"
[ -n "${KUBECONFIG:-}" ] || { echo "set KUBECONFIG to the kubeconfig of the kind cluster"; exit 2; }
if [ "${KIND_EXPERIMENTAL_PROVIDER:-}" = podman ]; then ENGINE=podman; else ENGINE=docker; fi

T="$(mktemp -d)"
FAILS=0
pass() { echo "PASS  $*"; }
bad() { echo "FAIL  $*"; FAILS=$((FAILS + 1)); }
kc() { kubectl -n "$NS" "$@"; }
nodes() { kind get nodes --name "$CLUSTER" 2>/dev/null; }
cleanup() {
	$ENGINE rm -f "$CLIENT" >/dev/null 2>&1
	kc delete sandbox proof-sessions-kubectl --ignore-not-found --wait=false >/dev/null 2>&1
	kubectl delete namespace "$PROBE_NS" --ignore-not-found --wait=false >/dev/null 2>&1
	rm -rf "$T"
}
trap cleanup EXIT

node="$(nodes | head -n 1)"
[ -n "$node" ] || { echo "no node of the kind cluster $CLUSTER"; exit 2; }
echo "== cluster $CLUSTER: $(kubectl version -o json 2>/dev/null | sed -n 's/.*"gitVersion": *"\([^"]*\)".*/\1/p' | tail -n 1), nodes: $(nodes | tr '\n' ' ')"
kubectl get runtimeclass gvisor gvisor-offline >/dev/null 2>&1 || { echo "no RuntimeClass gvisor or gvisor-offline: run scripts/kind-gvisor.sh first"; exit 2; }
kubeadm="$(kubectl -n kube-system get configmap kubeadm-config -o jsonpath='{.data.ClusterConfiguration}')"
POD_CIDR="$(echo "$kubeadm" | sed -n 's/^ *podSubnet: *//p')"
SERVICE_CIDR="$(echo "$kubeadm" | sed -n 's/^ *serviceSubnet: *//p')"
NODE_CIDR="$($ENGINE network inspect kind | sed -n 's/.*"[Ss]ubnet": *"\([0-9.]*\/[0-9]*\)".*/\1/p' | head -n 1)"
[ -n "$POD_CIDR" ] && [ -n "$SERVICE_CIDR" ] && [ -n "$NODE_CIDR" ] || { echo "could not read the cluster's address ranges"; exit 2; }

if [ "$BUILD" = yes ]; then
	echo "== building and loading the images, tag $TAG"
	for img in operator helper; do
		file=operator/Dockerfile
		[ "$img" = helper ] && file=operator/helper.Dockerfile
		$ENGINE build -q --build-arg VERSION="$TAG" -f "$file" -t "localhost/boxfork-$img:$TAG" . >/dev/null || { echo "the $img image did not build"; exit 1; }
		$ENGINE save -o "$T/$img.tar" "localhost/boxfork-$img:$TAG" || exit 1
		kind load image-archive --name "$CLUSTER" "$T/$img.tar" >/dev/null 2>&1 || { echo "the $img image did not load into the nodes"; exit 1; }
	done
fi

echo "== a. a fresh install of the chart, with the API service on a NodePort"
helm uninstall "$RELEASE" -n "$NS" --wait >/dev/null 2>&1
kubectl delete namespace "$NS" "$NS-$RELEASE-system" --ignore-not-found --wait=true --timeout=3m >/dev/null
kubectl apply --server-side --force-conflicts -f operator/chart/crds/ >/dev/null
kubectl create namespace "$NS" >/dev/null
kubectl label namespace "$NS" pod-security.kubernetes.io/enforce=baseline >/dev/null
if helm install "$RELEASE" operator/chart -n "$NS" \
	--set image.repository=localhost/boxfork-operator --set image.tag="$TAG" \
	--set helperImage.repository=localhost/boxfork-helper --set helperImage.tag="$TAG" \
	--set "networkPolicy.podCIDRs={$POD_CIDR}" --set "networkPolicy.serviceCIDRs={$SERVICE_CIDR}" \
	--set "networkPolicy.nodeCIDRs={$NODE_CIDR}" --set api.service.type=NodePort \
	--wait --timeout 6m >"$T/helm" 2>&1; then
	pass "helm install $RELEASE in the namespace $NS, with the exec policy"
else
	bad "helm install: $(tail -n 3 "$T/helm")"
	exit 1
fi
for d in operator api; do
	kc rollout status "deploy/$RELEASE-$d" --timeout=5m >/dev/null 2>&1 || { bad "the $d Deployment is not Ready"; exit 1; }
done
nodeport="$(kc get service "$RELEASE-api" -o jsonpath='{.spec.ports[0].nodePort}')"
nodeip="$(kubectl get node "$node" -o jsonpath='{.status.addresses[?(@.type=="InternalIP")].address}')"
URL="http://$nodeip:$nodeport"
KEY="$(kc get secret "$RELEASE-api-key" -o jsonpath='{.data.api-key}' | base64 -d)"

# The client: a container on the network of kind, with the CLI, python3,
# curl and kubectl.
arch="$(kubectl get node "$node" -o jsonpath='{.status.nodeInfo.architecture}')"
mkdir -p "$T/bin"
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -o "$T/bin/boxfork" ./cmd/boxfork || { echo "the CLI did not build"; exit 1; }
$ENGINE cp "$node:/usr/bin/kubectl" "$T/bin/kubectl" || exit 1
# The API server at the address of the node of the control plane, which the
# network of kind reaches. A worker has no API server.
cpip="$(kubectl get nodes -l node-role.kubernetes.io/control-plane -o jsonpath='{.items[0].status.addresses[?(@.type=="InternalIP")].address}')"
[ -n "$cpip" ] || { bad "the address of the control plane is not known"; exit 1; }
kind get kubeconfig --internal --name "$CLUSTER" 2>/dev/null |
	sed "s#server: https://[^:]*:#server: https://$cpip:#" >"$T/bin/kubeconfig" || exit 1
# The probes: one pod on each node, with the processes of the node and its
# root folder, to run the tools of the node there. api-node runs a command
# on the node of the API pod at the time of the call, with $API the process
# of the API service. It prints nothing and fails where it finds no pod, no
# probe or no process: a measure then has nothing, and says so.
cat >"$T/bin/api-node" <<EOF
#!/bin/sh
node="\$(kubectl -n $NS get pod -l app.kubernetes.io/component=api --field-selector=status.phase=Running -o jsonpath='{.items[0].spec.nodeName}')"
[ -n "\$node" ] || exit 1
probe="\$(kubectl -n $PROBE_NS get pod -l app=probe --field-selector "spec.nodeName=\$node" -o jsonpath='{.items[0].metadata.name}')"
[ -n "\$probe" ] || exit 1
exec kubectl -n $PROBE_NS exec "\$probe" -- chroot /host sh -c 'API="\$(pgrep -o -f "boxfork-operator [a]pi")" && [ -n "\$API" ] && '"\$1"
EOF
# api-ss <arguments of ss>: ss in the network of the API pod.
cat >"$T/bin/api-ss" <<'EOF'
#!/bin/sh
q=""
for a in "$@"; do q="$q '$(printf %s "$a" | sed "s/'/'\\''/g")'"; done
exec api-node "nsenter -t \$API -n ss$q"
EOF
# api-kill: SIGKILL to the process of the API service, as a crash. The
# kubelet starts the container again in the same pod.
cat >"$T/bin/api-kill" <<'EOF'
#!/bin/sh
exec api-node 'kill -9 $API'
EOF
chmod +x "$T/bin/api-node" "$T/bin/api-ss" "$T/bin/api-kill"
# The restart of shell.sh: a rollout of the API service, which the
# strategy Recreate makes a stop and then a start, as a restart of a daemon.
cat >"$T/bin/restart" <<EOF
#!/bin/sh
kubectl -n $NS rollout restart deploy/$RELEASE-api && kubectl -n $NS rollout status deploy/$RELEASE-api --timeout=5m
EOF
chmod +x "$T/bin/restart"
$ENGINE rm -f "$CLIENT" >/dev/null 2>&1
$ENGINE run -d --name "$CLIENT" --network kind \
	-v "$PWD:/src:ro" -v "$T/bin:/opt/proof:ro" docker.io/library/alpine:3.22 sleep 86400 >/dev/null || exit 1
$ENGINE exec "$CLIENT" apk add -q python3 curl >/dev/null || { echo "the client's tools did not install"; exit 1; }
# The image of the probes comes from this machine, as the client's did.
$ENGINE save -o "$T/alpine.tar" docker.io/library/alpine:3.22 >/dev/null 2>&1 &&
	kind load image-archive --name "$CLUSTER" "$T/alpine.tar" >/dev/null 2>&1 || { echo "the image of the probes did not load into the nodes"; exit 1; }
kubectl apply -f - >/dev/null <<EOF || { bad "the probes could not be made"; exit 1; }
apiVersion: v1
kind: Namespace
metadata:
  name: $PROBE_NS
---
apiVersion: apps/v1
kind: DaemonSet
metadata:
  name: probe
  namespace: $PROBE_NS
spec:
  selector:
    matchLabels: {app: probe}
  template:
    metadata:
      labels: {app: probe}
    spec:
      hostPID: true
      tolerations: [{operator: Exists}]
      terminationGracePeriodSeconds: 1
      containers:
        - name: probe
          image: docker.io/library/alpine:3.22
          imagePullPolicy: IfNotPresent
          command: [sleep, "86400"]
          securityContext: {privileged: true}
          volumeMounts: [{name: host, mountPath: /host}]
      volumes: [{name: host, hostPath: {path: /}}]
EOF
kubectl -n "$PROBE_NS" rollout status daemonset/probe --timeout=3m >/dev/null 2>&1 || { bad "the probes do not run on each node"; exit 1; }
in_client() { $ENGINE exec -e PATH=/opt/proof:/usr/sbin:/usr/bin:/sbin:/bin -e KUBECONFIG=/opt/proof/kubeconfig "$@"; }
if in_client "$CLIENT" curl -fsS "$URL/v1/health" >/dev/null; then
	pass "the client reaches the API service at $URL"
else
	bad "the client does not reach the API service at $URL"
	exit 1
fi

echo "== b. the exec policy holds the API service to the pods of sandboxes"
# A kubeconfig with the token of the API service's account and nothing
# else of the cluster's administrator.
server="$(kubectl config view --raw --minify -o jsonpath='{.clusters[0].cluster.server}')"
kubectl config view --raw --minify -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d >"$T/ca.crt"
token="$(kc create token "$RELEASE-api" --duration=1h)"
as_api() { kubectl --kubeconfig /dev/null --server "$server" --certificate-authority "$T/ca.crt" --token "$token" "$@"; }
kc apply -f - >/dev/null <<'EOF'
apiVersion: boxfork.dev/v1alpha1
kind: Sandbox
metadata:
  name: proof-sessions-kubectl
spec:
  image: ubuntu:24.04
EOF
kc wait sandbox/proof-sessions-kubectl --for=jsonpath='{.status.phase}'=Running --timeout=3m >/dev/null 2>&1 ||
	bad "the Sandbox made with kubectl does not run"
made="$(in_client -e BOXFORK_URL="$URL" -e BOXFORK_API_KEY="$KEY" "$CLIENT" boxfork create --timeout 10m 2>"$T/err")"
[ -n "$made" ] || bad "a sandbox through the API: $(cat "$T/err")"
made_pod="$(kc get sandboxes -o jsonpath='{range .items[*]}{.status.podName}{" "}{.spec.labels.boxfork\.id}{"\n"}{end}' | awk -v id="$made" '$2 == id { print $1 }')"
# The list of the operator holds a new pod some time after the pod is made.
k=0
until kc get sandboxpodset "$RELEASE-sandbox-pods" -o jsonpath='{.spec.pods}' 2>/dev/null | grep -q proof-sessions-kubectl; do
	k=$((k + 1))
	[ "$k" -lt 30 ] || break
	sleep 1
done
for target in "sandbox $made_pod:$NS:$made_pod" "kubectl proof-sessions-kubectl:$NS:proof-sessions-kubectl"; do
	what="${target%%:*}"
	rest="${target#*:}"
	ns="${rest%%:*}"
	pod="${rest#*:}"
	if out="$(as_api -n "$ns" exec "$pod" -c sandbox -- true 2>&1)"; then
		pass "the API service's account runs a process in the pod of the $what"
	else
		bad "the API service's account is refused the pod of the $what: $out"
	fi
done
system="$NS-$RELEASE-system"
operator_pod="$(kc get pod -l app.kubernetes.io/component=operator -o jsonpath='{.items[0].metadata.name}')"
api_pod="$(kc get pod -l app.kubernetes.io/component=api -o jsonpath='{.items[0].metadata.name}')"
agent_pod="$(kubectl -n "$system" get pod -l app.kubernetes.io/component=agent -o jsonpath='{.items[0].metadata.name}' 2>/dev/null)"
registry_pod="$(kubectl -n "$system" get pod -l app.kubernetes.io/component=registry -o jsonpath='{.items[0].metadata.name}' 2>/dev/null)"
for target in "operator:$NS:$operator_pod" "API service:$NS:$api_pod" "node agent:$system:$agent_pod" "registry:$system:$registry_pod"; do
	what="${target%%:*}"
	rest="${target#*:}"
	ns="${rest%%:*}"
	pod="${rest#*:}"
	if [ -z "$pod" ]; then
		bad "no pod of the $what to try"
		continue
	fi
	out="$(as_api -n "$ns" exec "$pod" -- true 2>&1)"
	case "$out" in
	*ValidatingAdmissionPolicy*) pass "the API server refuses the API service an exec into the $what ($pod), by the exec policy" ;;
	*forbidden*) pass "the API server refuses the API service an exec into the $what ($pod), by its rights: $(echo "$out" | head -n 1 | cut -c1-160)" ;;
	*) bad "an exec of the API service into the $what ($pod) was not refused: $out" ;;
	esac
done
kc delete sandbox proof-sessions-kubectl --wait=false >/dev/null 2>&1
in_client -e BOXFORK_URL="$URL" -e BOXFORK_API_KEY="$KEY" "$CLIENT" boxfork kill "$made" >/dev/null 2>&1

proof() {
	in_client -e URL="$URL" -e KEY="$KEY" -e PLATFORM=kubernetes -e NS="$NS" -e ISOLATION=gvisor \
		-e BOXFORK=/opt/proof/boxfork "$@"
}
if [ -z "$ONLY" ] || [ "$ONLY" = ports ]; then
	echo "== c. scripts/proof/ports.sh on Kubernetes"
	conns="api-ss -tn state established 'dport = :443 or dport = :6443'"
	proof -e API_CONNS="$conns" -e API_DEPLOY="$RELEASE-api" "$CLIENT" sh /src/scripts/proof/ports.sh 2>&1 | tee "$T/ports" | sed 's/^/      /'
	n="$(grep -c '^FAIL' "$T/ports")"
	if grep -q '^== done, 0 failed' "$T/ports"; then pass "ports.sh: $(grep -c '^PASS' "$T/ports") checks passed"; else bad "ports.sh: $n checks failed"; fi
fi
if [ -z "$ONLY" ] || [ "$ONLY" = shell ]; then
	echo "== d. scripts/proof/shell.sh on Kubernetes"
	# The connections of the API service's own port, from the network of
	# its pod, on the node where the pod runs at the time.
	sockets="api-ss -tno state established 'sport = :7070'"
	conns="api-ss -tn state established 'dport = :443 or dport = :6443'"
	proof -e RESTART=/opt/proof/restart -e KILL_API=api-kill -e SOCKETS="$sockets" -e API_CONNS="$conns" -e API_DEPLOY="$RELEASE-api" "$CLIENT" sh /src/scripts/proof/shell.sh 2>&1 | tee "$T/shell" | sed 's/^/      /'
	n="$(grep -c '^FAIL' "$T/shell")"
	if grep -q '^== done, 0 failed' "$T/shell"; then pass "shell.sh: $(grep -c '^PASS' "$T/shell") checks passed"; else bad "shell.sh: $n checks failed"; fi
fi

echo "== done, $FAILS failed"
[ "$FAILS" = 0 ] || exit 1
