package shareinbox

import (
	"context"
	"net/http"

	"astrorder.dev/app-server/internal/auth"
)

const (
	BasePath        = "/api/v1/share-inbox"
	TokenHeaderName = "X-Astrorder-Share-Token"
)

type BrowserAuthorizer interface {
	AuthorizeBrowser(*http.Request) *auth.Error
}

type Publisher interface {
	Publish(ctx context.Context, eventType string, data map[string]any) error
}

type AttachmentSaver interface {
	SaveBytes(ctx context.Context, rawName, rawMediaType string, data []byte) (map[string]any, error)
}

type Options struct {
	StateDir        string
	InstallDir      string
	BaseURL         string
	Authorizer      BrowserAuthorizer
	Publisher       Publisher
	AttachmentSaver AttachmentSaver
}

type EndpointInfo struct {
	URL        string `json:"url"`
	Token      string `json:"token"`
	StateDir   string `json:"state_dir"`
	InstallDir string `json:"install_dir,omitempty"`
	DesktopExe string `json:"desktop_exe,omitempty"`
}

type ShareFile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	StorageName string `json:"storage_name,omitempty"`
	MediaType   string `json:"media_type"`
	Size        int64  `json:"size"`
	IsImage     bool   `json:"is_image"`
	FromArchive bool   `json:"from_archive,omitempty"`
	ArchiveName string `json:"archive_name,omitempty"`
	SourcePath  string `json:"source_path,omitempty"`
	URL         string `json:"url"`
}

type ShareItem struct {
	ID               string      `json:"id"`
	SourceApp        string      `json:"source_app"`
	Title            string      `json:"title,omitempty"`
	Description      string      `json:"description,omitempty"`
	Text             string      `json:"text,omitempty"`
	URL              string      `json:"url,omitempty"`
	HTML             string      `json:"html,omitempty"`
	ExtractedText    string      `json:"extracted_text,omitempty"`
	Files            []ShareFile `json:"files"`
	AvailableFormats []string    `json:"available_formats,omitempty"`
	Status           string      `json:"status"`
	RoutedTarget     string      `json:"routed_target,omitempty"`
	CreatedAt        string      `json:"created_at"`
	UpdatedAt        string      `json:"updated_at"`
}

type ShareTargetStatus struct {
	Platform        string `json:"platform"`
	Supported       bool   `json:"supported"`
	Registered      bool   `json:"registered"`
	PackageFullName string `json:"package_full_name,omitempty"`
	ExecutablePath  string `json:"executable_path,omitempty"`
	ManifestPath    string `json:"manifest_path,omitempty"`
	EndpointFile    string `json:"endpoint_file,omitempty"`
	Message         string `json:"message,omitempty"`
}

type ShareNotice struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	SourceApp  string   `json:"source_app,omitempty"`
	Title      string   `json:"title"`
	Message    string   `json:"message"`
	Repaired   bool     `json:"repaired"`
	KilledPIDs []uint32 `json:"killed_pids,omitempty"`
	CreatedAt  string   `json:"created_at"`
}

type IngestPayload struct {
	SourceApp        string
	Title            string
	Description      string
	Text             string
	URL              string
	HTML             string
	AvailableFormats []string
	Files            []IngestFile
	WeChatSelfHealed bool
	WeChatKilledPIDs []uint32
}

type IngestFile struct {
	Name       string
	MediaType  string
	SourcePath string
	Data       []byte
}
