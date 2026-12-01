package credentials

import (
	"bytes"
	"errors"
	"runtime"
	"testing"
)

func TestCurrentUserDPAPIRoundTrip(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("credential sealing is available on Windows and macOS")
	}
	if runtime.GOOS == "darwin" {
		t.Setenv("ASTRORDER_CREDENTIALS_KEY_PATH", t.TempDir()+"/.credentials.key")
	}
	plain := []byte("isolated-dpapi-round-trip")
	encrypted, err := Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(encrypted, plain) {
		t.Fatal("credential encrypt returned plaintext")
	}
	decrypted, err := Decrypt(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decrypted, plain) {
		t.Fatal("credential round-trip changed the value")
	}
}

func TestDPAPIRejectsInvalidCiphertext(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("credential sealing is available on Windows and macOS")
	}
	if runtime.GOOS == "darwin" {
		t.Setenv("ASTRORDER_CREDENTIALS_KEY_PATH", t.TempDir()+"/.credentials.key")
	}
	if _, err := Decrypt([]byte("not-dpapi")); err == nil {
		t.Fatal("invalid ciphertext was accepted")
	}
}

func TestSupportedMatchesPlatform(t *testing.T) {
	if Supported() != (runtime.GOOS == "windows" || runtime.GOOS == "darwin") {
		t.Fatalf("Supported() = %v on %s", Supported(), runtime.GOOS)
	}
}

func TestUnsupportedPlatformErrorIsStable(t *testing.T) {
	if ErrUnsupportedPlatform == nil || !errors.Is(ErrUnsupportedPlatform, ErrUnsupportedPlatform) {
		t.Fatal("unsupported-platform policy is not explicit")
	}
}
