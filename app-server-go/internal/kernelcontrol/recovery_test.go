package kernelcontrol

import (
	"context"
	"errors"
	"testing"
)

func TestAppRestartRecoversConfirmedStoppedService(t *testing.T) {
	s := &Service{StateDir: t.TempDir(), Launch: func(string) error { return nil }}
	op, _ := s.Start("app", "restart", true)
	stopped := false
	transientInspection := true
	started := false
	s.Run = func(_ context.Context, target, action string) (map[string]any, error) {
		if action == "restart" {
			stopped = true
			return nil, errors.New("verify App process exit: Access is denied")
		}
		if action == "start" {
			started = true
			stopped = false
			return map[string]any{}, nil
		}
		pid := 1
		if started {
			pid = 2
		}
		if stopped {
			if transientInspection {
				transientInspection = false
				return nil, errors.New("inspect saved App process: Access is denied")
			}
			return map[string]any{"state": "stopped", "identity_verified": false, "port_owned": false}, nil
		}
		return map[string]any{"state": "running", "healthy": true, "identity_verified": true, "port_owned": true, "process": map[string]any{"pid": pid}}, nil
	}
	if err := s.Execute(context.Background(), op.ID); err != nil {
		t.Fatal(err)
	}
	if !started {
		t.Fatal("App left stopped")
	}
}
func TestAppRestartNeverStartsOverConflictingProcess(t *testing.T) {
	s := &Service{StateDir: t.TempDir(), Launch: func(string) error { return nil }}
	op, _ := s.Start("app", "restart", true)
	calls := 0
	s.Run = func(_ context.Context, _, action string) (map[string]any, error) {
		if action == "restart" {
			return nil, errors.New("stop failed")
		}
		if action == "start" {
			t.Error("started over conflict")
		}
		calls++
		state := "running"
		if calls > 1 {
			state = "conflict"
		}
		return map[string]any{"state": state, "identity_verified": true, "port_owned": true}, nil
	}
	if err := s.Execute(context.Background(), op.ID); err == nil {
		t.Fatal("conflict reported success")
	}
}

func TestDaemonUpdateProceedsFromCleanStoppedState(t *testing.T) {
	s := &Service{StateDir: t.TempDir(), Launch: func(string) error { return nil }}
	op, err := s.Start("daemon", "update", true)
	if err != nil {
		t.Fatal(err)
	}
	updated := false
	s.Run = func(_ context.Context, target, action string) (map[string]any, error) {
		switch action {
		case "status":
			if !updated {
				return map[string]any{"state": "stopped", "identity_verified": false, "port_owned": false}, nil
			}
			return map[string]any{"state": "running", "identity_verified": true, "port_owned": true, "process": map[string]any{"pid": 4242}}, nil
		case "update-check":
			return map[string]any{"update_available": !updated}, nil
		case "update":
			updated = true
			return map[string]any{"updated": true}, nil
		default:
			t.Fatalf("unexpected action %s/%s", target, action)
			return nil, nil
		}
	}
	if err := s.Execute(context.Background(), op.ID); err != nil {
		t.Fatalf("expected daemon update from clean stopped state to succeed, got: %v", err)
	}
	if !updated {
		t.Fatal("daemon update action was not executed")
	}
}

func TestDaemonRestartProceedsFromCleanStoppedState(t *testing.T) {
	s := &Service{StateDir: t.TempDir(), Launch: func(string) error { return nil }}
	op, err := s.Start("daemon", "restart", true)
	if err != nil {
		t.Fatal(err)
	}
	started := false
	s.Run = func(_ context.Context, target, action string) (map[string]any, error) {
		switch action {
		case "status":
			if !started {
				return map[string]any{"state": "stopped", "identity_verified": false, "port_owned": false}, nil
			}
			return map[string]any{"state": "running", "identity_verified": true, "port_owned": true, "process": map[string]any{"pid": 5151}}, nil
		case "restart":
			started = true
			return map[string]any{}, nil
		default:
			t.Fatalf("unexpected action %s/%s", target, action)
			return nil, nil
		}
	}
	if err := s.Execute(context.Background(), op.ID); err != nil {
		t.Fatalf("expected daemon restart from clean stopped state to succeed, got: %v", err)
	}
}

func TestDaemonUpdateRejectsConflictAndUnverifiedRunning(t *testing.T) {
	cases := []struct {
		name   string
		before map[string]any
	}{
		{
			name:   "conflict",
			before: map[string]any{"state": "conflict", "identity_verified": false, "port_owned": false},
		},
		{
			name:   "unverified_port_owner",
			before: map[string]any{"state": "stopped", "identity_verified": false, "port_owned": true},
		},
		{
			name:   "unverified_running",
			before: map[string]any{"state": "running", "identity_verified": false, "port_owned": true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Service{StateDir: t.TempDir(), Launch: func(string) error { return nil }}
			op, err := s.Start("daemon", "update", true)
			if err != nil {
				t.Fatal(err)
			}
			s.Run = func(_ context.Context, _, action string) (map[string]any, error) {
				if action == "status" {
					return tc.before, nil
				}
				t.Fatalf("must not invoke %s when before state is %v", action, tc.before)
				return nil, nil
			}
			if err := s.Execute(context.Background(), op.ID); err == nil {
				t.Fatalf("expected rejection for %s", tc.name)
			}
		})
	}
}
