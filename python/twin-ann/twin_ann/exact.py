"""Exact nearest twin by brute force: the true answer that approximate indexes
are measured against."""

import argparse
import time

import numpy as np

from twin_ann.embeddings import ADULT, Embeddings, load


def exact_twins(emb: Embeddings, queries: np.ndarray, block: int | None = None) -> tuple[np.ndarray, np.ndarray]:
    """For each query row, the most similar adult in another country.

    Returns (neighbour row, cosine similarity), or row -1 with similarity -inf
    when nobody qualifies.
    """
    adult = emb.age >= ADULT
    if block is None:
        # Keep the block of similarities near 200 MB, however many listeners there are.
        block = max(1, min(512, 50_000_000 // len(emb.vectors)))
    neighbours = np.empty(len(queries), dtype=np.int64)
    similarity = np.empty(len(queries), dtype=np.float32)
    for lo in range(0, len(queries), block):
        rows = queries[lo : lo + block]
        sims = emb.vectors[rows] @ emb.vectors.T
        # Rule out the same country (which includes the listener) and minors.
        sims[emb.country[rows][:, None] == emb.country[None, :]] = -np.inf
        sims[:, ~adult] = -np.inf
        best = sims.argmax(axis=1)
        neighbours[lo : lo + len(rows)] = best
        similarity[lo : lo + len(rows)] = sims[np.arange(len(rows)), best]
    neighbours[~np.isfinite(similarity)] = -1
    return neighbours, similarity


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", help="folder written by cmd/embed")
    parser.add_argument("--queries", type=int, default=2000)
    parser.add_argument("--seed", type=int, default=1)
    args = parser.parse_args()

    emb = load(args.directory)
    rng = np.random.default_rng(args.seed)
    adults = emb.adults
    queries = rng.choice(adults, size=min(args.queries, len(adults)), replace=False)

    start = time.perf_counter()
    neighbours, similarity = exact_twins(emb, queries)
    elapsed = time.perf_counter() - start
    found = neighbours >= 0

    same_taste = (emb.taste[queries[found]] == emb.taste[neighbours[found]]).mean()
    groups = np.bincount(emb.taste[adults]) / len(adults)
    print(f"{len(emb.vectors)} listeners ({len(adults)} adults), {emb.vectors.shape[1]} numbers each")
    print(f"{len(queries)} queries in {elapsed:.2f} s ({len(queries) / elapsed:.0f} per second)")
    print(f"mean cosine to the nearest twin: {similarity[found].mean():.3f}")
    print(f"twins sharing a main taste group: {same_taste:.1%} (two random listeners: {(groups**2).sum():.1%})")


if __name__ == "__main__":
    main()
