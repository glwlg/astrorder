//go:build js

package chat

import (
	"os"
	"strings"

	"astrorder.dev/mygo/internal/bridge"
)

func defaultSaveFileLink(_, suggestedName, stagedLocalPath string, data []byte) (bool, string, error) {
	if len(data) == 0 && strings.TrimSpace(stagedLocalPath) != "" {
		raw, err := os.ReadFile(strings.TrimSpace(stagedLocalPath))
		if err != nil {
			return false, "", err
		}
		data = raw
	}
	safeName := bridge.SanitizeDownloadFilename(suggestedName)
	if err := bridge.TriggerBrowserDownload(safeName, "", data); err != nil {
		return false, "", err
	}
	return true, safeName, nil
}
