#!/bin/sh
# The seam test of #113 on a local kind cluster. Use: kind/seam.sh WORK
# WORK is a new directory outside the checkout. The script makes one kind
# cluster with its own kubeconfig in WORK, and it deletes the cluster at the
# end. It does not change the kubeconfig of the user.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
work=${1:?Give a new work directory outside the checkout.}
if [ -e "$work" ]; then
  echo "The work directory $work exists. Give a new directory." >&2
  exit 2
fi
mkdir -p "$work"
work=$(cd "$work" && pwd)
. "$here/pins.env"

for tool in docker kind kubectl helm go openssl; do
  command -v "$tool" >/dev/null || { echo "The seam test needs $tool." >&2; exit 2; }
done
case "$(kind version)" in
  "kind $KIND_VERSION "*) ;;
  *) echo "The seam test needs kind $KIND_VERSION, not: $(kind version)" >&2; exit 2 ;;
esac

cluster=entelos-agent-step
export KUBECONFIG="$work/kubeconfig"
cleanup() {
  status=$?
  if [ "$status" -ne 0 ]; then
    kind export logs "$work/cluster-logs" --name "$cluster" >>"$work/kind.log" 2>&1 || true
  fi
  if [ "${KEEP_CLUSTER:-0}" != 1 ]; then
    kind delete cluster --name "$cluster" --kubeconfig "$KUBECONFIG" >>"$work/kind.log" 2>&1 || true
  fi
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# KIND_API_PORT fixes the host port of the API server. It is optional.
if [ -n "${KIND_API_PORT:-}" ]; then
  printf 'kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\nnetworking:\n  apiServerAddress: 127.0.0.1\n  apiServerPort: %s\n' "$KIND_API_PORT" >"$work/kind.yaml"
  set -- --config "$work/kind.yaml"
else
  set --
fi
kind create cluster --name "$cluster" --image "$KIND_NODE_IMAGE" --kubeconfig "$KUBECONFIG" --retain --wait 180s ${1+"$@"} >"$work/kind.log" 2>&1
kubectl wait --for=condition=Ready node --all --timeout=120s >>"$work/kind.log" 2>&1

kubectl create namespace koodam-system >>"$work/install.log" 2>&1
printf 'sk-%s' "$(openssl rand -hex 32)" | kubectl -n koodam-system create secret generic koodam-gateway --from-file=master-key=/dev/stdin >>"$work/install.log" 2>&1
# The digests select the chart and the koodam image. The version is a check only.
koodam_image="$KOODAM_IMAGE:$KOODAM_VERSION@$KOODAM_IMAGE_DIGEST"
helm install koodam "$KOODAM_CHART@$KOODAM_CHART_DIGEST" -n koodam-system -f "$here/values.yaml" \
  --set-string image.tag="$KOODAM_VERSION@$KOODAM_IMAGE_DIGEST" --wait --timeout 10m >>"$work/install.log" 2>&1
helm list -n koodam-system -o json >"$work/helm-release.json" 2>>"$work/install.log"
grep -q "\"app_version\":\"$KOODAM_VERSION\"" "$work/helm-release.json" || { echo "The chart is not koodam $KOODAM_VERSION." >&2; exit 1; }
kubectl -n koodam-system rollout status deployment --timeout=5m >>"$work/install.log" 2>&1
# The controller must run the pinned image, and the Agent CRD must have the run identity.
kubectl -n koodam-system get deployment -o jsonpath='{range .items[*]}{range .spec.template.spec.containers[*]}{.image}{"\n"}{end}{end}' >"$work/images.txt" 2>>"$work/install.log"
grep -qx "$koodam_image" "$work/images.txt" || { echo "No deployment runs $koodam_image." >&2; exit 1; }
kubectl get crd agents.core.koodam.dev -o json 2>>"$work/install.log" | grep -q '"runID"' || { echo "The Agent CRD has no status.runID." >&2; exit 1; }
kubectl create namespace entelos-steps >>"$work/install.log" 2>&1

cd "$here/.."
ENTELOS_KIND_KUBECONFIG="$KUBECONFIG" ENTELOS_KIND_NAMESPACE=entelos-steps ENTELOS_AGENT_IMAGE="$AGENT_IMAGE" \
  go test -mod=readonly -count=1 -v -run '^TestKind' . 2>&1 | tee "$work/seam.log"
grep -q '^--- PASS: TestKindSeam ' "$work/seam.log" && grep -q '^--- PASS: TestKindFailedRun ' "$work/seam.log" &&
  grep -q '^--- PASS: TestKindBudgetStop ' "$work/seam.log" && grep -q '^ok ' "$work/seam.log" ||
  { echo "The seam test failed. The log is $work/seam.log." >&2; exit 1; }
kubectl -n entelos-steps get agents.v1beta1.core.koodam.dev -o json >"$work/agents.json"
# The field manager kubectl-create records the API version of each create
# of the adapter. Each create must use v1beta1.
kubectl -n entelos-steps get agents.v1beta1.core.koodam.dev --show-managed-fields \
  -o jsonpath='{range .items[*]}{range .metadata.managedFields[*]}{.manager} {.apiVersion}{"\n"}{end}{end}' >"$work/agent-writes.txt"
grep -q '^kubectl-create core.koodam.dev/v1beta1$' "$work/agent-writes.txt" &&
  ! grep '^kubectl-create ' "$work/agent-writes.txt" | grep -qv ' core.koodam.dev/v1beta1$' ||
  { echo "An Agent create did not use core.koodam.dev/v1beta1. See $work/agent-writes.txt." >&2; exit 1; }
echo "The seam test passed with koodam $KOODAM_VERSION ($KOODAM_COMMIT). The log is $work/seam.log."
