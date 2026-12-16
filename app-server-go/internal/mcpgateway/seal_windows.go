//go:build windows

package mcpgateway

import "astrorder.dev/app-server/internal/credentials"

func (v *vaultStore) seal(data []byte, _ bool) ([]byte, error) {
	return credentials.Encrypt(data)
}

func (v *vaultStore) unseal(data []byte) ([]byte, error) {
	return credentials.Decrypt(data)
}
