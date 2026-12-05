package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sametcn99/go-embedded-db-benchmarks/internal/bench"
	"github.com/sametcn99/go-embedded-db-benchmarks/internal/engine"
)

func TestReportRatesAndFailures(t *testing.T) {
	const id = "read-random-256"
	s := bench.Scenario{ID: id, Layer: "engine", Operation: "get", Records: 100, ValueBytes: 256, Operations: 10, Workers: 1}
	good := func(ns int64) bench.Result {
		return bench.Result{
			Scenario: id, Status: "Passed", Wall: ns,
			Metrics: map[string]bench.Metric{"get": {
				Attempts: 10, Completed: 10, Bytes: 10 * bench.MiB,
				Latency: bench.Distribution{Count: 10, P50: 1e6, P95: ns / 1000, P99: 3e6},
			}},
		}
	}
	data := bench.Report{
		Schema: bench.Version, ID: "test-1", Status: "Failed", Profile: "full", Repeats: 3,
		Scenarios:   []bench.Scenario{s},
		ArtifactURL: "https://github.com/sametcn99/go-embedded-db-benchmarks/actions/runs/1/artifacts/2",
		Trials: []bench.Trial{
			{Repeat: 1, Engine: engine.Info{ID: "test"}, Results: []bench.Result{good(2e9)}},
			{Repeat: 2, Engine: engine.Info{ID: "test"}, Results: []bench.Result{good(1e9)}},
			{Repeat: 3, Engine: engine.Info{ID: "test"}, Results: []bench.Result{good(3e9)}},
			{Repeat: 1, Engine: engine.Info{ID: "other"}, Results: []bench.Result{{Scenario: id, Status: "Failed", Reason: "invalid row | unexpected"}}},
		},
	}
	dir := t.TempDir()
	summary := filepath.Join(dir, "actions-summary")
	if err := Write(dir, summary, data); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		"5.0", "1.000–3.000", "5.00", "invalid row \\| unexpected",
		"Download report and results", "30 / 30",
	} {
		raw, err := os.ReadFile(summary)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), expected) {
			t.Errorf("summary is missing %q", expected)
		}
	}
	read, err := Read(filepath.Join(dir, "results.json"))
	if err != nil || read.ID != data.ID {
		t.Fatalf("report roundtrip: %q, %v", read.ID, err)
	}
}

func TestSitePublishesHistoryAndLatest(t *testing.T) {
	history := t.TempDir()
	frontend := t.TempDir()
	out := t.TempDir()
	if err := os.Mkdir(filepath.Join(frontend, "assets"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(frontend, "index.html"), []byte(`<html><head><script src="./assets/app.js"></script></head></html>`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(frontend, "assets", "app.js"), []byte("void 0"), 0644); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"run-1", "run-2"} {
		data := bench.Report{Schema: bench.Version, ID: id, Status: "Passed", Profile: "full", Started: time.Unix(int64(i), 0)}
		if err := Write(filepath.Join(history, id), "", data); err != nil {
			t.Fatal(err)
		}
	}
	if err := Site(history, out, frontend); err != nil {
		t.Fatal(err)
	}
	for file, base := range map[string]string{"index.html": "./", "history.html": "./", "runs/run-1/index.html": "../../", "runs/run-2/index.html": "../../"} {
		raw, err := os.ReadFile(filepath.Join(out, file))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `<base href="`+base+`">`) || !strings.Contains(string(raw), "./assets/app.js") {
			t.Errorf("incorrect frontend paths in %s", file)
		}
	}
	raw, err := os.ReadFile(filepath.Join(out, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var index historyIndex
	if err := json.Unmarshal(raw, &index); err != nil {
		t.Fatal(err)
	}
	if index.Latest != "run-2" || len(index.Runs) != 2 || index.Runs[1].ID != "run-1" {
		t.Fatalf("invalid latest run or history: %+v", index)
	}
	for _, path := range []string{"runs/run-1/results.json", "runs/run-2/report.md", "assets/app.js"} {
		if _, err := os.Stat(filepath.Join(out, path)); err != nil {
			t.Error(err)
		}
	}
}
