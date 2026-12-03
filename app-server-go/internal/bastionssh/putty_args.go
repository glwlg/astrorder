package bastionssh

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// PuttySavedSession holds fields resolved from a saved PuTTY session (Windows Registry).
type PuttySavedSession struct {
	HostName      string
	PortNumber    int
	UserName      string
	WinTitle      string
	PublicKeyFile string
	Protocol      string
}

// PuttySessionLoader resolves a PuTTY -load <name> session; nil defaults to loadPuttyRegistrySession.
type PuttySessionLoader func(name string) (*PuttySavedSession, error)

// ParsePuttyArgs parses command-line arguments passed by an enterprise bastion SSO launcher
// to putty.exe (excluding argv[0]). It supports standard PuTTY flags, ssh:// URIs, -pwfile,
// -i key paths, and -load saved sessions, while producing a redacted SanitizedArgs slice.
func ParsePuttyArgs(args []string, loadSession PuttySessionLoader) (DialConfig, error) {
	if loadSession == nil {
		loadSession = loadPuttyRegistrySession
	}

	cfg := DialConfig{
		Port:     22,
		Protocol: "ssh",
	}
	sanitized := make([]string, 0, len(args))

	var (
		pwFile       string
		keyFile      string
		loadName     string
		positional   []string
		explicitPort bool
	)

	// Flags that take a non-sensitive following argument and can be safely ignored.
	ignoreWithValue := map[string]bool{
		"-m": true, "-fn": true, "-fg": true, "-bg": true, "-geometry": true,
		"-sessionlog": true, "-sshlog": true, "-sshrawlog": true,
		"-sercfg": true, "-proxycmd": true, "-hostkey": true,
		"-nc": true, "-L": true, "-R": true, "-D": true,
		"-loghost": true,
	}
	// Standalone boolean flags accepted by PuTTY that require no value.
	ignoreNoValue := map[string]bool{
		"-ssh": true, "-2": true, "-1": true, "-4": true, "-6": true,
		"-v": true, "-C": true, "-X": true, "-x": true, "-A": true, "-a": true,
		"-t": true, "-T": true, "-N": true, "-batch": true, "-no-antispoof": true,
		"-logoverwrite": true, "-logappend": true, "-share": true, "-noshare": true,
		"-agent": true, "-noagent": true, "-s": true, "-pgpfp": true,
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		lower := strings.ToLower(arg)

		// Support -P=2222 or -l=user or -pw=secret forms too.
		if strings.HasPrefix(arg, "-") && strings.Contains(arg, "=") && !strings.HasPrefix(lower, "ssh://") {
			flagPart, valPart, _ := strings.Cut(arg, "=")
			fl := strings.ToLower(flagPart)
			switch fl {
			case "-pw":
				cfg.Password = valPart
				sanitized = append(sanitized, flagPart+"=***")
				continue
			case "-pwfile":
				pwFile = valPart
				sanitized = append(sanitized, flagPart+"=***")
				continue
			case "-l":
				cfg.Username = valPart
				sanitized = append(sanitized, flagPart+"="+valPart)
				continue
			case "-p":
				if p, err := strconv.Atoi(strings.TrimSpace(valPart)); err == nil && p > 0 && p <= 65535 {
					cfg.Port = p
					explicitPort = true
				}
				sanitized = append(sanitized, arg)
				continue
			case "-title":
				cfg.Title = strings.TrimSpace(valPart)
				sanitized = append(sanitized, arg)
				continue
			case "-i":
				keyFile = strings.TrimSpace(valPart)
				sanitized = append(sanitized, flagPart+"=<keyfile>")
				continue
			case "-load":
				loadName = strings.TrimSpace(valPart)
				sanitized = append(sanitized, arg)
				continue
			}
		}

		switch {
		case arg == "-P" || arg == "-p":
			sanitized = append(sanitized, arg)
			if i+1 < len(args) {
				i++
				sanitized = append(sanitized, args[i])
				p, err := strconv.Atoi(strings.TrimSpace(args[i]))
				if err != nil || p <= 0 || p > 65535 {
					return cfg, fmt.Errorf("无效端口号 %q", args[i])
				}
				cfg.Port = p
				explicitPort = true
			}
		case lower == "-l":
			sanitized = append(sanitized, arg)
			if i+1 < len(args) {
				i++
				cfg.Username = strings.TrimSpace(args[i])
				sanitized = append(sanitized, cfg.Username)
			}
		case lower == "-pw":
			sanitized = append(sanitized, arg, "***")
			if i+1 < len(args) {
				i++
				cfg.Password = args[i]
			}
		case lower == "-pwfile":
			sanitized = append(sanitized, arg, "***")
			if i+1 < len(args) {
				i++
				pwFile = strings.TrimSpace(args[i])
			}
		case lower == "-i":
			sanitized = append(sanitized, arg, "<keyfile>")
			if i+1 < len(args) {
				i++
				keyFile = strings.TrimSpace(args[i])
			}
		case lower == "-load":
			sanitized = append(sanitized, arg)
			if i+1 < len(args) {
				i++
				loadName = strings.TrimSpace(args[i])
				sanitized = append(sanitized, loadName)
			}
		case lower == "-title":
			sanitized = append(sanitized, arg)
			if i+1 < len(args) {
				i++
				cfg.Title = strings.TrimSpace(args[i])
				sanitized = append(sanitized, cfg.Title)
			}
		case lower == "-telnet" || lower == "-rlogin" || lower == "-raw" || lower == "-serial":
			cfg.Protocol = strings.TrimPrefix(lower, "-")
			sanitized = append(sanitized, arg)
		case ignoreNoValue[arg] || ignoreNoValue[lower]:
			sanitized = append(sanitized, arg)
		case ignoreWithValue[arg] || ignoreWithValue[lower]:
			sanitized = append(sanitized, arg)
			if i+1 < len(args) {
				i++
				if lower == "-loghost" && cfg.Title == "" {
					cfg.Title = strings.TrimSpace(args[i])
				}
				sanitized = append(sanitized, args[i])
			}
		case strings.HasPrefix(arg, "-"):
			// Unknown PuTTY flag: keep in sanitized diagnostics without failing.
			sanitized = append(sanitized, arg)
		default:
			positional = append(positional, arg)
			sanitized = append(sanitized, sanitizePositionalArg(arg))
		}
	}

	// Resolve -load <session> first so explicit CLI flags override saved session fields.
	if loadName != "" {
		saved, err := loadSession(loadName)
		if err == nil && saved != nil {
			if cfg.Host == "" && saved.HostName != "" {
				cfg.Host = saved.HostName
			}
			if !explicitPort && saved.PortNumber > 0 && saved.PortNumber <= 65535 {
				cfg.Port = saved.PortNumber
			}
			if cfg.Username == "" && saved.UserName != "" {
				cfg.Username = saved.UserName
			}
			if cfg.Title == "" && saved.WinTitle != "" {
				cfg.Title = saved.WinTitle
			}
			if keyFile == "" && saved.PublicKeyFile != "" {
				keyFile = saved.PublicKeyFile
			}
			if saved.Protocol != "" && cfg.Protocol == "ssh" {
				cfg.Protocol = strings.ToLower(saved.Protocol)
			}
		}
		if cfg.Title == "" {
			cfg.Title = loadName
		}
	}

	// Parse positional target: [ssh://][user[:pass]@]host[:port] [port]
	for _, pos := range positional {
		trimmed := strings.TrimSpace(pos)
		if trimmed == "" {
			continue
		}
		// Some bastion launchers pass `host port` as two positional args.
		if cfg.Host != "" && !explicitPort {
			if p, err := strconv.Atoi(trimmed); err == nil && p > 0 && p <= 65535 {
				cfg.Port = p
				explicitPort = true
				continue
			}
		}
		if strings.Contains(trimmed, "://") {
			u, err := url.Parse(trimmed)
			if err == nil && u.Hostname() != "" {
				if u.Scheme != "" {
					cfg.Protocol = strings.ToLower(u.Scheme)
				}
				cfg.Host = u.Hostname()
				if u.Port() != "" && !explicitPort {
					if p, err := strconv.Atoi(u.Port()); err == nil && p > 0 && p <= 65535 {
						cfg.Port = p
						explicitPort = true
					}
				}
				if u.User != nil {
					if cfg.Username == "" && u.User.Username() != "" {
						cfg.Username = u.User.Username()
					}
					if pw, hasPW := u.User.Password(); hasPW && cfg.Password == "" {
						cfg.Password = pw
					}
				}
				continue
			}
		}
		target := trimmed
		if at := strings.LastIndex(target, "@"); at > 0 {
			userPart := target[:at]
			target = target[at+1:]
			if colon := strings.Index(userPart, ":"); colon >= 0 {
				if cfg.Username == "" {
					cfg.Username = userPart[:colon]
				}
				if cfg.Password == "" {
					cfg.Password = userPart[colon+1:]
				}
			} else if cfg.Username == "" {
				cfg.Username = userPart
			}
		}
		// Handle host:port (excluding bare IPv6 without brackets).
		if strings.HasPrefix(target, "[") {
			if end := strings.Index(target, "]"); end > 1 {
				cfg.Host = target[1:end]
				rest := target[end+1:]
				if strings.HasPrefix(rest, ":") && !explicitPort {
					if p, err := strconv.Atoi(rest[1:]); err == nil && p > 0 && p <= 65535 {
						cfg.Port = p
						explicitPort = true
					}
				}
				continue
			}
		} else if strings.Count(target, ":") == 1 {
			h, pStr, _ := strings.Cut(target, ":")
			if p, err := strconv.Atoi(pStr); err == nil && p > 0 && p <= 65535 {
				cfg.Host = h
				if !explicitPort {
					cfg.Port = p
					explicitPort = true
				}
				continue
			}
		}
		if cfg.Host == "" {
			cfg.Host = target
		}
	}

	if pwFile != "" && cfg.Password == "" {
		raw, err := os.ReadFile(pwFile)
		if err != nil {
			return cfg, fmt.Errorf("读取 -pwfile 失败: %w", err)
		}
		cfg.Password = strings.TrimRight(string(raw), "\r\n")
	}

	if keyFile != "" {
		raw, err := os.ReadFile(keyFile)
		if err != nil {
			return cfg, fmt.Errorf("读取私钥文件失败: %w", err)
		}
		cfg.PrivateKeyPEM = string(raw)
	}

	cfg.SanitizedArgs = sanitized

	if cfg.Protocol != "" && cfg.Protocol != "ssh" {
		return cfg, fmt.Errorf("当前仅支持 SSH 协议（收到协议：%s）", cfg.Protocol)
	}
	if strings.TrimSpace(cfg.Host) == "" {
		return cfg, errors.New("未在启动参数中解析到堡垒机主机地址（host）")
	}
	if cfg.Title == "" {
		if cfg.Username != "" {
			cfg.Title = fmt.Sprintf("%s@%s", cfg.Username, cfg.Host)
		} else {
			cfg.Title = cfg.Host
		}
	}
	return cfg, nil
}

func sanitizePositionalArg(arg string) string {
	if strings.Contains(arg, "://") {
		if u, err := url.Parse(arg); err == nil && u.User != nil {
			if _, hasPW := u.User.Password(); hasPW {
				u.User = url.UserPassword(u.User.Username(), "***")
				return u.String()
			}
		}
	}
	if at := strings.LastIndex(arg, "@"); at > 0 {
		userPart := arg[:at]
		if colon := strings.Index(userPart, ":"); colon >= 0 {
			return userPart[:colon] + ":***@" + arg[at+1:]
		}
	}
	return arg
}
