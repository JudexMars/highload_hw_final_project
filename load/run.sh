#!/usr/bin/env bash
# Run from the repository root on the machine that hosts Minikube.
set -euo pipefail
rate=${1:-500}
duration=${2:-300}
node=$(minikube -p "${PROFILE:-final-project}" ip)
mkdir -p evidence
docker run --rm --network host --add-host "pulse.test:$node" \
  -v "$PWD/load:/mnt/load:ro" -v "$PWD/evidence:/results" \
  --user "$(id -u):$(id -g)" -e "TARGET_RPS=$rate" \
  locustio/locust:2.37.10 -f /mnt/load/locustfile.py -H http://pulse.test \
  --headless -u 25 -r 25 -t "${duration}s" --only-summary \
  --csv "/results/load-$rate" --csv-full-history 2>&1 | tee "evidence/load-$rate.log"
