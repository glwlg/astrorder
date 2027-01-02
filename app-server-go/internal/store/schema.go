package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

type columnDefinition struct {
	Name       string
	Definition string
}

type tableDefinition struct {
	Name    string
	Create  string
	Columns []columnDefinition
}

type virtualTableDefinition struct {
	Name   string
	Create string
}

var tables = []tableDefinition{
	{Name: "agent_invocation_usage", Create: `CREATE TABLE agent_invocation_usage (
	row_id INTEGER NOT NULL,
	capability VARCHAR(128) NOT NULL,
	agent_id VARCHAR(256) NOT NULL,
	runtime VARCHAR(32) NOT NULL,
	success BOOLEAN NOT NULL,
	duration_ms INTEGER NOT NULL,
	created_at_ms INTEGER NOT NULL,
	PRIMARY KEY (row_id)
)`},
	{Name: "draft_shelves", Create: `CREATE TABLE draft_shelves (
scope TEXT NOT NULL,
revision INTEGER NOT NULL,
entries JSON NOT NULL,
PRIMARY KEY (scope)
)`},
	{Name: "workspace_preferences", Create: `CREATE TABLE workspace_preferences (
	"key" VARCHAR(1100) NOT NULL,
	value JSON,
	PRIMARY KEY ("key")
)`},
	{Name: "agents", Create: `CREATE TABLE agents (
	id VARCHAR(256) NOT NULL,
	kind VARCHAR(32) NOT NULL,
	name VARCHAR(256) NOT NULL,
	status VARCHAR(32) NOT NULL,
	capabilities JSON NOT NULL,
	limitation TEXT,
	source_id VARCHAR(256),
	connection_id VARCHAR(64),
	profile_name VARCHAR(128),
	runtime_id VARCHAR(256),
	control_state VARCHAR(32) NOT NULL,
	updated_at DATETIME NOT NULL,
	PRIMARY KEY (id)
)`, Columns: []columnDefinition{
		{Name: "source_id", Definition: "VARCHAR(256)"},
		{Name: "connection_id", Definition: "VARCHAR(64)"},
		{Name: "profile_name", Definition: "VARCHAR(128)"},
		{Name: "runtime_id", Definition: "VARCHAR(256)"},
		{Name: "control_state", Definition: "VARCHAR(32) NOT NULL DEFAULT 'unknown'"},
	}},
	{Name: "agent_connection_choices", Create: `CREATE TABLE agent_connection_choices (
	id VARCHAR(256) NOT NULL,
	enabled INTEGER NOT NULL,
	PRIMARY KEY (id)
)`},
	{Name: "sessions", Create: `CREATE TABLE sessions (
	row_id INTEGER NOT NULL,
	id VARCHAR(256) NOT NULL,
	agent_id VARCHAR(256) NOT NULL,
	title VARCHAR(512) NOT NULL,
	workspace TEXT,
	status VARCHAR(32) NOT NULL,
	source_id VARCHAR(256),
	connection_id VARCHAR(64),
	source_session_id VARCHAR(256),
	project_id VARCHAR(256),
	project_name VARCHAR(512),
	history_state VARCHAR(32) NOT NULL,
	native_kind VARCHAR(32),
	ephemeral BOOLEAN DEFAULT '0' NOT NULL,
	control_state VARCHAR(32) NOT NULL,
	runtime_owner JSON,
	selected_model_provider VARCHAR(160),
	selected_model VARCHAR(160),
	selected_reasoning_effort VARCHAR(32),
	selected_approval_mode VARCHAR(32),
	handoff_from_agent_id VARCHAR(256),
	handoff_from_session_id VARCHAR(256),
	handoff_context TEXT,
	handoff_context_consumed BOOLEAN DEFAULT '0' NOT NULL,
	updated_at DATETIME NOT NULL,
	archived INTEGER NOT NULL DEFAULT 0,
	archived_at TEXT,
	PRIMARY KEY (row_id),
	CONSTRAINT uq_sessions_agent_id UNIQUE (agent_id, id)
)`, Columns: []columnDefinition{
		{Name: "source_id", Definition: "VARCHAR(256)"},
		{Name: "connection_id", Definition: "VARCHAR(64)"},
		{Name: "source_session_id", Definition: "VARCHAR(256)"},
		{Name: "project_id", Definition: "VARCHAR(256)"},
		{Name: "project_name", Definition: "VARCHAR(512)"},
		{Name: "history_state", Definition: "VARCHAR(32) NOT NULL DEFAULT 'local'"},
		{Name: "native_kind", Definition: "VARCHAR(32)"},
		{Name: "ephemeral", Definition: "BOOLEAN NOT NULL DEFAULT 0"},
		{Name: "control_state", Definition: "VARCHAR(32) NOT NULL DEFAULT 'unknown'"},
		{Name: "runtime_owner", Definition: "JSON"},
		{Name: "selected_model_provider", Definition: "VARCHAR(160)"},
		{Name: "selected_model", Definition: "VARCHAR(160)"},
		{Name: "selected_reasoning_effort", Definition: "VARCHAR(32)"},
		{Name: "selected_approval_mode", Definition: "VARCHAR(32)"},
		{Name: "handoff_from_agent_id", Definition: "VARCHAR(256)"},
		{Name: "handoff_from_session_id", Definition: "VARCHAR(256)"},
		{Name: "handoff_context", Definition: "TEXT"},
		{Name: "handoff_context_consumed", Definition: "BOOLEAN NOT NULL DEFAULT 0"},
		{Name: "archived", Definition: "INTEGER NOT NULL DEFAULT 0"},
		{Name: "archived_at", Definition: "TEXT"},
	}},
	{Name: "projects", Create: `CREATE TABLE projects (
	id VARCHAR(512) NOT NULL,
	source_id VARCHAR(256) NOT NULL,
	connection_id VARCHAR(64),
	agent_id VARCHAR(256),
	profile_name VARCHAR(128),
	project_id VARCHAR(256) NOT NULL,
	project_name VARCHAR(512),
	workspace TEXT,
	session_count INTEGER NOT NULL,
	updated_at DATETIME NOT NULL,
	PRIMARY KEY (id)
)`},
	{Name: "attachments", Create: `CREATE TABLE attachments (
	id VARCHAR(256) NOT NULL,
	name VARCHAR(256) NOT NULL,
	media_type VARCHAR(128) NOT NULL,
	size INTEGER NOT NULL,
	storage_name VARCHAR(512) NOT NULL,
	source_path TEXT,
	created_at DATETIME NOT NULL,
	PRIMARY KEY (id),
	UNIQUE (storage_name)
)`, Columns: []columnDefinition{{Name: "source_path", Definition: "TEXT"}}},
	{Name: "messages", Create: `CREATE TABLE messages (
	row_id INTEGER NOT NULL,
	id VARCHAR(256) NOT NULL,
	session_id VARCHAR(256) NOT NULL,
	agent_id VARCHAR(256) NOT NULL,
	role VARCHAR(32) NOT NULL,
	kind VARCHAR(32) NOT NULL,
	text TEXT NOT NULL,
	attachments JSON NOT NULL,
	created_at DATETIME NOT NULL,
	command_id VARCHAR(256),
	tool JSON,
	PRIMARY KEY (row_id),
	CONSTRAINT uq_messages_scope UNIQUE (agent_id, session_id, id)
)`},
	{Name: "commands", Create: `CREATE TABLE commands (
	row_id INTEGER NOT NULL,
	id VARCHAR(256) NOT NULL,
	session_id VARCHAR(256) NOT NULL,
	agent_id VARCHAR(256) NOT NULL,
	action VARCHAR(32) NOT NULL,
	state VARCHAR(32) NOT NULL,
	text TEXT NOT NULL,
	attachments JSON NOT NULL,
	target_id VARCHAR(256),
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	error TEXT,
	payload_hash VARCHAR(128) NOT NULL,
	PRIMARY KEY (row_id),
	CONSTRAINT uq_commands_scope UNIQUE (agent_id, session_id, id)
)`, Columns: []columnDefinition{
		{Name: "payload_hash", Definition: "VARCHAR(128)"},
	}},
	{Name: "tasks", Create: `CREATE TABLE tasks (
	row_id INTEGER NOT NULL,
	id VARCHAR(256) NOT NULL,
	session_id VARCHAR(256) NOT NULL,
	agent_id VARCHAR(256) NOT NULL,
	kind VARCHAR(32) NOT NULL,
	title VARCHAR(512) NOT NULL,
	status VARCHAR(32) NOT NULL,
	progress JSON,
	command TEXT,
	logs JSON NOT NULL,
	target_id VARCHAR(256),
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	PRIMARY KEY (row_id),
	CONSTRAINT uq_tasks_scope UNIQUE (agent_id, session_id, id)
)`},
	{Name: "ssh_connections", Create: `CREATE TABLE ssh_connections (
	id VARCHAR(64) NOT NULL,
	display_name VARCHAR(256),
	profile_name VARCHAR(128),
	host VARCHAR(253),
	port INTEGER NOT NULL,
	user VARCHAR(64),
	ssh_config_alias VARCHAR(128),
	identity_file TEXT,
	hermes_path TEXT,
	workspace TEXT,
	state VARCHAR(32) NOT NULL,
	detail TEXT,
	remote_os VARCHAR(64),
	agent_id VARCHAR(256),
	runtime_id VARCHAR(256),
	updated_at DATETIME NOT NULL,
	PRIMARY KEY (id)
)`, Columns: []columnDefinition{
		{Name: "display_name", Definition: "VARCHAR(256)"},
		{Name: "profile_name", Definition: "VARCHAR(128)"},
		{Name: "remote_os", Definition: "VARCHAR(64)"},
		{Name: "agent_id", Definition: "VARCHAR(256)"},
		{Name: "runtime_id", Definition: "VARCHAR(256)"},
	}},
	{Name: "connection_history", Create: `CREATE TABLE connection_history (
	row_id INTEGER NOT NULL,
	id VARCHAR(256) NOT NULL,
	connection_id VARCHAR(64) NOT NULL,
	stage VARCHAR(64) NOT NULL,
	state VARCHAR(32) NOT NULL,
	detail TEXT NOT NULL,
	details JSON NOT NULL,
	created_at DATETIME NOT NULL,
	PRIMARY KEY (row_id),
	UNIQUE (id)
)`},
	{Name: "review_relay_bindings", Create: `CREATE TABLE review_relay_bindings (
	source_agent_id VARCHAR(256) NOT NULL,
	source_session_id VARCHAR(256) NOT NULL,
	review_agent_id VARCHAR(256) NOT NULL,
	review_session_id VARCHAR(256) NOT NULL,
	workspace TEXT NOT NULL,
	enabled BOOLEAN DEFAULT '1' NOT NULL,
	updated_at DATETIME NOT NULL,
	PRIMARY KEY (source_agent_id, source_session_id)
)`},
	{Name: "review_relay_runs", Create: `CREATE TABLE review_relay_runs (
	id VARCHAR(64) NOT NULL,
	source_agent_id VARCHAR(256) NOT NULL,
	source_session_id VARCHAR(256) NOT NULL,
	review_agent_id VARCHAR(256) NOT NULL,
	review_session_id VARCHAR(256) NOT NULL,
	command_id VARCHAR(256) NOT NULL,
	baseline_ids JSON NOT NULL,
	status VARCHAR(32) NOT NULL,
	comment_text TEXT,
	error TEXT,
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	PRIMARY KEY (id)
)`},
	{Name: "events", Create: `CREATE TABLE events (
	cursor INTEGER NOT NULL,
	event_id VARCHAR(256) NOT NULL,
	type VARCHAR(128) NOT NULL,
	agent_id VARCHAR(256),
	session_id VARCHAR(256),
	data JSON NOT NULL,
	created_at DATETIME NOT NULL,
	PRIMARY KEY (cursor),
	CONSTRAINT uq_events_source_id UNIQUE (agent_id, event_id)
)`},
	{Name: "daemon_checkpoints", Create: `CREATE TABLE daemon_checkpoints (
	daemon_id VARCHAR(128) NOT NULL,
	session_id VARCHAR(256) NOT NULL,
	seq_id INTEGER NOT NULL,
	updated_at DATETIME NOT NULL,
	PRIMARY KEY (daemon_id, session_id)
)`},
	{Name: "token_metrics", Create: `CREATE TABLE token_metrics (
	row_id INTEGER NOT NULL,
	agent_id VARCHAR(256) NOT NULL,
	session_id VARCHAR(256) NOT NULL,
	model VARCHAR(128) NOT NULL,
	provider VARCHAR(128),
	date VARCHAR(10) NOT NULL,
	input_tokens INTEGER NOT NULL,
	output_tokens INTEGER NOT NULL,
	cached_tokens INTEGER NOT NULL,
	reasoning_tokens INTEGER NOT NULL,
	total_tokens INTEGER NOT NULL,
	context_window INTEGER NOT NULL,
	last_input_tokens INTEGER NOT NULL,
	updated_at DATETIME NOT NULL,
	PRIMARY KEY (row_id),
	CONSTRAINT uq_token_metrics_daily UNIQUE (agent_id, session_id, model, date)
)`},
	{Name: "delegation_edges", Create: `CREATE TABLE delegation_edges (
	child_agent_id VARCHAR(256) NOT NULL,
	child_session_id VARCHAR(256) NOT NULL,
	parent_agent_id VARCHAR(256) NOT NULL,
	parent_session_id VARCHAR(256) NOT NULL,
	created_at DATETIME NOT NULL,
	PRIMARY KEY (child_agent_id, child_session_id)
)`},
	{Name: "delegation_operations", Create: `CREATE TABLE delegation_operations (
	operation_id VARCHAR(128) NOT NULL,
	operation_type VARCHAR(64) NOT NULL,
	caller_agent_id VARCHAR(256) NOT NULL,
	caller_session_id VARCHAR(256) NOT NULL,
	target_agent_id VARCHAR(256) NOT NULL,
	target_session_id VARCHAR(256),
	request_hash VARCHAR(128) NOT NULL,
	stage VARCHAR(32) NOT NULL,
	request_payload JSON NOT NULL,
	result_payload JSON,
	error_message TEXT,
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	PRIMARY KEY (operation_id)
)`},
	{Name: "backup_jobs", Create: `CREATE TABLE backup_jobs (
	id VARCHAR(64) NOT NULL,
	name VARCHAR(256) NOT NULL,
	connection_id VARCHAR(128) NOT NULL,
	source_path TEXT NOT NULL,
	destination_dir TEXT NOT NULL,
	schedule_enabled BOOLEAN DEFAULT '0' NOT NULL,
	schedule_mode VARCHAR(32) NOT NULL,
	interval_minutes INTEGER NOT NULL,
	daily_time VARCHAR(16) NOT NULL,
	weekday INTEGER NOT NULL,
	retention_count INTEGER NOT NULL,
	last_run_at DATETIME,
	last_status VARCHAR(32),
	last_error TEXT,
	next_run_at DATETIME,
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	post_restore_command TEXT NOT NULL DEFAULT '',
	post_restore_agent_environment TEXT NOT NULL DEFAULT '',
	post_restore_agent_kind TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (id)
)`, Columns: []columnDefinition{
		{Name: "post_restore_command", Definition: "TEXT NOT NULL DEFAULT ''"},
		{Name: "post_restore_agent_environment", Definition: "TEXT NOT NULL DEFAULT ''"},
		{Name: "post_restore_agent_kind", Definition: "TEXT NOT NULL DEFAULT ''"},
	}},
	{Name: "backup_versions", Create: `CREATE TABLE backup_versions (
	id VARCHAR(64) NOT NULL,
	job_id VARCHAR(64) NOT NULL,
	version_number INTEGER NOT NULL,
	version_label VARCHAR(128) NOT NULL,
	trigger_kind VARCHAR(32) NOT NULL,
	note TEXT NOT NULL,
	status VARCHAR(32) NOT NULL,
	error_detail TEXT,
	local_path TEXT NOT NULL,
	source_kind VARCHAR(32) NOT NULL,
	file_count INTEGER NOT NULL,
	total_bytes INTEGER NOT NULL,
	manifest_sha256 VARCHAR(128),
	created_at DATETIME NOT NULL,
	finished_at DATETIME,
	connection_id TEXT NOT NULL DEFAULT '',
	source_path TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (id)
)`, Columns: []columnDefinition{
		{Name: "connection_id", Definition: "TEXT NOT NULL DEFAULT ''"},
		{Name: "source_path", Definition: "TEXT NOT NULL DEFAULT ''"},
	}},
	{Name: "session_schedules", Create: `CREATE TABLE session_schedules (
	id VARCHAR(64) NOT NULL,
	agent_id VARCHAR(256) NOT NULL,
	session_id VARCHAR(256) NOT NULL,
	name VARCHAR(256) NOT NULL,
	prompt TEXT NOT NULL,
	enabled BOOLEAN DEFAULT '1' NOT NULL,
	schedule_kind VARCHAR(32) NOT NULL,
	cron_expr VARCHAR(128) NOT NULL DEFAULT '',
	interval_minutes INTEGER NOT NULL DEFAULT 0,
	daily_time VARCHAR(16) NOT NULL DEFAULT '',
	weekday_mask INTEGER NOT NULL DEFAULT 0,
	run_at DATETIME,
	timezone VARCHAR(64) NOT NULL DEFAULT '',
	when_busy VARCHAR(16) NOT NULL DEFAULT 'skip',
	misfire_policy VARCHAR(16) NOT NULL DEFAULT 'grace_once',
	misfire_grace_sec INTEGER NOT NULL DEFAULT 900,
	next_run_at DATETIME,
	last_run_at DATETIME,
	last_status VARCHAR(32) NOT NULL DEFAULT '',
	last_error TEXT NOT NULL DEFAULT '',
	last_command_id VARCHAR(256) NOT NULL DEFAULT '',
	consecutive_failures INTEGER NOT NULL DEFAULT 0,
	pause_reason VARCHAR(64) NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	patrol_mode INTEGER NOT NULL DEFAULT 0,
	alert_keywords TEXT NOT NULL DEFAULT '',
	last_patrol_status TEXT NOT NULL DEFAULT '',
	last_patrol_summary TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (id)
)`, Columns: []columnDefinition{
		{Name: "patrol_mode", Definition: "INTEGER NOT NULL DEFAULT 0"},
		{Name: "alert_keywords", Definition: "TEXT NOT NULL DEFAULT ''"},
		{Name: "last_patrol_status", Definition: "TEXT NOT NULL DEFAULT ''"},
		{Name: "last_patrol_summary", Definition: "TEXT NOT NULL DEFAULT ''"},
	}},
	{Name: "session_checkpoints", Create: `CREATE TABLE session_checkpoints (
	id VARCHAR(64) NOT NULL,
	agent_id VARCHAR(256) NOT NULL,
	session_id VARCHAR(256) NOT NULL,
	turn_number INTEGER NOT NULL DEFAULT 0,
	kind VARCHAR(32) NOT NULL,
	command_id VARCHAR(256) NOT NULL DEFAULT '',
	label TEXT NOT NULL DEFAULT '',
	workspace TEXT NOT NULL DEFAULT '',
	repo_root TEXT NOT NULL DEFAULT '',
	branch VARCHAR(256) NOT NULL DEFAULT '',
	head_sha VARCHAR(64) NOT NULL DEFAULT '',
	tree_sha VARCHAR(64) NOT NULL,
	commit_sha VARCHAR(64) NOT NULL DEFAULT '',
	ref_name TEXT NOT NULL DEFAULT '',
	prev_tree_sha VARCHAR(64) NOT NULL DEFAULT '',
	files_changed INTEGER NOT NULL DEFAULT 0,
	insertions INTEGER NOT NULL DEFAULT 0,
	deletions INTEGER NOT NULL DEFAULT 0,
	files_json JSON NOT NULL,
	created_at DATETIME NOT NULL,
	PRIMARY KEY (id)
)`},
	{Name: "session_worktrees", Create: `CREATE TABLE session_worktrees (
	agent_id VARCHAR(256) NOT NULL,
	session_id VARCHAR(256) NOT NULL,
	root_workspace TEXT NOT NULL DEFAULT '',
	branch VARCHAR(256) NOT NULL DEFAULT '',
	managed BOOLEAN DEFAULT '0' NOT NULL,
	updated_at DATETIME NOT NULL,
	PRIMARY KEY (agent_id, session_id)
)`},
	{Name: "session_notifications", Create: `CREATE TABLE session_notifications (
	cursor INTEGER NOT NULL,
	event_id VARCHAR(256) NOT NULL,
	agent_id VARCHAR(256) NOT NULL,
	session_id VARCHAR(256) NOT NULL,
	data JSON NOT NULL,
	created_at DATETIME NOT NULL,
	PRIMARY KEY (cursor)
)`},
	{Name: "noosphere_messages", Create: `CREATE TABLE noosphere_messages (
	cursor INTEGER NOT NULL,
	id TEXT NOT NULL UNIQUE,
	mailbox TEXT NOT NULL,
	topic_id TEXT NOT NULL,
	realm_id TEXT NOT NULL,
	title TEXT NOT NULL,
	body TEXT NOT NULL,
	role TEXT NOT NULL,
	reply_to TEXT NOT NULL,
	origin TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	read_at INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (cursor)
)`},
	{Name: "noosphere_self_sessions", Create: `CREATE TABLE noosphere_self_sessions (
	generation INTEGER NOT NULL,
	revision INTEGER NOT NULL,
	paused INTEGER NOT NULL DEFAULT 0,
	realms_json JSON NOT NULL,
	evidence_hash TEXT NOT NULL,
	reflection_json JSON NOT NULL,
	created_at TEXT NOT NULL,
	attention_json JSON NOT NULL DEFAULT '{}',
	PRIMARY KEY (generation)
)`, Columns: []columnDefinition{{Name: "attention_json", Definition: "JSON NOT NULL DEFAULT '{}'"}}},
	{Name: "noosphere_entities", Create: `CREATE TABLE noosphere_entities (
	id VARCHAR(64) NOT NULL,
	realm_id VARCHAR(64) NOT NULL,
	kind VARCHAR(32) NOT NULL,
	name TEXT NOT NULL,
	aliases_json JSON NOT NULL,
	summary TEXT NOT NULL DEFAULT '',
	status VARCHAR(32) NOT NULL DEFAULT 'active',
	importance INTEGER NOT NULL DEFAULT 3,
	is_self INTEGER NOT NULL DEFAULT 0,
	attributes_json JSON NOT NULL,
	tags_json JSON NOT NULL,
	linked_project VARCHAR(256) NOT NULL DEFAULT '',
	linked_session_keys_json JSON NOT NULL,
	linked_paths_json JSON NOT NULL,
	source_ref TEXT NOT NULL DEFAULT '',
	first_seen_at TEXT NOT NULL DEFAULT '',
	last_active_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (id)
)`},
	{Name: "noosphere_relations", Create: `CREATE TABLE noosphere_relations (
	id VARCHAR(64) NOT NULL,
	realm_id VARCHAR(64) NOT NULL,
	from_id VARCHAR(64) NOT NULL,
	to_id VARCHAR(64) NOT NULL,
	rel VARCHAR(64) NOT NULL,
	label TEXT NOT NULL DEFAULT '',
	weight INTEGER NOT NULL DEFAULT 3,
	note TEXT NOT NULL DEFAULT '',
	since TEXT NOT NULL DEFAULT '',
	until TEXT NOT NULL DEFAULT '',
	source_ref TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (id)
)`},
	{Name: "noosphere_memories", Create: `CREATE TABLE noosphere_memories (
	id VARCHAR(64) NOT NULL,
	realm_id VARCHAR(64) NOT NULL,
	kind VARCHAR(32) NOT NULL,
	title TEXT NOT NULL,
	content TEXT NOT NULL,
	impact VARCHAR(16) NOT NULL DEFAULT 'medium',
	status VARCHAR(32) NOT NULL DEFAULT 'active',
	supersedes_id VARCHAR(64) NOT NULL DEFAULT '',
	superseded_by_id VARCHAR(64) NOT NULL DEFAULT '',
	superseded_reason TEXT NOT NULL DEFAULT '',
	occurred_at TEXT NOT NULL,
	scheduled_date VARCHAR(32) NOT NULL DEFAULT '',
	time_range VARCHAR(64) NOT NULL DEFAULT '',
	time_blocking INTEGER NOT NULL DEFAULT 0,
	entity_ids_json JSON NOT NULL,
	tags_json JSON NOT NULL,
	provenance_json JSON NOT NULL,
	pinned INTEGER NOT NULL DEFAULT 0,
	source_ref TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (id)
)`},
	{Name: "noosphere_principles", Create: `CREATE TABLE noosphere_principles (
	id VARCHAR(64) NOT NULL,
	realm_id VARCHAR(64) NOT NULL DEFAULT '',
	category VARCHAR(32) NOT NULL,
	title TEXT NOT NULL,
	statement TEXT NOT NULL,
	rationale TEXT NOT NULL DEFAULT '',
	confidence REAL NOT NULL DEFAULT 0.7,
	evidence_count INTEGER NOT NULL DEFAULT 1,
	evidence_memory_ids_json JSON NOT NULL,
	tags_json JSON NOT NULL,
	active INTEGER NOT NULL DEFAULT 1,
	source_ref TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (id)
)`},
	{Name: "noosphere_knowledge", Create: `CREATE TABLE noosphere_knowledge (
	id VARCHAR(64) NOT NULL,
	realm_id VARCHAR(64) NOT NULL DEFAULT '',
	project_key VARCHAR(256) NOT NULL DEFAULT '',
	topic_key VARCHAR(256) NOT NULL DEFAULT '',
	kind VARCHAR(32) NOT NULL DEFAULT 'experience',
	title TEXT NOT NULL,
	l0_summary TEXT NOT NULL,
	l1_overview TEXT NOT NULL DEFAULT '',
	body TEXT NOT NULL,
	tags_json JSON NOT NULL,
	status VARCHAR(32) NOT NULL DEFAULT 'active',
	supersedes_id VARCHAR(64) NOT NULL DEFAULT '',
	superseded_by_id VARCHAR(64) NOT NULL DEFAULT '',
	source_ref TEXT NOT NULL DEFAULT '',
	provenance_json JSON NOT NULL,
	verified_at TEXT NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (id)
)`},
	{Name: "noosphere_embeddings", Create: `CREATE TABLE noosphere_embeddings (
	item_type VARCHAR(32) NOT NULL,
	item_id VARCHAR(64) NOT NULL,
	realm_id VARCHAR(64) NOT NULL DEFAULT '',
	project_key VARCHAR(256) NOT NULL DEFAULT '',
	model VARCHAR(160) NOT NULL,
	content_hash VARCHAR(64) NOT NULL,
	dims INTEGER NOT NULL,
	vector BLOB NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (item_type, item_id)
)`},
	{Name: "browser_redaction_events", Create: `CREATE TABLE browser_redaction_events (
	id VARCHAR(64) NOT NULL,
	created_at DATETIME NOT NULL,
	created_at_ms BIGINT NOT NULL,
	agent_id VARCHAR(256) NOT NULL DEFAULT '',
	agent_name VARCHAR(256) NOT NULL DEFAULT '',
	session_key VARCHAR(512) NOT NULL DEFAULT '',
	channel VARCHAR(64) NOT NULL DEFAULT '',
	kind VARCHAR(32) NOT NULL DEFAULT '',
	url TEXT NOT NULL DEFAULT '',
	domain VARCHAR(255) NOT NULL DEFAULT '',
	title TEXT NOT NULL DEFAULT '',
	hit_count INTEGER NOT NULL DEFAULT 0,
	unique_values INTEGER NOT NULL DEFAULT 0,
	categories_json JSON NOT NULL DEFAULT '{}',
	items_json JSON NOT NULL DEFAULT '[]',
	PRIMARY KEY (id)
)`},
}

var virtualTables = []virtualTableDefinition{
	{Name: "messages_fts", Create: `CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
	text,
	content='messages',
	content_rowid='row_id',
	tokenize='trigram'
)`},
	{Name: "noosphere_fts", Create: `CREATE VIRTUAL TABLE IF NOT EXISTS noosphere_fts USING fts5(
	item_type UNINDEXED,
	item_id UNINDEXED,
	realm_id UNINDEXED,
	project_key UNINDEXED,
	title,
	summary,
	search_tokens,
	tokenize='unicode61'
)`},
}

var indices = []string{
	"CREATE INDEX IF NOT EXISTS ix_agents_connection_id ON agents (connection_id)",
	"CREATE INDEX IF NOT EXISTS ix_agents_source_id ON agents (source_id)",
	"CREATE INDEX IF NOT EXISTS ix_agent_invocation_usage_created_at ON agent_invocation_usage (created_at_ms)",
	"CREATE INDEX IF NOT EXISTS ix_backup_jobs_next_run_at ON backup_jobs (next_run_at)",
	"CREATE INDEX IF NOT EXISTS ix_backup_versions_job_id ON backup_versions (job_id, version_number)",
	"CREATE INDEX IF NOT EXISTS ix_browser_redaction_events_created ON browser_redaction_events (created_at_ms)",
	"CREATE INDEX IF NOT EXISTS ix_browser_redaction_events_domain ON browser_redaction_events (domain, created_at_ms)",
	"CREATE INDEX IF NOT EXISTS ix_commands_action_scope ON commands (action, agent_id, session_id, created_at)",
	"CREATE INDEX IF NOT EXISTS ix_commands_active_state ON commands (row_id, state) WHERE state IN ('received','queued','accepted','running','unknown','failed')",
	"CREATE INDEX IF NOT EXISTS ix_commands_agent_id ON commands (agent_id)",
	"CREATE INDEX IF NOT EXISTS ix_commands_scope_row ON commands (agent_id, session_id, row_id)",
	"CREATE INDEX IF NOT EXISTS ix_commands_session_id ON commands (session_id)",
	"CREATE INDEX IF NOT EXISTS ix_connection_history_connection_id ON connection_history (connection_id)",
	"CREATE INDEX IF NOT EXISTS ix_delegation_edges_parent ON delegation_edges (parent_agent_id, parent_session_id)",
	"CREATE INDEX IF NOT EXISTS ix_delegation_operations_caller ON delegation_operations (caller_agent_id, caller_session_id)",
	"CREATE INDEX IF NOT EXISTS ix_events_agent_id ON events (agent_id)",
	"CREATE INDEX IF NOT EXISTS ix_events_event_id ON events (event_id, agent_id)",
	"CREATE INDEX IF NOT EXISTS ix_events_session_id ON events (session_id)",
	"CREATE INDEX IF NOT EXISTS ix_messages_agent_id ON messages (agent_id)",
	"CREATE INDEX IF NOT EXISTS ix_messages_kind_created ON messages (kind, created_at)",
	"CREATE INDEX IF NOT EXISTS ix_messages_scope_row ON messages (agent_id, session_id, row_id)",
	"CREATE INDEX IF NOT EXISTS ix_messages_session_id ON messages (session_id)",
	"CREATE INDEX IF NOT EXISTS ix_noosphere_embeddings_model ON noosphere_embeddings (model, item_type)",
	"CREATE INDEX IF NOT EXISTS ix_noosphere_embeddings_scope ON noosphere_embeddings (realm_id, project_key, item_type)",
	"CREATE INDEX IF NOT EXISTS ix_noosphere_entities_realm ON noosphere_entities (realm_id, kind, importance)",
	"CREATE INDEX IF NOT EXISTS ix_noosphere_entities_source_ref ON noosphere_entities (realm_id, source_ref)",
	"CREATE INDEX IF NOT EXISTS ix_noosphere_knowledge_scope ON noosphere_knowledge (realm_id, project_key, status, updated_at)",
	"CREATE INDEX IF NOT EXISTS ix_noosphere_knowledge_topic ON noosphere_knowledge (realm_id, project_key, topic_key)",
	"CREATE INDEX IF NOT EXISTS ix_noosphere_memories_realm_status ON noosphere_memories (realm_id, status, occurred_at)",
	"CREATE INDEX IF NOT EXISTS ix_noosphere_memories_scheduled ON noosphere_memories (scheduled_date)",
	"CREATE INDEX IF NOT EXISTS ix_noosphere_memories_source_ref ON noosphere_memories (realm_id, source_ref)",
	"CREATE INDEX IF NOT EXISTS ix_noosphere_messages_history ON noosphere_messages (mailbox, cursor)",
	"CREATE INDEX IF NOT EXISTS ix_noosphere_messages_topic ON noosphere_messages (mailbox, topic_id, cursor)",
	"CREATE INDEX IF NOT EXISTS ix_noosphere_messages_unread ON noosphere_messages (mailbox, read_at)",
	"CREATE INDEX IF NOT EXISTS ix_noosphere_principles_realm ON noosphere_principles (realm_id, active, category)",
	"CREATE INDEX IF NOT EXISTS ix_noosphere_relations_from ON noosphere_relations (realm_id, from_id)",
	"CREATE INDEX IF NOT EXISTS ix_noosphere_relations_to ON noosphere_relations (realm_id, to_id)",
	"CREATE INDEX IF NOT EXISTS ix_projects_agent_id ON projects (agent_id)",
	"CREATE INDEX IF NOT EXISTS ix_projects_connection_id ON projects (connection_id)",
	"CREATE INDEX IF NOT EXISTS ix_projects_source_id ON projects (source_id)",
	"CREATE INDEX IF NOT EXISTS ix_review_relay_runs_source_agent_id ON review_relay_runs (source_agent_id)",
	"CREATE INDEX IF NOT EXISTS ix_review_relay_runs_source_session_id ON review_relay_runs (source_session_id)",
	"CREATE INDEX IF NOT EXISTS ix_session_schedules_due ON session_schedules (enabled, next_run_at)",
	"CREATE INDEX IF NOT EXISTS ix_session_schedules_session ON session_schedules (agent_id, session_id)",
	"CREATE INDEX IF NOT EXISTS ix_session_checkpoints_session ON session_checkpoints (agent_id, session_id, turn_number, created_at)",
	"CREATE INDEX IF NOT EXISTS ix_session_notifications_scope ON session_notifications (agent_id, session_id, cursor)",
	"CREATE INDEX IF NOT EXISTS ix_session_worktrees_root ON session_worktrees (root_workspace)",
	"CREATE INDEX IF NOT EXISTS ix_sessions_agent_id ON sessions (agent_id)",
	"CREATE INDEX IF NOT EXISTS ix_sessions_connection_id ON sessions (connection_id)",
	"CREATE INDEX IF NOT EXISTS ix_sessions_handoff_from_agent_id ON sessions (handoff_from_agent_id)",
	"CREATE INDEX IF NOT EXISTS ix_sessions_handoff_from_session_id ON sessions (handoff_from_session_id)",
	"CREATE INDEX IF NOT EXISTS ix_sessions_project_id ON sessions (project_id)",
	"CREATE INDEX IF NOT EXISTS ix_sessions_source_id ON sessions (source_id)",
	"CREATE INDEX IF NOT EXISTS ix_sessions_source_session_id ON sessions (source_session_id)",
	"CREATE INDEX IF NOT EXISTS ix_sessions_status ON sessions (status)",
	"CREATE INDEX IF NOT EXISTS ix_sessions_updated_row ON sessions (updated_at, row_id)",
	"CREATE INDEX IF NOT EXISTS ix_sessions_workspace ON sessions (workspace) WHERE workspace IS NOT NULL AND workspace != ''",
	"CREATE INDEX IF NOT EXISTS ix_tasks_agent_id ON tasks (agent_id)",
	"CREATE INDEX IF NOT EXISTS ix_tasks_scope_status_updated ON tasks (agent_id, session_id, status, updated_at, row_id)",
	"CREATE INDEX IF NOT EXISTS ix_tasks_scope_updated_row ON tasks (agent_id, session_id, updated_at, row_id)",
	"CREATE INDEX IF NOT EXISTS ix_tasks_session_id ON tasks (session_id)",
	"CREATE INDEX IF NOT EXISTS ix_tasks_status ON tasks (status)",
	"CREATE INDEX IF NOT EXISTS ix_token_metrics_agent_id ON token_metrics (agent_id)",
	"CREATE INDEX IF NOT EXISTS ix_token_metrics_date ON token_metrics (date)",
	"CREATE INDEX IF NOT EXISTS ix_token_metrics_model ON token_metrics (model)",
	"CREATE INDEX IF NOT EXISTS ix_token_metrics_session_id ON token_metrics (session_id)",
	`CREATE INDEX IF NOT EXISTS ix_workspace_preferences_pending_approvals ON workspace_preferences ("key") WHERE "key" >= 'approval:' AND "key" < 'approval;' AND json_extract(value, '$.state') = 'pending'`,
}

var messageFTSTriggers = []string{
	`CREATE TRIGGER IF NOT EXISTS messages_fts_ai AFTER INSERT ON messages WHEN new.kind = 'message' BEGIN
	INSERT INTO messages_fts(rowid, text) VALUES (new.row_id, new.text);
END`,
	`CREATE TRIGGER IF NOT EXISTS messages_fts_ad AFTER DELETE ON messages WHEN old.kind = 'message' BEGIN
	INSERT INTO messages_fts(messages_fts, rowid, text) VALUES ('delete', old.row_id, old.text);
END`,
	`CREATE TRIGGER IF NOT EXISTS messages_fts_au_del AFTER UPDATE OF kind, text ON messages WHEN old.kind = 'message' BEGIN
	INSERT INTO messages_fts(messages_fts, rowid, text) VALUES ('delete', old.row_id, old.text);
END`,
	`CREATE TRIGGER IF NOT EXISTS messages_fts_au_ins AFTER UPDATE OF kind, text ON messages WHEN new.kind = 'message' BEGIN
	INSERT INTO messages_fts(rowid, text) VALUES (new.row_id, new.text);
END`,
}

func migrateSchema(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schema migration: %w", err)
	}
	defer tx.Rollback()
	version, err := schemaVersion(ctx, tx)
	if err != nil {
		return err
	}
	if version > CurrentSchemaVersion {
		return fmt.Errorf("schema version %d is newer than supported version %d", version, CurrentSchemaVersion)
	}
	for _, table := range tables {
		if _, err := tx.ExecContext(ctx, table.Create); err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "already exists") {
				return fmt.Errorf("create table %s: %w", table.Name, err)
			}
		}
		present, err := tableColumns(ctx, tx, table.Name)
		if err != nil {
			return err
		}
		for _, column := range table.Columns {
			if present[column.Name] {
				continue
			}
			statement := fmt.Sprintf(`ALTER TABLE "%s" ADD COLUMN "%s" %s`, table.Name, column.Name, column.Definition)
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("add %s.%s: %w", table.Name, column.Name, err)
			}
		}
	}
	if err := applyBackfills(ctx, tx); err != nil {
		return err
	}
	if version < 4 {
		for _, trig := range []string{"messages_fts_ai", "messages_fts_ad", "messages_fts_au_del", "messages_fts_au_ins"} {
			if _, err := tx.ExecContext(ctx, `DROP TRIGGER IF EXISTS `+trig); err != nil {
				return fmt.Errorf("drop trigger %s before rebuild: %w", trig, err)
			}
		}
		if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS messages_fts`); err != nil {
			return fmt.Errorf("drop messages_fts before rebuild: %w", err)
		}
		if err := migrateNativeIdentity(ctx, tx); err != nil {
			return err
		}
		if err := rebuildCanonicalTables(ctx, tx); err != nil {
			return err
		}
	}
	for _, statement := range indices {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("create index: %w", err)
		}
	}
	var messagesFTSEarly bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='messages_fts')`).Scan(&messagesFTSEarly); err != nil {
		return fmt.Errorf("check messages_fts existence: %w", err)
	}
	for _, vtable := range virtualTables {
		if _, err := tx.ExecContext(ctx, vtable.Create); err != nil {
			return fmt.Errorf("create virtual table %s: %w", vtable.Name, err)
		}
	}
	for _, trigger := range messageFTSTriggers {
		if _, err := tx.ExecContext(ctx, trigger); err != nil {
			return fmt.Errorf("create messages_fts trigger: %w", err)
		}
	}
	if !messagesFTSEarly || version < 19 {
		var indexedCount int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages_fts_docsize`).Scan(&indexedCount); err == nil && indexedCount == 0 {
			if _, err := tx.ExecContext(ctx, `INSERT INTO messages_fts(rowid, text) SELECT row_id, text FROM messages WHERE kind = 'message'`); err != nil {
				return fmt.Errorf("backfill messages_fts: %w", err)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", CurrentSchemaVersion)); err != nil {
		return fmt.Errorf("set schema version: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema migration: %w", err)
	}
	return validateSchema(ctx, db)
}

func rebuildCanonicalTables(ctx context.Context, tx *sql.Tx) error {
	for _, table := range tables {
		temporary := "__astrorder_migrate_" + table.Name
		if _, err := tx.ExecContext(ctx, `ALTER TABLE "`+table.Name+`" RENAME TO "`+temporary+`"`); err != nil {
			return fmt.Errorf("rebuild table %s rename: %w", table.Name, err)
		}
		if _, err := tx.ExecContext(ctx, table.Create); err != nil {
			return fmt.Errorf("rebuild table %s create: %w", table.Name, err)
		}
		columns := requiredColumns(table)
		quoted := make([]string, len(columns))
		for i, column := range columns {
			quoted[i] = `"` + strings.ReplaceAll(column, `"`, `""`) + `"`
		}
		columnList := strings.Join(quoted, ",")
		if _, err := tx.ExecContext(ctx, `INSERT INTO "`+table.Name+`" (`+columnList+`) SELECT `+columnList+` FROM "`+temporary+`"`); err != nil {
			return fmt.Errorf("rebuild table %s copy: %w", table.Name, err)
		}
		if _, err := tx.ExecContext(ctx, `DROP TABLE "`+temporary+`"`); err != nil {
			return fmt.Errorf("rebuild table %s drop old: %w", table.Name, err)
		}
	}
	return nil
}

func validateSchema(ctx context.Context, db *sql.DB) error {
	version, err := schemaVersion(ctx, db)
	if err != nil {
		return err
	}
	if version != CurrentSchemaVersion {
		return fmt.Errorf("schema version %d does not match required version %d", version, CurrentSchemaVersion)
	}
	for _, table := range tables {
		actual, err := tableDefinitionShapeOf(ctx, db, table.Name)
		if err != nil {
			return err
		}
		if len(actual.Columns) == 0 {
			return fmt.Errorf("schema validation: missing table %s", table.Name)
		}
		expected, err := expectedTableDefinition(table)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(actual, expected) {
			return fmt.Errorf("schema validation: table %s definition mismatch", table.Name)
		}
	}
	for _, statement := range indices {
		name := strings.Fields(statement)[5]
		actual, err := indexShape(ctx, db, name)
		if err != nil {
			return err
		}
		expected, err := expectedIndexShape(statement)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(actual, expected) {
			return fmt.Errorf("schema validation: index %s definition mismatch", name)
		}
	}
	for _, vtable := range virtualTables {
		actualSQL, err := virtualTableSQL(ctx, db, vtable.Name)
		if err != nil {
			return err
		}
		expectedSQL, err := expectedVirtualTableSQL(vtable)
		if err != nil {
			return err
		}
		if normalizeCanonicalSQL(actualSQL) != normalizeCanonicalSQL(expectedSQL) {
			return fmt.Errorf("schema validation: virtual table %s definition mismatch", vtable.Name)
		}
	}
	return nil
}

type tableColumnShape struct {
	Name       string
	Type       string
	NotNull    bool
	Default    string
	HasDefault bool
	PrimaryKey int
}

type tableDefinitionShape struct {
	Columns    []tableColumnShape
	UniqueKeys [][]string
}

type indexDefinitionShape struct {
	Unique  bool
	Partial bool
	Columns []string
}

func tableDefinitionShapeOf(ctx context.Context, db queryer, table string) (tableDefinitionShape, error) {
	columns, err := tableShape(ctx, db, table)
	if err != nil {
		return tableDefinitionShape{}, err
	}
	result := tableDefinitionShape{Columns: columns, UniqueKeys: make([][]string, 0)}
	rows, err := db.QueryContext(ctx, `PRAGMA index_list("`+strings.ReplaceAll(table, `"`, `""`)+`")`)
	if err != nil {
		return tableDefinitionShape{}, err
	}
	type uniqueIndex struct {
		name string
	}
	uniqueIndices := make([]uniqueIndex, 0)
	for rows.Next() {
		var sequence, unique, partial int
		var name, origin string
		if err := rows.Scan(&sequence, &name, &unique, &origin, &partial); err != nil {
			_ = rows.Close()
			return tableDefinitionShape{}, err
		}
		if unique != 0 && origin == "u" {
			uniqueIndices = append(uniqueIndices, uniqueIndex{name: name})
		}
	}
	if err := rows.Close(); err != nil {
		return tableDefinitionShape{}, err
	}
	for _, index := range uniqueIndices {
		shape, err := indexShape(ctx, db, index.name)
		if err != nil {
			return tableDefinitionShape{}, err
		}
		result.UniqueKeys = append(result.UniqueKeys, shape.Columns)
	}
	sort.Slice(result.UniqueKeys, func(i, j int) bool {
		return strings.Join(result.UniqueKeys[i], "\x00") < strings.Join(result.UniqueKeys[j], "\x00")
	})
	return result, nil
}

func tableShape(ctx context.Context, db queryer, table string) ([]tableColumnShape, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA table_xinfo("`+strings.ReplaceAll(table, `"`, `""`)+`")`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]tableColumnShape, 0)
	for rows.Next() {
		var cid, notNull, primaryKey, hidden int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey, &hidden); err != nil {
			return nil, err
		}
		if hidden != 0 {
			continue
		}
		shape := tableColumnShape{Name: name, Type: strings.ToUpper(strings.TrimSpace(columnType)), NotNull: notNull != 0, PrimaryKey: primaryKey}
		if defaultValue != nil {
			shape.HasDefault = true
			shape.Default = fmt.Sprint(defaultValue)
		}
		result = append(result, shape)
	}
	return result, rows.Err()
}

func indexShape(ctx context.Context, db queryer, name string) (indexDefinitionShape, error) {
	var unique, partial int
	var tableName string
	list, err := db.QueryContext(ctx, "SELECT tbl_name FROM sqlite_master WHERE type='index' AND name=?", name)
	if err != nil {
		return indexDefinitionShape{}, err
	}
	if list.Next() {
		err = list.Scan(&tableName)
	} else if err = list.Err(); err == nil {
		err = fmt.Errorf("schema validation: missing index %s", name)
	}
	_ = list.Close()
	if err != nil {
		return indexDefinitionShape{}, err
	}
	indexRows, err := db.QueryContext(ctx, `PRAGMA index_list("`+strings.ReplaceAll(tableName, `"`, `""`)+`")`)
	if err != nil {
		return indexDefinitionShape{}, err
	}
	found := false
	for indexRows.Next() {
		var sequence int
		var candidate, origin string
		if err := indexRows.Scan(&sequence, &candidate, &unique, &origin, &partial); err != nil {
			_ = indexRows.Close()
			return indexDefinitionShape{}, err
		}
		if candidate == name {
			found = true
			break
		}
	}
	_ = indexRows.Close()
	if !found {
		return indexDefinitionShape{}, fmt.Errorf("schema validation: missing index %s", name)
	}
	columns, err := db.QueryContext(ctx, `PRAGMA index_xinfo("`+strings.ReplaceAll(name, `"`, `""`)+`")`)
	if err != nil {
		return indexDefinitionShape{}, err
	}
	defer columns.Close()
	type indexColumn struct {
		sequence int
		name     string
	}
	ordered := make([]indexColumn, 0)
	for columns.Next() {
		var sequence, cid, descending, key int
		var columnName, collating any
		if err := columns.Scan(&sequence, &cid, &columnName, &descending, &collating, &key); err != nil {
			return indexDefinitionShape{}, err
		}
		if key == 0 {
			continue
		}
		ordered = append(ordered, indexColumn{sequence: sequence, name: fmt.Sprint(columnName)})
	}
	if err := columns.Err(); err != nil {
		return indexDefinitionShape{}, err
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].sequence < ordered[j].sequence })
	result := indexDefinitionShape{Unique: unique != 0, Partial: partial != 0, Columns: make([]string, len(ordered))}
	for i := range ordered {
		result.Columns[i] = ordered[i].name
	}
	return result, nil
}

func expectedTableDefinition(table tableDefinition) (tableDefinitionShape, error) {
	db, err := sql.Open("sqlite", "file::memory:?mode=memory")
	if err != nil {
		return tableDefinitionShape{}, err
	}
	defer db.Close()
	if _, err := db.Exec(table.Create); err != nil {
		return tableDefinitionShape{}, fmt.Errorf("build expected table %s: %w", table.Name, err)
	}
	return tableDefinitionShapeOf(context.Background(), db, table.Name)
}

func expectedIndexShape(statement string) (indexDefinitionShape, error) {
	fields := strings.Fields(statement)
	name := fields[5]
	upper := strings.ToUpper(statement)
	onIdx := strings.Index(upper, " ON ")
	if onIdx < 0 {
		return indexDefinitionShape{}, fmt.Errorf("invalid canonical index %s", name)
	}
	rest := statement[onIdx+4:]
	open := strings.IndexByte(rest, '(')
	if open < 0 {
		return indexDefinitionShape{}, fmt.Errorf("invalid canonical index %s", name)
	}
	depth := 0
	closeIdx := -1
	for i := open; i < len(rest); i++ {
		switch rest[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				closeIdx = i
			}
		}
		if closeIdx >= 0 {
			break
		}
	}
	if closeIdx <= open {
		return indexDefinitionShape{}, fmt.Errorf("invalid canonical index %s", name)
	}
	rawCols := strings.Split(rest[open+1:closeIdx], ",")
	columns := make([]string, len(rawCols))
	for i, col := range rawCols {
		parts := strings.Fields(strings.TrimSpace(col))
		if len(parts) == 0 {
			return indexDefinitionShape{}, fmt.Errorf("invalid canonical index column in %s", name)
		}
		columns[i] = strings.Trim(parts[0], `"`)
	}
	afterCols := strings.ToUpper(rest[closeIdx+1:])
	return indexDefinitionShape{
		Unique:  strings.Contains(upper[:onIdx], " UNIQUE "),
		Partial: strings.Contains(afterCols, " WHERE "),
		Columns: columns,
	}, nil
}

func virtualTableSQL(ctx context.Context, db queryer, name string) (string, error) {
	rows, err := db.QueryContext(ctx, "SELECT sql FROM sqlite_master WHERE type='table' AND name=?", name)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return "", err
		}
		return "", fmt.Errorf("schema validation: missing virtual table %s", name)
	}
	var sqlText sql.NullString
	if err := rows.Scan(&sqlText); err != nil {
		return "", err
	}
	return sqlText.String, nil
}

func expectedVirtualTableSQL(vtable virtualTableDefinition) (string, error) {
	db, err := sql.Open("sqlite", "file::memory:?mode=memory")
	if err != nil {
		return "", err
	}
	defer db.Close()
	if _, err := db.Exec(vtable.Create); err != nil {
		return "", fmt.Errorf("build expected virtual table %s: %w", vtable.Name, err)
	}
	return virtualTableSQL(context.Background(), db, vtable.Name)
}

func normalizeCanonicalSQL(statement string) string {
	return strings.Join(strings.Fields(statement), " ")
}

func schemaVersion(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (int, error) {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	return version, nil
}

func tableColumns(ctx context.Context, db queryer, table string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info("`+strings.ReplaceAll(table, `"`, `""`)+`")`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, columnType string
		var notNull, primaryKey int
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return nil, err
		}
		result[name] = true
	}
	return result, rows.Err()
}

func requiredColumns(table tableDefinition) []string {
	open := strings.IndexByte(table.Create, '(')
	close := strings.LastIndexByte(table.Create, ')')
	if open < 0 || close <= open {
		return nil
	}
	result := make([]string, 0)
	for _, line := range strings.Split(table.Create[open+1:close], "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, ","))
		upper := strings.ToUpper(line)
		if line == "" || strings.HasPrefix(upper, "PRIMARY KEY") || strings.HasPrefix(upper, "UNIQUE") || strings.HasPrefix(upper, "CONSTRAINT") || strings.HasPrefix(upper, "FOREIGN KEY") {
			continue
		}
		name := strings.Trim(strings.Fields(line)[0], `"`)
		result = append(result, name)
	}
	return result
}

func applyBackfills(ctx context.Context, tx *sql.Tx) error {
	statements := []string{
		"UPDATE agents SET source_id = id WHERE source_id IS NULL OR source_id = ''",
		"UPDATE agents SET runtime_id = id WHERE runtime_id IS NULL OR runtime_id = ''",
		"UPDATE sessions SET source_id = (SELECT source_id FROM agents WHERE agents.id = sessions.agent_id) WHERE source_id IS NULL OR source_id = ''",
		"UPDATE sessions SET source_session_id = id WHERE source_session_id IS NULL OR source_session_id = ''",
		"UPDATE sessions SET title = substr(title, 1, 512) WHERE length(title) > 512",
		"UPDATE sessions SET ephemeral = 1 WHERE title = '[侧边聊天]' AND ephemeral = 0",
		"UPDATE ssh_connections SET profile_name = 'default' WHERE profile_name IS NULL OR profile_name = ''",
		`INSERT OR IGNORE INTO session_notifications(cursor,event_id,agent_id,session_id,data,created_at)
SELECT cursor,event_id,agent_id,session_id,data,created_at FROM events
WHERE type='notification.created' AND agent_id IS NOT NULL AND session_id IS NOT NULL AND coalesce(json_extract(data,'$.silent_in_app'),0)=0`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("schema backfill: %w", err)
		}
	}
	if err := backfillCommandHashes(ctx, tx); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM ssh_connections WHERE id='default'").Scan(&count); err != nil {
		return err
	}
	if count == 1 {
		id, err := randomID("ssh-", 24)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE ssh_connections SET id=? WHERE id='default'", id); err != nil {
			return err
		}
	}
	return nil
}

func commandHash(row map[string]any, sessionID string) (string, error) {
	attachmentIDs := make([]any, 0)
	if attachments, ok := row["attachments"].([]any); ok {
		for _, item := range attachments {
			if object, ok := item.(map[string]any); ok {
				attachmentIDs = append(attachmentIDs, object["id"])
			}
		}
	}
	return payloadHash(map[string]any{
		"id": row["id"], "agent_id": row["agent_id"], "session_id": sessionID,
		"action": row["action"], "text": row["text"], "attachment_ids": attachmentIDs,
		"target_id": row["target_id"],
	})
}

func backfillCommandHashes(ctx context.Context, tx *sql.Tx) error {
	rows, err := queryRows(ctx, tx, "SELECT * FROM commands WHERE payload_hash IS NULL OR payload_hash='' ORDER BY row_id")
	if err != nil {
		return err
	}
	for _, row := range rows {
		hash, err := commandHash(row, row["session_id"].(string))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE commands SET payload_hash=? WHERE row_id=?", hash, row["row_id"]); err != nil {
			return err
		}
	}
	return nil
}

func migrateNativeIdentity(ctx context.Context, tx *sql.Tx) error {
	rows, err := queryRows(ctx, tx, `SELECT * FROM sessions WHERE id LIKE 'history-%' AND source_session_id IS NOT NULL AND source_session_id != '' AND source_session_id != id ORDER BY row_id`)
	if err != nil {
		return err
	}
	for _, old := range rows {
		agentID := old["agent_id"].(string)
		oldID := old["id"].(string)
		nativeID := old["source_session_id"].(string)
		var targetCount int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sessions WHERE agent_id=? AND id=?", agentID, nativeID).Scan(&targetCount); err != nil {
			return err
		}
		for _, table := range []string{"messages", "commands", "tasks"} {
			children, err := queryRows(ctx, tx, fmt.Sprintf("SELECT * FROM %s WHERE agent_id=? AND session_id=? ORDER BY row_id", table), agentID, oldID)
			if err != nil {
				return err
			}
			for _, child := range children {
				id := child["id"].(string)
				var duplicateCount int
				if err := tx.QueryRowContext(ctx, fmt.Sprintf("SELECT count(*) FROM %s WHERE agent_id=? AND session_id=? AND id=?", table), agentID, nativeID, id).Scan(&duplicateCount); err != nil {
					return err
				}
				if duplicateCount > 0 {
					return fmt.Errorf("native identity migration conflict in %s", table)
				}
				if table == "commands" {
					hash, err := commandHash(child, nativeID)
					if err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "UPDATE commands SET session_id=?,payload_hash=? WHERE agent_id=? AND session_id=? AND id=?", nativeID, hash, agentID, oldID, id); err != nil {
						return err
					}
				} else if _, err := tx.ExecContext(ctx, fmt.Sprintf("UPDATE %s SET session_id=? WHERE agent_id=? AND session_id=? AND id=?", table), nativeID, agentID, oldID, id); err != nil {
					return err
				}
			}
		}
		events, err := queryRows(ctx, tx, "SELECT cursor,type,data FROM events WHERE agent_id=? AND session_id=? ORDER BY cursor", agentID, oldID)
		if err != nil {
			return err
		}
		for _, event := range events {
			data, _ := event["data"].(map[string]any)
			if data["session_id"] == oldID {
				data["session_id"] = nativeID
			}
			if strings.HasPrefix(event["type"].(string), "session.") && data["id"] == oldID {
				data["id"] = nativeID
			}
			raw, err := encodeJSON(data)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE events SET session_id=?,data=? WHERE cursor=?", nativeID, raw, event["cursor"]); err != nil {
				return err
			}
		}
		if targetCount == 0 {
			if _, err := tx.ExecContext(ctx, "UPDATE sessions SET id=?,control_state='native' WHERE agent_id=? AND id=?", nativeID, agentID, oldID); err != nil {
				return err
			}
		} else {
			_, err := tx.ExecContext(ctx, `UPDATE sessions SET
 title=CASE WHEN title IS NULL OR title='' OR title=id THEN ? ELSE title END,
 project_id=coalesce(project_id,?),project_name=coalesce(project_name,?),workspace=coalesce(workspace,?),control_state='native'
 WHERE agent_id=? AND id=?`, old["title"], old["project_id"], old["project_name"], old["workspace"], agentID, nativeID)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE agent_id=? AND id=?", agentID, oldID); err != nil {
				return err
			}
		}
	}
	return nil
}

var errNotFound = errors.New("not found")
