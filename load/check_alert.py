"""Exercise the actual rule and Alertmanager with no other writers on the lab."""
import datetime
import http.client
import json
import sys
import time
from urllib.parse import urlencode
from urllib.request import urlopen


def get_json(url):
    with urlopen(url, timeout=5) as response:
        return json.load(response)


def query(expression):
    response = get_json("http://127.0.0.1:19090/api/v1/query?" + urlencode({"query": expression}))
    return float(response["data"]["result"][0]["value"][1])


def rule_state():
    groups = get_json("http://127.0.0.1:19090/api/v1/rules")["data"]["groups"]
    rule = next(rule for group in groups for rule in group["rules"] if rule["name"] == "AnomalyBurst")
    if rule["health"] != "ok":
        raise RuntimeError(rule.get("lastError", "rule failed"))
    return rule["state"]


def received():
    alerts = get_json("http://127.0.0.1:19093/api/v2/alerts")
    return any(alert["labels"].get("alertname") == "AnomalyBurst" and
               alert["status"]["state"] == "active" for alert in alerts)


def submit(host, cpu):
    conn = http.client.HTTPConnection(host, timeout=5)
    payload = dict(timestamp=time.time_ns() // 1_000_000, cpu=cpu, rps=500)
    try:
        conn.request("POST", "/analyze", json.dumps(payload),
                     {"Host": "pulse.test", "Content-Type": "application/json"})
        response = conn.getresponse()
        if response.status != 200:
            raise RuntimeError(f"HTTP {response.status}")
        return json.loads(response.read())["anomaly"]
    finally:
        conn.close()


def check(label, expected, firing):
    deadline = time.monotonic() + 100
    while time.monotonic() < deadline:
        increase = query("sum(increase(analyze_anomalies_total[1m]))")
        state = rule_state()
        active = received()
        if expected <= increase < expected + 1 and active == firing and state == ("firing" if firing else "inactive"):
            now = datetime.datetime.now(datetime.timezone.utc).strftime("%H:%M:%SZ")
            print(f"{now}  {label:9}  increase={increase:.3f}  rule={state:8}  receiver={active}", flush=True)
            return
        time.sleep(2)
    raise RuntimeError(f"{label}: increase={increase}, rule={state}, receiver={active}")


def main(host):
    for _ in range(51):
        submit(host, 50)
    # Let the warmup and every previous spike leave the one-minute window.
    time.sleep(70)
    check("baseline", 0, False)
    for _ in range(5):
        if not submit(host, 90):
            raise RuntimeError("missed spike")
    time.sleep(12)
    check("5 spikes", 5, False)
    if not submit(host, 90):
        raise RuntimeError("missed sixth spike")
    check("6 spikes", 6, True)
    check("recovery", 0, False)


if __name__ == "__main__":
    main(sys.argv[1])
