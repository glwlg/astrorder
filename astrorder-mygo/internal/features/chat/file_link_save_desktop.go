//go:build !js

package chat

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
)

func defaultSaveFileLink(title, suggestedName, stagedLocalPath string, data []byte) (bool, string, error) {
	if !mygo.App.IsReady() {
		return false, "", errors.New("当前环境无法打开系统保存对话框")
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(strings.TrimSpace(suggestedName))), ".")
	var filters []mygo.FileFilter
	if ext != "" {
		filters = []mygo.FileFilter{{Name: strings.ToUpper(ext), Extensions: []string{ext}}}
	}
	savePath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       title,
		DefaultPath: suggestedName,
		Filters:     filters,
	})
	if err != nil || strings.TrimSpace(savePath) == "" {
		return false, "", err
	}
	if stagedLocalPath != "" {
		if copyErr := copyLocalFileStreaming(stagedLocalPath, savePath); copyErr != nil {
			return false, "", copyErr
		}
		return true, savePath, nil
	}
	if wErr := os.WriteFile(savePath, data, 0o644); wErr != nil {
		return false, "", wErr
	}
	return true, savePath, nil
}
