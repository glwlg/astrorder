#!/usr/bin/env bash
set -euo pipefail

readonly expected_buf_version="1.66.1"
readonly expected_go_version="go1.27.3"
readonly expected_protoc_gen_go_version="v1.36.12"
readonly expected_protoc_gen_go_grpc_version="1.6.2"

build_only=0
bundle_extra_helpers="${ASTRORDER_BUNDLE_EXTRA_HELPERS:-0}"
bundle_linux_helpers="${ASTRORDER_BUNDLE_LINUX_HELPERS:-0}"
target="windows-amd64"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --build-only)
      build_only=1
      shift
      ;;
    --include-extra-helpers)
      bundle_extra_helpers=1
      shift
      ;;
    --include-linux-helpers)
      bundle_linux_helpers=1
      shift
      ;;
    --target)
      if [[ $# -lt 2 ]]; then
        printf 'Usage: %s [--build-only] [--include-extra-helpers] [--include-linux-helpers] [--target windows-amd64|darwin-arm64|darwin-amd64]\n' "$0" >&2
        exit 2
      fi
      target="$2"
      shift 2
      ;;
    *)
      printf 'Usage: %s [--build-only] [--include-extra-helpers] [--include-linux-helpers] [--target windows-amd64|darwin-arm64|darwin-amd64]\n' "$0" >&2
      exit 2
      ;;
  esac
done

case "$target" in
  windows-amd64)
    target_goos="windows"
    target_goarch="amd64"
    exe_ext=".exe"
    ;;
  darwin-arm64)
    target_goos="darwin"
    target_goarch="arm64"
    exe_ext=""
    ;;
  darwin-amd64)
    target_goos="darwin"
    target_goarch="amd64"
    exe_ext=""
    ;;
  *)
    printf 'ERROR: unsupported --target %s (expected windows-amd64, darwin-arm64, or darwin-amd64)\n' "$target" >&2
    exit 2
    ;;
esac

script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
repo_root="$(cd -- "$script_dir/.." && pwd)"
contracts_dir="$repo_root/contracts"
daemon_dir="$repo_root/session-daemon-go"
app_dir="$repo_root/app-server-go"

app_version="${ASTRORDER_VERSION:-}"
if [[ -z "$app_version" && -f "$repo_root/VERSION" ]]; then
  app_version="$(tr -d ' \t\r\n' < "$repo_root/VERSION")"
fi
if [[ -z "$app_version" ]]; then
  app_version="0.1.0-dev"
fi
app_commit="${ASTRORDER_COMMIT:-$(git -C "$repo_root" rev-parse --short HEAD 2>/dev/null || echo unknown)}"
app_build_date="${ASTRORDER_BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
app_update_repo="${ASTRORDER_UPDATE_REPO:-glwlg/astrorder}"

app_ldflags="-s -w -X astrorder.dev/app-server/internal/buildinfo.Version=${app_version} -X astrorder.dev/app-server/internal/buildinfo.Commit=${app_commit} -X astrorder.dev/app-server/internal/buildinfo.BuildDate=${app_build_date} -X astrorder.dev/app-server/internal/buildinfo.UpdateRepo=${app_update_repo}"
daemon_ldflags="-s -w -X astrorder.dev/session-daemon/internal/buildinfo.Version=${app_version} -X astrorder.dev/session-daemon/internal/buildinfo.Commit=${app_commit} -X astrorder.dev/session-daemon/internal/buildinfo.BuildDate=${app_build_date} -X astrorder.dev/session-daemon/internal/buildinfo.UpdateRepo=${app_update_repo}"
helper_ldflags="-s -w"

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$@"
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$@"
  else
    printf 'ERROR: neither sha256sum nor shasum is installed\n' >&2
    exit 1
  fi
}

native_path() {
  if command -v cygpath >/dev/null 2>&1; then
    cygpath -m "$1"
  else
    realpath "$1"
  fi
}

resolve_tool() {
  local requested="$1"
  local resolved
  if [[ "$requested" == */* || "$requested" == *\\* ]]; then
    if [[ ! -f "$requested" ]]; then
      printf 'ERROR: required tool does not exist: %s\n' "$requested" >&2
      return 1
    fi
    resolved="$requested"
  else
    resolved="$(command -v "$requested" 2>/dev/null || true)"
    if [[ -z "$resolved" ]]; then
      printf 'ERROR: required tool is not on PATH: %s\n' "$requested" >&2
      return 1
    fi
  fi
  native_path "$resolved"
}

buf_bin="$(resolve_tool "${ASTRORDER_BUF:-buf}")"
go_bin="$(resolve_tool "${ASTRORDER_GO:-go}")"
protoc_gen_go_bin="$(resolve_tool "${ASTRORDER_PROTOC_GEN_GO:-protoc-gen-go}")"
protoc_gen_go_grpc_bin="$(resolve_tool "${ASTRORDER_PROTOC_GEN_GO_GRPC:-protoc-gen-go-grpc}")"

output_root="${ASTRORDER_GO_OUTPUT_DIR:-$repo_root/.runtime/go-build}"
mkdir -p -- "$output_root"
output_root="$(cd -- "$output_root" && pwd)"
partial_dir="$(mktemp -d "$output_root/.astrorder-go-build.partial.XXXXXX")"
published_dir=""
cleanup() {
  if [[ -n "$partial_dir" && -d "$partial_dir" ]]; then
    rm -rf -- "$partial_dir"
  fi
}
trap cleanup EXIT

clean_env=(env -i "PATH=${PATH:-}" "GOENV=off" "GOTOOLCHAIN=local")
for name in PATHEXT SYSTEMROOT WINDIR TEMP TMP TMPDIR HOME USERPROFILE LOCALAPPDATA GOCACHE GOMODCACHE GOPATH; do
  if [[ -n "${!name:-}" ]]; then
    clean_env+=("$name=${!name}")
  fi
done

run_clean() {
  local step="$1"
  local directory="$2"
  shift 2
  printf '==> %s\n' "$step"
  set +e
  (cd -- "$directory" && "${clean_env[@]}" "$@")
  local status=$?
  set -e
  if [[ $status -ne 0 ]]; then
    printf 'ERROR: %s failed with exit code %d.\n' "$step" "$status" >&2
    exit "$status"
  fi
}

capture_version() {
  local step="$1"
  shift
  local output
  set +e
  output="$("${clean_env[@]}" "$@" 2>&1)"
  local status=$?
  set -e
  if [[ $status -ne 0 ]]; then
    printf 'ERROR: %s failed with exit code %d.\n%s\n' "$step" "$status" "$output" >&2
    exit "$status"
  fi
  printf '%s' "$output"
}

buf_version="$(capture_version 'Buf version check' "$buf_bin" --version)"
[[ "$buf_version" == "$expected_buf_version" ]] || { printf 'ERROR: Buf %s is required; got %s.\n' "$expected_buf_version" "$buf_version" >&2; exit 1; }
go_version="$(capture_version 'Go version check' "$go_bin" version)"
[[ "$go_version" == *" $expected_go_version "* ]] || { printf 'ERROR: Go %s is required; got %s.\n' "$expected_go_version" "$go_version" >&2; exit 1; }
go_plugin_version="$(capture_version 'protoc-gen-go version check' "$protoc_gen_go_bin" --version)"
[[ "$go_plugin_version" =~ ^protoc-gen-go(\.exe)?[[:space:]]+$expected_protoc_gen_go_version$ ]] || { printf 'ERROR: protoc-gen-go %s is required; got %s.\n' "$expected_protoc_gen_go_version" "$go_plugin_version" >&2; exit 1; }
grpc_plugin_version="$(capture_version 'protoc-gen-go-grpc version check' "$protoc_gen_go_grpc_bin" --version)"
[[ "$grpc_plugin_version" =~ ^protoc-gen-go-grpc[[:space:]]+$expected_protoc_gen_go_grpc_version$ ]] || { printf 'ERROR: protoc-gen-go-grpc %s is required; got %s.\n' "$expected_protoc_gen_go_grpc_version" "$grpc_plugin_version" >&2; exit 1; }

contract_env=(
  "ASTRORDER_VERIFY_GENERATION=1"
  "ASTRORDER_BUF=$buf_bin"
  "ASTRORDER_PROTOC_GEN_GO=$protoc_gen_go_bin"
  "ASTRORDER_PROTOC_GEN_GO_GRPC=$protoc_gen_go_grpc_bin"
)
run_clean "Buf lint" "$contracts_dir" "$buf_bin" lint
run_clean "Buf descriptor build" "$contracts_dir" "$buf_bin" build
if [[ "$build_only" == "1" ]]; then
  printf 'NOTE: --build-only skips Go tests and vet; run the full build separately for validation.\n'
else
  run_clean "Contract tests and deterministic generation" "$contracts_dir" "${contract_env[@]}" "$go_bin" test ./... -count=1
  run_clean "Contract vet" "$contracts_dir" "$go_bin" vet ./...
  run_clean "Session Daemon tests" "$daemon_dir" "$go_bin" test ./... -count=1
  run_clean "Session Daemon vet" "$daemon_dir" "$go_bin" vet ./...
  run_clean "App Server tests" "$app_dir" "$go_bin" test ./... -count=1
  run_clean "App Server vet" "$app_dir" "$go_bin" vet ./...
fi

partial_native="$(native_path "$partial_dir")"
run_clean "Build astrorder-sessiond${exe_ext} (${target})" "$daemon_dir" "GOOS=${target_goos}" "GOARCH=${target_goarch}" "CGO_ENABLED=0" "$go_bin" build -trimpath -ldflags "$daemon_ldflags" -o "$partial_native/astrorder-sessiond${exe_ext}" ./cmd/astrorder-sessiond
run_clean "Build astrorder-app${exe_ext} (${target})" "$app_dir" "GOOS=${target_goos}" "GOARCH=${target_goarch}" "CGO_ENABLED=0" "$go_bin" build -trimpath -ldflags "$app_ldflags" -o "$partial_native/astrorder-app${exe_ext}" ./cmd/astrorder-app
run_clean "Build astrorderctl${exe_ext} (${target}, slimctl)" "$app_dir" "GOOS=${target_goos}" "GOARCH=${target_goarch}" "CGO_ENABLED=0" "$go_bin" build -trimpath -tags slimctl -ldflags "$app_ldflags" -o "$partial_native/astrorderctl${exe_ext}" ./cmd/astrorderctl
run_clean "Build astrorder-agent${exe_ext} (${target})" "$app_dir" "GOOS=${target_goos}" "GOARCH=${target_goarch}" "CGO_ENABLED=0" "$go_bin" build -trimpath -ldflags "$app_ldflags" -o "$partial_native/astrorder-agent${exe_ext}" ./cmd/astrorder-agent

artifact_list=(
  "astrorder-sessiond${exe_ext}"
  "astrorder-app${exe_ext}"
  "astrorderctl${exe_ext}"
  "astrorder-agent${exe_ext}"
)

if [[ "$bundle_extra_helpers" == "1" ]]; then
  run_clean "Build astrorder-helper${exe_ext} (${target})" "$app_dir" "GOOS=${target_goos}" "GOARCH=${target_goarch}" "CGO_ENABLED=0" "$go_bin" build -trimpath -ldflags "$helper_ldflags" -o "$partial_native/astrorder-helper${exe_ext}" ./cmd/astrorder-helper
  run_clean "Build astrorder-model-helper${exe_ext} (${target})" "$daemon_dir" "GOOS=${target_goos}" "GOARCH=${target_goarch}" "CGO_ENABLED=0" "$go_bin" build -trimpath -ldflags "$helper_ldflags" -o "$partial_native/astrorder-model-helper${exe_ext}" ./cmd/astrorder-model-helper
  run_clean "Build astrorder-memory-helper${exe_ext} (${target})" "$app_dir" "GOOS=${target_goos}" "GOARCH=${target_goarch}" "CGO_ENABLED=0" "$go_bin" build -trimpath -ldflags "$helper_ldflags" -o "$partial_native/astrorder-memory-helper${exe_ext}" ./cmd/astrorder-memory-helper
  artifact_list+=(
    "astrorder-helper${exe_ext}"
    "astrorder-model-helper${exe_ext}"
    "astrorder-memory-helper${exe_ext}"
  )
fi

if [[ "$bundle_linux_helpers" == "1" ]]; then
  for helper_arch in amd64 arm64; do
    helper_platform="linux-$helper_arch"
    mkdir -p -- "$partial_dir/helpers/$helper_platform"
    run_clean "Build model helper for $helper_platform" "$daemon_dir" \
      "GOOS=linux" "GOARCH=$helper_arch" "CGO_ENABLED=0" "$go_bin" build -trimpath -ldflags "$helper_ldflags" \
      -o "$partial_native/helpers/$helper_platform/astrorder-model-helper" ./cmd/astrorder-model-helper
    (cd -- "$partial_dir/helpers/$helper_platform" && sha256_file astrorder-model-helper > SHA256SUMS)
    run_clean "Build target helper for $helper_platform" "$app_dir" \
      "GOOS=linux" "GOARCH=$helper_arch" "CGO_ENABLED=0" "$go_bin" build -trimpath -ldflags "$helper_ldflags" \
      -o "$partial_native/helpers/$helper_platform/astrorder-helper" ./cmd/astrorder-helper
    run_clean "Build session CLI for $helper_platform" "$app_dir" \
      "GOOS=linux" "GOARCH=$helper_arch" "CGO_ENABLED=0" "$go_bin" build -trimpath -ldflags "$app_ldflags" \
      -o "$partial_native/helpers/$helper_platform/astrorder-agent" ./cmd/astrorder-agent
  done
  artifact_list+=(
    helpers/linux-amd64/astrorder-model-helper
    helpers/linux-arm64/astrorder-model-helper
    helpers/linux-amd64/astrorder-helper
    helpers/linux-arm64/astrorder-helper
    helpers/linux-amd64/astrorder-agent
    helpers/linux-arm64/astrorder-agent
  )
fi

(
  cd -- "$partial_dir"
  sha256_file "${artifact_list[@]}" > SHA256SUMS
)

candidate_name="candidate-$(date -u +%Y%m%dT%H%M%SZ)-${partial_dir##*.}"
published_dir="$output_root/$candidate_name"
if [[ -e "$published_dir" ]]; then
  printf 'ERROR: refusing to replace existing output: %s\n' "$published_dir" >&2
  exit 1
fi
mv -- "$partial_dir" "$published_dir"
partial_dir=""
printf 'Candidate artifacts retained at %s\n' "$(native_path "$published_dir")"
printf 'SHA-256 manifest: %s\n' "$(native_path "$published_dir/SHA256SUMS")"
