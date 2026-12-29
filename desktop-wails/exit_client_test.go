package main

import (
	"context"
	"testing"

	"astrorder.dev/desktop/internal/lifecycle"
)

func TestExitClientClassicWailsBinaryNeverStopsSharedBigKernel(t *testing.T) {
	stopCalled := false
	quitCalled := false
	svc := &ShellService{
		exePathFn: func() (string, error) {
			return `P:\DevApp\Astrorder\Astrorder-Wails.exe`, nil
		},
		nativePeerRunningFn: func() bool {
			return false
		},
		stopAppKernelFn: func(context.Context) (map[string]any, error) {
			stopCalled = true
			return map[string]any{"ok": true}, nil
		},
		quit: func() {
			quitCalled = true
		},
	}

	svc.exitClient()

	if stopCalled {
		t.Fatal("Astrorder-Wails.exe must NEVER stop shared astrorder-app.exe on tray exit")
	}
	if !quitCalled {
		t.Fatal("expected Wails process quit() to be invoked")
	}
}

func TestExitClientPreservesBigKernelWhenNativeAstrorderIsRunning(t *testing.T) {
	stopCalled := false
	quitCalled := false
	svc := &ShellService{
		exePathFn: func() (string, error) {
			return `P:\DevApp\Astrorder\Astrorder.exe`, nil
		},
		nativePeerRunningFn: func() bool {
			return true
		},
		stopAppKernelFn: func(context.Context) (map[string]any, error) {
			stopCalled = true
			return map[string]any{"ok": true}, nil
		},
		quit: func() {
			quitCalled = true
		},
	}

	svc.exitClient()

	if stopCalled {
		t.Fatal("must NOT stop shared astrorder-app.exe while native Astrorder.exe is running")
	}
	if !quitCalled {
		t.Fatal("expected Wails process quit() to be invoked")
	}
}

func TestExitClientStandalonePrimaryStopsBigKernel(t *testing.T) {
	stopCalled := false
	quitCalled := false
	svc := &ShellService{
		exePathFn: func() (string, error) {
			return `P:\DevApp\Astrorder\Astrorder.exe`, nil
		},
		nativePeerRunningFn: func() bool {
			return false
		},
		stopAppKernelFn: func(context.Context) (map[string]any, error) {
			stopCalled = true
			return map[string]any{"ok": true}, nil
		},
		quit: func() {
			quitCalled = true
		},
	}

	svc.exitClient()

	if !stopCalled {
		t.Fatal("expected standalone primary Wails to stop astrorder-app cleanly on exit")
	}
	if !quitCalled {
		t.Fatal("expected Wails process quit() to be invoked")
	}
}

func TestClassicWailsTrayExitLabelContract(t *testing.T) {
	svcClassic := &ShellService{
		exePathFn: func() (string, error) {
			return `P:\DevApp\Astrorder\Astrorder-Wails.exe`, nil
		},
	}
	if got := lifecycle.TrayExitMenuLabel(svcClassic.currentExecutablePath()); got != lifecycle.ClassicSecondaryTrayExitLabel {
		t.Fatalf("classic tray exit label = %q, want %q", got, lifecycle.ClassicSecondaryTrayExitLabel)
	}
	if dec := svcClassic.exitDecision(); dec.StopAppKernel {
		t.Fatalf("classic exitDecision = %+v, want StopAppKernel=false", dec)
	}
}
