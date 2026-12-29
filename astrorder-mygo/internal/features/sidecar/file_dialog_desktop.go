//go:build !js

package sidecar

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
)

type pickedUploadFile struct {
	Name string
	Data []byte
}

func defaultPickUploadFiles() ([]pickedUploadFile, error) {
	if !mygo.App.IsReady() {
		return nil, errors.New("当前环境无法打开系统文件选择器")
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:    "选择要上传到工作区的文件",
		Multiple: true,
	})
	if err != nil || len(paths) == 0 {
		return nil, err
	}
	return readLocalUploadPaths(paths)
}

func readLocalUploadPaths(paths []string) ([]pickedUploadFile, error) {
	out := make([]pickedUploadFile, 0, len(paths))
	var firstErr error
	for _, p := range paths {
		clean := strings.TrimSpace(p)
		if clean == "" {
			continue
		}
		info, statErr := os.Stat(clean)
		if statErr != nil {
			if firstErr == nil {
				firstErr = statErr
			}
			continue
		}
		if info.IsDir() {
			continue
		}
		data, readErr := os.ReadFile(clean)
		if readErr != nil {
			if firstErr == nil {
				firstErr = readErr
			}
			continue
		}
		out = append(out, pickedUploadFile{
			Name: filepath.Base(clean),
			Data: data,
		})
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

func defaultSaveDownloadFile(title, suggestedName string, data []byte) (bool, string, error) {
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
	if wErr := os.WriteFile(savePath, data, 0o644); wErr != nil {
		return false, "", wErr
	}
	return true, savePath, nil
}
