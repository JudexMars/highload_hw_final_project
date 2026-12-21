"""Print final Locust counters, probe results and Deployment transitions."""
from pathlib import Path
import csv
import statistics

directory = Path("evidence")
for rate in (500, 1100):
    log = (directory / f"load-{rate}.log").read_text().splitlines()
    print(next(line for line in log if line.startswith("Monotonic duration:")))
with (directory / "availability.csv").open() as stream:
    probes = list(csv.DictReader(stream))
times = [float(p["latency_ms"]) for p in probes]
ok = sum(p["status"] == "200" for p in probes)
print(f"GET /analyze: {ok}/{len(probes)} OK ({ok/len(probes):.2%}), "
      f"mean {statistics.mean(times):.2f} ms, max {max(times):.2f} ms")
lines = (directory / "scaling.log").read_text().splitlines()
last = None
for stamp, deployment in zip(lines[::3], lines[2::3]):
    ready = deployment.split()[1]
    if ready != last:
        print(f"{stamp}  analyzer  READY {ready}")
        last = ready
