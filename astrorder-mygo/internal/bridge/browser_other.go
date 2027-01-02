//go:build !(js && wasm)

package bridge

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// WriteClipboardText copies text to the native OS clipboard on desktop builds.
func WriteClipboardText(text string) error {
	if mygo.App.IsReady() {
		mygo.Clipboard.WriteText(text)
	}
	return nil
}

// WriteClipboardImage writes PNG image bytes to the native OS clipboard on desktop builds.
func WriteClipboardImage(pngBytes []byte) error {
	if !mygo.App.IsReady() {
		return ErrClipboardUnavailable
	}
	return mygo.Clipboard.WriteImage(pngBytes)
}

// TriggerBrowserDownload is only available in browser WASM builds.
func TriggerBrowserDownload(_, _ string, _ []byte) error {
	return ErrDownloadUnavailable
}

// TriggerBrowserDownloadURL is only available in browser WASM builds.
func TriggerBrowserDownloadURL(_, _ string) error {
	return ErrDownloadUnavailable
}

func openExternalPlatform(targetURL string, c *ui.Context) (err error) {
	if !mygo.App.IsReady() {
		if c != nil {
			c.OpenURL(targetURL)
		}
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			if c != nil {
				c.OpenURL(targetURL)
			}
			err = nil
		}
	}()
	return mygo.Shell.OpenExternal(targetURL)
}
