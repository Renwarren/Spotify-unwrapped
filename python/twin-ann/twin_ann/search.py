"""Find twins with an approximate index, and score the result against the exact answer."""

import time
from dataclasses import dataclass

import numpy as np

from twin_ann.embeddings import Embeddings
from twin_ann.indexes import VectorIndex


def first_other_country(candidates: np.ndarray, candidate_country: np.ndarray, own_country: int) -> int:
    """The first candidate, nearest first, from another country, or -1.

    An index cannot be told to skip a country, so it is asked for more neighbours
    than needed and the same-country ones are dropped afterwards.
    """
    for position in candidates:
        if candidate_country[position] != own_country:
            return int(position)
    return -1


@dataclass
class Found:
    twins: np.ndarray  # listener row of each query's twin, or -1
    seconds: np.ndarray  # time for each query


def find_twins(index: VectorIndex, emb: Embeddings, adult_rows: np.ndarray, queries: np.ndarray, k: int) -> Found:
    """Query one listener at a time, as a service would. The index holds only
    the adults, so `adult_rows` maps its positions back to listener rows."""
    country = emb.country[adult_rows]
    twins = np.empty(len(queries), dtype=np.int64)
    seconds = np.empty(len(queries))
    for i, row in enumerate(queries):
        start = time.perf_counter()
        candidates = index.query(emb.vectors[row], k)
        position = first_other_country(candidates, country, int(emb.country[row]))
        seconds[i] = time.perf_counter() - start
        twins[i] = adult_rows[position] if position >= 0 else -1
    return Found(twins, seconds)


@dataclass
class Quality:
    found: float  # share of queries that got any twin
    recall_at_1: float  # share whose twin is exactly the true nearest
    ratio_mean: float  # distance to the twin found, over the true distance
    ratio_p99: float
    same_taste: float


def euclid(emb: Embeddings, a: np.ndarray, b: np.ndarray) -> np.ndarray:
    """Distance between unit vectors, which orders pairs as cosine does."""
    cosine = np.einsum("ij,ij->i", emb.vectors[a], emb.vectors[b])
    return np.sqrt(np.maximum(2 - 2 * cosine, 0))


def score(emb: Embeddings, queries: np.ndarray, twins: np.ndarray, exact: np.ndarray) -> Quality:
    """Compare found twins with the exact ones, for the queries that have an exact twin."""
    has_exact = exact >= 0
    q, t, e = queries[has_exact], twins[has_exact], exact[has_exact]
    found = t >= 0
    ratio = euclid(emb, q[found], t[found]) / np.maximum(euclid(emb, q[found], e[found]), 1e-9)
    return Quality(
        found=float(found.mean()),
        recall_at_1=float((t == e).mean()),
        ratio_mean=float(ratio.mean()) if len(ratio) else float("nan"),
        ratio_p99=float(np.percentile(ratio, 99)) if len(ratio) else float("nan"),
        same_taste=float((emb.taste[q[found]] == emb.taste[t[found]]).mean()) if found.any() else float("nan"),
    )
