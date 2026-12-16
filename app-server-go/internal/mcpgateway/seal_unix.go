//go:build !windows

package mcpgateway

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
)

const vaultKeyBytes = 32

func (v *vaultStore) aead(create bool) (cipher.AEAD, error) {
	path := filepath.Join(v.dir, ".key")
	key, err := readPrivateFile(path, vaultKeyBytes)
	if errors.Is(err, os.ErrNotExist) && create {
		key = make([]byte, vaultKeyBytes)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		err = writePrivateFile(v.dir, key, func(temp string) error { return os.Link(temp, path) })
		if errors.Is(err, os.ErrExist) {
			key, err = readPrivateFile(path, vaultKeyBytes)
		}
	}
	if err != nil {
		return nil, err
	}
	if len(key) != vaultKeyBytes {
		return nil, errors.New("invalid mcp gateway vault key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (v *vaultStore) seal(data []byte, create bool) ([]byte, error) {
	box, err := v.aead(create)
	if err != nil {
		return nil, err
	}
	return box.Seal(nil, nil, data, nil), nil
}

func (v *vaultStore) unseal(data []byte) ([]byte, error) {
	box, err := v.aead(false)
	if err != nil {
		return nil, err
	}
	return box.Open(nil, nil, data, nil)
}
