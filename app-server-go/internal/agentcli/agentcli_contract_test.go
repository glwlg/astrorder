package agentcli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type observedRequest struct {
	capability    string
	input         map[string]any
	authorization string
}

func TestCompatibleCommandGrammar(t *testing.T) {
	requests := make(chan observedRequest, 20)
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		decoder := json.NewDecoder(request.Body)
		decoder.UseNumber()
		var body struct {
			Capability string         `json:"capability"`
			Input      map[string]any `json:"input"`
		}
		if err := decoder.Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		requests <- observedRequest{body.Capability, body.Input, request.Header.Get("Authorization")}
		_, _ = io.WriteString(response, `{}`)
	}))
	defer server.Close()

	expectedCaller := map[string]any{
		"agent_id":      "hermes",
		"connection_id": "local",
		"profile_name":  "default",
		"runtime":       "hermes",
		"session_id":    "session-1",
	}

	tests := []struct {
		name       string
		args       []string
		capability string
		input      map[string]any
	}{
		{"catalog", []string{"catalog"}, "catalog.list", map[string]any{}},
		{"invoke", []string{"invoke", "swarm.lock.list", "--input", `{"ttl":9007199254740993,"文字":"值"}`}, "swarm.lock.list", map[string]any{"ttl": json.Number("9007199254740993"), "文字": "值"}},
		{"sessions list", []string{"sessions", "list"}, "sessions.list", map[string]any{"caller": expectedCaller}},
		{"sessions search", []string{"sessions", "search", "K8s 集群"}, "sessions.search", map[string]any{"q": "K8s 集群", "caller": expectedCaller}},
		{"sessions read default", []string{"sessions", "read"}, "sessions.read", map[string]any{"limit": json.Number("80"), "caller": expectedCaller}},
		{"sessions read options", []string{"sessions", "read", "--key", "codex::s1", "--agent-id", "codex", "--session-id", "s1", "--limit", "17"}, "sessions.read", map[string]any{"key": "codex::s1", "agent_id": "codex", "session_id": "s1", "limit": json.Number("17"), "caller": expectedCaller}},
		{"sessions archive batch", []string{"sessions", "archive", "--key", "codex::s1", "--key", "agy::s2"}, "sessions.archive", map[string]any{"keys": []any{"codex::s1", "agy::s2"}, "caller": expectedCaller}},
		{"sessions unarchive single", []string{"sessions", "unarchive", "--key", "codex::s1"}, "sessions.unarchive", map[string]any{"key": "codex::s1", "caller": expectedCaller}},
		{"sessions handoff defaults", []string{"sessions", "handoff", "--key", "agy::s1"}, "sessions.handoff", map[string]any{"key": "agy::s1", "caller": expectedCaller}},
		{"sessions handoff flags", []string{"sessions", "handoff", "--key", "agy::s1", "--target-agent-id", "codex", "--provider", "openai", "--model", "gpt-5", "--effort", "high", "--operation-id", "op-ho-1", "--no-archive", "--no-migrate-schedules"}, "sessions.handoff", map[string]any{"key": "agy::s1", "target_agent_id": "codex", "provider": "openai", "model": "gpt-5", "effort": "high", "operation_id": "op-ho-1", "archive_source": false, "migrate_schedules": false, "caller": expectedCaller}},
		{"bots list", []string{"bots", "list"}, "bots.list", map[string]any{}},
		{"bots invoke", []string{"bots", "invoke", "--bot", "video-studio", "--operation-id", "op-bot-1", "--title", "宣传片", "--prompt", "做个90秒宣传片", "--attach", "brief.md,logo.png"}, "bots.invoke", map[string]any{"bot": "video-studio", "operation_id": "op-bot-1", "title": "宣传片", "prompt": "做个90秒宣传片", "attach_paths": []any{"brief.md", "logo.png"}, "caller": expectedCaller}},
		{"secrets list", []string{"secrets", "list"}, "secrets.list", map[string]any{"caller": expectedCaller}},
		{"secrets token", []string{"secrets", "token", "--alias", "pub_api", "--force-refresh", "true"}, "secrets.token", map[string]any{"alias": "pub_api", "force_refresh": true, "caller": expectedCaller}},
		{"secrets gateway-url", []string{"secrets", "gateway-url", "--alias", "pub_api", "--auth", "token", "--ttl", "600"}, "secrets.gateway", map[string]any{"alias": "pub_api", "auth_mode": "token", "ttl_seconds": json.Number("600"), "caller": expectedCaller}},
		{"secrets http", []string{"secrets", "http", "--alias", "pub_api", "--method", "POST", "--url", "https://api.example.com/v1/posts", "--auth", "token", "-H", "Content-Type: application/json", "-d", `{"title":"ok"}`}, "secrets.http", map[string]any{"alias": "pub_api", "method": "POST", "url": "https://api.example.com/v1/posts", "auth_mode": "token", "headers": map[string]any{"Content-Type": "application/json"}, "body": `{"title":"ok"}`, "caller": expectedCaller}},
		{"schedules list", []string{"schedules", "list"}, "schedules.list", map[string]any{"session_key": "hermes::session-1", "caller": expectedCaller}},
		{"schedules create once", []string{"schedules", "create", "--name", "检查部署", "--in", "10m", "--when-busy", "queue", "--prompt", "检查状态"}, "schedules.create", map[string]any{"name": "检查部署", "prompt": "检查状态", "schedule_kind": "once", "delay_seconds": json.Number("600"), "when_busy": "queue", "session_key": "hermes::session-1", "caller": expectedCaller}},
		{"schedules create cron", []string{"schedules", "create", "--cron", "0 9 * * 1-5", "--timezone", "Asia/Shanghai", "--prompt", "工作日早报"}, "schedules.create", map[string]any{"prompt": "工作日早报", "schedule_kind": "cron", "cron_expr": "0 9 * * 1-5", "timezone": "Asia/Shanghai", "session_key": "hermes::session-1", "caller": expectedCaller}},
		{"schedules update", []string{"schedules", "update", "--id", "sched-1", "--enabled", "false"}, "schedules.update", map[string]any{"id": "sched-1", "enabled": false, "session_key": "hermes::session-1", "caller": expectedCaller}},
		{"schedules delete", []string{"schedules", "delete", "--id", "sched-1"}, "schedules.delete", map[string]any{"id": "sched-1", "session_key": "hermes::session-1", "caller": expectedCaller}},
		{"todos list", []string{"todos", "list", "--status", "open", "--priority", "high", "--project", "财务", "--query", "报销", "--limit", "20"}, "todos.list", map[string]any{"status": "open", "priority": "high", "project_key": "财务", "query": "报销", "limit": json.Number("20")}},
		{"todos create", []string{"todos", "create", "--text", "提交差旅报销", "--priority", "high", "--due", "2026-12-11", "--owner", "luwei", "--project", "行政", "--note", "附发票", "--linked-session", "codex::s-1", "--source-path", "/docs/reimburse.md", "--reminder-at", "2026-12-11T09:30:00+08:00", "--reminder-channel", "wechat", "--recurrence", "weekly:fri"}, "todos.create", map[string]any{"text": "提交差旅报销", "priority": "high", "due_date": "2026-12-11", "owner": "luwei", "project_key": "行政", "note": "附发票", "linked_session_key": "codex::s-1", "source_path": "/docs/reimburse.md", "reminder_at": "2026-12-11T09:30:00+08:00", "reminder_channel": "wechat", "recurrence": "weekly:fri"}},
		{"todos update", []string{"todos", "update", "--id", "todo_abc", "--status", "done", "--due", "", "--note", "已提交", "--linked-session", "", "--recurrence", "daily"}, "todos.update", map[string]any{"id": "todo_abc", "status": "done", "due_date": "", "note": "已提交", "linked_session_key": "", "recurrence": "daily"}},
		{"todos done", []string{"todos", "done", "--id", "todo_abc"}, "todos.update", map[string]any{"id": "todo_abc", "status": "done"}},
		{"todos delete", []string{"todos", "delete", "--id", "todo_abc"}, "todos.delete", map[string]any{"id": "todo_abc"}},
		{"todos feedback", []string{"todos", "feedback", "--id", "todo_abc", "--decision", "fix_in_execution", "--reason", "落地调优项"}, "todos.feedback", map[string]any{"id": "todo_abc", "decision": "fix_in_execution", "reason": "落地调优项"}},
		{"todos feedbacks", []string{"todos", "feedbacks", "--decision", "out_of_scope", "--limit", "15"}, "todos.feedback.list", map[string]any{"decision": "out_of_scope", "limit": json.Number("15")}},
		{"todos list include meetings", []string{"todos", "list", "--include-meetings", "--owner", "郭路伟", "--status", "open"}, "todos.list", map[string]any{"include_meetings": true, "owner": "郭路伟", "status": "open"}},
		{"meetings list", []string{"meetings", "list", "--status", "open_actions", "--project", "OpsCore", "--query", "周例会", "--limit", "10"}, "meetings.list", map[string]any{"status": "open_actions", "project_key": "OpsCore", "query": "周例会", "limit": json.Number("10")}},
		{"meetings get", []string{"meetings", "get", "--id", "mtg_1", "--no-transcript"}, "meetings.get", map[string]any{"id": "mtg_1", "include_transcript": false}},
		{"meetings action-items list", []string{"meetings", "action-items", "list", "--meeting-id", "mtg_1", "--status", "open", "--owner", "张工"}, "meetings.action_items.list", map[string]any{"meeting_id": "mtg_1", "status": "open", "owner": "张工"}},
		{"meetings action-items update", []string{"meetings", "action-items", "update", "--id", "act_1", "--meeting-id", "mtg_1", "--status", "done", "--note", "已核对"}, "meetings.action_items.update", map[string]any{"id": "act_1", "meeting_id": "mtg_1", "status": "done", "note": "已核对"}},
		{"meetings action-items done", []string{"meetings", "action-items", "done", "--id", "act_1"}, "meetings.action_items.update", map[string]any{"id": "act_1", "status": "done"}},
		{"meetings action-items delete", []string{"meetings", "action-items", "delete", "--id", "act_2", "--meeting-id", "mtg_1"}, "meetings.action_items.delete", map[string]any{"id": "act_2", "meeting_id": "mtg_1"}},
		{"meetings action-items feedback", []string{"meetings", "action-items", "feedback", "--id", "act_3", "--decision", "out_of_scope", "--reason", "非我职责", "--no-notify"}, "meetings.action_items.feedback", map[string]any{"id": "act_3", "decision": "out_of_scope", "reason": "非我职责", "notify_hub": false}},
		{"mind overview", []string{"mind", "overview", "--realm", "work"}, "mind.overview", map[string]any{"realm": "work"}},
		{"mind realms projects", []string{"mind", "realms", "projects", "--realm", "life"}, "mind.realms.projects", map[string]any{"realm": "life"}},
		{"mind realms migrate-session", []string{"mind", "realms", "migrate-session", "--realm", "work", "--agent-id", "codex", "--session-id", "sess-1", "--replace-old-workspace", "/old/pm", "--unbind-legacy-project", "--set-active", "--ensure-nightly"}, "mind.realms.migrate_session", map[string]any{"realm": "work", "agent_id": "codex", "session_id": "sess-1", "replace_old_workspace": "/old/pm", "unbind_legacy_project": true, "set_active": true, "ensure_nightly": true}},
		{"mind identity", []string{"mind", "identity", "--name", "郭路伟", "--tagline", "中后台架构小组长", "--values", "架构底线,务实推进"}, "mind.identity.set", map[string]any{"owner_name": "郭路伟", "tagline": "中后台架构小组长", "core_values": []any{"架构底线", "务实推进"}}},
		{"mind entities upsert", []string{"mind", "entities", "upsert", "--realm", "work", "--ref", "sys:kexin", "--kind", "project", "--name", "可信数据空间", "--importance", "5", "--project", "可信空间"}, "mind.entities.upsert", map[string]any{"realm": "work", "ref": "sys:kexin", "kind": "project", "name": "可信数据空间", "importance": json.Number("5"), "linked_project": "可信空间"}},
		{"mind relations upsert", []string{"mind", "relations", "upsert", "--realm", "work", "--from", "person:glw", "--to", "sys:kexin", "--rel", "pm", "--label", "主责 PM"}, "mind.relations.upsert", map[string]any{"realm": "work", "from": "person:glw", "to": "sys:kexin", "rel": "pm", "label": "主责 PM"}},
		{"mind memories add", []string{"mind", "memories", "add", "--realm", "work", "--kind", "decision", "--title", "初期暂不拉双专线", "--content", "业务方拍板初期人少暂不拉双专线", "--impact", "high", "--pinned"}, "mind.memories.add", map[string]any{"realm": "work", "kind": "decision", "title": "初期暂不拉双专线", "content": "业务方拍板初期人少暂不拉双专线", "impact": "high", "pinned": true}},
		{"mind capture schedule event", []string{"mind", "capture", "--realm", "life", "--kind", "event", "--title", "周末带家人体检", "--content", "周六上午医院体检", "--date", "2026-12-12", "--time-range", "08:30-11:30", "--time-blocking"}, "mind.memories.add", map[string]any{"realm": "life", "kind": "event", "title": "周末带家人体检", "content": "周六上午医院体检", "scheduled_date": "2026-12-12", "time_range": "08:30-11:30", "time_blocking": true}},
		{"mind memories delete", []string{"mind", "memories", "delete", "--id", "mem_1"}, "mind.memories.delete", map[string]any{"id": "mem_1"}},
		{"mind principles upsert", []string{"mind", "principles", "upsert", "--realm", "work", "--category", "redline", "--title", "管理端绝不外露", "--statement", "生产管理端禁止公网暴露", "--confidence", "0.96"}, "mind.principles.upsert", map[string]any{"realm": "work", "category": "redline", "title": "管理端绝不外露", "statement": "生产管理端禁止公网暴露", "confidence": json.Number("0.96"), "active": true}},
		{"mind principles delete", []string{"mind", "principles", "delete", "--id", "prin_1"}, "mind.principles.delete", map[string]any{"id": "prin_1"}},
		{"mind schedule", []string{"mind", "schedule", "--realm", "life", "--days", "14"}, "mind.schedule", map[string]any{"realm": "life", "days": json.Number("14")}},
		{"mind conflicts alias", []string{"mind", "conflicts", "--realm", "work", "--days", "7"}, "mind.schedule", map[string]any{"realm": "work", "days": json.Number("7")}},
		{"mind decisions calibrate", []string{"mind", "decisions", "calibrate", "--id", "dec_1", "--outcome", "accurate", "--lesson", "分期止损有效"}, "mind.decisions.calibrate", map[string]any{"id": "dec_1", "outcome": "accurate", "lesson": "分期止损有效"}},
		{"mind pulse by name", []string{"mind", "pulse", "--realm", "life", "--name", "老爸"}, "mind.pulse", map[string]any{"realm": "life", "name": "老爸"}},
		{"mind domino by ref", []string{"mind", "domino", "--realm", "work", "--ref", "sys:core-api", "--scenario", "延期两周"}, "mind.domino", map[string]any{"realm": "work", "ref": "sys:core-api", "scenario": "延期两周"}},
		{"mind ghostwrite external llm", []string{"mind", "ghostwrite", "--realm", "life", "--target", "老爸", "--role", "family", "--intent", "周六一起吃饭", "--allow-external-llm"}, "mind.ghostwrite", map[string]any{"realm": "life", "target_name": "老爸", "audience_role": "family", "intent": "周六一起吃饭", "allow_external_llm": true}},
		{"mind proposals create", []string{"mind", "proposals", "create", "--realm", "life", "--kind", "project_binding", "--title", "建议归入生活域", "--summary", "家庭健身记录", "--confidence", "0.88", "--project-key", "project:local\x00fit", "--project-name", "健身计划", "--workspace", "/home/luwei/fit", "--tag", "生活"}, "mind.proposals.create", map[string]any{"realm": "life", "kind": "project_binding", "title": "建议归入生活域", "summary": "家庭健身记录", "confidence": json.Number("0.88"), "project_key": "project:local\x00fit", "project_name": "健身计划", "workspace": "/home/luwei/fit", "tag": "生活"}},
		{"mind proposals resolve", []string{"mind", "proposals", "resolve", "--id", "prop_1", "--action", "accept"}, "mind.proposals.resolve", map[string]any{"id": "prop_1", "action": "accept"}},
		{"mind capsule", []string{"mind", "capsule", "--realm", "work", "--query", "可信空间", "--max-chars", "1600"}, "mind.capsule", map[string]any{"realm": "work", "query": "可信空间", "max_chars": json.Number("1600")}},
		{"mind assimilate", []string{"mind", "assimilate", "--realm", "work", "--since", "7d", "--auto-commit"}, "mind.assimilate", map[string]any{"realm": "work", "since": "7d", "auto_commit": true}},
		{"mind mirror", []string{"mind", "mirror", "--realm", "work", "--prompt", "这事怎么回程总？", "--save"}, "mind.mirror", map[string]any{"realm": "work", "prompt": "这事怎么回程总？", "save_as_memory": true}},
		{"mind cases list", []string{"mind", "cases", "list", "--realm", "work", "--mount-id", "mnt_1", "--limit", "20"}, "mind.cases.list", map[string]any{"realm": "work", "mount_id": "mnt_1", "limit": json.Number("20")}},
		{"mind mounts list", []string{"mind", "mounts", "list", "--realm", "work"}, "mind.mounts.list", map[string]any{"realm": "work"}},
		{"mind recall", []string{"mind", "recall", "--query", "脱敏网关排查", "--realm", "work", "--project", "astrorder", "--layer", "all", "--detail", "l0", "--limit", "6", "--include-stale"}, "mind.recall", map[string]any{"query": "脱敏网关排查", "realm": "work", "project": "astrorder", "layer": "all", "detail": "l0", "limit": json.Number("6"), "include_stale": true}},
		{"mind learn", []string{"mind", "learn", "--topic", "k8s-oom-triage", "--title", "K8s Pod OOM 排查要点", "--summary", "先看 cgroup OOMKilled 再核对 Go GOMEMLIMIT", "--body", "完整排查步骤", "--kind", "pattern", "--realm", "work", "--project", "opscore", "--tags", "k8s,oom", "--supersedes", "know_old"}, "mind.knowledge.upsert", map[string]any{"topic": "k8s-oom-triage", "title": "K8s Pod OOM 排查要点", "summary": "先看 cgroup OOMKilled 再核对 Go GOMEMLIMIT", "body": "完整排查步骤", "kind": "pattern", "realm": "work", "project": "opscore", "tags": []any{"k8s", "oom"}, "supersedes_id": "know_old"}},
		{"mind knowledge list", []string{"mind", "knowledge", "list", "--realm", "work", "--project", "astrorder", "--kind", "project_rule", "--status", "active", "--query", "SQLite", "--limit", "20"}, "mind.knowledge.list", map[string]any{"realm": "work", "project": "astrorder", "kind": "project_rule", "status": "active", "query": "SQLite", "limit": json.Number("20")}},
		{"mind knowledge get", []string{"mind", "knowledge", "get", "--id", "know_123"}, "mind.knowledge.get", map[string]any{"id": "know_123"}},
		{"mind knowledge status", []string{"mind", "knowledge", "status", "--id", "know_123", "--status", "stale", "--verify"}, "mind.knowledge.status", map[string]any{"id": "know_123", "status": "stale", "verify": true}},
		{"mind knowledge delete", []string{"mind", "knowledge", "delete", "--id", "know_123"}, "mind.knowledge.delete", map[string]any{"id": "know_123"}},
		{"sessions digest", []string{"sessions", "digest", "--tag", "公司", "--project", "可信空间,k8s", "--since", "24h", "--limit", "10", "--max-chars-per-session", "800"}, "sessions.digest", map[string]any{"tags": []any{"公司"}, "projects": []any{"可信空间", "k8s"}, "since": "24h", "limit": json.Number("10"), "max_chars_per_session": json.Number("800"), "caller": expectedCaller}},
		{"sessions spawn high-sens auto-route & options", []string{"sessions", "spawn", "--operation-id", "op-hs-1", "--project", "可信空间", "--prompt", "审查保密协议", "--attach", "/docs/保密协议.docx", "--no-shared-profile"}, "sessions.delegate", map[string]any{"operation_id": "op-hs-1", "project": "可信空间", "prompt": "审查保密协议", "attach_paths": []any{"/docs/保密协议.docx"}, "no_shared_profile": true, "caller": expectedCaller}},
		{"watch list", []string{"watch", "list"}, "workspace.watch.list", map[string]any{}},
		{"watch add", []string{"watch", "add", "--path", "/workspace/docs", "--project", "可信空间", "--debounce", "5", "--ignore", "*.bak"}, "workspace.watch.add", map[string]any{"path": "/workspace/docs", "project_name": "可信空间", "debounce_seconds": json.Number("5"), "ignore_patterns": []any{"*.bak"}}},
		{"watch remove", []string{"watch", "remove", "--id", "watch_1"}, "workspace.watch.remove", map[string]any{"id": "watch_1"}},
		{"governance get", []string{"governance", "get"}, "governance.get", map[string]any{}},
		{"governance set", []string{"governance", "set", "--tag", "公司", "--shared-profile", "/docs/pref.md", "--add-sensitivity-rule", "*客户名单*"}, "governance.update", map[string]any{"tag": "公司", "shared_profile_paths": []any{"/docs/pref.md"}, "add_sensitivity_rules": []any{"*客户名单*"}}},
		{"sessions spawn watch and project", []string{"sessions", "spawn", "--operation-id", "op-w-1", "--agent-id", "codex", "--project", "可信空间", "--prompt", "审查方案", "--notify-on-complete", "--watch-timeout", "900"}, "sessions.delegate", map[string]any{"operation_id": "op-w-1", "agent_id": "codex", "project": "可信空间", "prompt": "审查方案", "notify_on_complete": true, "watch_timeout_seconds": json.Number("900"), "caller": expectedCaller}},
		{"sessions watch", []string{"sessions", "watch", "--key", "codex::child-1", "--timeout", "600"}, "sessions.watch", map[string]any{"key": "codex::child-1", "timeout_seconds": json.Number("600"), "caller": expectedCaller}},
		{"sessions unwatch", []string{"sessions", "unwatch", "--key", "codex::child-1"}, "sessions.unwatch", map[string]any{"key": "codex::child-1", "caller": expectedCaller}},
		{"sessions watches", []string{"sessions", "watches"}, "sessions.watches", map[string]any{"caller": expectedCaller}},
		{"gitlab pipelines", []string{"gitlab", "pipelines", "--ref", "main", "--limit", "5"}, "gitlab.pipelines", map[string]any{"ref": "main", "limit": json.Number("5"), "caller": expectedCaller}},
		{"gitlab status default", []string{"gitlab", "status"}, "gitlab.pipeline", map[string]any{"caller": expectedCaller}},
		{"gitlab status pipeline", []string{"gitlab", "status", "--pipeline-id", "301", "--project", "team/app"}, "gitlab.pipeline", map[string]any{"pipeline_id": json.Number("301"), "project": "team/app", "caller": expectedCaller}},
		{"gitlab log", []string{"gitlab", "log", "--job-id", "77", "--tail", "120"}, "gitlab.job_log", map[string]any{"job_id": json.Number("77"), "tail": json.Number("120"), "caller": expectedCaller}},
		{"learning status", []string{"learning", "status", "--status", "open"}, "learning.status", map[string]any{"status": "open"}},
		{"learning update", []string{"learning", "update", "--topic-id", "lt-1", "--status", "mastered", "--notes", "已掌握", "--notes-file", "notes/a.md"}, "learning.update", map[string]any{"topic_id": "lt-1", "status": "mastered", "study_notes": "已掌握", "notes_file_path": "notes/a.md"}},
		{"learning scan", []string{"learning", "scan", "--days", "14"}, "learning.scan", map[string]any{"lookback_days": json.Number("14")}},
		{"ext list", []string{"ext", "list"}, "ext.list", map[string]any{}},
		{"ext call json and flags", []string{"ext", "call", "com.acme.ci", "status", "--json", `{"limit":5}`, "--workspace", "/repo", "--project", "acme/app", "-p", "ref=main", "--param", "env=prod", "--job-id", "42"}, "ext.com.acme.ci.status", map[string]any{"limit": json.Number("5"), "workspace": "/repo", "project": "acme/app", "ref": "main", "env": "prod", "job_id": "42", "caller": expectedCaller}},
		{"agents", []string{"agents"}, "agents.list", map[string]any{}},
		{"machines", []string{"machines"}, "machines.list", map[string]any{}},
		{"projects", []string{"projects"}, "projects.list", map[string]any{}},
		{"projects list", []string{"projects", "list"}, "projects.list", map[string]any{}},
		{"projects list tag filter", []string{"projects", "list", "--tag", "办公", "--office-only", "--query", "空间"}, "projects.list", map[string]any{"tag": "办公", "office_only": true, "query": "空间"}},
		{"projects create", []string{"projects", "create", "--workspace", "/workspace/demo", "--name", "Demo", "--agent-id", "codex", "--connection-id", "local", "--mkdir", "--tags", "办公,重点", "--office"}, "projects.create", map[string]any{"workspace": "/workspace/demo", "name": "Demo", "agent_id": "codex", "connection_id": "local", "create_dir": true, "tags": "办公,重点", "office_mode": true, "caller": expectedCaller}},
		{"projects rename", []string{"projects", "rename", "--workspace", "/workspace/demo", "--name", "演示项目"}, "projects.rename", map[string]any{"workspace": "/workspace/demo", "name": "演示项目", "caller": expectedCaller}},
		{"projects update", []string{"projects", "update", "--project", "演示项目", "--add-tags", "办公", "--office", "true"}, "projects.update", map[string]any{"project": "演示项目", "add_tags": "办公", "office_mode": true, "caller": expectedCaller}},
	}

	lookup := mapLookup(map[string]string{
		"ASTRORDER_AGENT_TOKEN":          "secret",
		"ASTRORDER_AGENT_URL":            server.URL + "/",
		"ASTRORDER_CALLER_AGENT_ID":      "hermes",
		"ASTRORDER_CALLER_CONNECTION_ID": "local",
		"ASTRORDER_CALLER_PROFILE_NAME":  "default",
		"ASTRORDER_CALLER_RUNTIME":       "hermes",
		"ASTRORDER_CALLER_SESSION_ID":    "session-1",
	})
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := Run(context.Background(), test.args, strings.NewReader("ignored"), &stdout, &stderr, lookup); code != 0 {
				t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
			}
			if stdout.String() != "{}\n" || stderr.Len() != 0 {
				t.Fatalf("stdout = %q, stderr = %q", stdout.String(), stderr.String())
			}
			got := <-requests
			if got.capability != test.capability || !reflect.DeepEqual(got.input, test.input) || got.authorization != "Bearer secret" {
				t.Fatalf("request = %#v, want capability=%q input=%#v", got, test.capability, test.input)
			}
		})
	}
}

func TestInvokePreservesBigIntegersAndUTF8InOutput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		_, _ = io.WriteString(response, `{"seq":9007199254740993,"文字":"<页面>"}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"catalog"}, strings.NewReader(""), &stdout, &stderr, mapLookup(map[string]string{
		"ASTRORDER_AGENT_TOKEN": "token",
		"ASTRORDER_AGENT_URL":   server.URL,
	}))
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
	}
	want := "{\n  \"seq\": 9007199254740993,\n  \"文字\": \"<页面>\"\n}\n"
	if stdout.String() != want {
		t.Fatalf("stdout = %q, want %q", stdout.String(), want)
	}
}

func TestTokenPrecedenceAndInjectedTokenFile(t *testing.T) {
	tests := []struct {
		name        string
		environment map[string]string
		want        string
		wantFile    string
	}{
		{
			name: "agent before all", want: "agent",
			environment: map[string]string{"ASTRORDER_AGENT_TOKEN": "agent", "ASTRORDER_BROWSER_SECRET": "browser", "ASTRORDER_CONNECTOR_SECRET": "connector", "ASTRORDER_TOKEN_FILE": "fixture.token"},
		},
		{
			name: "browser before connector", want: "browser",
			environment: map[string]string{"ASTRORDER_BROWSER_SECRET": "browser", "ASTRORDER_CONNECTOR_SECRET": "connector", "ASTRORDER_TOKEN_FILE": "fixture.token"},
		},
		{
			name: "connector before file", want: "connector",
			environment: map[string]string{"ASTRORDER_CONNECTOR_SECRET": "connector", "ASTRORDER_TOKEN_FILE": "fixture.token"},
		},
		{
			name: "explicit fixture file", want: "file-token", wantFile: "fixture.token",
			environment: map[string]string{"ASTRORDER_TOKEN_FILE": "fixture.token"},
		},
		{
			name: "default fixture file", want: "file-token", wantFile: ".token",
			environment: map[string]string{},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var gotAuthorization string
			server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
				gotAuthorization = request.Header.Get("Authorization")
				_, _ = io.WriteString(response, `{}`)
			}))
			defer server.Close()
			test.environment["ASTRORDER_AGENT_URL"] = server.URL
			var gotFile string
			config := Config{ReadFile: func(path string) ([]byte, error) {
				gotFile = path
				return []byte("  file-token\n"), nil
			}}
			var stdout, stderr bytes.Buffer
			code := RunWithConfig(context.Background(), []string{"catalog"}, strings.NewReader(""), &stdout, &stderr, mapLookup(test.environment), config)
			if code != 0 {
				t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
			}
			if gotAuthorization != "Bearer "+test.want || gotFile != test.wantFile {
				t.Fatalf("authorization = %q, file = %q", gotAuthorization, gotFile)
			}
		})
	}
}

func TestDefaultURLIsLoopback30001(t *testing.T) {
	if defaultRequestTimeout != 60*time.Second {
		t.Fatalf("default request timeout = %s", defaultRequestTimeout)
	}
	var target string
	client := &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		target = request.URL.String()
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{}`)),
			Request:    request,
		}, nil
	})}
	var stdout, stderr bytes.Buffer
	code := RunWithConfig(context.Background(), []string{"catalog"}, strings.NewReader(""), &stdout, &stderr, mapLookup(map[string]string{"ASTRORDER_AGENT_TOKEN": "token"}), Config{HTTPClient: client})
	if code != 0 || stderr.Len() != 0 || target != "http://127.0.0.1:30001/api/v1/agent/invoke" {
		t.Fatalf("exit = %d, target = %q, stderr = %q", code, target, stderr.String())
	}
}

func TestBrowserRunHasLongerDefaultTimeout(t *testing.T) {
	env := mapLookup(map[string]string{
		"ASTRORDER_AGENT_TOKEN":          "secret",
		"ASTRORDER_CALLER_AGENT_ID":      "hermes",
		"ASTRORDER_CALLER_CONNECTION_ID": "local",
		"ASTRORDER_CALLER_PROFILE_NAME":  "default",
		"ASTRORDER_CALLER_RUNTIME":       "hermes",
		"ASTRORDER_CALLER_SESSION_ID":    "session-1",
	})
	client := &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		deadline, ok := request.Context().Deadline()
		if !ok || time.Until(deadline) < 29*time.Minute {
			t.Error("browser task received a short request timeout")
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`)), Request: request}, nil
	})}
	var stdout, stderr bytes.Buffer
	if code := RunWithConfig(context.Background(), []string{"invoke", "browser.run", "--input", `{"url":"https://example.com","goal":"read"}`}, strings.NewReader(""), &stdout, &stderr, env, Config{HTTPClient: client}); code != 0 {
		t.Fatal(code, stderr.String())
	}
}

func TestColabComputeExtCallHasLongerDefaultTimeout(t *testing.T) {
	env := mapLookup(map[string]string{
		"ASTRORDER_AGENT_TOKEN":          "secret",
		"ASTRORDER_CALLER_AGENT_ID":      "hermes",
		"ASTRORDER_CALLER_CONNECTION_ID": "local",
		"ASTRORDER_CALLER_PROFILE_NAME":  "default",
		"ASTRORDER_CALLER_RUNTIME":       "hermes",
		"ASTRORDER_CALLER_SESSION_ID":    "session-1",
	})
	client := &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		deadline, ok := request.Context().Deadline()
		if !ok || time.Until(deadline) < 14*time.Minute {
			t.Errorf("colab-compute ext call received too short request timeout: %s", time.Until(deadline))
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`)), Request: request}, nil
	})}
	var stdout, stderr bytes.Buffer
	if code := RunWithConfig(context.Background(), []string{"ext", "call", "colab-compute", "exec", "--param", "code=1+1"}, strings.NewReader(""), &stdout, &stderr, env, Config{HTTPClient: client}); code != 0 {
		t.Fatal(code, stderr.String())
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (function roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}

func TestMissingTokenAndInputErrorsAreHumanAndDoNotCallUpstream(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer server.Close()

	tests := []struct {
		name        string
		args        []string
		environment map[string]string
		code        int
		want        string
	}{
		{"missing token", []string{"catalog"}, map[string]string{"ASTRORDER_AGENT_URL": server.URL}, 1, "Missing Astrorder agent token (ASTRORDER_AGENT_TOKEN or .token)\n"},
		{"array input", []string{"invoke", "catalog.list", "--input", "[]"}, map[string]string{"ASTRORDER_AGENT_TOKEN": "secret", "ASTRORDER_AGENT_URL": server.URL}, 1, "--input must be a JSON object\n"},
		{"number input", []string{"invoke", "catalog.list", "--input", "1"}, map[string]string{"ASTRORDER_AGENT_TOKEN": "secret", "ASTRORDER_AGENT_URL": server.URL}, 1, "--input must be a JSON object\n"},
		{"invalid JSON", []string{"invoke", "catalog.list", "--input", "{"}, map[string]string{"ASTRORDER_AGENT_TOKEN": "secret", "ASTRORDER_AGENT_URL": server.URL}, 1, "invalid --input JSON:"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			config := Config{ReadFile: func(string) ([]byte, error) { return nil, io.ErrUnexpectedEOF }}
			code := RunWithConfig(context.Background(), test.args, strings.NewReader(""), &stdout, &stderr, mapLookup(test.environment), config)
			if code != test.code || stdout.Len() != 0 {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
			}
			if test.name == "invalid JSON" {
				if !strings.HasPrefix(stderr.String(), test.want) || !strings.HasSuffix(stderr.String(), "\n") {
					t.Fatalf("stderr = %q", stderr.String())
				}
			} else if stderr.String() != test.want {
				t.Fatalf("stderr = %q, want %q", stderr.String(), test.want)
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatalf("upstream calls = %d", calls.Load())
	}
}

func TestHelpUsageAndRegistrationsShareGrammar(t *testing.T) {
	registrations := Registrations()
	commands := make([]string, 0, len(registrations))
	for _, registration := range registrations {
		if registration.Program != programName {
			t.Fatalf("program = %q", registration.Program)
		}
		commands = append(commands, registration.Command)
	}
	wantCommands := []string{
		"catalog", "invoke", "sessions",
		"sessions list", "sessions search", "sessions read", "sessions digest",
		"sessions spawn", "sessions delegate", "sessions operation",
		"sessions send", "sessions stop", "sessions delete", "sessions archive", "sessions unarchive", "sessions handoff", "sessions tree",
		"sessions watch", "sessions unwatch", "sessions watches",
		"schedules", "schedules list", "schedules create", "schedules update", "schedules delete",
		"todos", "todos list", "todos create", "todos update", "todos done", "todos delete", "todos feedback", "todos feedbacks",
		"meetings", "meetings list", "meetings get", "meetings action-items", "meetings action-items list", "meetings action-items update", "meetings action-items done", "meetings action-items delete", "meetings action-items feedback",
		"mind", "mind recall", "mind learn", "mind knowledge", "mind knowledge list", "mind knowledge get", "mind knowledge upsert", "mind knowledge status", "mind knowledge delete", "mind overview", "mind identity", "mind realms", "mind realms list", "mind realms upsert", "mind realms projects", "mind realms migrate-session", "mind entities", "mind entities list", "mind entities get", "mind entities upsert", "mind entities delete", "mind relations", "mind relations upsert", "mind relations delete", "mind memories", "mind memories list", "mind memories add", "mind memories delete", "mind capture", "mind principles", "mind principles list", "mind principles upsert", "mind principles delete", "mind schedule", "mind conflicts", "mind proposals", "mind proposals list", "mind proposals create", "mind proposals resolve", "mind batch", "mind capsule", "mind assimilate", "mind mirror", "mind loops", "mind loops resolve", "mind briefing", "mind briefing publish", "mind council", "mind decisions", "mind decisions list", "mind decisions log", "mind decisions calibrate", "mind preflight", "mind preflight resolve", "mind preflight reconcile", "mind cases", "mind cases list", "mind mounts", "mind mounts list", "mind dream", "mind graphrag", "mind pulse", "mind domino", "mind reflex", "mind reflex run", "mind ghostwrite", "mind style", "mind style samples", "mind style sample-add", "mind style sample-delete", "mind saydo", "mind warroom", "mind copilot",
		"watch", "watch list", "watch add", "watch remove",
		"governance", "governance get", "governance set",
		"bots", "bots list", "bots invoke",
		"secrets", "secrets list", "secrets http", "secrets token", "secrets gateway-url", "secrets exec",
		"gitlab", "gitlab pipelines", "gitlab status", "gitlab log",
		"learning", "learning status", "learning ingest", "learning update", "learning scan",
		"ext", "ext list", "ext call",
		"browser", "browser eval", "browser screenshot", "browser visual-check", "browser open", "browser snapshot", "browser click", "browser fill", "browser press", "browser scroll", "browser wait", "browser tabs", "browser diagnostics", "browser back", "browser forward", "browser reload",
		"desktop", "desktop status", "desktop displays", "desktop windows", "desktop snapshot", "desktop screenshot", "desktop visual-check", "desktop app", "desktop click", "desktop type", "desktop scroll", "desktop move", "desktop shortcut", "desktop wait", "desktop clipboard", "desktop multi-select", "desktop multi-edit", "desktop steps", "desktop avatar-display", "desktop guide", "desktop find-target",
		"agents", "machines", "projects", "projects list", "projects create", "projects rename", "projects update", "bind",
	}
	if !reflect.DeepEqual(commands, wantCommands) {
		t.Fatalf("commands = %#v", commands)
	}
	var readRegistration *Registration
	for index := range registrations {
		if registrations[index].Command == "sessions read" {
			readRegistration = &registrations[index]
		}
	}
	if readRegistration == nil {
		t.Fatal("sessions read registration missing")
	}
	var limit *OptionRegistration
	for index := range readRegistration.Options {
		if readRegistration.Options[index].Name == "limit" {
			limit = &readRegistration.Options[index]
		}
	}
	if limit == nil || !limit.HasDefault || limit.Default != 80 || limit.Type != "integer" || limit.Metavar != "LIMIT" || !reflect.DeepEqual(limit.Flags, []string{"--limit"}) {
		t.Fatalf("limit metadata = %#v", limit)
	}
	readRegistration.Options[0].Flags[0] = "mutated"
	fresh := Registrations()
	if fresh[5].Options[0].Flags[0] != "-h" {
		t.Fatalf("Registrations returned mutable shared metadata: %#v", fresh[5].Options[0])
	}

	var stdout, stderr bytes.Buffer
	if code := Run(context.Background(), []string{"--help"}, strings.NewReader(""), &stdout, &stderr, nil); code != 0 || stderr.Len() != 0 {
		t.Fatalf("root help exit = %d, stderr = %q", code, stderr.String())
	}
	normalizedHelp := strings.Join(strings.Fields(stdout.String()), " ")
	for _, text := range []string{"usage: aoa [-h] {catalog,invoke,sessions,schedules,todos,meetings,mind,watch,governance,bots,secrets,gitlab,learning,ext,browser,desktop,agents,machines,projects,bind} ...", "Call Astrorder agent APIs", "catalog", "List capabilities", "invoke", "Call a capability by id"} {
		if !strings.Contains(normalizedHelp, text) {
			t.Fatalf("root help missing %q:\n%s", text, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"invoke", "--help"}, strings.NewReader(""), &stdout, &stderr, nil); code != 0 || stderr.Len() != 0 || !strings.Contains(strings.Join(strings.Fields(stdout.String()), " "), "usage: aoa invoke [-h] [--input INPUT] [--input-file INPUT_FILE] capability") {
		t.Fatalf("invoke help exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"sessions", "read", "--help"}, strings.NewReader(""), &stdout, &stderr, nil); code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), "usage: aoa sessions read") || !strings.Contains(stdout.String(), "--limit LIMIT") {
		t.Fatalf("nested help exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code := Run(context.Background(), []string{"sessions", "read", "--limit", "nope"}, strings.NewReader(""), &stdout, &stderr, nil)
	if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "usage: aoa sessions read") || !strings.Contains(stderr.String(), "aoa sessions read: error: argument --limit: invalid int value: 'nope'") {
		t.Fatalf("parse error exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
}

func TestCancellationStopsOneInFlightRequest(t *testing.T) {
	var requests atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		<-release
	}))
	defer server.Close()
	defer close(release)

	var stdout, stderr bytes.Buffer
	started := time.Now()
	code := RunWithConfig(context.Background(), []string{"catalog"}, strings.NewReader(""), &stdout, &stderr, mapLookup(map[string]string{
		"ASTRORDER_AGENT_TOKEN": "token",
		"ASTRORDER_AGENT_URL":   server.URL,
	}), Config{RequestTimeout: 30 * time.Millisecond})
	if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "context deadline exceeded") {
		t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("cancellation took %s", elapsed)
	}
	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}
}

func TestUpstreamFailuresPreserveBoundedBodyAndNeverRetryOrRedirect(t *testing.T) {
	t.Run("original body", func(t *testing.T) {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			requests.Add(1)
			response.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(response, "上游失败: exact body")
		}))
		defer server.Close()
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), []string{"catalog"}, strings.NewReader(""), &stdout, &stderr, mapLookup(map[string]string{"ASTRORDER_AGENT_TOKEN": "token", "ASTRORDER_AGENT_URL": server.URL}))
		if code != 1 || stdout.Len() != 0 || stderr.String() != "Astrorder agent API 502: 上游失败: exact body\n" || requests.Load() != 1 {
			t.Fatalf("exit = %d, requests = %d, stdout = %q, stderr = %q", code, requests.Load(), stdout.String(), stderr.String())
		}
	})

	t.Run("bounded body", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			response.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(response, "abcdefgh")
		}))
		defer server.Close()
		var stdout, stderr bytes.Buffer
		code := RunWithConfig(context.Background(), []string{"catalog"}, strings.NewReader(""), &stdout, &stderr, mapLookup(map[string]string{"ASTRORDER_AGENT_TOKEN": "token", "ASTRORDER_AGENT_URL": server.URL}), Config{MaxErrorBodyBytes: 4})
		if code != 1 || stderr.String() != "Astrorder agent API 500: abcd... (truncated)\n" {
			t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
		}
	})

	t.Run("redirect rejected", func(t *testing.T) {
		var first, second atomic.Int32
		secondServer := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			second.Add(1)
			_, _ = io.WriteString(response, `{}`)
		}))
		defer secondServer.Close()
		firstServer := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			first.Add(1)
			response.Header().Set("Location", secondServer.URL+invokePath)
			response.WriteHeader(http.StatusTemporaryRedirect)
		}))
		defer firstServer.Close()
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), []string{"catalog"}, strings.NewReader(""), &stdout, &stderr, mapLookup(map[string]string{"ASTRORDER_AGENT_TOKEN": "token", "ASTRORDER_AGENT_URL": firstServer.URL}))
		if code != 1 || first.Load() != 1 || second.Load() != 0 || !strings.HasPrefix(stderr.String(), "Astrorder agent API 307:") {
			t.Fatalf("exit = %d, first = %d, second = %d, stderr = %q", code, first.Load(), second.Load(), stderr.String())
		}
	})
}

func TestInvalidOrOversizedSuccessResponseFailsWithoutPartialOutput(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		config Config
		want   string
	}{
		{"invalid JSON", "not-json", Config{}, "Astrorder agent API returned invalid JSON:"},
		{"oversized", `{"long":"value"}`, Config{MaxBodyBytes: 5}, "Astrorder agent API response exceeds 5 bytes\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
				_, _ = io.WriteString(response, test.body)
			}))
			defer server.Close()
			var stdout, stderr bytes.Buffer
			code := RunWithConfig(context.Background(), []string{"catalog"}, strings.NewReader(""), &stdout, &stderr, mapLookup(map[string]string{"ASTRORDER_AGENT_TOKEN": "token", "ASTRORDER_AGENT_URL": server.URL}), test.config)
			if code != 1 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), test.want) {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
			}
		})
	}
}

func TestErrorsAndRegistrationsDoNotExposeSecrets(t *testing.T) {
	const secret = "never-print-this-token"
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"catalog"}, strings.NewReader(""), &stdout, &stderr, mapLookup(map[string]string{
		"ASTRORDER_AGENT_TOKEN": secret,
		"ASTRORDER_AGENT_URL":   "://bad-url",
	}))
	registrations, err := json.Marshal(Registrations())
	if err != nil {
		t.Fatal(err)
	}
	combined := stdout.String() + stderr.String() + string(registrations)
	if code != 1 || strings.Contains(combined, secret) || strings.Contains(combined, "ASTRORDER_AGENT_TOKEN") {
		t.Fatalf("exit = %d, unsafe output = %q", code, combined)
	}
}

func TestExtCallMaterializesReturnedImages(t *testing.T) {
	pngBytes := []byte("\x89PNG\r\n\x1a\nfake-desktop-screenshot")
	pngB64 := base64.StdEncoding.EncodeToString(pngBytes)

	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		_ = json.NewEncoder(response).Encode(map[string]any{
			"platform": "windows",
			"backend":  "windows-mcp",
			"action":   "screenshot",
			"text":     "captured display 0",
			"images": []map[string]any{
				{
					"mime_type":   "image/png",
					"data_base64": pngB64,
				},
			},
		})
	}))
	defer server.Close()

	env := mapLookup(map[string]string{
		"ASTRORDER_AGENT_TOKEN":          "token",
		"ASTRORDER_AGENT_URL":            server.URL,
		"ASTRORDER_CALLER_AGENT_ID":      "antigravity",
		"ASTRORDER_CALLER_CONNECTION_ID": "wsl",
		"ASTRORDER_CALLER_PROFILE_NAME":  "default",
		"ASTRORDER_CALLER_RUNTIME":       "antigravity",
		"ASTRORDER_CALLER_SESSION_ID":    "conv-1",
	})

	t.Run("explicit output path", func(t *testing.T) {
		outFile := filepath.Join(t.TempDir(), "nested", "shot.png")
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), []string{"ext", "call", "desktop-control", "screenshot", "-o", outFile}, strings.NewReader(""), &stdout, &stderr, env)
		if code != 0 || stderr.Len() != 0 {
			t.Fatalf("exit=%d stderr=%q", code, stderr.String())
		}
		if strings.Contains(stdout.String(), "data_base64") || strings.Contains(stdout.String(), pngB64) {
			t.Fatalf("expected data_base64 stripped from stdout, got %s", stdout.String())
		}
		var parsed struct {
			Images []struct {
				MimeType  string `json:"mime_type"`
				SavedPath string `json:"saved_path"`
				Bytes     int    `json:"bytes"`
			} `json:"images"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
			t.Fatalf("unmarshal stdout: %v", err)
		}
		if len(parsed.Images) != 1 || parsed.Images[0].SavedPath != outFile || parsed.Images[0].Bytes != len(pngBytes) {
			t.Fatalf("unexpected images metadata: %+v", parsed.Images)
		}
		gotBytes, err := os.ReadFile(outFile)
		if err != nil || !bytes.Equal(gotBytes, pngBytes) {
			t.Fatalf("saved file mismatch: err=%v len=%d", err, len(gotBytes))
		}
	})

	t.Run("auto temp file", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), []string{"ext", "call", "desktop-control", "screenshot"}, strings.NewReader(""), &stdout, &stderr, env)
		if code != 0 || stderr.Len() != 0 {
			t.Fatalf("exit=%d stderr=%q", code, stderr.String())
		}
		var parsed struct {
			Images []struct {
				SavedPath string `json:"saved_path"`
				Bytes     int    `json:"bytes"`
			} `json:"images"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
			t.Fatalf("unmarshal stdout: %v", err)
		}
		if len(parsed.Images) != 1 || parsed.Images[0].SavedPath == "" {
			t.Fatalf("expected auto saved_path, got %+v", parsed.Images)
		}
		t.Cleanup(func() { _ = os.Remove(parsed.Images[0].SavedPath) })
		gotBytes, err := os.ReadFile(parsed.Images[0].SavedPath)
		if err != nil || !bytes.Equal(gotBytes, pngBytes) {
			t.Fatalf("auto saved file mismatch: err=%v", err)
		}
	})
}

func mapLookup(values map[string]string) EnvLookup {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}
