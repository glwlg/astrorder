//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

func checkSingleInstanceOrSignalExisting() (release func(), alreadyRunning bool) {
	return func() {}, false
}

func runTrayLoop(_ *CompanionAgent, _ string, onReady func(quitFn func(), refreshFn func())) error {
	quitCh := make(chan struct{}, 1)
	if onReady != nil {
		onReady(func() {
			select {
			case quitCh <- struct{}{}:
			default:
			}
		}, func() {})
	}
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	select {
	case <-sigCh:
	case <-quitCh:
	}
	return nil
}
