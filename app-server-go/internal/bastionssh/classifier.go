package bastionssh

import (
	"regexp"
	"strings"
)

var (
	dangerousPattern = regexp.MustCompile(`(?i)(^|[\s;|&])(rm|rmdir|shred|dd|mkfs(\.[a-z0-9]+)?|fdisk|parted|wipefs|reboot|shutdown|poweroff|halt|init|telinit|kill|pkill|killall|chmod|chown|chgrp|iptables|ip6tables|nft|firewall-cmd|ufw|userdel|usermod|passwd|visudo|crontab|mount|umount)\b|>\s*/dev/|:\(\)\s*\{|drop\s+(database|table|schema)|truncate\s+table`)
	dangerousSubcmd  = regexp.MustCompile(`(?i)\b(systemctl\s+(stop|restart|reload|disable|mask|kill)|service\s+\S+\s+(stop|restart)|kubectl\s+(delete|drain|cordon|uncordon|edit|patch|apply|replace|scale|rollout|taint)|docker\s+(rm|rmi|stop|kill|prune|restart|system\s+prune)|crictl\s+(rm|rmp|rmi|stop|stopp)|helm\s+(uninstall|delete|upgrade|rollback)|sed\s+[^\n]*-i)\b`)
	shellMetaMutate  = regexp.MustCompile(`(>>?|<<|\$\(|` + "`" + `|&&|\|\||;|&\s*$)`)
)

// simpleReadOnlyCommands are strictly read-only inspection binaries safe for readonly_auto when
// invoked without redirection, command substitution, or mutating flags.
var simpleReadOnlyCommands = map[string]bool{
	"df": true, "du": true, "ls": true, "ll": true, "dir": true,
	"pwd": true, "whoami": true, "id": true, "uname": true, "hostname": true,
	"date": true, "uptime": true, "free": true, "vmstat": true, "iostat": true,
	"mpstat": true, "sar": true, "ps": true, "pgrep": true, "ss": true,
	"netstat": true, "lsof": true, "ifconfig": true, "route": true,
	"cat": true, "head": true, "tail": true, "wc": true, "grep": true,
	"egrep": true, "fgrep": true, "rg": true, "awk": true, "cut": true,
	"sort": true, "uniq": true, "tr": true, "stat": true, "file": true,
	"which": true, "whereis": true, "type": true, "env": true, "printenv": true,
	"dmesg": true, "last": true, "who": true, "w": true, "lsblk": true,
	"lscpu": true, "lsusb": true, "lspci": true, "blkid": true, "nproc": true,
	"cal": true, "echo": true, "printf": true, "jq": true, "yq": true,
	"column": true, "nl": true, "xargs": false,
}

// ClassifyCommand conservatively classifies a shell command into "readonly", "write", or "dangerous".
// Anything uncertain or multi-statement defaults to at least "write" so auto-readonly NEVER runs mutations.
func ClassifyCommand(raw string) (risk string, reason string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return RiskWrite, "空命令"
	}

	if dangerousPattern.MatchString(trimmed) || dangerousSubcmd.MatchString(trimmed) {
		return RiskDangerous, "包含高危/破坏性或服务变更指令，需人工二次确认"
	}

	// Multi-line scripts or redirection / command substitution / chaining are never auto-readonly.
	if strings.ContainsAny(trimmed, "\r\n") || shellMetaMutate.MatchString(trimmed) {
		return RiskWrite, "包含多行脚本、重定向或命令链，需人工确认"
	}

	// Split pipeline segments (respecting single/double quotes).
	segments, ok := splitSafePipeline(trimmed)
	if !ok || len(segments) == 0 {
		return RiskWrite, "无法静态验证为纯只读命令，需人工确认"
	}

	for _, seg := range segments {
		if !isReadOnlySegment(seg) {
			return RiskWrite, "包含潜在写入或未知命令，需人工确认"
		}
	}
	return RiskReadOnly, "纯只读诊断命令"
}

func isReadOnlySegment(seg string) bool {
	tokens := strings.Fields(strings.TrimSpace(seg))
	if len(tokens) == 0 {
		return false
	}
	// Strip leading sudo? NEVER auto-readonly with sudo!
	cmd := strings.ToLower(tokens[0])
	if cmd == "sudo" || cmd == "su" || cmd == "sh" || cmd == "bash" || cmd == "zsh" || cmd == "eval" || cmd == "exec" {
		return false
	}
	if simpleReadOnlyCommands[cmd] {
		// awk with system() or file redirection inside script -> reject.
		if cmd == "awk" && (strings.Contains(seg, "system(") || strings.Contains(seg, ">")) {
			return false
		}
		return true
	}

	sub := ""
	if len(tokens) > 1 {
		sub = strings.ToLower(tokens[1])
	}
	switch cmd {
	case "ip":
		return sub == "a" || sub == "addr" || sub == "address" || sub == "r" || sub == "route" || sub == "link" || sub == "neigh" || sub == "-br"
	case "find":
		lower := strings.ToLower(seg)
		if strings.Contains(lower, "-exec") || strings.Contains(lower, "-delete") || strings.Contains(lower, "-ok") || strings.Contains(lower, "-fprint") {
			return false
		}
		return true
	case "top":
		return strings.Contains(seg, "-b") && strings.Contains(seg, "-n")
	case "systemctl":
		return sub == "status" || sub == "is-active" || sub == "is-enabled" || sub == "is-failed" || sub == "list-units" || sub == "list-unit-files" || sub == "show" || sub == "cat"
	case "journalctl":
		lower := strings.ToLower(seg)
		if strings.Contains(lower, "--vacuum") || strings.Contains(lower, "--rotate") || strings.Contains(lower, "--flush") || strings.Contains(lower, "--relinquish") {
			return false
		}
		return true
	case "kubectl":
		return sub == "get" || sub == "describe" || sub == "logs" || sub == "top" || sub == "cluster-info" || sub == "version" || sub == "api-resources" || sub == "explain" || sub == "events"
	case "docker":
		return sub == "ps" || sub == "images" || sub == "logs" || sub == "inspect" || sub == "stats" || sub == "info" || sub == "version" || sub == "top" || sub == "port"
	case "crictl":
		return sub == "ps" || sub == "pods" || sub == "images" || sub == "logs" || sub == "inspect" || sub == "inspectp" || sub == "stats" || sub == "info" || sub == "version"
	case "helm":
		return sub == "list" || sub == "ls" || sub == "status" || sub == "history" || sub == "get" || sub == "version"
	case "nginx":
		return sub == "-t" || sub == "-v" || sub == "-V"
	case "sed":
		if strings.Contains(seg, "-i") {
			return false
		}
		return true
	}
	return false
}

func splitSafePipeline(s string) ([]string, bool) {
	var parts []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	escaped := false

	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' && !inSingle {
			cur.WriteByte(ch)
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			cur.WriteByte(ch)
			continue
		}
		if ch == '|' && !inSingle && !inDouble {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if inSingle || inDouble {
		return nil, false
	}
	parts = append(parts, cur.String())
	return parts, true
}
