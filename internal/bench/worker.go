package bench

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/sametcn99/db-benchmarks/internal/engine"
)

func RunWorker(ctx context.Context, work Work, executable string) (Trial, error) {
	if err := validateWork(work); err != nil {
		return Trial{}, err
	}
	trial := Trial{Schema: Version, Repeat: work.Repeat, Runtime: runtime.Version()}
	if work.Engine == "filesystem" {
		trial.Engine = engine.Info{ID: "filesystem", Version: "host filesystem", Driver: "Go os package", Durability: "File.Sync once after sequential writes"}
		for _, scenario := range work.Scenarios {
			if scenario.Operation != "file" {
				return Trial{}, fmt.Errorf("invalid filesystem scenario %q", scenario.ID)
			}
			trial.Results = append(trial.Results, fileTrial(work, scenario))
		}
		return trial, nil
	}
	adapter, err := engine.Find(work.Engine)
	if err != nil {
		return Trial{}, err
	}
	trial.Engine = adapter.Describe("")
	templates := make(map[int]string)
	for _, s := range work.Scenarios {
		if err := ctx.Err(); err != nil {
			return trial, err
		}
		fmt.Fprintf(os.Stderr, "%s repeat %d / %s\n", work.Engine, work.Repeat, s.ID)
		if s.Operation == "reopen" {
			var result Result
			result, trial.Engine = reopen(ctx, work, adapter, s, trial.Engine)
			trial.Results = append(trial.Results, result)
			continue
		}
		result := Result{Scenario: s.ID, Status: "Passed"}
		for _, capability := range s.Requires {
			if !slices.Contains(trial.Engine.Capabilities, capability) {
				result.Status, result.Reason = "Unsupported", "requires "+capability
				break
			}
		}
		if result.Status == "Unsupported" {
			trial.Results = append(trial.Results, result)
			continue
		}
		template := templates[s.ValueBytes]
		if template == "" {
			template, err = createTemplate(ctx, work, adapter, s)
			if err != nil {
				result.fail(err)
				trial.Results = append(trial.Results, result)
				continue
			}
			templates[s.ValueBytes] = template
		}
		result, trial.Engine = measure(ctx, work, adapter, s, trial.Engine, template, executable)
		trial.Results = append(trial.Results, result)
	}
	return trial, nil
}

func (r *Result) fail(err error) {
	if err != nil {
		r.Status = "Failed"
		if r.Reason != "" {
			r.Reason += "; "
		}
		r.Reason += err.Error()
	}
}

func load(ctx context.Context, db engine.Store, seed uint64, s Scenario, timed bool) ([]int64, int64, error) {
	samples := make([]int64, 0, (s.Records+99)/100)
	var wall int64
	for from := 0; from < s.Records; from += 100 {
		op := operation{Key: uint64(from), Count: min(100, s.Records-from)}
		rows := records(seed, op, s.ValueBytes)
		start := time.Now()
		err := db.Insert(ctx, rows)
		if timed {
			ns := time.Since(start).Nanoseconds()
			samples = append(samples, ns)
			wall += ns
		}
		if err != nil {
			return samples, wall, fmt.Errorf("seed key %d: %w", from, err)
		}
	}
	return samples, wall, nil
}

func createTemplate(ctx context.Context, work Work, adapter engine.Adapter, s Scenario) (string, error) {
	dir, err := os.MkdirTemp(work.TempDir, "fixture-")
	if err != nil {
		return "", err
	}
	db, _, err := adapter.Open(dir)
	if err != nil {
		return "", err
	}
	_, _, err = load(ctx, db, work.Seed, s, false)
	return dir, errors.Join(err, db.Close())
}

func copyFixture(source, dest string) error {
	return filepath.WalkDir(source, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		target := filepath.Join(dest, relative)
		if d.IsDir() {
			return os.Mkdir(target, 0700)
		}
		return copyFile(path, target)
	})
}

func copyFile(source, dest string) (err error) {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, output.Close()) }()
	if clone(output, input) == nil {
		return nil
	}
	_, err = io.Copy(output, input)
	return err
}

func measure(ctx context.Context, work Work, adapter engine.Adapter, s Scenario, info engine.Info, template, executable string) (result Result, metadata engine.Info) {
	result = Result{Scenario: s.ID, Status: "Passed"}
	metadata = info
	dir, err := os.MkdirTemp(work.TempDir, "sample-")
	if err != nil {
		result.fail(err)
		return
	}
	defer func() { result.fail(os.RemoveAll(dir)) }()
	if err := copyFixture(template, dir); err != nil {
		result.fail(err)
		return
	}
	db, nativeVersion, err := adapter.Open(dir)
	if err != nil {
		result.fail(err)
		return
	}
	defer func() { result.fail(db.Close()) }()
	metadata = adapter.Describe(nativeVersion)
	for i := range 64 {
		key := mix(work.Seed+uint64(i)) % uint64(s.Records)
		value, err := db.Get(ctx, key)
		if err == nil && !bytes.Equal(value, Value(work.Seed, key, 0, s.ValueBytes)) {
			err = fmt.Errorf("fixture warmup differs at key %d", key)
		}
		if err != nil {
			result.fail(err)
			return
		}
	}
	var ops []operation
	if s.Layer == "http" {
		result, err = measureHTTP(ctx, executable, s, work.Seed, db)
		if err != nil {
			result.fail(err)
			return
		}
		ops = make([]operation, s.Operations)
		for i := range ops {
			ops[i] = plan(s, work.Seed, i)
		}
	} else {
		var outcomes []outcome
		var wall int64
		ops, outcomes, wall = execute(ctx, s, work.Seed, func(ctx context.Context, op operation, rows []engine.Record) outcome {
			return direct(ctx, db, op, rows)
		})
		result = summarize(s, work.Seed, ops, outcomes, wall)
	}
	switch s.Operation {
	case "insert", "update", "delete", "http":
		result.fail(verify(ctx, s, work.Seed, db, ops))
	case "mixed":
		if s.UpdatePercent != 0 {
			result.fail(verify(ctx, s, work.Seed, db, ops))
		}
	}
	return
}

func reopen(ctx context.Context, work Work, adapter engine.Adapter, s Scenario, info engine.Info) (result Result, metadata engine.Info) {
	result = Result{Scenario: s.ID, Status: "Passed"}
	metadata = info
	for _, capability := range s.Requires {
		if !slices.Contains(info.Capabilities, capability) {
			result.Status, result.Reason = "Unsupported", "requires "+capability
			return
		}
	}
	dir, err := os.MkdirTemp(work.TempDir, "reopen-")
	if err != nil {
		result.fail(err)
		return
	}
	defer func() { result.fail(os.RemoveAll(dir)) }()
	db, nativeVersion, err := adapter.Open(dir)
	if err != nil {
		result.fail(err)
		return
	}
	metadata = adapter.Describe(nativeVersion)
	samples, wall, err := load(ctx, db, work.Seed, s, true)
	result.Wall = wall
	if err = errors.Join(err, db.Close()); err != nil {
		result.fail(err)
		return
	}
	result.Metrics = map[string]Metric{"seed batch": {
		Attempts: len(samples), Completed: len(samples), Bytes: int64(s.Records * s.ValueBytes), Latency: distribution(samples),
	}}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		result.Disk += info.Size()
		result.Allocated += allocated(info)
		return nil
	})
	if err != nil {
		result.fail(err)
		return
	}
	start := time.Now()
	db, _, err = adapter.Open(dir)
	result.Open = time.Since(start).Nanoseconds()
	if err != nil {
		result.fail(err)
		return
	}
	defer func() { result.fail(db.Close()) }()
	key := uint64(s.Records / 2)
	start = time.Now()
	value, err := db.Get(ctx, key)
	result.FirstRead = time.Since(start).Nanoseconds()
	if err == nil && !bytes.Equal(value, Value(work.Seed, key, 0, s.ValueBytes)) {
		err = fmt.Errorf("first read differs after reopen")
	}
	result.fail(err)
	result.fail(verify(ctx, s, work.Seed, db, nil))
	return
}

func fileTrial(work Work, s Scenario) (result Result) {
	result = Result{Scenario: s.ID, Status: "Passed", Metrics: make(map[string]Metric)}
	file, err := os.CreateTemp(work.TempDir, "file-")
	if err != nil {
		result.fail(err)
		return
	}
	defer func() { result.fail(os.Remove(file.Name())) }()
	defer func() { result.fail(file.Close()) }()
	block := Value(work.Seed, 0, 0, s.ValueBytes)
	buffer := make([]byte, len(block)*s.Operations)
	for offset := 0; offset < len(buffer); offset += len(block) {
		copy(buffer[offset:], block)
	}
	write := func() error {
		_, err := file.Write(buffer)
		if err != nil {
			return err
		}
		return file.Sync()
	}
	read := func() error {
		_, err := io.ReadFull(file, buffer)
		return err
	}
	sample := func(kind string, operation func() error) {
		start := time.Now()
		err := operation()
		elapsed := time.Since(start).Nanoseconds()
		result.Wall += elapsed
		if err != nil {
			result.fail(err)
			return
		}
		result.Metrics[kind] = Metric{Attempts: 1, Completed: 1, Bytes: int64(len(buffer)), Latency: distribution([]int64{elapsed})}
	}
	sample("write + fsync", write)
	if result.Status == "Failed" {
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		result.fail(err)
		return
	}
	clear(buffer)
	sample("cached read", read)
	for offset := 0; offset < len(buffer); offset += len(block) {
		if !bytes.Equal(buffer[offset:offset+len(block)], block) {
			result.fail(fmt.Errorf("file contents differ at byte %d", offset))
			break
		}
	}
	return
}
