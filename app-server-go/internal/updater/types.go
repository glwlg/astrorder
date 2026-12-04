package updater

import (
	"errors"
	"time"
)

const (
	DefaultAPIBase = "https://api.github.com"
	DefaultWebBase = "https://github.com"
	PrefConfigKey  = "services:updates:config"
)

var (
	ErrBusy           = errors.New("另一个更新任务正在执行")
	ErrUnavailable    = errors.New("当前运行环境不支持在线自更新（请在已安装的桌面客户端中使用）")
	ErrNoStagedUpdate = errors.New("尚未下载并校验完成的可安装更新包")
	ErrNoUpdateAsset  = errors.New("该版本未提供适配当前系统与架构的安装包")
)

// Config stores user-configurable GitHub Releases update settings.
type Config struct {
	Repo              string `json:"repo"`
	APIBase           string `json:"api_base,omitempty"`
	DownloadMirror    string `json:"download_mirror,omitempty"`
	AutoCheck         bool   `json:"auto_check"`
	IncludePrerelease bool   `json:"include_prerelease"`
}

// AssetInfo describes a downloadable platform release asset.
type AssetInfo struct {
	Filename string `json:"filename"`
	URL      string `json:"url"`
	SHA256   string `json:"sha256,omitempty"`
	Size     int64  `json:"size"`
	Kind     string `json:"kind"` // "nsis" | "macos-app-zip" | "macos-dmg"
	Platform string `json:"platform"`
	Arch     string `json:"arch"`
}

// ReleaseInfo describes the latest discovered GitHub Release.
type ReleaseInfo struct {
	Tag         string     `json:"tag"`
	Version     string     `json:"version"`
	Name        string     `json:"name"`
	Notes       string     `json:"notes"`
	HTMLURL     string     `json:"html_url"`
	PublishedAt string     `json:"published_at,omitempty"`
	Prerelease  bool       `json:"prerelease"`
	Asset       *AssetInfo `json:"asset,omitempty"`
	ManualAsset *AssetInfo `json:"manual_asset,omitempty"`
}

// DownloadState tracks active or completed update package download and verification.
type DownloadState struct {
	State           string    `json:"state"` // "idle" | "downloading" | "verifying" | "ready" | "applying" | "error"
	Version         string    `json:"version,omitempty"`
	Filename        string    `json:"filename,omitempty"`
	FilePath        string    `json:"file_path,omitempty"`
	SHA256          string    `json:"sha256,omitempty"`
	DownloadedBytes int64     `json:"downloaded_bytes"`
	TotalBytes      int64     `json:"total_bytes"`
	Percent         float64   `json:"percent"`
	Error           string    `json:"error,omitempty"`
	UpdatedAt       time.Time `json:"updated_at,omitempty"`
}

// StagedMetadata is persisted to <StateDir>/updates/staged.json after SHA-256 verification.
type StagedMetadata struct {
	Version    string    `json:"version"`
	Tag        string    `json:"tag"`
	Filename   string    `json:"filename"`
	FilePath   string    `json:"file_path"`
	SHA256     string    `json:"sha256"`
	Size       int64     `json:"size"`
	Kind       string    `json:"kind"`
	Platform   string    `json:"platform"`
	Arch       string    `json:"arch"`
	VerifiedAt time.Time `json:"verified_at"`
}

// StatusSnapshot is returned by GET /api/v1/services/updates/status.
type StatusSnapshot struct {
	CurrentVersion      string        `json:"current_version"`
	Commit              string        `json:"commit"`
	BuildDate           string        `json:"build_date"`
	Platform            string        `json:"platform"`
	Arch                string        `json:"arch"`
	Packaged            bool          `json:"packaged"`
	CanSelfUpdate       bool          `json:"can_self_update"`
	UnsupportedReason   string        `json:"unsupported_reason,omitempty"`
	Config              Config        `json:"config"`
	Checking            bool          `json:"checking"`
	LastCheckedAt       *time.Time    `json:"last_checked_at,omitempty"`
	CheckError          string        `json:"check_error,omitempty"`
	UpdateAvailable     bool          `json:"update_available"`
	Release             *ReleaseInfo  `json:"release,omitempty"`
	Download            DownloadState `json:"download"`
	DaemonUpdatePending bool          `json:"daemon_update_pending"`
	DaemonUpdateMessage string        `json:"daemon_update_message,omitempty"`
}

// ReleaseManifest mirrors the unified release-manifest.json uploaded to GitHub Releases.
type ReleaseManifest struct {
	Version     string                         `json:"version"`
	Tag         string                         `json:"tag"`
	PublishedAt string                         `json:"published_at,omitempty"`
	Notes       string                         `json:"notes,omitempty"`
	Assets      map[string]ReleaseManifestItem `json:"assets"`
}

// ReleaseManifestItem describes a platform-arch entry inside release-manifest.json.
type ReleaseManifestItem struct {
	Filename    string `json:"filename"`
	URL         string `json:"url,omitempty"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	Kind        string `json:"kind"`
	DmgFilename string `json:"dmg_filename,omitempty"`
	DmgURL      string `json:"dmg_url,omitempty"`
	DmgSHA256   string `json:"dmg_sha256,omitempty"`
	DmgSize     int64  `json:"dmg_size,omitempty"`
}

// ApplyOptions carries explicit parameters for astrorderctl update apply.
type ApplyOptions struct {
	RootDir        string
	StateDir       string
	InstallDir     string
	PackagePath    string
	Version        string
	ExpectedSHA256 string
	DesktopPID     int
	Relaunch       bool
}

// ApplyResult is the structured JSON outcome of astrorderctl update apply.
type ApplyResult struct {
	OK                  bool   `json:"ok"`
	Version             string `json:"version"`
	Platform            string `json:"platform"`
	Arch                string `json:"arch"`
	InstalledPath       string `json:"installed_path,omitempty"`
	DaemonUpdateStaged  bool   `json:"daemon_update_staged"`
	Relaunched          bool   `json:"relaunched"`
	Message             string `json:"message"`
}
