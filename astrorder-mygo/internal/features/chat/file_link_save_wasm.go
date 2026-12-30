//go:build js

package chat

import "errors"

func defaultSaveFileLink(_, _, _ string, _ []byte) (bool, string, error) {
	return false, "", errors.New("浏览器模式请使用「复制文件路径」或从右侧文件栏下载")
}
