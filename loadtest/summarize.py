"""Print the k6 summaries written by run.sh side by side."""

import json
import sys
from pathlib import Path

directory = Path(sys.argv[1] if len(sys.argv) > 1 else "data/loadtest")
runs = ["cold", "warm", "prewarmed"]
metric = "http_req_duration{name:wrapped}"

print(f"{'run':<10} {'req/s':>7} {'dropped':>8} {'median':>8} {'p95':>8} {'p99':>8} {'max':>8} {'failed':>7}")
for run in runs:
    path = directory / f"summary-{run}.json"
    if not path.exists():
        continue
    m = json.loads(path.read_text())["metrics"]
    d = m[metric]
    print(
        f"{run:<10} {m['http_reqs']['rate']:7.0f} {m.get('dropped_iterations', {}).get('count', 0):8.0f}"
        f" {d['med']:6.1f}ms {d['p(95)']:6.1f}ms {d['p(99)']:6.1f}ms {d['max']:6.0f}ms"
        f" {m['http_req_failed']['value'] * 100:6.2f}%"
    )
