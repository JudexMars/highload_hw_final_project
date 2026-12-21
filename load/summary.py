"""Summarize only a completed suite. Never fall back to another run's files."""
import argparse
import csv
import re
import statistics
from pathlib import Path


def run_bounds(directory, *, require_complete=True):
    if require_complete and not (directory / "COMPLETE").is_file():
        raise ValueError(f"{directory} is not a completed load suite")
    start, middle, end = [int((directory / f"{name}.txt").read_text())
                          for name in ("start", "stop500", "stop1100")]
    if not start < middle < end:
        raise ValueError("Invalid phase timestamps")
    return start, end


def summarize(directory, *, require_complete=True):
    run_bounds(directory, require_complete=require_complete)
    durations = []
    output = []
    for rate in (500, 1100):
        log = (directory / f"load-{rate}.log").read_text()
        match = re.search(r"^Monotonic duration: ([\d.]+) s, requests: \d+, failures: \d+, throughput: [\d.]+ req/s$", log, re.M)
        if not match:
            raise ValueError(f"Missing final Locust counters for {rate}")
        durations.append(float(match[1]))
        output.append(match[0])
    with (directory / "availability.csv").open() as stream:
        probes = list(csv.DictReader(stream))
    if not probes or float(probes[-1]["elapsed_s"]) < sum(durations):
        raise ValueError("Probes do not span both load phases")
    times = [float(p["latency_ms"]) for p in probes]
    ok = sum(p["status"] == "200" for p in probes)
    output.append(f"GET /analyze: {ok}/{len(probes)} OK ({ok/len(probes):.2%}), "
                  f"mean {statistics.mean(times):.2f} ms, max {max(times):.2f} ms")
    lines = (directory / "scaling.log").read_text().splitlines()
    if not lines or len(lines) % 3:
        raise ValueError("Incomplete scaling log")
    previous = None
    for stamp, deployment in zip(lines[::3], lines[2::3]):
        ready = deployment.split()[1]
        if ready != previous:
            output.append(f"{stamp}  analyzer  READY {ready}")
            previous = ready
    return "\n".join(output)


def finalize(directory):
    marker = directory / "COMPLETE"
    if marker.exists():
        raise ValueError(f"{directory} has already been finalized")
    summary = summarize(directory, require_complete=False)
    for name in ("cache.log", "parallel-cache.log"):
        if "Mean latency reduction:" not in (directory / name).read_text():
            raise ValueError(f"Incomplete cache benchmark: {name}")
    (directory / "summary.log").write_text(summary + "\n")
    marker.write_text(directory.name + "\n")
    return summary


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("directory", type=Path)
    parser.add_argument("--finalize", action="store_true")
    args = parser.parse_args()
    print(finalize(args.directory) if args.finalize else summarize(args.directory))
