# Worker protocol v1

The worker runs as `<executable> worker`. It accepts one UTF-8 JSON object on standard input and writes one UTF-8 JSON object to standard output. Diagnostics go to standard error. A worker measures one engine and repeat per invocation. The orchestrator starts workers serially and renders the output. Engine calls take place in the child runtime.

The canonical field names are defined by the JSON tags in [spec.go](../internal/bench/spec.go). The request carries `schema_version`, an unsigned 64-bit `seed`, `engine`, one-based `repeat`, an absolute disposable `temp_dir` and the ordered `scenarios`. A scenario records its ID, layer, operation, fixture size, value size, iteration count, workers, order, batch size, update percentage and required capabilities.

The response echoes `schema_version` and `repeat`, reports the runtime and engine metadata, and returns exactly one result per requested scenario in order. Engine metadata includes the engine and driver versions, capability identifiers and effective durability settings. A scenario status is `Passed`, `Unsupported` or `Failed`. Supply a reason for the last two. For a scenario-level failure, keep the other results and return a valid envelope. Exit nonzero if the worker cannot act on the request. The orchestrator then records a failure for every scenario assigned to that worker.

A passing result carries its wall time in nanoseconds and a metric for each operation kind. The metric counts attempts, successful completions, errors, timeouts and logical bytes. Its latency distribution covers successes and contains nearest-rank p50, p95 and p99, minimum and maximum, count, and a histogram keyed by floor(log2(nanoseconds)), with zero in bucket zero. Timeouts are also errors. Point misses that return the expected absence count as successes with zero bytes. Inserts and updates count committed value bytes, reads count returned value bytes, and deletes count zero bytes. Range reads count as one observation each. Reopen records apparent and allocated file size, time to reopen and time for the first read as separate fields. A seed observation is one 100-record transaction, with a shorter final transaction if needed.

## Reproducible fixtures

Keys are unsigned nonnegative integers starting at zero. Where an engine accepts byte keys, encode them in eight-byte big-endian form for lexicographic ordering. Store payloads as bytes. The payload generator uses wrapping unsigned 64-bit arithmetic.

1. Set state to `seed XOR mix(key + 1) XOR mix(revision + 1)`. Fixtures start at revision zero.
2. For each group of eight bytes, add `0x9e3779b97f4a7c15` to state and append `mix(state)` in little-endian form.
3. Take the first `value_bytes` bytes. The final group may be partial.

`mix(x)` applies the following transformations in order using logical right shifts.

1. `x = (x XOR (x >> 30)) * 0xbf58476d1ce4e5b9`
2. `x = (x XOR (x >> 27)) * 0x94d049bb133111eb`
3. Return `x XOR (x >> 31)`.

[Fixture test vectors](fixture-v1.json) are shared across runtimes. Random single-record mutations use a Fisher–Yates permutation of the fixture keys. For each position from the last key to index 1, add the payload generator constant to the seed state and swap the current key with the key at `mix(state) % (position + 1)`. The workload trace is given by [plan in workload.go](../internal/bench/workload.go). The operation index starts at zero. Worker `w` processes indexes `w, w + workers, w + 2 * workers, …` in order. Revisions for updates equal the operation index plus one, and reads in mixed workloads use the immutable initial half of the fixture. HTTP insert, update and delete requests are part of the same trace, with unique mutation keys. The orchestrator always runs the filesystem baseline in Go.

## Timing boundaries

Open a new copy of the initial fixture for each scenario. Warm it with 64 point reads at `mix(seed + i) % records` for `i = 0..63`. Generate write inputs before starting the measured workload. Start all workers at a shared barrier and measure through completion. Check response bytes, range ordering and mutation results outside the timed section. Use 15-second per-request deadlines and include scheduling, pool waits and commit time in operation latency. Run HTTP clients in a separate process and measure from request construction through the last response byte. Each worker owns its temporary files while the orchestrator owns their parent directory.
