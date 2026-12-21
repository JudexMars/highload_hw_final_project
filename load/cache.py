"""Compare cached and recomputed reads on the same full, stationary window."""
import argparse
import http.client
import json
import statistics
import time
from contextlib import closing
from multiprocessing import Pool

from availability import valid_analysis

ORDER = ("HIT", "BYPASS", "BYPASS", "HIT")


def read(connection, mode):
    path = "/analyze" if mode == "HIT" else "/analyze?cache=off"
    start = time.perf_counter_ns()
    connection.request("GET", path, headers={"Host": "pulse.test"})
    response = connection.getresponse()
    body = response.read()
    elapsed = (time.perf_counter_ns() - start) / 1e6
    if response.status != 200 or not valid_analysis(json.loads(body)):
        raise ValueError(f"Bad analysis response, HTTP {response.status}")
    return body, response.getheader("X-Cache"), elapsed


def counters(connection):
    connection.request("GET", "/metrics")
    response = connection.getresponse()
    assert response.status == 200
    metrics = {}
    for line in response.read().decode().splitlines():
        if line.startswith("analyze_duration_seconds_") and '{method="GET"}' in line:
            key, value = line.split()
            metrics[key.split("{")[0]] = float(value)
    return metrics["analyze_duration_seconds_sum"], metrics["analyze_duration_seconds_count"]


def checked_read(connection, mode, baseline):
    body, state, elapsed = read(connection, mode)
    if body != baseline or state != mode:
        raise ValueError("Cache expired or stream changed")
    return elapsed


def server_times(connection, baseline):
    # Deltas from a single process avoid port-forward latency and scrape interpolation.
    totals = {"HIT": 0.0, "BYPASS": 0.0}
    for mode in ORDER:
        before, count = counters(connection)
        for _ in range(2500):
            checked_read(connection, mode, baseline)
        after, end = counters(connection)
        if end - count != 2500:
            raise ValueError("Another reader used this pod")
        totals[mode] += after - before
    for mode, seconds in totals.items():
        print(f"{mode:6} n=5000 server mean={seconds * 1000 / 5000:.4f} ms")
    print(f"Server latency reduction: {1 - totals['HIT'] / totals['BYPASS']:.2%}")


def sequential_times(connection, baseline):
    times = {"HIT": [], "BYPASS": []}
    for i in range(5100):
        # Reverse the order of every other pair to balance temporal drift.
        for mode in (("HIT", "BYPASS") if i % 2 else ("BYPASS", "HIT")):
            elapsed = checked_read(connection, mode, baseline)
            if i >= 100:
                times[mode].append(elapsed)
    return times


def sample_block(address, mode, baseline):
    with closing(http.client.HTTPConnection(address, timeout=3)) as connection:
        for _ in range(50):
            checked_read(connection, mode, baseline)
        return [checked_read(connection, mode, baseline) for _ in range(625)]


def parallel_times(address, baseline):
    # Compare eight independent readers, one mode per block, two blocks per mode.
    times = {"HIT": [], "BYPASS": []}
    with Pool(8) as clients:
        for mode in ORDER:
            for block in clients.starmap(sample_block, [(address, mode, baseline)] * 8):
                times[mode].extend(block)
    return times


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("address", help="Ingress IP or host:port of a forwarded pod")
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument("--single-pod", action="store_true", help="measure server time on one idle pod")
    modes.add_argument("--parallel", action="store_true", help="measure eight concurrent readers")
    args = parser.parse_args()
    with closing(http.client.HTTPConnection(args.address, timeout=3)) as connection:
        baseline, _, _ = read(connection, "HIT")
        if args.single_pod:
            server_times(connection, baseline)
            return
        if args.parallel:
            times = parallel_times(args.address, baseline)
        else:
            times = sequential_times(connection, baseline)
    for mode, samples in times.items():
        print(f"{mode:6} n={len(samples)} mean={statistics.mean(samples):.4f} ms "
              f"median={statistics.median(samples):.4f} ms p95={statistics.quantiles(samples, n=20)[18]:.4f} ms")
    print(f"Mean latency reduction: {1 - statistics.mean(times['HIT']) / statistics.mean(times['BYPASS']):.2%}")


if __name__ == "__main__":
    main()
