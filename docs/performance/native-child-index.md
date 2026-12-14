# Lazy native parent index

The independent native model maintains a lazily constructed parent-to-child
ID index. The original query scanned the entire node map and sorted the
matching records. The new query copies and sorts the selected children.
The first query still builds the full index; retained index memory and
mutation overhead are separate costs. Node content changes do not rebuild
the index, and add/move/delete maintain it. Serial writes and concurrent
read-only queries are supported. Serialization and logical revisions do not
include the index.

On Linux amd64, Go 1.27.4, GOMAXPROCS=4, a synthetic document with 1,000
frames, 20 children per frame and one root page (21,001 nodes) was queried
after warming the index. The reference benchmark uses the previous
scan-and-sort algorithm against the same document shape. Five 300ms
benchmark runs per mode, median results:

| Operation | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| Scan reference | 1,075,066 | 12,048 | 6 |
| Indexed query | 8,148 | 4,096 | 1 |

This measures repeated child queries only (about 132x faster, 66% fewer
allocation bytes), not full file open, cold index construction, or process
peak RSS. The raw runs are in raw/v012-children-index.log.

Reproduce with:
```sh
GOMAXPROCS=4 CGO_ENABLED=0 go test ./design -run '^$' \
  -bench '^BenchmarkChildren(Indexed|ScanReference)$' -benchtime=300ms -count=5 -benchmem
```
