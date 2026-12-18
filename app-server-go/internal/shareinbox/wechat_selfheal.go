package shareinbox

import "astrorder.dev/app-server/internal/shareinbox/wechatheal"

type WeChatSelfHealResult = wechatheal.Result

func IsWeChatTransferTargetStub(title, description, text, html, url string, fileCount int) bool {
	return wechatheal.IsTransferTargetStub(title, description, text, html, url, fileCount)
}

func ResetWeChatShareSender() WeChatSelfHealResult {
	return wechatheal.ResetShareSender()
}

func isWeChatShareSenderImagePath(exeName, fullPath string) bool {
	return wechatheal.IsShareSenderImagePath(exeName, fullPath)
}
