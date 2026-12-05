package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"astrorder.dev/app-server/internal/observe"
	"astrorder.dev/app-server/internal/targetfs"
)

// runHelperDispatch implements `astrorderctl helper ...`, mirroring the exact
// CLI dispatch of standalone `astrorder-helper`.
func runHelperDispatch(args []string, output io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "observe":
			return runHelperObserve(args[1:], output)
		case "tail":
			return runHelperTail(args[1:], output)
		case "install-hooks":
			return runHelperInstallHooks(args[1:], output)
		}
	}
	return runHelperStdio(args, output)
}

// runHelperStdio serves one versioned targetfs request over stdin/stdout,
// matching `astrorder-helper --stdio --protocol N`.
func runHelperStdio(args []string, output io.Writer) int {
	return runHelperStdioIO(context.Background(), args, os.Stdin, output, os.Stderr)
}

func runHelperStdioIO(ctx context.Context, args []string, input io.Reader, output, errOut io.Writer) int {
	set := flag.NewFlagSet("astrorder-helper", flag.ContinueOnError)
	set.SetOutput(errOut)
	stdio := set.Bool("stdio", false, "serve one request over stdin/stdout")
	protocol := set.Int("protocol", 0, "required helper protocol version")
	if err := set.Parse(args); err != nil {
		return 2
	}
	if !*stdio {
		fmt.Fprintln(errOut, "astrorder-helper: --stdio is required")
		return 2
	}
	if *protocol != targetfs.ProtocolVersion {
		fmt.Fprintf(errOut, "astrorder-helper: protocol %d is unsupported; require %d\n", *protocol, targetfs.ProtocolVersion)
		return 2
	}
	if err := targetfs.ServeHelper(ctx, input, output); err != nil {
		fmt.Fprintf(errOut, "astrorder-helper: %v\n", err)
		return 1
	}
	return 0
}

// runHelperObserve is a Codex hook. It prints nothing and always exits 0: a
// failed bridge makes no decision, so Codex falls back to its native approval flow.
func runHelperObserve(args []string, _ io.Writer) int {
	return runHelperObserveIO(args, os.Stdin, os.Stderr)
}

func runHelperObserveIO(args []string, input io.Reader, errOut io.Writer) int {
	set := flag.NewFlagSet("observe", flag.ContinueOnError)
	spool := set.String("spool", "", "spool directory")
	set.SetOutput(errOut)
	if err := set.Parse(args); err != nil || *spool == "" {
		return 0
	}
	_ = observe.Run(*spool, input, time.Now())
	return 0
}

// runHelperInstallHooks points the Astrorder Codex hooks at this helper and
// optionally has Codex trust them. It always prints one JSON result so a remote
// caller can read the outcome over SSH; only a usage error exits non-zero.
func runHelperInstallHooks(args []string, output io.Writer) int {
	return runHelperInstallHooksIO(context.Background(), args, output, os.Stderr)
}

func runHelperInstallHooksIO(ctx context.Context, args []string, output, errOut io.Writer) int {
	set := flag.NewFlagSet("install-hooks", flag.ContinueOnError)
	home := set.String("codex-home", "", "Codex home (default $CODEX_HOME or ~/.codex)")
	spool := set.String("spool", "", "event spool directory")
	codex := set.String("codex", "", "Codex executable used to record trust")
	noTrust := set.Bool("no-trust", false, "rewrite hooks but do not record trust")
	set.SetOutput(errOut)
	if err := set.Parse(args); err != nil {
		return 2
	}
	result := observe.InstallHooks(ctx, observe.InstallOptions{
		CodexHome: *home, Spool: *spool, Codex: *codex, Trust: !*noTrust,
	})
	_ = json.NewEncoder(output).Encode(result)
	return 0
}

// runHelperTail streams new spool events to stdout, one JSON object per line.
// It never replays history: it starts at the end of the spool.
func runHelperTail(args []string, output io.Writer) int {
	return runHelperTailIO(context.Background(), args, output, os.Stderr)
}

func runHelperTailIO(ctx context.Context, args []string, output, errOut io.Writer) int {
	set := flag.NewFlagSet("tail", flag.ContinueOnError)
	spool := set.String("spool", "", "spool directory")
	interval := set.Duration("interval", 500*time.Millisecond, "poll interval")
	set.SetOutput(errOut)
	if err := set.Parse(args); err != nil || *spool == "" {
		return 2
	}
	if err := observe.Tail(ctx, *spool, *interval, output); err != nil {
		fmt.Fprintf(errOut, "astrorder-helper: %v\n", err)
		return 1
	}
	return 0
}
