import numpy as np

from tests.test_embeddings import write_dataset
from twin_ann.embeddings import load
from twin_ann.exact import exact_twins


def build(tmp_path, vectors, country, age):
    write_dataset(tmp_path, vectors, country, age)
    return load(tmp_path)


def test_finds_the_most_similar_adult_in_another_country(tmp_path):
    emb = build(
        tmp_path,
        vectors=[[1, 0], [0.9, 0.1], [0, 1], [0.99, 0.01], [0.8, 0.3]],
        country=[0, 1, 2, 0, 3],
        age=[30, 30, 30, 30, 30],
    )
    neighbours, similarity = exact_twins(emb, np.array([0]))
    # Row 3 is closest but in the same country, so the answer is row 1.
    assert neighbours.tolist() == [1]
    assert 0.99 < similarity[0] <= 1.0


def test_skips_minors(tmp_path):
    emb = build(tmp_path, vectors=[[1, 0], [1, 0.01], [0, 1]], country=[0, 1, 2], age=[30, 15, 30])
    neighbours, _ = exact_twins(emb, np.array([0]))
    assert neighbours.tolist() == [2]


def test_reports_no_twin_when_nobody_qualifies(tmp_path):
    emb = build(tmp_path, vectors=[[1, 0], [0.9, 0.1]], country=[0, 0], age=[30, 30])
    neighbours, similarity = exact_twins(emb, np.array([0, 1]))
    assert neighbours.tolist() == [-1, -1]
    assert np.all(np.isneginf(similarity))


def test_blocks_give_the_same_answer_as_one_pass(tmp_path):
    rng = np.random.default_rng(0)
    n = 300
    emb = build(tmp_path, rng.normal(size=(n, 8)), rng.integers(0, 5, n), np.full(n, 30))
    queries = np.arange(n)
    one = exact_twins(emb, queries, block=n)
    several = exact_twins(emb, queries, block=7)
    assert one[0].tolist() == several[0].tolist()
    assert np.allclose(one[1], several[1])


def test_blas_rate_is_positive_and_small():
    from twin_ann.blas_rate import seconds_per_pair

    rate = seconds_per_pair(500)
    assert 0 < rate < 1e-6
