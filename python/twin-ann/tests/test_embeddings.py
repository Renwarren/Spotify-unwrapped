from pathlib import Path

import numpy as np
import pytest

from twin_ann.embeddings import load

FIXTURES = Path(__file__).parent / "fixtures"


def test_numpy_reads_the_files_the_go_code_writes():
    # These fixtures were written by the Go WriteNPY, not by NumPy.
    floats = np.load(FIXTURES / "float32_2x3.npy")
    assert floats.dtype == np.float32
    assert floats.tolist() == [[1, 2, 3], [4, 5, 6.5]]

    ids = np.load(FIXTURES / "uint32_4.npy")
    assert ids.dtype == np.uint32
    assert ids.tolist() == [0, 1, 4294967295, 7]

    small = np.load(FIXTURES / "uint8_3.npy")
    assert small.dtype == np.uint8
    assert small.tolist() == [0, 17, 255]


def write_dataset(directory: Path, vectors, country, age, taste=None) -> None:
    n = len(vectors)
    np.save(directory / "users.npy", np.asarray(vectors, dtype=np.float32))
    np.save(directory / "user_ids.npy", np.arange(n, dtype=np.uint32) + 100)
    np.save(directory / "country.npy", np.asarray(country, dtype=np.uint8))
    np.save(directory / "age.npy", np.asarray(age, dtype=np.uint8))
    np.save(directory / "taste.npy", np.asarray(taste if taste is not None else [0] * n, dtype=np.uint8))


def test_load_scales_vectors_to_unit_length_and_keeps_zero_vectors(tmp_path):
    write_dataset(tmp_path, [[3, 4], [0, 0], [1, 0]], country=[0, 1, 2], age=[30, 30, 12])
    emb = load(tmp_path)

    assert np.allclose(np.linalg.norm(emb.vectors[[0, 2]], axis=1), 1)
    assert np.all(emb.vectors[1] == 0)
    assert emb.adults.tolist() == [0, 1]
    assert emb.user_ids.tolist() == [100, 101, 102]


def test_load_reports_a_missing_file(tmp_path):
    with pytest.raises(FileNotFoundError):
        load(tmp_path)
