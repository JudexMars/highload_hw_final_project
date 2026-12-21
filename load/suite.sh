#!/usr/bin/env bash
set -euo pipefail
profile=${PROFILE:-final-project}
node=$(minikube -p "$profile" ip)
k=(kubectl --context "$profile" -n highload)
mkdir -p results
out=$(mktemp -d "$PWD/results/$(date -u +%Y%m%dT%H%M%SZ)-XXXXXX")
echo "Run directory: $out"

# Prime the full window before starting GET probes.
bash load/warmup.sh "$node"

monitor() {
  while [[ ! -e "$out/stop1100.txt" ]]; do
    date -u +%FT%TZ
    "${k[@]}" get hpa analyzer --no-headers
    "${k[@]}" get deploy analyzer --no-headers
    sleep 10
  done
}

date +%s > "$out/start.txt"
monitor > "$out/scaling.log" &
monitor_pid=$!
python3 load/availability.py "$node" "$out" > "$out/availability.csv" &
probe_pid=$!
trap 'kill "$monitor_pid" "$probe_pid" 2>/dev/null || true' EXIT
until [[ -s "$out/availability.csv" ]]; do
  kill -0 "$probe_pid"
  sleep 0.1
done
bash load/run.sh 500 310 "$out"
date +%s > "$out/stop500.txt"
bash load/run.sh 1100 95 "$out"
date +%s > "$out/stop1100.txt"
wait "$probe_pid"
wait "$monitor_pid"
trap - EXIT
python3 load/cache.py "$node" | tee "$out/cache.log"
python3 load/cache.py "$node" --parallel | tee "$out/parallel-cache.log"
python3 load/summary.py "$out" --finalize
echo "Complete: $out"
