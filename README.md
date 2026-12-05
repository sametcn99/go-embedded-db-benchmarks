# go-embedded-db-benchmarks

go-embedded-db-benchmarks measures seven embedded database engines with reproducible record fixtures and comparable durability settings. It exercises direct storage calls and a local Go HTTP CRUD server.

[Latest full benchmark](https://sametcn99.github.io/go-embedded-db-benchmarks/) · [Run history](https://sametcn99.github.io/go-embedded-db-benchmarks/history.html) · [GitHub Actions](https://github.com/sametcn99/go-embedded-db-benchmarks/actions/workflows/benchmark.yml)

## Run locally

Use the Go version from `go.mod`, a C/C++ toolchain for CGO, and a local filesystem with room for temporary database copies. CI uses Linux x86-64. The Go application includes SQLite, DuckDB and LMDB through their native libraries.

```sh
go test ./...
go build -o dbbench ./cmd/dbbench
./dbbench list
./dbbench run -profile smoke
./dbbench run -profile full -output results/full
./dbbench run -profile full -engines sqlite,pebble -seed 20261205 -temp-dir /path/to/local/disk
./dbbench report -input results/full/results.json -output results/full
```

`run` writes `summary.md`, `report.md` and `results.json` to the output directory. Use `-summary` to append the Markdown summary to a GitHub Actions job summary. Use an existing directory on the filesystem you want to measure with `-temp-dir`. Each run creates and cleans up its own temporary storage under that directory.

## Engines

| Engine | Implementation | Write configuration |
| --- | --- | --- |
| SQLite | SQLite C engine via go-sqlite3 | WAL with synchronous FULL |
| DuckDB | DuckDB C++ engine via duckdb-go | File-backed WAL commits |
| bbolt | Go B+ tree | Synchronous write transaction |
| Badger | Go LSM and value log | SyncWrites enabled |
| Pebble | Go LSM | WAL with synchronous batch commit |
| goleveldb | Go LevelDB implementation | WAL with synchronous batch write |
| LMDB | LMDB C engine via lmdb-go | Synchronous write transaction |

## Workloads

The full profile uses 100,000 records and three repeats with rotated engine order on one runner. Point and batch tests use 256-byte and 4 KiB deterministic values. The smoke profile uses 256 records and one repeat.

- Compare sequential and random point reads and inserts, misses, random updates and deletes, 100-record atomic inserts, and 20- and 100-record ordered ranges.
- Compare fixed-count direct reads and mixed reads and updates at 1, 8, 32 and 128 workers. The write shares are 0%, 5% and 50%.
- Issue two 10,000-request HTTP workloads from a separate process. The steady test uses 64 clients. The burst starts 1,000 clients together. Each client runs a fixed trace and consumes every response body.
- Measure seed batch time, database footprint after close, reopen time and the first read. A separate filesystem baseline measures sequential write plus fsync and cached read.

Each repeat uses local isolated databases. Workers can share read keys and write to disjoint key ranges. Timed operations use materialized inputs and check returned content after timing. Mutating scenarios verify the resulting database across all records. Reopen keeps the host's file cache. HTTP timings include connection and server overhead. The report identifies these workloads and records engine versions, durability, runner settings and the seed for reproduction.

The database workload uses one ordered key and one opaque value. Its SQL results cover this common data model, with database-specific analytical queries outside these workloads. File bytes and storage blocks measure footprint after close. Logical MiB/s describes transferred values, while the host file baseline measures a separate sequential path. Throughput and latency are observations from the recorded runner. CI gates on correctness, complete measurements and zero errors.

## Extend the suite

Implement the store interface in `internal/engine` and register the adapter in `engine.All`. Run its shared contract tests, then use `dbbench run -engines your-engine` to exercise the catalog. Add new workloads to the catalog with explicit capability requirements and a deterministic operation trace. Result rendering discovers every engine and scenario from the worker output.

A future runtime can add engines through the [worker protocol](docs/worker-protocol.md). Use `dbbench run -worker /path/to/worker -engines your-engine` to run it through the same orchestrator and report generator.

## Explore results

The React explorer provides search by scenario, engine toggles, record-size and concurrency filters, sortable metric columns, operation-level latency details and CSV export of the visible rows. Filters are encoded in shareable run links. The history page links to each permanent run and its complete Markdown and JSON downloads.

To build the website locally, prepare a history directory with each successful full run in `history/<run-id>/results.json`. Build the explorer with Node 24 and assemble the static site with the Go CLI.

```sh
npm --prefix web ci
npm --prefix web run build
./dbbench report -history history -site site
```

Serve the `site` directory with a static HTTP server to preview the explorer.

## CI and publishing

PRs and pushes to `main` run adapter tests and the smoke profile. The full benchmark runs Mondays at 03:00 UTC and on manual dispatch. Each Actions run publishes its job summary and uploads detailed Markdown and JSON. The publication workflow starts automatically after a successful full run on `main`. It archives the results on the `benchmark-history` branch and deploys them to GitHub Pages. To replay a deployment, manually dispatch **Publish benchmark results** with the original Benchmark run ID. Pages shows the latest report, the history index and permanent run URLs.
