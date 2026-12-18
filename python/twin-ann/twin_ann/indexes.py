"""The two approximate nearest-neighbour libraries behind one small interface."""

import os
import tempfile
from typing import Protocol

import numpy as np
from annoy import AnnoyIndex as _Annoy
from voyager import Index as _Voyager
from voyager import Space


class VectorIndex(Protocol):
    name: str

    def build(self, vectors: np.ndarray) -> None: ...

    def query(self, vector: np.ndarray, k: int) -> np.ndarray:
        """Positions of the k nearest vectors, nearest first."""
        ...

    def size_bytes(self) -> int: ...

    def close(self) -> None:
        """Release files the index holds open. Required on Windows before they can be deleted."""
        ...


class Annoy:
    """Random-projection trees: many trees, each splitting the space by random
    hyperplanes. A query walks all of them and ranks the points it meets."""

    def __init__(self, trees: int, search_k: int = -1):
        self.trees, self.search_k = trees, search_k
        self.name = f"annoy trees={trees}" + (f" search_k={search_k}" if search_k > 0 else "")

    def build(self, vectors: np.ndarray) -> None:
        self._index = _Annoy(vectors.shape[1], "angular")
        for i, v in enumerate(vectors):
            self._index.add_item(i, v)
        self._index.build(self.trees)

    def query(self, vector: np.ndarray, k: int) -> np.ndarray:
        return np.asarray(self._index.get_nns_by_vector(vector, k, search_k=self.search_k), dtype=np.int64)

    def with_search_k(self, search_k: int) -> "Annoy":
        """The same built trees, searched more or less thoroughly."""
        other = Annoy(self.trees, search_k)
        other._index = self._index
        other._owner = self
        return other

    def size_bytes(self) -> int:
        if hasattr(self, "_owner"):
            return self._owner.size_bytes()
        # Annoy memory-maps the file it saves and keeps using it, so the file
        # has to outlive this call; close() removes it.
        if not hasattr(self, "_dir"):
            self._dir = tempfile.TemporaryDirectory()
            self._index.save(os.path.join(self._dir.name, "index"))
        return os.path.getsize(os.path.join(self._dir.name, "index"))

    def close(self) -> None:
        if hasattr(self, "_owner"):
            return
        if hasattr(self, "_dir"):
            self._index.unload()
            self._dir.cleanup()
            del self._dir


class Voyager:
    """A layered graph of nearest neighbours (HNSW): a query hops from a coarse
    layer down to the finest, always moving to a closer neighbour."""

    def __init__(self, m: int = 16, ef_construction: int = 200, query_ef: int = 50, threads: int = -1):
        self.m, self.ef_construction, self.query_ef, self.threads = m, ef_construction, query_ef, threads
        self.name = f"voyager M={m} efc={ef_construction} ef={query_ef}"

    def build(self, vectors: np.ndarray) -> None:
        self._index = _Voyager(Space.Cosine, num_dimensions=vectors.shape[1], M=self.m, ef_construction=self.ef_construction)
        self._index.add_items(vectors, num_threads=self.threads)

    def query(self, vector: np.ndarray, k: int) -> np.ndarray:
        k = min(k, len(self._index))
        # The graph search must keep at least k candidates to return k neighbours.
        neighbours, _ = self._index.query(vector, k=k, query_ef=max(self.query_ef, k))
        return neighbours.astype(np.int64)

    def with_query_ef(self, query_ef: int) -> "Voyager":
        """The same built graph, searched more or less thoroughly. Rebuilding
        instead would change the graph, since a parallel build is not repeatable,
        and mix that noise into the comparison."""
        other = Voyager(self.m, self.ef_construction, query_ef, self.threads)
        other._index = self._index
        return other

    def size_bytes(self) -> int:
        return _saved_size(self._index.save)

    def close(self) -> None:
        pass


def _saved_size(save) -> int:
    """The index's size when written out, which is what it takes to keep it."""
    with tempfile.TemporaryDirectory() as directory:
        path = os.path.join(directory, "index")
        save(path)
        return os.path.getsize(path)
