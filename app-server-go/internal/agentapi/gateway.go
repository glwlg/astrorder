package agentapi

import (
	"context"
	"errors"
	"log/slog"

	"net/http"
	"strings"
	"sync"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/blackboard"
	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/daemonclient"
	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/swarm"
)

// Publisher interface for publishing application events.
type Publisher interface {
	Publish(ctx context.Context, eventType string, data map[string]any) error
}

// EventSubscriber subscribes to live store events emitted by EventHub.
type EventSubscriber interface {
	Subscribe() (<-chan *store.Event, func())
}

// Authorizer authorizes agent and browser HTTP requests.
type Authorizer interface {
	AuthorizeAgent(r *http.Request) (auth.Principal, *auth.Error)
	AuthorizeBrowser(r *http.Request) *auth.Error
}

// BrowserManager interface for browser capability delegation.
type BrowserManager interface {
	RunTask(ctx context.Context, input map[string]any) (map[string]any, error)
	CaptureScreenshot(ctx context.Context, sessionKey string, requireOwner bool, targetID string) (*browser.Snapshot, error)
	CallCDP(ctx context.Context, sessionKey string, method string, params map[string]any, targetID string) (map[string]any, error)
}

// RemoteExecutableResolver resolves the absolute POSIX path of a remote CLI over SSH.
type RemoteExecutableResolver interface {
	Resolve(ctx context.Context, kind string, sshConn map[string]any) (string, error)
}

// Options configure the Agent API gateway. MCP handlers are retired.
type Options struct {
	Context          context.Context
	Store            *store.Store
	Client           *daemonclient.Client
	Authorizer       Authorizer
	Publisher        Publisher
	EventSub         EventSubscriber
	Logger           *slog.Logger
	BrowserManager   BrowserManager
	BrowserInvoke    func(context.Context, string, map[string]any) (any, error)
	CommandSubmit    func(context.Context, map[string]any) (map[string]any, error)
	WakeScheduler    func()
	BotsList         func(context.Context) (any, error)
	BotsInvoke       func(context.Context, map[string]any) (any, error)
	GitLabPipelines  func(context.Context, map[string]any) (any, error)
	GitLabPipeline   func(context.Context, map[string]any) (any, error)
	GitLabJobLog     func(context.Context, map[string]any) (any, error)
	LearningStatus   func(context.Context, map[string]any) (any, error)
	LearningIngest   func(context.Context, map[string]any) (any, error)
	LearningUpdate   func(context.Context, map[string]any) (any, error)
	LearningScan     func(context.Context, map[string]any) (any, error)
	WatchList        func(context.Context, map[string]any) (any, error)
	WatchAdd         func(context.Context, map[string]any) (any, error)
	WatchRemove      func(context.Context, map[string]any) (any, error)
	SecretBroker     SecretBroker
	Extensions       ExtensionDispatcher
	DefaultWorkspace string
	FileResolver     blackboard.FileResolver
	RemoteExecutable RemoteExecutableResolver
	NoosphereRepo    *noosphere.Repository
}

// AgentApiError represents structured Agent API errors.
type AgentApiError struct {
	Code    string
	Message string
}

func (e *AgentApiError) Error() string {
	return e.Message
}

func NewAgentApiError(code, message string) *AgentApiError {
	return &AgentApiError{Code: code, Message: message}
}

// Handler handles /api/v1/agent/catalog, /api/v1/agent/invoke, and the retired
// MCP endpoints (which always return 410 Gone).
type Handler struct {
	options           Options
	blackboard        *blackboard.Service
	swarm             *swarm.Service
	sessionWatcher    *SessionWatchManager
	noosphereMu       sync.Mutex
	noosphere         *noosphere.Repository
	pendingProfilesMu sync.Mutex
	pendingProfiles   map[string]pendingSharedProfile
}

// NewHandler constructs a complete Agent API handler.
func NewHandler(options Options) (http.Handler, error) {
	if options.Store == nil {
		return nil, errors.New("store is required")
	}

	h := &Handler{
		options:   options,
		noosphere: options.NoosphereRepo,
	}

	h.blackboard = blackboard.NewService(options.Store, options.Publisher).WithFileResolver(options.FileResolver)
	h.swarm = swarm.NewService(options.Store, options.Publisher, h)
	h.sessionWatcher = NewSessionWatchManager(h, options.Context)

	return h, nil
}

// SetNoosphereRepository binds the process-wide shared Noosphere Repository so
// HTTP, Concierge, Dreamer, and Agent API writes serialize on a single mutex.
func (h *Handler) SetNoosphereRepository(repo *noosphere.Repository) {
	if h == nil || repo == nil {
		return
	}
	h.noosphereMu.Lock()
	h.noosphere = repo
	h.noosphereMu.Unlock()
}

// SetWorkspaceWatchCallbacks binds the live WorkspaceWatch service callbacks after construction.
func (h *Handler) SetWorkspaceWatchCallbacks(
	listFn func(context.Context, map[string]any) (any, error),
	addFn func(context.Context, map[string]any) (any, error),
	removeFn func(context.Context, map[string]any) (any, error),
) {
	if h == nil {
		return
	}
	h.options.WatchList = listFn
	h.options.WatchAdd = addFn
	h.options.WatchRemove = removeFn
}

// Matches returns true if method and path match the Agent API gateway routes.
// Retired MCP routes remain matched so they can answer with 410 Gone instead of
// silently falling through to 404.
func Matches(method, path string) bool {
	clean := strings.TrimRight(path, "/")
	switch clean {
	case "/api/v1/agent/catalog":
		return method == http.MethodGet
	case "/api/v1/agent/invoke":
		return method == http.MethodPost
	case "/api/v1/agent/usage":
		return method == http.MethodGet
	case "/api/v1/agent/mcp":
		return method == http.MethodGet || method == http.MethodPost
	case "/api/v1/blackboard":
		return method == http.MethodGet
	default:
		// Also match /api/v1/agents/{agent_id}/mcp
		if strings.HasPrefix(clean, "/api/v1/agents/") && strings.HasSuffix(clean, "/mcp") {
			return method == http.MethodGet || method == http.MethodPost
		}
		return false
	}
}
