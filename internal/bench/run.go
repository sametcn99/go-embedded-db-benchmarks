package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/sametcn99/go-embedded-db-benchmarks/internal/engine"
)

var engineID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

func Run(ctx context.Context, profile string, seed uint64, ids []string, executable, worker, tempRoot string) (Report, error) {
	scenarios, repeats, err := Catalog(profile)
	if err != nil {
		return Report{}, err
	}
	if len(ids) == 0 {
		for _, adapter := range engine.All {
			ids = append(ids, adapter.ID)
		}
	}
	external := worker != ""
	if !external {
		worker = executable
	}
	seen := make(map[string]bool)
	for _, id := range ids {
		if seen[id] {
			return Report{}, fmt.Errorf("duplicate engine %q", id)
		}
		seen[id] = true
		if !engineID.MatchString(id) || id == "filesystem" {
			return Report{}, fmt.Errorf("invalid engine ID %q", id)
		}
		if !external {
			if _, err := engine.Find(id); err != nil {
				return Report{}, err
			}
		}
	}
	root, err := os.MkdirTemp(tempRoot, "dbbench-")
	if err != nil {
		return Report{}, err
	}
	defer os.RemoveAll(root)
	report := Report{
		Schema: Version, Profile: profile, Seed: seed, Status: "Passed", Host: hostInfo(root),
		Started: time.Now().UTC(), Scenarios: scenarios, Repeats: repeats, Commit: commit(),
	}
	report.ID = report.Started.Format("20060102T150405.000000000Z")
	if runID := os.Getenv("GITHUB_RUN_ID"); runID != "" {
		report.ID = runID + "-" + os.Getenv("GITHUB_RUN_ATTEMPT")
		report.ActionsURL = os.Getenv("GITHUB_SERVER_URL") + "/" + os.Getenv("GITHUB_REPOSITORY") + "/actions/runs/" + runID
	}
	parts := make(map[string][]Scenario)
	for _, s := range scenarios {
		ID := "engine"
		if s.Layer == "filesystem" {
			ID = "filesystem"
		}
		parts[ID] = append(parts[ID], s)
	}
	for repeat := 1; repeat <= repeats; repeat++ {
		order := slices.Clone(ids)
		offset := (repeat - 1) % len(order)
		order = append(append([]string{}, order[offset:]...), order[:offset]...)
		order = append(order, "filesystem")
		for _, id := range order {
			if ctx.Err() != nil {
				report.Status = "Failed"
				report.Finished = time.Now().UTC()
				return report, ctx.Err()
			}
			category := "engine"
			if id == "filesystem" {
				category = id
			}
			work := Work{Version, seed, id, repeat, root, parts[category]}
			dir, err := os.MkdirTemp(root, "trial-")
			if err != nil {
				return report, err
			}
			work.TempDir = dir
			program := worker
			if id == "filesystem" {
				program = executable
			}
			trial := spawn(ctx, program, work)
			removeErr := os.RemoveAll(dir)
			report.Trials = append(report.Trials, trial)
			for _, result := range trial.Results {
				if result.Status != "Passed" {
					report.Status = "Failed"
				}
			}
			if removeErr != nil {
				return report, removeErr
			}
		}
	}
	report.Finished = time.Now().UTC()
	if report.Status == "Failed" {
		return report, errors.New("one or more required benchmark results failed")
	}
	return report, nil
}

func spawn(ctx context.Context, executable string, work Work) Trial {
	trial := Trial{Schema: Version, Repeat: work.Repeat, Engine: engine.Info{ID: work.Engine}}
	if adapter, lookupErr := engine.Find(work.Engine); lookupErr == nil {
		trial.Engine = adapter.Describe("")
	}
	sample, err := json.Marshal(work)
	if err == nil {
		cmd := childCommand(ctx, executable, "worker")
		cmd.Stdin, cmd.Stderr = bytes.NewReader(sample), os.Stderr
		var out bytes.Buffer
		cmd.Stdout = &out
		err = cmd.Run()
		if err == nil {
			var measured Trial
			err = json.Unmarshal(out.Bytes(), &measured)
			if err == nil {
				err = validateTrial(work, measured)
			}
			if err == nil {
				return measured
			}
		}
	}
	for _, s := range work.Scenarios {
		trial.Results = append(trial.Results, Result{Scenario: s.ID, Status: "Failed", Reason: "worker: " + err.Error()})
	}
	return trial
}

func childCommand(ctx context.Context, executable, subcommand string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, executable, subcommand)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	return cmd
}

func validateTrial(work Work, trial Trial) error {
	if trial.Schema != Version || trial.Engine.ID != work.Engine || trial.Repeat != work.Repeat ||
		len(trial.Results) != len(work.Scenarios) || trial.Runtime == "" {
		return errors.New("worker response does not match the request")
	}
	for i, r := range trial.Results {
		if r.Scenario != work.Scenarios[i].ID {
			return errors.New("worker returned an unexpected scenario")
		}
		switch r.Status {
		case "Passed":
			if r.Wall <= 0 || len(r.Metrics) == 0 {
				return errors.New("worker returned no samples for a passing scenario")
			}
			var count int
			for _, m := range r.Metrics {
				if m.Attempts <= 0 || m.Completed != m.Attempts || m.Latency.Count != m.Completed || m.Errors != 0 || m.Timeouts != 0 {
					return errors.New("passing worker response has inconsistent sample counts")
				}
				count += m.Completed
			}
			s := work.Scenarios[i]
			want := s.Operations
			switch s.Operation {
			case "file":
				want = 2
			case "reopen":
				want = (s.Records + 99) / 100
			}
			if count != want {
				return fmt.Errorf("worker completed %d samples for %s, expected %d", count, s.ID, want)
			}
		case "Unsupported", "Failed":
			if r.Reason == "" {
				return errors.New("worker omitted failure or unsupported reason")
			}
		default:
			return fmt.Errorf("unknown worker status %q", r.Status)
		}
	}
	return nil
}

func hostInfo(root string) Host {
	cpu := "unknown"
	raw, _ := os.ReadFile("/proc/cpuinfo")
	for line := range strings.SplitSeq(string(raw), "\n") {
		key, value, _ := strings.Cut(line, ":")
		if strings.TrimSpace(key) == "model name" {
			cpu = strings.TrimSpace(value)
			break
		}
	}
	kernel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	image := strings.TrimSpace(os.Getenv("ImageOS") + " " + os.Getenv("ImageVersion"))
	return Host{runtime.GOOS, runtime.GOARCH, cpu, runtime.NumCPU(), runtime.GOMAXPROCS(0),
		runtime.Version(), strings.TrimSpace(string(kernel)), filesystem(root), image}
}

func commit() string {
	if value := os.Getenv("GITHUB_SHA"); value != "" {
		return value
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				return setting.Value
			}
		}
	}
	return "uncommitted"
}
