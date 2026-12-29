//go:build !js

package meetings

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
)

type pickedFile struct {
	Name string
	Data []byte
}

func defaultPickAudioFile() (pickedFile, error) {
	if !mygo.App.IsReady() {
		return pickedFile{}, errors.New("当前环境无法打开系统文件选择器")
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title: "选择会议录音音频文件",
		Filters: []mygo.FileFilter{
			{Name: "Audio", Extensions: []string{"wav", "mp3", "m4a", "mp4", "webm", "ogg", "flac", "aac"}},
		},
	})
	if err != nil || len(paths) == 0 {
		return pickedFile{}, err
	}
	data, err := os.ReadFile(paths[0])
	if err != nil {
		return pickedFile{}, err
	}
	return pickedFile{Name: filepath.Base(paths[0]), Data: data}, nil
}

func defaultPickAttachmentFiles() ([]pickedFile, error) {
	if !mygo.App.IsReady() {
		return nil, errors.New("当前环境无法打开系统文件选择器")
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:    "选择会议资料或图片附件",
		Multiple: true,
		Filters: []mygo.FileFilter{
			{Name: "Documents & Images", Extensions: []string{"png", "jpg", "jpeg", "webp", "gif", "pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx", "md", "txt", "csv", "json", "zip"}},
		},
	})
	if err != nil || len(paths) == 0 {
		return nil, err
	}
	out := make([]pickedFile, 0, len(paths))
	for _, p := range paths {
		data, rErr := os.ReadFile(p)
		if rErr != nil {
			continue
		}
		out = append(out, pickedFile{Name: filepath.Base(p), Data: data})
	}
	return out, nil
}

func defaultSaveFile(title, suggestedName string, ext string, data []byte) (bool, string, error) {
	if !mygo.App.IsReady() {
		return false, "", nil
	}
	var filters []mygo.FileFilter
	if cleanExt := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), "."); cleanExt != "" {
		filters = []mygo.FileFilter{{Name: strings.ToUpper(cleanExt), Extensions: []string{cleanExt}}}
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
