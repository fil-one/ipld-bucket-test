# Pail vs. MST at S3-Catalog Scale — Kick-off Benchmark

**Owner:** Hannah Howard &nbsp; **Date:** 2026-04-22 &nbsp; **Depth:** kick-off investigation, not definitive
**Working copy:** local scaffold (not yet git-initialized). Brief, design, tasks, and supporting findings live alongside the code.

---

## Executive summary

### What this is

The WA5 scoping brief for the S3-on-Forge MSP product proposes **Pail** — an IPLD-based key/value tree already in use in the Forge codebase for merkle-clock state — as the content catalog for an S3-compatible object store. Pail is novel; it hasn't been benchmarked at S3-catalog scale (1M–10M keys with prefix LIST), and the brief explicitly flags this as a high-risk area. The question WA5 needs answered before committing engineering budget is:

> Can Pail serve as the LIST index for a 10M-key S3-compatible catalog, or do we need a different structure?

We ran a kick-off comparison of Pail against **MST** (the Merkle Search Tree from Bluesky's atproto stack — a production-tested structure used in a similar role at much larger scale). We're not trying to be exhaustive; we're trying to generate enough evidence that a follow-up engineering team can make a confident call.

### Our going-in intuition

Both structures are trees of IPLD blocks. A lookup for a single key — `Get("bucket/2026/04/13/file.parquet")` — walks down the tree from the root, fetching one block at a time. **Each block fetch is a network round trip** against whatever blockstore actually holds the bytes (R2, S3, a peer node). The cost of an operation, under real-world latencies, is dominated by *how many block fetches it takes*, not by how fast the code is between fetches.

The two structures organize keys differently, and we suspected that difference would show up in fetch depth:

- **Pail** splits its blocks ("shards") based on **common character prefixes** in keys. Give it a narrow character space and many keys, and the shard chain from root to leaf can grow with how many characters the key has. We expected Pail's Get depth to scale roughly with key **length** — call it O(L), where L is key character-length — not with key count.
- **MST** places each key at a tree layer determined by the **hash of the key**. This is height-balanced by construction. We expected MST's Get depth to scale as O(log₁₆ n), where n is key count.

At realistic S3 key lengths (~40–50 characters) and realistic latencies, both of these were going to matter. Our expectation was: MST should beat Pail by a meaningful multiple on single-key Get, and the gap should widen under any latency model that makes each block fetch nontrivial.

### What we actually measured

We built a Go harness that:
1. Generates deterministic S3-style workloads at 100k and 1M keys (10M would fit the matrix but not the laptop — see caveats).
2. Populates both Pail and MST trees with the same keys, caches the populated trees to disk as fixtures, and reloads them for every benchmark scenario.
3. Interposes a **simulated-latency layer** between the backend and the blockstore, so each block fetch pays a configurable delay (modeling a network hop). A stackable LRU cache can sit above the latency layer.
4. Runs a matrix of `{backend × key-profile × scale × latency × cache × operation}` cells — 72 cells at 100k, 24 at 1M — and emits JSON.
5. Separately probes each fixture's structure: how many blocks does a Get actually fetch? A List? How many total blocks for n keys?

We settled on **1 ms base + 0–1 ms uniform jitter per block fetch** as our "realistic" latency. That's meant to represent a **same-region** R2/S3 round trip. Spoiler: that's probably the **best** case Forge will actually see in production, not the typical case — more on this below.

### What we found

**Headline**: at 1M keys, under 1–2 ms per block fetch, **MST is ~3× faster than Pail on every operation we measured**, in both key-format variants we tested.

| Operation | Pail (median) | MST (median) | Advantage |
|---|---|---|---|
| Get single key | **51 ms** | **17 ms** | MST **3.0×** faster |
| List prefix (1000 entries) | **848 ms** | **487–499 ms** | MST **1.7–1.8×** faster |
| Put single key | **111 ms** | **35 ms** | MST **3.2×** faster |

The gap is **not** driven by fast-vs-slow code; it's driven by **how many blocks each backend has to fetch to complete an operation**. Our structural probe shows exactly why:

- A single `Get` against **Pail** fetches ~**29 blocks** on average. Against **MST** it fetches ~**10**. 29 × 1.5 ms ≈ 44 ms (matches observed Pail), 10 × 1.5 ms ≈ 15 ms (matches observed MST). Latency is almost entirely network time.
- A prefix `List` returning 1000 entries fetches ~**500–780 blocks** for Pail, ~**260–290** for MST.
- Pail stores the same data in ~**3× more blocks** total (29 M blocks for 1M keys vs. MST's 10 M) because each Pail block is small (~84 bytes median) while MST packs ~100 keys into each larger block (~540 bytes median).

**Scaling behavior** confirmed the initial intuition almost exactly:

- **Pail Get depth is flat** — 29 blocks at 100k, still 29 at 1M. As predicted, its depth is governed by key character-length, not key count. So Pail's Get latency **doesn't grow** much with scale. Pail is not getting *worse* at 10M; it just starts out bad.
- **MST Get depth grew from 8 blocks at 100k to 10 blocks at 1M**, exactly matching the O(log₁₆ n) prediction. If we extrapolate, MST at 10M would be ~12 blocks deep, ~18 ms per Get — still comfortably ahead of Pail.

### About our 1 ms latency assumption

**1 ms per block fetch is an optimistic floor, not a realistic average.** That is roughly what we'd see if every Forge read hit blob storage in the same AWS region as the requester — and even then it hides tail latency. In production Forge spans multiple regions; R2 → client, R2 → read across regions, or piri-node → client are more commonly **10–100 ms per fetch**, sometimes more on the p99 tail.

If the real per-fetch latency is 10× our simulation, our measured numbers become:
- Pail Get: ~**510 ms**, Pail List: ~**8.5 seconds**.
- MST Get: ~**170 ms**, MST List: ~**5 seconds**.

Even the *best* backend blows through any interactive-latency expectation if we're doing 10 cross-region block fetches per Get. **The block-fetch count is where the leverage is — we need to pick the structure that minimizes it.** At realistic latencies the ratio stays the same but the absolute cost of each structural block becomes unignorable.

### WA5's 100 ms p99 LIST budget

The WA5 brief names `<100 ms p99 for prefix queries over 10M+ keys` as Pail's viability bar. **Neither backend meets that bar at 1M without a cache**, let alone at 10M. MST is closer (~500 ms p99 vs. Pail's ~900 ms) but still 5× over budget. Adding a cache that holds the hot prefix set brings both well under the bar, but only because our LIST benchmark reuses the same prefix every sample — the reported 99% cache hit rate is an artifact of the test, not a realistic LIST workload number. Hitting the WA5 bar at 10M will require a separate cache / index tier regardless of which backend we pick.

### Recommendation

**Adopt MST. Fork and re-brand the indigo MST package with a relaxed key validator.**

Going into this investigation, the "adopt MST" path looked costly because indigo's MST has a restrictive key format — exactly one slash, narrow ASCII subset, no Unicode — that doesn't match S3 object keys. That made the adopt-MST story look like "translate every S3 key at every API boundary forever," which is a real operational cost.

A side investigation during this kick-off established that **the key-format restriction in indigo MST is atproto convention implemented as validation — not a structural property of the MST algorithm**. The MST algorithm operates on raw key bytes at every step: hashing, comparison, walking, encoding. The restrictive validator lives in a single function that only the `Add` / `Update` paths call, and removing or relaxing it doesn't touch the tree algorithm, the hashing, the node encoding, the walk, or any read path. S3 object keys (multi-slash, broad punctuation, UTF-8, ≤ 1024 bytes) are structurally compatible with the algorithm as-is. A relaxed fork that replaces the validator (and rebrands the exported types to avoid atproto collision) handles native S3 keys with no adapter-boundary translation.

The estimated cost:
- **~1 engineer-week** for the relaxed, rebranded fork with the existing algorithm intact.
- **~1 additional engineer-week** for production tooling (diff/merge operations, traversal-GC).
- **Total: 1–2 engineer-weeks** to ship a Forge-native MST that takes S3 keys, at the quality of a well-understood adapted library.

A side benefit: indigo MST already serializes with `cbor-gen`, which is the direction the rest of the Forge Go codebase is moving (away from the reflection-based `go-ipld-prime`). Pail, by contrast, is on `go-ipld-prime` today — picking Pail here would mean swimming against the current serialization direction. Not a blocker, but it's a cost in the Pail column, not the MST column.

That's a better investment than trying to make Pail work here. Pail's one architectural advantage — Get depth that doesn't grow with key count — isn't load-bearing in this comparison, because MST's depth is already 3× shallower *at every scale we measured* and grows only logarithmically.

### What this report doesn't answer

- **10M direct measurement.** We didn't run the 10M matrix on this laptop because the fixtures would need ~200 GB of disk and we have ~171 GB free. The 100k → 1M trend is the evidence we rely on. A cloud VM rerun is a small, contained follow-up task.
- **Real concurrent-reader behavior.** Every scenario runs single-threaded. A multi-reader cache-sharing benchmark is the next thing to run if the recommendation lands.
- **Realistic LIST scatter workloads.** Our LIST benchmark samples the same prefix repeatedly. Real LIST traffic varies prefixes; cache hit rates will be lower and absolute LIST latency will be higher than what the cached columns suggest.
- **Cross-region blockstore latency.** Simulated at 1 ms; likely 10–100 ms in reality. This makes the case for MST stronger, not weaker.

---

## Background: what are we comparing?

**Pail** is an IPLD-native key/value tree already used inside the Forge codebase (notably in w3clock as the CRDT store behind the merkle clock). It organizes keys into "shards" by character-level common prefix: two keys that share an N-character prefix live in the same shard chain down from the root. Adding a new key whose prefix diverges at character K causes a new shard to be cut at that depth. As the key space fills in, the tree fans out wherever character diversity appears, and a shard can chain arbitrarily deep along a single prefix path.

**MST** (Merkle Search Tree) is a different IPLD-native key/value tree, originally developed for CRDTs and used in production at Bluesky's atproto stack to store all per-user repository state (posts, likes, follows, etc. — billions of entries across all users). Each key is hashed; the number of leading zero nibbles in that hash determines which tree layer the key lives in. This makes the tree height-balanced by construction: the depth to any key is bounded by O(log₁₆ n). Because the structure depends on a hash, not on the key bytes' structure, it's agnostic to key grammar.

**Why compare these two?** Pail is what WA5 wants to use. MST is the closest production-battle-tested IPLD alternative we can easily get our hands on — Bluesky runs hundreds of millions of keys through it in prod. Other candidates (prolly trees, HAMT, bbolt, SQLite) are deliberately **out of scope for this kick-off**; the harness is structured so adding them later is a self-contained adapter, but we didn't run them.

**Why do block fetches dominate?** In Forge's retrieval model, a backend's tree is stored as a DAG of content-addressed blocks in some blockstore (R2, S3, a peer node). When the backend walks its tree it fetches one block at a time from the blockstore. Each block fetch, in production, is a **network round trip**. Clever tree structures that minimize fetches per operation are what make decentralized storage interactive. Clever code that processes blocks faster on the CPU side is worth ~10–100µs per block; clever structure is worth ~1–100ms per block. The latter swamps the former.

---

## Methodology

### What we built

A Go module (`ipld-bucket-test`) containing:

1. **A common `Backend` interface** — `Put`, `Get`, `List(prefix, limit, cursor)` — with an adapter for each library. We chose to adapt each library to our interface rather than make our interface conform to each library's shape, so the interface expresses the catalog operations we actually care about.
2. **A lowest-common-denominator `Blockstore` interface** (`Get(CID) → bytes`, `Put`, `Has`). Both backends' internal block-reading paths plug into this.
3. **A `LatencyBlockstore` wrapper** that adds configurable latency — fixed base plus a jitter distribution (constant, uniform, normal) — per block fetch. This is how we model the "every block is a network call" cost.
4. **A stackable LRU cache** between the backend and the latency layer, so cache hits don't pay the simulated network cost.
5. **A workload generator** that produces deterministic S3-style keys at a given scale and seed, in two profiles: `nested-s3` (`bkt03/2026/04/13/file-0000123.parquet` — multiple slashes) and `flattened` (`bkt03/2026_04_13_file-0000123.parquet` — one slash). Both profiles use the same underlying logical paths so results across them are directly comparable.
6. **A [`cmd/bench`](https://github.com/fil-one/ipld-bucket-test/blob/main/cmd/bench) harness** that runs a configured matrix of scenarios and emits JSON.
7. **A [`cmd/structstats`](https://github.com/fil-one/ipld-bucket-test/blob/main/cmd/structstats) probe** that loads a populated fixture and counts blocks fetched per Get / per List to characterize each tree's shape directly.

### Why "simulate latency" instead of use real R2

Real R2 / S3 latency is highly variable (region, load, TCP warmup, etc.). For a kick-off comparison we want the backend choice to be the independent variable, not cloud infrastructure weather. Simulation gives us a controlled per-fetch cost, so differences in observed operation latency map cleanly back to differences in blocks-fetched. We validated the model by checking that measured latency ≈ (blocks fetched) × (simulated delay per fetch) + small CPU overhead — it does, within noise.

### Latency model

We primarily ran at two latency settings:

- **`zero`**: no added delay. Isolates serialization-and-CPU overhead (Pail uses `go-ipld-prime`, MST uses `cbor-gen`).
- **`sim_net`**: 1 ms base + 0–1 ms uniform jitter = 1.5 ms mean per fetch. Intended to represent a **same-region R2** round trip. Real cross-region would be 10–100× higher.

The 1.5 ms figure is deliberately optimistic. We want to show the gap under **best-case** conditions; if MST wins by 3× at 1.5 ms/fetch, it wins by the same ratio at 15 ms/fetch — with **ten times larger absolute consequences** in production.

### Matrix actually run

| Config | Scale | Cells | Status |
|---|---|---|---|
| [`configs/full-matrix-small.yaml`](https://github.com/fil-one/ipld-bucket-test/blob/main/configs/full-matrix-small.yaml) | 100k | 72 ({2 backends × 2 profiles × 3 ops × 2 latency modes × 3 cache sizes}) | Complete → [`results/small.json`](https://github.com/fil-one/ipld-bucket-test/blob/main/results/small.json) |
| [`configs/reduced-1m.yaml`](https://github.com/fil-one/ipld-bucket-test/blob/main/configs/reduced-1m.yaml) | 1M | 24 (sim_net only, {no cache, large cache}) | Complete → [`results/medium.json`](https://github.com/fil-one/ipld-bucket-test/blob/main/results/medium.json) |
| [`configs/reduced-10m.yaml`](https://github.com/fil-one/ipld-bucket-test/blob/main/configs/reduced-10m.yaml) | 10M | 24 | **Not run on this laptop.** Fixtures would need ~200 GB; 171 GB free. The 100k → 1M trend is the evidence for our extrapolation. Follow-up on a cloud VM. |

**Hardware:** Apple M3 Max, 16 cores, 36 GB RAM, Go 1.26.0, darwin/arm64. Every JSON result carries its own `env` block for later attribution.

### Measurement caveats we know about

An independent code review of the measurement infrastructure ran before we collected data. The findings it flagged were either fixed in the harness before we ran, or are documented below so readers know what to discount:

- **PUT sample keys live inside the populated namespace**, not in a disjoint prefix. An earlier version of the harness synthesized PUT keys as `harness-chain/N` which would have understated Pail's PUT cost (inserting into a fresh subtree instead of the realistic S3-shaped one). The published numbers use `SyntheticPutKey(profile, i)` which places inserts into the same bucket/date structure as the populated keys.
- **Cache warmup** — when a cache is configured, the harness runs a warmup phase equal to `min(2 × cache_size, samples/10)` and discards those measurements. Without this, cache scenarios at small sample counts would conflate cold-cache misses with cache-doesn't-work.
- **PUT tree drift** — each PUT adds a key, so after 1000 PUT samples the tree has 1000 extra entries vs. sample 0. At 100k–1M scale that's a 1% or 0.1% relative change, within noise. Treat PUT percentiles as "approximately steady-state."
- **LIST hit-ratio artifact** — our LIST benchmark calls `List(root, prefix="", limit=1000, cursor=nil)` every sample. The same set of blocks answers every call, so after warmup the cache is ~99% hot against that exact walk. Production LIST traffic scatters across many prefixes; real cache hit rates would be much lower. **The cached LIST latencies are a best case, not a production prediction.**
- **GC / STW noise** — `runtime.ReadMemStats` is called around every sample to capture allocations. Its ~0.5 ms stop-the-world is excluded from the reported latency timer but adds variance between samples. Noticeable at zero-latency; rounding error under sim_net.
- **Laptop ≠ cloud VM** — M3 Max is not representative datacenter hardware. Thermal throttling and scheduler noise add jitter. Ratios reproduce; absolute numbers will shift on cloud re-run.
- **MST is benchmarked through a key-transform adapter, not a forked MST.** To make S3-shaped keys pass indigo MST's single-slash validator without modifying the library, our adapter prepends `C/` and replaces every `/` with `~` before the key is handed to MST — e.g. `bkt00/2026/04/13/file-001.parquet` becomes `C/bkt00~2026~04~13~file-001.parquet` inside the tree. This has two consequences the reader should keep in mind:
  - **"MST nested" and "MST flattened" are both single-slash inside MST.** MST never literally sees a nested S3 path; the transform flattens it first. The ~5% delta we report between the two MST profiles comes from UTF-8 byte-length differences after transform, not from tree-structural differences. The "key format barely matters" observation is therefore partly an artifact for MST (the transform normalizes both profiles to the same byte shape), though for Pail — which sees both profiles untransformed — it is a genuine structural finding.
  - **The recommendation is to ship a different artifact than the one measured:** a relaxed-validator fork that consumes raw S3 keys, not a transform-at-adapter over unmodified MST. The extrapolation is safe because MST's algorithm (hashing, comparison, walking, encoding) operates at the raw-byte level — our transform preserves byte-lex ordering within the restricted key alphabet, so the algorithmic behavior we measured is the algorithmic behavior a forked MST would exhibit on raw keys. A narrow re-run of the benchmark against the actual fork is item 1 of the follow-up work to close this gap empirically.

---

## Results

### Latency under simulated network (1.5 ms mean/fetch, no cache)

**Get (single key), p50 in ms:**

| Backend | Profile | 100k | 1M | 100k→1M | 100k p99 | 1M p99 |
|---|---|---:|---:|---:|---:|---:|
| Pail | nested | 51.25 | 51.24 | **1.00×** | 58.26 | 60.53 |
| Pail | flattened | 55.84 | 51.62 | 0.92× | 62.33 | 63.63 |
| MST | nested | 14.99 | 17.14 | 1.14× | 17.66 | 20.05 |
| MST | flattened | 15.36 | 17.50 | 1.14× | 17.95 | 22.54 |

Pail Get latency is essentially flat across a 10× increase in key count. MST's grew by exactly one block's worth of latency (one extra block fetch × 1.5 ms ≈ +1.5 ms). Both match the structural model perfectly.

**List (prefix="" limit=1000), p50 in ms:**

| Backend | Profile | 100k | 1M | 100k p99 | 1M p99 |
|---|---|---:|---:|---:|---:|
| Pail | nested | 1364 | 849 | 1391 | 898 |
| Pail | flattened | 1497 | 847 | 1543 | 873 |
| MST | nested | 496 | 487 | 515 | 499 |
| MST | flattened | 448 | 499 | 462 | 514 |

Pail LIST actually gets *cheaper* at higher scale (782 → 483 blocks walked to reach 1000 entries), because the tree is wider and the walk terminates sooner. MST's LIST block count is nearly flat.

*p99 method note:* LIST runs at n=100 samples per cell, so the reported p99 is the 99th-ranked sample (`sort → index 98`). The single max sample in each Pail 1M LIST cell sits well above the reported p99 — 1.38 s (nested) and 1.98 s (flattened), vs. the ~900 ms p99 — attributable to GC / stop-the-world events on the laptop. A production re-run at higher sample counts (n=1000) on cloud hardware is the clean way to pin the tail; the present values should be read as "p99 on a noisy laptop at modest sample count," not as the final production p99. GET and PUT sample at n=1000 so their p99s are less ambiguous.

**Put (single key insert), p50 in ms:**

| Backend | Profile | 100k | 1M | 100k p99 | 1M p99 |
|---|---|---:|---:|---:|---:|
| Pail | nested | 110.4 | 111.4 | 117.6 | 119.0 |
| Pail | flattened | 122.0 | 111.5 | 130.0 | 119.6 |
| MST | nested | 29.1 | 35.3 | 35.6 | 41.5 |
| MST | flattened | 31.9 | 35.3 | 37.9 | 41.1 |

A Pail Put rewrites every shard from the modified leaf up to the root (~29 shards, each read-then-written). MST rewrites only the log₁₆(n) ≈ 10 nodes on the path.

**Key format (nested vs. flattened) barely matters — but read this carefully, because the two backends see it differently.** For **Pail** the observation is a genuine structural finding: Pail receives both profiles untransformed, produces identical block counts and depths for each, and the going-in concern that nested S3 paths would hurt Pail more than flattened ones — because of slash-directed fan-out — didn't play out. Pail shards on characters, not slashes, and both grammars produce similar character-diversity patterns. For **MST**, both profiles are pre-flattened by our adapter's key transform (see the MST adapter caveat in Methodology), so "MST nested" and "MST flattened" are the same single-slash byte shape inside the tree — the ~5% profile delta for MST is UTF-8 length noise, not a structural finding. A vendored/forked MST consuming raw nested keys would need a separate measurement to conclude anything about format sensitivity; we didn't run it in this kick-off.

### Structural metrics — the root cause

Measured by [`cmd/structstats`](https://github.com/fil-one/ipld-bucket-test/blob/main/cmd/structstats), which wraps each backend's blockstore in a counter.

| Fixture | Total blocks | Blocks per key | Block size p50 | Block size max | Get depth mean | Get depth p99 | Blocks per List(1000) |
|---|---:|---:|---:|---:|---:|---:|---:|
| Pail nested, 100k | 2,853,362 | 28.5 | 84 B | 676 B | 29.3 | 31 | 782 |
| Pail flattened, 100k | 2,853,362 | 28.5 | 84 B | 676 B | 29.3 | 31 | 782 |
| MST nested, 100k | 792,378 | 7.9 | 537 B | 4.1 KB | 7.7 | 8 | 260 |
| MST flattened, 100k | 867,299 | 8.7 | 442 B | 4.1 KB | 8.6 | 9 | 257 |
| **Pail nested, 1M** | **28,827,804** | **28.8** | **84 B** | **641 B** | **29.3** | **31** | **483** |
| **Pail flattened, 1M** | **28,827,804** | **28.8** | **84 B** | **641 B** | **29.3** | **31** | **483** |
| **MST nested, 1M** | **10,025,336** | **10.0** | **535 B** | **4.9 KB** | **9.7** | **10** | **279** |
| **MST flattened, 1M** | **9,402,487** | **9.4** | **540 B** | **4.4 KB** | **9.7** | **10** | **286** |

Reading this table is the quickest way to understand the whole result. Pail stores the same data in **3× as many blocks as MST**, with each block ~1/6 the size. A Get walks ~29 of those Pail blocks vs. ~10 MST blocks. That's the whole story — everything else is arithmetic.

### Zero-latency results — the serialization comparison

When per-fetch delay is zero, the only thing left is CPU: block decode, tree-walk code, memory allocation. This isolates the serialization-stack difference. Pail uses `go-ipld-prime`, which is reflection-based; MST uses `cbor-gen`, which generates struct-specific codecs at build time.

Pail Get at 100k zero-latency: ~65–67 µs p50.
MST Get at 100k zero-latency: ~30–33 µs p50.

Pail is ~2× slower per block on CPU work. Across 29 block fetches that's ~1.9 ms of CPU per Get; for MST's 9 fetches that's ~0.3 ms. Under sim_net where per-Get total is 50+ ms, that ~2 ms of CPU overhead is about 4% of total cost — a rounding error.

**Don't chase this.** The brief called out that porting Pail to `cbor-gen` was a tempting optimization. It would cut 4% off Pail's latency, not 66%. The performance gap is **structural** (29 blocks vs 10), not serialization.

### Cache behavior

With a 2000-block LRU cache at 1M keys, under sim_net:

| Scenario | Cached p50 | Observed hit ratio |
|---|---:|---:|
| Pail-*-get | 25.0–25.1 ms | ~52% |
| MST-*-get | 7.5 ms | ~55–56% |
| Pail-*-list | 1.0–1.5 ms | 99% (artifact — see caveats) |
| MST-*-list | 0.7 ms | 99% (artifact) |
| Pail-*-put | 56.1–56.3 ms | 99.97% |
| MST-*-put | 18.0–18.2 ms | 99.9% |

Three takeaways:

1. **At a matched hit ratio (~52–55%), MST is still 3.3× faster than Pail on Get.** The cache halves the latency of both but doesn't shift their ratio. A cache cannot fix a depth problem; it can only soften it.
2. **Cache sizing reality check:** 2000 blocks holds ~170 KB for Pail (~1800 bytes of actual key data at 84 B/block) or ~1 MB for MST. The full tree at 1M keys is 5–6 GB. For a cache to hold the full working set of a realistic S3 catalog we're talking **tens of GB** per backend per node, and the sizing depends on the prefix hotness distribution, which we didn't measure.
3. **LIST caching is deceptive in this data.** 99% hit rate is because we replay the same prefix every sample. Production LIST traffic varies prefixes; real hit rates on a 2000-block cache would be far lower, possibly under 10%. **The cached LIST columns are best-case, not a production prediction.**

### WA5 budget check

WA5 names `<100 ms p99 for prefix queries over 10M+ keys` as the Pail-viability bar.

| | p99 LIST at 1M (no cache) | Extrapolation to 10M |
|---|---:|---:|
| Pail | 873–898 ms | ~600 ms |
| MST | 499–514 ms | ~450 ms |
| **Target** | **100 ms** | **100 ms** |

*How the 10M extrapolation works:* `p99 ≈ (blocks walked) × (per-fetch latency)`, with per-fetch latency held constant at 1.5 ms. For Pail, the LIST walk for `limit=1000` got *cheaper* from 100k (782 blocks) to 1M (483 blocks) as the tree grew wider — extrapolating to 10M we'd expect the walk count to drop again into the ~300–400 block range, so ~450–600 ms. For MST the walk count is already nearly flat (260 → 280 across 10× scale) so at 10M we'd expect ~300 blocks × 1.5 ms ≈ ~450 ms. The extrapolation is *structural* (block counts) not empirical — it assumes nothing weird happens in the GC or paging path at 10M scale, which is exactly the kind of assumption a cloud-VM re-run at 10M would validate. The relative ranking (MST beats Pail; neither hits the target) is robust to reasonable variations in the per-fetch cost; absolute numbers are only a model.

**Neither backend hits the budget uncached** at 1M or 10M. Cached against a narrow hot-prefix set, both clear the bar — but that workload shape is a best-case artifact of our LIST benchmark, not a realistic production pattern.

The WA5 viability question for prefix LIST is therefore: **can infrastructure provide a cache tier or secondary index large and hot enough to hold the real working set?** That's an infra question, not a choice-of-structure question, and it's the same question regardless of whether we pick Pail or MST. MST gets us halfway to the target unassisted; Pail does not. If the realistic LIST use case is a small number of heavily-hit prefixes (per-customer root walks), a moderate cache makes either backend viable. If it's many-prefix scanning, neither backend makes it without a separate prefix index — e.g. an IPNI-style advertised prefix map or a flat sorted-key sidecar in R2. That's a well-known engineering pattern and orthogonal to this comparison.

---

## Why the story hangs together

Putting the pieces together: Pail's structural choice (character-level common-prefix sharding) optimizes for a *different* property than we care about here. It optimizes for **depth independent of key count**, which is a valuable property in some settings — e.g. unbounded-key CRDTs where you don't know how n will grow. But when your keys have bounded character length (S3 keys cap at 1024 bytes; ours are ~50), and your cost function is dominated by per-block network latency, what matters is the absolute number of blocks per operation, not whether that number grows with n.

MST's structural choice (hash-based layer placement) gives you a depth that starts low and grows slowly. At 100k keys MST is 3.6× shallower than Pail. At 10M keys MST is still ~2.4× shallower. At every scale we extrapolated to, MST wins.

The question to ask, if you want to disagree with this recommendation, is: **what workload gives Pail an advantage?** We see one: very long keys at enormous scale, where O(L) eventually would be less than O(log n) in the extreme. For S3 catalogs that crossover never comes — at L = 50 chars and n = 10M, O(log₁₆ n) ≈ 12 and O(L / split_factor) ≈ 29.

---

## Follow-up work (well-scoped)

1. **Forge-native MST fork.** Strip the validator, rebrand the exported types, keep the algorithm. Verify with a contract-suite green against native S3 keys. ~1 engineer-week.
2. **Cloud-VM rerun at 10M.** Same configs on a 256-GB-disk machine. Confirms the structural extrapolation (or surfaces GC / fixture-load surprises).
3. **Concurrent-reader benchmark.** N goroutines against the same tree with a shared cache. Tells us whether block-cache sharing saturates at realistic Forge concurrency.
4. **Realistic LIST scatter-workload.** Replace the fixed-prefix LIST with a Zipfian-distributed prefix generator. This is the benchmark that tells us whether a cache tier actually meets WA5's LIST bar.
5. **Secondary-index prototype.** If LIST can't be cached fast enough against a single backend, spec a flat sorted-key sidecar or a prefix-advertised IPNI index. Orthogonal to Pail vs. MST.
6. **Real-latency validation.** Re-run a narrow slice of the matrix against real R2 (not simulated), in-region and cross-region. Sanity-check that the latency distribution we simulated matches real-world tail behavior.

---

## Appendices

### A. Repo layout

- [`cmd/bench/`](https://github.com/fil-one/ipld-bucket-test/blob/main/cmd/bench) — benchmark harness CLI
- [`cmd/structstats/`](https://github.com/fil-one/ipld-bucket-test/blob/main/cmd/structstats) — structural-stats probe (the [`results/struct/`](https://github.com/fil-one/ipld-bucket-test/blob/main/results/struct) tables)
- [`configs/full-matrix-small.yaml`](https://github.com/fil-one/ipld-bucket-test/blob/main/configs/full-matrix-small.yaml) — 100k full matrix
- [`configs/reduced-1m.yaml`](https://github.com/fil-one/ipld-bucket-test/blob/main/configs/reduced-1m.yaml) — 1M reduced matrix
- [`configs/reduced-10m.yaml`](https://github.com/fil-one/ipld-bucket-test/blob/main/configs/reduced-10m.yaml) — 10M reduced matrix (not run on this laptop)
- [`internal/backend/`](https://github.com/fil-one/ipld-bucket-test/blob/main/internal/backend) — `Backend` interface + contract suite
- [`internal/backends/pail/`](https://github.com/fil-one/ipld-bucket-test/blob/main/internal/backends/pail) — go-pail adapter
- [`internal/backends/mst/`](https://github.com/fil-one/ipld-bucket-test/blob/main/internal/backends/mst) — indigo MST adapter (with the "C/" + `/`→`~` key-transform layer)
- [`internal/blockstore/`](https://github.com/fil-one/ipld-bucket-test/blob/main/internal/blockstore) — in-memory blockstore interface and impl
- [`internal/latency/`](https://github.com/fil-one/ipld-bucket-test/blob/main/internal/latency) — latency interposer + jitter distributions
- [`internal/cache/`](https://github.com/fil-one/ipld-bucket-test/blob/main/internal/cache) — LRU cache wrapper
- [`internal/workload/`](https://github.com/fil-one/ipld-bucket-test/blob/main/internal/workload) — deterministic key/value generator, two profiles
- [`internal/harness/`](https://github.com/fil-one/ipld-bucket-test/blob/main/internal/harness) — scenario runner
- [`internal/fixtures/`](https://github.com/fil-one/ipld-bucket-test/blob/main/internal/fixtures) — on-disk fixture cache for populated trees
- [`results/small.json`](https://github.com/fil-one/ipld-bucket-test/blob/main/results/small.json) — 100k matrix raw results (72 cells)
- [`results/medium.json`](https://github.com/fil-one/ipld-bucket-test/blob/main/results/medium.json) — 1M matrix raw results (24 cells)
- [`results/struct/`](https://github.com/fil-one/ipld-bucket-test/blob/main/results/struct) — per-fixture structural stats

### B. How to rerun

```sh
go run ./cmd/bench -config configs/full-matrix-small.yaml -output results/small.json -fixture-dir fixtures/small
go run ./cmd/bench -config configs/reduced-1m.yaml        -output results/medium.json -fixture-dir fixtures/medium
go run ./cmd/bench -config configs/reduced-10m.yaml       -output results/10m.json    -fixture-dir fixtures/10m  # needs ~200 GB free
go build -o bin/structstats ./cmd/structstats
./bin/structstats -fixture-dir fixtures/medium -backend pail -profile nested-s3 -scale 1000000
```

### C. Environment

- Apple M3 Max (16 cores), 36 GB RAM, macOS Darwin 24.4.0
- Go 1.26.0, darwin/arm64
- go-pail: `github.com/storacha/go-pail@v0.x`
- indigo MST: locked to `github.com/bluesky-social/indigo` version `0.0.0-20260417172304`

### D. Reviewer notes addressed

An independent pre-run review of the measurement infrastructure flagged several correctness and methodology concerns. The two highest-severity items (PUT samples were inserting into a disjoint key prefix instead of the populated S3 tree; cache scenarios had no warmup phase, so early-sample cold misses polluted the reported latencies) were implemented in the harness before these runs. The medium-severity items (PUT tree drift across samples; `ReadMemStats` stop-the-world between samples) are documented in the Methodology → Caveats section above. Low-severity cleanup items (CPU-string detection, a defer/close pattern, input validation on a jitter distribution) were either applied or judged immaterial to measurement integrity.
