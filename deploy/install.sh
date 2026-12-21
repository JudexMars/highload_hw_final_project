#!/usr/bin/env bash
# Run in the repository root with a local Minikube Docker driver.
set -euo pipefail
profile=${PROFILE:-final-project}
namespace=highload
k=(kubectl --context "$profile" -n "$namespace")
h=(helm --kube-context "$profile" -n "$namespace")

# A local directory with the three pinned charts also works without Helm registries.
chart() {
  if [[ -n ${CHART_DIR:-} ]]; then
    printf '%s/%s-%s.tgz' "$CHART_DIR" "${1##*/}" "$2"
  else
    printf '%s' "$1"
  fi
}
prom_args=()
board_args=()
if [[ -n ${MONITOR_NODE:-} ]]; then
  prom_args=(--set "server.nodeSelector.kubernetes\\.io/hostname=$MONITOR_NODE"
             --set server.strategy.type=RollingUpdate)
  board_args=(--set "nodeSelector.kubernetes\\.io/hostname=$MONITOR_NODE")
fi

minikube -p "$profile" status
docker build -t analyzer:lab .
minikube -p "$profile" image load analyzer:lab --daemon --overwrite
kubectl --context "$profile" create namespace "$namespace" --dry-run=client -o yaml |
  kubectl --context "$profile" apply -f -

"${k[@]}" apply -f deploy/discovery.yaml
"${k[@]}" create configmap pulse-boards --from-file=deploy/dashboards --dry-run=client -o yaml |
  "${k[@]}" apply -f -

"${h[@]}" upgrade --install redis "$(chart oci://registry-1.docker.io/bitnamicharts/redis 28.3.20)" \
  --version 28.3.20 -f deploy/redis.yaml --hide-notes
"${h[@]}" upgrade --install pulse "$(chart prometheus-community/prometheus 31.0.2)" \
  --version 31.0.2 -f deploy/prometheus.yaml --hide-notes "${prom_args[@]}"
"${h[@]}" upgrade --install board "$(chart grafana/grafana 8.15.0)" \
  --version 8.15.0 -f deploy/grafana.yaml --hide-notes "${board_args[@]}"

"${k[@]}" rollout status deployment/redis-master --timeout=10m
existing=$("${k[@]}" get deployment analyzer --ignore-not-found -o name)
"${k[@]}" apply -f deploy/analyzer.yaml
if [[ -n "$existing" ]]; then
  # The same tag may refer to a new binary on repeat deployments.
  "${k[@]}" rollout restart deployment/analyzer
fi
for app in analyzer board-grafana pulse-prometheus-server; do
  "${k[@]}" rollout status "deployment/$app" --timeout=10m
done
"${k[@]}" rollout status statefulset/pulse-alertmanager --timeout=10m
"${k[@]}" get pods,ingress,hpa
