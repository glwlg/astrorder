package mcpgateway

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

const pluginMCPSyncTimeout = 45 * time.Second

// PluginManagedMCP is the server-side resolved MCP specification supplied by an enabled plugin.
type PluginManagedMCP struct {
	PluginID      string
	PluginName    string
	Slug          string
	DisplayName   string
	Description   string
	UpstreamURL   string
	Headers       map[string]string
	StaticHeaders map[string]string
	RequireAuth   bool
	AutoDispatch  bool
	Agents        []string
	Configured    bool
	MissingFields []string
}

// PluginMCPProvider returns all MCP servers contributed by currently enabled plugins.
type PluginMCPProvider interface {
	ListEnabledMCPServers(ctx context.Context) []PluginManagedMCP
}

// PluginMCPProviderFunc adapts a plain function to PluginMCPProvider.
type PluginMCPProviderFunc func(ctx context.Context) []PluginManagedMCP

func (f PluginMCPProviderFunc) ListEnabledMCPServers(ctx context.Context) []PluginManagedMCP {
	if f == nil {
		return nil
	}
	return f(ctx)
}

// PluginMCPSyncReport summarizes one plugin-managed MCP reconciliation pass.
type PluginMCPSyncReport struct {
	RoutesUpserted      []string
	RoutesUnchanged     []string
	RoutesPruned        []string
	SkippedUnconfigured []string
	AgentsSynced        []string
	AgentsUnchanged     []string
	AgentsSkipped       []string
	AgentsRemoved       []string
	Errors              []string
}

// SetPluginMCPProvider binds the pluginhost provider used to reconcile plugin-contributed MCP routes.
func (s *Service) SetPluginMCPProvider(provider PluginMCPProvider) {
	if s == nil {
		return
	}
	s.pluginProviderMu.Lock()
	s.pluginProvider = provider
	s.pluginProviderMu.Unlock()
}

func (s *Service) pluginMCPProvider() PluginMCPProvider {
	if s == nil {
		return nil
	}
	s.pluginProviderMu.RLock()
	p := s.pluginProvider
	s.pluginProviderMu.RUnlock()
	return p
}

// TriggerPluginMCPSync schedules a non-blocking, coalesced background reconciliation of
// plugin-managed MCP Gateway routes and Agent MCP configurations.
func (s *Service) TriggerPluginMCPSync(ctx context.Context) {
	if s == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.pluginSyncMu.Lock()
	if s.pluginSyncRun {
		s.pluginSyncPend = true
		s.pluginSyncMu.Unlock()
		return
	}
	s.pluginSyncRun = true
	s.pluginSyncPend = false
	s.pluginSyncMu.Unlock()

	baseCtx := context.WithoutCancel(ctx)
	go func() {
		for {
			runCtx, cancel := context.WithTimeout(baseCtx, pluginMCPSyncTimeout)
			report := s.SyncPluginMCPs(runCtx)
			cancel()

			if s.logger != nil && (len(report.RoutesUpserted) > 0 || len(report.RoutesPruned) > 0 ||
				len(report.AgentsSynced) > 0 || len(report.AgentsRemoved) > 0 || len(report.Errors) > 0) {
				s.logger.Info("plugin MCP sync completed",
					"routes_upserted", len(report.RoutesUpserted),
					"routes_pruned", len(report.RoutesPruned),
					"agents_synced", len(report.AgentsSynced),
					"agents_removed", len(report.AgentsRemoved),
					"skipped_unconfigured", len(report.SkippedUnconfigured),
					"errors", len(report.Errors),
				)
			}

			s.pluginSyncMu.Lock()
			if s.pluginSyncPend {
				s.pluginSyncPend = false
				s.pluginSyncMu.Unlock()
				continue
			}
			s.pluginSyncRun = false
			s.pluginSyncMu.Unlock()
			return
		}
	}()
}

// SyncPluginMCPs reconciles plugin-contributed MCP routes into the MCP Gateway store and
// safely auto-dispatches or cleans up gateway-pointed entries across reachable Agent configs.
func (s *Service) SyncPluginMCPs(ctx context.Context) PluginMCPSyncReport {
	report := PluginMCPSyncReport{
		RoutesUpserted:      []string{},
		RoutesUnchanged:     []string{},
		RoutesPruned:        []string{},
		SkippedUnconfigured: []string{},
		AgentsSynced:        []string{},
		AgentsUnchanged:     []string{},
		AgentsSkipped:       []string{},
		AgentsRemoved:       []string{},
		Errors:              []string{},
	}
	if s == nil {
		return report
	}
	provider := s.pluginMCPProvider()
	if provider == nil {
		return report
	}

	entries := provider.ListEnabledMCPServers(ctx)
	activeBySlug := make(map[string]string, len(entries))
	configuredEntries := make([]PluginManagedMCP, 0, len(entries))

	for _, entry := range entries {
		slug := strings.ToLower(strings.TrimSpace(entry.Slug))
		pluginID := strings.TrimSpace(entry.PluginID)
		if slug == "" || pluginID == "" {
			continue
		}
		entry.Slug = slug
		entry.PluginID = pluginID
		if !entry.Configured {
			report.SkippedUnconfigured = append(report.SkippedUnconfigured, pluginID+"/"+slug)
			continue
		}
		if _, dup := activeBySlug[slug]; dup {
			continue
		}
		activeBySlug[slug] = pluginID
		configuredEntries = append(configuredEntries, entry)
	}

	removedRecs, err := s.store.PrunePluginManagedServices(activeBySlug)
	if err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("prune plugin MCP routes: %v", err))
	}
	for _, rec := range removedRecs {
		report.RoutesPruned = append(report.RoutesPruned, rec.Slug)
	}

	type dispatchItem struct {
		entry   PluginManagedMCP
		rec     ServiceRecord
		payload ServiceVaultPayload
	}
	dispatches := make([]dispatchItem, 0, len(configuredEntries))

	for _, entry := range configuredEntries {
		rec, payload, changed, uErr := s.store.UpsertPluginManagedService(entry)
		if uErr != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("%s/%s: %v", entry.PluginID, entry.Slug, uErr))
			continue
		}
		if changed {
			report.RoutesUpserted = append(report.RoutesUpserted, rec.Slug)
		} else {
			report.RoutesUnchanged = append(report.RoutesUnchanged, rec.Slug)
		}
		if entry.AutoDispatch {
			dispatches = append(dispatches, dispatchItem{
				entry:   entry,
				rec:     rec,
				payload: payload,
			})
		}
	}

	targetBridge, ok := s.options.Capabilities.(PluginMCPTargetBridge)
	if !ok || s.options.Capabilities == nil || (len(dispatches) == 0 && len(removedRecs) == 0) {
		sortSyncReport(&report)
		return report
	}

	targets, err := targetBridge.ListMCPTargets(ctx)
	if err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("list MCP targets: %v", err))
		sortSyncReport(&report)
		return report
	}

	settings, _, _ := s.store.ListState()
	preferredRemoteBase := strings.TrimSpace(settings.CustomBaseURL)
	if preferredRemoteBase == "" && s.options.PublicURLFn != nil {
		preferredRemoteBase = strings.TrimSpace(s.options.PublicURLFn(ctx))
	}
	port := s.portString()

	for _, target := range targets {
		if ctx.Err() != nil {
			break
		}
		if len(target.InstalledAgents) == 0 {
			continue
		}

		for _, rec := range removedRecs {
			for _, agent := range target.InstalledAgents {
				removed, rmErr := targetBridge.RemovePluginGatewayMCP(ctx, target.TargetID, agent, rec.Slug, rec.Slug)
				if rmErr != nil {
					report.Errors = append(report.Errors, fmt.Sprintf("remove %s/%s/%s: %v", target.TargetID, agent, rec.Slug, rmErr))
					continue
				}
				if removed {
					report.AgentsRemoved = append(report.AgentsRemoved, fmt.Sprintf("%s/%s/%s", target.TargetID, agent, rec.Slug))
				}
			}
		}

		if len(dispatches) == 0 {
			continue
		}

		baseURL, _, baseErr := s.options.Capabilities.ResolveReachableBaseURL(ctx, target.TargetID, port, preferredRemoteBase)
		if baseErr != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("resolve base URL for %s: %v", target.TargetID, baseErr))
			continue
		}

		for _, item := range dispatches {
			allowedAgents := filterAllowedAgents(target.InstalledAgents, item.entry.Agents)
			if len(allowedAgents) == 0 {
				continue
			}
			gwURL := strings.TrimRight(baseURL, "/") + ProxyPrefix + item.rec.Slug
			headers := map[string]string{}
			if item.rec.RequireAuth && item.payload.GatewayToken != "" {
				headers["Authorization"] = "Bearer " + item.payload.GatewayToken
			}
			for _, agent := range allowedAgents {
				status, syncErr := targetBridge.SyncPluginGatewayMCP(ctx, target.TargetID, agent, item.rec.Slug, gwURL, headers, true)
				if syncErr != nil {
					report.Errors = append(report.Errors, fmt.Sprintf("sync %s/%s/%s: %v", target.TargetID, agent, item.rec.Slug, syncErr))
					continue
				}
				key := fmt.Sprintf("%s/%s/%s", target.TargetID, agent, item.rec.Slug)
				switch status {
				case "synced":
					report.AgentsSynced = append(report.AgentsSynced, key)
				case "unchanged":
					report.AgentsUnchanged = append(report.AgentsUnchanged, key)
				default:
					report.AgentsSkipped = append(report.AgentsSkipped, key)
				}
			}
		}
	}

	sortSyncReport(&report)
	return report
}

func filterAllowedAgents(installed, filter []string) []string {
	if len(filter) == 0 {
		return installed
	}
	allowed := make(map[string]bool, len(filter))
	for _, a := range filter {
		clean := strings.ToLower(strings.TrimSpace(a))
		if clean != "" {
			allowed[clean] = true
		}
	}
	out := make([]string, 0, len(installed))
	for _, a := range installed {
		if allowed[strings.ToLower(strings.TrimSpace(a))] {
			out = append(out, a)
		}
	}
	return out
}

func sortSyncReport(r *PluginMCPSyncReport) {
	sort.Strings(r.RoutesUpserted)
	sort.Strings(r.RoutesUnchanged)
	sort.Strings(r.RoutesPruned)
	sort.Strings(r.SkippedUnconfigured)
	sort.Strings(r.AgentsSynced)
	sort.Strings(r.AgentsUnchanged)
	sort.Strings(r.AgentsSkipped)
	sort.Strings(r.AgentsRemoved)
}
