"""Cost of the exact twin search done as blocked matrix products, on one thread.

The projection in internal/project prices the search with this rate, because a
scalar loop would overstate what doing it exactly costs.
"""

import argparse
import os
import time

# Must be set before numpy loads, or the product uses every core and the
# result is not a per-core cost.
for name in ("OPENBLAS_NUM_THREADS", "OMP_NUM_THREADS", "MKL_NUM_THREADS"):
    os.environ.setdefault(name, "1")

import numpy as np  # noqa: E402


def seconds_per_pair(listeners: int, dims: int = 64, block: int = 2048, seed: int = 1) -> float:
    rng = np.random.default_rng(seed)
    x = rng.standard_normal((listeners, dims), dtype=np.float32)
    x /= np.linalg.norm(x, axis=1, keepdims=True)
    start = time.perf_counter()
    for lo in range(0, listeners, block):
        sims = x[lo : lo + block] @ x.T
        sims[np.arange(len(sims)), np.arange(lo, lo + len(sims))] = -np.inf
        sims.argmax(axis=1)
    return (time.perf_counter() - start) / listeners**2


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--listeners", type=int, default=23_081)
    args = parser.parse_args()
    rate = seconds_per_pair(args.listeners)
    print(f"{args.listeners} listeners: {rate:.3e} core-seconds per pair")


if __name__ == "__main__":
    main()
