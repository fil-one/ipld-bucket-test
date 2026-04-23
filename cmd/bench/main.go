// Command bench runs a YAML-declared benchmark matrix and emits the combined
// results as a JSON array to disk. Intended invocation:
//
//	go run ./cmd/bench -config configs/full-matrix-small.yaml -output results/small.json
//
// Run() is exported so tests can drive the CLI without shelling out to a
// binary.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/storacha/ipld-bucket-test/internal/harness"
)

// Run is the CLI entry point. args mirrors os.Args (args[0] is the program
// name, args[1:] are flags). Returns nil on success, an error otherwise —
// main() translates non-nil errors into stderr + non-zero exit.
func Run(args []string) error {
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	configPath := fs.String("config", "", "YAML scenario config (required)")
	outputPath := fs.String("output", "", "output JSON file (optional; elided if empty)")
	fixtureDir := fs.String("fixture-dir", "", "override fixture directory for every scenario (optional)")

	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *configPath == "" {
		return errors.New("bench: -config is required")
	}

	data, err := os.ReadFile(*configPath)
	if err != nil {
		return fmt.Errorf("bench: read config: %w", err)
	}

	scenarios, err := ParseConfig(data)
	if err != nil {
		return err
	}
	if *fixtureDir != "" {
		for i := range scenarios {
			scenarios[i].FixtureDir = *fixtureDir
		}
	}

	h := harness.New()
	ctx := context.Background()
	results := make([]*harness.Result, 0, len(scenarios))
	runStart := time.Now()
	fmt.Fprintf(os.Stderr, "bench: %d scenario(s) queued\n", len(scenarios))
	for i, s := range scenarios {
		scenStart := time.Now()
		fmt.Fprintf(os.Stderr, "[%d/%d] %s ... ", i+1, len(scenarios), s.Name)
		r, err := h.Run(ctx, s)
		if err != nil {
			fmt.Fprintf(os.Stderr, "FAIL (%v)\n", err)
			return fmt.Errorf("bench: scenario %q: %w", s.Name, err)
		}
		fmt.Fprintf(os.Stderr, "done in %v\n", time.Since(scenStart).Round(time.Millisecond))
		results = append(results, r)
	}
	fmt.Fprintf(os.Stderr, "bench: %d scenarios complete in %v\n", len(scenarios), time.Since(runStart).Round(time.Second))

	if *outputPath != "" {
		out, err := json.MarshalIndent(results, "", "  ")
		if err != nil {
			return fmt.Errorf("bench: marshal results: %w", err)
		}
		if err := os.WriteFile(*outputPath, out, 0o644); err != nil {
			return fmt.Errorf("bench: write output: %w", err)
		}
	}
	return nil
}

func main() {
	if err := Run(os.Args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
