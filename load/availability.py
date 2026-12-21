"""Probe the same Ingress once a second, through the end of the last phase."""
import http.client
import json
import math
import sys
import time
from pathlib import Path


def valid_analysis(data):
    if not isinstance(data, dict) or type(data.get("anomaly")) is not bool:
        return False
    if type(data.get("timestamp")) is not int or data["timestamp"] <= 0:
        return False
    if type(data.get("samples")) is not int or data["samples"] != 50:
        return False
    for field in ("cpu", "rps", "forecast_cpu", "forecast_rps"):
        value = data.get(field)
        limit = 100 if field.endswith("cpu") else 1e12
        if type(value) not in (int, float) or not 0 <= value <= limit or not math.isfinite(value):
            return False
    return True


def probe(address):
    client = http.client.HTTPConnection(address, timeout=0.9)
    try:
        client.request("GET", "/analyze", headers={"Host": "pulse.test"})
        response = client.getresponse()
        body = response.read()
        if response.status == 200 and not valid_analysis(json.loads(body)):
            return "invalid"
        return response.status
    except (OSError, ValueError, http.client.HTTPException) as exc:
        return type(exc).__name__
    finally:
        client.close()


def monitor(address, directory):
    start = time.monotonic()
    print("elapsed_s,status,latency_ms", flush=True)
    second = 0
    while True:
        time.sleep(max(0, start + second - time.monotonic()))
        last = (directory / "stop1100.txt").exists()
        before = time.monotonic()
        status = probe(address)
        print(f"{before - start:.3f},{status},{(time.monotonic() - before)*1000:.3f}", flush=True)
        if last:
            return
        second += 1


if __name__ == "__main__":
    monitor(sys.argv[1], Path(sys.argv[2]))
