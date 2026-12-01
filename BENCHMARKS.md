# Benchmarks

This document explains how to run ygo's benchmark suite, what each tier
measures, and reports real numbers from a local run. It complements the
per-file benchmark docs (`crdt/bench_test.go`, `crdt/bench_heavy_test.go`,
`provider/websocket/scale_bench_test.go`, `provider/websocket/scale_probe_test.go`,
`persistence/scale_bench_test.go`, `cluster/relay_bench_test.go`,
`benchmarks/b4_test.go`), which document individual scenarios in detail.

## Methodology

**Reference machine** (all numbers in this document, unless noted otherwise):

```
$ uname -a
Darwin Nimits-MacBook-Pro.local 25.5.0 Darwin Kernel Version 25.5.0: Tue Jun  9 22:28:34 PDT 2026; root:xnu-12377.121.10~1/RELEASE_ARM64_T6041 arm64
$ sysctl -n machdep.cpu.brand_string hw.ncpu hw.memsize
Apple M4 Max
16
51539607552   # 48 GiB
$ go version
go version go1.26.5 darwin/arm64
```

- **Apple M4 Max, 16 cores, 48 GiB RAM, macOS (Darwin 25.5.0), go1.26.5 darwin/arm64.**
- Every table below is labeled with this machine. Numbers from a different
  machine (CI's `ubuntu-latest` runners, a teammate's laptop, target
  production hardware) will differ — do not treat these as portable SLAs,
  treat them as a baseline for `benchstat` regression comparison on *this*
  machine, and re-run locally before trusting an absolute number for
  capacity planning.
- CI (`.github/workflows/benchmark.yml`) uses `-count=5` on the PR gate, where
  `benchstat` needs enough samples to report a meaningful confidence interval
  and actually gates a decision. The nightly heavy tier uses `-count=3`: `crdt`
  alone costs ~6.5min per sample, so six samples did not fit in the run, and a
  drift artifact produced every night is worth more than six samples in a run
  that never finishes.
- This document's numbers use `-count=3` (light tier) and `-count=1`
  (`-benchtime=10x`, heavy tier) — enough to sanity-check the shape of the
  numbers, not a substitute for `benchstat old.txt new.txt` when evaluating a
  real performance change.
- **Determinism:** every randomized scenario in this suite seeds its PRNG
  from a fixed constant (`rand.New(rand.NewSource(<const>))`) — never
  unseeded `math/rand` or a wall-clock seed. Re-running any benchmark here
  exercises the exact same operation sequence every time; only timing
  varies.

## Run tiers

### Light (PR gate)

Runs on every PR touching `crdt/`, `encoding/`, `benchmarks/`, or the
workflow file itself (see `.github/workflows/benchmark.yml`). Sizes are
bounded (≤ ~2000 ops) so this stays fast enough for the PR gate.

```
go test -bench=. -benchmem ./...
```

### Heavy (nightly + manual)

Gated behind the `benchheavy` build tag. 100k-scale engine benchmarks,
concurrent-conflict scenarios (B2/B3), persistence flush-cost scaling,
relay fan-out/backpressure, and websocket broadcast fan-out. Too slow for
the PR gate; runs nightly on a cron schedule and on demand
(`workflow_dispatch`).

```
go test -tags benchheavy -bench=. -benchtime=10x -benchmem -count=3 -timeout 90m ./...
```

`-benchtime=10x` is required, not optional. These benchmarks are built for a
fixed small iteration count; letting Go auto-scale `b.N` pushes `crdt` and
`persistence` past the default 10m per-package test timeout, and drives
`BenchmarkBroadcastFanout` into back-pressure — its peers cannot drain what an
unthrottled producer enqueues, so the slow-peer policy closes them, the emptied
room is evicted, and the broadcast fails with "room not found". This recipe
omitted the flag until 2026-08-05, and every nightly run from 2026-07-31 onward
failed as a result. `-timeout` is explicit for the same reason: the default is a
silent 10m.

### Scaling probe (nightly + manual)

Not a benchmark — a measurement harness (`TestScaleProbe`) that creates N
rooms directly (bypassing real peer connections) and reports heap/sys
memory, goroutine count, and RSS (Linux only, via `/proc/self/status`) at
that room count, to spot `O(rooms)` growth in server-side resource usage.

```
go test -tags benchheavy -run TestScaleProbe -v ./provider/websocket/
```

By default `TestScaleProbe` runs at both 1,000 and 10,000 rooms. Override
with `SCALE_PROBE_N` to run a single size instead — set it lower (e.g.
`200`) for a quick laptop smoke run, or higher to approximate production
room counts:

```
SCALE_PROBE_N=200 go test -tags benchheavy -run TestScaleProbe -v ./provider/websocket/
```

## Results

All numbers below are from the reference machine described in
**Methodology**, `go1.26.5 darwin/arm64`. `ns/op`, `B/op`, `allocs/op` are
per Go's `testing.B` convention (per-iteration, amortized over `b.N`).

### Light tier

`go test -bench=. -benchmem -count=3 ./crdt/ ./encoding/ ./sync/ ./awareness/`
completed in full (`crdt` 963s — dominated by the pre-existing
`BenchmarkSearchMarker_*_100k_*` scenarios re-run 3x, not by anything added
in this task; `encoding` 70s, `sync` 16s, `awareness` 92s — all `PASS`).
Representative results below (one of the 3 samples per benchmark; given the
fixed-seed scenarios the 3 samples cluster tightly except where noted):

**`crdt` — B1-style engine benches (mirrors `dmonad/crdt-benchmarks` shapes) + wire encode/decode:**

| Benchmark | ns/op | B/op | allocs/op |
|---|---|---|---|
| `YText_Insert` | 1,325 | 1,256 | 16 |
| `YText_InsertBulk` | 2,287 | 1,352 | 16 |
| `YText_Delete` | 1,544,071† | 1,360,004 | 14,000 |
| `YText_Prepend` | 214,750 | 467,681 | 8,068 |
| `YText_RandomInsert` | 763,029 | 508,121 | 10,053 |
| `YText_InsertThenDelete` | 28,339,417 | 3,230,249 | 38,059 |
| `YText_WordInsert` | 20,594,592 | 2,483,694 | 32,034 |
| `YText_MixedEdits` | 1,837,221 | 361,064 | 7,001 |
| `YText_Format` | 2,742 | 2,535 | 32 |
| `YText_ApplyDelta` | 4,396 | 2,592 | 37 |
| `EncodeStateAsUpdateV1` | 41,873 | 23,899 | 16 |
| `ApplyUpdateV1` | 121,962 | 228,478 | 3,087 |
| `EncodeStateAsUpdateV2` | 52,267 | 56,328 | 40 |
| `ApplyUpdateV2` | 123,423 | 231,239 | 3,114 |
| `MergeUpdatesV1` | 138,561 | 273,811 | 3,258 |
| `YMap_Set` | 22,119 | 33,760 | 438 |
| `YArray_Push` | 102,039 | 123,920 | 1,508 |
| `TwoPeerConvergence` | 20,063 | 29,737 | 406 |
| `ConcurrentSamePositionInsert/peers=400` | 7,579,318 | 12,314,931 | 14,659 |
| `ObservedTxn_Apply` | 1,750 | 1,738 | 22 |
| `ObservedTxn_ApplyBaseline` | 858.3 | 1,242 | 16 |

† `YText_Delete` benchmarks a ~2,000-element delete, hence the disproportionate `ns/op` vs. `YText_Insert` above — this is deliberate benchmark shape (single-op vs. bulk-delete cost), not a light/heavy tier inconsistency.

Pre-existing `BenchmarkSearchMarker_*` (search-marker positional-access;
not part of this task, included here only because they live in the same
file and package): 1k/100k warm-marker and cold-cache variants across
Insert/Get/DeleteRange/ApplyDelta all completed, ranging from ~90 ns/op
(warm `ArrayGetRandom_1k`) to ~5 ms/op (cold `DeleteRangeTail_100k`). See
`crdt/bench_test.go` for the full scenario list; not reproduced in full
here to keep this table scoped to Task 1–6's additions.

**`encoding` — varint/varstring/varbytes wire encode/decode:**

| Benchmark | ns/op | MB/s | allocs/op |
|---|---|---|---|
| `WriteVarUint_Small` | 1.768 | 565.6 | 0 |
| `WriteVarUint_Large` | 8.665 | 577.0 | 0 |
| `ReadVarUint_Small` | 1.013 | 987.5 | 0 |
| `ReadVarUint_Large` | 3.219 | 1,553.5 | 0 |
| `WriteVarString_Short` | 3.846 | 2,600.0 | 0 |
| `WriteVarString_Long` | 15.31 | 65,308.2 | 0 |

**`sync` — sync-protocol step1/update/handshake:**

| Benchmark | ns/op | B/op | allocs/op |
|---|---|---|---|
| `EncodeSyncStep1` | 164.8 | 296 | 6 |
| `ApplySyncMessage_Update` | 1,729 | 3,658 | 37 |
| `FullHandshake` | 1,540 | 3,253 | 46 |

**`awareness` — presence state + update encode/apply:**

| Benchmark | ns/op | B/op | allocs/op |
|---|---|---|---|
| `SetLocalState` | 104.4 | 15 | 1 |
| `EncodeUpdate_Single` | 234.4 | 240 | 7 |
| `EncodeUpdate_Many` | 13,494 | 16,747 | 348 |
| `ApplyUpdate_Single` | 775.6 | 2,008 | 26 |
| `ApplyUpdate_Many` | 23,463 | 46,312 | 586 |
| `RemoveExpired` | 5,462 | 5,448 | 15 |

### Heavy tier

`go test -tags benchheavy -bench=. -benchtime=10x -benchmem ./crdt/ ./persistence/ ./cluster/ ./provider/websocket/`
— this completed in full on the reference machine (no OOM, no size
reduction needed):

**`crdt` — 100k-scale random access + conflict (B2/B3):**

| Benchmark | ns/op | B/op | allocs/op |
|---|---|---|---|
| `YArray_RandomGet_100k` | 184,038 | 0 | 0 |
| `YArray_RandomInsert_100k` | 208,079 | 1,265 | 16 |
| `YText_RandomInsert_100k` | 10,829 | 1,392 | 21 |
| `YText_RandomDelete_100k` | 11,125 | 1,688 | 22 |
| `Conflict_B2_TwoUsers` (2×500 ops) | 12,194,792 | 19,634,680 | 21,869 |
| `Conflict_B3_ManyUsers` (10×150 ops) | 432,413,896 | 595,506,409 | 273,836 |

**`persistence` — `MemoryPersistence` flush cost vs. doc size, coalescing throughput:**

| Benchmark | ns/op | B/op | allocs/op | other |
|---|---|---|---|---|
| `MemoryPersistence_FlushVsDocSize/N=1000` | 345,283 | 662,261 | 7,056 | |
| `MemoryPersistence_FlushVsDocSize/N=10000` | 3,473,975 | 7,331,690 | 70,094 | |
| `MemoryPersistence_FlushVsDocSize/N=100000` | 34,912,188 | 78,205,744 | 700,123 | |
| `PersistThroughput_Coalescing/M=1000` | 15,098,808 | 5,540,300 | 73,501 | 71,042 updates/s, 0.999 coalesce-hit-rate |

`FlushVsDocSize` measures `LoadDoc`'s cost as the number of stored
single-op V1 updates grows — i.e. the `MergeUpdatesV1`-over-all-blobs cost
a `LegacyAdapter`-backed `VersionedPersistence` pays on every load when no
compaction has run. On this run the three sampled sizes (1k/10k/100k) each
scaled close to 10x latency per 10x N, which reads as roughly linear at
these specific points — but per Task 5's more granular sweep (see
`persistence/scale_bench_test.go` and the Task 5 report) the underlying
cost is a **superlinear merge-per-flush cost, not strict O(doc²)**:
`MergeUpdatesV1` does struct-level dedup rather than pairwise-quadratic
merging, so it degrades worse than linear but well short of quadratic.
Treat "superlinear, sub-quadratic" as the accurate characterization rather
than either "linear" (an artifact of these three sample points) or
"O(doc²)" (not supported by the measurements).

**`cluster` — `MemRelay` fan-out and backpressure:**

| Benchmark | ns/op | B/op | allocs/op | other |
|---|---|---|---|---|
| `MemRelay_Fanout/Fanout` (8 subscribers) | 416.7 | 64 | 1 | |
| `MemRelay_Fanout/Backpressure` | 469,654,317 | 77,553 | 1,209 | 177.0 publish-timeouts, 200.0 published |

The `Backpressure` sub-benchmark's `publish-timeouts` metric is a
**caller-side publish-timeout count, not a relay-internal drop count**:
`MemRelay.Publish` intentionally blocks rather than drops when a
subscriber's channel is full (see the doc comment on `Publish` in
`cluster/mem_relay.go` and the benchmark's own doc comment in
`cluster/relay_bench_test.go`). This benchmark pairs a 1-slot buffer with a
slow subscriber and a short per-call `context.Context` deadline, so most
`Publish` calls hit that deadline and return `ctx.Err()` — that is what
`publish-timeouts` counts. Real drop-on-full semantics don't exist in
`MemRelay` today; they're deferred to the Redis-relay follow-up (#187,
see the drafted follow-up issue below).

**`provider/websocket` — room creation, reconnect reuse, broadcast fan-out:**

| Benchmark | ns/op | B/op | allocs/op |
|---|---|---|---|
| `GetOrCreateRoom_ConcurrentDistinctRoomLoads` | 21,002,204 | 206,628 | 924 |
| `ReconnectReuse_WarmIdleRoom` | 158.4 | 0 | 0 |
| `BroadcastFanout/N=10` | 2,467 | 2,790 | 38 |
| `BroadcastFanout/N=100` | 6,750 | 4,022 | 39 |
| `BroadcastFanout/N=500` | 234,058 | 13,410 | 63 |

### Scaling probe

`SCALE_PROBE_N=1000 go test -tags benchheavy -run TestScaleProbe -v ./provider/websocket/`
— completed on the reference machine:

```
rooms    heapAllocMiB  sysMiB   goroutines rss
1000     1             12       2          n/a
```

(`rss` is `n/a` because RSS sampling in `TestScaleProbe` reads
`/proc/self/status`, which doesn't exist on macOS — Darwin is where this
document's numbers were captured, so `rss` is unavailable here by
construction, not a measurement failure. Run on Linux to get an RSS
figure.)

**Larger `SCALE_PROBE_N` (5,000 / 10,000+ rooms) and the true "10k rooms"
capacity-planning scenario:** not run for this document — **run on target
hardware.** The reference machine's 48 GiB completed 1,000 simulated rooms
trivially (1 MiB heap, 12 MiB sys), so scaling to 10k+ is plausibly fine on
this machine too, but that is an inference, not a measurement; don't take
it as a substitute for actually running:

```
SCALE_PROBE_N=10000 go test -tags benchheavy -run TestScaleProbe -v ./provider/websocket/
```

on hardware representative of production before using it for capacity
planning.

## Cross-implementation comparison

The engine-scenario benchmarks in this suite (`crdt/bench_test.go`'s
B1-style Prepend/RandomInsert/InsertThenDelete/WordInsert/MixedEdits, and
`crdt/bench_heavy_test.go`'s B2/B3 conflict scenarios, plus the pre-existing
B4 editing-trace suite in `benchmarks/`) are deliberately named and shaped
to mirror the operation definitions from
[`dmonad/crdt-benchmarks`](https://github.com/dmonad/crdt-benchmarks), so
that a future native yjs (JS)/yrs (Rust) run on the same hardware is a
drop-in comparison rather than a re-design.

That native re-run has **not** been done as part of this task — it is
explicitly out of scope here and tracked as a follow-up (see "Draft
follow-up issues" below). Existing prior art already comparing ygo against
yrs/Yjs JS on non-identical hardware exists at
`docs/comparison/ygo-vs-yrs.md` (which itself flags the hardware mismatch
caveat: its Yjs JS numbers are from an Intel Core i5-8400, its ygo numbers
from an Apple M4 Max, so it reports ratios rather than claiming absolute
apples-to-apples parity). This document's heavy-tier and light-tier numbers
above are pure-Go engine/server/persistence/relay measurements on one
machine; they are not yet lined up against yjs/yrs on the same hardware.
That apples-to-apples run is the deferred follow-up.

Separately, an earlier investigation (see
[`move_fuzzer_and_yrs_nonconformance`](https://github.com/reearth/ygo) —
internal project notes) found that yrs 0.21 actually diverges from Yjs's
own reference behavior on several push/insert-with-tombstone scenarios,
while ygo matches Yjs in the same scenarios — a *conformance* result, not
a *performance* one, but relevant context for interpreting any future
cross-impl performance numbers: "faster than yrs" and "as conformant as
yrs" are separate claims, and on the conformance axis ygo already has
better-documented parity with the Yjs reference than yrs does.

## Fork integration scope

The 2026-10-08 fork combines main `07bd8f62` with PRs #258, #259, #260,
#261 and #296 and preserves its server resource-budget APIs. The comparisons
below measure the individual upstream proposals against their stated bases,
not this combined fork. Integration resource regressions additionally exercise
reservation refusal and cancellation in preflight and producer scheduling.

## Pending-budget preflight review

The pending-budget benchmarks use the `benchheavy` tag. Reverse chains cover
references to later wire groups in V1/V2; the many-client fixture is a V2
checkpoint generated by Ygo text transactions with distinct client IDs.
Diverse incomplete updates vary parent clocks, content lengths, cycles and
client-group count. Fixture generation is excluded. Complete-update benches
also exclude destination creation/destruction and result checks and report
`rejections/op`; a fast rejection is not a successful checkpoint restore.

```sh
go test -tags benchheavy ./crdt -run '^$' -bench '^BenchmarkPending(ReverseChain|ManyClientCheckpoint|UpdateDiverseDependencies)$' -benchmem -benchtime=1x -count=10 -timeout=30m
```

Preflight uses at most two allocation-light wire passes. If dependencies still
need resolution, a final index pass retains only each group's blocked head and
resumable cursor. A bounded worklist watches one missing dependency and clock
coverage per head; old watches are removed when the head changes. Cursor state
copies share immutable V2 columns and the string pool. Single-group incomplete
updates stop after the remaining pending budget is exceeded. Metadata space is
O(G + C), where G is the retained wire-group count and C the known/waited client
count; it does not grow with a same-group blocked tail's struct count. The
number of full-message passes is constant, independent of chain length.

Apple M4 Pro, macOS arm64, Go 1.26.8, `cap=16`, median seconds (10 samples):

| Workload | main | Original PR | Prior worklist | Group cursors |
| --- | ---: | ---: | ---: | ---: |
| Reverse chain V1, 20k | 2.968 | 16.911 | 4.214 | 4.109 |
| Reverse chain V2, 20k | 2.969 | 18.109 | 4.271 | 4.042 |
| Ygo V2 checkpoint, 10k | 0.731 | 4.266 | 0.989 | 0.940 |

Main is `07bd8f62`; the original PR is `2e30193e` plus that main; the prior
worklist is `17af16b3`. All complete-update runs succeed. On the V1 20k chain,
allocated volume falls from 28.8 to 16.3 MiB versus the prior worklist, but the
allocation count increases from 100,750 to about 160,620 due to the per-client
watch queues. Ordinary V2 Apply has fewer decoder allocations; bulk V2 Apply
allocates about 480 additional bytes from the larger cursor/snapshot state.
Timing batches were run separately and vary; no unchanged-latency claim is
made. The actual integration resolver remains quadratic on reverse chains and
is outside this pending-budget fix.

The formerly pathological packet has 500,000 different missing-parent clocks
in one wire group, `cap=16`. Both versions reject it without parking items.
Allocated volume and peak RAM are separate metrics:

| Format | Prior allocated MiB/op | Group-cursor MiB/op | Prior peak RSS MiB | Group-cursor peak RSS MiB |
| --- | ---: | ---: | ---: | ---: |
| V1 | 563.378 | 0.0067 | 250.812 | 13.406 |
| V2 | 572.939 | 4.7894 | 248.172 | 14.469 |

Allocated volume is per Go's benchmark accounting (prior: 3 samples; current:
10 samples). Peak RSS is `/usr/bin/time -l`'s maximum resident set size, taking
the largest of three fresh processes per format/revision. Those processes load
identical prepared wire bytes and apply them to one destination document;
fixture generation and build are outside the measured process. RSS includes
Go runtime and the input buffer, with default GC settings and a GC before
creating/applying the destination. These are Apply measurements, not end-to-end
server-room restore measurements.

The resource regression test checks allocated bytes on varied dependencies,
lengths, cycles and many client groups; reverting to the old per-struct worklist
makes it fail. Generated raw samples, frozen binaries and full comparisons are
saved locally under `/tmp/ygo-pr260-review/`; they are not repository artifacts.

### Main versus final pending-budget fix

Both comparisons below use Go 1.26.8 and ten samples per workload. `main` is
`07bd8f62`; `fixed` is the final group-cursor implementation. The batches were
run separately, so small timing differences are not a paired regression verdict.
The complete cases report zero rejections. The resolver prototype is excluded.

The complete reverse chains are still slower than main: 20k cases take about
4.0–4.1 s versus 3.0 s, despite much lower cumulative allocation volume. The
500k same-parent incomplete cases take about 14–15 ms versus 11 ms. These
trade-offs are distinct from the removed unbounded preflight rescans and the
fixed per-struct metadata memory regression. The inherited integration resolver
is a separate optimization; this change does not claim linear whole-Apply cost.

Release entries use 1.51.3 because main already contains 1.51.1 and 1.51.2.
The release version and date should be reconciled with the maintainer at merge.


<details>
<summary>Ordinary Apply and incomplete updates (`-benchtime=100ms`)</summary>

```text
goos: darwin
goarch: arm64
pkg: github.com/reearth/ygo/crdt
cpu: Apple M4 Pro
                              │ main │ fixed │
                              │                sec/op                 │      sec/op        vs base                │
ApplyUpdateV1-12                                          118.7µ ± 1%        113.4µ ±  2%   -4.40% (p=0.000 n=10)
ApplyUpdateV1_Bulk-12                                     1.897µ ± 1%        1.849µ ±  4%   -2.53% (p=0.022 n=10)
ApplyUpdateV2-12                                          119.9µ ± 3%        114.9µ ± 12%   -4.18% (p=0.023 n=10)
ApplyUpdateV2_Bulk-12                                     2.886µ ± 2%        2.736µ ±  3%   -5.18% (p=0.001 n=10)
PendingUpdateIncomplete/V1-12                             11.11m ± 2%        14.08m ±  6%  +26.70% (p=0.000 n=10)
PendingUpdateIncomplete/V2-12                             10.85m ± 3%        14.68m ±  9%  +35.29% (p=0.000 n=10)
geomean                                                   145.3µ             154.6µ         +6.40%

                              │ main │ fixed │
                              │                 B/op                  │       B/op        vs base                 │
ApplyUpdateV1-12                                         223.1Ki ± 0%       223.1Ki ± 0%       ~ (p=0.840 n=10)
ApplyUpdateV1_Bulk-12                                    3.646Ki ± 0%       3.646Ki ± 0%       ~ (p=1.000 n=10) ¹
ApplyUpdateV2-12                                         225.8Ki ± 0%       226.3Ki ± 0%  +0.21% (p=0.000 n=10)
ApplyUpdateV2_Bulk-12                                    5.337Ki ± 0%       5.806Ki ± 0%  +8.78% (p=0.000 n=10)
PendingUpdateIncomplete/V1-12                            23.36Mi ± 0%       23.36Mi ± 0%       ~ (p=0.105 n=10)
PendingUpdateIncomplete/V2-12                            28.12Mi ± 0%       28.12Mi ± 0%  +0.00% (p=0.000 n=10)
geomean                                                  296.2Ki            300.5Ki       +1.45%
¹ all samples are equal

                              │ main │ fixed │
                              │               allocs/op               │    allocs/op     vs base                  │
ApplyUpdateV1-12                                          3.087k ± 0%       3.087k ± 0%        ~ (p=1.000 n=10) ¹
ApplyUpdateV1_Bulk-12                                      37.00 ± 0%        37.00 ± 0%        ~ (p=1.000 n=10) ¹
ApplyUpdateV2-12                                          3.114k ± 0%       3.096k ± 0%   -0.58% (p=0.000 n=10)
ApplyUpdateV2_Bulk-12                                      62.00 ± 0%        44.00 ± 0%  -29.03% (p=0.000 n=10)
PendingUpdateIncomplete/V1-12                             699.8k ± 0%       699.8k ± 0%   -0.00% (p=0.000 n=10)
PendingUpdateIncomplete/V2-12                             599.8k ± 0%       599.8k ± 0%   -0.00% (p=0.000 n=10)
geomean                                                   4.582k            4.323k        -5.65%
¹ all samples are equal
```

</details>


<details>
<summary>Complete reverse chains and checkpoints (`-benchtime=1x`)</summary>

```text
goos: darwin
goarch: arm64
pkg: github.com/reearth/ygo/crdt
cpu: Apple M4 Pro
                                                    │ main │ fixed │
                                                    │             sec/op             │       sec/op         vs base                │
PendingReverseChain/V1/n=1000/cap=16-12                                 5.453m ±  9%          8.800m ±  4%  +61.39% (p=0.000 n=10)
PendingReverseChain/V1/n=1000/cap=1001-12                               5.123m ±  2%          8.395m ±  4%  +63.85% (p=0.000 n=10)
PendingReverseChain/V1/n=20000/cap=16-12                                 2.968 ± 10%           4.109 ±  6%  +38.46% (p=0.000 n=10)
PendingReverseChain/V1/n=20000/cap=20001-12                              2.912 ±  1%           4.000 ± 18%  +37.37% (p=0.000 n=10)
PendingReverseChain/V2/n=1000/cap=16-12                                 5.236m ±  5%          8.561m ±  3%  +63.51% (p=0.000 n=10)
PendingReverseChain/V2/n=1000/cap=1001-12                               5.336m ±  5%          8.414m ±  1%  +57.68% (p=0.000 n=10)
PendingReverseChain/V2/n=20000/cap=16-12                                 2.969 ±  1%           4.042 ±  4%  +36.13% (p=0.000 n=10)
PendingReverseChain/V2/n=20000/cap=20001-12                              2.985 ±  1%           3.966 ±  1%  +32.84% (p=0.000 n=10)
PendingManyClientCheckpoint/V2/n=10000/cap=16-12                        730.5m ±  5%          939.6m ±  2%  +28.62% (p=0.000 n=10)
PendingManyClientCheckpoint/V2/n=10000/cap=10001-12                     725.4m ±  1%          936.7m ±  1%  +29.13% (p=0.000 n=10)
geomean                                                                 177.9m                256.5m        +44.23%

                                                    │ main │ fixed │
                                                    │         rejections/op          │   rejections/op     vs base                 │
PendingReverseChain/V1/n=1000/cap=16-12                                 0.000 ± 0%             0.000 ± 0%       ~ (p=1.000 n=10) ¹
PendingReverseChain/V1/n=1000/cap=1001-12                               0.000 ± 0%             0.000 ± 0%       ~ (p=1.000 n=10) ¹
PendingReverseChain/V1/n=20000/cap=16-12                                0.000 ± 0%             0.000 ± 0%       ~ (p=1.000 n=10) ¹
PendingReverseChain/V1/n=20000/cap=20001-12                             0.000 ± 0%             0.000 ± 0%       ~ (p=1.000 n=10) ¹
PendingReverseChain/V2/n=1000/cap=16-12                                 0.000 ± 0%             0.000 ± 0%       ~ (p=1.000 n=10) ¹
PendingReverseChain/V2/n=1000/cap=1001-12                               0.000 ± 0%             0.000 ± 0%       ~ (p=1.000 n=10) ¹
PendingReverseChain/V2/n=20000/cap=16-12                                0.000 ± 0%             0.000 ± 0%       ~ (p=1.000 n=10) ¹
PendingReverseChain/V2/n=20000/cap=20001-12                             0.000 ± 0%             0.000 ± 0%       ~ (p=1.000 n=10) ¹
PendingManyClientCheckpoint/V2/n=10000/cap=16-12                        0.000 ± 0%             0.000 ± 0%       ~ (p=1.000 n=10) ¹
PendingManyClientCheckpoint/V2/n=10000/cap=10001-12                     0.000 ± 0%             0.000 ± 0%       ~ (p=1.000 n=10) ¹
geomean                                                                            ²                       +0.00%                ²
¹ all samples are equal
² summaries must be >0 to compute geomean

                                                    │ main │ fixed │
                                                    │              B/op              │        B/op          vs base                │
PendingReverseChain/V1/n=1000/cap=16-12                               10997.1Ki ± 0%          887.9Ki ± 0%  -91.93% (p=0.000 n=10)
PendingReverseChain/V1/n=1000/cap=1001-12                             10997.1Ki ± 0%          548.6Ki ± 0%  -95.01% (p=0.000 n=10)
PendingReverseChain/V1/n=20000/cap=16-12                              6487.44Mi ± 0%          16.35Mi ± 0%  -99.75% (p=0.000 n=10)
PendingReverseChain/V1/n=20000/cap=20001-12                           6487.44Mi ± 0%          10.22Mi ± 0%  -99.84% (p=0.000 n=10)
PendingReverseChain/V2/n=1000/cap=16-12                               11002.8Ki ± 0%          895.8Ki ± 0%  -91.86% (p=0.000 n=10)
PendingReverseChain/V2/n=1000/cap=1001-12                             11002.8Ki ± 0%          554.7Ki ± 0%  -94.96% (p=0.000 n=10)
PendingReverseChain/V2/n=20000/cap=16-12                              6487.55Mi ± 0%          16.46Mi ± 0%  -99.75% (p=0.000 n=10)
PendingReverseChain/V2/n=20000/cap=20001-12                           6487.55Mi ± 0%          10.33Mi ± 0%  -99.84% (p=0.000 n=10)
PendingManyClientCheckpoint/V2/n=10000/cap=16-12                     1489.218Mi ± 0%          8.094Mi ± 0%  -99.46% (p=0.000 n=10)
PendingManyClientCheckpoint/V2/n=10000/cap=10001-12                  1489.218Mi ± 0%          5.024Mi ± 0%  -99.66% (p=0.000 n=10)
geomean                                                                 373.1Mi               3.471Mi       -99.07%

                                                    │ main │ fixed │
                                                    │           allocs/op            │      allocs/op       vs base                │
PendingReverseChain/V1/n=1000/cap=16-12                                 14.895k ± 0%           8.107k ± 0%  -45.57% (p=0.000 n=10)
PendingReverseChain/V1/n=1000/cap=1001-12                               14.894k ± 0%           5.083k ± 0%  -65.87% (p=0.000 n=10)
PendingReverseChain/V1/n=20000/cap=16-12                                 448.9k ± 0%           160.6k ± 0%  -64.22% (p=0.000 n=10)
PendingReverseChain/V1/n=20000/cap=20001-12                              448.9k ± 0%           100.4k ± 0%  -77.63% (p=0.000 n=10)
PendingReverseChain/V2/n=1000/cap=16-12                                 14.921k ± 0%           8.119k ± 0%  -45.59% (p=0.000 n=10)
PendingReverseChain/V2/n=1000/cap=1001-12                               14.921k ± 0%           5.092k ± 0%  -65.87% (p=0.000 n=10)
PendingReverseChain/V2/n=20000/cap=16-12                                 448.9k ± 0%           160.6k ± 0%  -64.22% (p=0.000 n=10)
PendingReverseChain/V2/n=20000/cap=20001-12                              448.9k ± 0%           100.4k ± 0%  -77.63% (p=0.000 n=10)
PendingManyClientCheckpoint/V2/n=10000/cap=16-12                        202.75k ± 0%           80.37k ± 0%  -60.36% (p=0.000 n=10)
PendingManyClientCheckpoint/V2/n=10000/cap=10001-12                     202.75k ± 0%           50.25k ± 0%  -75.22% (p=0.000 n=10)
geomean                                                                  98.09k                33.52k       -65.83%
```

</details>
## Within-update dependency resolver

This comparison targets the resolver-only branch against main `07bd8f62`,
without #260's pending-budget preflight or decoder refactor. V1 and V2 share the
same resolver. Large queues first try one ordinary pass; all-ready and
no-progress queues avoid the index. Remaining large queues use sorted immutable
ranges, visit-state bytes and an explicit DFS stack, with no per-client map.
There is at most one index build per call. On 64-bit systems its three flat
arrays use about 41 bytes per indexed item, plus allocation rounding.

Unresolved and overlapping ranges retain fixed-point retries. The reverse-chain
speedup is not a universal linear-time guarantee for whole Apply. Persistent
pending limits, wire format, exported API and cross-update drains are unchanged.
The separate checkpoint-budget fix is #260; both branches touch the resolver
call sites and next-patch release entries, so merge ordering needs coordination.
The combined implementation was also checked locally with a Go overlay over #260.

Apple M4 Pro, macOS arm64, Go 1.26.8. Main and resolver use identical checked-in
benchmark fixtures, built into frozen test binaries. Timing/B/op/allocs are
medians of ten fresh-process samples, alternating old/new order. Complete chains
and checkpoints use `-benchtime=1x`; ordinary Apply and keyed controls use
`100ms`. Destination creation/destruction and result checks are outside the
complete/keyed timers. All complete cases succeed with zero rejections; accepted
missing queues retain exactly the expected pending item count.

Peak RSS is the largest of three separate fresh native `/usr/bin/time -l`
processes per variant. They load identical prepared wire files, run one GC,
create one destination and apply the update. Runtime/input/document are included;
fixture generation and build are excluded. RSS is peak footprint; MiB/op is
cumulative allocation, not live heap. MiB = 1048576 bytes.

Ordinary Apply timing changes are not statistically significant (n=10).
The keyed V1 control remains about 9.7 s and 11.5 GiB allocated in both variants;
a sampled allocation profile attributes about 99% of that volume to unchanged
`Item.integrate`. Its maximum-of-three RSS rises from 25.609 to 27.406 MiB;
this PR does not claim every memory metric improves in every workload. The keyed
V2 control has unchanged B/op and allocation count. Missing keyed queues avoid
building the search index and allocate about 12% fewer bytes than main.

| Scenario | main ms/op | Resolver ms/op | main MiB/op | Resolver MiB/op | main allocs/op | Resolver allocs/op | main peak RSS MiB | Resolver peak RSS MiB |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| PendingReverseChain/V1/n=1000/cap=16 | 5.400728 | 0.540104 | 10.744484 | 0.575699 | 14,901.0 | 5,083.0 | 11.000 | 5.844 |
| PendingReverseChain/V1/n=1000/cap=1001 | 5.135980 | 0.293000 | 10.744476 | 0.575699 | 14,900.5 | 5,083.0 | 10.625 | 5.766 |
| PendingReverseChain/V1/n=20000/cap=16 | 2950.461125 | 7.332833 | 6487.447395 | 11.011459 | 448,931.0 | 100,413.0 | 21.203 | 15.938 |
| PendingReverseChain/V1/n=20000/cap=20001 | 2920.717833 | 6.902020 | 6487.438744 | 11.011307 | 448,911.5 | 100,412.0 | 19.984 | 15.812 |
| PendingReverseChain/V2/n=1000/cap=16 | 5.228668 | 0.306333 | 10.744949 | 0.581253 | 14,921.0 | 5,110.0 | 10.359 | 5.891 |
| PendingReverseChain/V2/n=1000/cap=1001 | 5.246208 | 0.297709 | 10.745056 | 0.581253 | 14,922.0 | 5,110.0 | 10.656 | 5.594 |
| PendingReverseChain/V2/n=20000/cap=16 | 2927.126126 | 7.233605 | 6487.547356 | 11.121353 | 448,935.5 | 100,439.0 | 19.750 | 16.031 |
| PendingReverseChain/V2/n=20000/cap=20001 | 2949.614459 | 7.254978 | 6487.547188 | 11.121353 | 448,933.5 | 100,439.0 | 20.172 | 15.859 |
| PendingManyClientCheckpoint/V2/n=10000/cap=16 | 718.029438 | 3.266666 | 1489.218369 | 5.424316 | 202,757.0 | 50,270.0 | 14.391 | 10.812 |
| PendingManyClientCheckpoint/V2/n=10000/cap=10001 | 730.352249 | 3.208812 | 1489.218315 | 5.424316 | 202,756.5 | 50,270.0 | 14.578 | 10.844 |
| PendingLinearClientQueue/V1/complete=true | 9713.925605 | 9658.783979 | 11780.117760 | 11781.429455 | 1,788,578.0 | 1,788,774.0 | 25.609 | 27.406 |
| PendingLinearClientQueue/V1/complete=false | 2.818998 | 2.824740 | 5.989239 | 5.263546 | 139,805.0 | 139,784.0 | 11.844 | 11.172 |
| PendingLinearClientQueue/V2/complete=true | 7.144987 | 7.386854 | 11.178537 | 11.178536 | 140,315.0 | 140,315.0 | 16.047 | 16.094 |
| PendingLinearClientQueue/V2/complete=false | 2.730879 | 2.725317 | 6.080853 | 5.355153 | 119,844.0 | 119,823.0 | 11.641 | 11.062 |
| ApplyUpdateV1 | 0.115113 | 0.115133 | 0.217911 | 0.217912 | 3,087.0 | 3,087.0 | 5.250 | 5.219 |
| ApplyUpdateV1_Bulk | 0.001819 | 0.001819 | 0.003561 | 0.003561 | 37.0 | 37.0 | 5.078 | 5.000 |
| ApplyUpdateV2 | 0.117203 | 0.115690 | 0.220558 | 0.220555 | 3,114.0 | 3,114.0 | 5.391 | 5.250 |
| ApplyUpdateV2_Bulk | 0.002772 | 0.002772 | 0.005212 | 0.005212 | 62.0 | 62.0 | 5.266 | 4.859 |

Run the comparison from the PR checkout, preserving the new benchmark fixtures
on both sides. The overlay restores both production decoding source files to
exact main; the new helper has no init or runtime caller in the baseline.
Baseline regression tests are intentionally not run (`-run '^$'`).

```sh
bench_dir=$(mktemp -d)
git show 07bd8f62:crdt/update.go > "$bench_dir/main-update.go"
git show 07bd8f62:crdt/update_v2.go > "$bench_dir/main-update-v2.go"
python3 - "$bench_dir" <<'PYOVERLAY'
import json, pathlib, sys
root = pathlib.Path.cwd()
data = pathlib.Path(sys.argv[1])
(data / 'main-overlay.json').write_text(json.dumps({'Replace': {
    str(root / 'crdt/update.go'): str(data / 'main-update.go'),
    str(root / 'crdt/update_v2.go'): str(data / 'main-update-v2.go'),
}}))
PYOVERLAY
GOTOOLCHAIN=go1.26.8 go test -overlay="$bench_dir/main-overlay.json" -tags=benchheavy -c ./crdt -o "$bench_dir/main.test"
GOTOOLCHAIN=go1.26.8 go test -tags=benchheavy -c ./crdt -o "$bench_dir/resolver.test"
for variant in main resolver; do
  "$bench_dir/$variant.test" -test.run '^$' -test.bench '^BenchmarkPending(ReverseChain|ManyClientCheckpoint)$' -test.benchmem -test.benchtime=1x -test.count=10 > "$bench_dir/$variant-complete.txt"
  "$bench_dir/$variant.test" -test.run '^$' -test.bench '^Benchmark(ApplyUpdateV[12](_Bulk)?|PendingLinearClientQueue)$' -test.benchmem -test.benchtime=100ms -test.count=10 > "$bench_dir/$variant-controls.txt"
done
benchstat "$bench_dir/main-complete.txt" "$bench_dir/resolver-complete.txt"
benchstat "$bench_dir/main-controls.txt" "$bench_dir/resolver-controls.txt"
```

The measured batches alternate variant order per sample; the compact shell
recipe above runs one batch per side. Raw samples, native RSS logs, frozen
binaries and full benchstat are saved locally under
`/tmp/ygo-pr260-review/resolver-pr/`. The fixture generators and regression tests
are checked into this PR; the temporary artifact path is not a CI dependency.

## Pending-budget preflight review

These scenarios use `benchheavy`; sources are
[`pending_budget_bench_test.go`](crdt/pending_budget_bench_test.go),
[`pending_budget_review_bench_test.go`](crdt/pending_budget_review_bench_test.go) and
[`pending_cursor_bench_test.go`](crdt/pending_cursor_bench_test.go).

- Reverse chains exercise V1/V2 references to later client groups.
- Many-client checkpoints use ordinary Ygo text transactions and V2 encoding.
- Incomplete updates cover same-parent tails and varied missing clocks,
  content lengths, cycles and client groups, including missing-client cursor bombs.

```sh
go test -tags benchheavy ./crdt -run '^$' \
  -bench '^BenchmarkPending(ReverseChain|ManyClientCheckpoint|UpdateDiverseDependencies|CursorBomb)$' \
  -benchmem -benchtime=1x -count=10 -timeout=30m
go test -tags benchheavy ./crdt -run '^$' \
  -bench '^Benchmark(ApplyUpdateV[12](_Bulk)?|PendingUpdateIncomplete)$' \
  -benchmem -benchtime=100ms -count=10
```

Compare at least ten samples with `benchstat`, using identical fixtures and
options on both revisions. Fixture generation is outside the timed loop.
Complete-update benches also exclude destination creation/destruction and
result checks; `rejections/op` distinguishes rejection from successful restore.

`B/op` and `allocs/op` are cumulative Go allocation metrics, not peak RAM.
Reported peak RSS uses the largest of three fresh `/usr/bin/time -l` processes
applying identical prepared wire bytes, with a GC before destination creation.
Runtime/input/document are included; fixture generation and build are excluded.

## Within-update dependency resolver

Fixtures in `crdt/pending_budget_review_bench_test.go` and
`crdt/pending_resolver_bench_test.go` cover reverse client chains, ordinary V2
checkpoints, non-mergeable string/embed pairs per client, missing/complete keyed
queues, longer producers hidden by shorter overlapping ranges, and scheduler-off
fixed-point controls against an independent reference.

```sh
go test -tags benchheavy ./crdt -run '^$' \
  -bench '^BenchmarkPending(ReverseChain|ManyClientCheckpoint|MultiStructChain|OverlapFallback|FixedPointFallback|LinearClientQueue)$' \
  -benchmem -benchtime=1x -count=10 -timeout=30m
go test ./crdt -run '^$' -bench '^BenchmarkApplyUpdateV[12](_Bulk)?$' \
  -benchmem -benchtime=100ms -count=10
benchstat before.txt after.txt
```

Complete-update timers exclude destination creation/destruction and result checks.
`rejections/op` distinguishes rejection from successful restore. Compare identical
fixtures and options on both revisions. Allocation volume is cumulative, not peak RAM.

Local results: Apple M4 Pro, macOS arm64, Go 1.26.8; ten serial alternating
samples per revision with identical fixtures. Before is main `8ca1701`; after
is the resolver at `404ae02` on the same base. Both accept every complete fixture below
with cap=16. The overlap scenario calls the resolver directly. Time and
allocations are medians. Peak RSS is the maximum of three fresh processes
applying identical prepared wire bytes, excluding fixture generation and
compilation.

Temporary scheduler storage adds about 0.40 MiB at 10k queued items,
0.79 MiB at 20k and 1.89 MiB for 40k contiguous items. The four ordinary
ApplyUpdate V1/V2 benchmarks show no significant time/allocation change.

### V1 reverse chain, 20k clients

| Metric | Before (main) | After |
|---|---:|---:|
| Time, ms/op | 4,200.673 | 13.812 |
| Allocated, MiB/op | 12.519 | 13.312 |
| Allocations/op | 100,566.5 | 100,570.0 |
| Peak RSS, MiB | 14.906 | 16.469 |

### V2 reverse chain, 20k clients

| Metric | Before (main) | After |
|---|---:|---:|
| Time, ms/op | 4,209.086 | 14.640 |
| Allocated, MiB/op | 12.631 | 13.424 |
| Allocations/op | 100,579.5 | 100,582.0 |
| Peak RSS, MiB | 14.828 | 15.938 |

### V2 checkpoint, 10k clients

| Metric | Before (main) | After |
|---|---:|---:|
| Time, ms/op | 984.154 | 7.154 |
| Allocated, MiB/op | 6.185 | 6.585 |
| Allocations/op | 50,345.0 | 50,348.0 |
| Peak RSS, MiB | 10.172 | 10.641 |

### V1 two structs/client, 20k clients

| Metric | Before (main) | After |
|---|---:|---:|
| Time, ms/op | 6,075.010 | 26.030 |
| Allocated, MiB/op | 20.218 | 22.109 |
| Allocations/op | 280,571.0 | 280,575.0 |
| Peak RSS, MiB | 20.828 | 23.141 |

### V2 two structs/client, 20k clients

| Metric | Before (main) | After |
|---|---:|---:|
| Time, ms/op | 5,873.531 | 23.694 |
| Allocated, MiB/op | 17.129 | 19.019 |
| Allocations/op | 200,581.0 | 200,585.0 |
| Peak RSS, MiB | 20.859 | 20.312 |

### Overlapping ranges, 5k clients

| Metric | Before (main) | After |
|---|---:|---:|
| Time, ms/op | 327.309 | 1.822 |
| Allocated, MiB/op | 1.615 | 2.015 |
| Allocations/op | 10,141.0 | 10,144.5 |

## Interleaved clients

`BenchmarkInterleavedTyping` (`crdt/pending_resolver_bench_test.go`, heavy
tier) builds the history from #311: five peers take 20,000 turns appending to
one text, so every struct's origin is another client's struct. It loads the
encoded state into a fresh document, merges that state with the last 500
per-turn updates, and applies all 20,000 updates newest first.

```sh
go test -tags benchheavy ./crdt -run '^$' -bench '^BenchmarkInterleavedTyping$' \
  -benchmem -benchtime=10x -count=6
```

Local results: Apple M4 Max, macOS arm64, Go 1.27.2. Before is main with the
within-update resolver above; after adds the clock waiters and single-walk
parent inference. Medians.

| Path | Before | After |
|---|---:|---:|
| Load full state, ms/op | 204.7 | 7.6 |
| Load full state, MiB/op | 6.62 | 7.78 |
| Merge state + 500 updates, ms/op | 1,807.5 | 4.0 |
| Merge state + 500 updates, MiB/op | 7.29 | 7.06 |
| Apply newest first, ms/op | 3,107.1 | 11.6 |
| Apply newest first, MiB/op | 6,498.0 | 17.9 |

On the resolver benchmarks above, `LinearClientQueue` and `OverlapFallback`
show no significant change and `MultiStructChain` is within 7% (V2, 1k
clients); the waiters only run on what the dependency walk leaves. The
ordinary `ApplyUpdateV1/V2` and `MergeUpdatesV1` benchmarks show no
significant change.
