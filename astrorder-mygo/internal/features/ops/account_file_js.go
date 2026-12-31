//go:build js

package ops

import "errors"

func canPickAccountCredentialFile() bool {
	return false
}

func pickAccountCredentialFile(_ string) (string, string, error) {
	return "", "", errors.New("浏览器端请直接粘贴 JSON 凭证内容")
}
