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

## v2: daily rollups

Spotify's 2019 trick: do not reprocess raw plays at the end. Daily jobs turn each day's plays into small per-user, per-day summaries (one row per song, with streams and minutes, plus the day's total and first play). The final job after the cutoff only merges those summaries. A test holds the result to v1's reports. Run it with `go run ./cmd/bench -version v2`.

20M plays for 200k users:

| Step                           | Wall time | Notes                                              |
| ------------------------------ | --------- | -------------------------------------------------- |
| v1, everything in one pass     | 2.3 s     | the baseline to beat                               |
| v2 daily jobs, all days summed | 3.7 s     | paid during the year, a day at a time              |
| v2 final job                   | 1.2 s     | what is left after November 15; peak heap 247 MiB  |

The final job is about twice as fast as v1, and the daily work is 3.7 s of total work spread over the year, so v2 does more work overall (4.9 s against 2.3 s) to cut the time after the deadline. The rollups are only 1.27 times smaller than the raw plays (221 MiB against 282 MiB): 14.8M plays become 11.6M song rows, because few songs repeat within one day. The saving is in when the work happens, not in how much data there is. Coarser rollups would shrink the data more, but a window edge must fall on a rollup boundary, and the daily size is what lets the cutoff move without redoing old days.

Profiling the final job found that half of it went on fully sorting every user's songs to keep five. Selecting the top five instead sped up v1 by about a fifth and the final job by over a third, and stopped each report from holding on to a user's whole song list.

## Where parallel speedup stops

Is the ceiling cores, memory or the garbage collector? `cmd/scaling` runs two workloads at 1 to 12 workers next to two ceilings: a loop that only does arithmetic (what the cores can give) and one that only streams a 1 GiB array (what the memory system can give). A workload that follows the first is limited by cores, one that follows the second by memory. Medians of three runs (two for the twin search), `GOGC=100` unless noted, on the laptop (12 threads) with Docker Desktop running:

```
GOGC=100 go run ./cmd/scaling                      # all four
GOGC=off go run ./cmd/scaling -workload stories    # without the collector
```

| Workers | Cores only | Memory only | Stories, partition by user | Same, `GOGC=off` | Exact twin search |
| ------- | ---------- | ----------- | -------------------------- | ---------------- | ----------------- |
| 1       | 1.00x      | 1.00x       | 1.00x (2.46 s)             | 1.00x (2.69 s)   | 1.00x (24.1 s)    |
| 2       | 1.96x      | 1.60x       | 1.90x                      | 2.11x            | 1.74x             |
| 4       | 3.78x      | 2.57x       | 2.90x                      | 3.22x            | 2.82x             |
| 6       | 5.53x      | 3.06x       | 3.61x                      | 4.06x            | 3.55x             |
| 8       | 7.29x      | 3.48x       | 3.33x                      | 4.54x            | 3.98x             |
| 10      | 6.58x      | 3.86x       | 4.33x                      | 5.52x            | 4.54x             |
| 12      | 7.30x      | 3.79x       | 4.14x                      | 4.58x            | 4.74x             |

- **The cores give 7.3 times at most**, reached at 8 workers and flat after. The chip has 12 threads, but a thread sharing a core adds nothing to this loop. I did not isolate why.
- **The memory system gives 3.8 times at most**, flat from about 9 workers.
- **The stories step follows the memory curve, not the cores.** It reaches 3.3 to 4.4 times at 8 to 12 workers, about half of what the cores could give. It does not stream a lot (the 20 million events are 400 MB) but looks each play up in a per-user table, which is cache misses.
- **The collector is not the limit.** Its CPU stayed between 80 and 200 ms of a 2.5 s run, and with `GOGC=off` the 12-worker run took 588 ms against 594 ms. Run to run the numbers move by 10 to 15% (7 workers beat 8 here), so a difference between the two columns of less than that means nothing.
- **The exact search is memory-bound too, through traffic, not working set.** Its 6 MB of vectors are small, but every query re-reads all of them: 23,081 adults against each other is 136 GB through the cores, 27 GB/s in 5.1 s, 70% of the 38 GB/s the streaming test reaches at 12 workers. A matrix product reuses cached blocks and needs 13 times less time per pair on one thread. I tried handing workers small chunks instead of equal slices, in case the mix of fast and slow cores was leaving some waiting: 5.12 s against 5.08 s, so it was not that, and I did not keep the change.

**What this changed.** The projection's rates for the fans, genre join, sketches, factorisation and exact search had been taken as the 12-thread wall time times 12, which counts every thread as a whole core. They deliver 4 to 5 times one, so those rates were 1.6 to 3.2 times too high. All of them except the graph index's build are now one-worker measurements, and the cost model charges the cluster's own inefficiency separately, as utilisation.

## Extrapolating to Spotify's scale

Everything above ran on one laptop. To ask what it would take for 788 million people, `internal/project` multiplies the costs measured here by Spotify's volumes. Each stage's measured cost per play, per listener-artist entry or per listener is a constant in the code, with a comment naming the README measurement it came from. Most stages scale linearly with the data. Four do not, and the model says so: exact nearest-twin search grows with the square of the listeners, the factorisation has a cost per row as well as per pair, graph search grows with the log of the data, and the in-memory aggregator's memory grows with every play.

```
go run ./cmd/project              # the tables below
go run ./cmd/project -explain     # every figure with its arithmetic written out
uv run --no-project python scripts/check_projection.py   # the same numbers, recomputed without the Go code
```

**Checking it.** `-explain` prints each stage as inputs times rate, for example `3397 billion plays x 1279 core-s = 4.344e+06 core-s; / 3600 = 1207 core-h`. `scripts/check_projection.py` recomputes every core-hour, dollar and time below from the raw measurements in this README, and shares no code with the Go model. They agree on all of them. The Go tests pin hand-worked bills and times. A core-hour is a one-worker thread-hour, the same unit as a cloud vCPU-hour.

**What is Spotify's and what is a guess.** Spotify's: 788 million monthly users and the counter's 342 million opens by December 18 (both above). I found no published figure for *daily* users (Spotify reports monthly users, and 300 million-plus paying subscribers, which is a different count), so the model starts from the monthly users and one unknown:

> streams a day = monthly users x **streams per monthly user per day**, which is (share of monthly users listening on a given day) x (streams each of them plays)

| Scenario | Streams per monthly user a day | Streams a day | For example                | Eligible                     |
| -------- | ------------------------------ | ------------- | -------------------------- | ---------------------------- |
| floor    | 5                              | 3.9 billion   | 25% of users at 20 streams | 342M (the opens so far, 43%) |
| central  | 10                             | 7.9 billion   | 40% of users at 25 streams | 60% of monthly users         |
| heavy    | 14                             | 11.0 billion  | the newsroom's record day (over 11 billion), every day | 80% |

The real export in this repository plays 14.5 streams per calendar day and 23.6 on the days it listens, about 50 minutes, so 10 is plausible and 14 is a ceiling. The other guesses are 10 million artists, 41 distinct artists per eligible listener (the generated data's average; the real export has 705 for a heavy listener), 84% of eligible users adult, and a 319-day window (January 1 to November 15). The log also holds the skipped plays: 26% more events than streams in the real export.

The central scenario is 7.9 billion streams a day, 2.51 trillion streams (3.40 trillion plays with the skips) in the window, and 473 million eligible listeners:

| Stage                                   | Core-hours      | Moved in a pass | Held      |
| --------------------------------------- | --------------- | --------------- | --------- |
| decode the plays from JSON              | 1,207           | -               | -         |
| aggregate every play per user (v1)      | 165             | 50 TB           | 153 TB    |
| daily rollups plus final merge (v2)     | 231             | 50 TB           | 39 TB     |
| top-fan ranking                         | 36              | 6.2 TB          | 6.2 TB    |
| top genres (sort-merge-bucket join)     | 67              | 6.2 TB          | -         |
| distinct counts, HyperLogLog            | 4.6             | -               | kilobytes |
| listener vectors (implicit ALS)         | 231             | -               | 0.12 TB   |
| nearest twin, graph index               | 471             | -               | 0.16 TB   |
| nearest twin, exact, matrix product     | **149,000**     | -               | -         |
| nearest twin, exact, Go loop            | 1,980,000       | -               | -         |

A pipeline runs **one** aggregation (v1 and v2 are alternatives) and one twin search. With rollups and the graph index the total is 2,247 core-hours (1,275 to 3,108 from the floor to the heavy scenario), and 2,181 with the in-memory aggregator.

**Three corrections to earlier versions of this section.** It added the in-memory aggregation and the rollups together. It called exact search 11,000 times the graph index, comparing against a scalar Go loop. And it took the rates of six stages as 12-thread wall time times 12 (see above). Together they moved the totals: 2,950 core-hours became 2,247, and the Go loop's exact search went from 5.2 million to 2.0 million. One thread of numpy's matrix product does the same search 13 times faster than the Go loop (`python -m twin_ann.blas_rate`, 3.4e-9 core-seconds per pair against 4.5e-8), so the fair figure for exact search is 317 times the graph index (149,000 against 471 core-hours), not 11,000. The graph index's build is the one rate still taken from 12 threads, so it is probably an overestimate and the ratio an underestimate.

What it says. The figures in brackets are the floor and heavy scenarios:

- **Exact twin search is still out of reach, at 317 times the index.** At matrix-product speed it costs 149,000 core-hours (78,000 to 265,000), a graph index 471. The Go loop would need 2.0 million (1.0 to 3.5 million). This also assumes the matrix product spreads perfectly across machines, which moving 100 GB of vectors to every node would not allow.
- **Memory decides the design before CPU does.** The in-memory aggregator would have to hold 153 TB of events at once (77 to 214 TB), more than 2,000 machines of 64 GB with nothing else running. The daily rollups are 39 TB (20 to 55 TB) and can sit in a store like Bigtable, and after the cutoff only their merge is left. That is Spotify's 2019 design, and here is the reason for it.
- **A counting pass moves 50 TB** (25 to 70 TB) if every counted play is partitioned by user once, and the top-fan and genre shuffles add 6 TB each. Spreading hot artists matters at this size, as the skew results show.
- **An exact distinct count would hold 84 TB** (42 to 117 TB). The HyperLogLog sketches hold kilobytes and cost under 7 core-hours.
- **Reading the logs is the biggest cheap stage.** Decoding the JSON takes 1,207 core-hours, 7 times the whole aggregation, and would read 464 TB. A binary format would cost less per play, but I did not measure one.

### What it would cost, and how long it would take

Spotify moved to Google Cloud in 2016 to 2018 ([Google](https://cloud.google.com/blog/products/gcp/spotify-chooses-google-cloud-platform-to-power-data-infrastructure/)), so AWS is a stand-in. The same work is priced on both.

The bill is the stage's core-hours, divided by how much of each billed core-hour does useful work, times the price per vCPU-hour, plus the bytes shuffled between availability zones. Three stacks run from the worst design here to the best:

| Stack   | AWS per vCPU-hour                               | GCP per vCPU-hour                                | Useful work | Aggregation   | Fans skew | Shuffle across zones |
| ------- | ----------------------------------------------- | ------------------------------------------------ | ----------- | ------------- | --------- | -------------------- |
| worst   | x86 on-demand $0.0446, memory-optimised $0.0536 | x86 on-demand $0.0425, memory-optimised $0.0590  | 17.5%       | all in RAM    | 148       | 2/3                  |
| typical | Arm on-demand $0.0363                           | Arm on-demand $0.0379                            | 50%         | daily rollups | 1.8       | 2/3                  |
| best    | Arm spot $0.0123                                | x86 spot $0.0099                                 | 80%         | daily rollups | 1.8       | none                 |

Where each setting comes from. Useful work is measured speedup divided by workers: the shared map reached 1.4x on 8 workers (0.175) and the user-partitioned design 4.0x (0.5), both on this laptop, whose memory system limits it (see above), so it is a pessimistic proxy for a cluster. The best stack's 80% is an assumption. Skew is the busiest worker's load over the average at 8,192 partitions, measured above: 148 keeping artists whole, 1.8 splitting only the hot ones. A cluster that cannot release machines as they finish is billed for the slowest worker, so skew is an upper bound. Prices are list prices from third-party trackers in December 2026 (AWS us-east-1: c7i.large, c7g.large and r7g.large divided by two vCPUs; GCP us-central1: c3-highcpu-4, c4a-highcpu-4 and c4a-highmem-4 divided by four), not from the providers' pages. Spot is a snapshot of the cheapest zone and changes by the minute, and the two clouds' spot prices are for different chips. The AWS cross-zone rate ($0.01 a GB each way) I did not re-check; Google's is on its [VPC pricing page](https://cloud.google.com/vpc/network-pricing).

Central scenario, dollars:

| Stack   | Cloud | Everything but the twin | + graph index | + exact, matrix product | + exact, Go loop |
| ------- | ----- | ----------------------- | ------------- | ----------------------- | ---------------- |
| worst   | AWS   | $2,639                  | $2,758        | $40,600                 | $507,000         |
| worst   | GCP   | $2,505                  | $2,619        | $38,700                 | $484,000         |
| typical | AWS   | $966                    | $1,000        | $11,800                 | $145,000         |
| typical | GCP   | $914                    | $950          | $12,200                 | $151,000         |
| best    | AWS   | $27.65                  | $34.86        | $2,309                  | $30,350          |
| best    | GCP   | $22.40                  | $28.24        | $1,871                  | $24,590          |

From the floor scenario to the heavy one, the best stack with the graph index costs $20 to $48 on AWS and $16 to $39 on GCP, and the worst stack $1,418 to $3,852 on AWS and $1,346 to $3,657 on GCP.

Time is the stage's core-hours over the vCPUs times the useful share, stage after stage, with the busiest top-fan worker setting that stage's pace. With daily rollups the decoding and daily jobs run as each day's logs arrive, so only the last day's share and the final merge are left once November 15 has passed; held in memory, nothing can start before. The cloud does not change the time. Central scenario, after the cutoff / from raw logs:

| Stack   | vCPUs   | Everything but the twin | + graph index        | + exact, matrix product | + exact, Go loop      |
| ------- | ------- | ----------------------- | -------------------- | ----------------------- | --------------------- |
| worst   | 16,000  | 2.5 h / 2.5 h           | 2.7 h / 2.7 h        | 2.3 days / 2.3 days     | 29.6 days / 29.6 days |
| worst   | 160,000 | 15.1 min / 15.1 min     | 16.1 min / 16.1 min  | 5.6 h / 5.6 h           | 3.0 days / 3.0 days   |
| typical | 16,000  | 3.2 min / 13.5 min      | 6.7 min / 17.1 min   | 18.7 h / 18.8 h         | 10.3 days / 10.3 days |
| typical | 160,000 | 19 s / 1.4 min          | 40 s / 1.7 min       | 1.9 h / 1.9 h           | 24.8 h / 24.8 h       |
| best    | 16,000  | 2.0 min / 8.5 min       | 4.2 min / 10.7 min   | 11.7 h / 11.8 h         | 6.4 days / 6.5 days   |
| best    | 160,000 | 12 s / 51 s             | 25 s / 1.1 min       | 1.2 h / 1.2 h           | 15.5 h / 15.5 h       |

The floor and heavy scenarios with the graph index, after the cutoff, on 16,000 vCPUs: 2.8 and 5.7 minutes in the best stack, 1.4 and 3.7 hours in the worst.

- **The compute is cheap; the design choices decide the rest.** Best to worst is about 100 times for the same work. In the worst stack the top-fan stage costs $1,368 on AWS, because whole-artist partitioning leaves one worker with 148 times the average (52% of the bill). Its cross-zone shuffle costs $835 (32%). Everything else comes to $436. In the typical stack the $835 shuffle is 86% of the $966: keeping the shuffle in one zone is worth more than any CPU saving.
- **In-memory against rollups barely changes the dollars** (the aggregation is $51 against $17 on AWS), because a stage's cost is its core-hours whichever machines hold the data. What the 153 TB costs is feasibility: about 18,000 memory-optimised vCPUs up at once, after a deadline, with no room to retry. What rollups change is the time left after the deadline: minutes instead of hours.
- **Exact twin search is the only line that moves the total** even at matrix speed: $1,871 to $40,600 against $28 to $2,758 with the index. With the scalar Go loop it would be $25,000 to $507,000.
- **Left out, and it matters.** This prices compute and cross-zone shuffle only. It leaves out storing the logs (about 464 TB of JSON is roughly $10,000 a month at S3 Standard list prices, which I did not re-check, and is kept whether or not Wrapped runs), the stores for rollups and reports, serving, replication, retries, stragglers, and the text of the stories. Every rate was measured on data already in memory on one machine. Read the dollars as the relative cost of design choices, not as a forecast of anyone's bill.

### Is it really that cheap, and why does Wrapped take two weeks?

No, and the two numbers measure different things. Five simple stories, from data already in memory, need about 2,250 core-hours and two minutes to a few hours after the cutoff, for $28 to $2,800. That is a lower bound for this pipeline, and not what Wrapped costs or how long it takes. Wrapped went live on December 2, which is 16 days after the end of November 15, the last day in the window (the launch hour is unknown). Spotify's own account of the 2025 Archive highlights, the one part that uses an LLM ([post](https://engineering.atspotify.com/2026/3/inside-the-archive-2025-wrapped)), says where time goes, and it is not the aggregation:

- Generating the reports ran for four days straight, at thousands of requests a second, for about 350 million users and roughly 1.4 billion reports. The post says a larger model was economically unfeasible for the full run, and gives no dollar figure. An LLM run of that size is not in this model at all and is very likely the largest line.
- Checking them: automated grading by a second model of a sample of about 165,000 reports, targeted human review, searches for similar failures, batch deletion and re-generation. Human review of every report is called impossible.
- Getting ready: scaling servers and databases ahead of launch, and synthetic load that warms connection pools and caches.
- Prompt design alone took more than three months.

The post does not say why the window closes on November 15, how long each step took apart from the generation, or how many days are slack. So my reading is that the fortnight is a schedule: logs to finish arriving and be validated (my inference, not stated), generation, checking, and rollout preparation, with the aggregation a small part. I cannot split the 16 days further from public sources.

## Serving and launch day

What a user sees on launch day: one row per user, read by one request, with the opened counter on the side. `internal/store`, `internal/publish`, `internal/serve`, and ScyllaDB in Docker.

```
docker compose -f docker/compose.yml up -d scylla
go run ./cmd/publish -users 100000 -plays 10000000
go run ./cmd/serve
curl localhost:8080/wrapped/12      # a user ID from data/loadtest/ids.json
curl localhost:8080/opened
SCYLLA_HOST=127.0.0.1 go test ./internal/store
loadtest/run.sh 3000 && python loadtest/summarize.py
```

**Write the story before the marker.** A report is five stories (summary, top artists, top songs, top genres, twin) as JSON. A user is one partition: the stories sit under it by version and name, and a marker row says which version is live and how many stories it has. Publishing writes all the stories first, as one atomic batch, and the marker last, in one function (`store.Write`) so the rule lives in a single place. A reader reads the marker, then the stories it names, so it can never be pointed at a story that is not there yet, even while the next version is being written, and the old version stays readable until the marker moves. In Bigtable terms the user is the row key and `version:story` the column qualifier. Tests check that a failed story write never publishes a marker, that four readers hammering a user while eight versions are written never see a missing or mixed report, and that a marker promising more stories than exist is reported as an error, not half a report.

**Publishing.** 27,453 reports of 1.6 KB each (stories, fan standings, genres and twins computed with the pipeline built above) take 7 s to build and 3.3 s to write, 8,300 users a second with 32 writers.

**The counter.** Every report served adds one to a sharded counter. `/opened` returns a snapshot of it refreshed once a second, with a one-second `Cache-Control`, so screens never touch the shards.

**The launch load.** k6 ramps to a peak in 8 seconds, holds it for 30, then drops to a fifth for 12, with every request a different random user and one in ten loading the counter. The service, ScyllaDB (2 cores, 2 GB), and k6 all share this laptop's 12 threads, with the connection pool fixed at 8 before the load starts, as capacity is set up ahead of time and not scaled during. The limit on this setup is about 3,000 to 4,500 requests a second: at a 4,000 target the service delivered 3,200 a second with a p99 of 164 ms, and at 8,000 it delivered 4,500 with a p99 of 824 ms.

The same load at a 3,000 target, three ways, in two complete repetitions (first run, then second). Cold restarts ScyllaDB and drops the page cache of Docker's VM, so the first reads come from disk. Warm is the same server straight after. Pre-warmed is a restart followed by reading every report once. Latencies are for `/wrapped`; dropped is the requests k6 could not send in time because the service was saturated.

| Start      | Median          | p95             | p99             | Dropped      |
| ---------- | --------------- | --------------- | --------------- | ------------ |
| cold       | 41.6 / 28.0 ms  | 219 / 118 ms    | 353 / 167 ms    | 2,930 / 889  |
| warm       | 19.2 / 18.2 ms  | 45 / 79 ms      | 84 / 147 ms     | 90 / 622     |
| pre-warmed | 27.6 / 25.9 ms  | 71 / 67 ms      | 99 / 98 ms      | 99 / 127     |

- **A cold start costs about 1.5 times the median latency** and noticeably more at the tail (p99 167 to 353 ms against 84 to 147 ms), and the service falls behind the load: 889 to 2,930 requests dropped against 90 to 622 when warm.
- **Reading everything once before the launch removes most of it** and gives the steadiest tail: p99 was 99 and 98 ms in both runs, with 99 and 127 requests dropped. Spotify does the same thing by pre-scaling for the launch.
- **The runs are noisy.** The warm p99 was 84 ms once and 147 ms the other time, because the load generator, service and database compete for one CPU, so the gaps between cold and warm are real but their size is not precise. Two repetitions are not a benchmark.
- **This is a small dataset.** 27,000 reports are 45 MB and fit in any cache. At Spotify's 1.4 billion reports, about 2 TB at this size, no cache holds them all, so "warm" means the popular subset and the cold-start problem is for the whole fleet at once, which is why the reports were generated ahead of time and the data stores were scaled before the launch.

## Audio Twin, method A

Spotify's [newsroom post](https://newsroom.spotify.com/2026-12-02/wrapped-audio-twin/) and [interview](https://spotifyselects.substack.com/p/how-spotify-wrapped-helped-listeners) say only this: look at "an artist that's core to your usual sound and one that's most distinct from your regular rotation", and match you with a listener in another country who shares that combination, 18 and over only. Neither says how either artist is chosen, what happens when nobody shares your pair, or whether matches are mutual. So `internal/twin` makes those choices explicit and compares them:

- **core artist:** the one with the most minutes, or the steadiest one (played in the most different months, then most minutes).
- **distinct artist:** by tf-idf (a big share of your minutes, but rare among everyone), or the most played one outside your two favourite genres. Never the core artist.
- **matching:** group adults by their pair. A listener's twin is drawn from the others in the bucket who live in another country. Listeners nobody can match fall back to a shared core artist, then to a shared distinct artist. The pick is two binary searches, so a huge bucket costs the same as a small one.
- **reveal:** the twin's city, the time of day they usually listen, their star sign, and a gift track.

```
go run ./cmd/twin -users 100000 -plays 10000000
```

100,000 users, 27,453 eligible, 500,000 artists:

| Core / distinct         | Matched | Exact pair | Largest bucket | Alone | Mutual | Most picked | Same taste |
| ----------------------- | ------- | ---------- | -------------- | ----- | ------ | ----------- | ---------- |
| top minutes / tf-idf    | 79.3%   | 2.2%       | 9              | 96.7% | 12.8%  | 33          | 58%        |
| top minutes / off-genre | 91.9%   | 21.0%      | 185            | 76.0% | 17.0%  | 60          | 55%        |
| steadiest / tf-idf      | 79.8%   | 2.5%       | 10             | 96.2% | 12.9%  | 38          | 58%        |
| steadiest / off-genre   | 92.0%   | 21.0%      | 159            | 76.0% | 17.2%  | 62          | 55%        |

Matched means a twin in any round; exact pair means both artists shared; alone means nobody else has the pair. Same taste is the share of twins with the same main taste group as the listener; two random listeners share it 20% of the time.

- **The exact pair is rare.** Even the better definition gives an exact twin to only a fifth of listeners, so the fallbacks do most of the work (92% matched against 21% exact). Spotify's "same combination" only works at a population far larger than the catalogue. Fixing the catalogue at 50,000 artists with 400,000 users raises the exact pair to 41% and matched to 98.5%; with 500,000 artists and the same users it is 24% and 93%.
- **Distinct by tf-idf makes people unmatchable.** It picks artists almost nobody plays, so 97% of listeners have a pair nobody shares. The off-genre definition picks popular artists outside your taste, which many people share, and the biggest bucket grows from 9 to 185 listeners.
- **Core definitions barely differ** on this data, where favourites are steady. They would differ for listeners who binge.
- **Matches are one-way.** Only 13 to 17% of twins pick each other back, and one listener was chosen by up to 62 others. Forcing mutual pairs is the optional experiment on the roadmap.
- **The planted tastes come back out.** Twins share a main taste group 55 to 58% of the time against 20% by chance, and the superfans of a niche artist such as Tchakala VIP, who give it 40% of their plays, are matched with each other across countries (a test).

## Audio Twin, method B: embeddings

Method A needs two chosen artists to match exactly. Method B describes each listener by a short vector and looks for the nearest one in another country, so near misses still count.

**Embeddings (Go, `internal/embed`).** The listener-by-artist matrix holds `log(1 + minutes)` times `1 + ln(listeners / artist's listeners)`, so a lot of listening counts for more and a rare artist counts for more still (tf-idf). Implicit-feedback ALS factorises it into 64 numbers per listener and per artist: it alternates between solving every listener's vector with the artists fixed and every artist's with the listeners fixed, one small linear system per row, solved by Cholesky decomposition on all cores. An artist nobody played counts as a weak "no" rather than as missing data.

```
go run ./cmd/embed -users 100000 -plays 10000000
```

On 27,453 eligible listeners and 189,264 artists (1.1M listener-artist pairs), 64 factors and 8 rounds took 26 s on the dev laptop, and the loss fell from 1.46e8 after the first round to 6.9e7. A test checks that the loss never rises, and that listeners with the same main taste end up closer: mean cosine 0.51 within a taste group against 0.23 across.

`cmd/embed` writes NumPy files (`users.npy` and friends) that Python reads directly. Go's writer is checked against NumPy's reader with fixture files in `python/twin-ann/tests/fixtures`.

**The exact baseline (Python, `python/twin-ann`, managed by uv).** For each query, the cosine similarity to every adult in another country, by one matrix product. It is the true answer that approximate indexes will be measured against.

```
cd python/twin-ann
uv run python -m twin_ann.exact ../../data/embeddings --queries 2000
uv run pytest
```

On 23,081 adults it answers 8,100 queries a second. The nearest twin shares the listener's main taste group 75.9% of the time, against 20.2% for two random listeners and 55 to 58% for method A's pairs of artists. Two more candidate definitions come from the vectors: the played artist closest to a listener's own vector as the core, and the played artist farthest from the core as the distinct one. The comparison with method A comes after the approximate indexes.

### Approximate indexes: Annoy and Voyager

Brute force compares a listener with everyone. Two libraries avoid that: [Annoy](https://github.com/spotify/annoy), many random-projection trees that split the space by random hyperplanes (Spotify's own library), and [Voyager](https://github.com/spotify/voyager), a layered nearest-neighbour graph (HNSW) that a query hops down. Both are built over the adults only. Neither can skip a country, so a query asks for the `k` nearest and keeps the first one from another country.

```
cd python/twin-ann
uv run python -m twin_ann.bench ../../data/embeddings-400k --queries 1000 -k 400
uv run python -m twin_ann.bench ../../data/embeddings --augment 1000000
```

Recall@1 is how often the twin found is exactly the true nearest one; the ratio is its distance over the true distance. Real vectors, 107,355 eligible listeners, `k=400`, one query at a time:

| Index                    | Build  | Size    | Median query | Queries/s | Found | Recall@1 | Distance ratio |
| ------------------------ | ------ | ------- | ------------ | --------- | ----- | -------- | -------------- |
| exact, brute force       | -      | 26 MiB  | -            | 1,950 (batched) | 100% | 100% | 1.000          |
| Annoy, 10 trees          | 0.9 s  | 34 MiB  | 0.94 ms      | 1,060     | 99.6% | 75.2%    | 1.008          |
| Annoy, 50 trees          | 2.0 s  | 77 MiB  | 3.1 ms       | 324       | 99.7% | 96.5%    | 1.001          |
| Annoy, 100 trees         | 4.5 s  | 131 MiB | 5.2 ms       | 199       | 99.7% | 98.9%    | 1.000          |
| Voyager, M=16, ef=400    | 7.5 s  | 35 MiB  | 1.0 ms       | 1,010     | 99.8% | 94.3%    | 1.019          |

How they scale. The listeners beyond the first 23,000 are real vectors with added noise (see below), at the same settings: Annoy with 100 trees against Voyager with `ef=50`, `k=50`:

| Listeners (adults) | Index    | Build   | Size     | Median query | Recall@1 |
| ------------------ | -------- | ------- | -------- | ------------ | -------- |
| 27k (23k)          | Annoy    | 1.8 s   | 32 MiB   | 1.1 ms       | 94.0%    |
|                    | Voyager  | 1.7 s   | 9 MiB    | 0.17 ms      | 93.8%    |
| 250k (210k)        | Annoy    | 11.3 s  | 289 MiB  | 1.4 ms       | 85.8%    |
|                    | Voyager  | 31.7 s  | 81 MiB   | 0.38 ms      | 96.9%    |
| 1M (840k)          | Annoy    | 60.3 s  | 1,157 MiB | 2.1 ms      | 75.9%    |
|                    | Voyager  | 183.7 s | 324 MiB  | 0.31 ms      | 97.1%    |

- **Annoy's recall falls as the data grows** (94%, 86%, 76%) unless it gets more trees or a larger `search_k`, and both cost memory and time. Voyager holds at about 97% and its query time barely moves. Annoy builds 3 times faster; Voyager's graph is 3.5 times smaller.
- **Brute force is hard to beat at this size.** At 23,000 adults the exact search answers 5,300 to 6,300 queries a second, more than either index. The indexes only pay off beyond a few hundred thousand listeners: at 1M, brute force does 194 a second and Voyager 3,100.
- **A country filter after the search needs a deep search.** With `k=50`, 6 to 10% of real listeners get no twin at all, because their 50 nearest neighbours are all in their own country (taste groups are tied to countries, so a Japanese j-pop listener's neighbours are Japanese). At `k=400` it is under 0.5%, but Annoy's queries get 5 times slower.
- **Approximate twins can look better than exact ones.** At `k=50` the approximate twins share the listener's main taste group more often (83 to 87%) than the exact ones do (78%). The reason is that the misses cluster on listeners whose exact nearest neighbour is a taste mismatch: on the 23,000-listener vectors, the 60 queries (of 1,000) where Annoy found nothing or a different twin had exact twins that shared a taste only 3% of the time. At `k=400` the two agree (78 to 79%).
- **Not run:** 10M and 100M listeners. Annoy with 100 trees took 1.2 GB at 1M, so 10M would take about 12 GB of the 15.7 GB, and a Voyager build would take over half an hour. The augmented vectors are real ones plus noise (length 1.0, which gives a nearest-twin cosine of 0.61, close to the real 0.58), so they test scale and geometry, not taste, and their taste labels mean little.

## Audio Twin: method A against method B

Both methods on the same 27,453 eligible listeners (23,081 adults), plus the embedding-based definitions of the two artists.

```
go run ./cmd/compare
```

| Method                      | Matched | Round 1/2/3 | Mutual | Never chosen | Most chosen | Same taste | Superfans together |
| --------------------------- | ------- | ----------- | ------ | ------------ | ----------- | ---------- | ------------------ |
| A: top / tf-idf             | 79.3%   | 2/67/10%    | 16.2%  | 52.4%        | 33          | 58%        | 100%               |
| A: top / off-genre          | 91.9%   | 21/49/22%   | 18.5%  | 47.5%        | 60          | 55%        | 100%               |
| A: top / farthest           | 98.6%   | 3/67/29%    | 12.4%  | 40.9%        | 33          | 46%        | 100%               |
| A: central / off-genre      | 75.6%   | 0/0/75%     | 13.0%  | 51.2%        | 34          | 40%        | 0%                 |
| A: central, 20+ / off-genre | 96.6%   | 10/79/8%    | 31.1%  | 42.0%        | 26          | 70%        | 71%                |
| A: central, 20+ / farthest  | 98.9%   | 15/74/10%   | 30.3%  | 41.1%        | 15          | 69%        | 71%                |
| B: nearest vector (exact)   | 100%    | -           | 33.2%  | 47.8%        | 48          | 76%        | 22%                |
| B: forced mutual pairs      | 92.5%   | -           | 100%   | 7.5%         | 1           | 72%        | 20%                |

Same taste is the share of twins with the same main taste group (chance is 20%). Superfans together is the share of niche-artist superfans whose twin is a fan of the same artist. "Central" is the played artist closest to the listener's vector; "farthest" is the played artist farthest from the core in vector terms.

- **The planted tastes come back out in both, B better.** Vectors reach 76% against 55 to 58% for the count-based pairs, with chance at 20%.
- **Method A's exact pair barely matters.** Round 1, the pair Spotify describes, matches 2 to 21% of listeners. Most matches come from sharing only the core artist (round 2) or only the distinct one.
- **Picking the central artist needs a floor.** Without one, the factorisation gives an artist that a single person plays a vector fitted exactly to that person, so it looks closest to them whatever their taste. 75% of matches then happen only in round 3 and taste agreement falls to 40%. Requiring 20 listeners per artist fixes it.
- **The best of both: a vector-chosen core with bucket matching.** Central core (20+ listeners) with the off-genre distinct artist gives 70% taste agreement, 31% mutual matches and fewer picks per listener (most chosen 26 against 60), and still pairs 71% of the superfans of a niche artist. Pure vectors find those only 22% of the time: a superfan's vector averages their whole listening, so their nearest neighbour is a generic fan of the same taste, while an artist-pair bucket finds the person who plays the same niche artist.
- **Niche cross-country matches do occur.** A quarter to a third of the Canadian and French listeners with a Cameroonian-urban taste got a twin in Cameroon. That is no more than chance (45% if they had picked among the other listeners of that taste): similarity does not depend on country, and a taste shared by three countries is found equally in all three.
- **One-way twins.** Method B's nearest twin picks you back 33% of the time, method A's pairs 12 to 18%. In every method about half the listeners are nobody's twin and the most popular 1% receive 5 to 10% of the choices. Forcing two-way twins with a greedy pairing pairs 92.5% of listeners and costs 4% of the similarity (cosine 0.563 against 0.589).
- **Cost.** All of method A's matching, after the profiles both methods share, takes 50 to 250 ms. Method B adds a 28 s vector fit and 5.2 s to search 23,000 adults against each other, which grows with the square of the listeners: the approximate indexes above bring that to about a millisecond a query.

## The opened-Wrapped counter

The intro screen shows how many people have opened their Wrapped. Every open adds one, millions of screens read it, and the three readings above show its shape: a launch spike, then a long tail. Two parts, in `internal/counter` and `internal/launch`.

### The counter

Three designs for a counter that many cores add to and many screens read:

- **atomic:** one shared value. Every add from every core hits the same cache line, so cores take turns.
- **sharded:** 64 counters, each on its own cache line, and adds spread over them. Reading the total sums all 64.
- **cached:** a snapshot of the sharded total, refreshed on a timer. Readers load one number.

```
go test -run '^$' -bench . ./internal/counter
```

On 12 threads (the time is wall time per add across all goroutines, so lower is higher throughput):

| Design                          | Time per operation | Throughput   |
| ------------------------------- | ------------------ | ------------ |
| add, one shared atomic          | 27 ns              | 36M per s    |
| add, 64 padded shards           | 0.8 ns             | 1.2G per s   |
| read, sum of 64 shards, 8 writers running | 182 ns   | -            |
| read, cached value              | 0.9 ns             | -            |

Sharding makes adds 34 times faster and moves the cost to readers, which the cache then removes (210 times faster). The price is that a screen can be one refresh behind and never ahead. The jumps seen in the 7.5 second recording (+300 to +570 about once a second) fit a cached total.

### The launch curve

```
go run ./cmd/launch
```

The model is a launch spike plus a slower tail, each decaying exponentially. It is fitted to the first two readings and to the speed seen in the recording (about 600 per second on December 3), then asked to predict the third reading, on December 18, which it never saw.

- **Held-out reading:** predicted 369.6M, read 342.3M, so 8% too high.
- **The launch hour does not matter much.** Nobody wrote down when Wrapped went live on December 2, so the fit was repeated for launches from midnight to noon: the held-out error stays between 7.8% and 9.1%. The tail is pinned by the two later readings, and the launch hour only changes the size of the early spike (15,000 to 23,000 opens per second at launch).
- **The spike's length is an assumption**, set to a 2 hour decay. A longer spike launched late cannot be told apart from the tail, and the fit refuses it. A single power law was tried first and failed: it overshot the third reading by 31 to 42%.
- **Why it overshoots.** The real tail falls faster than one exponential. One likely cause is the time of day: the 600 per second was seen at 9:35 PM, probably above the day's average, which would overstate the tail. A rate about 1.3 times the daily average would close the gap. The readings cannot confirm it.

The simulation draws the opens second by second from the curve and feeds them through the sharded and cached counters. With a refresh exactly once a second, the screen jumps by 550 to 630 every second around the second reading; the recording showed jumps of 300 to 570, smaller and less even, so the real refresh is probably not a clean once a second.

## Counting distinct things

"How many different people played this?" is a distinct count, and exact answers get expensive: every distinct key has to be remembered. Three ways (`internal/distinct`, `internal/hll`):

- **exact, one set:** one map of everything seen.
- **exact, sharded:** every key is sent to the worker that owns its hash, and each owner keeps a set. The sets never overlap, so the counts add up.
- **HyperLogLog:** each worker hashes its keys into a small array of registers, keeping for each the longest run of leading zero bits seen. The count is estimated from those runs. Two sketches merge into exactly the sketch of both key sets together, by taking the larger of each register, so only the sketches travel.

```
go run ./cmd/bench -version distinct -workers 12 -users 1000000 -plays 100000000
```

Counting distinct listener-song pairs over 100M plays (42.6M distinct):

| Method                    | Wall time | Peak heap | Moved      | Result            |
| ------------------------- | --------- | --------- | ---------- | ----------------- |
| exact, one set            | 9.5 s     | 2,293 MiB | none       | exact             |
| exact, sharded, 12 workers | 1.8 s    | 3,233 MiB | 699 MiB    | exact             |
| HyperLogLog p=14, 12 workers | 0.13 s | under 1 MiB | 0.17 MiB | +1.94%, 16 KiB per sketch |

The sketch is 14 times faster than the sharded sets, moves 4,000 times fewer bytes, and its memory does not grow with the data. The price is an error of about 1 in 120 (the standard error for p=14 is 0.81%). This run's error was 2.4 standard errors, which happens; on nine other sketches over three datasets every error stayed within about one standard error, so it is chance, not bias.

The error depends on the precision (the number of registers, `2^p`) and not on how many things are counted:

| Distinct count | p=10 (3.25%, 1 KiB) | p=12 (1.62%, 4 KiB) | p=14 (0.81%, 16 KiB) | p=16 (0.41%, 64 KiB) |
| -------------- | ------------------- | ------------------- | -------------------- | -------------------- |
| 1,000          | +1.51%              | +2.91%              | +0.20%               | -0.14%               |
| 10,000         | +1.11%              | +5.07%              | +0.96%               | +0.17%               |
| 100,000        | +3.69%              | -1.43%              | -0.14%               | +0.71%               |
| 1,000,000      | +6.58%              | -2.06%              | +0.13%               | -0.65%               |
| 10,000,000     | -3.55%              | -3.40%              | +0.94%               | +0.99%               |

The +5.07% for p=12 at 10,000 is the known weak spot: a count of about 2.5 times the register count is where the estimator switches from counting empty registers to the harmonic formula, and plain HyperLogLog is biased there. HyperLogLog++ corrects it with an empirical table; this version does not.

## Top genres: three joins

Top genres means joining each listener's artists to an artist-to-genre catalogue (about two rows per artist) and summing minutes by genre. Three strategies, all returning identical results and counting the bytes that cross between workers (`internal/joins`):

- **broadcast hash:** every worker receives the whole catalogue and joins its own listeners. No shuffle of listeners, but one full copy and one hash table per worker.
- **shuffle hash:** both sides are sent to the worker that owns the artist, then hash-joined. Each side moves once, no worker holds more than its share.
- **sort-merge-bucket (SMB):** both sides were stored bucketed by artist and sorted, so the join is a merge scan per bucket: no shuffle, no hash table, no sort. The layout is the shuffle and sort the other joins do on every run, paid once when the data is written. The top-fan ranking needs listeners bucketed by artist anyway.

The two artist-keyed joins end with a second, smaller shuffle: their output is spread by artist, so partial sums travel to the worker that owns each user.

```
go run ./cmd/bench -version joins -workers 12 -plays 20000000
```

20M plays at 12 workers (2.3M listener-artist entries, 2.0M catalogue rows):

| Join                        | Wall time | Moved    | Peak heap |
| --------------------------- | --------- | -------- | --------- |
| broadcast hash              | 587 ms    | 183 MiB  | 1,662 MiB |
| shuffle hash                | 293 ms    | 85 MiB   | 703 MiB   |
| SMB, laying out the data    | 56 ms     | 46 MiB   | 170 MiB   |
| SMB, the join               | 244 ms    | 39 MiB   | 280 MiB   |

SMB's join is 17% faster than the shuffle join, moves less than half the bytes, and needs 2.5 times less memory, because it builds nothing. Its laying-out step plus the join moves exactly what the shuffle join does, which a test checks: the work is the same, moved to write time.

Broadcast looks worse the more workers there are, because every worker takes its own copy. On a smaller run (5M plays, catalogue 500k rows):

| Workers | Broadcast moved | Broadcast peak heap | Shuffle hash moved | SMB join moved |
| ------- | --------------- | ------------------- | ------------------ | -------------- |
| 4       | 15 MiB          | 138 MiB             | 15 MiB             | 5 MiB          |
| 12      | 46 MiB          | 408 MiB             | 21 MiB             | 10 MiB         |
| 64      | 244 MiB         | 1,736 MiB           | 26 MiB             | 14 MiB         |

Broadcast traffic and memory grow with the worker count, while the shuffle's traffic is bounded by the data. Broadcast earns its place when the catalogue is small and every worker already has room for it. Here the catalogue is only 16 MB, but each worker's hash table over it still costs far more than that. All three joins run in one process, where a shuffle is a memory copy, so wall times understate what the bytes would cost over a network.

## Top fans

"Top 0.05% of this artist's listeners" and "fan number 1,234" need a second shuffle: every user's total per artist moves to wherever that artist's listeners are ranked. A fan stands ahead of another if they played the artist longer, and on a tie the lower user ID wins, so every design gives identical answers. Listeners are eligible users only. Three placements, one ranking routine (`internal/fans`):

- **by artist:** an artist's listeners all go to one worker. A lookup touches one worker.
- **split all:** every artist is spread over every worker. Load is even, but a lookup asks every worker.
- **split hot:** only artists above a quarter of a fair share are spread. Most lookups stay on one worker.

```
go run ./cmd/bench -version fans -workers 12 -plays 20000000
```

20M plays: 2.3M listener-artist entries, and the standings of every eligible user's top 5 artists (269k lookups). At 12 workers:

| Design     | Wall time | Busiest worker vs average |
| ---------- | --------- | ------------------------- |
| by artist  | 101 ms    | 1.18x                     |
| split all  | 321 ms    | 1.00x                     |
| split hot  | 114 ms    | 1.18x                     |

With 12 workers the skew barely shows, and splitting every artist only costs time. The skew grows with the number of partitions, because the biggest artist is a fixed share of all entries while the fair share shrinks. The same entries over more partitions (busiest partition against the average):

| Partitions | by artist | split all | split hot |
| ---------- | --------- | --------- | --------- |
| 12         | 1.2x      | 1.0x      | 1.2x      |
| 128        | 3.0x      | 1.0x      | 1.3x      |
| 1,024      | 19x       | 1.1x      | 1.4x      |
| 8,192      | 148x      | 1.2x      | 1.8x      |

At the thousands of workers Spotify would use, one worker would hold 148 times the average if artists were kept whole, and the job would wait on it. Splitting only the hot artists keeps the balance and the cheap lookups. In the synthetic data, the superfans of a niche artist such as Tchakala VIP take the first ranks of its few listeners, as planted.

## Parallel designs

Three ways to spread the per-user work over cores, all reading through bounded channels (so a slow stage stalls its producers instead of piling up memory) and all producing exactly v1's reports:

- **shared map:** every aggregator appends to one map behind one mutex, locked per event
- **sharded maps:** 256 maps with one lock each
- **partition by user:** each user belongs to one owner, chosen by hashing the ID; producers route events to owners over channels, so owners keep private maps and take no locks

```
go run ./cmd/bench -version sharded -workers 1,2,4,8,12 -plays 20000000
```

20M plays for 200k users, events generated before timing so only aggregation is measured (`-preload`, the default). Wall time, with speedup over each design's own single worker in brackets. Single-threaded v1 takes 2.7 s on the same data and v0 takes 9.1 s. Runs on this laptop vary by about 10%.

| Workers | Shared map    | Sharded maps  | Partition by user |
| ------- | ------------- | ------------- | ----------------- |
| 1       | 3.00 s        | 3.18 s        | 3.51 s            |
| 2       | 2.20 s (1.4x) | 1.78 s (1.8x) | 1.74 s (2.0x)     |
| 4       | 2.26 s (1.3x) | 1.23 s (2.6x) | 1.24 s (2.8x)     |
| 8       | 2.20 s (1.4x) | 0.90 s (3.5x) | 0.88 s (4.0x)     |
| 12      | 2.27 s (1.3x) | 0.82 s (3.9x) | 0.77 s (4.6x)     |

The shared map is stuck at 1.3x from two workers on, because the lock is the bottleneck: the mutex profile (`-mutexprofile`) shows workers waiting on it for several times the length of the run. The other two reach 3.9x and 4.6x. This laptop has 12 threads but only 2 are fast cores, so a speedup near 12x was never possible. Sharded and partitioned are close because user IDs spread evenly over 256 shards. Heavy listeners and popular artists are the hot keys that should separate them, which the top-fan stage will test.

### Profiling

The first CPU profile (`-cpuprofile`) showed `BuildReport` taking about 80% of the aggregation, nearly all of it in three sorts of every user's events (by artist, by track, by time). Giving each day its own slot in an array removed the time sort, and deriving artist totals from the much smaller song list removed the artist sort. A micro-benchmark of one user (`go test -bench BuildReport ./internal/stories`) went from 22 to 13 microseconds at 100 plays, 309 to 149 at 1,000 plays, and 7.0 to 3.2 milliseconds at 18,000 plays. Single-threaded v1 dropped from 3.8 s to 2.7 s on the 20M-play run. The shared map's scaling got worse, not better, because the lock is now a larger share of the run: Amdahl's law.

### False sharing

`go test -bench Counters ./internal/falseshare` has eight goroutines each increment their own counter. With the counters packed side by side in a slice the run takes 1.15 s; with each counter padded to its own 64-byte cache line it takes 0.04 s, 27 times faster, though no two goroutines touch the same variable. The pipelines avoid this by keeping counters local to each goroutine and merging them once at the end.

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
