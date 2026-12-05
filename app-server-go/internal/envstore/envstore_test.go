package envstore

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/credentials"
)

func TestOpenEnvironmentRejectsNonAbsoluteStateDir(t *testing.T) {
	for _, input := range []string{"", "relative/state", "."} {
		if _, err := OpenEnvironment(input); err == nil || !strings.Contains(err.Error(), "absolute path") {
			t.Fatalf("OpenEnvironment(%q) = %v, want absolute path error", input, err)
		}
	}
}

func TestOpenEnvironmentRejectsMissingConfig(t *testing.T) {
	_, err := OpenEnvironment(t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "public production settings do not exist") {
		t.Fatalf("OpenEnvironment(empty) = %v, want missing settings error", err)
	}
}

func TestReadPublicEnvelopeValidation(t *testing.T) {
	dir := t.TempDir()

	envelope, env, exists, err := ReadPublicEnvelope(filepath.Join(dir, "missing.json"))
	if err != nil || exists || envelope == nil || env == nil {
		t.Fatalf("missing file returned envelope=%v env=%v exists=%v err=%v", envelope, env, exists, err)
	}

	validPath := filepath.Join(dir, "valid.json")
	validBody := `{
		"environment": {
			"ASTRORDER_HOST": "127.0.0.1",
			"ASTRORDER_PORT": 30001,
			"ASTRORDER_FLAG": true
		},
		"custom_meta": {"keep": 1}
	}`
	if err := os.WriteFile(validPath, []byte(validBody), 0o600); err != nil {
		t.Fatal(err)
	}
	envelope, env, exists, err = ReadPublicEnvelope(validPath)
	if err != nil || !exists {
		t.Fatalf("valid envelope failed: exists=%v err=%v", exists, err)
	}
	if env["ASTRORDER_HOST"] != "127.0.0.1" || env["ASTRORDER_PORT"] != "30001" || env["ASTRORDER_FLAG"] != "true" {
		t.Fatalf("unexpected decoded environment: %#v", env)
	}
	if envelope["custom_meta"] == nil {
		t.Fatalf("expected unknown top-level fields to be preserved: %#v", envelope)
	}

	badCases := []struct {
		name    string
		content string
		wantErr string
	}{
		{name: "invalid json", content: "{broken", wantErr: "decode public production settings"},
		{name: "trailing json value", content: `{"environment":{}} {}`, wantErr: "trailing JSON value"},
		{name: "trailing garbage", content: `{"environment":{}} trailing`, wantErr: "trailing content"},
		{name: "missing environment", content: `{"other":{}}`, wantErr: "environment object is required"},
		{name: "unsupported value type", content: `{"environment":{"ASTRORDER_LIST":[1,2]}}`, wantErr: "value must be a string, number, or boolean"},
		{name: "secret suffix", content: `{"environment":{"ASTRORDER_BROWSER_SECRET":"x"}}`, wantErr: "invalid public production setting"},
		{name: "lowercase key", content: `{"environment":{"ASTRORDER_host":"127.0.0.1"}}`, wantErr: "invalid public production setting"},
		{name: "wrong prefix", content: `{"environment":{"OTHER_HOST":"127.0.0.1"}}`, wantErr: "invalid public production setting"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".json")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, _, _, err := ReadPublicEnvelope(path)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("ReadPublicEnvelope(%s) err = %v, want substring %q", tc.name, err, tc.wantErr)
			}
		})
	}
}

func TestOpenEnvironmentCombinesPublicAndCredentials(t *testing.T) {
	stateDir := t.TempDir()
	publicJSON := `{"environment":{"ASTRORDER_HOST":"127.0.0.1","ASTRORDER_PORT":30001,"ASTRORDER_ENABLED":true}}`
	if err := os.WriteFile(filepath.Join(stateDir, ConfigName), []byte(publicJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{
		"ASTRORDER_BROWSER_SECRET":                 "browser-sec",
		"ASTRORDER_CONNECTOR_SECRET":               "connector-sec",
		"ASTRORDER_SESSION_DAEMON_SECRET":          "daemon-sec",
		"ASTRORDER_SESSION_DAEMON_GRPC_CREDENTIAL": "grpc-cred",
		"ASTRORDER_EXTRA_SECRET":                   "extra-sec",
	}
	plain, err := json.Marshal(secrets)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, CredentialsName), []byte("sealed-blob"), 0o600); err != nil {
		t.Fatal(err)
	}

	combined, err := openEnvironment(stateDir, func(blob []byte) ([]byte, error) {
		if string(blob) != "sealed-blob" {
			t.Fatalf("unexpected encrypted payload: %q", string(blob))
		}
		return plain, nil
	})
	if err != nil {
		t.Fatalf("openEnvironment failed: %v", err)
	}
	if combined["ASTRORDER_HOST"] != "127.0.0.1" || combined["ASTRORDER_PORT"] != "30001" || combined["ASTRORDER_ENABLED"] != "true" {
		t.Fatalf("missing public entries in combined map: %#v", combined)
	}
	for k, want := range secrets {
		if combined[k] != want {
			t.Fatalf("combined[%s] = %q, want %q", k, combined[k], want)
		}
	}
	if _, exists := os.LookupEnv("ASTRORDER_BROWSER_SECRET"); exists {
		t.Fatal("openEnvironment mutated process environment")
	}
}

func TestOpenEnvironmentCredentialValidationErrors(t *testing.T) {
	writeState := func(t *testing.T, writeCreds bool) string {
		t.Helper()
		dir := t.TempDir()
		publicJSON := `{"environment":{"ASTRORDER_HOST":"127.0.0.1"}}`
		if err := os.WriteFile(filepath.Join(dir, ConfigName), []byte(publicJSON), 0o600); err != nil {
			t.Fatal(err)
		}
		if writeCreds {
			if err := os.WriteFile(filepath.Join(dir, CredentialsName), []byte("cipher"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}

	t.Run("missing credentials file", func(t *testing.T) {
		dir := writeState(t, false)
		_, err := openEnvironment(dir, func([]byte) ([]byte, error) { return nil, nil })
		if err == nil || !strings.Contains(err.Error(), "read production credentials") {
			t.Fatalf("err = %v, want read production credentials", err)
		}
	})

	t.Run("decrypt error", func(t *testing.T) {
		dir := writeState(t, true)
		boom := errors.New("boom")
		_, err := openEnvironment(dir, func([]byte) ([]byte, error) { return nil, boom })
		if !errors.Is(err, boom) || !strings.Contains(err.Error(), "unprotect production credentials") {
			t.Fatalf("err = %v, want wrapped decrypt error", err)
		}
	})

	t.Run("invalid credential json", func(t *testing.T) {
		dir := writeState(t, true)
		_, err := openEnvironment(dir, func([]byte) ([]byte, error) { return []byte("{bad"), nil })
		if err == nil || !strings.Contains(err.Error(), "decode production credentials") {
			t.Fatalf("err = %v, want decode error", err)
		}
	})

	t.Run("null credential object", func(t *testing.T) {
		dir := writeState(t, true)
		_, err := openEnvironment(dir, func([]byte) ([]byte, error) { return []byte("null"), nil })
		if err == nil || !strings.Contains(err.Error(), "credential object is required") {
			t.Fatalf("err = %v, want credential object is required", err)
		}
	})

	t.Run("missing required key", func(t *testing.T) {
		dir := writeState(t, true)
		partial := `{"ASTRORDER_BROWSER_SECRET":"a","ASTRORDER_CONNECTOR_SECRET":"b","ASTRORDER_SESSION_DAEMON_SECRET":"c"}`
		_, err := openEnvironment(dir, func([]byte) ([]byte, error) { return []byte(partial), nil })
		if err == nil || !strings.Contains(err.Error(), "ASTRORDER_SESSION_DAEMON_GRPC_CREDENTIAL is missing") {
			t.Fatalf("err = %v, want missing required key error", err)
		}
	})

	t.Run("invalid credential entry", func(t *testing.T) {
		dir := writeState(t, true)
		payload := `{
			"ASTRORDER_BROWSER_SECRET":"a",
			"ASTRORDER_CONNECTOR_SECRET":"b",
			"ASTRORDER_SESSION_DAEMON_SECRET":"c",
			"ASTRORDER_SESSION_DAEMON_GRPC_CREDENTIAL":"d",
			"bad_key":"e"
		}`
		_, err := openEnvironment(dir, func([]byte) ([]byte, error) { return []byte(payload), nil })
		if err == nil || !strings.Contains(err.Error(), "invalid entry") {
			t.Fatalf("err = %v, want invalid entry error", err)
		}
	})

	t.Run("credential shadows public setting", func(t *testing.T) {
		dir := writeState(t, true)
		payload := `{
			"ASTRORDER_BROWSER_SECRET":"a",
			"ASTRORDER_CONNECTOR_SECRET":"b",
			"ASTRORDER_SESSION_DAEMON_SECRET":"c",
			"ASTRORDER_SESSION_DAEMON_GRPC_CREDENTIAL":"d",
			"ASTRORDER_HOST":"10.0.0.1"
		}`
		_, err := openEnvironment(dir, func([]byte) ([]byte, error) { return []byte(payload), nil })
		if err == nil || !strings.Contains(err.Error(), "also appears in public production settings") {
			t.Fatalf("err = %v, want public/credential overlap error", err)
		}
	})
}

func TestOpenEnvironmentPlatformCredentials(t *testing.T) {
	stateDir := t.TempDir()
	publicJSON := `{"environment":{"ASTRORDER_HOST":"127.0.0.1"}}`
	if err := os.WriteFile(filepath.Join(stateDir, ConfigName), []byte(publicJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if !credentials.Supported() {
		if err := os.WriteFile(filepath.Join(stateDir, CredentialsName), []byte("opaque"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := OpenEnvironment(stateDir)
		if !errors.Is(err, credentials.ErrUnsupportedPlatform) {
			t.Fatalf("OpenEnvironment on unsupported platform = %v, want ErrUnsupportedPlatform", err)
		}
		return
	}

	secrets := map[string]string{
		"ASTRORDER_BROWSER_SECRET":                 "browser-sec",
		"ASTRORDER_CONNECTOR_SECRET":               "connector-sec",
		"ASTRORDER_SESSION_DAEMON_SECRET":          "daemon-sec",
		"ASTRORDER_SESSION_DAEMON_GRPC_CREDENTIAL": "grpc-cred",
	}
	plain, err := json.Marshal(secrets)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := credentials.Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, CredentialsName), sealed, 0o600); err != nil {
		t.Fatal(err)
	}
	combined, err := OpenEnvironment(stateDir)
	if err != nil {
		t.Fatalf("OpenEnvironment failed: %v", err)
	}
	if combined["ASTRORDER_BROWSER_SECRET"] != "browser-sec" || combined["ASTRORDER_HOST"] != "127.0.0.1" {
		t.Fatalf("unexpected combined environment: %#v", combined)
	}
}
