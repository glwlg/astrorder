//go:build windows

package bridge

import (
	"os"
	"testing"
)

func TestLiveWindowsOfficePreviewHandlerCOM(t *testing.T) {
	testPath := os.Getenv("ASTRORDER_LIVE_OFFICE_PROBE")
	if testPath == "" {
		t.Skip("set ASTRORDER_LIVE_OFFICE_PROBE=<path.xlsx> to run live Windows COM previewer probe")
	}

	info := lookupPreviewHandlerInfo(testPath)
	if !info.found {
		t.Fatalf("no preview handler registered for %q", testPath)
	}
	t.Logf("Resolved handler: CLSID=%s Name=%q", info.clsid, info.name)

	data, err := os.ReadFile(testPath)
	if err != nil {
		t.Fatalf("read test file %q: %v", testPath, err)
	}

	p := newOfficePreviewPlatform()
	defer p.stop()

	errCh := make(chan error, 1)
	p.post(func() {
		// Mount hidden (visible=false) off-screen to probe full COM lifecycle without disturbing user screen!
		errCh <- p.mountPreviewLocked(0, info.clsid, testPath, data, -2000, -2000, 640, 480, officePreviewBGRColor(false), false)
	})
	if err := <-errCh; err != nil {
		t.Fatalf("mountPreviewLocked failed: %v", err)
	}
	t.Logf("mountPreviewLocked + DoPreview SUCCEEDED for %q!", testPath)

	done := make(chan struct{})
	p.post(func() {
		p.unloadLocked()
		close(done)
	})
	<-done
	t.Logf("unloadLocked SUCCEEDED cleanly!")
}
