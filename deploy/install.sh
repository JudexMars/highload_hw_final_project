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

# ConfigMap reload sidecars are disabled. Roll pods when their inputs change.
config_hash() {
  sha256sum "$@" | sha256sum | cut -d' ' -f1
}
prom_args+=(--set-string "server.podAnnotations.configHash=$(config_hash deploy/prometheus.yaml)")
board_args+=(--set-string "podAnnotations.configHash=$(config_hash deploy/grafana.yaml deploy/dashboards/*.json)")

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
if [[ -n "$existing" ]]; then
  # The old image may have cached an answer with different threshold logic.
  # rollout status omits terminating pods. A draining GET can still fill the cache.
  deadline=$((SECONDS + 90))
  while true; do
    draining=$("${k[@]}" get pods -l app=analyzer --request-timeout=5s -o jsonpath='{.items[*].metadata.deletionTimestamp}')
    [[ -z "$draining" ]] && break
    if (( SECONDS >= deadline )); then
      echo 'Analyzer pods are still terminating, cache invalidation postponed' >&2
      exit 1
    fi
    sleep 1
  done
  "${k[@]}" exec deploy/redis-master -- redis-cli DEL highload:latest
fi
"${k[@]}" get pods,ingress,hpa
