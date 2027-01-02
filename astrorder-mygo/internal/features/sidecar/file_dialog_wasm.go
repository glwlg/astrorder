//go:build js

package sidecar

import (
	"errors"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/egoist/mygo"

	"astrorder.dev/mygo/internal/bridge"
)

const maxWasmUploadFileBytes = 50 * 1024 * 1024 // 50 MiB per-file safety ceiling in browser WASM

type pickedUploadFile struct {
	Name string
	Data []byte
}

func defaultPickUploadFiles() ([]pickedUploadFile, error) {
	if !mygo.App.IsReady() {
		return nil, errors.New("当前环境无法打开浏览器文件选择器")
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:    "选择要上传到工作区的文件",
		Multiple: true,
	})
	if len(paths) == 0 {
		return nil, err
	}
	files, readErr := readLocalUploadPaths(paths)
	if len(files) == 0 && readErr != nil {
		return nil, readErr
	}
	if len(files) == 0 && err != nil {
		return nil, err
	}
	return files, nil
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
		name := path.Base(strings.ReplaceAll(clean, `\`, "/"))
		if info.Size() > maxWasmUploadFileBytes {
			if firstErr == nil {
				firstErr = fmt.Errorf("文件 %s 超过 50MB 浏览器上传上限", name)
			}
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
			Name: name,
			Data: data,
		})
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

func defaultSaveDownloadFile(_, suggestedName string, data []byte) (bool, string, error) {
	safeName := bridge.SanitizeDownloadFilename(suggestedName)
	if err := bridge.TriggerBrowserDownload(safeName, "", data); err != nil {
		return false, "", err
	}
	return true, safeName, nil
}
