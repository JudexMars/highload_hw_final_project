"""One POST per task. The scheduler spaces out starts, including the first 25 users."""
import itertools
import os
import random
import time

import gevent
from locust import FastHttpUser, events, task

from availability import valid_analysis

rate = float(os.environ.get("TARGET_RPS", 500))
slots = itertools.count()
start = None
rng = random.Random(42)


@events.test_start.add_listener
def reset_schedule(**kwargs):
    global start, slots
    slots = itertools.count()
    start = time.monotonic()


@events.test_stop.add_listener
def report_elapsed(environment, **kwargs):
    elapsed = time.monotonic() - start
    total = environment.stats.total
    print(f"Monotonic duration: {elapsed:.3f} s, requests: {total.num_requests}, "
          f"failures: {total.num_failures}, throughput: {total.num_requests / elapsed:.2f} req/s")


class Sensor(FastHttpUser):
    @task
    def send(self):
        sequence = next(slots)
        deadline = start + sequence / rate
        gevent.sleep(max(0, deadline - time.monotonic()))
        payload = {
            "timestamp": time.time_ns() // 1_000_000,
            "cpu": round(rng.gauss(50, 2), 2),
            "rps": 1400 if sequence % 100 == 0 else round(rng.gauss(500, 20), 2),
        }
        with self.client.post("/analyze", json=payload, catch_response=True) as response:
            if response.status_code != 200:
                response.failure(f"HTTP {response.status_code}")
                return
            try:
                result = response.json()
            except ValueError:
                response.failure("invalid JSON")
                return
            if not valid_analysis(result):
                response.failure("expected analysis on a full window")
            elif any(result.get(key) != value for key, value in payload.items()):
                response.failure("wrong event returned")
