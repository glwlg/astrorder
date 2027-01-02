package agyaccounts

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCredentialVaultPersistenceAndValidation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "vault")
	vault := New(dir)
	for _, invalid := range [][]byte{
		[]byte(`{"token":{}}`),
		[]byte(`{"token":{"access_token":""},"id_token_email":"a@example.test"}`),
		[]byte(`{"token":{"access_token":1}}`),
		bytes.Repeat([]byte{'x'}, 512*1024+1),
	} {
		if _, err := vault.Save("账号", invalid); !errors.Is(err, ErrInvalidCredential) {
			t.Fatalf("expected invalid credential, got %v", err)
		}
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid import initialized the vault")
	}
	original := []byte("{\r\n\"token\":{\"access_token\":\"synthetic-credential\"},\"id_token_email\":\"a@example.test\"\r\n}\r\n")
	id, err := vault.Save("测试账号", original)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := os.ReadFile(filepath.Join(dir, id+".sealed"))
	if err != nil || bytes.Contains(blob, []byte("synthetic-credential")) || bytes.Contains(blob, []byte("测试账号")) {
		t.Fatal("credential record was not sealed")
	}
	vault = New(dir)
	stored, err := vault.Credential(id)
	if err != nil || !bytes.Equal(stored, original) {
		t.Fatal("credential was not stored byte-for-byte")
	}
	refreshed := []byte(`{"token":{"refresh_token":"new-synthetic-credential"},"id_token_email":"A@example.test"}`)
	newID, err := vault.Save("更新后的账号", refreshed)
	if err != nil || newID != id {
		t.Fatal("reimporting the same account changed the saved account ID")
	}
	items, err := vault.List()
	if err != nil || len(items) != 1 || items[0].ID != id || items[0].Name != "更新后的账号" {
		t.Fatal("vault metadata did not reflect the new credential")
	}
	stored, err = vault.Credential(id)
	if err != nil || !bytes.Equal(stored, refreshed) {
		t.Fatal("reimport did not update the original credential")
	}
	if err := vault.Delete("invalid-id"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for malformed id, got %v", err)
	}
	if err := vault.Delete(id); err != nil {
		t.Fatalf("delete saved account failed: %v", err)
	}
	if err := vault.Delete(id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound on second delete, got %v", err)
	}
	items, err = vault.List()
	if err != nil || len(items) != 0 {
		t.Fatalf("expected empty vault after delete, got items=%v err=%v", items, err)
	}
	if _, err := vault.Credential(id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for deleted credential, got %v", err)
	}
}

func TestImportLegacyAccountSnapshot(t *testing.T) {
	token := []byte("{\n \"token\": {\"refresh_token\":\"fixture\"}\n}\n")
	legacy, err := json.Marshal(record{Name: "历史账号", Token: token})
	if err != nil {
		t.Fatal(err)
	}
	imported, err := ImportCredential(legacy)
	if err != nil || !bytes.Equal(imported, token) {
		t.Fatal("legacy snapshot did not preserve the original token")
	}
}

func TestVaultSkipsCorruptedSealedRecordOnListAndSave(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "vault")
	vault := New(dir)

	cred1 := []byte(`{"token":{"access_token":"healthy-1"},"id_token_email":"one@example.test"}`)
	id1, err := vault.Save("健康账号 1", cred1)
	if err != nil {
		t.Fatalf("save healthy account: %v", err)
	}

	// Write a corrupted/truncated .sealed file with a valid 32-hex ID.
	badID := "deadbeefdeadbeefdeadbeefdeadbeef"
	badPath := filepath.Join(dir, badID+".sealed")
	if err := os.WriteFile(badPath, []byte("not-valid-ciphertext"), 0600); err != nil {
		t.Fatalf("write corrupted file: %v", err)
	}

	// List must skip the corrupted record instead of failing the whole pool.
	items, err := vault.List()
	if err != nil {
		t.Fatalf("List failed when corrupted .sealed file exists: %v", err)
	}
	if len(items) != 1 || items[0].ID != id1 {
		t.Fatalf("expected only healthy account %s, got %+v", id1, items)
	}

	// Save must still succeed and add a second healthy account without deadlock.
	cred2 := []byte(`{"token":{"access_token":"healthy-2"},"id_token_email":"two@example.test"}`)
	id2, err := vault.Save("健康账号 2", cred2)
	if err != nil {
		t.Fatalf("Save failed when corrupted .sealed file exists: %v", err)
	}
	items, err = vault.List()
	if err != nil {
		t.Fatalf("List after save failed: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 healthy accounts, got %+v", items)
	}
	if _, err := vault.Credential(id2); err != nil {
		t.Fatalf("Credential for newly saved account failed: %v", err)
	}
	// Corrupted entry can still be cleaned up directly via Delete.
	if err := vault.Delete(badID); err != nil {
		t.Fatalf("Delete corrupted account failed: %v", err)
	}
}
