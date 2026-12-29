package agentcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func flattenStringList(raw any) []string {
	var out []string
	switch v := raw.(type) {
	case string:
		out = append(out, splitCSV(v)...)
	case []string:
		for _, item := range v {
			out = append(out, splitCSV(item)...)
		}
	}
	return out
}

func parseKVAttrs(raw any) map[string]any {
	items, ok := raw.([]string)
	if !ok || len(items) == 0 {
		return nil
	}
	out := make(map[string]any, len(items))
	for _, entry := range items {
		idx := strings.Index(entry, "=")
		if idx <= 0 {
			continue
		}
		k := strings.TrimSpace(entry[:idx])
		v := strings.TrimSpace(entry[idx+1:])
		if k == "" {
			continue
		}
		if strings.EqualFold(v, "null") {
			out[k] = nil
		} else {
			out[k] = v
		}
	}
	return out
}

func buildMindCommand() *commandDefinition {
	mindOverview := &commandDefinition{
		name: "overview",
		help: "Inspect the user's Noosphere (识海): identity, realms, entities, relations, principles, memories, and proposals",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Optional realm ID, slug (work|invest|life), or name"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if v, ok := values["realm"].(string); ok && strings.TrimSpace(v) != "" {
				payload["realm"] = strings.TrimSpace(v)
			}
			return "mind.overview", payload, nil
		},
	}

	mindIdentity := &commandDefinition{
		name: "identity",
		help: "Update the owner's Noosphere digital-self identity, tagline, voice fingerprint, and core values",
		options: []optionDefinition{
			{name: "owner_name", flags: []string{"--name", "--owner-name"}, metavar: "NAME", kind: kindString, help: "Owner display name"},
			{name: "tagline", flags: []string{"--tagline"}, metavar: "TEXT", kind: kindString, help: "Short identity headline / role"},
			{name: "bio", flags: []string{"--bio"}, metavar: "TEXT", kind: kindString, help: "Longer identity bio"},
			{name: "voice_style", flags: []string{"--voice", "--voice-style"}, metavar: "TEXT", kind: kindString, help: "Communication & writing fingerprint"},
			{name: "core_values", flags: []string{"--values", "--core-values"}, metavar: "CSV", kind: kindString, help: "Comma-separated core values"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"owner_name", "tagline", "bio", "voice_style"} {
				if v, ok := values[k].(string); ok {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if v, ok := values["core_values"].(string); ok {
				payload["core_values"] = splitCSV(v)
			}
			if len(payload) == 0 {
				return "", nil, errors.New("at least one identity field (--name, --tagline, --bio, --voice, --values) is required")
			}
			return "mind.identity.set", payload, nil
		},
	}

	realmsList := &commandDefinition{
		name: "list",
		help: "List all Noosphere life realms and isolation policies",
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "mind.realms.list", map[string]any{}, nil
		},
	}
	realmsUpsert := &commandDefinition{
		name: "upsert",
		help: "Create or update a Noosphere life realm (e.g. work, invest, life)",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "ID", kind: kindString, help: "Optional existing realm ID"},
			{name: "slug", flags: []string{"--slug"}, metavar: "SLUG", kind: kindString, help: "Short slug (e.g. work, invest, life)"},
			{name: "name", flags: []string{"--name"}, metavar: "NAME", kind: kindString, required: true, help: "Realm display name"},
			{name: "subtitle", flags: []string{"--subtitle"}, metavar: "TEXT", kind: kindString, help: "Concise subtitle"},
			{name: "description", flags: []string{"--description"}, metavar: "TEXT", kind: kindString, help: "Scope description"},
			{name: "accent", flags: []string{"--accent"}, metavar: "COLOR", kind: kindString, help: "Accent: cobalt | orange | teal | mustard | indigo | slate"},
			{name: "isolation", flags: []string{"--isolation"}, metavar: "MODE", kind: kindString, help: "Isolation: strict (default) | shared"},
			{name: "project_tags", flags: []string{"--project-tags"}, metavar: "CSV", kind: kindString, help: "Comma-separated Astrorder project tags (e.g. 公司)"},
			{name: "project_names", flags: []string{"--project-names"}, metavar: "CSV", kind: kindString, help: "Comma-separated Astrorder project names (e.g. stock)"},
			{name: "no_inject", flags: []string{"--no-auto-inject"}, kind: kindBool, help: "Disable automatic Mind Capsule injection for this realm"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"name": strings.TrimSpace(values["name"].(string))}
			for _, k := range []string{"id", "slug", "subtitle", "description", "accent", "isolation"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if v, ok := values["project_tags"].(string); ok && strings.TrimSpace(v) != "" {
				payload["project_tags"] = splitCSV(v)
			}
			if v, ok := values["project_names"].(string); ok && strings.TrimSpace(v) != "" {
				payload["project_names"] = splitCSV(v)
			}
			if noInj, ok := values["no_inject"].(bool); ok && noInj {
				payload["auto_inject_capsule"] = false
			}
			return "mind.realms.upsert", payload, nil
		},
	}
	realmsProjects := &commandDefinition{
		name: "projects",
		help: "List Astrorder projects matched and unmatched for a Noosphere Realm (excluding managed realm folders)",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Target realm ID, slug (work|invest|life), or name (default work)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if v, ok := values["realm"].(string); ok && strings.TrimSpace(v) != "" {
				payload["realm"] = strings.TrimSpace(v)
			}
			return "mind.realms.projects", payload, nil
		},
	}
	realmsMigrateSession := &commandDefinition{
		name: "migrate-session",
		help: "Natively migrate an existing session into a Noosphere Realm's managed workspace, preserving schedules and optionally rewriting legacy workspace paths",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, required: true, help: "Target realm ID, slug, or name"},
			{name: "agent_id", flags: []string{"--agent-id"}, metavar: "AGENT_ID", kind: kindString, required: true, help: "Agent ID owning the session"},
			{name: "session_id", flags: []string{"--session-id"}, metavar: "SESSION_ID", kind: kindString, required: true, help: "Session ID to migrate"},
			{name: "replace_old_workspace", flags: []string{"--replace-old-workspace"}, metavar: "OLD_WS", kind: kindString, help: "Optional legacy workspace path to replace inside bound schedule prompts"},
			{name: "unbind_legacy_project", flags: []string{"--unbind-legacy-project"}, kind: kindBool, help: "Clear bound_project_key, set bound_project_name='识海', and point bound_workspace to work realm managed workspace"},
			{name: "set_active", flags: []string{"--set-active"}, kind: kindBool, help: "Bind this session as the active sticky session for the Realm in concierge:settings"},
			{name: "ensure_nightly", flags: []string{"--ensure-nightly"}, kind: kindBool, help: "Ensure the Realm's default nightly consolidation schedule exists on this session"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{
				"realm":      strings.TrimSpace(values["realm"].(string)),
				"agent_id":   strings.TrimSpace(values["agent_id"].(string)),
				"session_id": strings.TrimSpace(values["session_id"].(string)),
			}
			if v, ok := values["replace_old_workspace"].(string); ok && strings.TrimSpace(v) != "" {
				payload["replace_old_workspace"] = strings.TrimSpace(v)
			}
			if b, ok := values["unbind_legacy_project"].(bool); ok && b {
				payload["unbind_legacy_project"] = true
			}
			if b, ok := values["set_active"].(bool); ok && b {
				payload["set_active"] = true
			}
			if b, ok := values["ensure_nightly"].(bool); ok && b {
				payload["ensure_nightly"] = true
			}
			return "mind.realms.migrate_session", payload, nil
		},
	}
	mindRealms := &commandDefinition{
		name:     "realms",
		help:     "Manage Noosphere life realms (list, upsert, projects, migrate-session)",
		children: []*commandDefinition{realmsList, realmsUpsert, realmsProjects, realmsMigrateSession},
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "mind.realms.list", map[string]any{}, nil
		},
	}

	entitiesList := &commandDefinition{
		name: "list",
		help: "List or search entities in the Noosphere constellation",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "kind", flags: []string{"--kind", "-k"}, metavar: "KIND", kind: kindString, help: "Entity kind (person|org|project|system|asset|goal|concept|place|habit)"},
			{name: "query", flags: []string{"--query", "-q"}, metavar: "QUERY", kind: kindString, help: "Keyword filter"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"realm", "kind", "query"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			return "mind.entities.list", payload, nil
		},
	}
	entitiesGet := &commandDefinition{
		name: "get",
		help: "Inspect a single entity's dossier (paths, attributes, 1-hop relations, memories) by ID, ref, or name",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "id", flags: []string{"--id"}, metavar: "ID", kind: kindString, help: "Entity ID"},
			{name: "ref", flags: []string{"--ref"}, metavar: "REF", kind: kindString, help: "Symbolic source_ref (e.g. sys:core-api)"},
			{name: "name", flags: []string{"--name", "-n"}, metavar: "NAME", kind: kindString, help: "Entity name or alias"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"realm", "id", "ref", "name"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if payload["id"] == nil && payload["ref"] == nil && payload["name"] == nil {
				return "", nil, errors.New("one of --id, --ref, or --name is required")
			}
			return "mind.entities.get", payload, nil
		},
	}
	entitiesUpsert := &commandDefinition{
		name: "upsert",
		help: "Create or idempotently update an entity in the Noosphere constellation (attributes shallow-merge by default)",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "ID", kind: kindString, help: "Optional existing entity ID"},
			{name: "ref", flags: []string{"--ref"}, metavar: "REF", kind: kindString, help: "Optional stable ref key for idempotent sync (e.g. person:owner)"},
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID (default work)"},
			{name: "kind", flags: []string{"--kind", "-k"}, metavar: "KIND", kind: kindString, help: "Entity kind: person|org|project|system|asset|goal|concept|place|habit"},
			{name: "name", flags: []string{"--name"}, metavar: "NAME", kind: kindString, required: true, help: "Entity name"},
			{name: "summary", flags: []string{"--summary"}, metavar: "TEXT", kind: kindString, help: "Concise entity summary"},
			{name: "status", flags: []string{"--status"}, metavar: "STATUS", kind: kindString, help: "active | watch | blocked | done | archived"},
			{name: "importance", flags: []string{"--importance"}, metavar: "1-5", kind: kindInteger, help: "Importance weight 1..5"},
			{name: "is_self", flags: []string{"--self"}, kind: kindBool, help: "Mark as owner anchor star"},
			{name: "aliases", flags: []string{"--aliases"}, metavar: "CSV", kind: kindString, help: "Comma-separated aliases"},
			{name: "tags", flags: []string{"--tags"}, metavar: "CSV", kind: kindString, help: "Comma-separated tags"},
			{name: "linked_project", flags: []string{"--project"}, metavar: "NAME", kind: kindString, help: "Linked Astrorder project name"},
			{name: "linked_paths", flags: []string{"--linked-paths", "--path"}, metavar: "PATH", kind: kindString, repeatable: true, help: "Linked doc/workspace path(s) (repeatable or comma-separated)"},
			{name: "attr", flags: []string{"--attr"}, metavar: "K=V", kind: kindString, repeatable: true, help: "Shallow-merged attribute key=value (repeatable; use key=null to delete)"},
			{name: "attr_json", flags: []string{"--attr-json"}, metavar: "JSON", kind: kindJSON, help: "Optional JSON object of attributes to shallow-merge"},
			{name: "tone_profile", flags: []string{"--tone"}, metavar: "ROLE", kind: kindString, help: "Communication tone: family|friend|advisor|familiar|team|leadership|vendor|peer"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"name": strings.TrimSpace(values["name"].(string))}
			for _, k := range []string{"id", "ref", "realm", "kind", "summary", "status", "linked_project", "tone_profile"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if imp, ok := values["importance"].(int); ok && imp > 0 {
				payload["importance"] = imp
			}
			if self, ok := values["is_self"].(bool); ok && self {
				payload["is_self"] = true
			}
			if v, ok := values["aliases"].(string); ok && strings.TrimSpace(v) != "" {
				payload["aliases"] = splitCSV(v)
			}
			if v, ok := values["tags"].(string); ok && strings.TrimSpace(v) != "" {
				payload["tags"] = splitCSV(v)
			}
			if paths := flattenStringList(values["linked_paths"]); len(paths) > 0 {
				payload["linked_paths"] = paths
			}
			attrs := map[string]any{}
			if aj, ok := values["attr_json"].(map[string]any); ok {
				for k, v := range aj {
					attrs[k] = v
				}
			}
			for k, v := range parseKVAttrs(values["attr"]) {
				attrs[k] = v
			}
			if len(attrs) > 0 {
				payload["attributes"] = attrs
			}
			return "mind.entities.upsert", payload, nil
		},
	}
	entitiesDelete := &commandDefinition{
		name: "delete",
		help: "Delete an entity by ID",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "ENTITY_ID", kind: kindString, required: true, help: "Entity ID to delete"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			return "mind.entities.delete", map[string]any{"id": strings.TrimSpace(values["id"].(string))}, nil
		},
	}
	mindEntities := &commandDefinition{
		name:     "entities",
		help:     "Manage Noosphere entities (list, get, upsert, delete)",
		children: []*commandDefinition{entitiesList, entitiesGet, entitiesUpsert, entitiesDelete},
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "mind.entities.list", map[string]any{}, nil
		},
	}

	relationsUpsert := &commandDefinition{
		name: "upsert",
		help: "Create or update a directional relation between two entities (by ID, ref, or name)",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID (default work)"},
			{name: "from", flags: []string{"--from"}, metavar: "ENTITY", kind: kindString, required: true, help: "Source entity ID, ref, or name"},
			{name: "to", flags: []string{"--to"}, metavar: "ENTITY", kind: kindString, required: true, help: "Target entity ID, ref, or name"},
			{name: "rel", flags: []string{"--rel"}, metavar: "REL", kind: kindString, required: true, help: "Semantic relation predicate"},
			{name: "label", flags: []string{"--label"}, metavar: "LABEL", kind: kindString, help: "Human-readable relation label"},
			{name: "note", flags: []string{"--note"}, metavar: "TEXT", kind: kindString, help: "Context note"},
			{name: "weight", flags: []string{"--weight"}, metavar: "1-5", kind: kindInteger, help: "Relation strength 1..5"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{
				"from": strings.TrimSpace(values["from"].(string)),
				"to":   strings.TrimSpace(values["to"].(string)),
				"rel":  strings.TrimSpace(values["rel"].(string)),
			}
			for _, k := range []string{"realm", "label", "note"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if w, ok := values["weight"].(int); ok && w > 0 {
				payload["weight"] = w
			}
			return "mind.relations.upsert", payload, nil
		},
	}
	relationsDelete := &commandDefinition{
		name: "delete",
		help: "Delete a relation by ID",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "REL_ID", kind: kindString, required: true, help: "Relation ID to delete"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			return "mind.relations.delete", map[string]any{"id": strings.TrimSpace(values["id"].(string))}, nil
		},
	}
	mindRelations := &commandDefinition{
		name:     "relations",
		help:     "Manage semantic relations between entities (upsert, delete)",
		children: []*commandDefinition{relationsUpsert, relationsDelete},
	}

	memoriesList := &commandDefinition{
		name: "list",
		help: "List episodic memories from the Noosphere Chronicle",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "kind", flags: []string{"--kind", "-k"}, metavar: "KIND", kind: kindString, help: "decision|event|insight|commitment|preference|milestone|note"},
			{name: "query", flags: []string{"--query", "-q"}, metavar: "QUERY", kind: kindString, help: "Keyword filter"},
			{name: "limit", flags: []string{"--limit"}, metavar: "N", kind: kindInteger, help: "Max returned items"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"realm", "kind", "query"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if lim, ok := values["limit"].(int); ok && lim > 0 {
				payload["limit"] = lim
			}
			return "mind.memories.list", payload, nil
		},
	}
	memoriesAddOptions := []optionDefinition{
		{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID (default work)"},
		{name: "kind", flags: []string{"--kind", "-k"}, metavar: "KIND", kind: kindString, help: "decision|event|insight|commitment|preference|milestone|note"},
		{name: "title", flags: []string{"--title"}, metavar: "TITLE", kind: kindString, help: "Short memory headline"},
		{name: "content", flags: []string{"--content", "--text"}, metavar: "TEXT", kind: kindString, required: true, help: "Memory body content"},
		{name: "impact", flags: []string{"--impact"}, metavar: "LEVEL", kind: kindString, help: "high | medium | low"},
		{name: "occurred_at", flags: []string{"--occurred-at"}, metavar: "TIME", kind: kindString, help: "Event occurrence timestamp (YYYY-MM-DD or RFC3339)"},
		{name: "scheduled_date", flags: []string{"--scheduled-date", "--date"}, metavar: "YYYY-MM-DD", kind: kindString, help: "Explicit scheduled date (YYYY-MM-DD) for calendar/conflict tracking"},
		{name: "time_range", flags: []string{"--time-range"}, metavar: "RANGE", kind: kindString, help: "Optional time window (e.g. '09:30-11:30' or '全天')"},
		{name: "time_blocking", flags: []string{"--time-blocking"}, kind: kindBool, help: "Mark as a time-blocking commitment visible to cross-realm schedule conflict radar"},
		{name: "tags", flags: []string{"--tags"}, metavar: "CSV", kind: kindString, help: "Comma-separated tags"},
		{name: "source_ref", flags: []string{"--ref", "--source-ref"}, metavar: "REF", kind: kindString, help: "Stable source_ref for idempotent updates"},
		{name: "entity_refs", flags: []string{"--entities", "--entity-refs"}, metavar: "CSV", kind: kindString, repeatable: true, help: "Linked entity IDs, refs, or names (repeatable or comma-separated)"},
		{name: "supersedes_id", flags: []string{"--supersedes"}, metavar: "ID_OR_REF", kind: kindString, help: "Older memory ID or source_ref superseded by this correction"},
		{name: "superseded_reason", flags: []string{"--supersedes-reason"}, metavar: "TEXT", kind: kindString, help: "Optional reason for superseding the older memory"},
		{name: "status", flags: []string{"--status"}, metavar: "STATUS", kind: kindString, help: "active | superseded | resolved"},
		{name: "pinned", flags: []string{"--pinned"}, kind: kindBool, help: "Pin memory in Chronicle and Mind Capsule"},
	}
	memoriesAddCap := func(values map[string]any, _ Config) (string, map[string]any, error) {
		payload := map[string]any{"content": strings.TrimSpace(values["content"].(string))}
		for _, k := range []string{"realm", "kind", "title", "impact", "occurred_at", "scheduled_date", "time_range", "source_ref", "supersedes_id", "superseded_reason", "status"} {
			if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
				payload[k] = strings.TrimSpace(v)
			}
		}
		if tb, ok := values["time_blocking"].(bool); ok && tb {
			payload["time_blocking"] = true
		}
		if v, ok := values["tags"].(string); ok && strings.TrimSpace(v) != "" {
			payload["tags"] = splitCSV(v)
		}
		if refs := flattenStringList(values["entity_refs"]); len(refs) > 0 {
			payload["entity_refs"] = refs
		}
		if pinned, ok := values["pinned"].(bool); ok && pinned {
			payload["pinned"] = true
		}
		return "mind.memories.add", payload, nil
	}
	memoriesAdd := &commandDefinition{
		name:       "add",
		help:       "Record or idempotently update a memory, decision, schedule event, insight, or correction into the Chronicle",
		options:    memoriesAddOptions,
		capability: memoriesAddCap,
	}
	memoriesDelete := &commandDefinition{
		name: "delete",
		help: "Delete a Chronicle memory by ID",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "MEM_ID", kind: kindString, required: true, help: "Memory ID to delete"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			return "mind.memories.delete", map[string]any{"id": strings.TrimSpace(values["id"].(string))}, nil
		},
	}
	mindCapture := &commandDefinition{
		name:       "capture",
		help:       "Alias for `mind memories add`: record a decision, event, milestone, or fact correction (supports --date, --time-range, --time-blocking, --ref, --entities, --supersedes)",
		options:    memoriesAddOptions,
		capability: memoriesAddCap,
	}
	mindMemories := &commandDefinition{
		name:     "memories",
		help:     "Read, record, and delete Chronicle memories (list, add, delete)",
		children: []*commandDefinition{memoriesList, memoriesAdd, memoriesDelete},
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "mind.memories.list", map[string]any{}, nil
		},
	}

	principlesList := &commandDefinition{
		name: "list",
		help: "List Mind Codex principles (redlines, heuristics, boundaries, voice, values)",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "category", flags: []string{"--category", "-c"}, metavar: "CAT", kind: kindString, help: "redline|heuristic|boundary|voice|value"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"realm", "category"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			return "mind.principles.list", payload, nil
		},
	}
	principlesUpsert := &commandDefinition{
		name: "upsert",
		help: "Create or update a Mind Codex principle",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "ID", kind: kindString, help: "Optional existing principle ID"},
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID or 'universal'"},
			{name: "category", flags: []string{"--category", "-c"}, metavar: "CAT", kind: kindString, help: "redline|heuristic|boundary|voice|value"},
			{name: "title", flags: []string{"--title"}, metavar: "TITLE", kind: kindString, required: true, help: "Principle title"},
			{name: "statement", flags: []string{"--statement", "--text"}, metavar: "TEXT", kind: kindString, required: true, help: "Principle rule statement"},
			{name: "rationale", flags: []string{"--rationale"}, metavar: "TEXT", kind: kindString, help: "Origin or rationale"},
			{name: "confidence", flags: []string{"--confidence"}, metavar: "FLOAT", kind: kindString, help: "Confidence 0.1..1.0"},
			{name: "tags", flags: []string{"--tags"}, metavar: "CSV", kind: kindString, help: "Comma-separated tags"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{
				"title":     strings.TrimSpace(values["title"].(string)),
				"statement": strings.TrimSpace(values["statement"].(string)),
				"active":    true,
			}
			for _, k := range []string{"id", "realm", "category", "rationale"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if rawConf, ok := values["confidence"].(string); ok && strings.TrimSpace(rawConf) != "" {
				if f, err := strconv.ParseFloat(strings.TrimSpace(rawConf), 64); err == nil {
					payload["confidence"] = f
				}
			}
			if v, ok := values["tags"].(string); ok && strings.TrimSpace(v) != "" {
				payload["tags"] = splitCSV(v)
			}
			return "mind.principles.upsert", payload, nil
		},
	}
	principlesDelete := &commandDefinition{
		name: "delete",
		help: "Delete a Mind Codex principle by ID",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "PRIN_ID", kind: kindString, required: true, help: "Principle ID to delete"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			return "mind.principles.delete", map[string]any{"id": strings.TrimSpace(values["id"].(string))}, nil
		},
	}
	mindPrinciples := &commandDefinition{
		name:     "principles",
		help:     "Manage Mind Codex principles (list, upsert, delete)",
		children: []*commandDefinition{principlesList, principlesUpsert, principlesDelete},
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "mind.principles.list", map[string]any{}, nil
		},
	}

	scheduleOptions := []optionDefinition{
		{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Current realm slug/ID to exclude from peer schedule conflict scan"},
		{name: "days", flags: []string{"--days"}, metavar: "DAYS", kind: kindInteger, help: "Forward lookahead window in days (default 14, max 90)"},
	}
	scheduleCap := func(values map[string]any, _ Config) (string, map[string]any, error) {
		payload := map[string]any{}
		if v, ok := values["realm"].(string); ok && strings.TrimSpace(v) != "" {
			payload["realm"] = strings.TrimSpace(v)
		}
		if n, ok := values["days"].(int); ok && n > 0 {
			payload["days"] = n
		}
		return "mind.schedule", payload, nil
	}
	mindSchedule := &commandDefinition{
		name:       "schedule",
		help:       "Check privacy-safe, title-and-date-only cross-realm schedule conflicts across peer Realms, todos, and meeting action items",
		options:    scheduleOptions,
		capability: scheduleCap,
	}
	mindConflicts := &commandDefinition{
		name:       "conflicts",
		help:       "Alias for `mind schedule`: check privacy-safe cross-realm schedule conflicts",
		options:    scheduleOptions,
		capability: scheduleCap,
	}

	proposalsList := &commandDefinition{
		name: "list",
		help: "List Soul Proposals awaiting confirmation",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "status", flags: []string{"--status"}, metavar: "STATUS", kind: kindString, help: "pending (default) | accepted | dismissed | all"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"realm", "status"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			return "mind.proposals.list", payload, nil
		},
	}
	proposalsCreate := &commandDefinition{
		name: "create",
		help: "Stage a clean deduplicated Soul Proposal (memory, relation, principle, entity, or project_binding) for user confirmation",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Target realm ID, slug, or name (default work)"},
			{name: "kind", flags: []string{"--kind", "-k"}, metavar: "KIND", kind: kindString, required: true, help: "memory | relation | principle | entity | project_binding"},
			{name: "title", flags: []string{"--title"}, metavar: "TITLE", kind: kindString, required: true, help: "Concise proposal title"},
			{name: "summary", flags: []string{"--summary"}, metavar: "TEXT", kind: kindString, help: "Clean natural-language summary or rationale"},
			{name: "confidence", flags: []string{"--confidence"}, metavar: "FLOAT", kind: kindString, help: "Optional confidence 0.1..1.0 (default 0.82)"},
			{name: "dedupe_key", flags: []string{"--dedupe-key"}, metavar: "KEY", kind: kindString, help: "Optional deduplication key"},
			{name: "memory_kind", flags: []string{"--memory-kind"}, metavar: "KIND", kind: kindString, help: "Memory kind when --kind memory (decision|event|insight|commitment|preference|milestone|note)"},
			{name: "impact", flags: []string{"--impact"}, metavar: "LEVEL", kind: kindString, help: "Memory impact (high|medium|low)"},
			{name: "project_key", flags: []string{"--project-key"}, metavar: "KEY", kind: kindString, help: "Project key/ID when --kind project_binding"},
			{name: "project_name", flags: []string{"--project-name"}, metavar: "NAME", kind: kindString, help: "Project display name when --kind project_binding"},
			{name: "workspace", flags: []string{"--workspace"}, metavar: "PATH", kind: kindString, help: "Project workspace path when --kind project_binding"},
			{name: "tag", flags: []string{"--tag"}, metavar: "TAG", kind: kindString, help: "Project tag to apply when --kind project_binding"},
			{name: "from_id", flags: []string{"--from-id"}, metavar: "ENTITY_ID", kind: kindString, help: "Source entity ID when --kind relation"},
			{name: "to_id", flags: []string{"--to-id"}, metavar: "ENTITY_ID", kind: kindString, help: "Target entity ID when --kind relation"},
			{name: "rel", flags: []string{"--rel"}, metavar: "REL", kind: kindString, help: "Relation predicate when --kind relation"},
			{name: "label", flags: []string{"--label"}, metavar: "LABEL", kind: kindString, help: "Relation label when --kind relation"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{
				"kind":  strings.TrimSpace(values["kind"].(string)),
				"title": strings.TrimSpace(values["title"].(string)),
			}
			for _, k := range []string{"realm", "summary", "dedupe_key", "memory_kind", "impact", "project_key", "project_name", "workspace", "tag", "from_id", "to_id", "rel", "label"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if rawConf, ok := values["confidence"].(string); ok && strings.TrimSpace(rawConf) != "" {
				if f, err := strconv.ParseFloat(strings.TrimSpace(rawConf), 64); err == nil {
					payload["confidence"] = f
				}
			}
			return "mind.proposals.create", payload, nil
		},
	}
	proposalsResolve := &commandDefinition{
		name: "resolve",
		help: "Accept or dismiss one or more Soul Proposals (single --id, batch --ids, or --all-pending)",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "PROP_ID", kind: kindString, help: "Single proposal ID"},
			{name: "ids", flags: []string{"--ids"}, metavar: "CSV", kind: kindString, repeatable: true, help: "Batch proposal IDs (repeatable or comma-separated)"},
			{name: "all_pending", flags: []string{"--all-pending"}, kind: kindBool, help: "Apply action to all pending proposals in the realm"},
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Optional realm slug/ID (used with --all-pending)"},
			{name: "action", flags: []string{"--action"}, metavar: "ACTION", kind: kindString, required: true, help: "accept | dismiss"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			action := strings.TrimSpace(values["action"].(string))
			ids := flattenStringList(values["ids"])
			allPending, _ := values["all_pending"].(bool)
			singleID, _ := values["id"].(string)
			singleID = strings.TrimSpace(singleID)
			if len(ids) > 0 || allPending {
				payload := map[string]any{"action": action}
				if len(ids) > 0 {
					payload["ids"] = ids
				}
				if allPending {
					payload["all_pending"] = true
				}
				if rm, ok := values["realm"].(string); ok && strings.TrimSpace(rm) != "" {
					payload["realm"] = strings.TrimSpace(rm)
				}
				return "mind.proposals.batch_resolve", payload, nil
			}
			if singleID == "" {
				return "", nil, errors.New("one of --id, --ids, or --all-pending is required")
			}
			return "mind.proposals.resolve", map[string]any{
				"id":     singleID,
				"action": action,
			}, nil
		},
	}
	mindProposals := &commandDefinition{
		name:     "proposals",
		help:     "Review and stage distilled Soul Proposals (list, create, resolve)",
		children: []*commandDefinition{proposalsList, proposalsCreate, proposalsResolve},
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "mind.proposals.list", map[string]any{}, nil
		},
	}

	mindBatch := &commandDefinition{
		name: "batch",
		help: "Bulk-upsert identity, realms, entities, relations, principles, and memories from a UTF-8 JSON file or --stdin",
		options: []optionDefinition{
			{name: "file", flags: []string{"--file", "-f"}, metavar: "JSON_PATH", kind: kindString, help: "Path to UTF-8 JSON file matching mind.batch schema"},
			{name: "stdin", flags: []string{"--stdin"}, kind: kindBool, help: "Read UTF-8 batch JSON directly from stdin without creating a temp file"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			useStdin, _ := values["stdin"].(bool)
			path, _ := values["file"].(string)
			path = strings.TrimSpace(path)
			var raw []byte
			var err error
			if useStdin || path == "-" {
				raw, err = io.ReadAll(os.Stdin)
				if err != nil {
					return "", nil, fmt.Errorf("read batch JSON from stdin: %w", err)
				}
			} else {
				if path == "" {
					return "", nil, errors.New("--file <PATH> or --stdin is required")
				}
				raw, err = os.ReadFile(path)
				if err != nil {
					return "", nil, fmt.Errorf("read batch file %s: %w", path, err)
				}
			}
			raw = []byte(strings.TrimPrefix(string(raw), "\uFEFF"))
			var payload map[string]any
			if err := json.Unmarshal(raw, &payload); err != nil {
				return "", nil, fmt.Errorf("parse batch JSON: %w", err)
			}
			return "mind.batch", payload, nil
		},
	}

	mindCapsule := &commandDefinition{
		name: "capsule",
		help: "Synthesize a realm-isolated Mind Capsule prompt for Agent context grounding",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "project", flags: []string{"--project", "-p"}, metavar: "PROJECT", kind: kindString, help: "Astrorder project name"},
			{name: "query", flags: []string{"--query", "-q"}, metavar: "QUERY", kind: kindString, help: "Topic/question for relevance ranking"},
			{name: "max_chars", flags: []string{"--max-chars"}, metavar: "N", kind: kindInteger, help: "Character budget (default 2200)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"realm", "project", "query"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if n, ok := values["max_chars"].(int); ok && n > 0 {
				payload["max_chars"] = n
			}
			return "mind.capsule", payload, nil
		},
	}

	mindAssimilate := &commandDefinition{
		name: "assimilate",
		help: "Distill new Soul Proposals from recent todo calibrations, meetings, and realm sessions",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Target realm slug/ID (default work)"},
			{name: "since", flags: []string{"--since"}, metavar: "WINDOW", kind: kindString, help: "Lookback window (e.g. 7d, 48h, RFC3339)"},
			{name: "auto_commit", flags: []string{"--auto-commit"}, kind: kindBool, help: "Immediately commit high-confidence proposals"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"realm", "since"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if ac, ok := values["auto_commit"].(bool); ok && ac {
				payload["auto_commit"] = true
			}
			return "mind.assimilate", payload, nil
		},
	}

	mindMirror := &commandDefinition{
		name: "mirror",
		help: "Reason over a decision or dilemma as the owner's calibrated digital self (Mirror Mode)",
		options: []optionDefinition{
			{name: "prompt", flags: []string{"--prompt", "-p"}, metavar: "TEXT", kind: kindString, required: true, help: "Question or dilemma to evaluate"},
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "mode", flags: []string{"--mode"}, metavar: "MODE", kind: kindString, help: "local | llm"},
			{name: "save", flags: []string{"--save"}, kind: kindBool, help: "Save the Mirror insight to Chronicle"},
			{name: "allow_external_llm", flags: []string{"--allow-external-llm"}, kind: kindBool, help: "Explicitly allow sending sensitive/work realm capsule to an unmasked external LLM"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"prompt": strings.TrimSpace(values["prompt"].(string))}
			if v, ok := values["realm"].(string); ok && strings.TrimSpace(v) != "" {
				payload["realm"] = strings.TrimSpace(v)
			}
			if v, ok := values["mode"].(string); ok && strings.TrimSpace(v) != "" {
				payload["mode"] = strings.TrimSpace(v)
			}
			if save, ok := values["save"].(bool); ok && save {
				payload["save_as_memory"] = true
			}
			if allow, ok := values["allow_external_llm"].(bool); ok && allow {
				payload["allow_external_llm"] = true
			}
			return "mind.mirror", payload, nil
		},
	}

	mindLoopsResolve := &commandDefinition{
		name: "resolve",
		help: "Close, delegate (low-touch watch), restore, snooze, or draft a follow-up nudge for an open loop",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id", "--loop-id"}, metavar: "LOOP_ID", kind: kindString, required: true, help: "Open loop ID"},
			{name: "action", flags: []string{"--action"}, metavar: "ACTION", kind: kindString, required: true, help: "close | delegate | restore | snooze | draft_nudge"},
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "note", flags: []string{"--note"}, metavar: "TEXT", kind: kindString, help: "Optional note"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{
				"loop_id": strings.TrimSpace(values["id"].(string)),
				"action":  strings.TrimSpace(values["action"].(string)),
			}
			for _, k := range []string{"realm", "note"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			return "mind.loops.resolve", payload, nil
		},
	}
	mindLoops := &commandDefinition{
		name:     "loops",
		help:     "Inspect open commitments, delegated watch items, and blockers (or resolve/delegate a loop)",
		children: []*commandDefinition{mindLoopsResolve},
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if v, ok := values["realm"].(string); ok && strings.TrimSpace(v) != "" {
				payload["realm"] = strings.TrimSpace(v)
			}
			return "mind.loops", payload, nil
		},
	}

	mindBriefingPublish := &commandDefinition{
		name: "publish",
		help: "Publish a synthesized executive briefing from this session onto the Noosphere home briefing card",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID (default work)"},
			{name: "kind", flags: []string{"--kind", "-k"}, metavar: "KIND", kind: kindString, help: "morning | evening | pre_meeting"},
			{name: "title", flags: []string{"--title", "-t"}, metavar: "TITLE", kind: kindString, required: true, help: "Briefing headline"},
			{name: "subtitle", flags: []string{"--subtitle"}, metavar: "TEXT", kind: kindString, help: "Short subtitle"},
			{name: "summary", flags: []string{"--summary", "--text"}, metavar: "TEXT", kind: kindString, help: "Briefing executive summary"},
			{name: "file", flags: []string{"--file", "-f"}, metavar: "PATH", kind: kindString, help: "Optional UTF-8 file for summary body"},
			{name: "actions", flags: []string{"--action-item", "--actions"}, metavar: "ITEM", kind: kindString, repeatable: true, help: "Recommended action item(s) (repeatable)"},
			{name: "topic", flags: []string{"--topic"}, metavar: "TOPIC", kind: kindString, help: "Optional meeting topic"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"title": strings.TrimSpace(values["title"].(string))}
			for _, k := range []string{"realm", "kind", "subtitle", "summary", "topic"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if fp, ok := values["file"].(string); ok && strings.TrimSpace(fp) != "" {
				raw, err := os.ReadFile(strings.TrimSpace(fp))
				if err != nil {
					return "", nil, fmt.Errorf("read briefing file: %w", err)
				}
				payload["summary"] = strings.TrimSpace(string(raw))
			}
			if acts, ok := values["actions"].([]string); ok && len(acts) > 0 {
				cleaned := make([]string, 0, len(acts))
				for _, a := range acts {
					if t := strings.TrimSpace(a); t != "" {
						cleaned = append(cleaned, t)
					}
				}
				if len(cleaned) > 0 {
					payload["recommended_actions"] = cleaned
				}
			}
			return "mind.briefing.publish", payload, nil
		},
	}
	mindBriefing := &commandDefinition{
		name:     "briefing",
		help:     "Generate or publish a Pre-Meeting Dossier or Morning/Evening Briefing",
		children: []*commandDefinition{mindBriefingPublish},
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "kind", flags: []string{"--kind", "-k"}, metavar: "KIND", kind: kindString, help: "pre_meeting | morning | evening"},
			{name: "topic", flags: []string{"--topic", "-t"}, metavar: "TOPIC", kind: kindString, help: "Meeting topic or focus"},
			{name: "participants", flags: []string{"--participants"}, metavar: "NAMES", kind: kindString, help: "Comma-separated participant names"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"realm", "kind", "topic", "participants"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			return "mind.briefing", payload, nil
		},
	}

	mindCouncil := &commandDefinition{
		name: "council",
		help: "Convene the 3-perspective Council of Minds debate and synthesize an owner Decision Matrix",
		options: []optionDefinition{
			{name: "prompt", flags: []string{"--prompt", "-p"}, metavar: "TEXT", kind: kindString, required: true, help: "Dilemma or decision question"},
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "mode", flags: []string{"--mode"}, metavar: "MODE", kind: kindString, help: "local | llm"},
			{name: "allow_external_llm", flags: []string{"--allow-external-llm"}, kind: kindBool, help: "Explicitly allow unmasked external LLM on sensitive realm"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"prompt": strings.TrimSpace(values["prompt"].(string))}
			if v, ok := values["realm"].(string); ok && strings.TrimSpace(v) != "" {
				payload["realm"] = strings.TrimSpace(v)
			}
			if v, ok := values["mode"].(string); ok && strings.TrimSpace(v) != "" {
				payload["mode"] = strings.TrimSpace(v)
			}
			if allow, ok := values["allow_external_llm"].(bool); ok && allow {
				payload["allow_external_llm"] = true
			}
			return "mind.council", payload, nil
		},
	}

	mindDecisionsList := &commandDefinition{
		name: "list",
		help: "List formal decisions and due outcome calibrations",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "status", flags: []string{"--status"}, metavar: "STATUS", kind: kindString, help: "pending | due | calibrated"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"realm", "status"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			return "mind.decisions.list", payload, nil
		},
	}

	mindDecisionsLog := &commandDefinition{
		name: "log",
		help: "Record a formal owner decision with a 7/14/30-day calibration checkpoint",
		options: []optionDefinition{
			{name: "title", flags: []string{"--title", "-t"}, metavar: "TITLE", kind: kindString, required: true, help: "Decision title"},
			{name: "verdict", flags: []string{"--verdict", "-v"}, metavar: "VERDICT", kind: kindString, required: true, help: "Decision verdict"},
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "review_days", flags: []string{"--review-days"}, metavar: "DAYS", kind: kindInteger, help: "Review checkpoint days (default 14)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{
				"title":   strings.TrimSpace(values["title"].(string)),
				"verdict": strings.TrimSpace(values["verdict"].(string)),
			}
			if v, ok := values["realm"].(string); ok && strings.TrimSpace(v) != "" {
				payload["realm"] = strings.TrimSpace(v)
			}
			if n, ok := values["review_days"].(int); ok && n > 0 {
				payload["review_days"] = n
			}
			return "mind.decisions.log", payload, nil
		},
	}

	mindDecisionsCalibrate := &commandDefinition{
		name: "calibrate",
		help: "Calibrate a formal decision outcome (accurate | partial | regret) and evolve linked principle confidence",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id", "--decision-id"}, metavar: "DEC_ID", kind: kindString, required: true, help: "Decision ID to calibrate"},
			{name: "outcome", flags: []string{"--outcome", "-o"}, metavar: "OUTCOME", kind: kindString, required: true, help: "accurate | partial | regret"},
			{name: "lesson", flags: []string{"--lesson", "-l"}, metavar: "TEXT", kind: kindString, help: "Optional calibration lesson or reflection"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{
				"id":      strings.TrimSpace(values["id"].(string)),
				"outcome": strings.TrimSpace(values["outcome"].(string)),
			}
			if v, ok := values["lesson"].(string); ok && strings.TrimSpace(v) != "" {
				payload["lesson"] = strings.TrimSpace(v)
			}
			return "mind.decisions.calibrate", payload, nil
		},
	}

	mindDecisions := &commandDefinition{
		name:     "decisions",
		help:     "Manage formal decision logs and calibration checkpoints (list, log, calibrate)",
		children: []*commandDefinition{mindDecisionsList, mindDecisionsLog, mindDecisionsCalibrate},
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "mind.decisions.list", map[string]any{}, nil
		},
	}

	mindPreFlightResolve := &commandDefinition{
		name: "resolve",
		help: "Approve, reject, dismiss, or execute a dynamic option on a Pre-Flight Decision Pack by ID",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "PACK_ID", kind: kindString, required: true, help: "Pre-flight pack ID"},
			{name: "action", flags: []string{"--action"}, metavar: "ACTION", kind: kindString, help: "approve | reject | dismiss | defer | dispatch_fix | escalate_council"},
			{name: "option_id", flags: []string{"--option-id"}, metavar: "OPTION_ID", kind: kindString, help: "Dynamic option ID from pack.options"},
			{name: "user_input", flags: []string{"--user-input"}, metavar: "TEXT", kind: kindString, help: "Approval comment or reply forwarded to the external tool"},
			{name: "user_reason", flags: []string{"--user-reason"}, metavar: "TEXT", kind: kindString, help: "Decision rationale recorded for Brain learning"},
			{name: "field", flags: []string{"--field"}, metavar: "K=V", kind: kindString, repeatable: true, help: "Form dropdown selection key=value (repeatable, e.g. --field \"影响范围=三级\")"},
			{name: "form_values", flags: []string{"--form-values"}, metavar: "JSON", kind: kindJSON, help: "Optional JSON object of form dropdown selections"},
			{name: "note", flags: []string{"--note"}, metavar: "TEXT", kind: kindString, help: "Optional decision note"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			action := ""
			if v, ok := values["action"].(string); ok {
				action = strings.TrimSpace(v)
			}
			optionID := ""
			if v, ok := values["option_id"].(string); ok {
				optionID = strings.TrimSpace(v)
			}
			if action == "" && optionID == "" {
				return "", nil, fmt.Errorf("missing required flag --action or --option-id")
			}
			payload := map[string]any{
				"id": strings.TrimSpace(values["id"].(string)),
			}
			if action != "" {
				payload["action"] = action
			}
			if optionID != "" {
				payload["option_id"] = optionID
			}
			for _, k := range []string{"note", "user_input", "user_reason"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			formValues := map[string]any{}
			if fv, ok := values["form_values"].(map[string]any); ok {
				for k, v := range fv {
					ck := strings.TrimSpace(k)
					if ck != "" && v != nil && strings.TrimSpace(fmt.Sprint(v)) != "" {
						formValues[ck] = strings.TrimSpace(fmt.Sprint(v))
					}
				}
			}
			for k, v := range parseKVAttrs(values["field"]) {
				ck := strings.TrimSpace(k)
				if ck != "" && v != nil && strings.TrimSpace(fmt.Sprint(v)) != "" {
					formValues[ck] = strings.TrimSpace(fmt.Sprint(v))
				}
			}
			if len(formValues) > 0 {
				payload["form_values"] = formValues
			}
			return "mind.preflight.resolve", payload, nil
		},
	}
	mindPreFlightReconcile := &commandDefinition{
		name: "reconcile",
		help: "Auto-dismiss stale pending OA/sentinel Pre-Flight Packs no longer in the active list",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "source", flags: []string{"--source"}, metavar: "SOURCE", kind: kindString, help: "Source (default oa_sentinel)"},
			{name: "active", flags: []string{"--active"}, metavar: "CSV", kind: kindString, repeatable: true, help: "Currently active ticket titles/keywords to retain"},
			{name: "note", flags: []string{"--note"}, metavar: "TEXT", kind: kindString, help: "Optional dismissal reason"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{
				"active_keywords": flattenStringList(values["active"]),
			}
			for _, k := range []string{"realm", "source", "note"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			return "mind.preflight.reconcile", payload, nil
		},
	}
	mindPreFlight := &commandDefinition{
		name:     "preflight",
		help:     "List, resolve, or reconcile autonomous OA/approval/CI Pre-Flight Decision Packs",
		children: []*commandDefinition{mindPreFlightResolve, mindPreFlightReconcile},
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "status", flags: []string{"--status"}, metavar: "STATUS", kind: kindString, help: "pending | approved | rejected | dispatched | dismissed"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"realm", "status"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			return "mind.preflight.list", payload, nil
		},
	}

	mindCasesList := &commandDefinition{
		name: "list",
		help: "List structured DecisionCases (brain suggestions vs owner choices and override reasons)",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "mount_id", flags: []string{"--mount-id"}, metavar: "MOUNT_ID", kind: kindString, help: "Optional tool mount ID filter"},
			{name: "limit", flags: []string{"--limit"}, metavar: "N", kind: kindInteger, help: "Max decision cases to return (default 50)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"realm", "mount_id"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if n, ok := values["limit"].(int); ok && n > 0 {
				payload["limit"] = n
			}
			return "mind.cases.list", payload, nil
		},
	}
	mindCases := &commandDefinition{
		name:     "cases",
		help:     "Inspect structured DecisionCases & human override corrections (list)",
		children: []*commandDefinition{mindCasesList},
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "mount_id", flags: []string{"--mount-id"}, metavar: "MOUNT_ID", kind: kindString, help: "Optional tool mount ID filter"},
			{name: "limit", flags: []string{"--limit"}, metavar: "N", kind: kindInteger, help: "Max decision cases to return"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"realm", "mount_id"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if n, ok := values["limit"].(int); ok && n > 0 {
				payload["limit"] = n
			}
			return "mind.cases.list", payload, nil
		},
	}

	mindMountsList := &commandDefinition{
		name: "list",
		help: "List Noosphere ToolMounts binding live Astrorder connectors/resources to Realms",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if v, ok := values["realm"].(string); ok && strings.TrimSpace(v) != "" {
				payload["realm"] = strings.TrimSpace(v)
			}
			return "mind.mounts.list", payload, nil
		},
	}
	mindMounts := &commandDefinition{
		name:     "mounts",
		help:     "Inspect Noosphere ToolMounts and per-mount agreement stats (list)",
		children: []*commandDefinition{mindMountsList},
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if v, ok := values["realm"].(string); ok && strings.TrimSpace(v) != "" {
				payload["realm"] = strings.TrimSpace(v)
			}
			return "mind.mounts.list", payload, nil
		},
	}

	mindDream := &commandDefinition{
		name: "dream",
		help: "Run the Nightly Consolidation / Dreaming cycle immediately",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "warm_briefing", flags: []string{"--warm-briefing"}, kind: kindBool, help: "Also warm the morning battle briefing"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if v, ok := values["realm"].(string); ok && strings.TrimSpace(v) != "" {
				payload["realm"] = strings.TrimSpace(v)
			}
			if wb, ok := values["warm_briefing"].(bool); ok && wb {
				payload["warm_briefing"] = true
			}
			return "mind.dream", payload, nil
		},
	}

	mindGraphRAG := &commandDefinition{
		name: "graphrag",
		help: "Run V4 Hybrid Temporal Causal Graph-RAG multi-hop search",
		options: []optionDefinition{
			{name: "query", flags: []string{"--query", "-q"}, metavar: "QUERY", kind: kindString, required: true, help: "Search query"},
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"query": strings.TrimSpace(values["query"].(string))}
			if v, ok := values["realm"].(string); ok && strings.TrimSpace(v) != "" {
				payload["realm"] = strings.TrimSpace(v)
			}
			return "mind.graphrag", payload, nil
		},
	}

	mindPulse := &commandDefinition{
		name: "pulse",
		help: "Compute Living Entity Pulse (reliability, temperature, two-way leverage) by ID, ref, or name",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id", "--entity-id"}, metavar: "ENTITY_ID", kind: kindString, help: "Target entity ID"},
			{name: "ref", flags: []string{"--ref"}, metavar: "REF", kind: kindString, help: "Target entity symbolic source_ref"},
			{name: "name", flags: []string{"--name", "-n"}, metavar: "NAME", kind: kindString, help: "Target entity name or alias"},
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if v, ok := values["id"].(string); ok && strings.TrimSpace(v) != "" {
				payload["entity_id"] = strings.TrimSpace(v)
			}
			for _, k := range []string{"ref", "name", "realm"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if payload["entity_id"] == nil && payload["ref"] == nil && payload["name"] == nil {
				return "", nil, errors.New("one of --id, --ref, or --name is required")
			}
			return "mind.pulse", payload, nil
		},
	}

	mindDomino := &commandDefinition{
		name: "domino",
		help: "Run 1~3 hop Star Map Domino Blast-Radius Risk Simulation by ID, ref, or name",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id", "--entity-id"}, metavar: "ENTITY_ID", kind: kindString, help: "Source entity ID"},
			{name: "ref", flags: []string{"--ref"}, metavar: "REF", kind: kindString, help: "Source entity symbolic source_ref"},
			{name: "name", flags: []string{"--name", "-n"}, metavar: "NAME", kind: kindString, help: "Source entity name or alias"},
			{name: "scenario", flags: []string{"--scenario", "-s"}, metavar: "SCENARIO", kind: kindString, help: "Disruption scenario"},
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if v, ok := values["id"].(string); ok && strings.TrimSpace(v) != "" {
				payload["entity_id"] = strings.TrimSpace(v)
			}
			for _, k := range []string{"ref", "name", "scenario", "realm"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if payload["entity_id"] == nil && payload["ref"] == nil && payload["name"] == nil {
				return "", nil, errors.New("one of --id, --ref, or --name is required")
			}
			return "mind.domino", payload, nil
		},
	}

	mindReflexRun := &commandDefinition{
		name: "run",
		help: "Trigger a Standing Order immediately",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id", "--order-id"}, metavar: "ORDER_ID", kind: kindString, required: true, help: "Standing Order ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			return "mind.reflex.run", map[string]any{"order_id": strings.TrimSpace(values["id"].(string))}, nil
		},
	}

	mindReflex := &commandDefinition{
		name:     "reflex",
		help:     "List or trigger autonomous Standing Orders",
		children: []*commandDefinition{mindReflexRun},
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if v, ok := values["realm"].(string); ok && strings.TrimSpace(v) != "" {
				payload["realm"] = strings.TrimSpace(v)
			}
			return "mind.reflex.list", payload, nil
		},
	}

	mindGhostwrite := &commandDefinition{
		name: "ghostwrite",
		help: "Draft 3 zero-cliché owner-style replies calibrated to counterparty intimacy/role and saved voice samples",
		options: []optionDefinition{
			{name: "intent", flags: []string{"--intent", "-i"}, metavar: "INTENT", kind: kindString, required: true, help: "Core message intent"},
			{name: "target", flags: []string{"--target", "-t"}, metavar: "NAME", kind: kindString, help: "Target person/org name"},
			{name: "role", flags: []string{"--role"}, metavar: "ROLE", kind: kindString, help: "auto | family | friend | advisor | familiar | leadership | vendor | team | peer"},
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "allow_external_llm", flags: []string{"--allow-external-llm"}, kind: kindBool, help: "Explicitly allow unmasked external LLM polishing on sensitive realms"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"intent": strings.TrimSpace(values["intent"].(string))}
			if v, ok := values["target"].(string); ok && strings.TrimSpace(v) != "" {
				payload["target_name"] = strings.TrimSpace(v)
			}
			if v, ok := values["role"].(string); ok && strings.TrimSpace(v) != "" {
				payload["audience_role"] = strings.TrimSpace(v)
			}
			if v, ok := values["realm"].(string); ok && strings.TrimSpace(v) != "" {
				payload["realm"] = strings.TrimSpace(v)
			}
			if allow, ok := values["allow_external_llm"].(bool); ok && allow {
				payload["allow_external_llm"] = true
			}
			return "mind.ghostwrite", payload, nil
		},
	}

	styleSamplesList := &commandDefinition{
		name: "samples",
		help: "List saved authentic owner voice samples",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "target", flags: []string{"--target", "-t"}, metavar: "NAME", kind: kindString, help: "Optional person name or role filter"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"realm", "target"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			return "mind.style.samples.list", payload, nil
		},
	}
	styleSampleAdd := &commandDefinition{
		name: "sample-add",
		help: "Save a real verbatim owner message as a Style DNA reference sample",
		options: []optionDefinition{
			{name: "text", flags: []string{"--text", "--sample"}, metavar: "TEXT", kind: kindString, required: true, help: "Verbatim message text written by the owner"},
			{name: "target", flags: []string{"--target", "-t"}, metavar: "NAME", kind: kindString, help: "Counterparty name (e.g. 张工)"},
			{name: "role", flags: []string{"--role"}, metavar: "ROLE", kind: kindString, help: "family | friend | advisor | familiar | team | leadership | vendor | peer"},
			{name: "channel", flags: []string{"--channel"}, metavar: "CHAN", kind: kindString, help: "wechat | dingtalk | email"},
			{name: "note", flags: []string{"--note"}, metavar: "TEXT", kind: kindString, help: "Optional style note"},
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"sample_text": strings.TrimSpace(values["text"].(string))}
			if v, ok := values["target"].(string); ok && strings.TrimSpace(v) != "" {
				payload["target_name"] = strings.TrimSpace(v)
			}
			if v, ok := values["role"].(string); ok && strings.TrimSpace(v) != "" {
				payload["audience_role"] = strings.TrimSpace(v)
			}
			for _, k := range []string{"channel", "note", "realm"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			return "mind.style.samples.add", payload, nil
		},
	}
	styleSampleDelete := &commandDefinition{
		name: "sample-delete",
		help: "Delete a saved voice sample by ID",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "SAMPLE_ID", kind: kindString, required: true, help: "Voice sample ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			return "mind.style.samples.delete", map[string]any{"id": strings.TrimSpace(values["id"].(string))}, nil
		},
	}
	mindStyle := &commandDefinition{
		name:     "style",
		help:     "Manage authentic owner Voice Samples for Style DNA & Ghostwriting (samples, sample-add, sample-delete)",
		children: []*commandDefinition{styleSamplesList, styleSampleAdd, styleSampleDelete},
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "mind.style.samples.list", map[string]any{}, nil
		},
	}

	mindSayDo := &commandDefinition{
		name: "saydo",
		help: "Run Say-Do Gap executive audit comparing behavior vs stated principles",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "days", flags: []string{"--days"}, metavar: "DAYS", kind: kindInteger, help: "Lookback days (default 14)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if v, ok := values["realm"].(string); ok && strings.TrimSpace(v) != "" {
				payload["realm"] = strings.TrimSpace(v)
			}
			if n, ok := values["days"].(int); ok && n > 0 {
				payload["days"] = n
			}
			return "mind.saydo", payload, nil
		},
	}

	mindWarRoom := &commandDefinition{
		name: "warroom",
		help: "Launch an Executive War Room parallel mission or list recent missions",
		options: []optionDefinition{
			{name: "objective", flags: []string{"--objective", "-o"}, metavar: "OBJECTIVE", kind: kindString, help: "Complex mission objective"},
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"objective", "realm"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			return "mind.warroom", payload, nil
		},
	}

	mindCoPilot := &commandDefinition{
		name: "copilot",
		help: "Evaluate a meeting utterance for live redline alerts and verbal commitments",
		options: []optionDefinition{
			{name: "text", flags: []string{"--text", "-t"}, metavar: "TEXT", kind: kindString, required: true, help: "Utterance text"},
			{name: "speaker", flags: []string{"--speaker", "-s"}, metavar: "SPEAKER", kind: kindString, help: "Speaker name"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"text": strings.TrimSpace(values["text"].(string))}
			if v, ok := values["speaker"].(string); ok && strings.TrimSpace(v) != "" {
				payload["speaker"] = strings.TrimSpace(v)
			}
			return "mind.copilot", payload, nil
		},
	}

	mindRecall := &commandDefinition{
		name: "recall",
		help: "On-demand unified RRF hybrid recall (Vector + FTS5 BM25 + Graph Diffusion) across L1 cognitive memory and L2 Knowledge Vault",
		options: []optionDefinition{
			{name: "query", flags: []string{"--query", "-q"}, metavar: "QUERY", kind: kindString, required: true, help: "Natural language or keyword query"},
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Optional realm ID, slug (work|invest|life), or name"},
			{name: "project", flags: []string{"--project", "-p"}, metavar: "PROJECT", kind: kindString, help: "Optional project key/name to boost matching project L2 knowledge"},
			{name: "workspace", flags: []string{"--workspace", "-w"}, metavar: "PATH", kind: kindString, help: "Optional workspace path used to infer Realm & project scope"},
			{name: "layer", flags: []string{"--layer"}, metavar: "LAYER", kind: kindString, help: "Layer filter: all (default) | l1 | l2"},
			{name: "detail", flags: []string{"--detail"}, metavar: "DETAIL", kind: kindString, help: "Detail level: l0 (default, compact summary) | l1 | full"},
			{name: "limit", flags: []string{"--limit", "-n"}, metavar: "N", kind: kindInteger, help: "Max recall hits (default 8)"},
			{name: "include_stale", flags: []string{"--include-stale"}, kind: kindBool, help: "Include stale/superseded items in recall results"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"query": strings.TrimSpace(values["query"].(string))}
			for _, k := range []string{"realm", "project", "workspace", "layer", "detail"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if n, ok := values["limit"].(int); ok && n > 0 {
				payload["limit"] = n
			}
			if b, ok := values["include_stale"].(bool); ok && b {
				payload["include_stale"] = true
			}
			return "mind.recall", payload, nil
		},
	}

	buildKnowledgeUpsertOptions := func(requireTopic bool) []optionDefinition {
		return []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "ID", kind: kindString, help: "Optional existing knowledge ID (know_...)"},
			{name: "topic", flags: []string{"--topic", "--topic-key"}, metavar: "TOPIC_KEY", kind: kindString, required: requireTopic, help: "Stable topic key for in-place overwrite (e.g. k8s-oom-triage)"},
			{name: "title", flags: []string{"--title"}, metavar: "TITLE", kind: kindString, required: true, help: "Concise knowledge title"},
			{name: "summary", flags: []string{"--summary", "--l0"}, metavar: "L0", kind: kindString, help: "Crisp <=120 char L0 summary shown in mind recall"},
			{name: "overview", flags: []string{"--overview", "--l1"}, metavar: "L1", kind: kindString, help: "Optional <=500 char L1 overview bullets"},
			{name: "body", flags: []string{"--body", "--content"}, metavar: "CONTENT", kind: kindString, help: "Distilled Markdown knowledge body (never raw chat logs)"},
			{name: "body_file", flags: []string{"--body-file"}, metavar: "PATH", kind: kindString, help: "Read knowledge body from UTF-8 Markdown file"},
			{name: "kind", flags: []string{"--kind", "-k"}, metavar: "KIND", kind: kindString, help: "Kind: experience (default) | pattern | guide | project_rule | reference"},
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Optional realm slug/ID (or universal)"},
			{name: "project", flags: []string{"--project", "-p"}, metavar: "PROJECT", kind: kindString, help: "Optional project key (empty for cross-project knowledge)"},
			{name: "tags", flags: []string{"--tags"}, metavar: "CSV", kind: kindString, help: "Comma-separated tags"},
			{name: "supersedes", flags: []string{"--supersedes"}, metavar: "ID_OR_TOPIC", kind: kindString, help: "Optional old knowledge ID or topic_key to mark superseded"},
			{name: "source_ref", flags: []string{"--source-ref", "--ref"}, metavar: "REF", kind: kindString, help: "Optional idempotent source_ref"},
		}
	}
	knowledgeUpsertHandler := func(values map[string]any, _ Config) (string, map[string]any, error) {
		payload := map[string]any{
			"title": strings.TrimSpace(values["title"].(string)),
		}
		for _, k := range []string{"id", "topic", "summary", "overview", "kind", "realm", "project", "supersedes", "source_ref"} {
			if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
				if k == "supersedes" {
					payload["supersedes_id"] = strings.TrimSpace(v)
				} else {
					payload[k] = strings.TrimSpace(v)
				}
			}
		}
		bodyText := ""
		if v, ok := values["body"].(string); ok && strings.TrimSpace(v) != "" {
			bodyText = strings.TrimSpace(v)
		}
		if path, ok := values["body_file"].(string); ok && strings.TrimSpace(path) != "" {
			raw, err := os.ReadFile(strings.TrimSpace(path))
			if err != nil {
				return "", nil, fmt.Errorf("read --body-file: %w", err)
			}
			bodyText = strings.TrimSpace(strings.TrimPrefix(string(raw), "\ufeff"))
		}
		if bodyText != "" {
			payload["body"] = bodyText
		}
		if v, ok := values["tags"].(string); ok && strings.TrimSpace(v) != "" {
			payload["tags"] = splitCSV(v)
		}
		return "mind.knowledge.upsert", payload, nil
	}

	mindLearn := &commandDefinition{
		name:       "learn",
		help:       "Distill and upsert a reusable troubleshooting pattern, engineering experience, guide, or project rule into L2 Knowledge Vault (updates in-place by --topic)",
		options:    buildKnowledgeUpsertOptions(true),
		capability: knowledgeUpsertHandler,
	}

	knowledgeList := &commandDefinition{
		name: "list",
		help: "List L2 Knowledge Vault entries with optional Realm, project, kind, status, and keyword filters",
		options: []optionDefinition{
			{name: "realm", flags: []string{"--realm", "-r"}, metavar: "REALM", kind: kindString, help: "Realm slug/ID"},
			{name: "project", flags: []string{"--project", "-p"}, metavar: "PROJECT", kind: kindString, help: "Project key filter"},
			{name: "kind", flags: []string{"--kind", "-k"}, metavar: "KIND", kind: kindString, help: "Kind: experience | pattern | guide | project_rule | reference"},
			{name: "status", flags: []string{"--status"}, metavar: "STATUS", kind: kindString, help: "Status: active | stale | superseded | all"},
			{name: "query", flags: []string{"--query", "-q"}, metavar: "QUERY", kind: kindString, help: "Keyword filter"},
			{name: "limit", flags: []string{"--limit", "-n"}, metavar: "N", kind: kindInteger, help: "Max items (default 100)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"realm", "project", "kind", "status", "query"} {
				if v, ok := values[k].(string); ok && strings.TrimSpace(v) != "" {
					payload[k] = strings.TrimSpace(v)
				}
			}
			if n, ok := values["limit"].(int); ok && n > 0 {
				payload["limit"] = n
			}
			return "mind.knowledge.list", payload, nil
		},
	}

	knowledgeGet := &commandDefinition{
		name: "get",
		help: "Read full L2 Knowledge Markdown body and verified_at timestamp by ID or topic_key",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "ID", kind: kindString, help: "Knowledge item ID (know_...)"},
			{name: "topic", flags: []string{"--topic", "--topic-key"}, metavar: "TOPIC_KEY", kind: kindString, help: "Knowledge topic_key"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if v, ok := values["id"].(string); ok && strings.TrimSpace(v) != "" {
				payload["id"] = strings.TrimSpace(v)
			}
			if v, ok := values["topic"].(string); ok && strings.TrimSpace(v) != "" {
				payload["topic"] = strings.TrimSpace(v)
			}
			if len(payload) == 0 {
				return "", nil, errors.New("either --id or --topic is required")
			}
			return "mind.knowledge.get", payload, nil
		},
	}

	knowledgeUpsert := &commandDefinition{
		name:       "upsert",
		help:       "Create or update an L2 Knowledge entry by ID, source_ref, or topic_key",
		options:    buildKnowledgeUpsertOptions(false),
		capability: knowledgeUpsertHandler,
	}

	knowledgeStatus := &commandDefinition{
		name: "status",
		help: "Update an L2 Knowledge entry's status (active|stale|superseded) and/or refresh verified_at",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "ID", kind: kindString, required: true, help: "Knowledge item ID or topic_key"},
			{name: "status", flags: []string{"--status"}, metavar: "STATUS", kind: kindString, help: "New status: active | stale | superseded"},
			{name: "verify", flags: []string{"--verify"}, kind: kindBool, help: "Refresh verified_at timestamp to now"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"id": strings.TrimSpace(values["id"].(string))}
			if v, ok := values["status"].(string); ok && strings.TrimSpace(v) != "" {
				payload["status"] = strings.TrimSpace(v)
			}
			if b, ok := values["verify"].(bool); ok && b {
				payload["verify"] = true
			}
			if payload["status"] == nil && payload["verify"] == nil {
				return "", nil, errors.New("at least one of --status or --verify is required")
			}
			return "mind.knowledge.status", payload, nil
		},
	}

	knowledgeDelete := &commandDefinition{
		name: "delete",
		help: "Delete an L2 Knowledge entry by ID",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "ID", kind: kindString, required: true, help: "Knowledge item ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			return "mind.knowledge.delete", map[string]any{"id": strings.TrimSpace(values["id"].(string))}, nil
		},
	}

	mindKnowledge := &commandDefinition{
		name:     "knowledge",
		help:     "Manage L2 Knowledge Vault (list, get, upsert, status, delete)",
		children: []*commandDefinition{knowledgeList, knowledgeGet, knowledgeUpsert, knowledgeStatus, knowledgeDelete},
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "mind.knowledge.list", map[string]any{}, nil
		},
	}

	return &commandDefinition{
		name: "mind",
		help: "Operate Astrorder Noosphere / 识海 (recall, learn, knowledge, overview, identity, realms, entities, relations, memories, capture, principles, schedule, conflicts, proposals, batch, capsule, assimilate, mirror, loops, briefing, council, decisions, preflight, cases, mounts, dream, graphrag, pulse, domino, reflex, ghostwrite, style, saydo, warroom, copilot)",
		children: []*commandDefinition{
			mindRecall,
			mindLearn,
			mindKnowledge,
			mindOverview,
			mindIdentity,
			mindRealms,
			mindEntities,
			mindRelations,
			mindMemories,
			mindCapture,
			mindPrinciples,
			mindSchedule,
			mindConflicts,
			mindProposals,
			mindBatch,
			mindCapsule,
			mindAssimilate,
			mindMirror,
			mindLoops,
			mindBriefing,
			mindCouncil,
			mindDecisions,
			mindPreFlight,
			mindCases,
			mindMounts,
			mindDream,
			mindGraphRAG,
			mindPulse,
			mindDomino,
			mindReflex,
			mindGhostwrite,
			mindStyle,
			mindSayDo,
			mindWarRoom,
			mindCoPilot,
		},
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "mind.overview", map[string]any{}, nil
		},
	}
}
