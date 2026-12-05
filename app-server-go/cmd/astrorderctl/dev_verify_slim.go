//go:build slimctl

package main

import (
	"errors"
	"io"

	"astrorder.dev/app-server/internal/parity"
)

func runIsolatedVerify(_ []string, output io.Writer) int {
	return cliFailure(output, errors.New("verify --isolated requires a non-slim development build of astrorderctl (build without -tags slimctl)"))
}

func verifyMigrationRuntime(string, parity.Manifest, []parity.Entry) (parity.Result, error) {
	return parity.Result{}, errors.New("runtime migration verify requires a non-slim development build of astrorderctl (use --structural or build without -tags slimctl)")
}
