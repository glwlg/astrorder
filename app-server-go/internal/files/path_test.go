package files

import (
	"path/filepath"
	"testing"
)

func TestFileParentPreservesTargetPathSyntax(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"/home/fixture/workspace/ExampleProject/app.go", "/home/fixture/workspace/ExampleProject"},
		{"/home/fixture/中文 空格/app.go", "/home/fixture/中文 空格"},
		{"/app.go", "/"},
		{"//server/share/app.go", "//server/share"},
		{filepath.Join(t.TempDir(), "app.go"), ""},
	} {
		want := test.want
		if want == "" {
			want = filepath.Dir(test.input)
		}
		if got := fileParent(test.input); got != want {
			t.Errorf("fileParent(%q)=%q want %q", test.input, got, want)
		}
	}
}

func TestNormalizeRemotePOSIXPath(t *testing.T) {
	in := `\home\luwei\workspace\glwlg\astrorder\.astrorder\attachments\abc\Fancun_Rec_20261230_125005.mp4`
	want := `/home/luwei/workspace/glwlg/astrorder/.astrorder/attachments/abc/Fancun_Rec_20261230_125005.mp4`
	if got := normalizeRemotePOSIXPath(in, "ssh-wsl"); got != want {
		t.Fatalf("remote normalize = %q, want %q", got, want)
	}
	if got := normalizeRemotePOSIXPath(in, ""); got != want {
		t.Fatalf("session-inferred POSIX normalize = %q, want %q", got, want)
	}
	if unc := `\\server\share\clip.mp4`; normalizeRemotePOSIXPath(unc, "ssh-wsl") != unc {
		t.Fatalf("UNC path must stay untouched")
	}
	if win := `C:\Users\luwei\clip.mp4`; normalizeRemotePOSIXPath(win, "local") != win {
		t.Fatalf("Windows drive path must stay untouched")
	}
}
