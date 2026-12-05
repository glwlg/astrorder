package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"astrorder.dev/app-server/internal/buildinfo"
	"astrorder.dev/app-server/internal/parity"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout)) }

func run(args []string, output io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "--version", "-version", "version":
			_, _ = fmt.Fprintln(output, buildinfo.Summary("astrorderctl"))
			return 0
		case "lifecycle-broker":
			return runLifecycleBroker(args[1:], output)
		case "kernel-operation":
			return runKernelOperation(args[1:], output)
		case "verify":
			return runIsolatedVerify(args[1:], output)
		case "provision":
			return runProvision(args[1:], output)
		case "app":
			return runApp(args[1:], output)
		case "daemon":
			return runDaemon(args[1:], output)
		case "service":
			return runService(args[1:], output)
		case "login":
			return runLogin(args[1:], output)
		case "sync":
			return runSync(args[1:], output)
		case "agent-skill":
			return runAgentSkill(args[1:], output)
		case "plugin":
			return runPlugin(args[1:], output)
		case "update":
			return runUpdate(args[1:], output)
		case "observe":
			return runHelperObserve(args[1:], output)
		case "tail":
			return runHelperTail(args[1:], output)
		case "install-hooks":
			return runHelperInstallHooks(args[1:], output)
		case "--stdio", "-stdio":
			return runHelperStdio(args, output)
		case "helper":
			return runHelperDispatch(args[1:], output)
		}
	}
	fail := func(message string) int {
		_ = json.NewEncoder(output).Encode(map[string]any{"ok": false, "error": message})
		return 1
	}
	if len(args) < 2 || args[0] != "migration" || (args[1] != "inventory" && args[1] != "verify") {
		return fail("usage: astrorderctl migration inventory|verify --root PATH [--baseline PATH] [--matrix PATH] [--structural]")
	}
	flags := flag.NewFlagSet("migration "+args[1], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", ".", "repository or installed migration asset root")
	baselinePath := flags.String("baseline", "docs/reports/full-go-baseline.json", "frozen baseline path")
	matrixPath := flags.String("matrix", "docs/reports/full-go-migration-matrix.json", "migration manifest path")
	structural := flags.Bool("structural", false, "validate mapping structure without final completion requirements")
	if err := flags.Parse(args[2:]); err != nil {
		return fail(err.Error())
	}
	if flags.NArg() != 0 {
		return fail("unexpected positional arguments")
	}
	absolute, err := filepath.Abs(*root)
	if err != nil {
		return fail(err.Error())
	}
	resolve := func(path string) string {
		if filepath.IsAbs(path) {
			return path
		}
		return filepath.Join(absolute, filepath.FromSlash(path))
	}
	baseline, err := parity.LoadBaseline(resolve(*baselinePath))
	if err != nil {
		return fail(fmt.Sprintf("load frozen inventory: %v", err))
	}
	entries := baseline.Entries
	if args[1] == "inventory" {
		if err := json.NewEncoder(output).Encode(map[string]any{"ok": true, "source": "frozen_baseline", "baseline_revision": baseline.Revision, "baseline_hash": baseline.Hash, "inventory": baseline.Document, "entries": entries}); err != nil {
			return 1
		}
		return 0
	}
	manifest, err := parity.Load(resolve(*matrixPath))
	if err != nil {
		return fail(fmt.Sprintf("load migration matrix: %v", err))
	}
	if manifest.FrozenHash != baseline.Hash || manifest.BaselineRevision != baseline.Revision {
		return fail("migration matrix does not match frozen inventory revision/hash")
	}
	manifest.BaselineHash = parity.EntryHash(entries)
	var result parity.Result
	if *structural {
		result = parity.Verify(absolute, manifest, entries, false)
	} else {
		result, err = verifyMigrationRuntime(absolute, manifest, entries)
		if err != nil {
			return fail(err.Error())
		}
	}
	if err := json.NewEncoder(output).Encode(result); err != nil {
		return 1
	}
	if !result.OK {
		return 1
	}
	return 0
}
