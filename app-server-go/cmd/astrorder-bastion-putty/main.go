// Command astrorder-bastion-putty is a lightweight PuTTY-compatible Windows launcher bridge.
// Configure this executable (shipped as plugins/official/bastion-ssh/bin/putty.exe) as the
// PuTTY client path in a company bastion SSO launcher to hand off authorized SSH sessions
// directly into Astrorder's Sidecar xterm terminal without storing or exposing credentials.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/bastionssh/puttybridge"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		showInfoBox(
			"星序 · 堡垒机 SSH 桥接器",
			"这是星序（Astrorder）的堡垒机 PuTTY 桥接程序，无需手动双击运行。\n\n请在公司堡垒机「单点登录配置 → 选择客户端：PuTTY → 浏览」中选中本文件即可；之后点击任意 Linux 主机的 SSH 登录，星序会自动在右侧终端接管该会话。",
		)
		return
	}

	tokenCfg, tokenErr := loadBridgeTokenFile()
	if tokenErr != nil {
		showErrorBox(
			"星序 · 堡垒机连接失败",
			fmt.Sprintf("未找到星序本机桥接凭证（请确认已启动星序并启用「堡垒机 SSH 终端」插件）。\n\n详情：%v", tokenErr),
		)
		os.Exit(1)
	}

	dialCfg, parseErr := puttybridge.ParsePuttyArgs(args, nil)
	if parseErr != nil {
		// If user configured a fallback real PuTTY for non-SSH (e.g. Telnet/Serial) or custom args, delegate cleanly.
		if tryFallbackPutty(tokenCfg.FallbackPuttyPath, args) {
			return
		}
		showErrorBox(
			"星序 · 无法解析堡垒机参数",
			fmt.Sprintf("未能从堡垒机启动参数解析 SSH 目标：%v\n\n脱敏参数形态：%v", parseErr, dialCfg.SanitizedArgs),
		)
		os.Exit(1)
	}

	bodyBytes, err := json.Marshal(dialCfg)
	// Wipe sensitive strings from local struct right after marshaling.
	dialCfg.Password = ""
	dialCfg.PrivateKeyPEM = ""
	if err != nil {
		showErrorBox("星序 · 堡垒机连接失败", fmt.Sprintf("编码连接请求失败：%v", err))
		os.Exit(1)
	}

	serverURL := strings.TrimRight(strings.TrimSpace(tokenCfg.ServerURL), "/")
	if serverURL == "" {
		serverURL = "http://127.0.0.1:30001"
	}
	endpoint := serverURL + puttybridge.HandoffPath

	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		zeroBytes(bodyBytes)
		showErrorBox("星序 · 堡垒机连接失败", fmt.Sprintf("构造本地桥接请求失败：%v", err))
		os.Exit(1)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Bastion-Bridge-Token", tokenCfg.Token)

	client := &http.Client{Timeout: 25 * time.Second}
	resp, err := client.Do(req)
	zeroBytes(bodyBytes)
	if err != nil {
		// Astrorder server unreachable: fall back to real PuTTY if user configured one.
		if tryFallbackPutty(tokenCfg.FallbackPuttyPath, args) {
			return
		}
		showErrorBox(
			"星序 · 未检测到运行中的星序服务",
			fmt.Sprintf("无法连接到本机星序（%s）。\n请先启动星序桌面端，或在「堡垒机 SSH 终端」插件设置中配置备用真 PuTTY 路径。\n\n详情：%v", serverURL, err),
		)
		os.Exit(1)
	}
	defer resp.Body.Close()

	respRaw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		bringAstrorderToFront()
		return
	}

	var errResp struct {
		Error  string `json:"error"`
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(respRaw, &errResp)
	msg := strings.TrimSpace(errResp.Error)
	if msg == "" {
		msg = strings.TrimSpace(errResp.Detail)
	}
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respRaw)))
	}

	// If plugin is disabled and user set a fallback PuTTY, fall back seamlessly.
	if resp.StatusCode == http.StatusForbidden && tryFallbackPutty(tokenCfg.FallbackPuttyPath, args) {
		return
	}

	showErrorBox(
		"星序 · 堡垒机 SSH 接管失败",
		fmt.Sprintf("无法接管当前堡垒机连接：\n%s\n\n可在星序右侧「堡垒机终端」面板查看脱敏参数诊断。", msg),
	)
	os.Exit(1)
}

func loadBridgeTokenFile() (*puttybridge.BridgeTokenFile, error) {
	candidates := []string{}
	if envPath := strings.TrimSpace(os.Getenv("ASTRORDER_BASTION_TOKEN_FILE")); envPath != "" {
		candidates = append(candidates, envPath)
	}
	if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
		candidates = append(candidates, filepath.Join(localAppData, "Astrorder", "data", "bastion-ssh", "bridge-token.json"))
	}
	if homeDir, err := os.UserHomeDir(); err == nil && homeDir != "" {
		candidates = append(candidates,
			filepath.Join(homeDir, "AppData", "Local", "Astrorder", "data", "bastion-ssh", "bridge-token.json"),
			filepath.Join(homeDir, ".astrorder", "data", "bastion-ssh", "bridge-token.json"),
		)
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "..", "..", "..", "..", "data", "bastion-ssh", "bridge-token.json"))
	}

	var lastErr error
	for _, p := range candidates {
		raw, err := os.ReadFile(p)
		if err != nil {
			lastErr = err
			continue
		}
		var cfg puttybridge.BridgeTokenFile
		if err := json.Unmarshal(raw, &cfg); err != nil {
			lastErr = err
			continue
		}
		if strings.TrimSpace(cfg.Token) != "" {
			return &cfg, nil
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("未找到 bridge-token.json")
	}
	return nil, lastErr
}

func tryFallbackPutty(fallbackPath string, args []string) bool {
	trimmed := strings.TrimSpace(fallbackPath)
	if trimmed == "" {
		return false
	}
	// Guard against self-recursion if fallback points back to this bridge executable.
	if selfExe, err := os.Executable(); err == nil {
		if selfAbs, err1 := filepath.Abs(selfExe); err1 == nil {
			if fbAbs, err2 := filepath.Abs(trimmed); err2 == nil && strings.EqualFold(selfAbs, fbAbs) {
				return false
			}
		}
	}
	if fi, err := os.Stat(trimmed); err != nil || fi.IsDir() {
		return false
	}
	cmd := exec.Command(trimmed, args...)
	if err := cmd.Start(); err != nil {
		return false
	}
	return true
}

func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
