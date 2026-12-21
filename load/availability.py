"""Sample a GET through the same Ingress each second while Locust is running."""
import http.client
import json
import sys
import time

duration = int(sys.argv[2])
start = time.monotonic()
print("elapsed_s,status,latency_ms", flush=True)
for second in range(duration):
    time.sleep(max(0, start + second - time.monotonic()))
    client = http.client.HTTPConnection(sys.argv[1], timeout=0.9)
    before = time.monotonic()
    try:
        client.request("GET", "/analyze", headers={"Host": "pulse.test"})
        response = client.getresponse()
        body = response.read()
        status = response.status
        if status == 200 and "anomaly" not in json.loads(body):
            status = "invalid"
    except (OSError, ValueError, http.client.HTTPException) as exc:
        status = type(exc).__name__
    finally:
        client.close()
    print(f"{before - start:.3f},{status},{(time.monotonic() - before)*1000:.3f}", flush=True)
