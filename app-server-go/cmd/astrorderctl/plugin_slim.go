//go:build slimctl

package main

import (
	"errors"
	"io"
)

func runPlugin(_ []string, output io.Writer) int {
	return cliFailure(output, errors.New("plugin CLI commands require a non-slim development build of astrorderctl (build without -tags slimctl)"))
}
