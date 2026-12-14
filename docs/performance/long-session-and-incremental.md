# Long-session editing, indexed archives and incremental preview

Baseline: v0.1.8 / 2a35763. This staged iteration keeps the normal full
FIG model, ordinary Packed V2 writer, and full raster renderer as defaults.

## Compact overlay lifecycle

`fig.Document.Recompact(ctx)` rebuilds the compact summary store from the
live source order and current overlay, drops tombstones and resets the overlay.
Unchanged cold summaries are shared as immutable data. Edited summaries are
copied into the replacement. The original raw records, blobs, IDs, order and
wire output are not reparsed or rewritten. Publication is atomic on success;
cancellation or an active edit transaction cannot publish a partial replacement.
`RecompactIfNeeded(ctx, maxOverlayEntries)` allows a serial editor host to
choose an explicit idle-time budget. This is not a hard memory cap or automatic
background GC. Rebuilding temporarily holds both compact stores.

Material3 (87,237 live records), 20,000 actual renames per process, 3 independent
runs, post-GC HeapAlloc measurement in the isolated benchmark executable only:
median 136,883,688 -> 114,982,024 bytes (-16.0%, 20.89 MiB reclaimed);
median recompact 99.37ms. Overlay entries 20,000 -> 0 in every run.
All edited names were checked after compaction. The runtime heap measurement
is not process peak RSS. The SDK does not force a GC cycle.

```sh
CGO_ENABLED=0 go build -o /tmp/recompact ./scripts/bench/recompact
GOMAXPROCS=4 /tmp/recompact testdata/fixtures/material3.fig 20000
```

## Indexed Packed V3

V3 is an opt-in physical container with sorted 512 KiB target blocks (a
large individual record may exceed the target within the existing 4 MiB
record budget). Each index range stores first/last ID, count, byte length,
and SHA256. The reader validates ordering, counts, limits and block digests.
Scoped lookup selects one advertised range by binary search, checks ZIP entry
bounds and integrity of that block, and validates the selected record.
It does not independently prove the unread ranges, or authenticate the archive's
origin. Full Open checks every block and the complete logical document.
Legacy V1 and Packed V2 remain readable and the default writer is unchanged.
The same logical content has the same Revision.

```sh
gofig pack --input project.gofig --output indexed.gofig --indexed-archive
gofig lookup --input indexed.gofig --id NODE_ID
gofig validate --input indexed.gofig
gofig unpack --input indexed.gofig --output directory.gofig
go test ./design -run '^TestIndexedArchive' -count=1
go test ./design -run '^$' -bench '^BenchmarkIndexedLookup' -benchtime=5x -count=3 -benchmem
```

40,001-node synthetic document, three five-operation microbenchmarks:
median V2 lookup 168.51ms vs V3 12.28ms (13.7x); allocation bytes
9,830,768 -> 687,977 B/op (-93.0%). Deterministic V3, logical revision,
selected-node read, bad digest rejection and actual CLI pack/lookup/validate/
unpack all passed. Full Open throughput and archive size are separate metrics.

## Layout dependency islands

`fig.Document.NewLayoutSession(renderer)` reuses independent page-child
layout islands across revisions. It verifies the embedded source schema and
a strict literal-field/node-kind whitelist, compares actual immutable source
record bytes, invalidates both old/new islands on topology changes, and
invalidates page/root caches as necessary. Stable-topology edits inspect only
changed records and retain the previous topology. The snapshot has explicit
node/record count budgets. The renderer must remain fixed and calls serial.

Local authored frames/groups, rectangles, ellipses and simple literal text
are eligible. Shared styles, variables, instances, plugin fields, rich
text data, unknown fields and unproven/global dependencies fall back to
a fresh LayoutView. Paint/style resolution is refreshed for each call.
The cache is not general cross-component incremental layout.

Native test: 32 independent vertical auto-layout frames containing 96
literal text layers. 5 repetitions of 50 operations each, same-session
text edit + full scene projection (not PNG encoding). Median fresh
6.5567ms vs session 5.61195ms (-14.4%), allocation bytes 901,886 ->
695,805 B/op (-22.85%). The initial five-operation experiment was slower;
both raw runs are kept. Native text/auto-layout output matched fresh-view
PNG bytes over repeated edits. Pure tests verify local resize/deletion,
unchanged state, page reset and unsupported-kind fallback.

## Complex-frame pixel delta delivery

`render.NewPixelDeltaSession(renderer, maxPixels)` uses the existing full
native renderer as a pixel oracle. It retains a bounded unassociated 8-bit
RGBA canvas, compares rows and changed pixels, and emits a replacement PNG
rectangle. Apply using exact source replacement, not source-over compositing.
Reset after a lost patch. A large region, a non-smaller encoded patch or a
frame exceeding the retention budget causes full delivery. Unchanged pixels
emit no payload. State is advanced only after success.

This reduces transfer and client repaint area for complex scenes; it still
fully rasterizes every frame. It is separate from v0.1.8 PatchSession's
restricted fast raster path. No default renderer change.

Complex synthetic 1024x1024 frame with 300 background shapes plus clipped
text and a translucent group/ellipse. Test reconstructs all pixels exactly
from full and delta payloads. Text modification sent 1,169 bytes versus
34,324 full bytes; alpha modification sent 2,914 versus 34,163. Repeated
unchanged frame emitted zero bytes. Three ten-operation benchmarks:
median delivery 34,606 -> 1,555 B/op (-95.5%); full 54.89ms vs delta
80.33ms (+46.4%), allocation bytes increase because of retained/decode pixels.
Use only where network/client repaint savings outweigh compute/memory cost.

A broader actual partial-raster experiment on alpha/ellipse/rounded rectangle
draws over an opaque background failed exact pixel comparison (channel
137 vs 140). It was not adopted. General partial rasterization, arbitrary
masks, effects and component/layout dependencies remain separate research
and acceptance targets.

```sh
# In the pinned native environment with GOFIG_TEST_FONT configured:
go test -tags gofig_native ./preview -run '^TestLayoutSession' -count=1
go test -tags gofig_native ./preview -run '^$' -bench '^BenchmarkLayoutSessionText' -benchtime=50x -count=5 -benchmem
go test -tags gofig_native ./render -run '^Test(DeltaBounds|PixelDelta)' -count=1
go test -tags gofig_native ./render -run '^$' -bench '^BenchmarkComplexPixelDelta' -benchtime=10x -count=3 -benchmem
```

All measurements use the reference Linux amd64 test host, Go toolchain
and pinned Skia/Yoga environment documented in the performance handbook.
Raw measurements and the rejected raster experiment are in raw/v019-*.

Remaining: general dependency-aware layout and raster invalidation, full
default-path RSS and broad tail-latency targets, additional advanced native
editing, official Figma UI and other-platform runtime acceptance, and CI
workflow authorization. Issue #5 remains open.

## Release verification

Combined implementation cc0001d: complete pure Go and Linux native
test suites passed, Go Vet and module verification passed. Benchmark
helper c902c53 compiled and ran successfully. Six pure CLI platform
builds and Linux amd64 execution passed at ec279e0; indexed CLI
pack/lookup/validate/unpack passed. Other-platform runtime acceptance,
general partial rasterization and broad default-path performance gates
are not claimed complete.

## 100,000 distinct renames on NuxtUI (2026-12-14)

On MyServer, Go 1.27.4, GOMAXPROCS=4, CGO disabled, resource/export candidate
ffd50e2 (identical tested tree merged as 2981fee), the opt-in compact
model executed 100,000 distinct actual source record renames on the
315,274-node NuxtUI fixture. SHA-256:
add13fd8037ea2d1c3df1e86a224425b0c11dfa093f102a60b9e122ac8ea4361.
The editor called RecompactIfNeeded after every edit with a 4,096-entry
budget. Twenty-four compactions occurred. All 100,000 names were checked
both in memory and after writing a separate FIG and reopening with
ordinary Open. The original input was unchanged.

The complete edit, validation, save and reopen interval took 16.84 s
(excludes initial Open); total process wall time was 19.77 s. Post-GC
HeapAlloc at 0 and 100,000 edits was 443,776,584 and 521,141,344 bytes
(+17.4%), respectively; retained edited raw records explain some of this
growth. Final overlay contained 1,696 records; sampled maximum was 3,984.
Process peak RSS was 1,140,448 KiB including compaction, serialization and
two live documents during reopen. This verifies the declared summary
overlay policy and correctness, not a hard heap/RSS cap, nor arbitrary
100,000 structural edits. A compact model is opt-in; the default Open
target remains separate.

Reproduce with `CGO_ENABLED=0 go build -o /tmp/longedit ./scripts/bench/longedit`,
then `GOMAXPROCS=4 /usr/bin/time -v /tmp/longedit testdata/fixtures/nuxtui.fig`.
The helper writes only a temporary output and deletes it on completion.
Raw samples: [v1-local-100k-renames.log](raw/v1-local-100k-renames.log).
