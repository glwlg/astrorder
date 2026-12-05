// Package envstore reads provisioned Astrorder public environment settings and
// encrypted per-user credentials without pulling in gRPC or daemon lifecycle
// dependencies.
package envstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"astrorder.dev/app-server/internal/credentials"
)

const (
	// ConfigName is the filename of the public production settings envelope.
	ConfigName = "production.json"
	// CredentialsName is the filename of the per-user encrypted credential store.
	CredentialsName = "production.credentials.dpapi"
)

var requiredCredentialKeys = []string{
	"ASTRORDER_BROWSER_SECRET",
	"ASTRORDER_CONNECTOR_SECRET",
	"ASTRORDER_SESSION_DAEMON_SECRET",
	"ASTRORDER_SESSION_DAEMON_GRPC_CREDENTIAL",
}

// RequiredCredentialKeys returns a copy of the credential keys that must be
// present in a provisioned production credential store.
func RequiredCredentialKeys() []string {
	out := make([]string, len(requiredCredentialKeys))
	copy(out, requiredCredentialKeys)
	return out
}

// OpenEnvironment reads and combines public settings with current-user DPAPI
// credentials. It does not mutate the process environment.
func OpenEnvironment(stateDir string) (map[string]string, error) {
	return openEnvironment(stateDir, credentials.Decrypt)
}

func openEnvironment(stateDir string, decrypt func([]byte) ([]byte, error)) (map[string]string, error) {
	if err := requireAbsolute("state directory", stateDir); err != nil {
		return nil, err
	}
	_, environment, exists, err := ReadPublicEnvelope(filepath.Join(filepath.Clean(stateDir), ConfigName))
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, errors.New("public production settings do not exist")
	}
	encrypted, err := os.ReadFile(filepath.Join(filepath.Clean(stateDir), CredentialsName))
	if err != nil {
		return nil, fmt.Errorf("read production credentials: %w", err)
	}
	plain, err := decrypt(encrypted)
	if err != nil {
		return nil, fmt.Errorf("unprotect production credentials: %w", err)
	}
	var secretValues map[string]string
	if err := json.Unmarshal(plain, &secretValues); err != nil {
		return nil, fmt.Errorf("decode production credentials: %w", err)
	}
	if secretValues == nil {
		return nil, errors.New("decode production credentials: credential object is required")
	}
	for _, key := range requiredCredentialKeys {
		if secretValues[key] == "" {
			return nil, fmt.Errorf("production credential %s is missing", key)
		}
	}
	combined := make(map[string]string, len(environment)+len(secretValues))
	for key, value := range environment {
		combined[key] = value
	}
	for key, value := range secretValues {
		if key != strings.ToUpper(key) || !strings.HasPrefix(key, "ASTRORDER_") || value == "" {
			return nil, errors.New("production credential store contains an invalid entry")
		}
		if _, public := combined[key]; public {
			return nil, fmt.Errorf("credential %s also appears in public production settings", key)
		}
		combined[key] = value
	}
	return combined, nil
}

// ReadPublicEnvelope decodes and validates the public settings envelope JSON
// file. When the file does not exist, exists is false and err is nil.
func ReadPublicEnvelope(path string) (map[string]any, map[string]string, bool, error) {
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, map[string]string{}, false, nil
	}
	if err != nil {
		return nil, nil, false, fmt.Errorf("read public production settings: %w", err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.UseNumber()
	var envelope map[string]any
	if err := decoder.Decode(&envelope); err != nil {
		return nil, nil, true, fmt.Errorf("decode public production settings: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, nil, true, errors.New("decode public production settings: trailing JSON value")
		}
		return nil, nil, true, fmt.Errorf("decode public production settings: trailing content: %w", err)
	}
	rawEnvironment, ok := envelope["environment"].(map[string]any)
	if !ok {
		return nil, nil, true, errors.New("decode public production settings: environment object is required")
	}
	environment := make(map[string]string, len(rawEnvironment))
	for key, raw := range rawEnvironment {
		value, err := publicValue(raw)
		if err != nil {
			return nil, nil, true, fmt.Errorf("decode public production setting %s: %w", key, err)
		}
		if err := ValidatePublicSetting(key, value); err != nil {
			return nil, nil, true, err
		}
		environment[key] = value
	}
	return envelope, environment, true, nil
}

func publicValue(value any) (string, error) {
	switch typed := value.(type) {
	case string:
		return typed, nil
	case bool:
		return strconv.FormatBool(typed), nil
	case json.Number:
		return typed.String(), nil
	default:
		return "", errors.New("value must be a string, number, or boolean")
	}
}

// ValidatePublicSetting rejects keys that do not use uppercase ASTRORDER_
// prefixes or that end in SECRET.
func ValidatePublicSetting(key, _ string) error {
	if key != strings.ToUpper(key) || !strings.HasPrefix(key, "ASTRORDER_") || strings.HasSuffix(key, "SECRET") {
		return fmt.Errorf("invalid public production setting %q", key)
	}
	return nil
}

func requireAbsolute(label, path string) error {
	if path == "" || !filepath.IsAbs(path) {
		return fmt.Errorf("%s must be an absolute path", label)
	}
	return nil
}
