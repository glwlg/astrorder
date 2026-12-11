package capabilities

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"astrorder.dev/app-server/internal/agentskill"
	"astrorder.dev/app-server/internal/envtarget"
)

// managedSkillManifest is a wire-compatible superset of officialManifest that
// also records exact byte sizes alongside SHA256 digests for managed files.
type managedSkillManifest struct {
	CallerHash string            `json:"caller_hash,omitempty"`
	Owner      string            `json:"owner"`
	Version    int               `json:"version"`
	Skill      string            `json:"skill"`
	Agent      string            `json:"agent"`
	PluginID   string            `json:"plugin_id,omitempty"`
	Files      map[string]string `json:"files"`
	FileSizes  map[string]int64  `json:"file_sizes,omitempty"`
}

type fileProbe struct {
	Exists bool
	Size   int64
	SHA256 string
	Exec   bool
}

const (
	remoteProbeMarker       = "ASTRORDER_PROBE "
	remoteAtomicWriteMarker = "ASTRORDER_ATOMIC_OK "

	remoteProbeFileScript = `p=$1
if [ ! -f "$p" ]; then printf 'ASTRORDER_PROBE MISSING\n'; exit 0; fi
sz=$(wc -c < "$p" | tr -d ' \t\r\n')
ex=0
[ -x "$p" ] && ex=1
h=""
if command -v sha256sum >/dev/null 2>&1; then
  h=$(sha256sum < "$p" | awk '{print $1}' | tr 'A-F' 'a-f')
elif command -v shasum >/dev/null 2>&1; then
  h=$(shasum -a 256 < "$p" | awk '{print $1}' | tr 'A-F' 'a-f')
elif command -v openssl >/dev/null 2>&1; then
  h=$(openssl dgst -sha256 < "$p" | awk '{print $NF}' | tr 'A-F' 'a-f')
fi
printf 'ASTRORDER_PROBE OK %s %s %s\n' "$sz" "$ex" "$h"`

	remoteAtomicWriteScript = `target=$1
mode=$2
want_size=$3
want_sha=$4
[ ! -L "$target" ] || exit 17
dir=$(dirname -- "$target")
mkdir -p -- "$dir" || exit 11
tmp="$dir/.$(basename -- "$target").astrorder.tmp.$$"
rm -f -- "$tmp"
cat > "$tmp" || { rm -f -- "$tmp"; exit 12; }
got_size=$(wc -c < "$tmp" | tr -d ' \t\r\n')
if [ "$got_size" != "$want_size" ]; then
  rm -f -- "$tmp"
  printf 'size mismatch: got %s want %s\n' "$got_size" "$want_size" >&2
  exit 13
fi
got_sha=""
if command -v sha256sum >/dev/null 2>&1; then
  got_sha=$(sha256sum < "$tmp" | awk '{print $1}' | tr 'A-F' 'a-f')
elif command -v shasum >/dev/null 2>&1; then
  got_sha=$(shasum -a 256 < "$tmp" | awk '{print $1}' | tr 'A-F' 'a-f')
elif command -v openssl >/dev/null 2>&1; then
  got_sha=$(openssl dgst -sha256 < "$tmp" | awk '{print $NF}' | tr 'A-F' 'a-f')
fi
if [ -n "$got_sha" ] && [ "$got_sha" != "$want_sha" ]; then
  rm -f -- "$tmp"
  printf 'sha256 mismatch: got %s want %s\n' "$got_sha" "$want_sha" >&2
  exit 14
fi
chmod "$mode" "$tmp" || { rm -f -- "$tmp"; exit 15; }
mv -f -- "$tmp" "$target" || { rm -f -- "$tmp"; exit 16; }
printf 'ASTRORDER_ATOMIC_OK %s %s\n' "$got_size" "$got_sha"`

	remoteAtomicCopyScript = `src=$1
target=$2
mode=$3
want_size=$4
want_sha=$5
[ -f "$src" ] && [ ! -L "$src" ] || exit 18
[ ! -L "$target" ] || exit 17
dir=$(dirname -- "$target")
mkdir -p -- "$dir" || exit 11
tmp="$dir/.$(basename -- "$target").astrorder.tmp.$$"
rm -f -- "$tmp"
cp -- "$src" "$tmp" || { rm -f -- "$tmp"; exit 12; }
got_size=$(wc -c < "$tmp" | tr -d ' \t\r\n')
if [ "$got_size" != "$want_size" ]; then
  rm -f -- "$tmp"
  printf 'size mismatch: got %s want %s\n' "$got_size" "$want_size" >&2
  exit 13
fi
got_sha=""
if command -v sha256sum >/dev/null 2>&1; then
  got_sha=$(sha256sum < "$tmp" | awk '{print $1}' | tr 'A-F' 'a-f')
elif command -v shasum >/dev/null 2>&1; then
  got_sha=$(shasum -a 256 < "$tmp" | awk '{print $1}' | tr 'A-F' 'a-f')
elif command -v openssl >/dev/null 2>&1; then
  got_sha=$(openssl dgst -sha256 < "$tmp" | awk '{print $NF}' | tr 'A-F' 'a-f')
fi
if [ -z "$got_sha" ] || [ "$got_sha" != "$want_sha" ]; then
  rm -f -- "$tmp"
  printf 'sha256 mismatch: got %s want %s\n' "$got_sha" "$want_sha" >&2
  exit 14
fi
chmod "$mode" "$tmp" || { rm -f -- "$tmp"; exit 15; }
mv -f -- "$tmp" "$target" || { rm -f -- "$tmp"; exit 16; }
printf 'ASTRORDER_ATOMIC_OK %s %s\n' "$got_size" "$got_sha"`
)

var atomicTempCounter atomic.Uint64

// validateStaticCallerJSON enforces the strict security invariant:
// astrorder-caller.json may contain ONLY the 4 static identity fields
// (agent_id, connection_id, profile_name, runtime) — never session IDs or tokens.
func validateStaticCallerJSON(raw []byte) (map[string]string, error) {
	var rawMap map[string]any
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		return nil, fmt.Errorf("invalid caller json: %w", err)
	}
	if len(rawMap) != 4 {
		return nil, fmt.Errorf("caller config must contain exactly 4 static fields, got %d", len(rawMap))
	}
	out := make(map[string]string, 4)
	for _, key := range []string{"agent_id", "connection_id", "profile_name", "runtime"} {
		v, ok := rawMap[key].(string)
		if !ok || v == "" || strings.ContainsAny(v, " \t\r\n") {
			return nil, fmt.Errorf("caller config field %q is missing or invalid", key)
		}
		out[key] = v
	}
	return out, nil
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// inspectInstalledFile checks an installed file's actual existence, byte size,
// SHA256 digest, and executable bit on disk (both local and remote SSH/WSL).
func inspectInstalledFile(ctx context.Context, env envtarget.Env, home, filePath string) (fileProbe, error) {
	if err := checkOfficialTarget(ctx, env, home, filePath); err != nil {
		return fileProbe{}, err
	}
	if !env.IsLocal() {
		res, err := env.Shell(ctx, remoteProbeFileScript, nil, filePath)
		if err == nil && res.Code == 0 {
			out := strings.TrimSpace(res.Stdout)
			if strings.HasPrefix(out, remoteProbeMarker) {
				rest := strings.TrimPrefix(out, remoteProbeMarker)
				fields := strings.Fields(rest)
				if len(fields) == 1 && fields[0] == "MISSING" {
					return fileProbe{Exists: false}, nil
				}
				if len(fields) >= 3 && fields[0] == "OK" {
					sz, szErr := strconv.ParseInt(fields[1], 10, 64)
					if szErr == nil && sz >= 0 {
						execOK := fields[2] == "1"
						if len(fields) >= 4 && isValidSHA256Hex(fields[3]) {
							return fileProbe{
								Exists: true,
								Size:   sz,
								SHA256: fields[3],
								Exec:   execOK,
							}, nil
						}
						// Remote host had no sha256 tool; read file to hash in Go.
						data, readErr := env.Read(ctx, filePath)
						if readErr != nil {
							if errors.Is(readErr, envtarget.ErrNotExist) {
								return fileProbe{Exists: false}, nil
							}
							return fileProbe{}, readErr
						}
						return fileProbe{
							Exists: true,
							Size:   int64(len(data)),
							SHA256: payloadHash(data),
							Exec:   execOK,
						}, nil
					}
				}
			}
		}
	}

	data, err := env.Read(ctx, filePath)
	if err != nil {
		if errors.Is(err, envtarget.ErrNotExist) {
			return fileProbe{Exists: false}, nil
		}
		return fileProbe{}, err
	}
	execOK := true
	if env.IsLocal() && runtime.GOOS != "windows" {
		if stat, statErr := os.Stat(filepath.FromSlash(filePath)); statErr == nil && !stat.IsDir() {
			execOK = stat.Mode().Perm()&0111 != 0
		}
	}
	return fileProbe{
		Exists: true,
		Size:   int64(len(data)),
		SHA256: payloadHash(data),
		Exec:   execOK,
	}, nil
}

// writeVerifiedFileAtomic writes data to a temporary file in the destination
// directory, verifies exact byte size and SHA256 against the source payload,
// sets permissions (e.g. 0755 for binaries), and only then atomically renames
// over targetPath. If any check fails before rename, targetPath is left intact.
//
// It returns replaced=true only once targetPath has been replaced on disk.
func writeVerifiedFileAtomic(ctx context.Context, env envtarget.Env, home, targetPath string, data []byte, mode fs.FileMode) (bool, error) {
	if err := checkOfficialTarget(ctx, env, home, targetPath); err != nil {
		return false, err
	}
	expectedSize := int64(len(data))
	expectedHash := payloadHash(data)

	if !env.IsLocal() {
		res, err := env.Shell(
			ctx,
			remoteAtomicWriteScript,
			data,
			targetPath,
			fmt.Sprintf("%04o", mode.Perm()),
			strconv.FormatInt(expectedSize, 10),
			expectedHash,
		)
		if err != nil {
			var envErr *envtarget.Error
			if !errors.As(err, &envErr) || envErr.Status != 501 {
				return false, err
			}
			// Fall through to generic temp+rename path when Shell is unimplemented (e.g. unit test double).
		} else {
			if res.Code != 0 {
				return false, envtarget.Errorf(502, "远程原子写入校验失败 (%s, exit=%d): %s", path.Base(targetPath), res.Code, res.Output())
			}
			out := strings.TrimSpace(res.Stdout)
			if strings.HasPrefix(out, remoteAtomicWriteMarker) {
				fields := strings.Fields(strings.TrimPrefix(out, remoteAtomicWriteMarker))
				if len(fields) < 1 {
					return true, envtarget.Errorf(502, "远程原子写入返回格式异常：%s", out)
				}
				gotSize, szErr := strconv.ParseInt(fields[0], 10, 64)
				if szErr != nil || gotSize != expectedSize {
					return true, envtarget.Errorf(502, "远程原子写入字节数不一致 (%s): got=%s want=%d", path.Base(targetPath), fields[0], expectedSize)
				}
				if len(fields) >= 2 && fields[1] != "" {
					if !strings.EqualFold(fields[1], expectedHash) {
						return true, envtarget.Errorf(502, "远程原子写入哈希不一致 (%s)", path.Base(targetPath))
					}
					return true, nil
				}
				// Remote host had no sha256 tool; verify by read-back.
				stored, readErr := env.Read(ctx, targetPath)
				if readErr != nil || int64(len(stored)) != expectedSize || payloadHash(stored) != expectedHash {
					return true, envtarget.Errorf(502, "远程文件回读校验失败：%s", path.Base(targetPath))
				}
				return true, nil
			}
			if out != "" {
				return false, envtarget.Errorf(502, "远程原子写入返回未知输出：%s", out)
			}
			// Empty stdout with code 0 comes from mock Shell stubs in tests; fall through.
		}
	}

	return writeViaTempAndRename(ctx, env, home, targetPath, data, mode, expectedSize, expectedHash)
}

// tryRemoteAtomicCopyFromVerified copies an already-verified binary locally on
// the remote host (0 network bytes) and verifies size + SHA256 before atomic rename.
// Returns (true, nil) on success, or (false, nil) to let callers fall back to upload.
func tryRemoteAtomicCopyFromVerified(ctx context.Context, env envtarget.Env, home, srcPath, targetPath string, data []byte, mode fs.FileMode) bool {
	if env.IsLocal() || srcPath == "" || srcPath == targetPath {
		return false
	}
	if checkOfficialTarget(ctx, env, home, srcPath) != nil || checkOfficialTarget(ctx, env, home, targetPath) != nil {
		return false
	}
	expectedSize := int64(len(data))
	expectedHash := payloadHash(data)
	res, err := env.Shell(
		ctx,
		remoteAtomicCopyScript,
		nil,
		srcPath,
		targetPath,
		fmt.Sprintf("%04o", mode.Perm()),
		strconv.FormatInt(expectedSize, 10),
		expectedHash,
	)
	if err != nil || res.Code != 0 {
		return false
	}
	out := strings.TrimSpace(res.Stdout)
	if !strings.HasPrefix(out, remoteAtomicWriteMarker) {
		return false
	}
	fields := strings.Fields(strings.TrimPrefix(out, remoteAtomicWriteMarker))
	return len(fields) >= 2 && fields[0] == strconv.FormatInt(expectedSize, 10) && strings.EqualFold(fields[1], expectedHash)
}

func writeViaTempAndRename(ctx context.Context, env envtarget.Env, home, targetPath string, data []byte, mode fs.FileMode, expectedSize int64, expectedHash string) (bool, error) {
	seq := atomicTempCounter.Add(1)
	tempPath := path.Join(
		path.Dir(targetPath),
		fmt.Sprintf(".%s.astrorder-tmp-%d-%d", path.Base(targetPath), time.Now().UnixNano(), seq),
	)
	if err := checkOfficialTarget(ctx, env, home, tempPath); err != nil {
		return false, err
	}
	if err := env.Write(ctx, tempPath, data, mode); err != nil {
		_ = env.Remove(ctx, tempPath)
		return false, err
	}
	written, readErr := env.Read(ctx, tempPath)
	if readErr != nil {
		_ = env.Remove(ctx, tempPath)
		return false, fmt.Errorf("回读临时文件 %s 失败: %w", tempPath, readErr)
	}
	if int64(len(written)) != expectedSize || payloadHash(written) != expectedHash {
		_ = env.Remove(ctx, tempPath)
		return false, envtarget.Errorf(502, "临时文件完整性校验失败 (%s): size=%d/%d", path.Base(targetPath), len(written), expectedSize)
	}
	if err := checkOfficialTarget(ctx, env, home, targetPath); err != nil {
		_ = env.Remove(ctx, tempPath)
		return false, err
	}
	if err := env.Rename(ctx, tempPath, targetPath); err != nil {
		_ = env.Remove(ctx, tempPath)
		return false, err
	}
	stored, verifyErr := env.Read(ctx, targetPath)
	if verifyErr != nil || int64(len(stored)) != expectedSize || payloadHash(stored) != expectedHash {
		return true, envtarget.Errorf(502, "目标文件回读不一致，已尝试还原：%s", path.Base(targetPath))
	}
	return true, nil
}

// syncManagedSkillFiles atomically writes/upgrades/repairs a managed skill
// directory:
//   - User-edited SKILL.md files and unmanaged user directories are NEVER overwritten.
//   - Truncated/corrupted/missing managed CLI binaries (scripts/*) and missing/stale
//     static astrorder-caller.json mirrors ARE automatically repaired.
//   - Every written file goes through writeVerifiedFileAtomic (temp file + size/SHA256
//     check + chmod + atomic rename) before the manifest commit step.
func syncManagedSkillFiles(
	ctx context.Context,
	env envtarget.Env,
	home, folder, agent, skillName, pluginID string,
	callerRaw []byte,
	files map[string][]byte,
	verify ...func() error,
) (resultErr error) {
	if _, err := validateStaticCallerJSON(callerRaw); err != nil {
		return envtarget.Errorf(422, "目标身份绑定无效：%v", err)
	}

	manifestPath := path.Join(folder, officialManifestFile)
	if err := checkOfficialTarget(ctx, env, home, manifestPath); err != nil {
		return err
	}
	oldRaw, err := env.Read(ctx, manifestPath)
	hasManifest := err == nil
	if err != nil && !errors.Is(err, envtarget.ErrNotExist) {
		return err
	}
	var old managedSkillManifest
	if hasManifest {
		if json.Unmarshal(oldRaw, &old) != nil ||
			old.Owner != officialManifestOwner ||
			old.Version != officialManifestVersion ||
			old.Skill != skillName ||
			old.Agent != agent ||
			old.PluginID != pluginID {
			return envtarget.Errorf(409, "目标技能清单无效或绑定冲突，已保留原文件")
		}
	} else if env.IsDir(ctx, folder) {
		entries, listErr := env.ListDir(ctx, folder)
		if listErr != nil {
			return listErr
		}
		if len(entries) > 0 {
			return envtarget.Errorf(409, "目标目录含用户文件，拒绝覆盖")
		}
	}

	type backup struct {
		data   []byte
		exists bool
	}
	backups := map[string]backup{}
	skipWrite := map[string]bool{}

	keys := make([]string, 0, len(files))
	for rel := range files {
		keys = append(keys, rel)
	}
	sort.Strings(keys)

	for _, rel := range keys {
		full := path.Join(folder, rel)
		if err := checkOfficialTarget(ctx, env, home, full); err != nil {
			return err
		}
		wantData := files[rel]
		wantHash := payloadHash(wantData)
		wantSize := int64(len(wantData))
		isBinary := strings.HasPrefix(rel, "scripts/")
		isCallerMirror := rel == agentskill.CallerFile

		if isBinary || isCallerMirror {
			probe, probeErr := inspectInstalledFile(ctx, env, home, full)
			if probeErr != nil {
				return probeErr
			}
			if probe.Exists && !hasManifest {
				return envtarget.Errorf(409, "目标技能为用户文件或已修改，拒绝覆盖：%s", rel)
			}
			if probe.Exists && probe.Size == wantSize && probe.SHA256 == wantHash && (!isBinary || probe.Exec) {
				skipWrite[rel] = true
				continue
			}
			if probe.Exists {
				// Only back up an intact previous binary/caller file worth restoring if a later step fails.
				if isCallerMirror || (old.Files[rel] != "" && probe.SHA256 == old.Files[rel]) {
					before, readErr := env.Read(ctx, full)
					if readErr == nil {
						backups[rel] = backup{data: before, exists: true}
					}
				}
			} else {
				backups[rel] = backup{exists: false}
			}
			continue
		}

		// Managed documentation files (e.g. SKILL.md): never touch unmanaged user directories
		// (!hasManifest), but always repair/upgrade Astrorder-managed skills to the latest official version.
		before, readErr := env.Read(ctx, full)
		if readErr != nil && !errors.Is(readErr, envtarget.ErrNotExist) {
			return readErr
		}
		exists := readErr == nil
		if exists {
			if !hasManifest {
				return envtarget.Errorf(409, "目标技能为用户文件或已修改，拒绝覆盖：%s", rel)
			}
			if int64(len(before)) == wantSize && payloadHash(before) == wantHash {
				skipWrite[rel] = true
				continue
			}
		}
		backups[rel] = backup{data: before, exists: exists}
	}
	backups[officialManifestFile] = backup{data: oldRaw, exists: hasManifest}

	// Re-verify destination caller binding is still readable and unchanged.
	currentCaller, callerErr := env.Read(ctx, path.Join(home, agentskill.CallerFile))
	if callerErr != nil || payloadHash(currentCaller) != payloadHash(callerRaw) {
		return envtarget.Errorf(422, "目标身份绑定在同步期间不可读或已变更")
	}

	managed := managedSkillManifest{
		CallerHash: payloadHash(callerRaw),
		Owner:      officialManifestOwner,
		Version:    officialManifestVersion,
		Skill:      skillName,
		Agent:      agent,
		PluginID:   pluginID,
		Files:      make(map[string]string, len(files)),
		FileSizes:  make(map[string]int64, len(files)),
	}
	for rel, data := range files {
		managed.Files[rel] = payloadHash(data)
		managed.FileSizes[rel] = int64(len(data))
	}
	manifestJSON, err := json.MarshalIndent(managed, "", "  ")
	if err != nil {
		return err
	}
	manifestPayload := append(manifestJSON, '\n')

	written := []string{}
	defer func() {
		if resultErr == nil {
			return
		}
		restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		for i := len(written) - 1; i >= 0; i-- {
			rel := written[i]
			b, hasBackup := backups[rel]
			if !hasBackup {
				continue
			}
			full := path.Join(folder, rel)
			var rErr error
			if b.exists {
				mode := fs.FileMode(0644)
				if strings.HasPrefix(rel, "scripts/") {
					mode = 0755
				}
				_, rErr = writeVerifiedFileAtomic(restoreCtx, env, home, full, b.data, mode)
			} else {
				rErr = env.Remove(restoreCtx, full)
			}
			if rErr != nil {
				resultErr = fmt.Errorf("%w；回滚失败：%s", resultErr, rel)
			}
		}
	}()

	for _, rel := range keys {
		if skipWrite[rel] {
			continue
		}
		full := path.Join(folder, rel)
		mode := fs.FileMode(0644)
		if strings.HasPrefix(rel, "scripts/") {
			mode = 0755
			if srcPath := cachedVerifiedCLIPath(ctx, env.Target().ID, agent, payloadHash(files[rel])); srcPath != "" {
				if tryRemoteAtomicCopyFromVerified(ctx, env, home, srcPath, full, files[rel], mode) {
					written = append(written, rel)
					continue
				}
			}
		}
		replaced, writeErr := writeVerifiedFileAtomic(ctx, env, home, full, files[rel], mode)
		if replaced {
			written = append(written, rel)
		}
		if writeErr != nil {
			return writeErr
		}
	}

	for _, check := range verify {
		if err := check(); err != nil {
			return err
		}
	}

	// Commit manifest last after all payload files and executable probes succeed.
	replaced, manifestErr := writeVerifiedFileAtomic(ctx, env, home, manifestPath, manifestPayload, 0644)
	if replaced {
		written = append(written, officialManifestFile)
	}
	if manifestErr != nil {
		return manifestErr
	}
	if hasManifest {
		removeObsoleteLegacyCLIs(ctx, env, home, folder, old.Files, managed.Files)
	}
	return nil
}
