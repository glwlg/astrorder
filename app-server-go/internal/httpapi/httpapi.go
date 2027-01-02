// Package httpapi exposes the P4 Go App foundation.
//
// The construction contract is NewHandler(Options). Options.Config contains
// immutable process configuration. DynamicOrigins is the injected live
// network-preference reader;
// DesktopShutdown requests App shutdown without touching the Session Daemon.
package httpapi

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/agentapi"
	"astrorder.dev/app-server/internal/application"
	"astrorder.dev/app-server/internal/attachments"
	"astrorder.dev/app-server/internal/audio"
	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/backups"
	"astrorder.dev/app-server/internal/bastionssh"
	"astrorder.dev/app-server/internal/botgroups"
	"astrorder.dev/app-server/internal/bots"
	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/checkpoints"
	"astrorder.dev/app-server/internal/search"
	"astrorder.dev/app-server/internal/buildinfo"
	"astrorder.dev/app-server/internal/capabilities"
	"astrorder.dev/app-server/internal/colab"
	"astrorder.dev/app-server/internal/concierge"
	"astrorder.dev/app-server/internal/config"
	"astrorder.dev/app-server/internal/connections"
	"astrorder.dev/app-server/internal/connector"
	"astrorder.dev/app-server/internal/daemonclient"
	"astrorder.dev/app-server/internal/dbxplugin"
	"astrorder.dev/app-server/internal/desktopcontrol"
	"astrorder.dev/app-server/internal/digest"
	"astrorder.dev/app-server/internal/files"
	"astrorder.dev/app-server/internal/git"
	"astrorder.dev/app-server/internal/gitlabci"
	"astrorder.dev/app-server/internal/imbridge"
	"astrorder.dev/app-server/internal/live"
	"astrorder.dev/app-server/internal/jsoncodec"
	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/integrations"
	"astrorder.dev/app-server/internal/learning"
	"astrorder.dev/app-server/internal/lifecycle"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/mcpgateway"
	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/modelgateway"
	"astrorder.dev/app-server/internal/notifications"
	"astrorder.dev/app-server/internal/office"
	"astrorder.dev/app-server/internal/pluginhost"
	"astrorder.dev/app-server/internal/preferences"
	"astrorder.dev/app-server/internal/secrets"
	"astrorder.dev/app-server/internal/sessions"
	"astrorder.dev/app-server/internal/shareinbox"
	"astrorder.dev/app-server/internal/websentinel"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
	"astrorder.dev/app-server/internal/telemetry"
	"astrorder.dev/app-server/internal/terminal"
	"astrorder.dev/app-server/internal/toolchain"
	"astrorder.dev/app-server/internal/workspacewatch"
)

const (
	protocolVersion       = 1
	gzipMinimumSize       = 1000
	maxAuthBody           = 8192
	pluginShutdownTimeout = 5 * time.Second
)

type Kind string

type AuthPolicy string

type Ownership string

const (
	KindHTTP          Kind       = "http"
	KindWebSocket     Kind       = "websocket"
	AuthPublic        AuthPolicy = "public"
	AuthBrowser       AuthPolicy = "browser"
	AuthDesktopBearer AuthPolicy = "desktop_bearer"
	OwnershipGo       Ownership  = "go"
)

// Registration is the package-local static contract for one constructed Go
// endpoint. The same table drives dispatch and introspection.
type Registration struct {
	Kind      Kind
	Method    string
	Path      string
	Auth      AuthPolicy
	Ownership Ownership
}

type routeHandler func(*api, http.ResponseWriter, *http.Request)

type registeredRoute struct {
	Registration
	serve routeHandler
}

var registeredRoutes = []registeredRoute{
	{Registration: Registration{Kind: KindHTTP, Method: http.MethodGet, Path: "/health", Auth: AuthPublic, Ownership: OwnershipGo}, serve: serveHealth},
	{Registration: Registration{Kind: KindHTTP, Method: http.MethodGet, Path: "/api/v1/draft-shelf", Auth: AuthBrowser, Ownership: OwnershipGo}, serve: serveDraftShelf},
	{Registration: Registration{Kind: KindHTTP, Method: http.MethodPut, Path: "/api/v1/draft-shelf", Auth: AuthBrowser, Ownership: OwnershipGo}, serve: serveDraftShelf},
	{Registration: Registration{Kind: KindHTTP, Method: http.MethodPost, Path: "/api/v1/auth/session", Auth: AuthPublic, Ownership: OwnershipGo}, serve: serveAuthSession},
	{Registration: Registration{Kind: KindHTTP, Method: http.MethodGet, Path: "/api/v1/auth/session", Auth: AuthPublic, Ownership: OwnershipGo}, serve: serveAuthSession},
	{Registration: Registration{Kind: KindHTTP, Method: http.MethodDelete, Path: "/api/v1/auth/session", Auth: AuthPublic, Ownership: OwnershipGo}, serve: serveAuthSession},
	{Registration: Registration{Kind: KindHTTP, Method: http.MethodPost, Path: "/api/v1/auth/ws-ticket", Auth: AuthBrowser, Ownership: OwnershipGo}, serve: serveAuthWSTicket},
	{Registration: Registration{Kind: KindHTTP, Method: http.MethodPost, Path: "/api/v1/auth/qr/create", Auth: AuthPublic, Ownership: OwnershipGo}, serve: serveQRLogin},
	{Registration: Registration{Kind: KindHTTP, Method: http.MethodPost, Path: "/api/v1/auth/qr/poll", Auth: AuthPublic, Ownership: OwnershipGo}, serve: serveQRLogin},
	{Registration: Registration{Kind: KindHTTP, Method: http.MethodPost, Path: "/api/v1/auth/qr/inspect", Auth: AuthBrowser, Ownership: OwnershipGo}, serve: serveQRLogin},
	{Registration: Registration{Kind: KindHTTP, Method: http.MethodPost, Path: "/api/v1/auth/qr/approve", Auth: AuthBrowser, Ownership: OwnershipGo}, serve: serveQRLogin},
	{Registration: Registration{Kind: KindHTTP, Method: http.MethodPost, Path: "/_desktop/shutdown", Auth: AuthDesktopBearer, Ownership: OwnershipGo}, serve: serveDesktopShutdown},
}

func Registrations() []Registration {
	registrations := make([]Registration, 0, len(registeredRoutes))
	for _, route := range registeredRoutes {
		registrations = append(registrations, route.Registration)
	}
	return registrations
}

type Options struct {
	Context          context.Context
	Config           config.Config
	Store            *store.Store
	DaemonClient     *daemonclient.Client
	Resolver         *targetfs.Resolver
	RemoteExecutable connections.RemoteExecutableResolver
	EventHub         *application.EventHub
	BotGroups        *botgroups.Service
	AudioService     *audio.Service
	BrowserHandler   http.Handler
	ModelGateway     http.Handler
	Settings         http.Handler
	Capabilities     http.Handler
	Toolchain        http.Handler
	Connections      http.Handler
	Notifications    http.Handler
	Sessions         http.Handler
	AgentAPI         http.Handler
	Backups          http.Handler
	Integrations     http.Handler
	DbxPlugin        http.Handler
	Office           http.Handler
	Bots               http.Handler
	Secrets            http.Handler
	MCPGateway         http.Handler
	StateDir           string
	InstallDir         string
	MyGoWasmDir        string
	PluginHost         *pluginhost.Manager
	OfficialPluginsDir string
	HostBaseURL        string
	GitLab           http.Handler
	Learning         http.Handler
	Digest           http.Handler
	Meetings         http.Handler
	Telemetry        http.Handler
	Authorizer       *auth.Authenticator
	DynamicOrigins   auth.DynamicOriginLookup
	DesktopShutdown    func()
	EnsureHelper         func(ctx context.Context, platform, binaryName string) (string, error)
	EnsureBastionPutty   func(ctx context.Context, destPath string) (string, error)
	ResolveStudioRobot   func(kind, filename string) string
	PrefetchStudioRobots func(ctx context.Context)
	Logger               *slog.Logger
	// NativeSessions receives the callback that lists a Codex session started
	// outside Astrorder when a hook reports activity for it.
	NativeSessions interface {
		SetNativeSessionRegistrar(func(agentID, nativeID string))
	}
}

type api struct {
	draftStore      *store.Store
	qr              *qrLogins
	config          config.Config
	auth            *auth.Authenticator
	desktopShutdown func()
	logger          *slog.Logger
	static          *staticHandler
	mygoWasm        *mygoWasmHandler
	eventHub        *application.EventHub
	preferences     http.Handler
	files           http.Handler
	git             http.Handler
	attachments     http.Handler
	terminal        http.Handler
	connector       http.Handler
	botGroups       http.Handler
	audio           http.Handler
	browser         http.Handler
	modelGateway    http.Handler
	settings        http.Handler
	capabilities    http.Handler
	toolchain       http.Handler
	connections     http.Handler
	notifications   http.Handler
	sessions        http.Handler
	agentAPI        http.Handler
	checkpoints     http.Handler
	search          http.Handler
	backups         http.Handler
	integrations    http.Handler
	dbxPlugin       http.Handler
	office          http.Handler
	bots            http.Handler
	secrets         http.Handler
	mcpGateway      http.Handler
	shareInbox      http.Handler
	pluginHost      http.Handler
	pluginCloser    *pluginHostCloser
	pluginGate      *PluginGate
	webSentinel     *websentinel.Service
	bastionSSH      *bastionssh.Service
	gitlab          http.Handler
	learning        http.Handler
	digest          http.Handler
	meetings        http.Handler
	telemetry       http.Handler
	workspaceWatch  http.Handler
	noosphere       http.Handler
	concierge       http.Handler
	liveDuplex      *live.Handler
}

// StoreOriginLookup implements auth.DynamicOriginLookup by querying store.Store for
// dynamic network preferences (network:allowed_origins and network:public_url).
type StoreOriginLookup struct {
	Store *store.Store
}

func (l *StoreOriginLookup) LookupOriginPreferences(ctx context.Context) (auth.OriginPreferences, error) {
	if l == nil || l.Store == nil {
		return auth.OriginPreferences{}, nil
	}
	originsPref, err := l.Store.GetPreference(ctx, "network:allowed_origins")
	if err != nil {
		return auth.OriginPreferences{}, fmt.Errorf("lookup allowed origins: %w", err)
	}
	publicURLPref, err := l.Store.GetPreference(ctx, "network:public_url")
	if err != nil {
		return auth.OriginPreferences{}, fmt.Errorf("lookup public url: %w", err)
	}

	var origins []string
	if originsPref.Exists && originsPref.Value != nil {
		if list, ok := originsPref.Value.([]any); ok {
			for _, item := range list {
				if s, ok := item.(string); ok && s != "" {
					origins = append(origins, s)
				}
			}
		} else if list, ok := originsPref.Value.([]string); ok {
			origins = append(origins, list...)
		}
	}

	publicURL := ""
	if publicURLPref.Exists && publicURLPref.Value != nil {
		if s, ok := publicURLPref.Value.(string); ok {
			publicURL = strings.TrimSpace(s)
		}
	}

	return auth.OriginPreferences{
		AllowedOrigins: origins,
		PublicURL:      publicURL,
	}, nil
}

// NewHandlerChecked constructs the application handler with explicit validation of
// required dependencies, failing instead of silently swallowing initialization errors.
func NewHandlerChecked(options Options) (http.Handler, error) {
	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	dynamicOrigins := options.DynamicOrigins
	if dynamicOrigins == nil && options.Store != nil {
		dynamicOrigins = &StoreOriginLookup{Store: options.Store}
	}

	authenticator := options.Authorizer
	if authenticator == nil {
		authenticator = auth.New(options.Config, dynamicOrigins)
	}

	resolver := options.Resolver
	if resolver == nil {
		defaultWS := options.Config.DefaultWorkspace
		if defaultWS == "" {
			defaultWS, _ = os.Getwd()
		}
		resolver = targetfs.NewResolver(targetfs.ResolverOptions{
			Store:            options.Store,
			DefaultWorkspace: defaultWS,
			AllowTempDirs:    true,
			HelperAssetsDir:  bundledHelperAssets(),
			EnsureHelper:     options.EnsureHelper,
			LocalStageRoots:  []string{options.Config.StagingDir},
		})
	}

	eventHub := options.EventHub
	if eventHub == nil && options.Store != nil {
		eventHub = application.NewEventHub(options.Store)
	}

	var prefHandler http.Handler
	if options.Store != nil {
		prefHandler = preferences.NewHandler(preferences.Options{
			Store:      options.Store,
			Authorizer: authenticator,
		})
	}

	filesHandler := files.NewHandler(files.Options{
		Authorizer:  authenticator,
		Resolver:    resolver,
		Publisher:   eventHub,
		Opener:      files.NativeOpener{},
		Clipboard:   files.NativeClipboard{},
		StagingRoot: options.Config.StagingDir,
	})

	gitHandler := git.NewHandler(git.Options{
		Authorizer: authenticator,
		Resolver:   resolver,
		Publisher:  eventHub,
	})

	var attachHandler http.Handler
	var attachSaver shareinbox.AttachmentSaver
	allowedAttachmentTypes := options.Config.AllowedAttachmentTypes
	if len(allowedAttachmentTypes) == 0 {
		allowedAttachmentTypes = config.DefaultAttachmentTypes()
	}
	maxAttachmentSize := options.Config.MaxAttachmentSize
	if maxAttachmentSize <= 0 {
		maxAttachmentSize = config.DefaultMaxAttachmentSize
	}
	if options.Store != nil && options.Config.AttachmentsDir != "" {
		h, err := attachments.NewHandler(attachments.Options{
			Authorizer:    authenticator,
			Store:         options.Store,
			DecisionStore: options.Store,
			Publisher:     eventHub,
			Root:          options.Config.AttachmentsDir,
			AllowedTypes:  allowedAttachmentTypes,
			MaxSize:       maxAttachmentSize,
		})
		if err != nil {
			return nil, fmt.Errorf("configure attachments handler: %w", err)
		}
		attachHandler = h
		if saver, ok := h.(shareinbox.AttachmentSaver); ok {
			attachSaver = saver
		}
	}

	var shareInboxHandler http.Handler
	shareStateDir := strings.TrimSpace(options.StateDir)
	if shareStateDir == "" && strings.TrimSpace(options.Config.DatabasePath) != "" {
		shareStateDir = filepath.Dir(options.Config.DatabasePath)
	}
	if shareStateDir != "" {
		if si, err := shareinbox.NewService(shareinbox.Options{
			StateDir:        shareStateDir,
			InstallDir:      options.InstallDir,
			BaseURL:         options.HostBaseURL,
			Authorizer:      authenticator,
			Publisher:       eventHub,
			AttachmentSaver: attachSaver,
		}); err == nil {
			shareInboxHandler = si
		} else {
			logger.Warn("failed to initialize share inbox service", "error", err)
		}
	}

	sessionHandler := options.Sessions
	agentHandler := options.AgentAPI
	if eventHub != nil {
		if closer, ok := options.BrowserHandler.(interface{ CloseSession(context.Context, string) }); ok {
			eventHub.SetSessionCleanup(func(ctx context.Context, aid, sid string) { closer.CloseSession(ctx, aid+"::"+sid) })
		}
	}
	if options.Store != nil {
		if sessionHandler == nil {
			var err error
			sessionHandler, err = sessions.NewHandler(sessions.Options{Store: options.Store, Client: options.DaemonClient, Authorizer: authenticator, Publisher: eventHub, DefaultWorkspace: options.Config.DefaultWorkspace, StateDir: options.StateDir, AttachmentsDir: options.Config.AttachmentsDir, MaxAttachmentSize: maxAttachmentSize, Resolver: resolver, RemoteExecutable: options.RemoteExecutable})
			if err != nil {
				return nil, fmt.Errorf("configure session handler: %w", err)
			}
			if allowlist, ok := sessionHandler.(interface {
				AllowCompletionInApp(agentID, sessionID, turnID, source string) bool
			}); ok {
				notifications.SetCompletionInAppAllowlist(allowlist.AllowCompletionInApp)
			}
			if registrar, ok := sessionHandler.(interface {
				RegisterNativeSession(agentID, nativeID string)
			}); ok && options.NativeSessions != nil {
				options.NativeSessions.SetNativeSessionRegistrar(registrar.RegisterNativeSession)
			}
			if sleeper, ok := sessionHandler.(interface{ RunIdleSleep(context.Context) }); ok && options.Context != nil && options.DaemonClient != nil {
				go sleeper.RunIdleSleep(options.Context)
			}
			if runner, ok := sessionHandler.(interface{ RunQueue(context.Context) }); ok && options.Context != nil && options.DaemonClient != nil {
				go runner.RunQueue(options.Context)
			}
			if scheduler, ok := sessionHandler.(interface{ RunSchedules(context.Context) }); ok && options.Context != nil && options.DaemonClient != nil {
				go scheduler.RunSchedules(options.Context)
			}
			if refresher, ok := sessionHandler.(activityRefresher); ok && options.DaemonClient != nil {
				go reconcileActivityOnStart(refresher, options.Logger)
			}
			if completer, ok := sessionHandler.(interface {
				CompleteViaAgent(context.Context, llmcompat.ChatRequest) (llmcompat.ChatResult, error)
			}); ok && options.DaemonClient != nil {
				llmcompat.SetAgentCompleter(completer.CompleteViaAgent)
			}
			if lister, ok := sessionHandler.(interface {
				ListAgentModels(context.Context, string) ([]string, error)
			}); ok && options.DaemonClient != nil {
				if binder, ok := options.Settings.(interface {
					SetAgentModelsLister(func(context.Context, string) ([]string, error))
				}); ok {
					binder.SetAgentModelsLister(lister.ListAgentModels)
				}
			}
			if submitter, ok := sessionHandler.(interface {
				Submit(context.Context, map[string]any) (map[string]any, error)
			}); ok {
				if binder, ok := options.Settings.(interface {
					SetSessionSubmitter(func(context.Context, map[string]any) (map[string]any, error))
				}); ok {
					binder.SetSessionSubmitter(submitter.Submit)
				}
			}
		}
		if binder, ok := options.Settings.(interface {
			SetEventPublisher(settingsapi.TodoEventPublisher)
		}); ok && eventHub != nil {
			binder.SetEventPublisher(eventHub)
		}
		if recovery, ok := sessionHandler.(interface {
			RecoverDisconnectedSessions(context.Context, string, string) error
		}); ok && options.Context != nil {
			if connections, ok := options.Connections.(interface {
				SetSessionRecovery(context.Context, func(context.Context, string, string) error)
			}); ok {
				connections.SetSessionRecovery(options.Context, recovery.RecoverDisconnectedSessions)
			}
		}
		if agentHandler == nil {
			var commandSubmit func(context.Context, map[string]any) (map[string]any, error)
			if submitter, ok := sessionHandler.(interface {
				Submit(context.Context, map[string]any) (map[string]any, error)
			}); ok {
				commandSubmit = submitter.Submit
			}
			var wakeScheduler func()
			if waker, ok := sessionHandler.(interface{ WakeSchedules() }); ok {
				wakeScheduler = waker.WakeSchedules
			}
			var browserInvoke func(context.Context, string, map[string]any) (any, error)
			if invoker, ok := options.BrowserHandler.(interface {
				Invoke(context.Context, string, map[string]any) (any, error)
			}); ok {
				browserInvoke = invoker.Invoke
			}
			var err error
			agentHandler, err = agentapi.NewHandler(agentapi.Options{Context: options.Context, Store: options.Store, Client: options.DaemonClient, Authorizer: authenticator, Publisher: eventHub, EventSub: eventHub, Logger: logger, DefaultWorkspace: options.Config.DefaultWorkspace, FileResolver: resolver, RemoteExecutable: options.RemoteExecutable, BrowserInvoke: browserInvoke, CommandSubmit: commandSubmit, WakeScheduler: wakeScheduler})
			if err != nil {
				return nil, fmt.Errorf("configure agent handler: %w", err)
			}
		}
	}

	var checkpointsHandler http.Handler
	var searchHandler http.Handler
	if options.Store != nil {
		_, _ = options.Store.HealSleptErrorSessions(context.Background())
		checkpointsHandler = checkpoints.NewService(checkpoints.Options{
			Store:      options.Store,
			Authorizer: authenticator,
			Resolver:   resolver,
			Publisher:  eventHub,
			Subscriber: eventHub,
		})
		searchHandler = search.NewHandler(search.Options{
			Store:      options.Store,
			Authorizer: authenticator,
		})
	}

	backupsHandler := options.Backups
	if backupsHandler == nil && options.Store != nil {
		agentRestarter, _ := options.Connections.(backups.AgentRestarter)
		defaultDestDir := ""
		if options.Config.DatabasePath != "" {
			if absDB, absErr := filepath.Abs(options.Config.DatabasePath); absErr == nil {
				defaultDestDir = filepath.Join(filepath.Dir(absDB), "backups")
			}
		}
		if defaultDestDir == "" {
			if home, homeErr := os.UserHomeDir(); homeErr == nil && home != "" {
				defaultDestDir = filepath.Join(home, "AstrorderBackups")
			}
		}
		backupSvc := backups.NewService(backups.Options{
			Store:                 options.Store,
			Authorizer:            authenticator,
			Resolver:              resolver,
			Opener:                files.NativeOpener{},
			AgentRestarter:        agentRestarter,
			DefaultWorkspace:      options.Config.DefaultWorkspace,
			DefaultDestinationDir: defaultDestDir,
			Logger:                logger,
		})
		if options.Context != nil {
			go backupSvc.RunScheduler(options.Context)
		}
		backupsHandler = backupSvc
	}

	integrationsHandler := options.Integrations
	if integrationsHandler == nil && options.Store != nil {
		integrationsHandler = integrations.NewHandler(integrations.Options{
			Store:      options.Store,
			Authorizer: authenticator,
		})
	}

	dbxAuditDir := ""
	if options.Config.DatabasePath != "" {
		if absDB, absErr := filepath.Abs(options.Config.DatabasePath); absErr == nil {
			dbxAuditDir = filepath.Dir(absDB)
		}
	}

	pluginGate := NewPluginGate(options.Store, defaultPluginGateCacheTTL)

	dbxHandler := options.DbxPlugin
	if dbxHandler == nil {
		dbxHandler = dbxplugin.NewHandler(dbxplugin.Options{
			Store:         options.Store,
			Authorizer:    authenticator,
			IsEnabled:     func(ctx context.Context) bool { return pluginGate.IsEnabled(ctx, PluginDBXViewer) },
			BrowserSecret: options.Config.BrowserSecret,
			AuditDir:      dbxAuditDir,
			Logger:        logger,
		})
	}

	officeHandler := options.Office
	if officeHandler == nil {
		officeHandler = office.NewHandler(office.Options{
			Store:      options.Store,
			Authorizer: authenticator,
			Resolver:   resolver,
		})
	}

	meetingsHandler := options.Meetings
	if meetingsHandler == nil {
		var mtgSubmit func(context.Context, map[string]any) (map[string]any, error)
		if submitter, ok := sessionHandler.(interface {
			Submit(context.Context, map[string]any) (map[string]any, error)
		}); ok {
			mtgSubmit = submitter.Submit
		}
		meetingsHandler = meetings.NewHandler(meetings.Options{
			Store:         options.Store,
			Authorizer:    authenticator,
			EventPub:      eventHub,
			SessionSubmit: mtgSubmit,
			MindCapsule: func(ctx context.Context, projectKey, title string) string {
				if strings.TrimSpace(projectKey) == "" {
					return ""
				}
				if res, ok := noosphere.BuildInjectionCapsuleForStoreProject(ctx, options.Store, projectKey, projectKey, "", title, 1800); ok {
					return res.Text
				}
				return ""
			},
			Logger: logger,
		})
	}

	digestHandler := options.Digest
	var historyReader digest.SessionHistoryReader
	if reader, ok := sessionHandler.(interface {
		ReadRecentMessages(context.Context, string, string, int) ([]map[string]any, error)
	}); ok {
		historyReader = reader.ReadRecentMessages
	}
	if digestHandler == nil {
		digestHandler = digest.NewHandler(digest.Options{
			Store:         options.Store,
			Authorizer:    authenticator,
			AuditDir:      dbxAuditDir,
			HistoryReader: historyReader,
			TargetFS:      resolver,
			Logger:        logger,
		})
	}

	botsHandler := options.Bots
	if botsHandler == nil && options.Store != nil {
		var spawner bots.SessionSpawner
		if sp, ok := agentHandler.(interface {
			SpawnForBot(context.Context, map[string]any) (map[string]any, error)
		}); ok {
			spawner = func(ctx context.Context, req bots.SpawnRequest) (*bots.SpawnResult, error) {
				payload := map[string]any{
					"operation_id":  req.OperationID,
					"agent_id":      req.AgentID,
					"title":         req.Title,
					"workspace":     req.Workspace,
					"model":         req.Model,
					"provider":      req.Provider,
					"effort":        req.Effort,
					"approval_mode": req.ApprovalMode,
					"prompt":        req.Prompt,
				}
				if req.Caller != nil {
					payload["caller"] = req.Caller
				}
				if len(req.AttachmentIDs) > 0 {
					payload["attachment_ids"] = req.AttachmentIDs
				}
				res, err := sp.SpawnForBot(ctx, payload)
				if err != nil {
					return nil, err
				}
				out := &bots.SpawnResult{}
				if sess, ok := res["session"].(map[string]any); ok {
					out.Session = sess
				}
				if receipt, ok := res["receipt"].(map[string]any); ok {
					out.Receipt = receipt
				}
				if opID, ok := res["operation_id"].(string); ok {
					out.OperationID = opID
				}
				if stage, ok := res["stage"].(string); ok {
					out.Stage = stage
				}
				return out, nil
			}
		}
		var botHistory bots.SessionHistoryReader
		if historyReader != nil {
			botHistory = bots.SessionHistoryReader(historyReader)
		}
		var botSender bots.SessionSender
		if sender, ok := agentHandler.(interface {
			Send(context.Context, string, string) error
		}); ok {
			botSender = func(ctx context.Context, agentID, sessionID, text string) error {
				return sender.Send(ctx, agentID+"::"+sessionID, text)
			}
		}
		botDataDir := ""
		if strings.TrimSpace(options.Config.DatabasePath) != "" {
			botDataDir = filepath.Dir(options.Config.DatabasePath)
		}
		botSvc := bots.NewService(bots.Options{
			Store:         options.Store,
			Authorizer:    authenticator,
			Resolver:      resolver,
			HistoryReader: botHistory,
			Spawner:       spawner,
			Sender:        botSender,
			DataDir:       botDataDir,
		})
		if binder, ok := agentHandler.(interface {
			SetBotCallbacks(func(context.Context) (any, error), func(context.Context, map[string]any) (any, error))
		}); ok {
			binder.SetBotCallbacks(
				func(ctx context.Context) (any, error) {
					return botSvc.ListForAgentAPI(ctx)
				},
				func(ctx context.Context, payload map[string]any) (any, error) {
					req := bots.InvokeRequest{}
					req.Bot, _ = payload["bot"].(string)
					req.OperationID, _ = payload["operation_id"].(string)
					req.Title, _ = payload["title"].(string)
					req.Prompt, _ = payload["prompt"].(string)
					req.CallerSessionKey, _ = payload["caller_session_key"].(string)
					req.CallerWorkspace, _ = payload["caller_workspace"].(string)
					req.CallerConnectionID, _ = payload["caller_connection_id"].(string)
					req.AgentID, _ = payload["agent_id"].(string)
					req.Model, _ = payload["model"].(string)
					req.Provider, _ = payload["provider"].(string)
					req.Effort, _ = payload["effort"].(string)
					req.ApprovalMode, _ = payload["approval_mode"].(string)
					if nc, ok := payload["notify_caller"].(bool); ok {
						req.NotifyCaller = &nc
					}
					if caller, ok := payload["caller"].(map[string]any); ok {
						req.Caller = caller
					}
					switch rawAttach := payload["attach_paths"].(type) {
					case []any:
						for _, item := range rawAttach {
							if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
								req.AttachPaths = append(req.AttachPaths, strings.TrimSpace(s))
							}
						}
					case []string:
						for _, s := range rawAttach {
							if strings.TrimSpace(s) != "" {
								req.AttachPaths = append(req.AttachPaths, strings.TrimSpace(s))
							}
						}
					case string:
						for _, part := range strings.Split(rawAttach, ",") {
							if strings.TrimSpace(part) != "" {
								req.AttachPaths = append(req.AttachPaths, strings.TrimSpace(part))
							}
						}
					}
					return botSvc.Invoke(ctx, req)
				},
			)
		}
		botsHandler = botSvc
		if archiver, ok := sessionHandler.(interface {
			SetBotAutoArchiveProvider(sessions.BotAutoArchiveProvider)
			RunBotAutoArchive(context.Context)
		}); ok {
			archiver.SetBotAutoArchiveProvider(func(ctx context.Context) ([]sessions.BotAutoArchiveTarget, error) {
				profiles, err := botSvc.ListProfiles(ctx)
				if err != nil {
					return nil, err
				}
				targets := make([]sessions.BotAutoArchiveTarget, 0, len(profiles))
				for _, p := range profiles {
					targets = append(targets, sessions.BotAutoArchiveTarget{
						BotID:           p.ID,
						Slug:            p.Slug,
						Name:            p.Name,
						Workspace:       p.Workspace,
						ConnectionID:    p.ConnectionID,
						AutoArchiveDays: p.EffectiveAutoArchiveDays(),
					})
				}
				return targets, nil
			})
			if options.Context != nil {
				go archiver.RunBotAutoArchive(options.Context)
			}
		}
	}

	secretsHandler := options.Secrets
	if secretsHandler == nil && options.Store != nil {
		secretsDataDir := ""
		if strings.TrimSpace(options.Config.DatabasePath) != "" {
			secretsDataDir = filepath.Dir(options.Config.DatabasePath)
		}
		var botLookup secrets.BotLookup
		if botSvc, ok := botsHandler.(*bots.Service); ok && botSvc != nil {
			botLookup = func(ctx context.Context) ([]secrets.BotRef, error) {
				profiles, err := botSvc.ListProfiles(ctx)
				if err != nil {
					return nil, err
				}
				refs := make([]secrets.BotRef, 0, len(profiles))
				for _, p := range profiles {
					bindings := make([]secrets.BotBinding, 0, len(p.SecretBindings))
					for _, b := range p.SecretBindings {
						bindings = append(bindings, secrets.BotBinding{
							SecretID:     b.SecretID,
							Alias:        b.Alias,
							AllowEnvExec: b.AllowEnvExec,
							EnvMap:       b.EnvMap,
						})
					}
					refs = append(refs, secrets.BotRef{
						ID:             p.ID,
						Slug:           p.Slug,
						Name:           p.Name,
						Workspace:      p.Workspace,
						ConnectionID:   p.ConnectionID,
						SecretBindings: bindings,
					})
				}
				return refs, nil
			}
		}
		localHostBase := normalizeLoopbackHostBaseURL(options.HostBaseURL, options.Config.Listen)
		secretSvc := secrets.NewService(secrets.Options{
			DataDir:      secretsDataDir,
			Authorizer:   authenticator,
			BotLookup:    botLookup,
			LocalBaseURL: func() string { return localHostBase },
		})
		if binder, ok := agentHandler.(interface{ SetSecretBroker(agentapi.SecretBroker) }); ok {
			binder.SetSecretBroker(secretSvc)
		}
		if binder, ok := options.BrowserHandler.(interface{ SetSecretValueProvider(func() map[string]string) }); ok {
			binder.SetSecretValueProvider(secretSvc.CollectSensitiveValues)
		}
		secretsHandler = secretSvc
	}

	pluginMgr := options.PluginHost
	ownsPluginHost := false
	if pluginMgr == nil && options.Store != nil {
		pluginsDir := ""
		legacyPluginsDir := ""
		if dbxAuditDir != "" {
			legacyPluginsDir = filepath.Join(dbxAuditDir, "plugins")
			pluginsDir = filepath.Join(legacyPluginsDir, "external")
		}
		pluginMgr = pluginhost.NewManager(pluginhost.Options{
			Store:              options.Store,
			Authorizer:         authenticator,
			Resolver:           resolver,
			PluginsDir:         pluginsDir,
			OfficialPluginsDir: strings.TrimSpace(options.OfficialPluginsDir),
			LegacyPluginsDir:   legacyPluginsDir,
			HostBaseURL:        normalizeLoopbackHostBaseURL(options.HostBaseURL, options.Config.Listen),
			Logger:             logger,
		})
		ownsPluginHost = true
	}
	var pluginCloser *pluginHostCloser
	var imBridgeSvc *imbridge.Service
	if pluginMgr != nil {
		if secretSvc, ok := secretsHandler.(*secrets.Service); ok && secretSvc != nil {
			secretSvc.SetPluginProviderBridge(
				func(ctx context.Context) []secrets.ProviderSpec {
					raw := pluginMgr.ListEnabledSecretProviders(ctx)
					out := make([]secrets.ProviderSpec, 0, len(raw))
					for _, item := range raw {
						fields := make([]secrets.ProviderFieldSpec, 0, len(item.Fields))
						for _, f := range item.Fields {
							fields = append(fields, secrets.ProviderFieldSpec{
								Key:         f.Key,
								Label:       f.Label,
								Sensitive:   f.Sensitive,
								EnvName:     f.EnvName,
								Required:    f.Required,
								Placeholder: f.Placeholder,
							})
						}
						hints := make([]secrets.ProviderErrorHint, 0, len(item.ErrorHints))
						for _, eh := range item.ErrorHints {
							hints = append(hints, secrets.ProviderErrorHint{
								Match: eh.Match,
								Hint:  eh.Hint,
							})
						}
						var tok *secrets.TokenExchangeConfig
						if item.TokenExchange != nil {
							tok = &secrets.TokenExchangeConfig{
								URL:           item.TokenExchange.URL,
								Method:        item.TokenExchange.Method,
								ContentType:   item.TokenExchange.ContentType,
								Headers:       item.TokenExchange.Headers,
								BodyTemplate:  item.TokenExchange.BodyTemplate,
								TokenPath:     item.TokenExchange.TokenPath,
								ExpiresInPath: item.TokenExchange.ExpiresInPath,
								InjectIn:      item.TokenExchange.InjectIn,
								InjectName:    item.TokenExchange.InjectName,
							}
						}
						out = append(out, secrets.ProviderSpec{
							ID:                  item.ID,
							PluginID:            item.PluginID,
							PluginName:          item.PluginName,
							Name:                item.Name,
							Description:         item.Description,
							Icon:                item.Icon,
							DefaultSlug:         item.DefaultSlug,
							DefaultAllowedHosts: append([]string(nil), item.DefaultAllowedHosts...),
							Fields:              fields,
							TokenExchange:       tok,
							TestEndpoint:        item.TestEndpoint,
							ErrorHints:          hints,
							UsageExamples:       item.UsageExamples,
						})
					}
					return out
				},
				func(ctx context.Context, pluginID, endpoint string, payload map[string]any) (map[string]any, error) {
					return pluginMgr.InvokeSecretTest(ctx, pluginID, endpoint, payload)
				},
			)
		}
		pluginMgr.SetOnChange(func(ev pluginhost.ExtensionChangeEvent) {
			pluginGate.Invalidate()
			publishExtensionChange(eventHub, ev)
		})
		pluginCloser = newPluginHostCloser(pluginMgr, logger)
		if ownsPluginHost && options.Context != nil {
			go func() {
				<-options.Context.Done()
				closeCtx, cancel := context.WithTimeout(context.Background(), pluginShutdownTimeout)
				defer cancel()
				_ = pluginCloser.Close(closeCtx)
			}()
		}
	}

	gitlabHandler := options.GitLab
	if gitlabHandler == nil && options.Store != nil {
		gitlabSvc := gitlabci.NewService(gitlabci.Options{
			Store:      options.Store,
			Authorizer: authenticator,
			Resolver:   resolver,
			EventPub:   eventHub,
			IsEnabled:  func(ctx context.Context) bool { return pluginGate.IsEnabled(ctx, PluginGitLabCI) },
			Context:    options.Context,
		})
		if n, ok := agentHandler.(gitlabci.SessionNotifier); ok {
			gitlabSvc.SetSessionNotifier(n)
		}
		if pluginMgr != nil {
			if regErr := pluginMgr.RegisterBuiltin(gitlabSvc); regErr != nil {
				logger.Warn("failed to register gitlab builtin plugin", "error", regErr)
			}
		} else {
			bindGitLabCallbacks(agentHandler, gitlabSvc)
		}
		gitlabHandler = gitlabSvc
	} else if pluginMgr != nil {
		if bp, ok := gitlabHandler.(pluginhost.BuiltinPlugin); ok {
			_ = pluginMgr.RegisterBuiltin(bp)
		}
	}

	var desktopControlSvc *desktopcontrol.Service
	var webSentinelSvc *websentinel.Service
	var bastionSSHSvc *bastionssh.Service
	if pluginMgr != nil {
		desktopSvc := desktopcontrol.NewService(desktopcontrol.Options{
			ReadConfig: func(ctx context.Context) (map[string]any, error) {
				cfgView, err := pluginMgr.GetConfig(ctx, desktopcontrol.PluginID)
				if err != nil {
					return nil, err
				}
				return cfgView.Values, nil
			},
			Store:          options.Store,
			EventPublisher: eventHub,
			ShouldYield: func(ctx context.Context) bool {
				return pluginGate.IsNoosphereAvatarEnabled(ctx)
			},
			Logger: logger,
		})
		desktopControlSvc = desktopSvc
		if regErr := pluginMgr.RegisterBuiltin(desktopSvc); regErr != nil {
			logger.Warn("failed to register desktop-control builtin plugin", "error", regErr)
		}

		colabSvc := colab.NewService(colab.Options{
			Store:          options.Store,
			Authorizer:     authenticator,
			IsEnabled:      func(ctx context.Context) bool { return pluginGate.IsEnabled(ctx, PluginColabCompute) },
			Resolver:       resolver,
			EventPublisher: eventHub,
			Context:        options.Context,
		})
		if n, ok := agentHandler.(colab.SessionNotifier); ok {
			colabSvc.SetSessionNotifier(n)
		}
		if botSvc, ok := botsHandler.(*bots.Service); ok {
			colabSvc.SetBotDispatcher(&colabBotDispatcherAdapter{bots: botSvc})
		}
		if regErr := pluginMgr.RegisterBuiltin(colabSvc); regErr != nil {
			logger.Warn("failed to register colab-compute builtin plugin", "error", regErr)
		}

		var imSubmit imbridge.SessionSubmitter
		if submitter, ok := sessionHandler.(interface {
			Submit(context.Context, map[string]any) (map[string]any, error)
		}); ok {
			imSubmit = submitter.Submit
		}
		var imHistory imbridge.SessionHistoryReader
		if historyReader != nil {
			imHistory = imbridge.SessionHistoryReader(historyReader)
		}
		var imBotDisp imbridge.BotDispatcher
		if botSvc, ok := botsHandler.(*bots.Service); ok {
			imBotDisp = &imBridgeBotDispatcherAdapter{bots: botSvc}
		}
		imSvc := imbridge.NewService(imbridge.Options{
			Store:          options.Store,
			Resolver:       resolver,
			AttachmentsDir: options.Config.AttachmentsDir,
			SessionSubmit:  imSubmit,
			HistoryReader:  imHistory,
			BotDispatcher:  imBotDisp,
			EventSub:       eventHub,
			EventPub:       eventHub,
			Logger:         logger,
			Context:        options.Context,
		})
		imBridgeSvc = imSvc
		notifications.SetInAppSuppressor(func(agentID, sessionID, kind, turnID, _ string) bool {
			if kind != "task_completed" && kind != "task_failed" {
				return false
			}
			return imSvc.HasPendingIMReply(agentID, sessionID, turnID)
		})
		if regErr := pluginMgr.RegisterBuiltin(imSvc); regErr != nil {
			logger.Warn("failed to register im-bridge builtin plugin", "error", regErr)
		}
		if options.Context != nil && options.Store != nil {
			var extraDue func(context.Context, time.Time) []settingsapi.OfficeTodoItem
			if claimer, ok := meetingsHandler.(interface {
				ClaimDueActionItemReminders(context.Context, time.Time) []settingsapi.OfficeTodoItem
			}); ok {
				extraDue = claimer.ClaimDueActionItemReminders
			}
			settingsapi.StartTodoReminderLoop(options.Context, settingsapi.TodoReminderOptions{
				Store:         options.Store,
				EventPub:      eventHub,
				ExtraDueItems: extraDue,
				SendIM: func(ctx context.Context, channel, target, text string) error {
					if pluginGate != nil && !pluginGate.IsEnabled(ctx, PluginIMBridge) {
						return imbridge.ErrDisabled
					}
					_, sendErr := imSvc.Send(ctx, imbridge.SendRequest{
						Channel:     channel,
						Target:      target,
						Kind:        imbridge.SendKindText,
						Text:        text,
						QueueOnMiss: true,
					})
					return sendErr
				},
				Logger: logger,
			})
		}

		var wsSpawner websentinel.SessionSpawner
		if sp, ok := agentHandler.(interface {
			SpawnForBot(context.Context, map[string]any) (map[string]any, error)
		}); ok {
			wsSpawner = func(ctx context.Context, req websentinel.SpawnSessionRequest) (*websentinel.SpawnSessionResult, error) {
				res, err := sp.SpawnForBot(ctx, map[string]any{
					"operation_id": req.OperationID,
					"agent_id":     req.AgentID,
					"title":        req.Title,
					"workspace":    req.Workspace,
					"prompt":       req.Prompt,
				})
				if err != nil {
					return nil, err
				}
				var sid, aid, ws string
				if sess, ok := res["session"].(map[string]any); ok {
					sid, _ = sess["id"].(string)
					aid, _ = sess["agent_id"].(string)
					ws, _ = sess["workspace"].(string)
				}
				sKey := ""
				if aid != "" && sid != "" {
					sKey = aid + "::" + sid
				}
				return &websentinel.SpawnSessionResult{
					SessionID:  sid,
					AgentID:    aid,
					SessionKey: sKey,
					Workspace:  ws,
				}, nil
			}
		}
		var wsAttachSaver websentinel.AttachmentSaver
		if ah, ok := attachHandler.(interface {
			SaveBytes(context.Context, string, string, []byte) (map[string]any, error)
		}); ok {
			wsAttachSaver = ah.SaveBytes
		}
		var wsBotDisp websentinel.BotDispatcher
		var wsBotCtrl websentinel.PluginBotController
		if botSvc, ok := botsHandler.(*bots.Service); ok {
			wsBotDisp = &webSentinelBotDispatcherAdapter{bots: botSvc}
			wsBotCtrl = &webSentinelBotControllerAdapter{bots: botSvc, mgr: pluginMgr}
		}
		webSentinelSvc = websentinel.NewService(websentinel.Options{
			Store:           options.Store,
			SessionSubmit:   websentinel.SessionSubmitter(imSubmit),
			SessionSpawner:  wsSpawner,
			AttachmentSaver: wsAttachSaver,
			EventPub:        eventHub,
			IM:              imSvc,
			BotDispatcher:   wsBotDisp,
			BotController:   wsBotCtrl,
			TodoCreator: func(ctx context.Context, item settingsapi.OfficeTodoItem) (settingsapi.OfficeTodoItem, error) {
				return settingsapi.CreateTodo(ctx, options.Store, item)
			},
			DefaultWorkspace: options.Config.DefaultWorkspace,
			ServerURL:        normalizeLoopbackHostBaseURL(options.HostBaseURL, options.Config.Listen),
			Logger:           logger,
		})
		if regErr := pluginMgr.RegisterBuiltin(webSentinelSvc); regErr != nil {
			logger.Warn("failed to register web-sentinel builtin plugin", "error", regErr)
		}

		bastionPluginRoot := ""
		if officialDir := strings.TrimSpace(options.OfficialPluginsDir); officialDir != "" {
			bastionPluginRoot = filepath.Join(officialDir, bastionssh.PluginID)
		} else if exePath, exeErr := os.Executable(); exeErr == nil {
			bastionPluginRoot = filepath.Join(filepath.Dir(exePath), "..", "plugins", "official", bastionssh.PluginID)
		}
		bastionBridgeExe := ""
		bastionXshellScript := ""
		bastionSecureCRTScript := ""
		if bastionPluginRoot != "" {
			bastionBridgeExe = filepath.Join(bastionPluginRoot, "bin", "putty.exe")
			bastionXshellScript = filepath.Join(bastionPluginRoot, "scripts", "astrorder-xshell-bridge.js")
			bastionSecureCRTScript = filepath.Join(bastionPluginRoot, "scripts", "astrorder-securecrt-bridge.py")
		}
		bastionSSHSvc = bastionssh.NewService(bastionssh.Options{
			Store:               options.Store,
			DataDir:             dbxAuditDir,
			ServerURL:           normalizeLoopbackHostBaseURL(options.HostBaseURL, options.Config.Listen),
			BridgeExePath:       bastionBridgeExe,
			EnsureBridgeExe:     options.EnsureBastionPutty,
			XshellScriptPath:    bastionXshellScript,
			SecureCRTScriptPath: bastionSecureCRTScript,
			EventPub:            eventHub,
			WSAuthorizer:        authenticator,
			IsEnabled: func(ctx context.Context) bool {
				return pluginGate.IsEnabled(ctx, bastionssh.PluginID)
			},
			ActiveChatSession: func() (string, string, string, time.Time) {
				viewer, ok := sessionHandler.(interface {
					ActiveViewingSession() (string, string, time.Time)
				})
				if !ok {
					return "", "", "", time.Time{}
				}
				aid, sid, at := viewer.ActiveViewingSession()
				if sid == "" {
					return "", "", "", time.Time{}
				}
				title := ""
				if options.Store != nil {
					qctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
					if row, err := options.Store.GetSession(qctx, aid, sid); err == nil && row != nil {
						if rawTitle, ok := row["title"].(string); ok {
							title = strings.TrimSpace(rawTitle)
						}
					}
					cancel()
				}
				return aid, sid, title, at
			},
			Logger: logger,
		})
		if regErr := pluginMgr.RegisterBuiltin(bastionSSHSvc); regErr != nil {
			logger.Warn("failed to register bastion-ssh builtin plugin", "error", regErr)
		}
		if options.Context != nil {
			go func() {
				<-options.Context.Done()
				bastionSSHSvc.Close()
			}()
		}
	}

	var pluginHostHandler http.Handler
	if pluginMgr != nil {
		bindPluginHost(options.Context, pluginMgr, agentHandler, options.Capabilities)
		bindPluginMCPGateway(options.Context, pluginMgr, options.MCPGateway)
		if botSvc, ok := botsHandler.(*bots.Service); ok {
			bindPluginBots(options.Context, pluginMgr, botSvc)
		}
		pluginHostHandler = pluginMgr
	}

	learningHandler := options.Learning
	if learningHandler == nil && options.Store != nil {
		var botMgr learning.BotManager
		if bm, ok := botsHandler.(learning.BotManager); ok {
			botMgr = bm
		}
		var failureSignals learning.ExternalFailureSignalProvider
		if pluginMgr != nil {
			failureSignals = &pluginHostFailureSignalsAdapter{mgr: pluginMgr}
		}
		var wakeSched func()
		if waker, ok := sessionHandler.(interface{ WakeSchedules() }); ok {
			wakeSched = waker.WakeSchedules
		}
		var learnHistory learning.SessionHistoryReader
		if historyReader != nil {
			learnHistory = learning.SessionHistoryReader(historyReader)
		}
		learningSvc := learning.NewService(learning.Options{
			Store:            options.Store,
			Authorizer:       authenticator,
			Resolver:         resolver,
			Publisher:        eventHub,
			HistoryReader:    learnHistory,
			Bots:             botMgr,
			FailureSignals:   failureSignals,
			WakeSchedules:    wakeSched,
			DefaultWorkspace: options.Config.DefaultWorkspace,
			Logger:           logger,
		})
		bindLearningCallbacks(agentHandler, learningSvc)
		if options.Context != nil {
			go learningSvc.RunScheduler(options.Context)
		}
		learningHandler = learningSvc
	}

	telemetryHandler := options.Telemetry
	if telemetryHandler == nil {
		telemetryDir := ""
		if dbxAuditDir != "" {
			telemetryDir = filepath.Join(dbxAuditDir, "telemetry")
		}
		telemetryHandler = telemetry.NewHandler(telemetry.Options{
			Authorizer:   authenticator,
			TelemetryDir: telemetryDir,
			Logger:       logger,
		})
	}

	var workspaceWatchSvc *workspacewatch.Service
	if options.Store != nil {
		var watchSubmit workspacewatch.SessionSubmitter
		if submitter, ok := sessionHandler.(interface {
			Submit(context.Context, map[string]any) (map[string]any, error)
		}); ok {
			watchSubmit = submitter.Submit
		}
		workspaceWatchSvc = workspacewatch.NewService(workspacewatch.Options{
			Store:         options.Store,
			Authorizer:    authenticator,
			IsEnabled:     func(ctx context.Context) bool { return pluginGate.IsEnabled(ctx, PluginWorkspaceMonitor) },
			Resolver:      resolver,
			SessionSubmit: watchSubmit,
			EventPub:      eventHub,
			Logger:        logger,
		})
		if binder, ok := agentHandler.(interface {
			SetWorkspaceWatchCallbacks(
				func(context.Context, map[string]any) (any, error),
				func(context.Context, map[string]any) (any, error),
				func(context.Context, map[string]any) (any, error),
			)
		}); ok {
			binder.SetWorkspaceWatchCallbacks(
				func(ctx context.Context, _ map[string]any) (any, error) {
					if pluginGate != nil && !pluginGate.IsEnabled(ctx, PluginWorkspaceMonitor) {
						return nil, agentapi.NewAgentApiError("plugin_disabled", "插件「监控室」已停用（workspace-monitor）")
					}
					rules, defaultSK, events, err := workspaceWatchSvc.List(ctx)
					if err != nil {
						return nil, err
					}
					return map[string]any{
						"ok":                  true,
						"items":               rules,
						"total":               len(rules),
						"default_session_key": defaultSK,
						"recent_events":       events,
					}, nil
				},
				func(ctx context.Context, payload map[string]any) (any, error) {
					if pluginGate != nil && !pluginGate.IsEnabled(ctx, PluginWorkspaceMonitor) {
						return nil, agentapi.NewAgentApiError("plugin_disabled", "插件「监控室」已停用（workspace-monitor）")
					}
					return agentapi.InvokeWorkspaceWatchAdd(ctx, workspaceWatchSvc, payload)
				},
				func(ctx context.Context, payload map[string]any) (any, error) {
					if pluginGate != nil && !pluginGate.IsEnabled(ctx, PluginWorkspaceMonitor) {
						return nil, agentapi.NewAgentApiError("plugin_disabled", "插件「监控室」已停用（workspace-monitor）")
					}
					return agentapi.InvokeWorkspaceWatchRemove(ctx, workspaceWatchSvc, payload)
				},
			)
		}
		if options.Context != nil {
			go workspaceWatchSvc.Run(options.Context)
		}
	}

	var nooMsgReader noosphere.SessionMessageReader
	if historyReader != nil {
		nooMsgReader = noosphere.SessionMessageReader(historyReader)
	}
	nooDataDir := ""
	if options.Config.DatabasePath != "" {
		nooDataDir = filepath.Dir(options.Config.DatabasePath)
	}
	noosphereHandler := noosphere.NewHandler(noosphere.Options{
		Store:         options.Store,
		Resolver:      resolver,
		DataDir:       nooDataDir,
		Authorizer:    authenticator,
		Publisher:     eventHub,
		Subscriber:    eventHub,
		MessageReader: nooMsgReader,
		Logger:        logger,
		IsEnabled: func(ctx context.Context) bool {
			return pluginGate.IsEnabled(ctx, PluginNoosphere)
		},
	})
	if setter, ok := agentHandler.(interface{ SetNoosphereRepository(*noosphere.Repository) }); ok {
		setter.SetNoosphereRepository(noosphereHandler.Repository())
	}
	if runner, ok := sessionHandler.(interface {
		TriggerScheduleNow(context.Context, string) (map[string]any, error)
	}); ok {
		noosphereHandler.SetScheduleRunner(runner.TriggerScheduleNow)
	}
	if mover, ok := sessionHandler.(interface {
		MoveSessionToWorkspace(context.Context, string, string, string) (map[string]any, error)
	}); ok {
		noosphereHandler.SetSessionMover(mover.MoveSessionToWorkspace)
		if agentMover, ok := agentHandler.(interface {
			SetSessionMover(func(context.Context, string, string, string) (map[string]any, error))
		}); ok {
			agentMover.SetSessionMover(mover.MoveSessionToWorkspace)
		}
	}
	if archiver, ok := sessionHandler.(interface {
		ArchiveSession(context.Context, string, string) (map[string]any, bool, error)
		UnarchiveSession(context.Context, string, string) (map[string]any, error)
	}); ok {
		if agentArchiver, ok := agentHandler.(interface {
			SetSessionArchiver(func(context.Context, string, string) (map[string]any, bool, error))
			SetSessionUnarchiver(func(context.Context, string, string) (map[string]any, error))
		}); ok {
			agentArchiver.SetSessionArchiver(archiver.ArchiveSession)
			agentArchiver.SetSessionUnarchiver(archiver.UnarchiveSession)
		}
	}
	if handoffer, ok := sessionHandler.(interface {
		HandoffSession(context.Context, map[string]any) (map[string]any, error)
	}); ok {
		if agentHandoffer, ok := agentHandler.(interface {
			SetSessionHandoff(func(context.Context, map[string]any) (map[string]any, error))
		}); ok {
			agentHandoffer.SetSessionHandoff(handoffer.HandoffSession)
		}
	}

	var conciergeDelegate concierge.SessionDelegator
	if delegator, ok := agentHandler.(interface {
		DelegateForConcierge(context.Context, agentapi.ConciergeDelegateRequest) (agentapi.ConciergeDelegateResult, error)
	}); ok {
		conciergeDelegate = func(ctx context.Context, req concierge.DelegateRequest) (concierge.DelegateResult, error) {
			res, err := delegator.DelegateForConcierge(ctx, agentapi.ConciergeDelegateRequest{
				OperationID:  req.OperationID,
				AgentID:      req.AgentID,
				Project:      req.Project,
				Workspace:    req.Workspace,
				Title:        req.Title,
				Prompt:       req.Prompt,
				RealmID:      req.RealmID,
				ApprovalMode: req.ApprovalMode,
			})
			if err != nil {
				return concierge.DelegateResult{}, err
			}
			return concierge.DelegateResult{
				AgentID:         res.AgentID,
				SessionID:       res.SessionID,
				SessionKey:      res.SessionKey,
				WatchID:         res.WatchID,
				ProjectName:     res.ProjectName,
				Workspace:       res.Workspace,
				AutoRoutedCodex: res.AutoRoutedCodex,
				SensitivityHit:  res.SensitivityHit,
			}, nil
		}
	}
	var conciergeListBots concierge.BotLister
	var conciergeInvokeBot concierge.BotInvoker
	if botSvc, ok := botsHandler.(*bots.Service); ok {
		conciergeListBots = func(ctx context.Context) ([]concierge.BotSummary, error) {
			profiles, err := botSvc.ListProfiles(ctx)
			if err != nil {
				return nil, err
			}
			out := make([]concierge.BotSummary, 0, len(profiles))
			for _, p := range profiles {
				if p.PluginDisabled {
					continue
				}
				out = append(out, concierge.BotSummary{
					ID:          p.ID,
					Name:        p.Name,
					Description: p.Description,
					Workspace:   p.Workspace,
					Tags:        p.Tags,
				})
			}
			return out, nil
		}
		conciergeInvokeBot = func(ctx context.Context, req concierge.BotInvokeRequest) (concierge.BotInvokeResult, error) {
			notify := false
			res, err := botSvc.Invoke(ctx, bots.InvokeRequest{
				Bot:          req.Bot,
				OperationID:  req.OperationID,
				Title:        req.Title,
				Prompt:       req.Prompt,
				NotifyCaller: &notify,
			})
			if err != nil {
				return concierge.BotInvokeResult{}, err
			}
			aid, _ := res.Session["agent_id"].(string)
			sid, _ := res.Session["session_id"].(string)
			if sid == "" {
				sid, _ = res.Session["id"].(string)
			}
			watchID := ""
			if aid != "" && sid != "" {
				if watcher, ok := agentHandler.(interface {
					WatchSessionForConcierge(context.Context, string, string, string) (string, error)
				}); ok {
					watchID, _ = watcher.WatchSessionForConcierge(ctx, aid, sid, req.Title)
				}
			}
			return concierge.BotInvokeResult{
				BotID:      res.Bot.ID,
				BotName:    res.Bot.Name,
				AgentID:    aid,
				SessionID:  sid,
				SessionKey: aid + "::" + sid,
				WatchID:    watchID,
			}, nil
		}
	}
	var conciergeSubmit concierge.SessionSubmitter
	if submitter, ok := sessionHandler.(interface {
		Submit(context.Context, map[string]any) (map[string]any, error)
	}); ok {
		conciergeSubmit = submitter.Submit
		noosphereHandler.SetSelfSubmit(func(ctx context.Context, command map[string]any) (map[string]any, error) {
			return submitter.Submit(sessions.WithComposerOrigin(ctx), command)
		})
	}
	if nativeSelf, ok := sessionHandler.(interface {
		RunSelfAgentTurn(context.Context, sessions.SelfAgentTurnRequest) (sessions.SelfAgentTurnResult, error)
		CloseSelfAgentSession(context.Context, string, string) error
	}); ok {
		noosphereHandler.SetSelfNativeAgent(
			func(ctx context.Context, req noosphere.SelfNativeTurnRequest) (noosphere.SelfNativeTurnResult, error) {
				res, err := nativeSelf.RunSelfAgentTurn(ctx, sessions.SelfAgentTurnRequest{
					AgentID:      req.AgentID,
					SessionID:    req.SessionID,
					Workspace:    req.Workspace,
					Prompt:       req.Prompt,
					Provider:     req.Provider,
					Model:        req.Model,
					Effort:       req.Effort,
					ApprovalMode: req.ApprovalMode,
					AllowWrite:   req.AllowWrite,
				})
				if err != nil {
					return noosphere.SelfNativeTurnResult{}, err
				}
				return noosphere.SelfNativeTurnResult{
					SessionID: res.SessionID,
					Content:   res.Content,
					Model:     res.Model,
					Created:   res.Created,
				}, nil
			},
			nativeSelf.CloseSelfAgentSession,
		)
	}
	var isMeetingSilent func() bool
	var onRouteModeChange func(string)
	if options.AudioService != nil {
		isMeetingSilent = options.AudioService.HasActiveMeetingStream
		onRouteModeChange = func(mode string) {
			_ = options.AudioService.SetBLERemoteRouteMode(mode)
		}
	}
	var conciergeSteward concierge.StewardSender
	if steward, ok := agentHandler.(interface {
		SendToStewardSession(context.Context, agentapi.StewardTurnRequest) (agentapi.StewardTurnResult, error)
	}); ok {
		conciergeSteward = func(ctx context.Context, req concierge.StewardTurnRequest) (concierge.StewardTurnResult, error) {
			res, err := steward.SendToStewardSession(sessions.WithComposerOrigin(ctx), agentapi.StewardTurnRequest{
				OperationID:        req.OperationID,
				ExistingSessionKey: req.ExistingSessionKey,
				ForceNewSession:    req.ForceNewSession,
				ProjectKey:         req.ProjectKey,
				ProjectName:        req.ProjectName,
				Workspace:          req.Workspace,
				AgentID:            req.AgentID,
				Model:              req.Model,
				Provider:           req.Provider,
				Effort:             req.Effort,
				Prompt:             req.Prompt,
				RealmID:            req.RealmID,
				VoiceMode:          req.VoiceMode,
				ApprovalMode:       req.ApprovalMode,
			})
			if err != nil {
				return concierge.StewardTurnResult{}, err
			}
			return concierge.StewardTurnResult{
				AgentID:      res.AgentID,
				SessionID:    res.SessionID,
				SessionKey:   res.SessionKey,
				SessionTitle: res.SessionTitle,
				WatchID:      res.WatchID,
				CreatedNew:   res.CreatedNew,
				Workspace:    res.Workspace,
				ProjectName:  res.ProjectName,
			}, nil
		}
	}
	conciergeHandler := concierge.NewHandler(concierge.Options{
		Context:           options.Context,
		Store:             options.Store,
		Resolver:          resolver,
		Noosphere:         noosphereHandler.Repository(),
		Authorizer:        authenticator,
		Publisher:         eventHub,
		Delegate:          conciergeDelegate,
		SendToSteward:     conciergeSteward,
		ListBots:          conciergeListBots,
		InvokeBot:         conciergeInvokeBot,
		SessionSubmit:     conciergeSubmit,
		IsMeetingSilent:   isMeetingSilent,
		OnRouteModeChange: onRouteModeChange,
		Logger:            logger,
	})
	noosphereHandler.SetSelfVoiceActive(func() bool {
		return options.AudioService.HasActiveLocalStream() || conciergeHandler.Service().VoiceActive()
	})
	noosphereHandler.SetOnProactiveNotice(func(ctx context.Context, kind, title, summary, detail string, pack *noosphere.PreFlightPack) {
		if !pluginGate.IsNoosphereAvatarEnabled(ctx) {
			return
		}
		conciergeHandler.Service().PushProactiveNotice(ctx, kind, title, summary, detail, pack)
	})
	var nooIMSender noosphere.IMBridgeSender
	if imBridgeSvc != nil {
		nooIMSender = func(ctx context.Context, channel, text string) (string, error) {
			if pluginGate != nil && !pluginGate.IsEnabled(ctx, imbridge.PluginID) {
				return "", imbridge.ErrDisabled
			}
			res, err := imBridgeSvc.Send(ctx, imbridge.SendRequest{
				Channel:               channel,
				Kind:                  imbridge.SendKindText,
				Text:                  text,
				QueueOnMiss:           true,
				ProactiveNotification: true,
			})
			if err != nil {
				return "", err
			}
			if res != nil && res.Queued {
				return "已入队等待 IM 通道重连", nil
			}
			if res != nil && len(res.Deliveries) > 0 {
				return fmt.Sprintf("已送达 %d 个通道", len(res.Deliveries)), nil
			}
			return "已发送", nil
		}
		noosphereHandler.SetIMBridgeSender(nooIMSender)
	}
	var nooWarRoomDelegator noosphere.WarRoomDelegator
	if conciergeDelegate != nil {
		nooWarRoomDelegator = func(ctx context.Context, title, prompt, realmID string) (string, string, error) {
			res, err := conciergeDelegate(ctx, concierge.DelegateRequest{
				Title:   title,
				Prompt:  prompt,
				RealmID: realmID,
			})
			if err != nil {
				return "", "", err
			}
			return res.SessionKey, res.AgentID, nil
		}
		noosphereHandler.SetWarRoomDelegator(nooWarRoomDelegator)
	}
	if bridgeSetter, ok := agentHandler.(interface {
		SetNoosphereBridges(*http.Client, noosphere.IMBridgeSender, noosphere.WarRoomDelegator)
	}); ok {
		bridgeSetter.SetNoosphereBridges(nil, nooIMSender, nooWarRoomDelegator)
	}
	if reloadSetter, ok := agentHandler.(interface {
		SetOnConciergeSettingsUpdated(func(context.Context))
	}); ok {
		reloadSetter.SetOnConciergeSettingsUpdated(conciergeHandler.Service().ReloadSettings)
	}
	registerNoosphereConnectors(noosphereHandler, noosphereConnectorDeps{
		Store:             options.Store,
		NoosphereRepo:     noosphereHandler.Repository(),
		PluginGate:        pluginGate,
		WebSentinel:       webSentinelSvc,
		IMBridge:          imBridgeSvc,
		BastionSSH:        bastionSSHSvc,
		WorkspaceWatch:    workspaceWatchSvc,
		GitLab:            gitlabHandler,
		Learning:          learningHandler,
		Meetings:          meetingsHandler,
		ConciergeDelegate: conciergeDelegate,
		EventPub:          eventHub,
		Logger:            logger,
	})
	noosphereHandler.SetFlagshipEvaluator(newNoosphereFlagshipEvaluator(options.Store, noosphereHandler.Repository(), nil, logger))
	if options.Context != nil && options.Store != nil {
		noosphereHandler.Start(options.Context)
	}
	if desktopControlSvc != nil && conciergeHandler != nil && conciergeHandler.Service() != nil {
		conciergeSvc := conciergeHandler.Service()
		conciergeSvc.SetDesktopInvoker(desktopControlSvc)
		conciergeSvc.SetOnAvatarDisplayChange(func(mode string) {
			desktopControlSvc.NotifyExplicitOverlayMode(mode)
		})
		desktopControlSvc.SetAvatarDisplayController(
			func(ctx context.Context, mode, corner string, keepVoice *bool, reason string) (map[string]any, error) {
				st, err := conciergeSvc.SetAvatarDisplayMode(ctx, concierge.AvatarDisplayRequest{
					Mode:      mode,
					Corner:    corner,
					KeepVoice: keepVoice,
					Reason:    reason,
					Source:    "agent",
				})
				if err != nil {
					return nil, err
				}
				return map[string]any{
					"ok":         true,
					"mode":       st.Mode,
					"corner":     st.Corner,
					"keep_voice": st.KeepVoice,
					"reason":     st.Reason,
					"seq":        st.Seq,
					"updated_at": st.UpdatedAt,
				}, nil
			},
			conciergeSvc.IsStewardBusy,
		)
	}
	if binder, ok := agentHandler.(interface {
		SetOnSelfWatchCompleted(func(context.Context, agentapi.SessionWatch))
	}); ok && noosphereHandler != nil {
		binder.SetOnSelfWatchCompleted(func(ctx context.Context, rec agentapi.SessionWatch) {
			noosphereHandler.OnSelfChildCompleted(ctx, rec.ChildKey, rec.ChildTitle, rec.State, rec.ReplySummary)
		})
	}
	if binder, ok := agentHandler.(interface {
		SetOnConciergeWatchCompleted(func(context.Context, agentapi.SessionWatch))
	}); ok {
		binder.SetOnConciergeWatchCompleted(func(ctx context.Context, rec agentapi.SessionWatch) {
			conciergeHandler.Service().OnWatchCompleted(ctx, concierge.WatchCompletion{
				WatchID:        rec.ID,
				ParentKey:      rec.ParentKey,
				State:          rec.State,
				ChildKey:       rec.ChildKey,
				ChildAgentID:   rec.ChildAgentID,
				ChildSessionID: rec.ChildSessionID,
				ChildTitle:     rec.ChildTitle,
				FinalStatus:    rec.FinalStatus,
				ReplySummary:   rec.ReplySummary,
			})
			if desktopControlSvc != nil && rec.ParentKey == concierge.ParentKeySteward {
				desktopControlSvc.ReleaseOverlayYieldNow(ctx, "turn_completed")
			}
		})
	}
	if binder, ok := agentHandler.(interface {
		SetOnConciergeWatchProgress(func(context.Context, agentapi.SessionWatchActivity))
	}); ok {
		binder.SetOnConciergeWatchProgress(func(ctx context.Context, act agentapi.SessionWatchActivity) {
			conciergeHandler.Service().OnWatchProgress(ctx, concierge.WatchActivity{
				TurnID:         act.TurnID,
				WatchID:        act.WatchID,
				ParentKey:      act.ParentKey,
				ChildKey:       act.ChildKey,
				ChildAgentID:   act.ChildAgentID,
				ChildSessionID: act.ChildSessionID,
				ActivityID:     act.ActivityID,
				Kind:           act.Kind,
				ToolName:       act.ToolName,
				Status:         act.Status,
				Title:          act.Title,
				Summary:        act.Summary,
				Command:        act.Command,
				Path:           act.Path,
				Query:          act.Query,
				URL:            act.URL,
				SubagentRole:   act.SubagentRole,
				Timestamp:      act.Timestamp,
			})
		})
	}
	if options.AudioService != nil {
		options.AudioService.SetRemoteVoiceHook(func(state string, payload map[string]any) bool {
			if !pluginGate.IsNoosphereAvatarEnabled(context.Background()) {
				return false
			}
			return conciergeHandler.Service().HandleRemoteVoiceEvent(state, payload)
		})
		options.AudioService.SetMeetingWhisperHook(func(ctx context.Context, meetingID, speaker, text string, seconds int) []map[string]any {
			whispers := noosphereHandler.EvaluateMeetingWhisper(ctx, meetingID, speaker, text, seconds)
			if len(whispers) == 0 {
				return nil
			}
			raw, err := json.Marshal(whispers)
			if err != nil {
				return nil
			}
			var out []map[string]any
			if json.Unmarshal(raw, &out) != nil {
				return nil
			}
			return out
		})
		if options.Store != nil {
			options.AudioService.SetNativeRecordingPersistHook(func(ctx context.Context, st audio.NativeRecordingStatus, _ bool) error {
				if len(st.Segments) == 0 {
					return nil
				}
				segs := make([]meetings.MeetingTranscriptSegment, 0, len(st.Segments))
				for _, ls := range st.Segments {
					txt := strings.TrimSpace(ls.Text)
					if txt == "" {
						continue
					}
					sec := int(ls.StartSec)
					if sec < 0 {
						sec = 0
					}
					segs = append(segs, meetings.MeetingTranscriptSegment{
						ID:         ls.ID,
						Seconds:    sec,
						Speaker:    ls.Speaker,
						ClusterID:  ls.ClusterID,
						ProfileID:  ls.ProfileID,
						Track:      ls.Track,
						Text:       txt,
						Kind:       "speech",
						Bookmarked: ls.Bookmarked,
					})
				}
				if len(segs) == 0 {
					return nil
				}
				_, err := meetings.UpsertNativeRecording(ctx, options.Store, meetings.MeetingRecord{
					ID:              st.MeetingID,
					Title:           st.Title,
					MeetingDate:     time.Now().Format("2006-01-02"),
					DurationSeconds: st.ElapsedSeconds,
					Segments:        segs,
				})
				return err
			})
		}
	}

	var liveSessionSubmit func(ctx context.Context, payload map[string]any) (map[string]any, error)
	if conciergeSubmit != nil {
		liveSessionSubmit = func(ctx context.Context, payload map[string]any) (map[string]any, error) {
			return conciergeSubmit(sessions.WithComposerOrigin(ctx), payload)
		}
	}
	var liveWatchSession func(ctx context.Context, agentID, sessionID, title string) (string, error)
	if watcher, ok := agentHandler.(interface {
		WatchSessionForConcierge(context.Context, string, string, string) (string, error)
	}); ok {
		liveWatchSession = watcher.WatchSessionForConcierge
	}
	liveDuplexHandler := live.NewHandler(live.Options{
		Store:          options.Store,
		Authorizer:     authenticator,
		Concierge:      conciergeHandler.Service(),
		DesktopControl: desktopControlSvc,
		Noosphere:      noosphereHandler.Repository(),
		EventHub:       eventHub,
		SessionSubmit:  liveSessionSubmit,
		WatchSession:   liveWatchSession,
		IsPluginActive: func(ctx context.Context) bool {
			return pluginGate == nil || pluginGate.IsNoosphereAvatarEnabled(ctx)
		},
		Logger: logger,
	})
	app := &api{
		draftStore:      options.Store,
		qr:              newQRLogins(),
		config:          options.Config,
		auth:            authenticator,
		desktopShutdown: options.DesktopShutdown,
		logger:          logger,
		eventHub:        eventHub,
		preferences:     prefHandler,
		files:           filesHandler,
		git:             gitHandler,
		attachments:     attachHandler,
		botGroups:       options.BotGroups,
		browser:         options.BrowserHandler,
		modelGateway:    options.ModelGateway,
		settings:        options.Settings,
		capabilities:    options.Capabilities,
		toolchain:       options.Toolchain,
		connections:     options.Connections,
		notifications:   options.Notifications,
		sessions:        sessionHandler,
		agentAPI:        agentHandler,
		checkpoints:     checkpointsHandler,
		search:          searchHandler,
		backups:         backupsHandler,
		integrations:    integrationsHandler,
		dbxPlugin:       dbxHandler,
		office:          officeHandler,
		bots:            botsHandler,
		secrets:         secretsHandler,
		mcpGateway:      options.MCPGateway,
		shareInbox:      shareInboxHandler,
		pluginHost:      pluginHostHandler,
		pluginCloser:    pluginCloser,
		pluginGate:      pluginGate,
		webSentinel:     webSentinelSvc,
		bastionSSH:      bastionSSHSvc,
		gitlab:          gitlabHandler,
		learning:        learningHandler,
		digest:          digestHandler,
		meetings:        meetingsHandler,
		telemetry:       telemetryHandler,
		workspaceWatch:  workspaceWatchSvc,
		noosphere:       noosphereHandler,
		concierge:       conciergeHandler,
		liveDuplex:      liveDuplexHandler,
	}
	if options.BotGroups == nil {
		app.botGroups = nil
	}
	if options.AudioService != nil {
		app.audio = options.AudioService
	}
	if options.DaemonClient != nil {
		app.terminal = &terminal.Relay{Client: options.DaemonClient, Store: options.Store,
			Authorizer: authenticator, DefaultWorkspace: options.Config.DefaultWorkspace}
		var invoke connector.InvokeFunc
		if gateway, ok := agentHandler.(interface {
			Invoke(context.Context, string, map[string]any) (any, error)
		}); ok {
			invoke = gateway.Invoke
		}
		app.connector = &connector.Relay{Client: options.DaemonClient, Store: options.Store, Authorizer: authenticator, Invoke: invoke}
	}
	if options.Config.StaticDir != "" {
		if err := lifecycle.ValidateStaticDir(options.Config.StaticDir); err != nil {
			return nil, fmt.Errorf("invalid static directory: %w", err)
		}
		app.static = newStaticHandler(options.Config.StaticDir)
		if app.static == nil {
			return nil, fmt.Errorf("invalid static directory: %s", options.Config.StaticDir)
		}
		app.static.resolveStudioRobot = options.ResolveStudioRobot
		app.static.prefetchStudioRobots = options.PrefetchStudioRobots
	}
	app.mygoWasm = newMyGoWasmHandler(options.MyGoWasmDir, options.Config.StaticDir)
	var botsCloser interface{ Close(context.Context) error }
	if c, ok := botsHandler.(interface{ Close(context.Context) error }); ok {
		botsCloser = c
	}
	return &closableHTTPHandler{
		Handler:         recoverPanics(logger, accessLog(logger, cors(app.auth, gzipResponses(app)))),
		pluginCloser:    pluginCloser,
		botsCloser:      botsCloser,
		noosphereCloser: noosphereHandler,
		conciergeCloser: conciergeHandler.Service(),
	}, nil
}

type pluginHostCloser struct {
	mgr    *pluginhost.Manager
	logger *slog.Logger
	once   sync.Once
	done   chan struct{}
	mu     sync.Mutex
	err    error
}

func newPluginHostCloser(mgr *pluginhost.Manager, logger *slog.Logger) *pluginHostCloser {
	return &pluginHostCloser{
		mgr:    mgr,
		logger: logger,
		done:   make(chan struct{}),
	}
}

// Close initiates plugin supervisor shutdown once and blocks until shutdown completes
// or ctx/pluginShutdownTimeout expires, preventing exit while plugin processes are still terminating.
func (c *pluginHostCloser) Close(ctx context.Context) error {
	if c == nil || c.mgr == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, pluginShutdownTimeout)
		defer cancel()
	}
	c.once.Do(func() {
		go func() {
			defer close(c.done)
			closeCtx, cancel := context.WithTimeout(context.Background(), pluginShutdownTimeout)
			defer cancel()
			err := c.mgr.CloseContext(closeCtx)
			if err != nil && c.logger != nil {
				c.logger.Warn("plugin supervisor shutdown timed out", "error", err)
			}
			c.mu.Lock()
			c.err = err
			c.mu.Unlock()
		}()
	})
	select {
	case <-c.done:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

type closableHTTPHandler struct {
	http.Handler
	pluginCloser    *pluginHostCloser
	botsCloser      interface{ Close(context.Context) error }
	noosphereCloser interface{ Close(context.Context) error }
	conciergeCloser interface{ Close(context.Context) error }
}

func (h *closableHTTPHandler) Close(ctx context.Context) error {
	if h == nil {
		return nil
	}
	if h.conciergeCloser != nil {
		_ = h.conciergeCloser.Close(ctx)
	}
	if h.noosphereCloser != nil {
		_ = h.noosphereCloser.Close(ctx)
	}
	if h.botsCloser != nil {
		_ = h.botsCloser.Close(ctx)
	}
	if h.pluginCloser == nil {
		return nil
	}
	return h.pluginCloser.Close(ctx)
}

func NewHandler(options Options) http.Handler {
	handler, err := NewHandlerChecked(options)
	if err != nil {
		if options.Logger != nil {
			options.Logger.Error("failed to construct handler", "error", err)
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSONError(w, http.StatusInternalServerError, "Handler initialization failed: "+err.Error())
		})
	}
	return handler
}

func (a *api) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	pathKnown := false
	allowed := make([]string, 0, 3)
	for _, route := range registeredRoutes {
		if route.Path != request.URL.Path {
			continue
		}
		pathKnown = true
		allowed = append(allowed, route.Method)
		if route.Method == request.Method {
			route.serve(a, response, request)
			return
		}
	}
	if pathKnown {
		methodNotAllowed(response, allowed...)
		return
	}

	// Product domain handlers mounted BEFORE migration proxy:
	if a.notifications != nil && notifications.Matches(request.Method, request.URL.Path) {
		a.notifications.ServeHTTP(response, request)
		return
	}
	if a.checkpoints != nil && checkpoints.Matches(request.Method, request.URL.Path) {
		a.checkpoints.ServeHTTP(response, request)
		return
	}
	if a.search != nil && search.Matches(request.Method, request.URL.Path) {
		a.search.ServeHTTP(response, request)
		return
	}
	if a.backups != nil && backups.Matches(request.Method, request.URL.Path) {
		if !a.allowPluginRequest(response, request, PluginBackups) {
			return
		}
		a.backups.ServeHTTP(response, request)
		return
	}
	if a.integrations != nil && integrations.Matches(request.Method, request.URL.Path) {
		if !a.allowPluginRequest(response, request, PluginIntegrations) {
			return
		}
		a.integrations.ServeHTTP(response, request)
		return
	}
	if a.dbxPlugin != nil && dbxplugin.Matches(request.Method, request.URL.Path) {
		if !a.allowPluginRequest(response, request, PluginDBXViewer) {
			return
		}
		a.dbxPlugin.ServeHTTP(response, request)
		return
	}
	if a.office != nil && office.Matches(request.Method, request.URL.Path) {
		a.office.ServeHTTP(response, request)
		return
	}
	if a.bots != nil && bots.Matches(request.Method, request.URL.Path) {
		a.bots.ServeHTTP(response, request)
		return
	}
	if a.webSentinel != nil && websentinel.MatchesBridge(request.URL.Path) {
		a.webSentinel.ServeBridge(response, request)
		return
	}
	if a.bastionSSH != nil && bastionssh.MatchesBridge(request.URL.Path) {
		a.bastionSSH.ServeBridge(response, request)
		return
	}
	if a.pluginHost != nil && pluginhost.Matches(request.URL.Path) {
		a.pluginHost.ServeHTTP(response, request)
		return
	}
	if a.gitlab != nil && gitlabci.Matches(request.Method, request.URL.Path) {
		if !a.allowPluginRequest(response, request, PluginGitLabCI) {
			return
		}
		a.gitlab.ServeHTTP(response, request)
		return
	}
	if a.learning != nil && learning.Matches(request.Method, request.URL.Path) {
		if !a.allowPluginRequest(response, request, PluginLearningRadar) {
			return
		}
		a.learning.ServeHTTP(response, request)
		return
	}
	if a.digest != nil && digest.Matches(request.Method, request.URL.Path) {
		if !a.allowPluginRequest(response, request, PluginDigest) {
			return
		}
		a.digest.ServeHTTP(response, request)
		return
	}
	if a.meetings != nil && meetings.Matches(request.Method, request.URL.Path) {
		if !a.allowPluginRequest(response, request, PluginMeetings) {
			return
		}
		a.meetings.ServeHTTP(response, request)
		return
	}
	if a.telemetry != nil && telemetry.Matches(request.Method, request.URL.Path) {
		a.telemetry.ServeHTTP(response, request)
		return
	}
	if a.workspaceWatch != nil && workspacewatch.Matches(request.Method, request.URL.Path) {
		if !a.allowPluginRequest(response, request, PluginWorkspaceMonitor) {
			return
		}
		a.workspaceWatch.ServeHTTP(response, request)
		return
	}
	if a.noosphere != nil && noosphere.Matches(request.Method, request.URL.Path) {
		if !a.allowPluginRequest(response, request, PluginNoosphere) {
			return
		}
		a.noosphere.ServeHTTP(response, request)
		return
	}
	if a.concierge != nil && concierge.Matches(request.Method, request.URL.Path) {
		if !a.allowPluginRequest(response, request, PluginNoosphere) {
			return
		}
		if !a.allowPluginRequest(response, request, PluginNoosphereAvatar) {
			return
		}
		a.concierge.ServeHTTP(response, request)
		return
	}
	if a.liveDuplex != nil && strings.TrimRight(request.URL.Path, "/") == live.StatusPath {
		if !a.allowPluginRequest(response, request, PluginNoosphere) {
			return
		}
		if !a.allowPluginRequest(response, request, PluginNoosphereAvatar) {
			return
		}
		a.liveDuplex.ServeStatus(response, request)
		return
	}
	if a.sessions != nil && sessions.Matches(request.Method, request.URL.Path) {
		a.sessions.ServeHTTP(response, request)
		return
	}
	if a.agentAPI != nil && agentapi.Matches(request.Method, request.URL.Path) {
		a.agentAPI.ServeHTTP(response, request)
		return
	}
	if a.secrets != nil && secrets.Matches(request.Method, request.URL.Path) {
		a.secrets.ServeHTTP(response, request)
		return
	}
	if a.mcpGateway != nil && mcpgateway.Matches(request.Method, request.URL.Path) {
		a.mcpGateway.ServeHTTP(response, request)
		return
	}
	if a.shareInbox != nil && shareinbox.Matches(request.Method, request.URL.Path) {
		a.shareInbox.ServeHTTP(response, request)
		return
	}
	if a.botGroups != nil && botgroups.Matches(request.Method, request.URL.Path) {
		if !a.allowPluginRequest(response, request, PluginGroups) {
			return
		}
		a.botGroups.ServeHTTP(response, request)
		return
	}
	if a.browser != nil && browser.Matches(request.Method, request.URL.Path) {
		a.browser.ServeHTTP(response, request)
		return
	}
	if a.audio != nil && audio.Matches(request.Method, request.URL.Path) {
		a.audio.ServeHTTP(response, request)
		return
	}
	if a.modelGateway != nil && modelgateway.Matches(request.Method, request.URL.Path) {
		if isAnalyticsGatewayRoute(request.URL.Path) {
			if !a.allowPluginRequest(response, request, PluginAnalyticsGateway) {
				return
			}
		}
		a.modelGateway.ServeHTTP(response, request)
		return
	}
	if a.capabilities != nil && capabilities.Matches(request.Method, request.URL.Path) {
		a.capabilities.ServeHTTP(response, request)
		return
	}
	if a.toolchain != nil && toolchain.Matches(request.Method, request.URL.Path) {
		a.toolchain.ServeHTTP(response, request)
		return
	}
	if a.settings != nil && settingsapi.Matches(request.Method, request.URL.Path) {
		if isPluginSettingsMutation(request.Method, request.URL.Path) {
			rec := &statusRecorder{ResponseWriter: response, status: http.StatusOK}
			a.settings.ServeHTTP(rec, request)
			a.pluginGate.Invalidate()
			if rec.status >= 200 && rec.status < 300 {
				publishExtensionChange(a.eventHub, pluginhost.ExtensionChangeEvent{
					Action:    "settings_updated",
					Timestamp: time.Now().UTC().Format(time.RFC3339),
				})
			}
			return
		}
		a.settings.ServeHTTP(response, request)
		return
	}
	if a.connections != nil && connections.Matches(request.Method, request.URL.Path) {
		if isAgentAccountsRoute(request.URL.Path) {
			if !a.allowPluginRequest(response, request, PluginAgentAccounts) {
				return
			}
		}
		a.connections.ServeHTTP(response, request)
		return
	}
	// Preferences
	if a.preferences != nil && (request.URL.Path == "/api/v1/preferences" || request.URL.Path == "/api/v1/preferences/import") {
		a.preferences.ServeHTTP(response, request)
		if request.Method != http.MethodGet && request.Method != http.MethodHead {
			a.pluginGate.Invalidate()
		}
		return
	}

	// Files
	if a.files != nil && isFilesRoute(request.URL.Path) {
		a.files.ServeHTTP(response, request)
		return
	}

	// Git
	if a.git != nil && isGitRoute(request.URL.Path) {
		a.git.ServeHTTP(response, request)
		return
	}

	// Attachments
	if a.attachments != nil && isAttachmentsRoute(request.URL.Path) {
		a.attachments.ServeHTTP(response, request)
		return
	}

	// WebSocket Events
	if a.connector != nil && request.URL.Path == "/ws/v1/connector" {
		a.connector.ServeHTTP(response, request)
		return
	}
	if a.terminal != nil && request.URL.Path == "/ws/v1/terminal" {
		a.terminal.ServeHTTP(response, request)
		return
	}
	if a.bastionSSH != nil && strings.HasPrefix(request.URL.Path, bastionssh.WSPathPrefix) {
		a.bastionSSH.ServeWS(response, request)
		return
	}
	if a.liveDuplex != nil && request.URL.Path == live.WSPath {
		a.liveDuplex.ServeWS(response, request)
		return
	}
	if a.eventHub != nil && request.URL.Path == "/ws/v1/events" {
		a.eventHub.ServeWebSocket(response, request, a.auth)
		return
	}

	if isReservedPath(request.URL.Path) {
		writeJSONError(response, http.StatusNotFound, "Not Found")
		return
	}
	if a.mygoWasm != nil {
		if isMyGoWasmPath(request.URL.Path) {
			a.mygoWasm.ServeLegacyRedirect(response, request)
			return
		}
		if (request.Method == http.MethodGet || request.Method == http.MethodHead) && a.mygoWasm.ServeMobileDesktopSwitch(response, request) {
			return
		}
		if (request.Method == http.MethodGet || request.Method == http.MethodHead) && !isEmbeddedLegacyWebRoute(request) {
			if a.mygoWasm.ServeRoot(response, request, a.static) {
				return
			}
		}
	}
	if a.static != nil && (request.Method == http.MethodGet || request.Method == http.MethodHead) {
		if a.static.Serve(response, request) {
			return
		}
	}
	writeJSONError(response, http.StatusNotFound, "Not Found")
}

func (a *api) allowPluginRequest(response http.ResponseWriter, request *http.Request, pluginID string) bool {
	if a.pluginGate == nil || a.pluginGate.IsEnabled(request.Context(), pluginID) {
		return true
	}
	if a.auth != nil {
		if failure := a.auth.AuthorizeBrowser(request); failure != nil {
			writeAuthError(response, failure)
			return false
		}
	}
	writePluginDisabledError(response, pluginID)
	return false
}

func serveHealth(_ *api, response http.ResponseWriter, _ *http.Request) {
	info := buildinfo.Current()
	writeJSON(response, http.StatusOK, map[string]any{
		"status":           "ok",
		"service":          "astrorder",
		"protocol_version": protocolVersion,
		"version":          info.Version,
		"platform":         info.Platform,
		"arch":             info.Arch,
	})
}

func serveAuthSession(app *api, response http.ResponseWriter, request *http.Request) {
	app.serveAuthSession(response, request)
}

func serveAuthWSTicket(app *api, response http.ResponseWriter, request *http.Request) {
	app.serveAuthWSTicket(response, request)
}

func (a *api) serveAuthWSTicket(response http.ResponseWriter, request *http.Request) {
	if failure := a.auth.AuthorizeBrowser(request); failure != nil {
		writeAuthError(response, failure)
		return
	}
	ticket, expiresIn, err := a.auth.IssueWSTicket()
	if err != nil {
		writeJSONError(response, http.StatusServiceUnavailable, err.Error())
		return
	}
	response.Header().Set("Cache-Control", "no-store")
	writeJSON(response, http.StatusOK, map[string]any{
		"ticket":     ticket,
		"expires_in": expiresIn,
	})
}

func serveDesktopShutdown(app *api, response http.ResponseWriter, request *http.Request) {
	app.serveDesktopShutdown(response, request)
}

func (a *api) serveAuthSession(response http.ResponseWriter, request *http.Request) {
	switch request.Method {
	case http.MethodPost:
		if a.config.BrowserSecret == "" {
			writeJSONError(response, http.StatusServiceUnavailable, "Authentication is not configured")
			return
		}
		if !a.auth.IsAllowedOriginForRequest(request) {
			writeJSONError(response, http.StatusForbidden, "Origin is not allowed")
			return
		}
		if allowed, retryAfter := a.auth.CheckLoginRateLimit(request); !allowed {
			if secs := int(retryAfter.Seconds()); secs > 0 {
				response.Header().Set("Retry-After", strconv.Itoa(secs))
			} else {
				response.Header().Set("Retry-After", "1")
			}
			writeJSONError(response, http.StatusTooManyRequests, "Too many failed login attempts; please retry later")
			return
		}
		var payload struct {
			Token string `json:"token"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(response, request.Body, maxAuthBody))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil || payload.Token == "" || len(payload.Token) > 4096 || decodeHasTrailingValue(decoder) {
			writeJSONError(response, http.StatusUnprocessableEntity, "Invalid request")
			return
		}
		if retryAfter, failure := a.auth.VerifyBrowserLogin(request, payload.Token); failure != nil {
			if retryAfter > 0 {
				secs := int(retryAfter.Seconds())
				if secs < 1 {
					secs = 1
				}
				response.Header().Set("Retry-After", strconv.Itoa(secs))
			}
			writeAuthError(response, failure)
			return
		}
		setBrowserCookie(response, request, payload.Token)
		writeJSON(response, http.StatusOK, map[string]bool{"authenticated": true})
	case http.MethodGet:
		authenticated := a.auth.IsBrowserAuthenticated(request)
		if a.auth.IsBrowserBearer(request) {
			setBrowserCookie(response, request, a.config.BrowserSecret)
			authenticated = true
		}
		writeJSON(response, http.StatusOK, map[string]bool{"authenticated": authenticated})
	case http.MethodDelete:
		if !a.auth.IsAllowedOriginForRequest(request) {
			writeJSONError(response, http.StatusForbidden, "Origin is not allowed")
			return
		}
		deleteBrowserCookie(response, request)
		response.WriteHeader(http.StatusNoContent)
	default:
		methodNotAllowed(response, http.MethodPost, http.MethodGet, http.MethodDelete)
	}
}

func (a *api) serveDesktopShutdown(response http.ResponseWriter, request *http.Request) {
	if a.desktopShutdown == nil {
		writeJSONError(response, http.StatusNotFound, "Not Found")
		return
	}
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		host = request.RemoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil || !ip.IsLoopback() || !a.auth.IsBrowserBearer(request) {
		writeJSONError(response, http.StatusForbidden, "Desktop shutdown is not allowed")
		return
	}
	if a.pluginCloser != nil {
		closeCtx, cancel := context.WithTimeout(request.Context(), pluginShutdownTimeout)
		_ = a.pluginCloser.Close(closeCtx)
		cancel()
	}
	a.desktopShutdown()
	writeJSON(response, http.StatusOK, map[string]bool{"stopping": true})
}

func isFilesRoute(p string) bool {
	switch p {
	case "/api/v1/files/tree",
		"/api/v1/files/search",
		"/api/v1/files/stage",
		"/api/v1/files/mkdir",
		"/api/v1/files/rename",
		"/api/v1/files/delete",
		"/api/v1/files/upload",
		"/api/v1/files/exists",
		"/api/v1/files/raw",
		"/api/v1/system/open-file",
		"/api/v1/system/write-file":
		return true
	default:
		return false
	}
}

func isGitRoute(p string) bool {
	for _, reg := range git.Registrations() {
		if reg.Path == p {
			return true
		}
	}
	return false
}

func isAttachmentsRoute(p string) bool {
	if p == "/api/v1/attachments" || p == "/api/v1/attachments/tags" {
		return true
	}
	if strings.HasPrefix(p, "/api/v1/attachments/") {
		sub := strings.TrimPrefix(p, "/api/v1/attachments/")
		if strings.HasSuffix(sub, "/tags") {
			id := strings.TrimSuffix(sub, "/tags")
			return id != "" && !strings.Contains(id, "/")
		}
		return sub != "" && !strings.Contains(sub, "/")
	}
	return false
}

func decodeHasTrailingValue(decoder *json.Decoder) bool {
	var trailing any
	return decoder.Decode(&trailing) != io.EOF
}

func constantTimeEqual(left, right string) bool {
	return len(left) == len(right) && subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}

func isHTTPSRequest(r *http.Request) bool {
	return auth.IsSecureRequest(r)
}

func setBrowserCookie(response http.ResponseWriter, request *http.Request, token string) {
	auth.SetBrowserCookie(response, request, token)
}

func deleteBrowserCookie(response http.ResponseWriter, request *http.Request) {
	auth.DeleteBrowserCookie(response, request)
}

func isReservedPath(requestPath string) bool {
	return requestPath == "/api" || strings.HasPrefix(requestPath, "/api/") ||
		requestPath == "/ws" || strings.HasPrefix(requestPath, "/ws/") ||
		requestPath == "/health"
}

type staticHandler struct {
	root                 string
	indexPath            string
	resolveStudioRobot   func(kind, filename string) string
	prefetchStudioRobots func(ctx context.Context)
}

func newStaticHandler(root string) *staticHandler {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil
	}
	resolvedRoot, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return nil
	}
	indexPath := filepath.Join(resolvedRoot, "index.html")
	resolvedIndex, info, ok := confinedRegularFile(resolvedRoot, indexPath)
	if !ok {
		return nil
	}
	_ = info
	// A symlinked static root is allowed, but all candidates are confined to its
	// resolved target so links and junctions below it cannot escape.
	return &staticHandler{root: resolvedRoot, indexPath: resolvedIndex}
}

// ServeExistingFile serves only an existing regular file (or studio-robot asset)
// under s.root without SPA index.html fallback.
func (s *staticHandler) ServeExistingFile(response http.ResponseWriter, request *http.Request) bool {
	if s == nil {
		return false
	}
	requestPath := strings.ReplaceAll(request.URL.Path, `\`, "/")
	clean := path.Clean("/" + requestPath)
	relative := strings.TrimPrefix(clean, "/")
	if relative == "" {
		return false
	}
	candidate := filepath.Join(s.root, filepath.FromSlash(relative))
	if resolved, info, ok := confinedRegularFile(s.root, candidate); ok {
		serveStaticFile(response, request, resolved, info)
		return true
	}
	if strings.HasPrefix(clean, "/studio-robots/") {
		return s.serveStudioRobotFallback(response, request, clean)
	}
	return false
}

func (s *staticHandler) Serve(response http.ResponseWriter, request *http.Request) bool {
	requestPath := strings.ReplaceAll(request.URL.Path, `\`, "/")
	clean := path.Clean("/" + requestPath)
	relative := strings.TrimPrefix(clean, "/")
	candidate := filepath.Join(s.root, filepath.FromSlash(relative))
	if info, err := os.Stat(candidate); err == nil && info.IsDir() {
		if !strings.HasSuffix(request.URL.Path, "/") {
			redirectPath := request.URL.Path + "/"
			if request.URL.RawQuery != "" {
				redirectPath += "?" + request.URL.RawQuery
			}
			http.Redirect(response, request, redirectPath, http.StatusTemporaryRedirect)
			return true
		}
		candidate = filepath.Join(candidate, "index.html")
	}
	if resolved, info, ok := confinedRegularFile(s.root, candidate); ok {
		serveStaticFile(response, request, resolved, info)
		return true
	}
	if strings.HasPrefix(clean, "/studio-robots/") {
		return s.serveStudioRobotFallback(response, request, clean)
	}
	if custom404, info, ok := confinedRegularFile(s.root, filepath.Join(s.root, "404.html")); ok {
		setStaticCache(response.Header(), request.URL.Path, filepath.Base(custom404))
		serveStaticFileStatus(response, request, custom404, info, http.StatusNotFound)
		return true
	}
	if resolved, info, ok := confinedRegularFile(s.root, s.indexPath); ok {
		// Starlette's fallback returns the index response before the cache policy
		// for the originally requested path is applied.
		serveStaticFileStatus(response, request, resolved, info, http.StatusOK)
		return true
	}
	return false
}

func (s *staticHandler) serveStudioRobotFallback(response http.ResponseWriter, request *http.Request, cleanPath string) bool {
	kind, filename, ok := parseStudioRobotAssetPath(cleanPath)
	if !ok {
		http.NotFound(response, request)
		return true
	}
	if s.resolveStudioRobot != nil {
		if cached := strings.TrimSpace(s.resolveStudioRobot(kind, filename)); cached != "" {
			if info, err := os.Stat(cached); err == nil && info.Mode().IsRegular() {
				response.Header().Set("Content-Type", "image/webp")
				response.Header().Set("Cache-Control", "public, max-age=604800")
				serveStaticFileStatus(response, request, cached, info, http.StatusOK)
				return true
			}
		}
	}
	if s.prefetchStudioRobots != nil {
		s.prefetchStudioRobots(request.Context())
	}
	if resolved, info, ok := confinedRegularFile(s.root, filepath.Join(s.root, "studio-robots", "default", filename)); ok {
		response.Header().Set("Content-Type", "image/webp")
		response.Header().Set("Cache-Control", "no-store")
		serveStaticFileStatus(response, request, resolved, info, http.StatusOK)
		return true
	}
	http.NotFound(response, request)
	return true
}

func parseStudioRobotAssetPath(cleanPath string) (string, string, bool) {
	rest := strings.TrimPrefix(cleanPath, "/studio-robots/")
	if rest == cleanPath || rest == "" || strings.Contains(rest, "..") {
		return "", "", false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 2 {
		return "", "", false
	}
	kind, file := parts[0], parts[1]
	if !isSimpleAssetSegment(kind) || !strings.HasSuffix(file, ".webp") {
		return "", "", false
	}
	stem := strings.TrimSuffix(file, ".webp")
	if !isSimpleAssetSegment(stem) {
		return "", "", false
	}
	return kind, file, true
}

func isSimpleAssetSegment(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func serveStaticFile(response http.ResponseWriter, request *http.Request, filename string, info os.FileInfo) {
	name := filepath.Base(filename)
	setStaticCache(response.Header(), request.URL.Path, name)
	serveStaticFileStatus(response, request, filename, info, http.StatusOK)
}

func serveStaticFileStatus(response http.ResponseWriter, request *http.Request, filename string, info os.FileInfo, status int) {
	name := filepath.Base(filename)
	if response.Header().Get("Content-Type") == "" {
		response.Header().Set("Content-Type", mime.TypeByExtension(filepath.Ext(filename)))
	}
	file, err := os.Open(filename)
	if err != nil {
		writeJSONError(response, http.StatusNotFound, "Not Found")
		return
	}
	defer file.Close()
	if status != http.StatusOK {
		response.WriteHeader(status)
		if request.Method != http.MethodHead {
			_, _ = io.Copy(response, file)
		}
		return
	}
	http.ServeContent(response, request, name, info.ModTime(), file)
}

func setStaticCache(header http.Header, requestPath, name string) {
	lowerName := strings.ToLower(name)
	if lowerName == "index.html" || lowerName == "sw.js" || lowerName == "sw-astrorder.js" || lowerName == "registersw.js" || strings.HasPrefix(lowerName, "workbox-") || strings.HasPrefix(lowerName, "sw-") {
		header.Set("Cache-Control", "no-cache")
		return
	}
	lowerPath := strings.ToLower(requestPath)
	if strings.HasPrefix(lowerPath, "/assets/") || hasStaticExtension(lowerPath) {
		header.Set("Cache-Control", "public, max-age=2592000, immutable")
	}
}

func hasStaticExtension(value string) bool {
	for _, extension := range []string{".js", ".css", ".png", ".ico", ".svg"} {
		if strings.HasSuffix(value, extension) {
			return true
		}
	}
	return false
}

func confinedRegularFile(root, candidate string) (string, os.FileInfo, bool) {
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil || !isWithin(resolved, root) {
		return "", nil, false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return "", nil, false
	}
	return resolved, info, true
}

func isWithin(filename, root string) bool {
	relative, err := filepath.Rel(root, filename)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func cors(authenticator *auth.Authenticator, next http.Handler) http.Handler {
	const (
		allowMethods = "GET, POST, PUT, PATCH, DELETE, OPTIONS"
		allowHeaders = "Accept, Accept-Language, Authorization, Content-Language, Content-Type"
	)
	allowedMethods := map[string]struct{}{
		http.MethodGet: {}, http.MethodPost: {}, http.MethodPut: {},
		http.MethodPatch: {}, http.MethodDelete: {}, http.MethodOptions: {},
	}
	allowedHeaders := map[string]struct{}{
		"accept": {}, "accept-language": {}, "authorization": {},
		"content-language": {}, "content-type": {},
	}
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if websentinel.MatchesBridge(request.URL.Path) {
			next.ServeHTTP(response, request)
			return
		}
		origin := request.Header.Get("Origin")
		allowed := origin != "" && authenticator.IsCORSOriginForRequest(request)
		if allowed {
			response.Header().Set("Access-Control-Allow-Origin", origin)
			response.Header().Set("Access-Control-Allow-Credentials", "true")
			response.Header().Set("Access-Control-Expose-Headers", "X-Astrorder-Resolved-Path, X-Astrorder-Worktree-Path, X-Astrorder-Worktree-Branch, X-Astrorder-File-Mtime-Ms")
			appendVary(response.Header(), "Origin")
		}
		if request.Method == http.MethodOptions && request.Header.Get("Access-Control-Request-Method") != "" {
			response.Header().Set("Access-Control-Allow-Methods", allowMethods)
			response.Header().Set("Access-Control-Allow-Headers", allowHeaders)
			response.Header().Set("Access-Control-Max-Age", "600")
			failures := make([]string, 0, 3)
			if !allowed {
				failures = append(failures, "origin")
			}
			if _, ok := allowedMethods[request.Header.Get("Access-Control-Request-Method")]; !ok {
				failures = append(failures, "method")
			}
			for _, requested := range strings.Split(request.Header.Get("Access-Control-Request-Headers"), ",") {
				if requested = strings.ToLower(strings.TrimSpace(requested)); requested == "" {
					continue
				} else if _, ok := allowedHeaders[requested]; !ok {
					failures = append(failures, "headers")
					break
				}
			}
			response.Header().Set("Content-Type", "text/plain; charset=utf-8")
			if len(failures) > 0 {
				response.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(response, "Disallowed CORS "+strings.Join(failures, ", "))
				return
			}
			response.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(response, "OK")
			return
		}
		next.ServeHTTP(response, request)
	})
}

func gzipResponses(next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodHead ||
			!strings.Contains(request.Header.Get("Accept-Encoding"), "gzip") ||
			isWebSocketRequest(request) ||
			strings.HasPrefix(request.URL.Path, mcpgateway.ProxyPrefix) {
			next.ServeHTTP(response, request)
			return
		}
		writer := newGzipResponseWriter(response)
		next.ServeHTTP(writer, request)
		_ = writer.Close()
	})
}

var (
	gzipWriterPool = sync.Pool{
		New: func() any {
			w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
			return w
		},
	}
	gzipBufferPool = sync.Pool{
		New: func() any {
			return bytes.NewBuffer(make([]byte, 0, gzipMinimumSize))
		},
	}
)

const gzipBufferMaxPoolCap = 64 * 1024

type gzipResponseWriter struct {
	http.ResponseWriter
	status      int
	buffer      *bytes.Buffer
	gzip        *gzip.Writer
	committed   bool
	passthrough bool
	closed      bool
}

func newGzipResponseWriter(response http.ResponseWriter) *gzipResponseWriter {
	buf := gzipBufferPool.Get().(*bytes.Buffer)
	buf.Reset()
	return &gzipResponseWriter{ResponseWriter: response, status: http.StatusOK, buffer: buf}
}

func (w *gzipResponseWriter) WriteHeader(status int) {
	if w.committed {
		return
	}
	w.status = status
}

func (w *gzipResponseWriter) Write(data []byte) (int, error) {
	if w.committed {
		if w.gzip != nil {
			return w.gzip.Write(data)
		}
		return w.ResponseWriter.Write(data)
	}
	length, _ := w.buffer.Write(data)
	if w.buffer.Len() >= gzipMinimumSize {
		if w.shouldCompressBuffered() {
			if err := w.startCompressed(); err != nil {
				return 0, err
			}
		} else if err := w.startPassthrough(); err != nil {
			return 0, err
		}
	}
	return length, nil
}

func (w *gzipResponseWriter) Flush() {
	if !w.committed {
		if w.shouldCompressBuffered() {
			_ = w.startCompressed()
		} else {
			_ = w.startPassthrough()
		}
	}
	if w.gzip != nil {
		_ = w.gzip.Flush()
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *gzipResponseWriter) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	var closeErr error
	if !w.committed {
		if w.buffer != nil && w.buffer.Len() >= gzipMinimumSize && w.shouldCompressBuffered() {
			closeErr = w.startCompressed()
		} else {
			closeErr = w.startPassthrough()
		}
	}
	if w.gzip != nil {
		gz := w.gzip
		w.gzip = nil
		if err := gz.Close(); err != nil && closeErr == nil {
			closeErr = err
		}
		gz.Reset(io.Discard)
		gzipWriterPool.Put(gz)
	}
	if w.buffer != nil {
		buf := w.buffer
		w.buffer = nil
		if buf.Cap() <= gzipBufferMaxPoolCap {
			buf.Reset()
			gzipBufferPool.Put(buf)
		}
	}
	return closeErr
}

func (w *gzipResponseWriter) shouldCompressBuffered() bool {
	if w.Header().Get("Content-Type") == "" && w.buffer != nil && w.buffer.Len() > 0 {
		w.Header().Set("Content-Type", http.DetectContentType(w.buffer.Bytes()))
	}
	return shouldCompress(w.Header(), w.status)
}

func shouldCompress(header http.Header, status int) bool {
	if status < 200 || status == http.StatusNoContent || status == http.StatusNotModified || status == http.StatusPartialContent || header.Get("Content-Encoding") != "" {
		return false
	}
	rawCT := header.Get("Content-Type")
	if rawCT == "" {
		return true
	}
	mediaType := strings.ToLower(strings.TrimSpace(rawCT))
	if idx := strings.IndexByte(mediaType, ';'); idx >= 0 {
		mediaType = strings.TrimSpace(mediaType[:idx])
	}
	if mediaType == "text/event-stream" {
		return false
	}
	if strings.HasPrefix(mediaType, "image/") {
		switch mediaType {
		case "image/svg+xml", "image/bmp", "image/x-icon", "image/vnd.microsoft.icon":
			return true
		default:
			return false
		}
	}
	if strings.HasPrefix(mediaType, "audio/") || strings.HasPrefix(mediaType, "video/") {
		return false
	}
	switch mediaType {
	case "font/woff", "font/woff2",
		"application/gzip", "application/x-gzip", "application/zip", "application/x-zip-compressed",
		"application/zstd", "application/br", "application/pdf", "application/wasm", "application/octet-stream":
		return false
	}
	return true
}

func (w *gzipResponseWriter) startCompressed() error {
	if w.Header().Get("Content-Type") == "" && w.buffer != nil && w.buffer.Len() > 0 {
		w.Header().Set("Content-Type", http.DetectContentType(w.buffer.Bytes()))
	}
	w.Header().Del("Content-Length")
	w.Header().Set("Content-Encoding", "gzip")
	appendVary(w.Header(), "Accept-Encoding")
	w.ResponseWriter.WriteHeader(w.status)
	w.committed = true
	gz := gzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(w.ResponseWriter)
	w.gzip = gz
	var err error
	if w.buffer != nil && w.buffer.Len() > 0 {
		_, err = w.gzip.Write(w.buffer.Bytes())
		w.buffer.Reset()
	}
	return err
}

func (w *gzipResponseWriter) startPassthrough() error {
	w.ResponseWriter.WriteHeader(w.status)
	w.committed = true
	w.passthrough = true
	if w.buffer == nil || w.buffer.Len() == 0 {
		return nil
	}
	_, err := w.ResponseWriter.Write(w.buffer.Bytes())
	w.buffer.Reset()
	return err
}

func recoverPanics(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		recorder := &recoveryWriter{ResponseWriter: response}
		defer func() {
			if recovered := recover(); recovered != nil {
				// net/http's ReverseProxy intentionally panics with http.ErrAbortHandler
				// when a client disconnects mid-stream (e.g. SSE). Re-panic so http.Server
				// handles it silently instead of logging a false-positive ERROR panic.
				if recovered == http.ErrAbortHandler {
					panic(http.ErrAbortHandler)
				}
				logger.Error("unhandled http panic", "method", request.Method, "path", request.URL.Path)
				if recorder.wrote {
					return
				}
				writeJSONError(response, http.StatusInternalServerError, "Internal server error")
			}
		}()
		next.ServeHTTP(recorder, request)
	})
}

type recoveryWriter struct {
	http.ResponseWriter
	wrote bool
}

func (w *recoveryWriter) WriteHeader(status int) {
	w.wrote = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *recoveryWriter) Write(data []byte) (int, error) {
	w.wrote = true
	return w.ResponseWriter.Write(data)
}

func (w *recoveryWriter) Flush() {
	w.wrote = true
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *recoveryWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.wrote = true
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

func (w *recoveryWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func accessLog(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: response, status: http.StatusOK}
		next.ServeHTTP(recorder, request)
		logger.Info("http request",
			"method", request.Method,
			"path", request.URL.Path,
			"status", recorder.status,
			"bytes", recorder.bytes,
			"duration_ms", time.Since(started).Milliseconds(),
		)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
	wrote  bool
}

func (w *statusRecorder) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.status = status
	w.wrote = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusRecorder) Write(data []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	length, err := w.ResponseWriter.Write(data)
	w.bytes += length
	return length, err
}

func (w *statusRecorder) Flush() {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

func (w *statusRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusRecorder) ReadFrom(reader io.Reader) (int64, error) {
	length, err := io.Copy(struct{ io.Writer }{w}, reader)
	return length, err
}

func writeAuthError(response http.ResponseWriter, failure *auth.Error) {
	writeJSONError(response, failure.Status, failure.Detail)
}

func writeJSONError(response http.ResponseWriter, status int, detail string) {
	writeJSON(response, status, map[string]string{"detail": detail})
}

func writeJSON(response http.ResponseWriter, status int, value any) {
	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(status)
	if err := jsoncodec.MarshalWrite(response, value); err == nil {
		_, _ = response.Write([]byte{'\n'})
	}
}

func methodNotAllowed(response http.ResponseWriter, methods ...string) {
	response.Header().Set("Allow", strings.Join(methods, ", "))
	writeJSONError(response, http.StatusMethodNotAllowed, "Method Not Allowed")
}

func appendVary(header http.Header, value string) {
	for _, existing := range header.Values("Vary") {
		for _, token := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(token), value) {
				return
			}
		}
	}
	header.Add("Vary", value)
}

func headerToken(header http.Header, name, token string) bool {
	for _, value := range header.Values(name) {
		for _, part := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

func isWebSocketRequest(request *http.Request) bool {
	return strings.EqualFold(request.Header.Get("Upgrade"), "websocket") && headerToken(request.Header, "Connection", "upgrade")
}

// bundledHelperAssets returns <bin>/helpers next to the running executable.
func bundledHelperAssets() string {
	executable, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(executable), "helpers")
}
