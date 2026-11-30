package targetfs

import "testing"

func TestIsHiddenOrSystemEntry(t *testing.T) {
	cases := []struct {
		parent string
		name   string
		want   bool
	}{
		{"/home/luwei", ".config", true},
		{"/home/luwei", ".cache", true},
		{"/home/luwei", ".ssh", true},
		{"/", "lost+found", true},
		{`C:\`, "$Recycle.Bin", true},
		{`D:\`, "$RECYCLE.BIN", true},
		{`C:\`, "System Volume Information", true},
		{`C:\`, "Recovery", true},
		{`C:\`, "PerfLogs", true},
		{`C:\`, "Boot", true},
		{`C:\`, "Config.Msi", true},
		{`C:\`, "Documents and Settings", true},
		{`C:\`, "FOUND.000", true},
		{"/mnt/c", "Recovery", true},
		{"/mnt/c", "$Recycle.Bin", true},
		// Normal project folders (including words like recovery/boot inside a workspace) stay visible.
		{"/home/luwei", "workspace", false},
		{"/home/luwei/workspace", "recovery", false},
		{"/home/luwei/workspace", "boot", false},
		{`C:\`, "Users", false},
		{`D:\Projects`, "OpsCore", false},
	}
	for _, tc := range cases {
		got := IsHiddenOrSystemEntry(tc.parent, tc.name, nil)
		if got != tc.want {
			t.Errorf("IsHiddenOrSystemEntry(%q, %q) = %v, want %v", tc.parent, tc.name, got, tc.want)
		}
	}
}

func TestInferLinuxUserHomeDir(t *testing.T) {
	cases := []struct {
		helper string
		user   string
		want   string
	}{
		{"/home/luwei/.local/lib/astrorder/helper/abc123/astrorder-helper", "luwei", "/home/luwei"},
		{"/root/.local/lib/astrorder/helper/abc123/astrorder-helper", "root", "/root"},
		{"/var/home/dev/.local/lib/astrorder/helper/abc123/astrorder-helper", "dev", "/var/home/dev"},
		{"/usr/local/bin/astrorder-helper", "alice", "/home/alice"},
		{"/usr/local/bin/astrorder-helper", "root", "/root"},
		{"/usr/local/bin/astrorder-helper", "", ""},
	}
	for _, tc := range cases {
		got := inferLinuxUserHomeDir(tc.helper, tc.user)
		if got != tc.want {
			t.Errorf("inferLinuxUserHomeDir(%q, %q) = %q, want %q", tc.helper, tc.user, got, tc.want)
		}
	}
}
