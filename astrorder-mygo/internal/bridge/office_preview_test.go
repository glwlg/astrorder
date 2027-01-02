package bridge

import (
	"os"
	"strings"
	"testing"
)

func TestIsOfficePreviewExt(t *testing.T) {
	for _, p := range []string{"plan.xlsx", "legacy.XLS", "spec.docx", "old.doc", "deck.pptx", "q1.ppt", "manual.pdf?v=1"} {
		if !IsOfficePreviewExt(p) {
			t.Errorf("IsOfficePreviewExt(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"index.html", "data.csv", "main.go", "photo.png", "Astrorder.exe", ""} {
		if IsOfficePreviewExt(p) {
			t.Errorf("IsOfficePreviewExt(%q) = true, want false", p)
		}
	}
}

func TestResolveWindowsOpenPath(t *testing.T) {
	cases := []struct {
		raw        string
		conn       string
		fallback   string
		wantPath   string
		wantRemote bool
	}{
		{
			raw:      "/mnt/c/Users/luwei/OneDrive/桌面/plan.xlsx",
			conn:     "wsl",
			wantPath: `C:\Users\luwei\OneDrive\桌面\plan.xlsx`,
		},
		{
			raw:      "/mnt/p/DevApp/Astrorder/report.docx",
			conn:     "",
			wantPath: `P:\DevApp\Astrorder\report.docx`,
		},
		{
			raw:      "/home/luwei/workspace/glwlg/astrorder/plan.xlsx",
			conn:     "wsl:Ubuntu-24.04",
			wantPath: `\\wsl.localhost\Ubuntu-24.04\home\luwei\workspace\glwlg\astrorder\plan.xlsx`,
		},
		{
			raw:      "/home/luwei/docs/deck.pptx",
			conn:     "local",
			fallback: "Ubuntu",
			wantPath: `\\wsl.localhost\Ubuntu\home\luwei\docs\deck.pptx`,
		},
		{
			raw:      `C:/Users/luwei/test.xlsx`,
			conn:     "local",
			wantPath: `C:\Users\luwei\test.xlsx`,
		},
		{
			raw:        "/srv/prod/report.xlsx",
			conn:       "ssh:prod-1",
			wantPath:   "",
			wantRemote: true,
		},
		{
			raw:        "/home/dev/report.docx",
			conn:       "8f4c1a2e-9b3d-4c5e-a123-456789abcdef",
			fallback:   "Ubuntu-24.04",
			wantPath:   "",
			wantRemote: true,
		},
		{
			raw:        "/home/dev/spec.xlsx",
			conn:       "prod-east-1",
			fallback:   "Ubuntu",
			wantPath:   "",
			wantRemote: true,
		},
	}

	for _, tc := range cases {
		got, remote := ResolveWindowsOpenPath(tc.raw, tc.conn, tc.fallback)
		if remote != tc.wantRemote || got != tc.wantPath {
			t.Errorf("ResolveWindowsOpenPath(%q, %q, %q) = (%q, %v), want (%q, %v)",
				tc.raw, tc.conn, tc.fallback, got, remote, tc.wantPath, tc.wantRemote)
		}
	}
}

func TestStageOfficePreviewTempFile(t *testing.T) {
	p, err := StageOfficePreviewTempFile("ssh:prod|/srv/a.xlsx", "平台能力组:计划?.xlsx", []byte("PK\x03\x04mock"))
	if err != nil {
		t.Fatalf("StageOfficePreviewTempFile failed: %v", err)
	}
	defer os.Remove(p)
	if !strings.HasSuffix(p, ".xlsx") || strings.Contains(p, "?") {
		t.Fatalf("unexpected sanitized temp path: %q", p)
	}
	raw, err := os.ReadFile(p)
	if err != nil || string(raw) != "PK\x03\x04mock" {
		t.Fatalf("staged file mismatch: err=%v data=%q", err, string(raw))
	}
}
