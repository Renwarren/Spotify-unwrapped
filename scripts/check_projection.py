"""Recomputes the projection and the AWS bill from the README's raw measurements.

It shares no code with internal/project, so agreement with `go run ./cmd/project`
means the arithmetic is right, not just that one program repeats itself.
    uv run --no-project python scripts/check_projection.py
"""

import math

GiB, MiB, H = 2**30, 2**20, 3600
MAU, DAYS, SHARE = 788e6, 319, 0.74

# Measurements, as the README states them.
decode = 1e9 / 782e3  # core-s per billion plays
aggregate = 3.5 / 20e6 * 1e9
rollup = (3.7 + 1.2) / 20e6 * 1e9
fans = 0.101 * 12 / 2.27  # core-s per million entries
genre = (0.056 + 0.244) * 12 / 2.27
sketch = 0.129 * 12 / 100e6 * 1e9
entries_per_play = 2.27 / 20
als_rate = 2.3e11 / (26 * 12)
exact_go, exact_blas = 5.3 * 12 / 23081**2, 3.4e-9
ann_build, ann_query = 184 * 12 / 840e3, 0.31e-3

# AWS list prices per vCPU-hour, and the stacks.
X86, ARM, SPOT = (0.0892 / 2, 0.1071 / 2), (0.0725 / 2, 0.1071 / 2), (0.0245 / 2, 0.0456 / 2)
STACKS = [  # name, (cpu, memory-optimised), utilisation, aggregate in RAM?, fans skew, cross-zone share
    ("worst", X86, 1.4 / 8, True, 148, 2 / 3),
    ("typical", ARM, 4.0 / 8, False, 1.8, 2 / 3),
    ("best", SPOT, 0.8, False, 1.8, 0),
]


def run(name: str, per_mau_day: float, eligible_share: float) -> None:
    streams = MAU * per_mau_day * DAYS
    plays = streams / SHARE
    eligible = MAU * eligible_share
    adults = eligible * 0.84
    b = plays / 1e9
    m_entries = plays * entries_per_play / 1e6
    entries = eligible * 41
    flops = 8 * (2 * entries * 64**2 + (eligible + 10e6) * (64**3 / 3 + 64**2))
    ann = (adults * ann_build + adults * ann_query) * math.log(adults) / math.log(840e3)
    core_h = {
        "decode": b * decode / H, "ram": b * aggregate / H, "roll": b * rollup / H,
        "fans": m_entries * fans / H, "genre": m_entries * genre / H, "hll": b * sketch / H,
        "als": flops / als_rate / H, "graph": ann / H,
        "blas": adults**2 * exact_blas / H, "loop": adults**2 * exact_go / H,
    }
    moved_tb = {"ram": streams * 20 / 1e12, "roll": streams * 20 / 1e12}
    shuffled = plays * entries_per_play * 16 / 1e12  # fans and genres each move this
    print(f"\n{name}: {streams:.4g} streams, {plays:.4g} plays, {eligible:.4g} eligible")
    print("  core-hours: " + ", ".join(f"{k} {v:.4g}" for k, v in core_h.items()))
    for label, stack in (("no twin", None), ("graph", "graph"), ("exact BLAS", "blas"), ("exact Go", "loop")):
        row = []
        for sname, (cpu, mem), util, in_ram, skew, cross in STACKS:
            agg = "ram" if in_ram else "roll"
            dollars = 0.0
            for k in ("decode", agg, "fans", "genre", "hll", "als", *([stack] if stack else [])):
                price = mem if k == "ram" else cpu
                dollars += core_h[k] / util * (skew if k == "fans" else 1) * price
            dollars += (moved_tb[agg] + 2 * shuffled) * 1000 * cross * 0.02
            row.append(f"{sname} ${dollars:,.4g}")
        print(f"  {label:11s} " + "   ".join(row))


run("floor", 5, 342e6 / MAU)
run("central", 10, 0.6)
run("heavy", 14, 0.8)
