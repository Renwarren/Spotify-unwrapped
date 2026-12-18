# Spotify-unwrapped

Rebuilding Spotify Wrapped as a distributed system, in Go: from one laptop to "what would it take for 788 million people?"

Generating one Wrapped is easy. Generating hundreds of millions of them, on a deadline, with the whole world opening them on the same day, is a distributed systems problem. This repo builds the pipeline step by step, measures where each version breaks, and explains why.

## Why this is hard: the numbers

### Spotify's scale (Q3 2026)

| Metric                   | Value                             |
| ------------------------ | --------------------------------- |
| Monthly active users     | 788 million (+11% year over year) |
| Premium subscribers      | 306 million (+9% year over year)  |
| Ad-supported users       | 499 million                       |
| Share paying for Premium | ~39%                              |

Source: Spotify Q3 2026 earnings (October 22, 2026).

### Wrapped 2026 rules

| Rule                           | Value                                                                                      |
| ------------------------------ | ------------------------------------------------------------------------------------------ |
| Listening window               | January 1 to November 15, 2026                                                             |
| Launch                         | December 2, 2026                                                                           |
| Eligibility                    | At least 30 different songs played for 30+ seconds each, from at least 5 different artists |
| Accounts                       | Free or Premium, in a country where Wrapped is available                                   |
| Platform                       | Mobile app only (iOS and Android, app version 9.1.94+); not desktop or web                 |
| Not counted toward eligibility | Private Mode, and songs or playlists excluded from your Taste Profile                      |

### The "people have opened their Wrapped" counter

The Wrapped intro shows a live global counter. Readings taken from my own phone:

| When (Eastern time)          | Counter     | Rate since previous reading      |
| ---------------------------- | ----------- | -------------------------------- |
| Dec 2, 11:17 PM (launch day) | 198,812,962 | -                                |
| Dec 3, 9:35 PM               | 259,260,138 | ~2.7M per hour (~750 per second) |
| Dec 18, 12:43 PM             | 342,288,599 | ~236K per hour (~66 per second)  |

A 7.5-second screen recording on Dec 3 showed the counter moving at about 600 per second, jumping by uneven amounts (+300 to +570) roughly once a second. It's an aggregated, cached total, not a live count. More on that in the serving chapter.

By Dec 18, about 342M people had opened their Wrapped, roughly 43% of Q3 monthly active users. Most of it happened in the first day or two: a launch spike, then a long tail. That shape is the whole serving problem.

## What we build

| Stage                 | What it computes                                                                                                             | The distributed systems lesson                                           |
| --------------------- | ---------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------ |
| Data generator        | Synthetic users with skewed listening (a few huge artists, a long tail, heavy listeners) and planted taste groups by country | Realistic skew is what breaks naive designs                              |
| v0: one process       | Top songs, top artists, minutes, biggest day, everything in memory                                                           | Where a single machine falls over                                        |
| v1: partition by user | `hash(user) % N`, a private map per worker, no locks                                                                         | Lock contention vs. partitioning; the shuffle                            |
| v2: pre-aggregation   | Daily rollups so the final job only merges small pieces                                                                      | Spotify's 2019 trick: don't reprocess raw events                         |
| Top-fan percentile    | "Top 0.05% of Rina Sawayama listeners"                                                                                       | A second shuffle by artist, and skewed hot keys                          |
| Audio Twin            | Match on a (core artist, distinct artist) pair, in a different country                                                       | Group-by on a composite key, buckets too small to match, one-way matches |
| Distinct counting     | Exact sets vs. HyperLogLog                                                                                                   | Memory and coordination vs. a small error                                |
| Serving               | One row per user, launch-day load test, the global counter                                                                   | Pre-scaling, warm caches, write ordering                                 |

Every stage is benchmarked: events per second, bytes shuffled, peak memory, wall time, speedup from 1 to N threads, and where the speedup flattens (Amdahl's law, GC, memory bandwidth, false sharing).

## Real data: checking against my own Wrapped

Spotify's **Download your data** tool (Account → Privacy) has two packages useful here:

- **Account data** (past year): streaming history (end time in UTC, artist, track, milliseconds played) plus a **Wrapped data** file with Spotify's own numbers: top artists and tracks, total milliseconds, distinct tracks, biggest listening day, top-fan percentage.
- **Extended streaming history** (whole account): adds platform, country, track URI, why a track started and ended, shuffle, skips, offline and private-session flags.

The pipeline runs on my real history, and its output is compared to Spotify's Wrapped data file and my in-app Wrapped. The differences come from the 30-second rule, the November 15 cutoff, private sessions, and UTC vs. local time, and each one gets explained.

## Generate synthetic data

```
go run ./cmd/gen -users 10000 -plays 1000000 -out data/small
```

Writes `users.jsonl`, `artists.jsonl` and `plays.bin` (20-byte records; `-format jsonl` for readable plays). The same `-seed` always gives the same data. On the dev laptop, 100M plays for 1M users takes about 20 seconds and 2.3 GB.

## Baseline (v0)

One process, everything in memory, string-keyed maps per user. It applies the Wrapped rules (plays of 30 seconds or more, January 1 to November 15, at least 30 songs and 5 artists) and builds each eligible user's minutes, distinct songs and artists, top 5 songs and artists, biggest listening day and first song.

```
go run ./cmd/bench -users 100000 -plays 10000000
```

Measured on the dev laptop (12 threads, 15.7 GB):

| Plays | Users | Wall time | Plays/s | Peak heap | GC CPU |
| ----- | ----- | --------- | ------- | --------- | ------ |
| 1M    | 10k   | 0.5 s     | 2.1M    | 69 MiB    | 38 ms  |
| 10M   | 100k  | 4.4 s     | 2.3M    | 694 MiB   | 0.6 s  |
| 50M   | 500k  | 27 s      | 1.9M    | 3.1 GiB   | 6.6 s  |
| 100M  | 1M    | 81 s      | 1.2M    | 6.6 GiB   | 89 s   |

Memory grows linearly at about 66 bytes per play, and at 100M plays the collector burns more CPU time (89 s across cores) than the run takes on the clock, so throughput halves. The next stages attack both: integer IDs instead of strings, and workers that each own their users.

## v1: integer IDs

Same single process and same answers, but names become integer IDs and each user's counted plays are kept as a flat slice of pointer-free events, aggregated at the end by sorting. A test holds v1 to v0's output on generated data. Run it with `go run ./cmd/bench -version v1`.

| Plays | Version | Wall time | Plays/s | Peak heap | GC CPU |
| ----- | ------- | --------- | ------- | --------- | ------ |
| 10M   | v0      | 4.3 s     | 2.3M    | 692 MiB   | 0.57 s |
| 10M   | v1      | 4.0 s     | 2.5M    | 404 MiB   | 0.11 s |
| 50M   | v0      | 27 s      | 1.9M    | 3.1 GiB   | 6.6 s  |
| 50M   | v1      | 20 s      | 2.5M    | 2.0 GiB   | 0.46 s |
| 100M  | v0      | 81 s      | 1.2M    | 6.6 GiB   | 89 s   |
| 100M  | v1      | 43 s      | 2.3M    | 4.1 GiB   | 1.5 s  |

Memory drops by 40% and GC CPU by 60 times at 100M plays, and throughput no longer falls as the data grows. Wall time includes generating the plays, which is about a quarter of it, so v1's compute is faster than the table suggests. The next stage spreads the per-user work across cores.

## Parallel designs

Three ways to spread the per-user work over cores, all reading through bounded channels (so a slow stage stalls its producers instead of piling up memory) and all producing exactly v1's reports:

- **shared map:** every aggregator appends to one map behind one mutex, locked per event
- **sharded maps:** 256 maps with one lock each
- **partition by user:** each user belongs to one owner, chosen by hashing the ID; producers route events to owners over channels, so owners keep private maps and take no locks

```
go run ./cmd/bench -version sharded -workers 1,2,4,8,12 -plays 20000000
```

20M plays for 200k users, events generated before timing so only aggregation is measured (`-preload`, the default). Wall time, with speedup over each design's own single worker in brackets. The single-threaded v1 takes 3.8 s on the same data and v0 takes 7.8 s.

| Workers | Shared map  | Sharded maps | Partition by user |
| ------- | ----------- | ------------ | ----------------- |
| 1       | 4.08 s      | 4.29 s       | 4.13 s            |
| 2       | 2.35 s (1.7x) | 2.25 s (1.9x) | 2.21 s (1.9x)  |
| 4       | 1.90 s (2.2x) | 1.59 s (2.7x) | 1.56 s (2.6x)  |
| 8       | 1.72 s (2.4x) | 1.08 s (4.0x) | 1.08 s (3.8x)  |
| 12      | 2.07 s (2.0x) | 1.00 s (4.3x) | 0.96 s (4.3x)  |

The shared map stops scaling at 4 workers and gets slower at 12. The mutex profile (`-mutexprofile`) shows why: at 12 workers it records 10.5 s spent waiting for the lock inside a run of about 2 s, against 1.2 s for sharded maps. The other two reach 4.3x. This laptop has 12 threads but only 2 are fast cores (the rest are efficiency cores), so a speedup near 12x was never possible.

Sharded and partitioned are equal here because user IDs spread evenly over 256 shards. Heavy listeners and popular artists are the hot keys that should separate them, and that is next.

## Checking against a real export

Put your export's `StreamingHistory_music_*.json` files in `spotify_data/` (gitignored), and the numbers from your in-app Wrapped in `spotify_data/wrapped2026.json`:

```json
{"minutes": 0, "songs": 0, "artists": 0, "topArtist": "..."}
```

```
go run ./cmd/pipeline -in spotify_data -expected spotify_data/wrapped2026.json
go test ./internal/validate
```

The command prints your stories, compares them with the in-app numbers, and reruns the pipeline with one rule changed at a time. The test skips when the expected file is missing.

What the author's export showed:

- Minutes and distinct songs land within 1% of the app once the published rules are applied: plays of 30 seconds or more, and the November 15 cutoff.
- Dropping the 30-second rule inflates songs by about a fifth. Ignoring the cutoff inflates minutes by about a sixth. Using local time instead of UTC moves minutes by about 0.1%.
- Distinct artists come out about a fifth lower, and no rule closes it: even the most permissive variant (no 30-second rule, no cutoff, whole history) stays well short. Minutes and songs already agree, so the window and the stream rule are right, which points at how the app counts artists, not at which plays it counts. [Spotify's help page](https://support.spotify.com/article/spotify-wrapped-calculation/) says a song with several artists gives the primary artist more weight than the secondary ones, and does not say whether the unique-artist count includes them. The export names one artist per play. The author's 2025 Wrapped file shows the same pattern (about 0.49 artists per song, against about 0.40 for the export), so it looks like a consistent definition, not noise. Reading featured artists out of track titles recovers about a third of the gap (62 of 199), and most featured credits are not in titles. The decisive test needs the extended streaming history, which carries track URIs, plus each track's full artist list from Spotify's API.
- The top artist matches.

## References

- Spotify Engineering, [Spotify Unwrapped: How we brought you a decade of data](https://engineering.atspotify.com/2020/2/spotify-unwrapped-how-we-brought-you-a-decade-of-data) (2020): Bigtable, one row per user, reusing yearly aggregates, ~25% lower cost at ~5x the data
- Spotify Engineering, [Load Testing for 2022 Wrapped](https://engineering.atspotify.com/2023/3/load-testing-for-2022-wrapped) (2023)
- Spotify Engineering, [Inside the Archive: The Tech Behind Your 2025 Wrapped Highlights](https://engineering.atspotify.com/2026/3/inside-the-archive-2025-wrapped) (2026): ~1.4B reports pre-generated, pre-scaling, LLM evaluation at scale
- Spotify Selects, [interview on Audio Twin](https://spotifyselects.substack.com/p/how-spotify-wrapped-helped-listeners) (Dec 2026): how Audio Twin matches listeners
- Spotify Support, [Understanding your data](https://support.spotify.com/us/article/understanding-your-data/) and [Spotify Wrapped eligibility](https://support.spotify.com/article/spotify-wrapped-eligibility/)
- Spotify Newsroom, [Spotify Reports Third Quarter 2026 Earnings](https://newsroom.spotify.com/2026-10-22/spotify-q3-2026-earnings/) (Oct 22, 2026)
