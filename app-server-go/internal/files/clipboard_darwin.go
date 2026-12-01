//go:build darwin

package files

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type NativeClipboard struct{}

// SetFiles places one or more local file references onto the macOS pasteboard
// using NSPasteboard via JXA/ObjC bridge (osascript -l JavaScript) so Finder,
// Slack, and browsers accept Cmd+V file pastes without shell string injection.
func (NativeClipboard) SetFiles(ctx context.Context, paths []string) error {
	var valid []string
	for _, p := range paths {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		if strings.ContainsAny(trimmed, "\r\n\x00") || !filepath.IsAbs(trimmed) {
			return fmt.Errorf("invalid clipboard file path")
		}
		cleaned := filepath.Clean(trimmed)
		if _, err := os.Stat(cleaned); err != nil {
			return err
		}
		valid = append(valid, cleaned)
	}
	if len(valid) == 0 {
		return nil
	}

	const jxaScript = `ObjC.import('AppKit');
ObjC.import('Foundation');
function run(argv) {
  const pb = $.NSPasteboard.generalPasteboard;
  pb.clearContents;
  const urls = $.NSMutableArray.array;
  for (let i = 0; i < argv.length; i++) {
    urls.addObject($.NSURL.fileURLWithPath($(argv[i])));
  }
  const ok = pb.writeObjects(urls);
  if (!ok) { throw new Error('NSPasteboard writeObjects returned false'); }
  return 'OK';
}`
	args := append([]string{"-l", "JavaScript", "-e", jxaScript, "--"}, valid...)
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("set macOS clipboard files: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}
