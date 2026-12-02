package ssh

import (
	"errors"
	"path"
	"strings"
)

// CommandSpec defines a remote command to be executed over SSH.
type CommandSpec struct {
	// Environment is an allowlisted provider-only stdin bootstrap, never argv.
	Environment map[string]string
	// AugmentUserPath appends existing standard user-local bin directories
	// (such as $HOME/.local/bin and $HOME/.cargo/bin) to the remote PATH when
	// not already present, so non-interactive SSH shells (e.g. zsh without
	// ~/.zshenv PATH setup or bash skipping ~/.bashrc) can find user-installed
	// CLI tools such as rtk, uv, and rg.
	AugmentUserPath bool
	// Executable is the binary or script path to execute on the remote host.
	Executable string
	// Args are the positional arguments passed to the executable.
	Args []string
	// Dir is the optional remote directory to change to before execution.
	Dir string
}

const remoteUserPathBootstrap = `_astr_add_path() { [ -d "$1" ] || return 0; case ":${PATH:-}:" in *":$1:"*) ;; *) PATH="${PATH:+$PATH:}$1" ;; esac; }; ` +
	`for _astr_p in ` +
	`"$HOME/Library/Application Support/Astrorder/data/runtimes/npm-global/bin" ` +
	`"$HOME/Library/Application Support/Astrorder/data/runtimes/node/bin" ` +
	`"$HOME/Library/Application Support/Astrorder/data/runtimes/uv/bin" ` +
	`"$HOME/Library/Application Support/Astrorder/data/runtimes/bin" ` +
	`"$HOME/.astrorder/data/runtimes/npm-global/bin" ` +
	`"$HOME/.astrorder/data/runtimes/node/bin" ` +
	`"$HOME/.astrorder/data/runtimes/uv/bin" ` +
	`"$HOME/.astrorder/data/runtimes/bin" ` +
	`"$HOME/.local/bin" "$HOME/bin" "$HOME/.cargo/bin" "$HOME/.vite-plus/bin" ` +
	`"$HOME/.antigravity/bin" "$HOME/.hermes/hermes-agent/venv/bin" "$HOME/.grok/bin" "$HOME/go/bin" ` +
	`"$HOME/.volta/bin" "$HOME/.local/share/mise/shims" "$HOME/.mise/shims" ` +
	`"$HOME/.asdf/shims" "$HOME/.nodenv/shims" ` +
	`"$HOME/.npm-global/bin" "$HOME/.npm/bin" "$HOME/.bun/bin" ` +
	`"$HOME/Library/pnpm" "$HOME/.local/share/pnpm" "$HOME/.n/bin" ` +
	`"$HOME/.fnm/current/bin" "$HOME/Library/Application Support/fnm/aliases/default/bin" ` +
	`"$HOME/.local/share/fnm/aliases/default/bin" "$HOME/.nvm/current/bin"; do ` +
	`_astr_add_path "$_astr_p"; done; ` +
	`if [ -d "$HOME/.nvm/versions/node" ]; then ` +
	`if [ -r "$HOME/.nvm/alias/default" ]; then ` +
	`_astr_def=$(tr -d '\r\n' < "$HOME/.nvm/alias/default" 2>/dev/null || true); ` +
	`_astr_def="${_astr_def#v}"; ` +
	`if [ -n "$_astr_def" ]; then ` +
	`for _astr_v in $(command ls -1r "$HOME/.nvm/versions/node" 2>/dev/null); do ` +
	`case "${_astr_v#v}" in "$_astr_def"|${_astr_def}.*) _astr_add_path "$HOME/.nvm/versions/node/$_astr_v/bin"; break ;; esac; ` +
	`done; fi; fi; ` +
	`for _astr_v in $(command ls -1r "$HOME/.nvm/versions/node" 2>/dev/null); do _astr_add_path "$HOME/.nvm/versions/node/$_astr_v/bin"; done; ` +
	`fi; ` +
	`for _astr_fnm in "$HOME/Library/Application Support/fnm/node-versions" "$HOME/.local/share/fnm/node-versions"; do ` +
	`[ -d "$_astr_fnm" ] || continue; ` +
	`for _astr_v in $(command ls -1r "$_astr_fnm" 2>/dev/null); do _astr_add_path "$_astr_fnm/$_astr_v/installation/bin"; done; ` +
	`done; ` +
	`if [ -d "$HOME/.local/share/mise/installs/node" ]; then ` +
	`for _astr_v in $(command ls -1r "$HOME/.local/share/mise/installs/node" 2>/dev/null); do _astr_add_path "$HOME/.local/share/mise/installs/node/$_astr_v/bin"; done; ` +
	`fi; ` +
	`for _astr_p in ` +
	`"/opt/homebrew/bin" "/opt/homebrew/sbin" ` +
	`"/opt/homebrew/opt/node/bin" "/opt/homebrew/opt/node@24/bin" "/opt/homebrew/opt/node@22/bin" "/opt/homebrew/opt/node@20/bin" "/opt/homebrew/opt/node@18/bin" ` +
	`"/usr/local/bin" "/usr/local/sbin" ` +
	`"/usr/local/opt/node/bin" "/usr/local/opt/node@24/bin" "/usr/local/opt/node@22/bin" "/usr/local/opt/node@20/bin" "/usr/local/opt/node@18/bin" ` +
	`"/usr/local/go/bin" "/opt/local/bin" "$HOME/.nix-profile/bin" "/nix/var/nix/profiles/default/bin"; do ` +
	`_astr_add_path "$_astr_p"; done; ` +
	`unset _astr_p _astr_def _astr_v _astr_fnm; unset -f _astr_add_path 2>/dev/null || true; export PATH; `

// Validate checks the CommandSpec for safety and sanity, ensuring that
// no switch injection occurs and credentials are not passed in argv.
func (s CommandSpec) Validate() error {
	if strings.TrimSpace(s.Executable) == "" {
		return ErrEmptyExecutable
	}
	if strings.HasPrefix(s.Executable, "-") {
		return ErrInvalidExecutable
	}
	if strings.ContainsRune(s.Executable, 0) {
		return ErrInvalidExecutable
	}
	if strings.ContainsRune(s.Dir, 0) {
		return errors.New("ssh: working directory contains null byte")
	}

	// Enforce: DO NOT put env credentials in argv
	for _, arg := range s.Args {
		if strings.Contains(arg, "ASTRORDER_SESSION_DAEMON_SECRET") {
			return ErrCredentialInArgv
		}
		lower := strings.ToLower(arg)
		if strings.HasPrefix(lower, "--token=") ||
			strings.HasPrefix(lower, "--secret=") ||
			strings.HasPrefix(lower, "--password=") ||
			strings.HasPrefix(lower, "--api-key=") ||
			strings.HasPrefix(lower, "--api_key=") {
			return ErrCredentialInArgv
		}
		if strings.Contains(arg, "=") {
			key, _, _ := strings.Cut(arg, "=")
			upperKey := strings.ToUpper(key)
			if strings.Contains(upperKey, "SECRET") ||
				strings.Contains(upperKey, "TOKEN") ||
				strings.Contains(upperKey, "PASSWORD") ||
				strings.Contains(upperKey, "API_KEY") ||
				strings.Contains(upperKey, "AUTH") ||
				strings.Contains(upperKey, "PASSWD") {
				return ErrCredentialInArgv
			}
		}
	}
	return nil
}

// BuildRemoteCommand serializes the command specification into a POSIX-quoted
// shell command suitable for remote execution.
func BuildRemoteCommand(spec CommandSpec) (string, error) {
	if err := spec.Validate(); err != nil {
		return "", err
	}

	prefix, err := environmentCommand(spec.Environment)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(prefix)
	if spec.AugmentUserPath {
		if strings.HasPrefix(spec.Executable, "/") {
			if execDir := path.Dir(spec.Executable); execDir != "" && execDir != "." {
				b.WriteString("_astr_bd=")
				b.WriteString(Quote(execDir))
				b.WriteString(`; if [ -d "$_astr_bd" ]; then case ":${PATH:-}:" in *":$_astr_bd:"*) ;; *) PATH="$_astr_bd${PATH:+:$PATH}" ;; esac; fi; unset _astr_bd; `)
			}
		}
		b.WriteString(remoteUserPathBootstrap)
	}
	if spec.Dir != "" {
		b.WriteString("cd -- ")
		b.WriteString(Quote(spec.Dir))
		b.WriteString(" && ")
	}
	b.WriteString("exec ")
	b.WriteString(Quote(spec.Executable))
	for _, arg := range spec.Args {
		b.WriteString(" ")
		b.WriteString(Quote(arg))
	}
	return b.String(), nil
}
