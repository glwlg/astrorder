//go:build !windows

package puttybridge

import "errors"

func loadPuttyRegistrySession(_ string) (*PuttySavedSession, error) {
	return nil, errors.New("putty registry sessions are only available on Windows")
}
