import numpy as np
import pytest

from tests.test_embeddings import write_dataset
from twin_ann.embeddings import augment, load
from twin_ann.exact import exact_twins
from twin_ann.indexes import Annoy, Voyager
from twin_ann.search import euclid, find_twins, first_other_country, score


def clustered(tmp_path, n=600, k=16, clusters=12, seed=0):
    """Listeners in tight clusters, spread over five countries, all adults."""
    rng = np.random.default_rng(seed)
    centres = rng.normal(size=(clusters, k))
    which = rng.integers(0, clusters, n)
    vectors = centres[which] + 0.3 * rng.normal(size=(n, k))
    write_dataset(tmp_path, vectors, country=rng.integers(0, 5, n), age=np.full(n, 30), taste=which)
    return load(tmp_path)


def test_first_other_country_skips_the_listeners_own():
    country = np.array([0, 0, 1, 2])
    assert first_other_country(np.array([0, 1, 3, 2]), country, 0) == 3
    assert first_other_country(np.array([0, 1]), country, 0) == -1
    assert first_other_country(np.array([], dtype=np.int64), country, 0) == -1


@pytest.mark.parametrize("make", [lambda: Annoy(trees=60), lambda: Voyager(m=16, ef_construction=200, query_ef=100, threads=1)])
def test_a_well_tuned_index_finds_nearly_the_exact_twins(tmp_path, make):
    emb = clustered(tmp_path)
    adults = emb.adults
    queries = adults[:200]
    exact, _ = exact_twins(emb, queries)

    index = make()
    try:
        index.build(np.ascontiguousarray(emb.vectors[adults]))
        found = find_twins(index, emb, adults, queries, k=40)
        quality = score(emb, queries, found.twins, exact)
        assert index.size_bytes() > 0
    finally:
        index.close()

    assert quality.found > 0.99
    assert quality.recall_at_1 > 0.85
    # One miss against a very close true twin can lift the mean ratio a lot, so
    # the bound is loose; recall carries the check.
    assert 1.0 <= quality.ratio_mean < 1.5
    assert (found.seconds > 0).all()


def test_scoring_by_hand(tmp_path):
    write_dataset(tmp_path, [[1, 0], [0.99, 0.14], [0.8, 0.6], [0, 1]], country=[0, 1, 2, 3], age=[30] * 4, taste=[0, 0, 1, 1])
    emb = load(tmp_path)
    queries = np.array([0, 0, 0])
    exact = np.array([1, 1, 1])
    twins = np.array([1, 2, -1])  # exact, a worse twin, none

    q = score(emb, queries, twins, exact)
    assert q.found == pytest.approx(2 / 3)
    assert q.recall_at_1 == pytest.approx(1 / 3)
    assert q.ratio_mean > 1  # the worse twin pulls the mean above 1
    assert q.same_taste == pytest.approx(0.5)  # of the two found: one same taste, one not
    assert euclid(emb, np.array([0]), np.array([0]))[0] == pytest.approx(0, abs=1e-3)


def test_augmenting_keeps_unit_length_and_draws_new_countries(tmp_path):
    emb = clustered(tmp_path, n=200)
    big = augment(emb, 5000, noise=0.4)
    assert big.vectors.shape == (5000, emb.vectors.shape[1])
    assert np.allclose(np.linalg.norm(big.vectors, axis=1), 1, atol=1e-5)
    assert set(big.country) <= set(emb.country)
    assert len(big.adults) == 5000


def test_voyager_can_return_more_neighbours_than_its_search_width(tmp_path):
    emb = clustered(tmp_path, n=400)
    index = Voyager(m=16, ef_construction=100, query_ef=10, threads=1)
    index.build(np.ascontiguousarray(emb.vectors))
    assert len(index.query(emb.vectors[0], 100)) == 100
