"""Load the listener vectors the Go side writes, and the facts needed to match them."""

from dataclasses import dataclass
from pathlib import Path

import numpy as np

ADULT = 18


@dataclass(frozen=True)
class Embeddings:
    vectors: np.ndarray  # (n, k) float32, each row scaled to length 1
    user_ids: np.ndarray  # (n,)
    country: np.ndarray  # (n,) a twin must be in a different country
    age: np.ndarray  # (n,) a twin must be an adult
    taste: np.ndarray  # (n,) the synthetic main taste group, to judge matches

    @property
    def adults(self) -> np.ndarray:
        """Row numbers of the listeners old enough for Audio Twin."""
        return np.flatnonzero(self.age >= ADULT)


def load(directory: str | Path) -> Embeddings:
    directory = Path(directory)
    vectors = np.load(directory / "users.npy")
    # Cosine similarity is a dot product once every vector has length 1.
    norms = np.linalg.norm(vectors, axis=1, keepdims=True)
    vectors = vectors / np.where(norms == 0, 1, norms)
    return Embeddings(
        vectors=vectors.astype(np.float32),
        user_ids=np.load(directory / "user_ids.npy"),
        country=np.load(directory / "country.npy"),
        age=np.load(directory / "age.npy"),
        taste=np.load(directory / "taste.npy"),
    )
