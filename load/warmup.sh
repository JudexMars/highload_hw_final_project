#!/usr/bin/env bash
set -euo pipefail
node=$1
for i in {1..51}; do
  curl -fsS --max-time 5 -H 'Host: pulse.test' -H 'Content-Type: application/json' \
    -d "{\"timestamp\":$(date +%s)000,\"cpu\":50,\"rps\":500}" "http://$node/analyze" > /dev/null
done
