// Package bench defines the worker protocol, workload catalog and measurement harness.
package bench

import (
	"encoding/binary"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/sametcn99/go-embedded-db-benchmarks/internal/engine"
)

const Version = 1
const Seed uint64 = 20261205
const MiB = 1 << 20

type Scenario struct {
	ID            string   `json:"id"`
	Layer         string   `json:"layer"`
	Operation     string   `json:"operation"`
	Order         string   `json:"order"`
	Records       int      `json:"records"`
	ValueBytes    int      `json:"value_bytes"`
	Operations    int      `json:"operations"`
	Workers       int      `json:"workers"`
	Batch         int      `json:"batch"`
	UpdatePercent int      `json:"update_percent"`
	Requires      []string `json:"requires"`
}

type Work struct {
	Schema    int        `json:"schema_version"`
	Seed      uint64     `json:"seed"`
	Engine    string     `json:"engine"`
	Repeat    int        `json:"repeat"`
	TempDir   string     `json:"temp_dir"`
	Scenarios []Scenario `json:"scenarios"`
}

type Distribution struct {
	Count   int         `json:"count"`
	Min     int64       `json:"min_ns"`
	P50     int64       `json:"p50_ns"`
	P95     int64       `json:"p95_ns"`
	P99     int64       `json:"p99_ns"`
	Max     int64       `json:"max_ns"`
	Buckets map[int]int `json:"log2_ns_buckets"`
}

type Metric struct {
	Attempts  int          `json:"attempts"`
	Completed int          `json:"completed"`
	Errors    int          `json:"errors"`
	Timeouts  int          `json:"timeouts"`
	Bytes     int64        `json:"logical_bytes"`
	Latency   Distribution `json:"latency"`
}

type Result struct {
	Scenario  string            `json:"scenario"`
	Status    string            `json:"status"`
	Reason    string            `json:"reason,omitempty"`
	Wall      int64             `json:"wall_ns,omitempty"`
	Disk      int64             `json:"database_file_bytes,omitempty"`
	Allocated int64             `json:"allocated_file_bytes,omitempty"`
	Open      int64             `json:"reopen_ns,omitempty"`
	FirstRead int64             `json:"first_read_ns,omitempty"`
	Metrics   map[string]Metric `json:"metrics,omitempty"`
}

type Trial struct {
	Schema  int         `json:"schema_version"`
	Repeat  int         `json:"repeat"`
	Engine  engine.Info `json:"engine"`
	Runtime string      `json:"runtime"`
	Results []Result    `json:"results"`
}

type Host struct {
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	CPU         string `json:"cpu"`
	LogicalCPUs int    `json:"logical_cpus"`
	GoMaxProcs  int    `json:"gomaxprocs"`
	GoVersion   string `json:"go_version"`
	Kernel      string `json:"kernel"`
	Filesystem  string `json:"filesystem"`
	RunnerImage string `json:"runner_image"`
}

type Report struct {
	Schema      int        `json:"schema_version"`
	ID          string     `json:"id"`
	Commit      string     `json:"commit"`
	ActionsURL  string     `json:"actions_url,omitempty"`
	ArtifactURL string     `json:"artifact_url,omitempty"`
	Started     time.Time  `json:"started_utc"`
	Finished    time.Time  `json:"finished_utc"`
	Profile     string     `json:"profile"`
	Seed        uint64     `json:"seed"`
	Repeats     int        `json:"repeats"`
	Status      string     `json:"status"`
	Host        Host       `json:"host"`
	Scenarios   []Scenario `json:"scenarios"`
	Trials      []Trial    `json:"trials"`
}

func Catalog(profile string) ([]Scenario, int, error) {
	records, points, mixed, httpCount, files, repeats := 100000, 1000, 4000, 10000, 64, 3
	workers := []int{1, 8, 32, 128}
	httpWorkers := []int{64, 1000}
	if profile == "smoke" {
		records, points, mixed, httpCount, files, repeats = 256, 24, 32, 64, 1, 1
		workers, httpWorkers = []int{1, 8}, []int{4, 16}
	} else if profile != "full" {
		return nil, 0, fmt.Errorf("unknown profile %q (choose smoke or full)", profile)
	}
	var scenarios []Scenario
	for _, size := range []int{256, 4096} {
		add := func(id, operation, order string, count, batch int, caps ...string) {
			scenarios = append(scenarios, Scenario{
				fmt.Sprintf("%s-%d", id, size), "engine", operation, order,
				records, size, count, 1, batch, 0, caps,
			})
		}
		add("read-sequential", "get", "sequential", points, 1, "get")
		add("read-random", "get", "random", points, 1, "get")
		add("read-missing", "miss", "random", points, 1, "get")
		add("insert-sequential", "insert", "sequential", points, 1, "insert")
		add("insert-random", "insert", "random", points, 1, "insert")
		add("insert-batch-100", "insert", "sequential", (points+9)/10, 100, "insert", "atomic_batch")
		add("update-random", "update", "random", points, 1, "update")
		add("delete-random", "delete", "random", points, 1, "delete")
		add("range-20", "scan", "random", min(points, 128), 20, "scan")
		add("range-100", "scan", "random", min(points, 128), 100, "scan")
		add("load-reopen", "reopen", "sequential", records, 100, "insert", "atomic_batch", "get", "reopen")
	}
	for _, concurrency := range workers {
		for _, writes := range []int{0, 5, 50} {
			caps := []string{"get"}
			if writes != 0 {
				caps = append(caps, "update")
			}
			scenarios = append(scenarios, Scenario{fmt.Sprintf("mixed-%dw-%du", concurrency, writes),
				"engine", "mixed", "random", records, 256, mixed, concurrency, 1, writes, caps})
		}
	}
	for i, concurrency := range httpWorkers {
		mode := []string{"steady", "burst"}[i]
		scenarios = append(scenarios, Scenario{"http-" + mode, "http", "http", mode, records, 256,
			httpCount, concurrency, 1, 0, []string{"get", "insert", "update", "delete"}})
	}
	scenarios = append(scenarios, Scenario{"file-sequential", "filesystem", "file", "sequential",
		0, MiB, files, 1, 1, 0, nil})
	return scenarios, repeats, nil
}

func validateWork(work Work) error {
	if work.Schema != Version || work.Repeat < 1 || work.Repeat > 3 || !filepath.IsAbs(work.TempDir) || len(work.Scenarios) == 0 {
		return fmt.Errorf("invalid worker configuration")
	}
	for _, s := range work.Scenarios {
		supported := false
		for _, profile := range []string{"full", "smoke"} {
			catalog, _, _ := Catalog(profile)
			for _, candidate := range catalog {
				if s.ID == candidate.ID && sameScenario(s, candidate) {
					supported = true
				}
			}
		}
		if !supported {
			return fmt.Errorf("invalid scenario %q", s.ID)
		}
	}
	return nil
}

func sameScenario(a, b Scenario) bool {
	return a.ID == b.ID && a.Layer == b.Layer && a.Operation == b.Operation && a.Order == b.Order &&
		a.Records == b.Records && a.ValueBytes == b.ValueBytes && a.Operations == b.Operations && a.Workers == b.Workers &&
		a.Batch == b.Batch && a.UpdatePercent == b.UpdatePercent && slices.Equal(a.Requires, b.Requires)
}

// mix is the SplitMix64 finalizer. Unsigned arithmetic wraps by definition.
func mix(x uint64) uint64 {
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

func Value(seed, key, revision uint64, size int) []byte {
	value := make([]byte, size)
	state := seed ^ mix(key+1) ^ mix(revision+1)
	for i := 0; i < len(value); i += 8 {
		state += 0x9e3779b97f4a7c15
		var chunk [8]byte
		binary.LittleEndian.PutUint64(chunk[:], mix(state))
		copy(value[i:], chunk[:])
	}
	return value
}
