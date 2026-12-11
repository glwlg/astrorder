package browser

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

var uvInstallMu sync.Mutex

type uvArtifact struct {
	name string
	sum  string
}

const uvVersion = "0.13.14"

var uvArtifacts = map[string]uvArtifact{
	"windows/amd64": {"uv-x86_64-pc-windows-msvc.zip", "6590eab7ee7abf178b34ac8213e3b9ecff61c79c04a4f84cc381481cd0269113"},
	"windows/arm64": {"uv-aarch64-pc-windows-msvc.zip", "9324c585d3f3def97fb20f5964bb30c10356243dc814c334e2b053e40ce3078f"},
	"linux/amd64":   {"uv-x86_64-unknown-linux-gnu.tar.gz", "7102a7a85acbd33cd847451ead0b1e955ce28029e17ddb6bcc2bbc35f8fa2595"},
	"linux/arm64":   {"uv-aarch64-unknown-linux-gnu.tar.gz", "491d65a789c851fd4c05d7bcd053086bcfd0c949f4bacf80dff267da2d2b16bc"},
	"darwin/amd64":  {"uv-x86_64-apple-darwin.tar.gz", "6d070845aa31c6733cc1e6e1900ffbbbfbaad6069a5a52a6ce5f745f179c9c3b"},
	"darwin/arm64":  {"uv-aarch64-apple-darwin.tar.gz", "698daab0890891db80485b6f400c1952b322c651f0a2a0213ce933da91e6a368"},
}

func ensureUV(ctx context.Context) (string, error) {
	if path, err := exec.LookPath("uv"); err == nil {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err == nil {
		name := "uv"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		path := filepath.Join(home, ".local", "bin", name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
	}
	artifact, ok := uvArtifacts[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return "", fmt.Errorf("浏览器运行时不支持 %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	name := "uv"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	directory := filepath.Join(cache, "Astrorder", "browser-runtime", "uv-"+uvVersion)
	path := filepath.Join(directory, name)
	uvInstallMu.Lock()
	defer uvInstallMu.Unlock()
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return path, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://github.com/astral-sh/uv/releases/download/"+uvVersion+"/"+artifact.name, nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 3 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载浏览器运行时失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载浏览器运行时失败: HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20+1))
	if err != nil || len(raw) > 64<<20 {
		return "", errors.New("浏览器运行时下载失败或文件过大")
	}
	digest := sha256.Sum256(raw)
	if hex.EncodeToString(digest[:]) != artifact.sum {
		return "", errors.New("浏览器运行时校验失败")
	}
	binary, err := extractUV(raw, artifact.name, name)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(directory, "uv-*")
	if err != nil {
		return "", err
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	if _, err := file.Write(binary); err != nil {
		file.Close()
		return "", err
	}
	if err := file.Chmod(0700); err != nil {
		file.Close()
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, nil
}

func extractUV(raw []byte, archiveName, name string) ([]byte, error) {
	if strings.HasSuffix(archiveName, ".zip") {
		reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return nil, err
		}
		for _, file := range reader.File {
			if filepath.Base(file.Name) != name || file.FileInfo().IsDir() {
				continue
			}
			r, err := file.Open()
			if err != nil {
				return nil, err
			}
			data, err := io.ReadAll(io.LimitReader(r, 128<<20+1))
			r.Close()
			if err != nil || len(data) > 128<<20 {
				return nil, errors.New("浏览器运行时解压失败")
			}
			return data, nil
		}
	} else {
		gz, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		reader := tar.NewReader(gz)
		for {
			header, err := reader.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			if filepath.Base(header.Name) == name && header.Typeflag == tar.TypeReg {
				data, err := io.ReadAll(io.LimitReader(reader, 128<<20+1))
				if err != nil || len(data) > 128<<20 {
					return nil, errors.New("浏览器运行时解压失败")
				}
				return data, nil
			}
		}
	}
	return nil, errors.New("浏览器运行时压缩包缺少执行文件")
}
