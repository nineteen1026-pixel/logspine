# logspine

A segmented append-only log storage engine written against the Go standard
library only. It is a dependency for other programs, not an application with
an end user interface: the module provides the storage, replication
bookkeeping and retention machinery that a log service is built out of, plus
a small command that runs the engine and exposes a read-only operations view.

## Layout

```
cmd/logspine          executable entry point (-once for a self verifying run)
internal/clock        injectable time source, deterministic in tests
internal/errs         error kinds shared by every component
internal/varint       little endian base 128 integer codec
internal/crc          masked CRC-32 Castagnoli checksums
internal/buffer       pooled byte buffers for the append path
internal/record       the unit of storage and its self describing frame
internal/fsutil       durable write, directory sync, file naming
internal/segindex     sparse offset to byte position index
internal/segment      one append-only segment file plus its index
internal/manifest     durable list of segments
internal/segset       ordered in memory set of open segments
internal/journal      the write ahead log: append, roll, read, delete
internal/recovery     startup scan, torn tail truncation, manifest rebuild
internal/checkpoint   durable stable offset
internal/offsetmap    bounded offset to position cache
internal/cursor       sequential reader that never passes the high watermark
internal/flush        when to fsync
internal/batcher      grouping appends into batches
internal/retention    which segments may be deleted
internal/compact      per key compaction view
internal/quorum       replica acknowledgement tracking and high watermark
internal/replica      follower catch up state machine
internal/subscribe    append notifications with slow consumer accounting
internal/metrics      counters and gauges
internal/health       aggregated subsystem status
internal/config       engine configuration and validation
internal/topic        named streams on top of journals
internal/httpapi      read-only JSON API and the embedded ops page
internal/server       lifecycle wiring and the maintenance pass
```

## Requirements

- Go 1.22 (`go.mod` declares `go 1.22` and carries no `toolchain` directive)
- No third party modules, so there is no `go.sum`
- `GOTOOLCHAIN=local` is enough to build with any 1.22 or newer toolchain

## Standard commands

```bash
go build ./...
go vet ./...
gofmt -l .            # must print nothing
go test ./...
go test -race ./...
```

## Running

```bash
# one self verifying pass: recover, append a self test record per stream,
# read it back, run maintenance, print a summary, exit
go run ./cmd/logspine -once -dir /tmp/logspine

# serve the read-only operations API
go run ./cmd/logspine -dir /tmp/logspine -addr 127.0.0.1:8717
```

Flags:

| flag | meaning |
| --- | --- |
| `-dir` | data directory, one subdirectory per stream |
| `-addr` | listen address of the read-only ops API |
| `-streams` | comma separated stream names |
| `-segment-max-bytes` | roll a segment once an append would exceed this size |
| `-maintenance-interval` | how often retention and checkpoints run |
| `-once` | run one pass and exit |
| `-version` | print the build version |

## Read-only operations view

`http://<addr>/` serves a page built from plain HTML, inline CSS and native
JavaScript. It has no forms and no submit buttons, and it issues only GET
requests; every API route rejects anything other than GET or HEAD with 405.

| route | content |
| --- | --- |
| `GET /api/info` | build version and route list |
| `GET /api/health` | aggregate status plus per subsystem checks |
| `GET /api/metrics` | counter and gauge samples |
| `GET /api/streams` | one row per stream |
| `GET /api/streams/{name}` | a single stream |
| `GET /api/streams/{name}/segments` | retained segments |
| `GET /api/streams/{name}/records?offset=&limit=` | records, keys and values base64 encoded |

## Docker

```bash
chmod +x build_benzhi_docker.sh
./build_benzhi_docker.sh benzhi-logspine linux/arm64
./build_benzhi_docker.sh benzhi-logspine linux/amd64
```

Each invocation builds one architecture under its own tag, then runs
`go build ./... && go vet ./... && go test ./... && logspine -once` inside the
container and prints `CONTAINER_OK` on success. The image is based on
`golang:1.22` and keeps the complete toolchain so that the tests can be run
inside it.

## Design notes

- A record frame is `[body length][CRC-32C][body]`, so recovery can walk a
  segment from the first byte with no index. The checksum is masked, which
  makes a run of zero bytes an invalid frame rather than an empty record.
- Reads never pass the high watermark. Until enough replicas acknowledge an
  offset it stays invisible, and the watermark is restored from the durable
  checkpoint on restart rather than defaulting to "everything appended".
- All time comes from an injected `clock.Clock`, so retention ages, flush
  intervals and staleness checks are deterministic under test.
- Compaction is exposed as a view over the live records rather than a segment
  rewrite, which keeps the on disk layout append-only.
