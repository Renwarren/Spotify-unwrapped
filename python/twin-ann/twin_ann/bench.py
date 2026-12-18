"""Build each index on the listener vectors and measure what it costs and how
close its twins are to the exact ones."""

import argparse
import time

import numpy as np
import psutil

from twin_ann.embeddings import augment, load
from twin_ann.exact import exact_twins
from twin_ann.indexes import Annoy, Voyager
from twin_ann.search import find_twins, score

# Each entry is one build and the ways of searching it.
BUILDS = [
    (lambda: Annoy(trees=10), [lambda i: i, lambda i: i.with_search_k(10 * 50 * 4)]),
    (lambda: Annoy(trees=50), [lambda i: i, lambda i: i.with_search_k(50 * 50 * 4)]),
    (lambda: Annoy(trees=100), [lambda i: i]),
    (lambda: Voyager(m=16, ef_construction=200, query_ef=50), [lambda i: i, lambda i: i.with_query_ef(200)]),
]


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", help="folder written by cmd/embed")
    parser.add_argument("--augment", type=int, default=0, help="stretch the vectors to this many listeners")
    parser.add_argument("--queries", type=int, default=1000)
    parser.add_argument("-k", type=int, default=50, help="neighbours fetched before dropping same-country ones")
    parser.add_argument("--seed", type=int, default=1)
    args = parser.parse_args()

    emb = load(args.directory)
    if args.augment:
        emb = augment(emb, args.augment, seed=args.seed)
    adults = emb.adults
    rng = np.random.default_rng(args.seed)
    queries = rng.choice(adults, size=min(args.queries, len(adults)), replace=False)
    print(f"{len(emb.vectors)} listeners, {len(adults)} adults, {emb.vectors.shape[1]} numbers each, {len(queries)} queries, k={args.k}\n")

    start = time.perf_counter()
    exact, _ = exact_twins(emb, queries)
    exact_seconds = time.perf_counter() - start
    print(f"exact (brute force, all queries in blocks): {exact_seconds:.2f} s, {len(queries) / exact_seconds:.0f} queries/s\n")

    header = f"{'index':<38} {'build':>7} {'size':>8} {'mem':>8} {'p50':>8} {'p99':>8} {'qps':>7} {'found':>6} {'recall@1':>9} {'ratio':>6} {'p99':>6} {'taste':>6}"
    print(header)
    truth = score(emb, queries, exact, exact)
    print(
        f"{'exact (reference)':<38} {'-':>7} {emb.vectors.nbytes / 2**20:6.0f}Mi {'-':>8} {'-':>8} {'-':>8}"
        f" {len(queries) / exact_seconds:7.0f} {truth.found:6.1%} {truth.recall_at_1:9.1%} {truth.ratio_mean:6.3f} {truth.ratio_p99:6.2f} {truth.same_taste:6.1%}"
    )

    adult_vectors = np.ascontiguousarray(emb.vectors[adults])
    process = psutil.Process()
    for make, searches in BUILDS:
        built = make()
        rss = process.memory_info().rss
        start = time.perf_counter()
        built.build(adult_vectors)
        build = time.perf_counter() - start
        memory = process.memory_info().rss - rss
        size = built.size_bytes()

        for search in searches:
            index = search(built)
            found = find_twins(index, emb, adults, queries, args.k)
            quality = score(emb, queries, found.twins, exact)
            print(
                f"{index.name:<38} {build:6.1f}s {size / 2**20:6.0f}Mi {memory / 2**20:6.0f}Mi"
                f" {np.percentile(found.seconds, 50) * 1e3:6.2f}ms {np.percentile(found.seconds, 99) * 1e3:6.2f}ms"
                f" {len(queries) / found.seconds.sum():7.0f} {quality.found:6.1%} {quality.recall_at_1:9.1%}"
                f" {quality.ratio_mean:6.3f} {quality.ratio_p99:6.2f} {quality.same_taste:6.1%}"
            )
        built.close()


if __name__ == "__main__":
    main()
