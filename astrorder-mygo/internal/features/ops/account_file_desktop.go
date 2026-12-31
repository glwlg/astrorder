//go:build !js

package ops

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
)

const maxAccountCredentialFileBytes = 1024 * 1024

func canPickAccountCredentialFile() bool {
	return mygo.App.IsReady()
}

func pickAccountCredentialFile(title string) (string, string, error) {
	if !mygo.App.IsReady() {
		return "", "", errors.New("当前环境暂不支持打开本地文件选择器，请直接粘贴 JSON 内容")
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title: title,
		Filters: []mygo.FileFilter{
			{Name: "JSON 凭证文件", Extensions: []string{"json"}},
		},
	})
	if err != nil || len(paths) == 0 {
		return "", "", err
	}
	clean := strings.TrimSpace(paths[0])
	if clean == "" {
		return "", "", nil
	}
	info, err := os.Stat(clean)
	if err != nil {
		return "", "", fmt.Errorf("无法读取文件：%w", err)
	}
	if info.IsDir() {
		return "", "", errors.New("请选择 JSON 凭证文件，而非文件夹")
	}
	if info.Size() > maxAccountCredentialFileBytes {
		return "", "", errors.New("凭证文件超过 1 MB 限制")
	}
	raw, err := os.ReadFile(clean)
	if err != nil {
		return "", "", fmt.Errorf("读取凭证文件失败：%w", err)
	}
	return filepath.Base(clean), string(raw), nil
}
