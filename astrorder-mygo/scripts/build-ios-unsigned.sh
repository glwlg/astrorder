#!/usr/bin/env bash
# Builds a genuine unsigned arm64 iOS .ipa of astrorder-mygo using MyGo's
# official Swift iOS host (internal/mobile/ios/Sources/MyGoHost) and Go
# c-archive compilation, bypassing `mygo build -platform ios`'s paid
# provisioning profile requirement so the output can be sideloaded with
# Sideloadly / AltStore / Feather.
set -euo pipefail

if [[ "$(uname -s)" != "Darwin" ]]; then
  echo "ERROR: build-ios-unsigned.sh must run on macOS with Xcode installed." >&2
  exit 1
fi

for cmd in go xcrun plutil zip shasum file; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "ERROR: required tool '$cmd' not found in PATH." >&2
    exit 1
  fi
done

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
REPO_ROOT="$(cd "${PROJECT_DIR}/.." && pwd)"

APP_NAME="${APP_NAME:-Astrorder}"
IPA_PREFIX="${IPA_PREFIX:-Astrorder-MyGo}"
DISPLAY_NAME="${DISPLAY_NAME:-星序}"
BUNDLE_ID="${BUNDLE_ID:-dev.astrorder.mobile}"
MIN_IOS_VERSION="${MIN_IOS_VERSION:-17.0}"
URL_SCHEME="${URL_SCHEME:-astrorder}"

if [[ -n "${VERSION:-}" ]]; then
  APP_VERSION="${VERSION#v}"
elif [[ -f "${REPO_ROOT}/VERSION" ]]; then
  APP_VERSION="$(tr -d ' \t\r\n' < "${REPO_ROOT}/VERSION")"
  APP_VERSION="${APP_VERSION#v}"
else
  APP_VERSION="0.1.0"
fi
BUILD_NUMBER="${BUILD_NUMBER:-${GITHUB_RUN_NUMBER:-1}}"
OUT_DIR="${OUT_DIR:-${PROJECT_DIR}/dist/ios}"
mkdir -p "${OUT_DIR}"
OUT_DIR="$(cd "${OUT_DIR}" && pwd)"

TMP_BASE="${TMPDIR:-/tmp}"
TMP_BASE="${TMP_BASE%/}"
WORK="$(mktemp -d "${TMP_BASE}/astrorder-mygo-ios.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT

cd "$PROJECT_DIR"

echo "==> Resolving MyGo module & Xcode iphoneos SDK"
MYGO_DIR="$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)"
if [[ -z "$MYGO_DIR" || ! -d "$MYGO_DIR/internal/mobile/ios" ]]; then
  go mod download github.com/egoist/mygo
  MYGO_DIR="$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)"
fi
if [[ ! -f "$MYGO_DIR/internal/mobile/ios/MyGo.h" ]]; then
  echo "ERROR: MyGo iOS host header not found under $MYGO_DIR/internal/mobile/ios" >&2
  exit 1
fi

IPHONEOS_SDK="$(xcrun --sdk iphoneos --show-sdk-path)"
SDK_VERSION="$(xcrun --sdk iphoneos --show-sdk-version)"
SDK_BUILD="$(xcrun --sdk iphoneos --show-sdk-build-version 2>/dev/null || true)"
CLANG="$(xcrun --sdk iphoneos --find clang)"
TARGET="arm64-apple-ios${MIN_IOS_VERSION}"

DT_XCODE=""
DT_XCODE_BUILD=""
if command -v xcodebuild >/dev/null 2>&1; then
  XCODE_RAW="$(xcodebuild -version 2>/dev/null || true)"
  XCODE_VER="$(printf '%s\n' "$XCODE_RAW" | awk '/^Xcode /{print $2; exit}')"
  DT_XCODE_BUILD="$(printf '%s\n' "$XCODE_RAW" | awk '/^Build version /{print $3; exit}')"
  if [[ -n "$XCODE_VER" ]]; then
    IFS='.' read -r xm_maj xm_min xm_pat <<< "$XCODE_VER"
    xm_maj="${xm_maj:-0}"
    xm_min="${xm_min:-0}"
    xm_pat="${xm_pat:-0}"
    DT_XCODE="$(printf '%02d%s%s' "$((10#$xm_maj))" "${xm_min:0:1}" "${xm_pat:0:1}")"
  fi
fi

echo "    App:        ${DISPLAY_NAME} (${APP_NAME}, ${BUNDLE_ID})"
echo "    Version:    ${APP_VERSION} (build ${BUILD_NUMBER})"
echo "    Target:     ${TARGET}"
echo "    SDK:        ${IPHONEOS_SDK} (${SDK_VERSION} ${SDK_BUILD})"
echo "    MyGo dir:   ${MYGO_DIR}"

echo "==> [1/6] Compiling Go c-archive (GOOS=ios GOARCH=arm64)"
GO_LDFLAGS="-s -w"
GO_LDFLAGS="${GO_LDFLAGS} -X github.com/egoist/mygo.production=1"
GO_LDFLAGS="${GO_LDFLAGS} -X 'github.com/egoist/mygo.packageName=${DISPLAY_NAME}'"
GO_LDFLAGS="${GO_LDFLAGS} -X 'github.com/egoist/mygo.packageVersion=${APP_VERSION}'"
GO_LDFLAGS="${GO_LDFLAGS} -X 'github.com/egoist/mygo.packageIdentifier=${BUNDLE_ID}'"
GO_LDFLAGS="${GO_LDFLAGS} -X 'github.com/egoist/mygo.packageURLSchemes=${URL_SCHEME}'"

GOOS=ios \
GOARCH=arm64 \
CGO_ENABLED=1 \
CC="${CLANG} -target ${TARGET} -isysroot ${IPHONEOS_SDK}" \
go build \
  -trimpath \
  -tags="mygo_noinspector,mygo_nodownload" \
  -buildmode=c-archive \
  -ldflags="${GO_LDFLAGS}" \
  -o "${WORK}/libapp.a" \
  .

if [[ ! -s "${WORK}/libapp.a" ]]; then
  echo "ERROR: libapp.a was not produced" >&2
  exit 1
fi

echo "==> [2/6] Compiling MyGo official iOS Swift host (MyGoHost + official plugins + Astrorder patches)"
HOST_DIR="${WORK}/host"
mkdir -p "${HOST_DIR}/Sources/MyGoHost"
cp "${MYGO_DIR}/internal/mobile/ios/MyGo.h" "${HOST_DIR}/MyGo.h"
cp "${MYGO_DIR}/internal/mobile/ios/Sources/MyGoHost/"*.swift "${HOST_DIR}/Sources/MyGoHost/"
chmod u+w "${HOST_DIR}/Sources/MyGoHost/"*.swift
cp "${SCRIPT_DIR}/ios-host-patches/AstrorderMediaPicker.swift" "${HOST_DIR}/Sources/MyGoHost/"
cp "${SCRIPT_DIR}/ios-host-patches/AstrorderVoiceCapture.swift" "${HOST_DIR}/Sources/MyGoHost/"
python3 "${SCRIPT_DIR}/ios-host-patches/patch-mygo-host.py" "${HOST_DIR}/Sources/MyGoHost"

# Discover all imported MyGo official/third-party mobile plugins (mygo-plugin.json),
# copy their iOS Swift sources into MyGoHost, generate PluginRegistry.swift, and
# collect their required Apple frameworks (e.g. LocalAuthentication, Vision, AVFoundation).
PLUGIN_DEPS_FILE="${WORK}/ios-pkg-dirs.txt"
PLUGIN_FRAMEWORKS_FILE="${WORK}/ios-plugin-frameworks.txt"
GOOS=ios GOARCH=arm64 CGO_ENABLED=1 \
  CC="${CLANG} -target ${TARGET} -isysroot ${IPHONEOS_SDK}" \
  go list -e -deps -f '{{.Dir}}' . > "${PLUGIN_DEPS_FILE}"

python3 - "${PLUGIN_DEPS_FILE}" "${HOST_DIR}/Sources/MyGoHost" "${PLUGIN_FRAMEWORKS_FILE}" <<'PYEOF'
import glob
import json
import os
import re
import shutil
import sys
from pathlib import Path

deps_file, host_src_dir, fw_file = Path(sys.argv[1]), Path(sys.argv[2]), Path(sys.argv[3])
name_re = re.compile(r"^[A-Za-z][A-Za-z0-9_]*$")
plugins = {}

for raw_line in deps_file.read_text(encoding="utf-8").splitlines():
    pkg_dir = raw_line.strip()
    if not pkg_dir:
        continue
    manifest = Path(pkg_dir) / "mygo-plugin.json"
    if not manifest.is_file():
        continue
    data = json.loads(manifest.read_text(encoding="utf-8"))
    mob = data.get("mobile")
    if not isinstance(mob, dict):
        continue
    pid = str(mob.get("id") or "").strip()
    ios_cfg = mob.get("ios")
    if not pid or not isinstance(ios_cfg, dict) or pid in plugins:
        continue
    cls = str(ios_cfg.get("class") or "").strip()
    if not name_re.match(pid) or not name_re.match(cls):
        raise SystemExit(f"invalid mygo-plugin.json mobile plugin metadata in {manifest}")
    plugins[pid] = (Path(pkg_dir), ios_cfg)

reg_lines = [
    "// Generated by scripts/build-ios-unsigned.sh from imported mygo-plugin.json manifests.",
    "func registerPlugins() {",
]
frameworks = []
seen_fw = set()

for pid in sorted(plugins):
    pkg_dir, ios_cfg = plugins[pid]
    for pat in ios_cfg.get("sources") or []:
        if ".." in pat or os.path.isabs(pat):
            raise SystemExit(f"plugin {pid}: unsafe source pattern {pat!r}")
        for match in sorted(glob.glob(str(pkg_dir / pat))):
            src_path = Path(match)
            if src_path.is_file():
                dst_name = f"Plugin_{pid}_{src_path.name}"
                dst_path = host_src_dir / dst_name
                shutil.copy2(src_path, dst_path)
                os.chmod(dst_path, 0o644)
    reg_lines.append(f'    PluginHost.register("{pid}", {ios_cfg["class"]}())')
    for fw in ios_cfg.get("frameworks") or []:
        fw_name = str(fw).strip()
        if fw_name and fw_name not in seen_fw:
            seen_fw.add(fw_name)
            frameworks.append(fw_name)

reg_lines.append("}")
reg_path = host_src_dir / "PluginRegistry.swift"
if reg_path.exists():
    os.chmod(reg_path, 0o644)
reg_path.write_text("\n".join(reg_lines) + "\n", encoding="utf-8")
fw_file.write_text("\n".join(frameworks) + ("\n" if frameworks else ""), encoding="utf-8")
print(f"    Wove {len(plugins)} MyGo iOS plugins: {', '.join(sorted(plugins)) or '(none)'}")
PYEOF

PLUGIN_FW_ARGS=()
if [[ -s "${PLUGIN_FRAMEWORKS_FILE}" ]]; then
  while IFS= read -r fw; do
    if [[ -n "$fw" ]]; then
      PLUGIN_FW_ARGS+=(-framework "$fw")
    fi
  done < "${PLUGIN_FRAMEWORKS_FILE}"
fi

SWIFT_FILES=("${HOST_DIR}/Sources/MyGoHost/"*.swift)
xcrun --sdk iphoneos swiftc \
  -parse-as-library \
  -module-name MyGoHost \
  -target "${TARGET}" \
  -sdk "${IPHONEOS_SDK}" \
  -import-objc-header "${HOST_DIR}/MyGo.h" \
  -wmo -O -c \
  -o "${WORK}/host.o" \
  "${SWIFT_FILES[@]}"

echo "==> [3/6] Linking ${APP_NAME}.app/${APP_NAME}"
APP_DIR="${WORK}/${APP_NAME}.app"
mkdir -p "${APP_DIR}"

xcrun --sdk iphoneos swiftc \
  -target "${TARGET}" \
  -sdk "${IPHONEOS_SDK}" \
  "${WORK}/host.o" \
  "${WORK}/libapp.a" \
  -o "${APP_DIR}/${APP_NAME}" \
  -Xlinker -rpath -Xlinker @executable_path/Frameworks \
  -Xlinker -dead_strip \
  -lresolv \
  -framework UIKit \
  -framework WebKit \
  -framework Metal \
  -framework QuartzCore \
  -framework CoreText \
  -framework CoreGraphics \
  -framework Security \
  -framework CoreFoundation \
  -framework UserNotifications \
  -framework UniformTypeIdentifiers \
  -framework PhotosUI \
  -framework Network \
  -framework AVFoundation \
  -framework AVKit \
  -framework Vision \
  -framework LocalAuthentication \
  ${PLUGIN_FW_ARGS[@]+"${PLUGIN_FW_ARGS[@]}"}

BIN_INFO="$(file "${APP_DIR}/${APP_NAME}")"
echo "    Binary: ${BIN_INFO}"
if [[ "${BIN_INFO}" != *"arm64"* ]]; then
  echo "ERROR: expected arm64 executable, got: ${BIN_INFO}" >&2
  exit 1
fi

echo "==> [4/6] Preparing AppIcon & Launch Screen assets"
ICON_SRC="${PROJECT_DIR}/resources/icon.png"
LAUNCH_SRC="${PROJECT_DIR}/resources/icons/raster/brand-logo.png"
if [[ ! -f "$ICON_SRC" ]]; then
  ICON_SRC="$LAUNCH_SRC"
fi
if [[ ! -f "$LAUNCH_SRC" ]]; then
  LAUNCH_SRC="$ICON_SRC"
fi

ICON_1024="${WORK}/icon-1024.png"
if [[ -f "$ICON_SRC" ]]; then
  if command -v sips >/dev/null 2>&1; then
    sips -z 1024 1024 -s format png "$ICON_SRC" --out "$ICON_1024" >/dev/null
  else
    cp "$ICON_SRC" "$ICON_1024"
  fi
fi

ACTOOL_OK=0
PARTIAL_PLIST="${WORK}/assets-info.plist"
if [[ -f "$ICON_1024" ]]; then
  CATALOG_DIR="${WORK}/Assets.xcassets"
  mkdir -p \
    "${CATALOG_DIR}/AppIcon.appiconset" \
    "${CATALOG_DIR}/LaunchBackground.colorset" \
    "${CATALOG_DIR}/LaunchImage.imageset"

  printf '%s\n' '{"info":{"author":"mygo","version":1}}' > "${CATALOG_DIR}/Contents.json"

  cp "$ICON_1024" "${CATALOG_DIR}/AppIcon.appiconset/icon.png"
  printf '%s\n' '{"images":[{"filename":"icon.png","idiom":"universal","platform":"ios","size":"1024x1024"}],"info":{"author":"mygo","version":1}}' \
    > "${CATALOG_DIR}/AppIcon.appiconset/Contents.json"

  # LaunchBackground = #F5F4F0 (Braun paper surface)
  cat > "${CATALOG_DIR}/LaunchBackground.colorset/Contents.json" <<'EOF'
{
  "colors": [
    {
      "idiom": "universal",
      "color": {
        "color-space": "srgb",
        "components": {
          "red": "0.961",
          "green": "0.957",
          "blue": "0.941",
          "alpha": "1.000"
        }
      }
    }
  ],
  "info": {
    "author": "mygo",
    "version": 1
  }
}
EOF

  cp "$LAUNCH_SRC" "${CATALOG_DIR}/LaunchImage.imageset/launch.png"
  printf '%s\n' '{"images":[{"filename":"launch.png","idiom":"universal","scale":"3x"}],"info":{"author":"mygo","version":1}}' \
    > "${CATALOG_DIR}/LaunchImage.imageset/Contents.json"

  if xcrun --find actool >/dev/null 2>&1; then
    if xcrun actool \
      --compile "${APP_DIR}" \
      --platform iphoneos \
      --minimum-deployment-target "${MIN_IOS_VERSION}" \
      --target-device iphone \
      --target-device ipad \
      --app-icon AppIcon \
      --output-partial-info-plist "${PARTIAL_PLIST}" \
      --output-format human-readable-text \
      "${CATALOG_DIR}"; then
      ACTOOL_OK=1
    else
      echo "WARN: actool compilation failed; falling back to bundled PNG icons" >&2
    fi
  fi

  if [[ "$ACTOOL_OK" -eq 0 ]]; then
    if command -v sips >/dev/null 2>&1; then
      sips -z 120 120 -s format png "$ICON_1024" --out "${APP_DIR}/AppIcon60x60@2x.png" >/dev/null
      sips -z 180 180 -s format png "$ICON_1024" --out "${APP_DIR}/AppIcon60x60@3x.png" >/dev/null
      sips -z 152 152 -s format png "$ICON_1024" --out "${APP_DIR}/AppIcon76x76@2x~ipad.png" >/dev/null
    else
      cp "$ICON_1024" "${APP_DIR}/AppIcon60x60@2x.png"
      cp "$ICON_1024" "${APP_DIR}/AppIcon60x60@3x.png"
    fi
  fi
fi

echo "==> [5/6] Writing PrivacyInfo.xcprivacy & Info.plist"
cat > "${APP_DIR}/PrivacyInfo.xcprivacy" <<'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>NSPrivacyTracking</key>
	<false/>
	<key>NSPrivacyTrackingDomains</key>
	<array/>
	<key>NSPrivacyCollectedDataTypes</key>
	<array/>
	<key>NSPrivacyAccessedAPITypes</key>
	<array>
		<dict>
			<key>NSPrivacyAccessedAPIType</key>
			<string>NSPrivacyAccessedAPICategoryFileTimestamp</string>
			<key>NSPrivacyAccessedAPITypeReasons</key>
			<array>
				<string>C617.1</string>
			</array>
		</dict>
		<dict>
			<key>NSPrivacyAccessedAPIType</key>
			<string>NSPrivacyAccessedAPICategorySystemBootTime</string>
			<key>NSPrivacyAccessedAPITypeReasons</key>
			<array>
				<string>35F9.1</string>
			</array>
		</dict>
		<dict>
			<key>NSPrivacyAccessedAPIType</key>
			<string>NSPrivacyAccessedAPICategoryDiskSpace</string>
			<key>NSPrivacyAccessedAPITypeReasons</key>
			<array>
				<string>E174.1</string>
			</array>
		</dict>
		<dict>
			<key>NSPrivacyAccessedAPIType</key>
			<string>NSPrivacyAccessedAPICategoryUserDefaults</string>
			<key>NSPrivacyAccessedAPITypeReasons</key>
			<array>
				<string>CA92.1</string>
			</array>
		</dict>
	</array>
</dict>
</plist>
EOF
plutil -lint "${APP_DIR}/PrivacyInfo.xcprivacy" >/dev/null

if [[ "$ACTOOL_OK" -eq 1 ]]; then
  LAUNCH_SCREEN_XML=$'\t\t<key>UIColorName</key>\n\t\t<string>LaunchBackground</string>\n\t\t<key>UIImageName</key>\n\t\t<string>LaunchImage</string>'
else
  LAUNCH_SCREEN_XML=""
fi

cat > "${APP_DIR}/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDevelopmentRegion</key>
	<string>zh_CN</string>
	<key>CFBundleDisplayName</key>
	<string>${DISPLAY_NAME}</string>
	<key>CFBundleExecutable</key>
	<string>${APP_NAME}</string>
	<key>CFBundleIdentifier</key>
	<string>${BUNDLE_ID}</string>
	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
	<key>CFBundleName</key>
	<string>${APP_NAME}</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>${APP_VERSION}</string>
	<key>CFBundleSupportedPlatforms</key>
	<array>
		<string>iPhoneOS</string>
	</array>
	<key>CFBundleVersion</key>
	<string>${BUILD_NUMBER}</string>
	<key>CFBundleURLTypes</key>
	<array>
		<dict>
			<key>CFBundleTypeRole</key>
			<string>Editor</string>
			<key>CFBundleURLName</key>
			<string>${BUNDLE_ID}</string>
			<key>CFBundleURLSchemes</key>
			<array>
				<string>${URL_SCHEME}</string>
			</array>
		</dict>
	</array>
	<key>CFBundleDocumentTypes</key>
	<array>
		<dict>
			<key>CFBundleTypeName</key>
			<string>转发到星序的文件或图片</string>
			<key>LSHandlerRank</key>
			<string>Alternate</string>
			<key>LSItemContentTypes</key>
			<array>
				<string>public.item</string>
				<string>public.data</string>
				<string>public.content</string>
				<string>public.image</string>
				<string>public.text</string>
				<string>com.adobe.pdf</string>
				<string>public.archive</string>
			</array>
		</dict>
	</array>
	<key>LSSupportsOpeningDocumentsInPlace</key>
	<false/>
	<key>MinimumOSVersion</key>
	<string>${MIN_IOS_VERSION}</string>
	<key>LSRequiresIPhoneOS</key>
	<true/>
	<key>UIDeviceFamily</key>
	<array>
		<integer>1</integer>
		<integer>2</integer>
	</array>
	<key>UIRequiredDeviceCapabilities</key>
	<array>
		<string>arm64</string>
	</array>
	<key>CADisableMinimumFrameDurationOnPhone</key>
	<true/>
	<key>UIApplicationSupportsIndirectInputEvents</key>
	<true/>
	<key>UIApplicationSceneManifest</key>
	<dict>
		<key>UIApplicationSupportsMultipleScenes</key>
		<true/>
	</dict>
	<key>NSUserActivityTypes</key>
	<array>
		<string>dev.mygo.window</string>
	</array>
	<key>UILaunchScreen</key>
	<dict>
${LAUNCH_SCREEN_XML}
	</dict>
	<key>UIBackgroundModes</key>
	<array>
		<string>audio</string>
		<string>fetch</string>
	</array>
	<key>UISupportedInterfaceOrientations</key>
	<array>
		<string>UIInterfaceOrientationPortrait</string>
		<string>UIInterfaceOrientationLandscapeLeft</string>
		<string>UIInterfaceOrientationLandscapeRight</string>
	</array>
	<key>UISupportedInterfaceOrientations~ipad</key>
	<array>
		<string>UIInterfaceOrientationPortrait</string>
		<string>UIInterfaceOrientationPortraitUpsideDown</string>
		<string>UIInterfaceOrientationLandscapeLeft</string>
		<string>UIInterfaceOrientationLandscapeRight</string>
	</array>
	<key>ITSAppUsesNonExemptEncryption</key>
	<false/>
	<key>NSHumanReadableCopyright</key>
	<string>© 2026 Astrorder</string>
	<key>NSMicrophoneUsageDescription</key>
	<string>星序需要使用麦克风进行语音输入、识海实时语音对话与会议录音。</string>
	<key>NSCameraUsageDescription</key>
	<string>星序需要使用相机扫描配对二维码以及拍摄图片发送给会话。</string>
	<key>NSPhotoLibraryAddUsageDescription</key>
	<string>星序需要相册写入权限以保存会话中的图片或下载文件。</string>
	<key>NSPhotoLibraryUsageDescription</key>
	<string>星序需要访问相册以选择图片附件发送给会话或识海。</string>
	<key>NSFaceIDUsageDescription</key>
	<string>星序使用面容 ID 保护您的会话、审批与识海隐私内容。</string>
	<key>NSLocalNetworkUsageDescription</key>
	<string>星序需要访问本地局域网以连接您部署在局域网内的星序服务端。</string>
	<key>NSAppTransportSecurity</key>
	<dict>
		<key>NSAllowsArbitraryLoadsInWebContent</key>
		<true/>
		<key>NSAllowsLocalNetworking</key>
		<true/>
	</dict>
	<key>DTPlatformName</key>
	<string>iphoneos</string>
	<key>DTPlatformVersion</key>
	<string>${SDK_VERSION}</string>
	<key>DTSDKName</key>
	<string>iphoneos${SDK_VERSION}</string>
	<key>DTSDKBuild</key>
	<string>${SDK_BUILD}</string>
	<key>DTPlatformBuild</key>
	<string>${SDK_BUILD}</string>
	<key>DTXcode</key>
	<string>${DT_XCODE}</string>
	<key>DTXcodeBuild</key>
	<string>${DT_XCODE_BUILD}</string>
	<key>DTCompiler</key>
	<string>com.apple.compilers.llvm.clang.1_0</string>
</dict>
</plist>
EOF

if [[ "$ACTOOL_OK" -eq 1 && -f "$PARTIAL_PLIST" ]]; then
  /usr/libexec/PlistBuddy -c "Merge ${PARTIAL_PLIST}" "${APP_DIR}/Info.plist"
elif [[ -f "${APP_DIR}/AppIcon60x60@2x.png" ]]; then
  /usr/libexec/PlistBuddy -c "Add :CFBundleIconFiles array" "${APP_DIR}/Info.plist" || true
  /usr/libexec/PlistBuddy -c "Add :CFBundleIconFiles:0 string AppIcon60x60@2x.png" "${APP_DIR}/Info.plist"
  /usr/libexec/PlistBuddy -c "Add :CFBundleIconFiles:1 string AppIcon60x60@3x.png" "${APP_DIR}/Info.plist"
fi

plutil -lint "${APP_DIR}/Info.plist" >/dev/null
/usr/libexec/PlistBuddy -c "Print :CFBundleDisplayName" "${APP_DIR}/Info.plist"
/usr/libexec/PlistBuddy -c "Print :CFBundleIdentifier" "${APP_DIR}/Info.plist"
/usr/libexec/PlistBuddy -c "Print :CFBundleShortVersionString" "${APP_DIR}/Info.plist"

echo "==> [6/6] Packaging unsigned IPA (zero provisioning profile)"
rm -f "${APP_DIR}/embedded.mobileprovision"
rm -rf "${APP_DIR}/_CodeSignature"

IPA_STAGE="${WORK}/ipa"
mkdir -p "${IPA_STAGE}/Payload" "${OUT_DIR}"
cp -R "${APP_DIR}" "${IPA_STAGE}/Payload/${APP_NAME}.app"

IPA_VERSIONED="${OUT_DIR}/${IPA_PREFIX}-${APP_VERSION}-ios-unsigned.ipa"
IPA_LATEST="${OUT_DIR}/${IPA_PREFIX}-ios-unsigned.ipa"
rm -f "${IPA_VERSIONED}" "${IPA_LATEST}"

(
  cd "${IPA_STAGE}"
  zip -qr "${IPA_VERSIONED}" Payload
)
cp "${IPA_VERSIONED}" "${IPA_LATEST}"

(
  cd "${OUT_DIR}"
  shasum -a 256 \
    "$(basename "${IPA_VERSIONED}")" \
    "$(basename "${IPA_LATEST}")" \
    | tee SHA256SUMS.txt
)

echo "==> Done! Unsigned arm64 IPA artifacts:"
ls -lh "${OUT_DIR}"
