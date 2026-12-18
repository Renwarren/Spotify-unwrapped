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


def augment(emb: Embeddings, n: int, noise: float = 1.0, seed: int = 1) -> Embeddings:
    """Stretch a real set of vectors to n listeners, to see how an index behaves
    at sizes the laptop cannot generate real listening for.

    Each new listener is a random real vector plus noise of the given length
    (1.0 makes the nearest-twin similarity close to the real vectors': 0.61 against 0.58),
    scaled back to length 1. Country is drawn afresh from the real countries,
    because a copied country would put every new listener's near neighbours in
    their own country, where they can never be a twin. Age is copied. Taste is
    copied too, so it is only a rough label here. These are not real listeners:
    this tests geometry and scale, not taste.
    """
    rng = np.random.default_rng(seed)
    base = rng.integers(0, len(emb.vectors), size=n)
    k = emb.vectors.shape[1]
    offset = rng.normal(size=(n, k)).astype(np.float32)
    offset *= noise / np.linalg.norm(offset, axis=1, keepdims=True)
    vectors = emb.vectors[base] + offset
    vectors /= np.linalg.norm(vectors, axis=1, keepdims=True)
    return Embeddings(
        vectors=vectors.astype(np.float32),
        user_ids=np.arange(n, dtype=np.uint32),
        country=rng.choice(emb.country, size=n),
        age=emb.age[base],
        taste=emb.taste[base],
    )
