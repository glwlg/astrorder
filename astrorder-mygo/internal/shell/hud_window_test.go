package shell

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
)

func TestQuickHUDNativeWindowFillsViewportZeroGutter(t *testing.T) {
	ui.TakeTurn(t)
	store := state.NewStore()
	wb := NewWorkbench(store, nil, perf.NewCollector(32))
	defer wb.Stop()

	tt := ui.NewTester(wb.hud.ViewWindow, hudPanelWidth, hudPanelHeight)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	if !tt.HasText("快捷指挥") || !tt.HasText("新建会话") {
		t.Fatalf("expected Quick HUD window items rendered, texts=%v", tt.Texts())
	}

	// Verify the card fills the full native Spotlight window (zero outer right/bottom gutter).
	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil rendered image")
	}
	b := img.Bounds()
	if b.Dx() != hudPanelWidth || b.Dy() != hudPanelHeight {
		t.Fatalf("unexpected render size %dx%d, want %dx%d", b.Dx(), b.Dy(), hudPanelWidth, hudPanelHeight)
	}
	// Sample inside right edge and bottom edge (4px from border): must be opaque card surface, not transparent gap.
	for _, pt := range [][2]int{{hudPanelWidth - 4, hudPanelHeight / 2}, {hudPanelWidth / 2, hudPanelHeight - 4}} {
		_, _, _, a := img.At(pt[0], pt[1]).RGBA()
		if a < 0xf000 {
			t.Fatalf("expected opaque HUD card at (%d,%d), got alpha=0x%x (card did not fill native window)", pt[0], pt[1], a)
		}
	}

	snapDir := "/home/luwei/.gemini/antigravity-cli/brain/3585f94c-84bd-49ef-8cab-8ae9a602189d/snapshots"
	if err := os.MkdirAll(snapDir, 0o755); err == nil {
		if f, err := os.Create(filepath.Join(snapDir, "audit_quick_hud_window.png")); err == nil {
			_ = png.Encode(f, img)
			_ = f.Close()
		}
	}
	assertCleanShellReactivity(t, tt)
}
