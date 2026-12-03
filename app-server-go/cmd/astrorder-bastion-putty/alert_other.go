//go:build !windows

package main

import (
	"fmt"
	"os"
)

func showInfoBox(title, body string) {
	fmt.Fprintf(os.Stderr, "[%s]\n%s\n", title, body)
}

func showErrorBox(title, body string) {
	fmt.Fprintf(os.Stderr, "[%s] ERROR: %s\n", title, body)
}

func bringAstrorderToFront() {}
