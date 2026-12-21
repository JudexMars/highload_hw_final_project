"""Compare cached and recomputed reads on the same full, stationary window."""
import argparse
import http.client
import json
import statistics
import time

parser = argparse.ArgumentParser()
parser.add_argument("address", help="Ingress IP or host:port of a forwarded pod")
parser.add_argument("--single-pod", action="store_true", help="measure server time on one idle pod")
args = parser.parse_args()
connection = http.client.HTTPConnection(args.address, timeout=3)


def read(mode):
    path = "/analyze" if mode == "HIT" else "/analyze?cache=off"
    start = time.perf_counter_ns()
    connection.request("GET", path, headers={"Host": "pulse.test"})
    response = connection.getresponse()
    body = response.read()
    elapsed = (time.perf_counter_ns() - start) / 1e6
    assert response.status == 200 and json.loads(body)["samples"] == 50
    return body, response.getheader("X-Cache"), elapsed


def counters():
    connection.request("GET", "/metrics")
    response = connection.getresponse()
    assert response.status == 200
    metrics = {}
    for line in response.read().decode().splitlines():
        if line.startswith("analyze_duration_seconds_") and '{method="GET"}' in line:
            key, value = line.split()
            metrics[key.split("{")[0]] = float(value)
    return metrics["analyze_duration_seconds_sum"], metrics["analyze_duration_seconds_count"]


baseline, _, _ = read("HIT")
if args.single_pod:
    # Deltas from a single process avoid port-forward latency and scrape interpolation.
    totals = {"HIT": 0.0, "BYPASS": 0.0}
    for mode in ("HIT", "BYPASS", "BYPASS", "HIT"):
        before, count = counters()
        for _ in range(2500):
            body, state, _ = read(mode)
            assert body == baseline and state == mode
        after, end = counters()
        assert end - count == 2500, "another reader used this pod"
        totals[mode] += after - before
    for mode, seconds in totals.items():
        print(f"{mode:6} n=5000 server mean={seconds * 1000 / 5000:.4f} ms")
    print(f"Server latency reduction: {1 - totals['HIT'] / totals['BYPASS']:.2%}")
    raise SystemExit


times = {"HIT": [], "BYPASS": []}
for i in range(5100):
    # Reverse the order of every other pair to balance temporal drift.
    for mode in (("HIT", "BYPASS") if i % 2 else ("BYPASS", "HIT")):
        body, state, elapsed = read(mode)
        assert body == baseline and state == mode, "cache expired or stream changed"
        if i >= 100:
            times[mode].append(elapsed)
for mode, samples in times.items():
    print(f"{mode:6} n={len(samples)} mean={statistics.mean(samples):.4f} ms "
          f"median={statistics.median(samples):.4f} ms p95={statistics.quantiles(samples, n=20)[18]:.4f} ms")
print(f"Mean latency reduction: {1 - statistics.mean(times['HIT']) / statistics.mean(times['BYPASS']):.2%}")
