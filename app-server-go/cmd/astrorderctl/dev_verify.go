//go:build !slimctl

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"astrorder.dev/app-server/internal/acceptance"
	"astrorder.dev/app-server/internal/parity"
	"astrorder.dev/app-server/internal/productregistry"
)

func runIsolatedVerify(args []string, output io.Writer) int {
	flags := flag.NewFlagSet("verify", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	isolated := flags.Bool("isolated", false, "run only the bounded private App acceptance slice")
	root := flags.String("root", "", "absolute repository/evidence root")
	appExecutable := flags.String("app-executable", "", "absolute freshly built App candidate")
	outputDir := flags.String("output-dir", "", "absolute fresh output directory below root")
	candidateRevision := flags.String("candidate-revision", "", "expected full candidate Git revision")
	if err := flags.Parse(args); err != nil {
		return cliFailure(output, err)
	}
	if flags.NArg() != 0 {
		return cliFailure(output, fmt.Errorf("unexpected verify positional arguments"))
	}
	if !*isolated || *root == "" || *appExecutable == "" || *outputDir == "" || *candidateRevision == "" {
		return cliFailure(output, fmt.Errorf("verify requires --isolated, --root, --app-executable, --output-dir and --candidate-revision"))
	}
	controlExecutable, err := os.Executable()
	if err != nil {
		return cliFailure(output, fmt.Errorf("resolve astrorderctl executable: %w", err))
	}
	controlExecutable, err = filepath.EvalSymlinks(controlExecutable)
	if err != nil {
		return cliFailure(output, fmt.Errorf("resolve astrorderctl executable: %w", err))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	result, err := acceptance.Run(ctx, acceptance.Options{
		Root: *root, AppExecutable: *appExecutable, OutputDir: *outputDir,
		CandidateRevision: *candidateRevision, ControlExecutable: controlExecutable,
	})
	if err != nil {
		_ = json.NewEncoder(output).Encode(map[string]any{
			"ok": false, "complete_migration": false, "scope": "go-app-foundation-isolated", "error": err.Error(), "partial": result,
		})
		return 1
	}
	return cliSuccess(output, result)
}

func verifyMigrationRuntime(absolute string, manifest parity.Manifest, entries []parity.Entry) (parity.Result, error) {
	// Providers are compiled from executable definitions. Domains still
	// being migrated stay uncovered; documentary DONE never creates handlers.
	return parity.VerifyRuntime(absolute, manifest, entries, productregistry.Snapshot()), nil
}
