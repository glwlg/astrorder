//go:build js && wasm

package meetings

import "errors"

type pickedFile struct {
	Name string
	Data []byte
}

func defaultPickAudioFile() (pickedFile, error) {
	return pickedFile{}, errors.New("浏览器 WASM 模式暂不支持原生音频文件选择，请改用桌面客户端或外部页面上传")
}

func defaultPickAttachmentFiles() ([]pickedFile, error) {
	return nil, errors.New("浏览器 WASM 模式暂不支持原生附件文件选择")
}

func defaultSaveFile(_, _, _ string, _ []byte) (bool, string, error) {
	return false, "", nil
}
