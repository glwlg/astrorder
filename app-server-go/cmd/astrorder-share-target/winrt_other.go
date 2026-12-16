//go:build !windows

package main

import (
	"errors"
	"log"
)

func captureWindowsShareTarget(_ *log.Logger) (*capturedShare, bool, error) {
	return nil, false, errors.New("Windows ShareTarget activation is only supported on Windows")
}

func revealAstrorderWindow(_ string, _ *log.Logger) {}
