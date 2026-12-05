// Package report renders English benchmark reports for Actions and GitHub Pages.
package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sametcn99/go-embedded-db-benchmarks/internal/bench"
)

const methodology = "The same seeded fixture and operation trace are used across engines. " +
	"Every trial opens an isolated copy of a closed fixture. The first 64 point reads warm the database before timed operations. " +
	"Fixture preparation, warm-up and verification are outside measured wall time. Reads include value materialization. " +
	"Engine and thread scheduling, lock contention and synchronized commits are included. " +
	"The HTTP client is a separate process on the same host and reads the full response body. " +
	"The steady scenario uses closed-loop clients. The burst releases 1,000 clients together in the full profile, then each client issues its remaining requests sequentially. " +
	"HTTP uses connection reuse and measures the whole CRUD path over loopback. " +
	"OS file caches are retained for reopen and file reads. Reopen includes driver initialization. " +
	"Seed throughput measures summed batch commit time and excludes fixture generation and database open/close. " +
	"Logical bytes count value bytes transferred by successful reads and writes. Footprints include database data and sidecar files after close. " +
	"Filesystem output measures a sequential write plus fsync and a cached read on the same volume. " +
	"Latency percentiles use nearest rank for successful operations in each repeat. " +
	"Across repeats, rates and percentiles are medians of repeat-level statistics. " +
	"Errors count invalid responses and failed operations, including timeouts. " +
	"Compare results from equivalent profiles and runner environments. Hosted runner CPU models and shared load can vary."

func Read(path string) (bench.Report, error) {
	var data bench.Report
	raw, err := os.ReadFile(path)
	if err != nil {
		return data, err
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return data, err
	}
	if data.Schema != bench.Version || data.ID == "" {
		return data, fmt.Errorf("invalid report %s", path)
	}
	return data, nil
}

func Write(dir, summaryPath string, data bench.Report) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	summary := markdown(data, false)
	for _, file := range []struct {
		name string
		data []byte
	}{
		{"results.json", append(raw, '\n')}, {"report.md", []byte(markdown(data, true))}, {"summary.md", []byte(summary)},
	} {
		if err := os.WriteFile(filepath.Join(dir, file.name), file.data, 0644); err != nil {
			return err
		}
	}
	if summaryPath == "" {
		return nil
	}
	file, err := os.OpenFile(summaryPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = file.WriteString(summary)
	return errors.Join(err, file.Close())
}

type cell struct {
	results []bench.Result
	status  string
}

func group(data bench.Report) ([]string, map[string]map[string]cell) {
	var engines []string
	cells := make(map[string]map[string]cell)
	for _, trial := range data.Trials {
		id := trial.Engine.ID
		if _, exists := cells[id]; !exists {
			cells[id] = make(map[string]cell)
			if id != "filesystem" {
				engines = append(engines, id)
			}
		}
		for _, result := range trial.Results {
			c := cells[id][result.Scenario]
			c.results = append(c.results, result)
			switch {
			case result.Status == "Failed" || c.status == "Failed":
				c.status = "Failed"
			case result.Status == "Unsupported" || c.status == "Unsupported":
				c.status = "Unsupported"
			default:
				c.status = "Passed"
			}
			cells[id][result.Scenario] = c
		}
	}
	slices.Sort(engines)
	return engines, cells
}

func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	slices.Sort(values)
	n := len(values)
	return (values[n/2] + values[(n-1)/2]) / 2
}

func safe(str string) string {
	str = strings.NewReplacer("\\", "\\\\", "\n", " ", "\r", " ", "|", "\\|", "<", "&lt;", ">", "&gt;", "[", "\\[", "]", "\\]").Replace(str)
	return str
}

func link(label, rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" {
		return ""
	}
	return fmt.Sprintf("[%s](<%s>)", label, u.String())
}

func markdown(data bench.Report, detailed bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Embedded database benchmarks\n\n**%s** · %s profile · %d repeats · %s\n\n",
		safe(data.Status), safe(data.Profile), data.Repeats, data.Started.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "Run `%s` at commit `%s` with seed `%d`.\n\n", safe(data.ID), safe(data.Commit), data.Seed)
	var links []string
	for _, item := range []string{link("Actions run", data.ActionsURL), link("Download report and results", data.ArtifactURL)} {
		if item != "" {
			links = append(links, item)
		}
	}
	if detailed {
		links = append(links, "[Raw JSON](results.json)")
	}
	if len(links) > 0 {
		fmt.Fprintf(&b, "%s\n\n", strings.Join(links, " · "))
	}

	engines, cells := group(data)
	failures(&b, data, detailed)
	fmt.Fprintf(&b, "## Run environment\n\n")
	fmt.Fprintf(&b, "| CPU | Target | Kernel | Go | Logical CPUs | GOMAXPROCS | Filesystem | Runner image |\n| --- | --- | --- | --- | ---: | ---: | --- | --- |\n")
	h := data.Host
	fmt.Fprintf(&b, "| %s | %s/%s | %s | %s | %d | %d | %s | %s |\n\n", safe(h.CPU), safe(h.OS), safe(h.Arch), safe(h.Kernel),
		safe(h.GoVersion), h.LogicalCPUs, h.GoMaxProcs, safe(h.Filesystem), safe(h.RunnerImage))

	for _, layer := range []string{"engine", "http"} {
		title := "Direct database operations"
		if layer == "http" {
			title = "HTTP request load"
		}
		fmt.Fprintf(&b, "## %s\n\n", title)
		fmt.Fprintln(&b, "Median completed operations per second. Repeat ranges appear in brackets. A batch or range counts as one operation.")
		fmt.Fprintln(&b)
		fmt.Fprint(&b, "| Scenario | Records | Value | Workers | Operations |")
		for _, id := range engines {
			fmt.Fprintf(&b, " %s |", safe(id))
		}
		fmt.Fprint(&b, "\n| --- | ---: | ---: | ---: | ---: |")
		for range engines {
			fmt.Fprint(&b, " ---: |")
		}
		fmt.Fprintln(&b)
		for _, s := range data.Scenarios {
			if s.Layer != layer || s.Operation == "reopen" {
				continue
			}
			fmt.Fprintf(&b, "| %s | %d | %d B | %d | %d |", s.ID, s.Records, s.ValueBytes, s.Workers, s.Operations)
			for _, id := range engines {
				c := cells[id][s.ID]
				switch {
				case c.status == "Passed" && len(c.results) == data.Repeats:
					var rates []float64
					for _, r := range c.results {
						completed := 0
						for _, m := range r.Metrics {
							completed += m.Completed
						}
						rates = append(rates, float64(completed)*1e9/float64(r.Wall))
					}
					mid := median(rates)
					if len(rates) == 1 {
						fmt.Fprintf(&b, " %.1f |", mid)
					} else {
						fmt.Fprintf(&b, " %.1f [%.1f–%.1f] |", mid, rates[0], rates[len(rates)-1])
					}
				case c.status == "" || c.status == "Passed":
					fmt.Fprint(&b, " Missing |")
				default:
					fmt.Fprintf(&b, " %s |", safe(c.status))
				}
			}
			fmt.Fprintln(&b)
		}
		fmt.Fprintln(&b)
	}

	fmt.Fprint(&b, "## Disk, load and reopen\n\n")
	fmt.Fprint(&b, "Medians across complete repeats. Allocated size reflects host filesystem block accounting where available.\n\n")
	fmt.Fprint(&b, "| Engine | Value | Batch commits/s | Load MiB/s | File MiB | Allocated MiB | Reopen ms | First read ms |\n")
	fmt.Fprint(&b, "| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	for _, s := range data.Scenarios {
		if s.Operation != "reopen" {
			continue
		}
		for _, id := range engines {
			c := cells[id][s.ID]
			if c.status != "Passed" || len(c.results) != data.Repeats {
				continue
			}
			var rate, speed, disk, allocated, open, first []float64
			for _, r := range c.results {
				m := r.Metrics["seed batch"]
				rate = append(rate, float64(m.Completed)*1e9/float64(r.Wall))
				speed = append(speed, mibPerSecond(m.Bytes, r.Wall))
				disk = append(disk, float64(r.Disk)/bench.MiB)
				allocated = append(allocated, float64(r.Allocated)/bench.MiB)
				open = append(open, millis(r.Open))
				first = append(first, millis(r.FirstRead))
			}
			fmt.Fprintf(&b, "| %s | %d B | %.1f | %.2f | %.2f | %.2f | %.3f | %.3f |\n",
				safe(id), s.ValueBytes, median(rate), median(speed), median(disk), median(allocated), median(open), median(first))
		}
	}
	fmt.Fprint(&b, "\n### Filesystem baseline\n\n")
	fmt.Fprint(&b, "| Operation | Median MiB/s | Repeat range MiB/s |\n| --- | ---: | ---: |\n")
	c := cells["filesystem"]["file-sequential"]
	if c.status == "Passed" && len(c.results) == data.Repeats {
		for _, kind := range []string{"write + fsync", "cached read"} {
			var rates []float64
			for _, r := range c.results {
				m := r.Metrics[kind]
				rates = append(rates, mibPerSecond(m.Bytes, m.Latency.Max))
			}
			mid := median(rates)
			fmt.Fprintf(&b, "| %s | %.2f | %.2f–%.2f |\n", kind, mid, rates[0], rates[len(rates)-1])
		}
	}
	fmt.Fprintln(&b)
	details(&b, data, engines, cells, detailed)
	fmt.Fprint(&b, "## Methodology\n\n")
	fmt.Fprintln(&b, methodology)
	fmt.Fprintln(&b)
	seen := make(map[string]bool)
	fmt.Fprint(&b, "| Engine | Version | Driver | Worker runtime | Commit and concurrency settings |\n| --- | --- | --- | --- | --- |\n")
	for _, trial := range data.Trials {
		e := trial.Engine
		if e.ID == "filesystem" || seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", safe(e.ID), safe(e.Version), safe(e.Driver), safe(trial.Runtime), safe(e.Durability))
	}
	var initialOrder []string
	for _, trial := range data.Trials {
		if trial.Repeat == 1 && trial.Engine.ID != "filesystem" {
			initialOrder = append(initialOrder, trial.Engine.ID)
		}
	}
	selection := ""
	if len(initialOrder) != 0 {
		selection = " -engines " + strings.Join(initialOrder, ",")
	}
	fmt.Fprintf(&b, "\n## Reproduce\n\nUse the recorded commit, the Go toolchain in `go.mod` and CGO.\n\n"+
		"```sh\ngo build -o dbbench ./cmd/dbbench\nGOMAXPROCS=%d ./dbbench run -profile %s -seed %d%s -output results\n```\n",
		max(1, data.Host.GoMaxProcs), safe(data.Profile), data.Seed, selection)
	return b.String()
}

func failures(b *strings.Builder, data bench.Report, detailed bool) {
	if data.Status == "Passed" {
		return
	}
	fmt.Fprint(b, "## Incomplete measurements\n\n")
	var shown, total int
	for _, trial := range data.Trials {
		for _, result := range trial.Results {
			if result.Status == "Passed" {
				continue
			}
			total++
			if detailed || shown < 24 {
				fmt.Fprintf(b, "- **%s** · %s · %s · repeat %d · %s\n",
					safe(result.Status), safe(trial.Engine.ID), safe(result.Scenario), trial.Repeat, safe(result.Reason))
				shown++
			}
		}
	}
	if total > shown {
		fmt.Fprintf(b, "\n%d additional entries are in the detailed report.\n", total-shown)
	}
	fmt.Fprintln(b)
}

func millis(ns int64) float64 { return float64(ns) / 1e6 }

func mibPerSecond(n, ns int64) float64 {
	if ns <= 0 {
		return 0
	}
	return (float64(n) / bench.MiB) / (float64(ns) / 1e9)
}

func details(b *strings.Builder, data bench.Report, engines []string, cells map[string]map[string]cell, detailed bool) {
	fmt.Fprint(b, "## Latency and operation outcomes\n\n")
	fmt.Fprint(b, "Percentiles are in milliseconds. Completed and errors are totals over measured repeats. The p95 range shows variation between repeats.\n\n")
	for _, s := range data.Scenarios {
		if s.Layer == "filesystem" {
			continue
		}
		if !detailed && s.Layer != "http" && s.ID != "read-random-256" && s.ID != "update-random-256" && s.ID != "mixed-32w-5u" {
			continue
		}
		fmt.Fprintf(b, "### %s\n\n", s.ID)
		fmt.Fprint(b, "| Engine | Operation | Completed / attempted | Errors / timeouts | p50 ms | p95 ms | p99 ms | p95 range ms | Median MiB/s |\n")
		fmt.Fprint(b, "| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n")
		for _, id := range engines {
			c := cells[id][s.ID]
			kinds := make(map[string]bool)
			for _, r := range c.results {
				for kind := range r.Metrics {
					kinds[kind] = true
				}
			}
			var names []string
			for kind := range kinds {
				names = append(names, kind)
			}
			slices.Sort(names)
			for _, kind := range names {
				var p50, p95, p99, rate []float64
				var completed, attempts, errs, timeouts int
				for _, r := range c.results {
					m, ok := r.Metrics[kind]
					if !ok {
						continue
					}
					completed += m.Completed
					attempts += m.Attempts
					errs += m.Errors
					timeouts += m.Timeouts
					if m.Completed != 0 {
						p50 = append(p50, millis(m.Latency.P50))
						p95 = append(p95, millis(m.Latency.P95))
						p99 = append(p99, millis(m.Latency.P99))
						rate = append(rate, mibPerSecond(m.Bytes, r.Wall))
					}
				}
				fmt.Fprintf(b, "| %s | %s | %d / %d | %d / %d |", safe(id), safe(kind), completed, attempts, errs, timeouts)
				if len(p95) == 0 {
					fmt.Fprintln(b, " — | — | — | — | — |")
					continue
				}
				p95Median := median(p95)
				fmt.Fprintf(b, " %.3f | %.3f | %.3f | %.3f–%.3f | %.2f |\n",
					median(p50), p95Median, median(p99), p95[0], p95[len(p95)-1], median(rate))
			}
		}
		fmt.Fprintln(b)
	}
}
