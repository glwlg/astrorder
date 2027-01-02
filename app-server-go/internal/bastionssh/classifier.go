package bastionssh

import (
	"path"
	"regexp"
	"strings"
)

var (
	dangerousPattern = regexp.MustCompile(`(?i)(^|[\s;|&])(?:/(?:usr/)?s?bin/)?(rm|rmdir|shred|dd|mkfs(\.[a-z0-9]+)?|fdisk|parted|wipefs|reboot|shutdown|poweroff|halt|init|telinit|kill|pkill|killall|chmod|chown|chgrp|iptables|ip6tables|nft|firewall-cmd|ufw|userdel|usermod|passwd|visudo|crontab|mount|umount)\b|:\(\)\s*\{|drop\s+(database|table|schema)|truncate\s+table`)
	dangerousSubcmd  = regexp.MustCompile(`(?i)\b(systemctl\s+(stop|restart|reload|disable|mask|kill)|service\s+\S+\s+(stop|restart)|kubectl\s+(delete|drain|cordon|uncordon|edit|patch|apply|replace|scale|rollout|taint)|docker\s+(rm|rmi|stop|kill|prune|restart|system\s+prune)|crictl\s+(rm|rmp|rmi|stop|stopp)|helm\s+(uninstall|delete|upgrade|rollback)|sed\s+(?:[^\n]*\s)?(-i\b|--in-place\b))\b|(?i)\b(curl|wget|fetch|base64|xxd|python[23]?|perl|ruby)\b[^\r\n]*\|\s*(sudo\s+)?(sh|bash|zsh|dash|ash|ksh|eval)\b`)
	shellMetaMutate  = regexp.MustCompile(`(>>?|<<|<\(|\$\(|` + "`" + `|&&|\|\||;|&)`)
	devRedirectRe    = regexp.MustCompile(`(?i)>>?\s*/dev/([^\s;&|'"` + "`" + `()]+)`)
	privEscRe        = regexp.MustCompile(`(?i)(^|[\r\n;|&(` + "`" + `]\s*)(sudo|su|eval)(\s|$)`)
	procEnvironRe    = regexp.MustCompile(`(?i)(^|/)proc/[^/\s]+/environ\b`)
	sedSafePrintRe   = regexp.MustCompile(`^[0-9$]+(,[0-9$]+)?(p|!d|q)$`)
	sedSafeRegexPrRe = regexp.MustCompile(`^/[^/\\;\r\n]+/(p|!d)$`)
	sedAddrExecRe    = regexp.MustCompile(`(^|[;{\n])\s*(?:[0-9$]+(?:\s*,\s*[0-9$]+)?|/[^/\n]*/(?:\s*,\s*(?:[0-9$]+|/[^/\n]*/))?)?\s*!?\s*([ewW])`)
	awkDangerWordRe  = regexp.MustCompile(`(?i)\b(system|getline|environ)\b`)
	yqDangerExprRe   = regexp.MustCompile(`(?i)\b(strenv|env|load|load_str|load_props|load_base64)\s*\(`)
	jqDangerEnvRe    = regexp.MustCompile(`(?i)(^|[^a-z0-9_])(\$env|env)([^a-z0-9_]|$)`)
)

// simpleReadOnlyCommands are strictly read-only inspection binaries safe for readonly_auto when
// invoked without redirection, command substitution, mutating flags, or sensitive secret paths.
// Interpreters and file-writing tools (awk, sed, sort, yq, find, env, printenv, jq) are handled
// separately with strict argument inspection or excluded from auto-readonly.
var simpleReadOnlyCommands = map[string]bool{
	"df": true, "du": true, "ls": true, "ll": true, "dir": true,
	"pwd": true, "whoami": true, "id": true, "uname": true, "hostname": true,
	"date": true, "uptime": true, "free": true, "vmstat": true, "iostat": true,
	"mpstat": true, "sar": true, "ps": true, "pgrep": true, "ss": true,
	"netstat": true, "lsof": true, "ifconfig": true, "route": true,
	"cat": true, "head": true, "tail": true, "wc": true, "grep": true,
	"egrep": true, "fgrep": true, "rg": true, "cut": true,
	"uniq": true, "tr": true, "stat": true, "file": true,
	"which": true, "whereis": true, "type": true,
	"dmesg": true, "last": true, "who": true, "w": true, "lsblk": true,
	"lscpu": true, "lsusb": true, "lspci": true, "blkid": true, "nproc": true,
	"cal": true, "echo": true, "printf": true,
	"column": true, "nl": true, "xargs": false,
}

// ClassifyCommand conservatively classifies a shell command into "readonly", "write", or "dangerous".
// Anything uncertain, secret-accessing, or multi-statement defaults to at least "write" so
// auto-readonly NEVER runs mutations, RCE bypasses, or credential exfiltration.
func ClassifyCommand(raw string) (risk string, reason string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return RiskWrite, "空命令"
	}

	if dangerousPattern.MatchString(trimmed) || dangerousSubcmd.MatchString(trimmed) || hasDangerousDevRedirect(trimmed) {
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
			return RiskWrite, "包含潜在写入、敏感凭证读取或未知命令，需人工确认"
		}
	}
	return RiskReadOnly, "纯只读诊断命令"
}

func isReadOnlySegment(seg string) bool {
	tokens, ok := splitShellTokens(seg)
	if !ok || len(tokens) == 0 {
		return false
	}

	cmdRaw := strings.ToLower(strings.TrimSpace(tokens[0]))
	if cmdRaw == "" || strings.Contains(cmdRaw, "/") || strings.Contains(cmdRaw, "=") {
		return false
	}
	switch cmdRaw {
	case "sudo", "su", "sh", "bash", "zsh", "dash", "ash", "ksh", "eval", "exec", "env", "printenv", "command", "builtin", "nohup", "timeout", "stdbuf", "nice", "ionice", "setsid", "xargs":
		return false
	}

	// Block any segment referencing sensitive credentials / private keys / secret files.
	if segmentAccessesSensitiveSecrets(cmdRaw, tokens) {
		return false
	}

	if simpleReadOnlyCommands[cmdRaw] {
		return true
	}

	sub := ""
	if len(tokens) > 1 {
		sub = strings.ToLower(tokens[1])
	}
	switch cmdRaw {
	case "ip":
		return sub == "a" || sub == "addr" || sub == "address" || sub == "r" || sub == "route" || sub == "link" || sub == "neigh" || sub == "-br"
	case "find":
		return isSafeReadOnlyFind(tokens[1:])
	case "sort":
		return isSafeReadOnlySort(tokens[1:])
	case "awk":
		return isSafeReadOnlyAwk(tokens[1:])
	case "sed":
		return isSafeReadOnlySed(tokens[1:])
	case "jq":
		return isSafeReadOnlyJQ(tokens[1:])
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
		if !(sub == "get" || sub == "describe" || sub == "logs" || sub == "top" || sub == "cluster-info" || sub == "version" || sub == "api-resources" || sub == "explain" || sub == "events") {
			return false
		}
		return !kubectlTargetsSecret(tokens[1:])
	case "docker":
		return sub == "ps" || sub == "images" || sub == "logs" || sub == "inspect" || sub == "stats" || sub == "info" || sub == "version" || sub == "top" || sub == "port"
	case "crictl":
		return sub == "ps" || sub == "pods" || sub == "images" || sub == "logs" || sub == "inspect" || sub == "inspectp" || sub == "stats" || sub == "info" || sub == "version"
	case "helm":
		return sub == "list" || sub == "ls" || sub == "status" || sub == "history" || sub == "version"
	case "nginx":
		return sub == "-t" || sub == "-v" || sub == "-V"
	}
	return false
}

func isSafeReadOnlyFind(args []string) bool {
	for _, tok := range args {
		low := strings.ToLower(strings.TrimSpace(tok))
		if low == "-delete" || low == "-fls" || low == "-fprint" || low == "-fprint0" || low == "-fprintf" ||
			low == "-exec" || low == "-execdir" || low == "-ok" || low == "-okdir" ||
			strings.HasPrefix(low, "-exec") || strings.HasPrefix(low, "-ok") ||
			strings.HasPrefix(low, "-fprint") || strings.HasPrefix(low, "-fls") {
			return false
		}
	}
	return true
}

func isSafeReadOnlySort(args []string) bool {
	for _, tok := range args {
		if tok == "--" {
			break
		}
		low := strings.ToLower(strings.TrimSpace(tok))
		if low == "-o" || strings.HasPrefix(low, "-o") ||
			low == "--output" || strings.HasPrefix(low, "--output=") ||
			low == "--compress-program" || strings.HasPrefix(low, "--compress-program=") ||
			low == "--files0-from" || strings.HasPrefix(low, "--files0-from=") {
			return false
		}
		if strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && len(tok) > 1 {
			flags := tok[1:]
			// Stop before flag argument in short options like -t: or -k2; check flag letters.
			for i := 0; i < len(flags); i++ {
				ch := flags[i]
				if ch == 'o' {
					return false
				}
				if ch == 't' || ch == 'k' || ch == 'T' || ch == 'S' {
					break
				}
			}
		}
	}
	return true
}

func isSafeReadOnlyAwk(args []string) bool {
	if len(args) == 0 {
		return false
	}
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			// Remaining tokens are script/files; check all for dangerous awk constructs.
			for _, rest := range args[i+1:] {
				if awkExprIsDangerous(rest) {
					return false
				}
			}
			break
		}
		low := strings.ToLower(tok)
		if tok == "-i" || strings.HasPrefix(tok, "-i") ||
			low == "--include" || strings.HasPrefix(low, "--include=") ||
			tok == "-l" || strings.HasPrefix(tok, "-l") ||
			low == "--load" || strings.HasPrefix(low, "--load=") ||
			tok == "-f" || strings.HasPrefix(tok, "-f") ||
			low == "--file" || strings.HasPrefix(low, "--file=") ||
			tok == "-e" || strings.HasPrefix(tok, "-e") ||
			tok == "-E" || strings.HasPrefix(tok, "-E") ||
			low == "--source" || strings.HasPrefix(low, "--source=") ||
			low == "--exec" || strings.HasPrefix(low, "--exec=") {
			return false
		}
		if strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && len(tok) > 1 {
			flags := tok[1:]
			for j := 0; j < len(flags); j++ {
				switch flags[j] {
				case 'i', 'l', 'f', 'E', 'e':
					return false
				case 'F', 'v':
					j = len(flags)
				}
			}
			continue
		}
		if awkExprIsDangerous(tok) {
			return false
		}
	}
	return true
}

func awkExprIsDangerous(expr string) bool {
	if awkDangerWordRe.MatchString(expr) {
		return true
	}
	low := strings.ToLower(expr)
	if strings.Contains(expr, "|") || strings.Contains(expr, ">") || strings.Contains(expr, "<") ||
		strings.Contains(low, "/inet/") || strings.Contains(low, "@load") || strings.Contains(low, "@include") {
		return true
	}
	return false
}

func isSafeReadOnlySed(args []string) bool {
	if len(args) == 0 {
		return false
	}
	var scripts []string
	expectScript := false
	endOfFlags := false
	for _, tok := range args {
		if expectScript {
			scripts = append(scripts, tok)
			expectScript = false
			continue
		}
		if !endOfFlags {
			if tok == "--" {
				endOfFlags = true
				continue
			}
			low := strings.ToLower(tok)
			if low == "-i" || strings.HasPrefix(low, "-i") ||
				low == "--in-place" || strings.HasPrefix(low, "--in-place=") ||
				low == "-f" || strings.HasPrefix(low, "-f") ||
				low == "--file" || strings.HasPrefix(low, "--file=") {
				return false
			}
			if low == "-e" || low == "--expression" {
				expectScript = true
				continue
			}
			if strings.HasPrefix(low, "--expression=") {
				scripts = append(scripts, tok[len("--expression="):])
				continue
			}
			if strings.HasPrefix(tok, "-e") && len(tok) > 2 {
				scripts = append(scripts, tok[2:])
				continue
			}
			if low == "-n" || low == "--quiet" || low == "--silent" || low == "-r" || low == "-E" || low == "--regexp-extended" {
				continue
			}
			if strings.HasPrefix(tok, "-") && len(tok) > 1 {
				// Combined short flags: allow only subsets of n/r/E.
				for j := 1; j < len(tok); j++ {
					switch tok[j] {
					case 'n', 'r', 'E':
						continue
					default:
						return false
					}
				}
				continue
			}
		}
		if len(scripts) == 0 {
			scripts = append(scripts, tok)
		}
	}
	if expectScript || len(scripts) == 0 {
		return false
	}
	for _, sc := range scripts {
		if !isSafeReadOnlySedScript(sc) {
			return false
		}
	}
	return true
}

func isSafeReadOnlySedScript(script string) bool {
	s := strings.TrimSpace(script)
	if s == "" || sedScriptHasExecOrWrite(s) {
		return false
	}
	return sedSafePrintRe.MatchString(s) || sedSafeRegexPrRe.MatchString(s)
}

func sedScriptHasExecOrWrite(script string) bool {
	if sedAddrExecRe.MatchString(script) {
		return true
	}
	// Inspect s<delim>pat<delim>repl<delim>flags statements for 'e' or 'w'/'W' flags.
	for _, stmt := range strings.FieldsFunc(script, func(r rune) bool { return r == ';' || r == '\n' }) {
		s := strings.TrimSpace(stmt)
		// Strip optional leading address (and optional negation '!') before 's' command.
		idx := 0
		for idx < len(s) && (s[idx] >= '0' && s[idx] <= '9' || s[idx] == ',' || s[idx] == '$' || s[idx] == ' ' || s[idx] == '\t' || s[idx] == '{' || s[idx] == '!') {
			idx++
		}
		s = s[idx:]
		if len(s) < 4 || (s[0] != 's' && s[0] != 'S') {
			continue
		}
		delim := s[1]
		if delim == ' ' || delim == '\t' || delim == '\\' {
			continue
		}
		// Count two more unescaped delimiters to reach the flags section.
		seps := 0
		escaped := false
		flagStart := -1
		for i := 2; i < len(s); i++ {
			if escaped {
				escaped = false
				continue
			}
			if s[i] == '\\' {
				escaped = true
				continue
			}
			if s[i] == delim {
				seps++
				if seps == 2 {
					flagStart = i + 1
					break
				}
			}
		}
		if flagStart < 0 {
			// Malformed/ambiguous s/// expression: fail closed.
			return true
		}
		flags := s[flagStart:]
		for i := 0; i < len(flags); i++ {
			switch flags[i] {
			case 'e', 'E', 'w', 'W':
				return true
			}
		}
	}
	return false
}

func isSafeReadOnlyJQ(args []string) bool {
	for _, tok := range args {
		low := strings.ToLower(tok)
		if low == "-f" || strings.HasPrefix(low, "-f") ||
			low == "--from-file" || strings.HasPrefix(low, "--from-file=") ||
			low == "--rawfile" || strings.HasPrefix(low, "--rawfile=") ||
			low == "--slurpfile" || strings.HasPrefix(low, "--slurpfile=") ||
			low == "--argfile" || strings.HasPrefix(low, "--argfile=") {
			return false
		}
		if jqDangerEnvRe.MatchString(tok) {
			return false
		}
	}
	return true
}

func kubectlTargetsSecret(args []string) bool {
	for _, tok := range args {
		low := strings.ToLower(strings.TrimSpace(tok))
		if low == "" || strings.HasPrefix(low, "-") {
			continue
		}
		for _, part := range strings.Split(low, ",") {
			res := strings.TrimSpace(part)
			if res == "secret" || res == "secrets" ||
				strings.HasPrefix(res, "secret/") || strings.HasPrefix(res, "secrets/") ||
				strings.HasPrefix(res, "secret.") || strings.HasPrefix(res, "secrets.") {
				return true
			}
		}
	}
	return false
}

func segmentAccessesSensitiveSecrets(cmd string, tokens []string) bool {
	if cmd == "env" || cmd == "printenv" {
		return true
	}
	if cmd == "kubectl" && kubectlTargetsSecret(tokens[1:]) {
		return true
	}
	for _, tok := range tokens[1:] {
		if tokenReferencesSensitivePath(tok) {
			return true
		}
	}
	return false
}

func tokenReferencesSensitivePath(raw string) bool {
	tok := strings.TrimSpace(raw)
	if tok == "" {
		return false
	}
	// If token is a flag=value assignment (e.g. --file=.env or -f/root/.ssh/id_rsa),
	// check both the value portion and full token.
	candidates := []string{tok}
	if eq := strings.IndexByte(tok, '='); eq > 0 && eq+1 < len(tok) {
		candidates = append(candidates, tok[eq+1:])
	}
	if strings.HasPrefix(tok, "-f") && len(tok) > 2 && !strings.HasPrefix(tok, "--") {
		candidates = append(candidates, tok[2:])
	}

	for _, cand := range candidates {
		if isSensitivePathCandidate(cand) {
			return true
		}
	}
	return false
}

func isSensitivePathCandidate(cand string) bool {
	norm := strings.TrimSpace(strings.ReplaceAll(cand, "\\", "/"))
	norm = strings.Trim(norm, `"'`)
	if norm == "" {
		return false
	}
	low := strings.ToLower(norm)

	// /proc/*/environ dumps full process environment secrets.
	if procEnvironRe.MatchString(low) {
		return true
	}
	// SSH directory & private keys.
	if low == ".ssh" || low == "~/.ssh" || strings.HasPrefix(low, ".ssh/") || strings.HasPrefix(low, "~/.ssh/") ||
		strings.Contains(low, "/.ssh/") || strings.HasSuffix(low, "/.ssh") {
		return true
	}
	// Sensitive system credential files.
	switch low {
	case "/etc/shadow", "/etc/gshadow", "/etc/master.passwd", "/etc/sudoers":
		return true
	}
	if strings.HasPrefix(low, "/etc/sudoers.d") ||
		strings.Contains(low, "/.aws/") || strings.HasPrefix(low, ".aws/") || strings.HasPrefix(low, "~/.aws/") ||
		strings.Contains(low, "/.gnupg/") || strings.HasPrefix(low, ".gnupg/") || strings.HasPrefix(low, "~/.gnupg/") ||
		strings.Contains(low, "/.kube/config") || strings.HasSuffix(low, "/.docker/config.json") ||
		strings.Contains(low, "/run/secrets") {
		return true
	}

	base := strings.ToLower(path.Base(strings.TrimRight(low, "/")))
	if base == "" || base == "." || base == "/" {
		return false
	}
	// Exact or prefixed .env files (.env, .env.local, .env.production, prod.env)
	if base == ".env" || strings.HasPrefix(base, ".env.") || strings.HasSuffix(base, ".env") {
		return true
	}
	// SSH private key filenames
	for _, keyName := range []string{"id_rsa", "id_ed25519", "id_ecdsa", "id_dsa", "authorized_keys"} {
		if base == keyName || strings.HasPrefix(base, keyName+".") {
			return true
		}
	}
	// Well-known dotfile credential stores
	switch base {
	case ".netrc", ".pgpass", ".my.cnf", ".npmrc", ".pypirc", ".git-credentials", ".dockercfg", "kubeconfig", "master.key":
		return true
	}
	// Private key / certificate / keystore extensions
	for _, ext := range []string{".pem", ".key", ".p12", ".pfx", ".jks", ".kdbx", ".ppk", ".ovpn"} {
		if strings.HasSuffix(base, ext) {
			return true
		}
	}
	// Secret / credential file names (avoid false positives on generic words without path/ext context unless exact)
	if strings.Contains(base, "credentials") || strings.Contains(base, "credential") ||
		strings.Contains(base, "secret") || strings.Contains(base, "privkey") || strings.Contains(base, "private_key") {
		// Require either a path separator, file extension, wildcard, or exact secret filename
		// so harmless echo prose like "no secret here" is not misclassified if tokenized cleanly,
		// while cat secret / cat secrets.yaml / cat /app/db_secret is blocked.
		if strings.Contains(low, "/") || strings.Contains(base, ".") || strings.ContainsAny(base, "*?") ||
			base == "secret" || base == "secrets" || base == "credentials" {
			return true
		}
	}
	return false
}

func splitShellTokens(s string) ([]string, bool) {
	var tokens []string
	var cur strings.Builder
	inToken := false
	inSingle := false
	inDouble := false
	escaped := false

	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			cur.WriteByte(ch)
			inToken = true
			escaped = false
			continue
		}
		if ch == '\\' && !inSingle {
			escaped = true
			inToken = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			inToken = true
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			inToken = true
			continue
		}
		if !inSingle && !inDouble && (ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n') {
			if inToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				inToken = false
			}
			continue
		}
		cur.WriteByte(ch)
		inToken = true
	}
	if inSingle || inDouble || escaped {
		return nil, false
	}
	if inToken {
		tokens = append(tokens, cur.String())
	}
	return tokens, true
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

// hasDangerousDevRedirect flags redirections to /dev/* devices (e.g. /dev/sda, /dev/tcp/...)
// while allowing harmless standard sinks (/dev/null, /dev/stdout, /dev/stderr, /dev/fd/1, /dev/fd/2).
func hasDangerousDevRedirect(raw string) bool {
	matches := devRedirectRe.FindAllStringSubmatch(raw, -1)
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		target := strings.ToLower(strings.TrimSpace(m[1]))
		switch target {
		case "null", "stdout", "stderr", "fd/1", "fd/2":
			continue
		default:
			return true
		}
	}
	return false
}

// isHardBlockedForDecisionReadOnly enforces deterministic guardrails that the Decision Model
// must never bypass (e.g. privilege escalation, double-quoted command substitution, unquoted
// file write redirection, GTFOBins exec/write flags, or sensitive credential reads).
func isHardBlockedForDecisionReadOnly(raw string) (risk string, reason string, blocked bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return RiskWrite, "空命令", true
	}
	if hasDoubleQuotedCommandSubst(trimmed) {
		return RiskWrite, "双引号内包含命令替换（$(...) 或反引号），需人工审批确认", true
	}
	if hasUnquotedProcessSubst(trimmed) {
		return RiskWrite, "包含进程替换（<(...) / >(...)），需人工审批确认", true
	}
	if hasUnquotedPrivilegeEscalation(trimmed) {
		return RiskWrite, "包含提权或动态求值命令（sudo/su/eval），需人工审批确认", true
	}
	if hasUnquotedFileWriteRedirect(trimmed) {
		return RiskWrite, "包含文件写入重定向（> / >>），需人工审批确认", true
	}
	if blockReason, hit := hasHardBlockedToolBypass(trimmed); hit {
		return RiskWrite, blockReason, true
	}
	return "", "", false
}

// hasDoubleQuotedCommandSubst detects unescaped $(...) or backtick command substitution
// inside double-quoted strings (where POSIX shells actively evaluate them).
func hasDoubleQuotedCommandSubst(s string) bool {
	inSingle := false
	inDouble := false
	escaped := false
	inComment := false
	atWordStart := true

	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inComment {
			if ch == '\n' {
				inComment = false
				atWordStart = true
			}
			continue
		}
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && !inSingle {
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			atWordStart = false
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			atWordStart = false
			continue
		}
		if inDouble {
			if ch == '`' {
				return true
			}
			if ch == '$' && i+1 < len(s) && s[i+1] == '(' {
				return true
			}
			continue
		}
		if inSingle {
			continue
		}
		if ch == '#' && atWordStart {
			inComment = true
			continue
		}
		atWordStart = ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == ';' || ch == '|' || ch == '&' || ch == '('
	}
	return false
}

// hasHardBlockedToolBypass splits a shell script into simple command segments (respecting quotes)
// and deterministically blocks mutating/RCE GTFOBins flags (sed e/w/-i, sort -o, yq -i,
// find -fls/-exec/-delete, awk system/getline/pipe/ENVIRON) and sensitive credential reads
// (env, printenv, ~/.ssh/id_rsa, .env, /etc/shadow, /proc/*/environ, kubectl get secret).
func hasHardBlockedToolBypass(raw string) (string, bool) {
	segments := splitShellCommandSegments(raw)
	for _, seg := range segments {
		tokens, ok := splitShellTokens(seg)
		if !ok || len(tokens) == 0 {
			continue
		}
		// Skip leading shell keywords (for, do, then, elif, else, while, if) and env assignments.
		idx := 0
		for idx < len(tokens) {
			low := strings.ToLower(tokens[idx])
			switch low {
			case "if", "then", "elif", "else", "do", "while", "until", "!", "{", "}":
				idx++
				continue
			}
			if strings.Contains(tokens[idx], "=") && !strings.HasPrefix(tokens[idx], "-") {
				idx++
				continue
			}
			break
		}
		if idx >= len(tokens) {
			continue
		}
		cmdTokens := tokens[idx:]
		cmd := strings.ToLower(path.Base(strings.ReplaceAll(cmdTokens[0], "\\", "/")))
		args := cmdTokens[1:]

		if segmentAccessesSensitiveSecrets(cmd, cmdTokens) {
			return "包含敏感凭证、私钥或环境变量读取（如 ~/.ssh/.env/env/printenv/secret），需人工审批确认", true
		}

		switch cmd {
		case "sed":
			if sedHasHardBlockedAction(args) {
				return "sed 包含命令执行（e）、写文件（w/-i）或外部脚本参数，需人工审批确认", true
			}
		case "sort":
			if !isSafeReadOnlySort(args) {
				return "sort 包含文件输出（-o/--output）或外部命令参数，需人工审批确认", true
			}
		case "yq":
			if yqHasHardBlockedAction(args) {
				return "yq 包含就地写入（-i/--inplace）、分文件输出或环境变量读取，需人工审批确认", true
			}
		case "find":
			if !isSafeReadOnlyFind(args) {
				return "find 包含执行或写文件动作（-exec/-ok/-delete/-fls/-fprint），需人工审批确认", true
			}
		case "awk", "gawk", "mawk", "nawk":
			if awkHasHardBlockedAction(args) {
				return "awk 包含命令执行（system/getline/管道）、环境变量读取或就地修改，需人工审批确认", true
			}
		case "jq":
			if !isSafeReadOnlyJQ(args) {
				return "jq 包含环境变量读取或外部文件加载参数，需人工审批确认", true
			}
		}
	}
	return "", false
}

func sedHasHardBlockedAction(args []string) bool {
	var scripts []string
	expectScript := false
	endOfFlags := false
	for _, tok := range args {
		if expectScript {
			scripts = append(scripts, tok)
			expectScript = false
			continue
		}
		if !endOfFlags {
			if tok == "--" {
				endOfFlags = true
				continue
			}
			low := strings.ToLower(tok)
			if low == "-i" || strings.HasPrefix(low, "-i") ||
				low == "--in-place" || strings.HasPrefix(low, "--in-place=") ||
				low == "-f" || strings.HasPrefix(low, "-f") ||
				low == "--file" || strings.HasPrefix(low, "--file=") {
				return true
			}
			if low == "-e" || low == "--expression" {
				expectScript = true
				continue
			}
			if strings.HasPrefix(low, "--expression=") {
				scripts = append(scripts, tok[len("--expression="):])
				continue
			}
			if strings.HasPrefix(tok, "-e") && len(tok) > 2 {
				scripts = append(scripts, tok[2:])
				continue
			}
			if strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && len(tok) > 1 {
				for j := 1; j < len(tok); j++ {
					if tok[j] == 'i' || tok[j] == 'f' {
						return true
					}
				}
				continue
			}
		}
		if len(scripts) == 0 {
			scripts = append(scripts, tok)
		}
	}
	for _, sc := range scripts {
		if sedScriptHasExecOrWrite(sc) {
			return true
		}
	}
	return false
}

func yqHasHardBlockedAction(args []string) bool {
	for _, tok := range args {
		if tok == "--" {
			break
		}
		low := strings.ToLower(tok)
		if low == "-i" || strings.HasPrefix(low, "-i") ||
			low == "--inplace" || strings.HasPrefix(low, "--inplace=") ||
			low == "--in-place" || strings.HasPrefix(low, "--in-place=") ||
			low == "-s" || strings.HasPrefix(low, "-s") ||
			low == "--split-exp" || strings.HasPrefix(low, "--split-exp=") ||
			low == "--split-exp-file" || strings.HasPrefix(low, "--split-exp-file=") {
			return true
		}
		if strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && len(tok) > 1 {
			for j := 1; j < len(tok); j++ {
				if tok[j] == 'i' || tok[j] == 's' {
					return true
				}
			}
		}
		if yqDangerExprRe.MatchString(tok) {
			return true
		}
	}
	return false
}

// awkHasHardBlockedAction deterministically blocks awk RCE, pipe/coprocess, env dump,
// and in-place writes while permitting pure read-only comparison filters like `$3 > 10 {print $1}`.
func awkHasHardBlockedAction(args []string) bool {
	for _, tok := range args {
		if tok == "--" {
			continue
		}
		low := strings.ToLower(tok)
		if tok == "-i" || strings.HasPrefix(tok, "-i") ||
			low == "--include" || strings.HasPrefix(low, "--include=") ||
			tok == "-l" || strings.HasPrefix(tok, "-l") ||
			low == "--load" || strings.HasPrefix(low, "--load=") ||
			tok == "-f" || strings.HasPrefix(tok, "-f") ||
			low == "--file" || strings.HasPrefix(low, "--file=") ||
			tok == "-E" || strings.HasPrefix(tok, "-E") ||
			low == "--exec" || strings.HasPrefix(low, "--exec=") {
			return true
		}
		if strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && len(tok) > 1 {
			for j := 1; j < len(tok); j++ {
				switch tok[j] {
				case 'i', 'l', 'f', 'E':
					return true
				case 'F', 'v':
					j = len(tok)
				}
			}
			continue
		}
		if awkDangerWordRe.MatchString(tok) || strings.Contains(tok, "|") ||
			strings.Contains(low, "/inet/") || strings.Contains(low, "@load") || strings.Contains(low, "@include") {
			return true
		}
	}
	return false
}

// splitShellCommandSegments splits a shell command/script on unquoted command separators
// (|, &&, ||, ;, &, newlines) while preserving quoted arguments intact.
func splitShellCommandSegments(s string) []string {
	var segs []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	escaped := false
	inComment := false
	atWordStart := true

	flush := func() {
		if trimmed := strings.TrimSpace(cur.String()); trimmed != "" {
			segs = append(segs, trimmed)
		}
		cur.Reset()
		atWordStart = true
	}

	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inComment {
			if ch == '\n' {
				inComment = false
				flush()
			}
			continue
		}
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
			atWordStart = false
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			cur.WriteByte(ch)
			atWordStart = false
			continue
		}
		if !inSingle && !inDouble {
			if ch == '#' && atWordStart {
				inComment = true
				continue
			}
			if ch == ';' || ch == '\n' || ch == '\r' || ch == '|' || ch == '`' || ch == ')' {
				flush()
				continue
			}
			if ch == '$' && i+1 < len(s) && s[i+1] == '(' {
				flush()
				i++
				continue
			}
			if ch == '(' {
				flush()
				continue
			}
			if ch == '&' {
				// Keep fd redirects like 2>&1 intact; split background / && operators.
				if i > 0 && s[i-1] == '>' {
					cur.WriteByte(ch)
					continue
				}
				flush()
				continue
			}
		}
		cur.WriteByte(ch)
		atWordStart = !inSingle && !inDouble && (ch == ' ' || ch == '\t' || ch == '(')
	}
	flush()
	return segs
}

func hasUnquotedProcessSubst(raw string) bool {
	unquoted := stripQuotedAndComments(raw)
	return strings.Contains(unquoted, "<(") || strings.Contains(unquoted, ">(")
}

func hasUnquotedPrivilegeEscalation(raw string) bool {
	unquoted := stripQuotedAndComments(raw)
	return privEscRe.MatchString(unquoted)
}

// stripQuotedAndComments replaces single/double-quoted string bodies and shell comments with spaces
// so static scanners do not misread string literals like `echo "$p -> "` or `echo "sudo ok"`.
func stripQuotedAndComments(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inSingle := false
	inDouble := false
	escaped := false
	inComment := false
	atWordStart := true

	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inComment {
			if ch == '\n' {
				inComment = false
				atWordStart = true
				b.WriteByte('\n')
			}
			continue
		}
		if escaped {
			escaped = false
			if !inSingle && !inDouble {
				b.WriteByte(' ')
			}
			continue
		}
		if ch == '\\' && !inSingle {
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			b.WriteByte(' ')
			atWordStart = false
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			b.WriteByte(' ')
			atWordStart = false
			continue
		}
		if inSingle || inDouble {
			if ch == '\n' {
				b.WriteByte(' ')
			}
			continue
		}
		if ch == '#' && atWordStart {
			inComment = true
			continue
		}
		b.WriteByte(ch)
		atWordStart = ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == ';' || ch == '|' || ch == '&' || ch == '(' || ch == '`'
	}
	return b.String()
}

// hasUnquotedFileWriteRedirect detects unquoted shell output redirections (`>`, `>>`, `<>`)
// targeting real files, while permitting standard fd merges (`2>&1`, `1>&2`, `>&2`) and
// `/dev/null` / `/dev/stdout` / `/dev/stderr`.
func hasUnquotedFileWriteRedirect(raw string) bool {
	s := stripQuotedAndComments(raw)
	for i := 0; i < len(s); i++ {
		if s[i] != '>' {
			continue
		}
		// Read-write redirection `<>` always writes.
		if i > 0 && s[i-1] == '<' {
			return true
		}
		j := i + 1
		if j < len(s) && s[j] == '>' {
			j++
		}
		if j < len(s) && s[j] == '|' {
			// Clobber operator `>|` always writes to a file.
			return true
		}
		for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
			j++
		}
		// Extract the redirection target token up to shell delimiter.
		start := j
		for j < len(s) {
			c := s[j]
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ';' || c == '|' || c == '&' && j > start || c == ')' {
				break
			}
			j++
		}
		target := strings.ToLower(strings.TrimSpace(s[start:j]))
		switch target {
		case "&1", "&2", "&-", "/dev/null", "/dev/stdout", "/dev/stderr", "/dev/fd/1", "/dev/fd/2":
			i = j - 1
			continue
		default:
			return true
		}
	}
	return false
}
