//go:build js && wasm

package sidecar

import "errors"

type pickedUploadFile struct {
	Name string
	Data []byte
}

func defaultPickUploadFiles() ([]pickedUploadFile, error) {
	return nil, errors.New("浏览器 WASM 模式暂不支持原生多文件上传选择器，请改用桌面客户端")
}

func readLocalUploadPaths(_ []string) ([]pickedUploadFile, error) {
	return nil, errors.New("浏览器 WASM 模式不支持读取本机拖放文件路径")
}

func defaultSaveDownloadFile(_, _ string, _ []byte) (bool, string, error) {
	return false, "", errors.New("浏览器 WASM 模式暂不支持系统另存为对话框")
}
