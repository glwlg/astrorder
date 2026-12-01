//go:build darwin

package credentials

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var darwinMagic = []byte{'A', 'S', 'T', 'C', '1', 0}

const darwinKeyBytes = 32

// Supported reports that per-user credential sealing is available on macOS.
func Supported() bool { return true }

// Encrypt seals plaintext using AES-256-GCM with a per-user 0600 master key.
// Using a per-user 0600 key under ~/Library/Application Support/Astrorder avoids
// repeated macOS Keychain password prompts across ad-hoc signed updates while
// keeping credentials encrypted at rest and unreadable by other local users.
func Encrypt(plaintext []byte) ([]byte, error) {
	if len(plaintext) == 0 {
		return nil, errors.New("credential plaintext is empty")
	}
	aead, err := darwinAEAD(true)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate credential nonce: %w", err)
	}
	sealed := aead.Seal(nil, nonce, plaintext, darwinMagic)
	out := make([]byte, 0, len(darwinMagic)+len(nonce)+len(sealed))
	out = append(out, darwinMagic...)
	out = append(out, nonce...)
	out = append(out, sealed...)
	return out, nil
}

// Decrypt unseals ciphertext produced by Encrypt on macOS.
func Decrypt(ciphertext []byte) ([]byte, error) {
	if len(ciphertext) <= len(darwinMagic) || !bytes.Equal(ciphertext[:len(darwinMagic)], darwinMagic) {
		return nil, errors.New("invalid macOS credential envelope")
	}
	aead, err := darwinAEAD(false)
	if err != nil {
		return nil, err
	}
	body := ciphertext[len(darwinMagic):]
	nonceSize := aead.NonceSize()
	if len(body) <= nonceSize {
		return nil, errors.New("truncated macOS credential envelope")
	}
	plain, err := aead.Open(nil, body[:nonceSize], body[nonceSize:], darwinMagic)
	if err != nil {
		return nil, fmt.Errorf("decrypt macOS credentials: %w", err)
	}
	return plain, nil
}

func darwinKeyPath() (string, error) {
	if override := strings.TrimSpace(os.Getenv("ASTRORDER_CREDENTIALS_KEY_PATH")); override != "" {
		return filepath.Clean(override), nil
	}
	configDir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(configDir) == "" {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil || strings.TrimSpace(home) == "" {
			return "", errors.New("cannot resolve macOS Application Support directory for credentials key")
		}
		configDir = filepath.Join(home, "Library", "Application Support")
	}
	return filepath.Join(configDir, "Astrorder", ".credentials.key"), nil
}

func darwinAEAD(create bool) (cipher.AEAD, error) {
	keyPath, err := darwinKeyPath()
	if err != nil {
		return nil, err
	}
	key, err := readDarwinKey(keyPath)
	if errors.Is(err, os.ErrNotExist) && create {
		key, err = createDarwinKey(keyPath)
	}
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func readDarwinKey(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("credentials key must be a regular file")
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(key) != darwinKeyBytes {
		return nil, errors.New("invalid credentials key length")
	}
	return key, nil
}

func createDarwinKey(path string) ([]byte, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create credentials key directory: %w", err)
	}
	_ = os.Chmod(dir, 0o700)
	key := make([]byte, darwinKeyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate credentials key: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".credentials.key.*")
	if err != nil {
		return nil, fmt.Errorf("create temp credentials key: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return nil, err
	}
	if _, err := tmp.Write(key); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Link(tmpName, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return readDarwinKey(path)
		}
		return nil, err
	}
	return key, nil
}
