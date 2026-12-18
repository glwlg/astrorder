package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/shareinbox"
	"astrorder.dev/app-server/internal/shareinbox/wechatheal"
)

type capturedFile struct {
	Name       string
	MediaType  string
	SourcePath string
	Data       []byte
}

type capturedShare struct {
	SourceApp        string
	Title            string
	Description      string
	Text             string
	URL              string
	HTML             string
	AvailableFormats []string
	Files            []capturedFile
	WeChatSelfHealed bool
	WeChatKilledPIDs []uint32
}

func main() {
	stateDirFlag := flag.String("state-dir", "", "Astrorder state directory (defaults to %LOCALAPPDATA%\\Astrorder)")
	sourceFlag := flag.String("source", "", "Manual CLI ingest: source app name")
	titleFlag := flag.String("title", "", "Manual CLI ingest: title")
	textFlag := flag.String("text", "", "Manual CLI ingest: text")
	urlFlag := flag.String("url", "", "Manual CLI ingest: URL")
	fileFlag := flag.String("file", "", "Manual CLI ingest: path to local file")
	noReveal := flag.Bool("no-reveal", false, "Do not launch/foreground Astrorder.exe after ingest")
	flag.Parse()

	stateDir := resolveStateDir(*stateDirFlag)
	logger, closeLog := initLogger(stateDir)
	defer closeLog()

	logger.Printf("AstrorderShareTarget started args=%v stateDir=%s", os.Args, stateDir)

	var share *capturedShare
	if *textFlag != "" || *urlFlag != "" || *fileFlag != "" {
		share = &capturedShare{
			SourceApp: *sourceFlag,
			Title:     *titleFlag,
			Text:      *textFlag,
			URL:       *urlFlag,
		}
		if share.SourceApp == "" {
			share.SourceApp = "命令行测试"
		}
		if *fileFlag != "" {
			data, err := os.ReadFile(*fileFlag)
			if err != nil {
				logger.Fatalf("read --file failed: %v", err)
			}
			share.Files = append(share.Files, capturedFile{
				Name:       filepath.Base(*fileFlag),
				SourcePath: *fileFlag,
				Data:       data,
			})
		}
	} else {
		captured, isShare, err := captureWindowsShareTarget(logger)
		if err != nil {
			logger.Printf("captureWindowsShareTarget error: %v", err)
			os.Exit(1)
		}
		if !isShare || captured == nil {
			logger.Printf("Not a ShareTarget activation; revealing Astrorder window and exiting")
			if !*noReveal {
				ep, _ := loadEndpointInfo(stateDir)
				revealAstrorderWindow(ep.DesktopExe, logger)
			}
			return
		}
		share = captured
		if wechatheal.IsTransferTargetStub(share.Title, share.Description, share.Text, share.HTML, share.URL, len(share.Files)) {
			heal := wechatheal.ResetShareSender()
			share.SourceApp = "微信"
			share.WeChatSelfHealed = heal.Attempted
			share.WeChatKilledPIDs = heal.KilledPIDs
			logger.Printf("Detected WeChat TransferTarget sample stub; self-heal attempted=%v killed_pids=%v detail=%s", heal.Attempted, heal.KilledPIDs, heal.Detail)
		}
	}

	ep, err := loadEndpointInfo(stateDir)
	if err != nil {
		logger.Printf("load endpoint.json failed: %v", err)
		// Still try bringing up Astrorder so the user isn't left wondering.
		if !*noReveal {
			revealAstrorderWindow("", logger)
		}
		os.Exit(1)
	}

	if err := postShareToAppServer(ep, share); err != nil {
		logger.Printf("postShareToAppServer failed: %v", err)
		os.Exit(1)
	}
	logger.Printf("Share delivered successfully to %s (source=%q textLen=%d files=%d)", ep.URL, share.SourceApp, len(share.Text), len(share.Files))

	if !*noReveal {
		revealAstrorderWindow(ep.DesktopExe, logger)
	}
}

func resolveStateDir(override string) string {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return trimmed
	}
	if envDir := strings.TrimSpace(os.Getenv("ASTRORDER_STATE_DIR")); envDir != "" {
		return envDir
	}
	if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
		return filepath.Join(localAppData, "Astrorder")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".astrorder")
}

func initLogger(stateDir string) (*log.Logger, func()) {
	logDir := filepath.Join(stateDir, "logs")
	_ = os.MkdirAll(logDir, 0o700)
	f, err := os.OpenFile(filepath.Join(logDir, "share-target.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return log.New(os.Stderr, "[share-target] ", log.LstdFlags), func() {}
	}
	return log.New(f, "[share-target] ", log.LstdFlags), func() { _ = f.Close() }
}

func loadEndpointInfo(stateDir string) (shareinbox.EndpointInfo, error) {
	epPath := filepath.Join(stateDir, "share-inbox", "endpoint.json")
	raw, err := os.ReadFile(epPath)
	if err != nil {
		return shareinbox.EndpointInfo{}, fmt.Errorf("read %s: %w", epPath, err)
	}
	var ep shareinbox.EndpointInfo
	if err := json.Unmarshal(raw, &ep); err != nil {
		return shareinbox.EndpointInfo{}, fmt.Errorf("parse %s: %w", epPath, err)
	}
	if strings.TrimSpace(ep.URL) == "" {
		ep.URL = "http://127.0.0.1:30001"
	}
	return ep, nil
}

func postShareToAppServer(ep shareinbox.EndpointInfo, share *capturedShare) error {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	_ = mw.WriteField("source_app", share.SourceApp)
	_ = mw.WriteField("title", share.Title)
	_ = mw.WriteField("description", share.Description)
	_ = mw.WriteField("text", share.Text)
	_ = mw.WriteField("url", share.URL)
	_ = mw.WriteField("html", share.HTML)
	if len(share.AvailableFormats) > 0 {
		if raw, err := json.Marshal(share.AvailableFormats); err == nil {
			_ = mw.WriteField("available_formats", string(raw))
		}
	}
	if share.WeChatSelfHealed {
		_ = mw.WriteField("wechat_self_healed", "1")
	}
	if len(share.WeChatKilledPIDs) > 0 {
		if raw, err := json.Marshal(share.WeChatKilledPIDs); err == nil {
			_ = mw.WriteField("wechat_killed_pids", string(raw))
		}
	}
	if len(share.Files) > 0 {
		paths := make([]string, len(share.Files))
		for i, f := range share.Files {
			paths[i] = f.SourcePath
		}
		if raw, err := json.Marshal(paths); err == nil {
			_ = mw.WriteField("file_source_paths", string(raw))
		}
		for _, f := range share.Files {
			fw, err := mw.CreateFormFile("files", f.Name)
			if err != nil {
				return err
			}
			if _, err := fw.Write(f.Data); err != nil {
				return err
			}
		}
	}
	if err := mw.Close(); err != nil {
		return err
	}

	targetURL := strings.TrimRight(ep.URL, "/") + shareinbox.BasePath + "/ingest"
	req, err := http.NewRequest(http.MethodPost, targetURL, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if ep.Token != "" {
		req.Header.Set(shareinbox.TokenHeaderName, ep.Token)
	}

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	return nil
}
