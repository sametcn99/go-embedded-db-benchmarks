package bench

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/bits"
	"slices"
	"sync"
	"time"

	"github.com/sametcn99/go-embedded-db-benchmarks/internal/engine"
)

type operation struct {
	Kind     string `json:"kind"`
	Key      uint64 `json:"key"`
	Revision uint64 `json:"revision"`
	Count    int    `json:"count"`
}

type outcome struct {
	ns    int64
	value []byte
	rows  []engine.Record
	err   error
}

func trace(s Scenario, seed uint64) []operation {
	var permutation []uint64
	switch s.Operation {
	case "insert", "update", "delete":
		if s.Order == "random" {
			permutation = shuffledKeys(s.Records, seed)
		}
	}
	ops := make([]operation, s.Operations)
	for i := range ops {
		ops[i] = plan(s, seed, i, permutation)
	}
	return ops
}

func shuffledKeys(count int, seed uint64) []uint64 {
	keys := make([]uint64, count)
	for i := range keys {
		keys[i] = uint64(i)
	}
	for i := len(keys) - 1; i > 0; i-- {
		seed += 0x9e3779b97f4a7c15
		j := mix(seed) % uint64(i+1)
		keys[i], keys[j] = keys[j], keys[i]
	}
	return keys
}

func plan(s Scenario, seed uint64, i int, permutation []uint64) operation {
	random := mix(seed + uint64(i)*0x9e3779b97f4a7c15)
	op := operation{Kind: s.Operation, Key: uint64(i), Count: 1}
	switch s.Operation {
	case "get":
		if s.Order == "random" {
			op.Key = random % uint64(s.Records)
		}
	case "miss":
		op.Key = uint64(s.Records) + random%uint64(s.Records)
	case "insert":
		if s.Order == "random" {
			op.Key = permutation[i]
		}
		op.Key = uint64(s.Records) + op.Key*uint64(s.Batch)
		op.Count = s.Batch
	case "update", "delete":
		op.Key = permutation[i]
		op.Revision = uint64(i) + 1
	case "scan":
		op.Key = random % uint64(s.Records-s.Batch+1)
		op.Count = s.Batch
	case "mixed":
		op.Kind = "get"
		op.Key = random % uint64(s.Records/2)
		// An affine permutation across each block of 100 operations gives the exact mix.
		if (i%100*37)%100 < s.UpdatePercent {
			op.Kind = "update"
			worker, slot := i%s.Workers, i/s.Workers
			slots := (s.Records/2-1-worker)/s.Workers + 1
			op.Key = uint64(s.Records/2 + worker + slot%slots*s.Workers)
			op.Revision = uint64(i) + 1
		}
	case "http":
		// Within each worker the trace is stable and mutations target disjoint records.
		bucket := (i % 100 * 37) % 100
		op.Kind = "get"
		op.Key = random % uint64(s.Records/2)
		switch {
		case bucket < 5:
			op.Kind, op.Key = "insert", uint64(s.Records+i)
		case bucket < 10:
			op.Kind, op.Revision = "update", uint64(i)+1
		case bucket < 15:
			op.Kind = "delete"
		}
		// Use distinct existing keys even when two neighboring clients mutate.
		if op.Kind == "update" || op.Kind == "delete" {
			op.Key = uint64(s.Records - s.Operations + i)
		}
	}
	return op
}

func records(seed uint64, op operation, size int) []engine.Record {
	rows := make([]engine.Record, op.Count)
	for i := range rows {
		key := op.Key + uint64(i)
		rows[i] = engine.Record{Key: key, Value: Value(seed, key, op.Revision, size)}
	}
	return rows
}

func direct(ctx context.Context, db engine.Store, op operation, rows []engine.Record) outcome {
	switch op.Kind {
	case "get", "miss":
		value, err := db.Get(ctx, op.Key)
		return outcome{value: value, err: err}
	case "insert":
		return outcome{err: db.Insert(ctx, rows)}
	case "update":
		return outcome{err: db.Update(ctx, rows[0])}
	case "delete":
		return outcome{err: db.Delete(ctx, op.Key)}
	case "scan":
		rows, err := db.Scan(ctx, op.Key, op.Count)
		return outcome{rows: rows, err: err}
	}
	return outcome{err: fmt.Errorf("unknown operation %q", op.Kind)}
}

func execute(ctx context.Context, s Scenario, seed uint64, invoke func(context.Context, operation, []engine.Record) outcome) ([]operation, []outcome, int64) {
	ops := trace(s, seed)
	values := make([][]engine.Record, len(ops))
	results := make([]outcome, len(ops))
	for i := range ops {
		if ops[i].Kind == "insert" || ops[i].Kind == "update" {
			values[i] = records(seed, ops[i], s.ValueBytes)
		}
	}
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	ready.Add(s.Workers)
	done.Add(s.Workers)
	for worker := range s.Workers {
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			for i := worker; i < len(ops); i += s.Workers {
				request, cancel := context.WithTimeout(ctx, 15*time.Second)
				begin := time.Now()
				result := invoke(request, ops[i], values[i])
				result.ns = time.Since(begin).Nanoseconds()
				if request.Err() != nil {
					result.err = errors.Join(result.err, request.Err())
				}
				cancel()
				results[i] = result
			}
		}()
	}
	ready.Wait()
	begin := time.Now()
	close(start)
	done.Wait()
	return ops, results, time.Since(begin).Nanoseconds()
}

func distribution(samples []int64) Distribution {
	dist := Distribution{Count: len(samples), Buckets: make(map[int]int)}
	if len(samples) == 0 {
		return dist
	}
	slices.Sort(samples)
	at := func(p int) int64 { return samples[(p*len(samples)+99)/100-1] }
	dist.Min, dist.Max = samples[0], samples[len(samples)-1]
	dist.P50, dist.P95, dist.P99 = at(50), at(95), at(99)
	for _, ns := range samples {
		dist.Buckets[max(0, bits.Len64(uint64(ns))-1)]++
	}
	return dist
}

func checkOutcome(s Scenario, seed uint64, op operation, got outcome) error {
	if op.Kind == "miss" && errors.Is(got.err, engine.ErrMissing) && !errors.Is(got.err, context.DeadlineExceeded) && !errors.Is(got.err, context.Canceled) {
		return nil
	}
	if got.err != nil {
		return got.err
	}
	switch op.Kind {
	case "miss":
		return fmt.Errorf("missing lookup returned a value")
	case "get":
		if !bytes.Equal(got.value, Value(seed, op.Key, 0, s.ValueBytes)) {
			return fmt.Errorf("read value differs at key %d", op.Key)
		}
	case "scan":
		if len(got.rows) != op.Count {
			return fmt.Errorf("range returned %d of %d records", len(got.rows), op.Count)
		}
		for i, row := range got.rows {
			key := op.Key + uint64(i)
			if row.Key != key || !bytes.Equal(row.Value, Value(seed, key, 0, s.ValueBytes)) {
				return fmt.Errorf("range record differs at key %d", key)
			}
		}
	}
	return nil
}

func summarize(s Scenario, seed uint64, ops []operation, outcomes []outcome, wall int64) Result {
	result := Result{Scenario: s.ID, Status: "Passed", Wall: wall, Metrics: make(map[string]Metric)}
	samples := make(map[string][]int64)
	for i, op := range ops {
		got := outcomes[i]
		m := result.Metrics[op.Kind]
		m.Attempts++
		if err := checkOutcome(s, seed, op, got); err != nil {
			m.Errors++
			if errors.Is(err, context.DeadlineExceeded) {
				m.Timeouts++
			}
			if result.Reason == "" {
				result.Reason = fmt.Sprintf("%s key %d: %v", op.Kind, op.Key, err)
			}
			result.Status = "Failed"
		} else {
			m.Completed++
			if op.Kind != "delete" && op.Kind != "miss" {
				m.Bytes += int64(op.Count * s.ValueBytes)
			}
			samples[op.Kind] = append(samples[op.Kind], got.ns)
		}
		result.Metrics[op.Kind] = m
	}
	for kind, m := range result.Metrics {
		m.Latency = distribution(samples[kind])
		result.Metrics[kind] = m
	}
	return result
}

func verify(ctx context.Context, s Scenario, seed uint64, db engine.Store, ops []operation) error {
	expected := make(map[uint64]uint64, s.Records)
	for i := range s.Records {
		expected[uint64(i)] = 0
	}
	for _, op := range ops {
		switch op.Kind {
		case "insert", "update":
			for i := range op.Count {
				expected[op.Key+uint64(i)] = op.Revision
			}
		case "delete":
			delete(expected, op.Key)
		}
	}
	for next := uint64(0); ; {
		rows, err := db.Scan(ctx, next, 2048)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			expectedRevision, exists := expected[row.Key]
			if row.Key < next || !exists || !bytes.Equal(row.Value, Value(seed, row.Key, expectedRevision, s.ValueBytes)) {
				return fmt.Errorf("unexpected final record at key %d", row.Key)
			}
			delete(expected, row.Key)
			next = row.Key + 1
		}
	}
	if len(expected) != 0 {
		return fmt.Errorf("%d final records are missing", len(expected))
	}
	return nil
}
