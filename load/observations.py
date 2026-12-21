"""Export the same 30-second signal windows used on the Grafana dashboards."""
import csv
import datetime
import json
import sys
import urllib.parse
import urllib.request

queries = {
    "writes_per_s": 'sum(rate(analyze_requests_total{method="POST",code="200"}[30s]))',
    "p95_seconds": 'histogram_quantile(0.95,sum by (le)(rate(analyze_duration_seconds_bucket{method="POST"}[30s])))',
    "ready_targets": 'sum(up{job="analyzer"})',
    "anomalies_per_s": "sum(rate(analyze_anomalies_total[30s]))",
    "alert_firing": 'sum(ALERTS{alertname="AnomalyBurst",alertstate="firing"})',
}
rows = {}
for name, query in queries.items():
    params = urllib.parse.urlencode(dict(query=query, start=sys.argv[1], end=sys.argv[2], step=5))
    with urllib.request.urlopen("http://127.0.0.1:19090/api/v1/query_range?" + params, timeout=10) as response:
        series = json.load(response)["data"]["result"]
    for item in series:
        for stamp, value in item["values"]:
            rows.setdefault(stamp, {})[name] = value

writer = csv.DictWriter(sys.stdout, fieldnames=["utc", *queries])
writer.writeheader()
for stamp, row in sorted(rows.items()):
    writer.writerow(dict(utc=datetime.datetime.fromtimestamp(stamp, datetime.timezone.utc).isoformat(), **row))
