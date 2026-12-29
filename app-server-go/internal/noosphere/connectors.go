package noosphere

import (
	"context"
	"strings"
	"sync"
)

// FormFieldSpec describes an interactive form control (e.g., OA dropdown)
// discovered on an upstream detail page so owners and Agents can select values directly in Noosphere.
type FormFieldSpec struct {
	Key          string   `json:"key"`
	Label        string   `json:"label,omitempty"`
	Kind         string   `json:"kind,omitempty"` // "select"
	Selector     string   `json:"selector,omitempty"`
	Options      []string `json:"options,omitempty"`
	CurrentValue string   `json:"current_value,omitempty"`
	Required     bool     `json:"required,omitempty"`
	Placeholder  string   `json:"placeholder,omitempty"`
}

// DecisionOptionSpec describes one dynamic action choice presented on a Decision Ticket
// and executed through a registered ToolConnector when selected by the owner or guarded auto-exec.
type DecisionOptionSpec struct {
	ID               string         `json:"id"`
	Label            string         `json:"label"`
	Style            string         `json:"style,omitempty"` // "primary" | "danger" | "secondary" | "ghost"
	HighRisk         bool           `json:"high_risk,omitempty"`
	RequiresInput    bool           `json:"requires_input,omitempty"`
	SupportsInput    bool           `json:"supports_input,omitempty"`
	DefaultInput     string         `json:"default_input,omitempty"`
	InputPlaceholder string         `json:"input_placeholder,omitempty"`
	NoExternalExec   bool           `json:"no_external_exec,omitempty"`
	ExecPayload      map[string]any `json:"exec_payload,omitempty"`
}

// ConnectorSubtypeInfo describes a business subtype inside a tool resource (e.g., OA workflow form type)
// along with its supported actions.
type ConnectorSubtypeInfo struct {
	ID      string               `json:"id"`
	Name    string               `json:"name"`
	Actions []DecisionOptionSpec `json:"actions,omitempty"`
}

// ConnectorResource describes a mountable resource exposed by a ToolConnector
// (e.g., a Web Sentinel rule, a GitLab project, an IM channel, or a Bastion SSH host).
type ConnectorResource struct {
	ID          string                 `json:"id"`
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Kind        string                 `json:"kind,omitempty"`
	Subtypes    []ConnectorSubtypeInfo `json:"subtypes,omitempty"`
	Meta        map[string]any         `json:"meta,omitempty"`
}

// ConnectorInfo summarizes a ToolConnector's metadata, availability, and mountable resources.
type ConnectorInfo struct {
	ID                string              `json:"id"`
	Name              string              `json:"name"`
	Description       string              `json:"description,omitempty"`
	Icon              string              `json:"icon,omitempty"`
	Available         bool                `json:"available"`
	UnavailableReason string              `json:"unavailable_reason,omitempty"`
	Resources         []ConnectorResource `json:"resources"`
}

// ActionExecutionRequest is sent by Noosphere to a ToolConnector to execute a chosen option.
type ActionExecutionRequest struct {
	MountID     string             `json:"mount_id,omitempty"`
	RealmID     string             `json:"realm_id,omitempty"`
	ConnectorID string             `json:"connector_id"`
	ResourceID  string             `json:"resource_id,omitempty"`
	SubtypeID   string             `json:"subtype_id,omitempty"`
	ItemID      string             `json:"item_id,omitempty"`
	ItemTitle   string             `json:"item_title,omitempty"`
	SourceURL   string             `json:"source_url,omitempty"`
	Option      DecisionOptionSpec `json:"option"`
	UserInput   string             `json:"user_input,omitempty"`
	FormValues  map[string]string  `json:"form_values,omitempty"`
	FormFields  []FormFieldSpec    `json:"form_fields,omitempty"`
	Metadata    map[string]any     `json:"metadata,omitempty"`
}

// ActionExecutionResult reports the real execution receipt returned by a ToolConnector.
type ActionExecutionResult struct {
	OK            bool   `json:"ok"`
	Detail        string `json:"detail,omitempty"`
	Error         string `json:"error,omitempty"`
	ErrorCode     string `json:"error_code,omitempty"`
	PageURL       string `json:"page_url,omitempty"`
	ScreenshotURL string `json:"screenshot_url,omitempty"`
	AttachmentID  string `json:"attachment_id,omitempty"`
	SessionKey    string `json:"session_key,omitempty"`
}

// ToolConnector is the domain-agnostic interface bridging Noosphere's Brain with Astrorder's
// hands/feet subsystems (Web Sentinel, GitLab CI, IM Bridge, Bastion SSH, Todos, Meetings,
// Learning Radar, Workspace Watch, etc.) with zero circular imports.
type ToolConnector interface {
	ID() string
	Info(ctx context.Context) ConnectorInfo
	ExecuteAction(ctx context.Context, req ActionExecutionRequest) (ActionExecutionResult, error)
}

// DetailRefreshRequest asks a ToolConnector to re-fetch fresh detail fields/body for a pending Decision Ticket.
type DetailRefreshRequest struct {
	TicketID    string `json:"ticket_id,omitempty"`
	MountID     string `json:"mount_id,omitempty"`
	RealmID     string `json:"realm_id,omitempty"`
	ConnectorID string `json:"connector_id"`
	ResourceID  string `json:"resource_id,omitempty"`
	SubtypeID   string `json:"subtype_id,omitempty"`
	ItemID      string `json:"item_id,omitempty"`
	ItemTitle   string `json:"item_title,omitempty"`
	SourceURL   string `json:"source_url,omitempty"`
}

// DetailRefreshResult reports updated detail fields/body fetched live from a ToolConnector.
type DetailRefreshResult struct {
	OK            bool              `json:"ok"`
	DetailURL     string            `json:"detail_url,omitempty"`
	DetailFields  map[string]string `json:"detail_fields,omitempty"`
	FormFields    []FormFieldSpec   `json:"form_fields,omitempty"`
	DetailBody    string            `json:"detail_body,omitempty"`
	ScreenshotURL string            `json:"screenshot_url,omitempty"`
	SubtypeID     string            `json:"subtype_id,omitempty"`
	SubtypeName   string            `json:"subtype_name,omitempty"`
	RefreshedAt   string            `json:"refreshed_at,omitempty"`
	Error         string            `json:"error,omitempty"`
	ErrorCode     string            `json:"error_code,omitempty"`
}

// DetailRefresher is optionally implemented by a ToolConnector capable of live-refreshing
// structured detail fields/body for an already-pending Decision Ticket.
type DetailRefresher interface {
	RefreshDetail(ctx context.Context, req DetailRefreshRequest) (DetailRefreshResult, error)
}

// ConnectorRegistry maintains thread-safe registration and discovery of live ToolConnectors.
type ConnectorRegistry struct {
	mu         sync.RWMutex
	connectors map[string]ToolConnector
	order      []string
}

// NewConnectorRegistry creates an empty thread-safe ConnectorRegistry.
func NewConnectorRegistry() *ConnectorRegistry {
	return &ConnectorRegistry{
		connectors: make(map[string]ToolConnector),
	}
}

// Register adds or replaces a ToolConnector in the registry.
func (reg *ConnectorRegistry) Register(c ToolConnector) {
	if reg == nil || c == nil {
		return
	}
	id := strings.TrimSpace(c.ID())
	if id == "" {
		return
	}
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if reg.connectors == nil {
		reg.connectors = make(map[string]ToolConnector)
	}
	if _, exists := reg.connectors[id]; !exists {
		reg.order = append(reg.order, id)
	}
	reg.connectors[id] = c
}

// Get retrieves a registered ToolConnector by ID (case-insensitive fallback).
func (reg *ConnectorRegistry) Get(id string) (ToolConnector, bool) {
	if reg == nil {
		return nil, false
	}
	clean := strings.TrimSpace(id)
	if clean == "" {
		return nil, false
	}
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	if c, ok := reg.connectors[clean]; ok {
		return c, true
	}
	for k, c := range reg.connectors {
		if strings.EqualFold(k, clean) {
			return c, true
		}
	}
	return nil, false
}

// List snapshots ConnectorInfo across all registered connectors in registration order.
func (reg *ConnectorRegistry) List(ctx context.Context) []ConnectorInfo {
	if reg == nil {
		return []ConnectorInfo{}
	}
	reg.mu.RLock()
	list := make([]ToolConnector, 0, len(reg.order))
	for _, id := range reg.order {
		if c, ok := reg.connectors[id]; ok {
			list = append(list, c)
		}
	}
	reg.mu.RUnlock()

	out := make([]ConnectorInfo, 0, len(list))
	for _, c := range list {
		info := c.Info(ctx)
		if strings.TrimSpace(info.ID) == "" {
			info.ID = strings.TrimSpace(c.ID())
		}
		if info.Resources == nil {
			info.Resources = []ConnectorResource{}
		}
		out = append(out, info)
	}
	return out
}

// Count returns the number of registered connectors.
func (reg *ConnectorRegistry) Count() int {
	if reg == nil {
		return 0
	}
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	return len(reg.connectors)
}

// FlagshipFastHint passes fast-tier evaluation context into an escalated flagship evaluation.
type FlagshipFastHint struct {
	RecommendedOptionID string   `json:"recommended_option_id,omitempty"`
	RecommendedAction   string   `json:"recommended_action,omitempty"`
	Confidence          float64  `json:"confidence,omitempty"`
	ScopeRelevance      string   `json:"scope_relevance,omitempty"`
	TriggeredRedlines   []string `json:"triggered_redlines,omitempty"`
	MatchedPrinciples   []string `json:"matched_principles,omitempty"`
	Recommendation      string   `json:"recommendation,omitempty"`
}

// FlagshipEvalRequest carries complete ticket, Mind Capsule, principle, and precedent context
// to a flagship-tier evaluator (e.g., Realm flagship Agent or deep reasoning helper).
type FlagshipEvalRequest struct {
	RealmID         string               `json:"realm_id"`
	RealmName       string               `json:"realm_name,omitempty"`
	Mount           *ToolMount           `json:"mount,omitempty"`
	Title           string               `json:"title"`
	Summary         string               `json:"summary"`
	DetailFields    map[string]string    `json:"detail_fields,omitempty"`
	FormFields      []FormFieldSpec      `json:"form_fields,omitempty"`
	DetailBody      string               `json:"detail_body,omitempty"`
	SourceURL       string               `json:"source_url,omitempty"`
	ConnectorID     string               `json:"connector_id,omitempty"`
	ResourceID      string               `json:"resource_id,omitempty"`
	SubtypeID       string               `json:"subtype_id,omitempty"`
	SubtypeName     string               `json:"subtype_name,omitempty"`
	Options         []DecisionOptionSpec `json:"options,omitempty"`
	Capsule         MindCapsuleResponse  `json:"capsule"`
	Principles      []Principle          `json:"principles,omitempty"`
	RecentCases     []DecisionCase       `json:"recent_cases,omitempty"`
	FastEval        *FlagshipFastHint    `json:"fast_eval,omitempty"`
	EscalateReasons []string             `json:"escalate_reasons,omitempty"`
}

// FlagshipEvalResult is the structured judgment returned by a FlagshipEvaluator.
type FlagshipEvalResult struct {
	RecommendedOptionID    string   `json:"recommended_option_id,omitempty"`
	RecommendedOptionLabel string   `json:"recommended_option_label,omitempty"`
	RecommendedAction      string   `json:"recommended_action,omitempty"`
	WaitCondition          string   `json:"wait_condition,omitempty"`
	PreconditionMet        *bool    `json:"precondition_met,omitempty"`
	Recommendation         string   `json:"recommendation,omitempty"`
	DraftInput             string            `json:"draft_input,omitempty"`
	DraftFormValues        map[string]string `json:"draft_form_values,omitempty"`
	DraftReason            string            `json:"draft_reason,omitempty"`
	Confidence             float64  `json:"confidence,omitempty"`
	ScopeRelevance         string   `json:"scope_relevance,omitempty"`
	TriggeredRedlines      []string `json:"triggered_redlines,omitempty"`
	MatchedPrinciples      []string `json:"matched_principles,omitempty"`
	Model                  string   `json:"model,omitempty"`
	SecurityChannel        string   `json:"security_channel,omitempty"`
}

// FlagshipEvaluator performs deep flagship-tier reasoning when configured on a mount
// or triggered via automatic low-confidence / redline / unseen-subtype escalation.
type FlagshipEvaluator func(ctx context.Context, req FlagshipEvalRequest) (FlagshipEvalResult, error)

func defaultIgnoreOption() DecisionOptionSpec {
	return DecisionOptionSpec{
		ID:             "ignore",
		Label:          "忽略",
		Style:          "ghost",
		NoExternalExec: true,
	}
}

func ensureIgnoreOption(options []DecisionOptionSpec) []DecisionOptionSpec {
	out := make([]DecisionOptionSpec, 0, len(options)+1)
	hasIgnore := false
	for _, opt := range options {
		id := strings.TrimSpace(opt.ID)
		if id == "" {
			continue
		}
		opt.ID = id
		if strings.TrimSpace(opt.Label) == "" {
			opt.Label = id
		}
		if strings.EqualFold(id, "ignore") || strings.EqualFold(id, "dismiss") {
			hasIgnore = true
		}
		out = append(out, opt)
	}
	if !hasIgnore {
		out = append(out, defaultIgnoreOption())
	}
	return out
}

func findDecisionOption(options []DecisionOptionSpec, id string) (DecisionOptionSpec, bool) {
	target := strings.TrimSpace(id)
	if target == "" {
		return DecisionOptionSpec{}, false
	}
	for _, opt := range options {
		if strings.EqualFold(strings.TrimSpace(opt.ID), target) {
			return opt, true
		}
	}
	return DecisionOptionSpec{}, false
}

// SanitizeFormFields normalizes, deduplicates, and bounds discovered interactive form fields.
func SanitizeFormFields(in []FormFieldSpec) []FormFieldSpec {
	if len(in) == 0 {
		return nil
	}
	out := make([]FormFieldSpec, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, f := range in {
		key := strings.TrimSpace(f.Key)
		if key == "" {
			key = strings.TrimSpace(f.Label)
		}
		if key == "" {
			continue
		}
		lk := strings.ToLower(key)
		if seen[lk] {
			continue
		}
		opts := make([]string, 0, len(f.Options))
		seenOpt := make(map[string]bool, len(f.Options))
		for _, rawOpt := range f.Options {
			o := strings.TrimSpace(rawOpt)
			if o == "" || seenOpt[o] {
				continue
			}
			seenOpt[o] = true
			opts = append(opts, o)
			if len(opts) >= 40 {
				break
			}
		}
		if len(opts) == 0 {
			continue
		}
		seen[lk] = true
		label := strings.TrimSpace(f.Label)
		if label == "" {
			label = key
		}
		kind := strings.TrimSpace(f.Kind)
		if kind == "" {
			kind = "select"
		}
		out = append(out, FormFieldSpec{
			Key:          key,
			Label:        label,
			Kind:         kind,
			Selector:     strings.TrimSpace(f.Selector),
			Options:      opts,
			CurrentValue: strings.TrimSpace(f.CurrentValue),
			Required:     f.Required,
			Placeholder:  strings.TrimSpace(f.Placeholder),
		})
		if len(out) >= 16 {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SanitizeDraftFormValues filters AI-suggested form values strictly against discovered FormFields options.
func SanitizeDraftFormValues(raw map[string]string, fields []FormFieldSpec) map[string]string {
	if len(raw) == 0 || len(fields) == 0 {
		return nil
	}
	fieldByKey := make(map[string]FormFieldSpec, len(fields)*2)
	for _, f := range fields {
		if k := strings.ToLower(strings.TrimSpace(f.Key)); k != "" {
			fieldByKey[k] = f
		}
		if l := strings.ToLower(strings.TrimSpace(f.Label)); l != "" {
			fieldByKey[l] = f
		}
	}
	out := make(map[string]string)
	for rawKey, rawVal := range raw {
		val := strings.TrimSpace(rawVal)
		if val == "" {
			continue
		}
		f, ok := fieldByKey[strings.ToLower(strings.TrimSpace(rawKey))]
		if !ok {
			continue
		}
		for _, opt := range f.Options {
			if strings.EqualFold(strings.TrimSpace(opt), val) {
				out[f.Key] = opt
				break
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
