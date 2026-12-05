package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/sametcn99/go-embedded-db-benchmarks/internal/bench"
	"github.com/sametcn99/go-embedded-db-benchmarks/internal/engine"
	"github.com/sametcn99/go-embedded-db-benchmarks/internal/report"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := command(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "dbbench:", err)
		os.Exit(1)
	}
}

func command(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Println("Usage: dbbench <list|run|report> [flags]")
		return nil
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		profile := flags.String("profile", "full", "Benchmark profile")
		if err := parse(flags, args[1:]); err != nil {
			return err
		}
		scenarios, _, err := bench.Catalog(*profile)
		if err != nil {
			return err
		}
		fmt.Println("Engines")
		for _, adapter := range engine.All {
			fmt.Printf("  %-10s %s\n", adapter.ID, adapter.Durability)
		}
		fmt.Println("Scenarios")
		for _, scenario := range scenarios {
			unit := "operations"
			switch scenario.Operation {
			case "reopen":
				unit = "seed records"
			case "file":
				unit = "MiB per file pass"
			}
			fmt.Printf("  %-24s %-11s %d workers, %d %s\n", scenario.ID, scenario.Layer, scenario.Workers, scenario.Operations, unit)
		}
		return nil
	case "run":
		profile := flags.String("profile", "smoke", "Benchmark profile (smoke or full)")
		seed := flags.Uint64("seed", bench.Seed, "Deterministic fixture seed")
		selection := flags.String("engines", "", "Comma-separated engine IDs (default all)")
		out := flags.String("output", "results", "Output directory")
		tempDir := flags.String("temp-dir", os.TempDir(), "Existing directory for disposable databases")
		summary := flags.String("summary", "", "Append summary to this path")
		worker := flags.String("worker", "", "Executable implementing the worker protocol")
		if err := parse(flags, args[1:]); err != nil {
			return err
		}
		workPath, err := filepath.Abs(*tempDir)
		if err != nil {
			return err
		}
		var ids []string
		if *selection != "" {
			ids = strings.Split(*selection, ",")
		}
		data, runErr := bench.Run(ctx, *profile, *seed, ids, exe, *worker, workPath)
		if data.Schema == 0 {
			return runErr
		}
		if runErr != nil {
			data.Status = "Failed"
		}
		return errors.Join(runErr, report.Write(*out, *summary, data))
	case "report":
		input := flags.String("input", "results/results.json", "Input JSON report")
		out := flags.String("output", "results", "Output directory")
		summary := flags.String("summary", "", "Append summary to this path")
		history := flags.String("history", "", "Directory containing successful run subdirectories")
		site := flags.String("site", "", "Output directory for the static explorer and downloads")
		frontend := flags.String("frontend", "web/dist", "Directory containing the built React frontend")
		artifact := flags.String("artifact-url", "", "GitHub Actions artifact URL")
		if err := parse(flags, args[1:]); err != nil {
			return err
		}
		if *site != "" {
			return report.Site(*history, *site, *frontend)
		}
		data, err := report.Read(*input)
		if err != nil {
			return err
		}
		if *artifact != "" {
			data.ArtifactURL = *artifact
		}
		return report.Write(*out, *summary, data)
	case "worker":
		var work bench.Work
		if err := readRequest(&work); err != nil {
			return err
		}
		trial, err := bench.RunWorker(ctx, work, exe)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(trial)
	case "http-client":
		var work bench.HTTPWork
		if err := readRequest(&work); err != nil {
			return err
		}
		result, err := bench.RunHTTPClient(ctx, work)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func parse(flags *flag.FlagSet, args []string) error {
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	return nil
}

func readRequest(dst any) error {
	dec := json.NewDecoder(io.LimitReader(os.Stdin, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("expected exactly one JSON request")
	}
	return nil
}
