package main_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type mygoJSONConfig struct {
	Name       string   `json:"name"`
	Slug       string   `json:"slug"`
	Identifier string   `json:"identifier"`
	Version    string   `json:"version"`
	Icon       string   `json:"icon"`
	URLSchemes []string `json:"urlSchemes"`
	IOS        struct {
		MinimumSystemVersion string   `json:"minimumSystemVersion"`
		MultipleWindows      bool     `json:"multipleWindows"`
		BackgroundModes      []string `json:"backgroundModes"`
		LaunchScreen         *struct {
			Background string `json:"background"`
			Image      string `json:"image"`
		} `json:"launchScreen"`
		InfoPlist map[string]any `json:"infoPlist"`
	} `json:"ios"`
}

func TestIOSMyGoJSONConfig(t *testing.T) {
	raw, err := os.ReadFile("mygo.json")
	if err != nil {
		t.Fatalf("read mygo.json: %v", err)
	}
	var cfg mygoJSONConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("parse mygo.json: %v", err)
	}

	if cfg.Identifier != "dev.astrorder.mobile" {
		t.Fatalf("expected identifier dev.astrorder.mobile (in-place iOS upgrade compatibility), got %q", cfg.Identifier)
	}
	if !slices.Contains(cfg.URLSchemes, "astrorder") {
		t.Fatalf("expected urlSchemes to contain astrorder, got %v", cfg.URLSchemes)
	}
	if cfg.IOS.MinimumSystemVersion != "17.0" {
		t.Fatalf("expected ios.minimumSystemVersion 17.0, got %q", cfg.IOS.MinimumSystemVersion)
	}
	if !cfg.IOS.MultipleWindows {
		t.Fatalf("expected ios.multipleWindows true")
	}
	for _, mode := range []string{"audio", "fetch"} {
		if !slices.Contains(cfg.IOS.BackgroundModes, mode) {
			t.Fatalf("expected ios.backgroundModes to include %q, got %v", mode, cfg.IOS.BackgroundModes)
		}
	}

	if cfg.IOS.LaunchScreen == nil {
		t.Fatalf("expected ios.launchScreen to be configured")
	}
	if cfg.IOS.LaunchScreen.Background != "#F5F4F0" {
		t.Fatalf("expected ios.launchScreen.background #F5F4F0, got %q", cfg.IOS.LaunchScreen.Background)
	}
	if cfg.IOS.LaunchScreen.Image != "resources/icons/raster/brand-logo.png" {
		t.Fatalf("expected ios.launchScreen.image resources/icons/raster/brand-logo.png, got %q", cfg.IOS.LaunchScreen.Image)
	}
	if _, err := os.Stat(cfg.IOS.LaunchScreen.Image); err != nil {
		t.Fatalf("launch screen image %q missing: %v", cfg.IOS.LaunchScreen.Image, err)
	}

	requiredDescKeys := []string{
		"NSMicrophoneUsageDescription",
		"NSCameraUsageDescription",
		"NSPhotoLibraryUsageDescription",
		"NSFaceIDUsageDescription",
		"NSLocalNetworkUsageDescription",
	}
	for _, key := range requiredDescKeys {
		val, ok := cfg.IOS.InfoPlist[key].(string)
		if !ok || strings.TrimSpace(val) == "" {
			t.Fatalf("expected non-empty string ios.infoPlist[%q], got %#v", key, cfg.IOS.InfoPlist[key])
		}
	}

	if docTypes, ok := cfg.IOS.InfoPlist["CFBundleDocumentTypes"].([]any); !ok || len(docTypes) == 0 {
		t.Fatalf("expected non-empty ios.infoPlist.CFBundleDocumentTypes, got %#v", cfg.IOS.InfoPlist["CFBundleDocumentTypes"])
	}
	if inPlace, ok := cfg.IOS.InfoPlist["LSSupportsOpeningDocumentsInPlace"].(bool); !ok || inPlace {
		t.Fatalf("expected ios.infoPlist.LSSupportsOpeningDocumentsInPlace == false, got %#v", cfg.IOS.InfoPlist["LSSupportsOpeningDocumentsInPlace"])
	}

	ats, ok := cfg.IOS.InfoPlist["NSAppTransportSecurity"].(map[string]any)
	if !ok {
		t.Fatalf("expected ios.infoPlist.NSAppTransportSecurity object, got %#v", cfg.IOS.InfoPlist["NSAppTransportSecurity"])
	}
	for _, k := range []string{"NSAllowsArbitraryLoadsInWebContent", "NSAllowsLocalNetworking"} {
		v, ok := ats[k].(bool)
		if !ok || !v {
			t.Fatalf("expected NSAppTransportSecurity.%s == true, got %#v", k, ats[k])
		}
	}
}

func TestIOSUnsignedBuildScript(t *testing.T) {
	scriptPath := filepath.Join("scripts", "build-ios-unsigned.sh")
	info, err := os.Stat(scriptPath)
	if err != nil {
		t.Fatalf("stat %s: %v", scriptPath, err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("expected %s to be executable, mode=%o", scriptPath, info.Mode().Perm())
	}

	if bashPath, err := exec.LookPath("bash"); err == nil {
		out, err := exec.Command(bashPath, "-n", scriptPath).CombinedOutput()
		if err != nil {
			t.Fatalf("bash -n %s failed: %v\n%s", scriptPath, err, string(out))
		}
	}

	raw, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read %s: %v", scriptPath, err)
	}
	content := string(raw)

	mustContain := []string{
		"github.com/egoist/mygo",
		"GOOS=ios",
		"GOARCH=arm64",
		"CGO_ENABLED=1",
		"-buildmode=c-archive",
		"mygo_noinspector",
		"github.com/egoist/mygo.production=1",
		"MyGoHost",
		"MyGo.h",
		"-parse-as-library",
		"-dead_strip",
		"-lresolv",
		"-framework UIKit",
		"-framework WebKit",
		"-framework Metal",
		"-framework QuartzCore",
		"-framework CoreText",
		"-framework CoreGraphics",
		"-framework Security",
		"-framework CoreFoundation",
		"-framework UserNotifications",
		"-framework UniformTypeIdentifiers",
		"-framework PhotosUI",
		"-framework Network",
		"-framework AVFoundation",
		"-framework AVKit",
		"-framework Vision",
		"-framework LocalAuthentication",
		"mygo-plugin.json",
		"PluginRegistry.swift",
		"PluginHost.register",
		"PLUGIN_FW_ARGS",
		"AstrorderMediaPicker.swift",
		"AstrorderVoiceCapture.swift",
		"patch-mygo-host.py",
		"PrivacyInfo.xcprivacy",
		"Info.plist",
		"CFBundleDocumentTypes",
		"LSSupportsOpeningDocumentsInPlace",
		"embedded.mobileprovision",
		"dev.astrorder.mobile",
		"Astrorder-MyGo",
		"SHA256SUMS.txt",
		"actool",
	}
	for _, needle := range mustContain {
		if !strings.Contains(content, needle) {
			t.Errorf("%s missing required token %q", scriptPath, needle)
		}
	}
}

func TestIOSGitHubWorkflow(t *testing.T) {
	wfPath := filepath.Join("..", ".github", "workflows", "build-mygo-ios-ipa.yml")
	raw, err := os.ReadFile(wfPath)
	if err != nil {
		t.Fatalf("read %s: %v", wfPath, err)
	}
	content := string(raw)

	mustContain := []string{
		"workflow_dispatch:",
		"publish_preview:",
		"mygo-ios/**",
		"astrorder-mygo/**",
		"runs-on: macos-15-intel",
		"astrorder-mygo/go.mod",
		"astrorder-mygo/scripts/build-ios-unsigned.sh",
		"astrorder-mygo-ios-unsigned-ipa",
		"mygo-ios-preview",
		"Astrorder-MyGo-ios-unsigned.ipa",
	}
	for _, needle := range mustContain {
		if !strings.Contains(content, needle) {
			t.Errorf("%s missing required token %q", wfPath, needle)
		}
	}

	legacyWf := filepath.Join("..", ".github", "workflows", "build-ios-ipa.yml")
	if _, err := os.Stat(legacyWf); err != nil {
		t.Fatalf("existing workflow %s must remain intact: %v", legacyWf, err)
	}
}

func TestIOSEntrypointBuildTags(t *testing.T) {
	cases := []struct {
		path      string
		firstLine string
		contains  []string
	}{
		{
			path:      "main.go",
			firstLine: "//go:build !ios",
		},
		{
			path:      "flags_desktop.go",
			firstLine: "//go:build !js && !ios",
		},
		{
			path:      "main_ios.go",
			firstLine: "//go:build ios",
			contains: []string{
				"mobile.LoadServerConfig()",
				"mobile.NewMobileApp(",
				`mygo.App.SetName("星序")`,
				"mygo.App.OnOpenURL(",
				"app.HandleOpenURL(",
				"mygo.App.OnOpenFile(",
				"app.HandleOpenFile(",
				"mygo.App.OnMemoryWarning(",
				"app.HandleMemoryWarning(",
				"mygo.App.OnNotificationClick(",
				"app.HandleNotificationClick(",
				"mygo.Network.OnChanged(",
				"app.HandleNetworkChanged(",
				"mygo.App.OnQuit(",
				"mygo.App.WhenReady(",
				"ui.View(app.View)",
				"app.AttachWindow(",
				"app.Start(",
			},
		},
	}

	for _, tc := range cases {
		raw, err := os.ReadFile(tc.path)
		if err != nil {
			t.Fatalf("read %s: %v", tc.path, err)
		}
		text := string(raw)
		first, _, _ := strings.Cut(text, "\n")
		if strings.TrimSpace(first) != tc.firstLine {
			t.Errorf("%s first line = %q, want %q", tc.path, first, tc.firstLine)
		}
		for _, needle := range tc.contains {
			if !strings.Contains(text, needle) {
				t.Errorf("%s missing %q", tc.path, needle)
			}
		}
	}
}

func TestIOSHostPatchAppliesCleanly(t *testing.T) {
	pyPath, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/egoist/mygo").CombinedOutput()
	if err != nil {
		t.Fatalf("resolve mygo module dir: %v (%s)", err, string(out))
	}
	srcDir := filepath.Join(strings.TrimSpace(string(out)), "internal", "mobile", "ios", "Sources", "MyGoHost")
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		t.Fatalf("read MyGoHost dir %s: %v", srcDir, err)
	}
	stage := t.TempDir()
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".swift") {
			continue
		}
		b, rErr := os.ReadFile(filepath.Join(srcDir, ent.Name()))
		if rErr != nil {
			t.Fatalf("read %s: %v", ent.Name(), rErr)
		}
		if wErr := os.WriteFile(filepath.Join(stage, ent.Name()), b, 0o444); wErr != nil {
			t.Fatalf("stage %s: %v", ent.Name(), wErr)
		}
	}

	patchScript := filepath.Join("scripts", "ios-host-patches", "patch-mygo-host.py")
	if patchOut, pErr := exec.Command(pyPath, patchScript, stage).CombinedOutput(); pErr != nil {
		t.Fatalf("patch-mygo-host.py failed: %v\n%s", pErr, string(patchOut))
	}
	// Idempotency check: re-running patch-mygo-host.py on an already-patched staging dir must succeed.
	if patchOut, pErr := exec.Command(pyPath, patchScript, stage).CombinedOutput(); pErr != nil {
		t.Fatalf("patch-mygo-host.py second (idempotent) run failed: %v\n%s", pErr, string(patchOut))
	}

	checks := map[string][]string{
		"SurfaceWindow.swift": {
			"userDismissedKeyboard",
			"noteKeyboardWillShow()",
			"noteKeyboardWillHide()",
			"override func becomeFirstResponder() -> Bool",
			"wantShow",
			"frameWanted",
			"idleTicks",
			"CAFrameRateRange(minimum: 80, maximum: 120, preferred: 120)",
			"Go.send(Event.frame(id: id, time: l.targetTimestamp))",
		},
		"App.swift":  {"noteKeyboardWillShow()", "noteKeyboardWillHide()", "stageIncomingURLIfNeeded"},
		"Host.swift": {"astrorder-photo-library", "astrorder-camera", "AstrorderMediaPicker.shared.openPhotoLibrary"},
	}
	for name, needles := range checks {
		patched, rErr := os.ReadFile(filepath.Join(stage, name))
		if rErr != nil {
			t.Fatalf("read patched %s: %v", name, rErr)
		}
		for _, needle := range needles {
			if !strings.Contains(string(patched), needle) {
				t.Errorf("patched %s missing %q", name, needle)
			}
		}
	}

	pickerRaw, err := os.ReadFile(filepath.Join("scripts", "ios-host-patches", "AstrorderMediaPicker.swift"))
	if err != nil {
		t.Fatalf("read AstrorderMediaPicker.swift: %v", err)
	}
	pickerRawStr := string(pickerRaw)
	for _, needle := range []string{
		"import PhotosUI",
		"import AVFoundation",
		"import ImageIO",
		"PHPickerViewController",
		"UIImagePickerController",
		"openPhotoLibrary",
		"openCamera",
		"AVCaptureDevice.authorizationStatus(for: .video)",
		"streamCopyFile",
		"CGImageSourceCreateThumbnailAtIndex",
		"encodeQueue",
		"cleanupStaleTempDirectoriesAsync",
	} {
		if !strings.Contains(pickerRawStr, needle) {
			t.Errorf("AstrorderMediaPicker.swift missing %q", needle)
		}
	}
}

func TestIOSPluginWeavingIncludesBiometricsPlugin(t *testing.T) {
	pyPath, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}
	// Resolve real Go module dir for github.com/egoist/mygo and verify biometrics
	// plugin manifest is woven into PluginRegistry.swift with LocalAuthentication.
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/egoist/mygo").CombinedOutput()
	if err != nil {
		t.Fatalf("resolve mygo module dir: %v (%s)", err, string(out))
	}
	mygoDir := strings.TrimSpace(string(out))
	bioDir := filepath.Join(mygoDir, "plugins", "biometrics")
	if _, err := os.Stat(filepath.Join(bioDir, "mygo-plugin.json")); err != nil {
		t.Fatalf("expected mygo biometrics mygo-plugin.json in %s: %v", bioDir, err)
	}

	// Verify internal/mobile actually imports github.com/egoist/mygo/plugins/biometrics.
	depsOut, err := exec.Command("go", "list", "-deps", "./internal/mobile").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps ./internal/mobile failed: %v\n%s", err, string(depsOut))
	}
	if !strings.Contains(string(depsOut), "github.com/egoist/mygo/plugins/biometrics") {
		t.Fatalf("expected ./internal/mobile to import github.com/egoist/mygo/plugins/biometrics")
	}

	// Extract and execute the exact Python plugin-weaver from scripts/build-ios-unsigned.sh
	// against a read-only staged PluginRegistry.swift to guarantee CI safety on macOS.
	scriptBytes, err := os.ReadFile(filepath.Join("scripts", "build-ios-unsigned.sh"))
	if err != nil {
		t.Fatalf("read build-ios-unsigned.sh: %v", err)
	}
	scriptStr := string(scriptBytes)
	startMarker := "<<'PYEOF'\n"
	endMarker := "\nPYEOF"
	sIdx := strings.Index(scriptStr, startMarker)
	eIdx := strings.Index(scriptStr[sIdx+len(startMarker):], endMarker)
	if sIdx < 0 || eIdx < 0 {
		t.Fatalf("could not locate embedded plugin weaver python block in build-ios-unsigned.sh")
	}
	pyCode := scriptStr[sIdx+len(startMarker) : sIdx+len(startMarker)+eIdx]

	tmp := t.TempDir()
	hostSrc := filepath.Join(tmp, "MyGoHost")
	if err := os.MkdirAll(hostSrc, 0o755); err != nil {
		t.Fatalf("mkdir hostSrc: %v", err)
	}
	// Stage read-only empty PluginRegistry.swift (mirrors go/pkg/mod 0444 permissions).
	if err := os.WriteFile(filepath.Join(hostSrc, "PluginRegistry.swift"), []byte("func registerPlugins() {}\n"), 0o444); err != nil {
		t.Fatalf("stage read-only PluginRegistry.swift: %v", err)
	}
	depsFile := filepath.Join(tmp, "deps.txt")
	if err := os.WriteFile(depsFile, []byte(bioDir+"\n"), 0o644); err != nil {
		t.Fatalf("write deps.txt: %v", err)
	}
	fwFile := filepath.Join(tmp, "fw.txt")

	cmd := exec.Command(pyPath, "-c", pyCode, depsFile, hostSrc, fwFile)
	if runOut, rErr := cmd.CombinedOutput(); rErr != nil {
		t.Fatalf("embedded plugin weaver failed: %v\n%s", rErr, string(runOut))
	}

	regBytes, err := os.ReadFile(filepath.Join(hostSrc, "PluginRegistry.swift"))
	if err != nil {
		t.Fatalf("read generated PluginRegistry.swift: %v", err)
	}
	if !strings.Contains(string(regBytes), `PluginHost.register("biometrics", BiometricsPlugin())`) {
		t.Fatalf("PluginRegistry.swift missing BiometricsPlugin registration:\n%s", string(regBytes))
	}
	matches, _ := filepath.Glob(filepath.Join(hostSrc, "Plugin_biometrics_*.swift"))
	if len(matches) == 0 {
		t.Fatalf("expected copied Plugin_biometrics_*.swift in %s", hostSrc)
	}
	fwBytes, err := os.ReadFile(fwFile)
	if err != nil {
		t.Fatalf("read generated fw.txt: %v", err)
	}
	if !strings.Contains(string(fwBytes), "LocalAuthentication") {
		t.Fatalf("expected LocalAuthentication in frameworks file, got %q", string(fwBytes))
	}
}

func TestIOSVoiceCaptureCgoBridgeConsistency(t *testing.T) {
	iosGoPath := filepath.Join("internal", "mobile", "voice_capture_ios.go")
	rawGo, err := os.ReadFile(iosGoPath)
	if err != nil {
		t.Fatalf("read %s: %v", iosGoPath, err)
	}
	src := string(rawGo)

	// Extract the cgo C preamble block immediately preceding `import "C"`.
	importIdx := strings.Index(src, "\nimport \"C\"")
	if importIdx < 0 {
		t.Fatalf("%s missing import \"C\"", iosGoPath)
	}
	beforeImport := src[:importIdx]
	startComment := strings.LastIndex(beforeImport, "/*")
	endComment := strings.LastIndex(beforeImport, "*/")
	if startComment < 0 || endComment <= startComment {
		t.Fatalf("%s missing cgo C preamble block before import \"C\"", iosGoPath)
	}
	preamble := beforeImport[startComment+2 : endComment]

	// Guard against P0-1 regression: //export functions generate non-const C prototypes
	// in _cgo_export.h; preamble declarations must match without `const` qualifiers.
	if strings.Contains(preamble, "const uint8_t") || strings.Contains(preamble, "const char") {
		t.Fatalf("%s cgo preamble contains const qualifier conflicting with //export _cgo_export.h prototypes:\n%s", iosGoPath, preamble)
	}
	for _, wantDecl := range []string{
		"extern void astrorderGoVoicePCMBridge(uint8_t *data, int32_t len);",
		"extern void astrorderGoVoiceStateBridge(int32_t code, char *msg);",
	} {
		if !strings.Contains(preamble, wantDecl) {
			t.Errorf("%s cgo preamble missing expected non-const prototype %q", iosGoPath, wantDecl)
		}
	}

	// Guard against P0-4 Go-side cross-session kill regression.
	if !strings.Contains(src, "if isOwner {\n\t\t\t\tC.astrorder_ios_voice_stop()") {
		t.Errorf("%s must guard C.astrorder_ios_voice_stop() with active session ownership check", iosGoPath)
	}

	// Synthesize the exact _cgo_export.h footer generated by cgo for //export functions
	// and validate zero prototype conflict with a real C compiler when available.
	cgoExportUnit := preamble + "\n" +
		"/* Simulated _cgo_export.h generated by cgo for //export functions */\n" +
		"extern void astrorderGoVoicePCMBridge(uint8_t* data, int32_t length);\n" +
		"extern void astrorderGoVoiceStateBridge(int32_t code, char* msg);\n"

	var ccPath string
	for _, candidate := range []string{"cc", "clang", "gcc"} {
		if p, lookErr := exec.LookPath(candidate); lookErr == nil {
			ccPath = p
			break
		}
	}
	if ccPath != "" {
		cmd := exec.Command(ccPath, "-x", "c", "-fsyntax-only", "-Wall", "-Wextra", "-Werror", "-")
		cmd.Stdin = strings.NewReader(cgoExportUnit)
		if out, cErr := cmd.CombinedOutput(); cErr != nil {
			t.Fatalf("%s -x c -fsyntax-only detected cgo prototype conflict: %v\n%s", ccPath, cErr, string(out))
		}
	}

	// Verify Swift bridge hardening (P0-1 ABI alignment + P0-4 lifecycle/interruption guards).
	swiftPath := filepath.Join("scripts", "ios-host-patches", "AstrorderVoiceCapture.swift")
	rawSwift, err := os.ReadFile(swiftPath)
	if err != nil {
		t.Fatalf("read %s: %v", swiftPath, err)
	}
	swiftSrc := string(rawSwift)
	for _, needle := range []string{
		"UnsafeMutablePointer<UInt8>?",
		"UnsafeMutablePointer<CChar>?",
		`DispatchQueue(label: "com.astrorder.voice.capture"`,
		"AVAudioSession.interruptionNotification",
		"AVAudioSession.routeChangeNotification",
		"AVAudioEngineConfigurationChange",
		"UIApplication.shared.isIdleTimerDisabled = true",
		"UIApplication.shared.isIdleTimerDisabled = false",
		`@_cdecl("astrorder_ios_voice_start")`,
		`@_cdecl("astrorder_ios_voice_stop")`,
	} {
		if !strings.Contains(swiftSrc, needle) {
			t.Errorf("%s missing required token %q", swiftPath, needle)
		}
	}
}
