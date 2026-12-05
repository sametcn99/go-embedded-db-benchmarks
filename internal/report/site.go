package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/sametcn99/go-embedded-db-benchmarks/internal/bench"
)

type runSummary struct {
	ID      string    `json:"id"`
	Commit  string    `json:"commit"`
	Started time.Time `json:"started_utc"`
	Engines int       `json:"engine_count"`
}

type historyIndex struct {
	Schema int          `json:"schema_version"`
	Latest string       `json:"latest"`
	Runs   []runSummary `json:"runs"`
}

var safeID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,79}$`)

// Site assembles a built React frontend and benchmark history for static hosting.
func Site(history, output, frontend string) error {
	if history == "" || output == "" || frontend == "" {
		return fmt.Errorf("site requires history, output and frontend directories")
	}
	shell, err := os.ReadFile(filepath.Join(frontend, "index.html"))
	if err != nil {
		return fmt.Errorf("read built frontend index: %w", err)
	}
	if !bytes.Contains(shell, []byte("<head>")) {
		return fmt.Errorf("built frontend has no HTML head")
	}
	runs, err := readHistory(history)
	if err != nil {
		return err
	}
	if err := copyAssets(frontend, output); err != nil {
		return err
	}
	render := func(path, base string) error {
		page := bytes.Replace(shell, []byte("<head>"), []byte("<head>\n    <base href=\""+base+"\">"), 1)
		return os.WriteFile(path, page, 0644)
	}
	index := historyIndex{Schema: bench.Version, Latest: runs[0].ID}
	for _, run := range runs {
		dir := filepath.Join(output, "runs", run.ID)
		if err := Write(dir, "", run); err != nil {
			return err
		}
		if err := render(filepath.Join(dir, "index.html"), "../../"); err != nil {
			return err
		}
		engines, _ := group(run)
		index.Runs = append(index.Runs, runSummary{run.ID, run.Commit, run.Started, len(engines)})
	}
	data, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(output, "manifest.json"), append(data, '\n'), 0644); err != nil {
		return err
	}
	for _, name := range []string{"index.html", "history.html"} {
		if err := render(filepath.Join(output, name), "./"); err != nil {
			return err
		}
	}
	return nil
}

func readHistory(history string) ([]bench.Report, error) {
	entries, err := os.ReadDir(history)
	if err != nil {
		return nil, err
	}
	var runs []bench.Report
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		data, err := Read(filepath.Join(history, entry.Name(), "results.json"))
		if err != nil {
			return nil, err
		}
		if data.Status != "Passed" || data.Profile != "full" || data.ID != entry.Name() || !safeID.MatchString(data.ID) {
			return nil, fmt.Errorf("invalid successful history entry %q", entry.Name())
		}
		runs = append(runs, data)
	}
	if len(runs) == 0 {
		return nil, fmt.Errorf("no full reports in history")
	}
	slices.SortFunc(runs, func(a, b bench.Report) int { return b.Started.Compare(a.Started) })
	return runs, nil
}

func copyAssets(frontend, output string) error {
	source := os.DirFS(frontend)
	return fs.WalkDir(source, "assets", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(output, filepath.FromSlash(path))
		if entry.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		data, err := fs.ReadFile(source, path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0644)
	})
}
