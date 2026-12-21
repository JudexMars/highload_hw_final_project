#!/usr/bin/env bash
# A standalone phase always gets its own directory. suite.sh supplies a shared one.
set -euo pipefail
rate=${1:-500}
duration=${2:-310}
node=$(minikube -p "${PROFILE:-final-project}" ip)
mkdir -p results
out=${3:-$(mktemp -d "$PWD/results/single-XXXXXX")}
if [[ ! "$rate" =~ ^[1-9][0-9]*$ || ! "$duration" =~ ^[1-9][0-9]*$ || -e "$out/load-$rate.log" || -e "$out/COMPLETE" ]]; then
  echo "Expected a new phase, positive integer rate and duration" >&2
  exit 1
fi
if [[ -z ${3:-} ]]; then
  bash load/warmup.sh "$node"
fi
echo "Locust $rate RPS: $out"
docker run --rm --network host --add-host "pulse.test:$node" \
  -e PYTHONPATH=/mnt/load -v "$PWD/load:/mnt/load:ro" -v "$out:/results" \
  --user "$(id -u):$(id -g)" -e "TARGET_RPS=$rate" \
  locustio/locust:2.37.10 -f /mnt/load/locustfile.py -H http://pulse.test \
  --headless -u 25 -r 25 -t "${duration}s" --only-summary \
  --csv "/results/load-$rate" --csv-full-history 2>&1 | tee "$out/load-$rate.log"
