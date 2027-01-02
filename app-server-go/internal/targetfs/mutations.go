package targetfs

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type RenameRequest struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

type DeleteRequest struct {
	Path string `json:"path"`
}

func validateEntryName(name string) error {
	if strings.TrimSpace(name) == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return errorf(400, "invalid_name", "文件名不合法。", nil)
	}
	return nil
}

func (l *localFileSystem) isProtectedRootOrAncestor(candidate string) bool {
	if samePath(candidate, l.workspace) || within(l.workspace, candidate) {
		return true
	}
	for _, root := range l.roots {
		if samePath(candidate, root) || within(root, candidate) {
			return true
		}
	}
	return false
}

// existingEntryPath resolves the parent canonically without following a final
// symlink component, enforcing allowed root scope while supporting symlinks
// (including broken or escaping links) and protected-root detection.
func (l *localFileSystem) existingEntryPath(raw string) (string, fs.FileInfo, error) {
	candidate, err := l.absolutePath(raw)
	if err != nil {
		return "", nil, err
	}
	parent := filepath.Dir(candidate)
	var entryPath string
	if samePath(parent, candidate) {
		canonical, evalErr := filepath.EvalSymlinks(candidate)
		if evalErr != nil {
			if os.IsNotExist(evalErr) {
				return "", nil, errorf(404, "path_not_found", "Path does not exist", evalErr)
			}
			return "", nil, errorf(400, "invalid_path", "Invalid file path", evalErr)
		}
		entryPath = filepath.Clean(canonical)
	} else {
		canonicalParent, evalErr := filepath.EvalSymlinks(parent)
		if evalErr != nil {
			if os.IsNotExist(evalErr) {
				return "", nil, errorf(404, "path_not_found", "Path does not exist", evalErr)
			}
			return "", nil, errorf(400, "invalid_path", "Invalid file path", evalErr)
		}
		entryPath = filepath.Clean(filepath.Join(canonicalParent, filepath.Base(candidate)))
	}
	if !withinAny(entryPath, l.roots) {
		return "", nil, errorf(403, "path_out_of_scope", "Path is outside allowed workspaces", nil)
	}
	info, err := os.Lstat(entryPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil, errorf(404, "path_not_found", "Path does not exist", err)
		}
		return "", nil, errorf(400, "invalid_path", "Invalid file path", err)
	}
	return entryPath, info, nil
}

func (l *localFileSystem) Rename(ctx context.Context, request RenameRequest) (Info, error) {
	if err := ctx.Err(); err != nil {
		return Info{}, err
	}
	if err := validateEntryName(request.Name); err != nil {
		return Info{}, err
	}
	source, info, err := l.existingEntryPath(request.Path)
	if err != nil {
		return Info{}, err
	}
	if l.isProtectedRootOrAncestor(source) {
		return Info{}, errorf(400, "protected_root", "不能重命名工作区根目录。", nil)
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return Info{}, errorf(400, "invalid_file", "只能重命名文件或文件夹。", nil)
	}
	target, err := l.writablePath(filepath.Join(filepath.Dir(source), request.Name))
	if err != nil {
		return Info{}, err
	}
	if _, err := os.Lstat(target); err == nil {
		return Info{}, errorf(409, "path_exists", "目标文件已存在。", nil)
	} else if !os.IsNotExist(err) {
		return Info{}, errorf(400, "invalid_path", "目标路径不合法。", err)
	}
	if err := os.Rename(source, target); err != nil {
		return Info{}, errorf(400, "rename_failed", "重命名失败。", err)
	}
	return l.Stat(ctx, target)
}

func (l *localFileSystem) Delete(ctx context.Context, request DeleteRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	entryPath, info, err := l.existingEntryPath(request.Path)
	if err != nil {
		return err
	}
	if l.isProtectedRootOrAncestor(entryPath) {
		return errorf(400, "protected_root", "不能删除工作区根目录。", nil)
	}
	switch {
	case info.Mode().IsRegular(), info.Mode()&fs.ModeSymlink != 0:
		if err := os.Remove(entryPath); err != nil {
			return errorf(400, "delete_failed", "删除文件失败。", err)
		}
	case info.IsDir():
		if err := os.RemoveAll(entryPath); err != nil {
			return errorf(400, "delete_failed", "删除文件夹失败。", err)
		}
	default:
		return errorf(400, "invalid_file", "只能删除文件、符号链接或文件夹。", nil)
	}
	return nil
}

var _ FileSystem = (*localFileSystem)(nil)
var _ = io.Reader(nil)
var _ = fs.FileMode(0)
