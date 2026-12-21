#!/usr/bin/env bash
# Prime the 50-sample window before starting the probes.
set -euo pipefail
profile=${PROFILE:-final-project}
node=$(minikube -p "$profile" ip)
k=(kubectl --context "$profile" -n highload)
mkdir -p evidence
for i in {1..51}; do
  curl -fsS -H 'Host: pulse.test' -H 'Content-Type: application/json' \
    -d "{\"timestamp\":$(date +%s)000,\"cpu\":50,\"rps\":500}" "http://$node/analyze" > /dev/null
done

monitor() {
  while true; do
    date -u +%FT%TZ
    "${k[@]}" get hpa analyzer --no-headers
    "${k[@]}" get deploy analyzer --no-headers
    sleep 10
  done
}

date +%s > evidence/start.txt
monitor > evidence/scaling.log &
monitor_pid=$!
python3 load/availability.py "$node" 400 > evidence/availability.csv &
probe_pid=$!
trap 'kill "$monitor_pid" "$probe_pid" 2>/dev/null || true' EXIT
bash load/run.sh 500 310
date +%s > evidence/stop500.txt
bash load/run.sh 1100 95
date +%s > evidence/stop1100.txt
wait "$probe_pid"
kill "$monitor_pid"
trap - EXIT
python3 load/cache.py "$node" | tee evidence/cache.log
