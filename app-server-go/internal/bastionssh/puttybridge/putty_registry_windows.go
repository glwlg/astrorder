//go:build windows

package puttybridge

import (
	"fmt"
	"net/url"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func loadPuttyRegistrySession(name string) (*PuttySavedSession, error) {
	encoded := url.PathEscape(strings.TrimSpace(name))
	if encoded == "" {
		return nil, fmt.Errorf("empty putty session name")
	}
	subkey := `Software\SimonTatham\PuTTY\Sessions\` + encoded
	k, err := registry.OpenKey(registry.CURRENT_USER, subkey, registry.QUERY_VALUE)
	if err != nil {
		// Fallback to unescaped session name.
		k, err = registry.OpenKey(registry.CURRENT_USER, `Software\SimonTatham\PuTTY\Sessions\`+strings.TrimSpace(name), registry.QUERY_VALUE)
		if err != nil {
			return nil, err
		}
	}
	defer k.Close()

	s := &PuttySavedSession{}
	if v, _, err := k.GetStringValue("HostName"); err == nil {
		s.HostName = strings.TrimSpace(v)
	}
	if v, _, err := k.GetIntegerValue("PortNumber"); err == nil && v > 0 && v <= 65535 {
		s.PortNumber = int(v)
	}
	if v, _, err := k.GetStringValue("UserName"); err == nil {
		s.UserName = strings.TrimSpace(v)
	}
	if v, _, err := k.GetStringValue("WinTitle"); err == nil {
		s.WinTitle = strings.TrimSpace(v)
	}
	if v, _, err := k.GetStringValue("PublicKeyFile"); err == nil {
		s.PublicKeyFile = strings.TrimSpace(v)
	}
	if v, _, err := k.GetStringValue("Protocol"); err == nil {
		s.Protocol = strings.TrimSpace(v)
	}
	return s, nil
}
