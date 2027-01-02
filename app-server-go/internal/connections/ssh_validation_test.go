package connections_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/connections"
	"astrorder.dev/app-server/internal/store"
)

// The subprocess is an OpenSSH argv/error fixture, not a remote connection.
func TestMain(m *testing.M) {
	if file := os.Getenv("ASTRORDER_SSH_OS_ARGV"); file != "" && len(os.Args) > 1 && os.Args[1] == "-o" && os.Args[len(os.Args)-1] == "uname -s" {
		raw, _ := json.Marshal(os.Args[1:])
		if err := os.WriteFile(file, raw, 0600); err != nil {
			os.Exit(2)
		}
		os.Stdout.WriteString("Linux" + string([]byte{10}))
		os.Exit(0)
	}
	if file := os.Getenv("ASTRORDER_SSH_VERSION_ARGV"); file != "" && len(os.Args) > 1 && os.Args[1] == "-o" && os.Args[len(os.Args)-1] == "--version" {
		raw, _ := json.Marshal(os.Args[1:])
		if err := os.WriteFile(file, raw, 0600); err != nil {
			os.Exit(2)
		}
		if os.Getenv("ASTRORDER_SSH_VERSION_FAIL") == "1" {
			os.Exit(1)
		}
		// The real SSH script starts with k=<binary>; return a matching CLI banner.
		name, _, _ := strings.Cut(strings.TrimPrefix(os.Args[len(os.Args)-2], "k="), ";")
		os.Stdout.WriteString(name + " 1.2.3\n")
		os.Exit(0)
	}
	if file := os.Getenv("ASTRORDER_SSH_VALIDATION_ARGV"); file != "" && len(os.Args) > 1 && os.Args[1] == "-G" {
		raw, _ := json.Marshal(os.Args[1:])
		if err := os.WriteFile(file, raw, 0600); err != nil {
			os.Exit(2)
		}
		if os.Getenv("ASTRORDER_SSH_VALIDATION_FAIL") == "1" {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestSSHValidationExecutesOpenSSHConfigAndPersistsOutcome(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "valid config", true: "invalid config"}[fail], func(t *testing.T) {
			root := t.TempDir()
			st, err := store.Open(filepath.Join(root, "validation.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			_, err = st.SaveSSHConnection(context.Background(), map[string]any{"id": "saved", "host": "ignored.invalid", "ssh_config_alias": "private-host", "user": "developer", "port": 2222, "identity_file": "/private/test.key", "state": "configured"})
			if err != nil {
				t.Fatal(err)
			}
			argvFile := filepath.Join(root, "argv.json")
			t.Setenv("ASTRORDER_SSH_VALIDATION_ARGV", argvFile)
			if fail {
				t.Setenv("ASTRORDER_SSH_VALIDATION_FAIL", "1")
			}
			h, err := connections.NewHandler(connections.Options{Store: st, SSHBinary: os.Args[0]})
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/connections/ssh/test", nil))
			wantStatus, wantState := http.StatusOK, "validated"
			if fail {
				wantStatus, wantState = http.StatusUnprocessableEntity, "error"
			}
			if w.Code != wantStatus {
				t.Fatal(w.Code, w.Body.String())
			}
			raw, err := os.ReadFile(argvFile)
			if err != nil {
				t.Fatal("OpenSSH was not executed", err)
			}
			var argv []string
			if err := json.Unmarshal(raw, &argv); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(argv, []string{"-G", "-p", "2222", "-l", "developer", "-i", "/private/test.key", "private-host"}) {
				t.Fatal("SSH config validation changed target or executed a remote command", argv)
			}
			stored, err := st.GetSSHConnection(context.Background(), "saved")
			if err != nil || stored["state"] != wantState {
				t.Fatal("validation outcome not persisted", stored, err)
			}
		})
	}
}

func TestSSHValidationUnavailableDoesNotReportSuccess(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "unavailable.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	_, err = st.SaveSSHConnection(context.Background(), map[string]any{"id": "saved", "host": "host.invalid"})
	if err != nil {
		t.Fatal(err)
	}
	h, err := connections.NewHandler(connections.Options{Store: st, SSHBinary: filepath.Join(t.TempDir(), "missing-ssh")})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/connections/ssh/saved/test", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestSSHTestUsesSubmittedFormPayloadForNewAndExistingConnections(t *testing.T) {
	t.Run("new connection with empty db tests submitted payload without 404", func(t *testing.T) {
		root := t.TempDir()
		st, err := store.Open(filepath.Join(root, "empty.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })

		argvFile := filepath.Join(root, "argv.json")
		t.Setenv("ASTRORDER_SSH_VALIDATION_ARGV", argvFile)

		h, err := connections.NewHandler(connections.Options{Store: st, SSHBinary: os.Args[0]})
		if err != nil {
			t.Fatal(err)
		}
		body := `{"host":"10.20.30.40","port":2222,"user":"ops","identity_file":"/tmp/test-key"}`
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/connections/ssh/test", strings.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 for new SSH form test on empty db, got %d %s", w.Code, w.Body.String())
		}
		raw, err := os.ReadFile(argvFile)
		if err != nil {
			t.Fatalf("OpenSSH not executed: %v", err)
		}
		var argv []string
		if err := json.Unmarshal(raw, &argv); err != nil {
			t.Fatal(err)
		}
		want := []string{"-G", "-p", "2222", "-l", "ops", "-i", "/tmp/test-key", "10.20.30.40"}
		if !reflect.DeepEqual(argv, want) {
			t.Fatalf("got argv=%v, want %v", argv, want)
		}
	})

	t.Run("new connection with existing db rows does not fall back to first saved host", func(t *testing.T) {
		root := t.TempDir()
		st, err := store.Open(filepath.Join(root, "populated.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })

		_, err = st.SaveSSHConnection(context.Background(), map[string]any{
			"id": "existing-first", "host": "old-host.invalid", "user": "olduser", "port": 22, "state": "configured",
		})
		if err != nil {
			t.Fatal(err)
		}

		argvFile := filepath.Join(root, "argv.json")
		t.Setenv("ASTRORDER_SSH_VALIDATION_ARGV", argvFile)
		h, err := connections.NewHandler(connections.Options{Store: st, SSHBinary: os.Args[0]})
		if err != nil {
			t.Fatal(err)
		}
		body := `{"host":"new-server.example","port":2200,"user":"alice"}`
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/connections/ssh/test", strings.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d %s", w.Code, w.Body.String())
		}
		raw, err := os.ReadFile(argvFile)
		if err != nil {
			t.Fatal(err)
		}
		var argv []string
		_ = json.Unmarshal(raw, &argv)
		want := []string{"-G", "-p", "2200", "-l", "alice", "new-server.example"}
		if !reflect.DeepEqual(argv, want) {
			t.Fatalf("new SSH test tested wrong host: got=%v want=%v", argv, want)
		}
		stored, err := st.GetSSHConnection(context.Background(), "existing-first")
		if err != nil || stored["state"] != "configured" {
			t.Fatalf("unrelated DB row was mutated by unsaved form test: %+v err=%v", stored, err)
		}
	})

	t.Run("editing existing connection tests unsaved form overrides", func(t *testing.T) {
		root := t.TempDir()
		st, err := store.Open(filepath.Join(root, "edit.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })

		_, err = st.SaveSSHConnection(context.Background(), map[string]any{
			"id": "conn-1", "host": "old.invalid", "user": "saveduser", "port": 22, "state": "configured",
		})
		if err != nil {
			t.Fatal(err)
		}

		argvFile := filepath.Join(root, "argv.json")
		t.Setenv("ASTRORDER_SSH_VALIDATION_ARGV", argvFile)
		h, err := connections.NewHandler(connections.Options{Store: st, SSHBinary: os.Args[0]})
		if err != nil {
			t.Fatal(err)
		}
		body := `{"host":"edited.example","port":2299}`
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/connections/ssh/conn-1/test", strings.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d %s", w.Code, w.Body.String())
		}
		raw, err := os.ReadFile(argvFile)
		if err != nil {
			t.Fatal(err)
		}
		var argv []string
		_ = json.Unmarshal(raw, &argv)
		want := []string{"-G", "-p", "2299", "-l", "saveduser", "edited.example"}
		if !reflect.DeepEqual(argv, want) {
			t.Fatalf("edit SSH test ignored submitted overrides: got=%v want=%v", argv, want)
		}
	})

	t.Run("tilde identity_file expands cleanly", func(t *testing.T) {
		root := t.TempDir()
		st, err := store.Open(filepath.Join(root, "tilde.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })

		homeDir := filepath.Join(root, "fakehome")
		t.Setenv("HOME", homeDir)
		argvFile := filepath.Join(root, "argv.json")
		t.Setenv("ASTRORDER_SSH_VALIDATION_ARGV", argvFile)

		h, err := connections.NewHandler(connections.Options{Store: st, SSHBinary: os.Args[0]})
		if err != nil {
			t.Fatal(err)
		}
		body := `{"host":"tilde.example","port":22,"identity_file":"~/.ssh/id_ed25519"}`
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/connections/ssh/test", strings.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 for tilde identity_file, got %d %s", w.Code, w.Body.String())
		}
		raw, _ := os.ReadFile(argvFile)
		var argv []string
		_ = json.Unmarshal(raw, &argv)
		wantKey := filepath.Join(homeDir, ".ssh/id_ed25519")
		want := []string{"-G", "-p", "22", "-i", wantKey, "tilde.example"}
		if !reflect.DeepEqual(argv, want) {
			t.Fatalf("got argv=%v want=%v", argv, want)
		}
	})
}
