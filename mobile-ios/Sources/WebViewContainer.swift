import SwiftUI
import UIKit
import WebKit
import Photos
import Combine
import ObjectiveC.runtime

@MainActor
final class WebViewController: ObservableObject {
    weak var webView: WKWebView?

    @Published var isLoading: Bool = false
    @Published var hasRenderedFirstFrame: Bool = false
    @Published var estimatedProgress: Double = 0
    @Published var loadError: String? = nil
    @Published var currentURL: URL? = nil
    @Published var pageThemeHex: String? = nil
    @Published var pageColorScheme: String? = nil

    private var lastRequestedURL: URL?
    private var pendingNavigationPath: String?
    private var desiredIdleTimerDisabled: Bool = false

    func load(url: URL) {
        loadError = nil
        lastRequestedURL = url
        currentURL = url
        guard let webView else { return }
        var request = URLRequest(url: url)
        request.cachePolicy = .useProtocolCachePolicy
        webView.load(request)
    }

    func reload() {
        loadError = nil
        if let webView {
            if webView.url != nil {
                webView.reload()
                return
            }
            if let fallback = lastRequestedURL {
                webView.load(URLRequest(url: fallback))
            }
        }
    }

    func navigateToPath(_ rawPath: String) {
        let trimmed = rawPath.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        guard let webView, hasRenderedFirstFrame else {
            pendingNavigationPath = trimmed
            return
        }
        pendingNavigationPath = nil
        if let jsonData = try? JSONSerialization.data(withJSONObject: ["to": trimmed]),
           let jsonStr = String(data: jsonData, encoding: .utf8) {
            let js = "window.dispatchEvent(new CustomEvent('astrorder:navigate', { detail: \(jsonStr) }));"
            webView.evaluateJavaScript(js, completionHandler: nil)
        }
    }

    func flushPendingNavigationIfReady() {
        guard hasRenderedFirstFrame, let path = pendingNavigationPath else { return }
        navigateToPath(path)
    }

    func syncNativeState(
        notificationPermission: String,
        isForeground: Bool,
        networkOnline: Bool,
        interfaceType: String
    ) {
        guard let webView else { return }
        let payload: [String: Any] = [
            "notificationPermission": notificationPermission,
            "isForeground": isForeground,
            "networkOnline": networkOnline,
            "interfaceType": interfaceType
        ]
        if let data = try? JSONSerialization.data(withJSONObject: payload),
           let jsonStr = String(data: data, encoding: .utf8) {
            let js = "window.__astrorderIOSSyncState && window.__astrorderIOSSyncState(\(jsonStr));"
            webView.evaluateJavaScript(js, completionHandler: nil)
        }
    }

    func notifyNetworkChanged(online: Bool, interfaceType: String) {
        guard let webView else { return }
        let payload: [String: Any] = ["online": online, "interfaceType": interfaceType]
        if let data = try? JSONSerialization.data(withJSONObject: payload),
           let jsonStr = String(data: data, encoding: .utf8) {
            let js = """
            window.__astrorderIOSSyncState && window.__astrorderIOSSyncState({ networkOnline: \(online ? "true" : "false"), interfaceType: "\(interfaceType)" });
            window.dispatchEvent(new CustomEvent('astrorder:ios-network-change', { detail: \(jsonStr) }));
            \(online ? "window.dispatchEvent(new Event('online'));" : "window.dispatchEvent(new Event('offline'));")
            """
            webView.evaluateJavaScript(js, completionHandler: nil)
        }
    }

    func notifyForegroundResume(backgroundSeconds: Int) {
        guard let webView else { return }
        let hasImg = UIPasteboard.general.hasImages
        let changeCount = UIPasteboard.general.changeCount
        let js = """
        window.__astrorderIOSSyncState && window.__astrorderIOSSyncState({ hasClipboardImage: \(hasImg ? "true" : "false"), clipboardChangeCount: \(changeCount) });
        window.dispatchEvent(new CustomEvent('astrorder:ios-resume', { detail: { backgroundSeconds: \(max(0, backgroundSeconds)) } }));
        window.dispatchEvent(new CustomEvent('astrorder:ios-clipboard-change', { detail: { hasImage: \(hasImg ? "true" : "false"), changeCount: \(changeCount) } }));
        """
        webView.evaluateJavaScript(js, completionHandler: nil)
    }

    func syncClipboardState() {
        guard let webView else { return }
        let hasImg = UIPasteboard.general.hasImages
        let changeCount = UIPasteboard.general.changeCount
        let js = """
        window.__astrorderIOSSyncState && window.__astrorderIOSSyncState({ hasClipboardImage: \(hasImg ? "true" : "false"), clipboardChangeCount: \(changeCount) });
        window.dispatchEvent(new CustomEvent('astrorder:ios-clipboard-change', { detail: { hasImage: \(hasImg ? "true" : "false"), changeCount: \(changeCount) } }));
        """
        webView.evaluateJavaScript(js, completionHandler: nil)
    }

    func scrollToTop() {
        guard let webView else { return }
        webView.evaluateJavaScript("window.dispatchEvent(new Event('astrorder:ios-scroll-top'));", completionHandler: nil)
    }

    func dispatchMediaCommand(_ action: String) {
        guard let webView else { return }
        if let data = try? JSONSerialization.data(withJSONObject: ["action": action]),
           let jsonStr = String(data: data, encoding: .utf8) {
            let js = "window.dispatchEvent(new CustomEvent('astrorder:ios-media-command', { detail: \(jsonStr) }));"
            webView.evaluateJavaScript(js, completionHandler: nil)
        }
    }

    func dispatchShareInboxReceived(itemJSON: String?) {
        guard let webView else { return }
        let js: String
        if let itemJSON, !itemJSON.isEmpty {
            js = "window.dispatchEvent(new CustomEvent('astrorder:share-inbox-received', { detail: { item: \(itemJSON) } }));"
        } else {
            js = "window.dispatchEvent(new CustomEvent('astrorder:share-inbox-received', { detail: {} }));"
        }
        webView.evaluateJavaScript(js, completionHandler: nil)
    }

    func setIdleTimerDisabled(_ disabled: Bool, appIsActive: Bool) {
        desiredIdleTimerDisabled = disabled
        UIApplication.shared.isIdleTimerDisabled = appIsActive && disabled
    }

    func syncIdleTimerForScene(active: Bool) {
        UIApplication.shared.isIdleTimerDisabled = active && desiredIdleTimerDisabled
    }

    func clearCache(includeCookiesAndStorage: Bool, completion: @escaping () -> Void) {
        let store = WKWebsiteDataStore.default()
        let types: Set<String> = includeCookiesAndStorage
            ? WKWebsiteDataStore.allWebsiteDataTypes()
            : [
                WKWebsiteDataTypeDiskCache,
                WKWebsiteDataTypeMemoryCache,
                WKWebsiteDataTypeFetchCache,
                WKWebsiteDataTypeOfflineWebApplicationCache,
                WKWebsiteDataTypeServiceWorkerRegistrations
            ]
        store.removeData(ofTypes: types, modifiedSince: .distantPast) {
            DispatchQueue.main.async {
                completion()
            }
        }
    }
}

struct WebViewContainer: UIViewRepresentable {
    let initialURL: URL
    let trustedHosts: Set<String>
    let trustSelfSignedTLS: Bool
    let hideKeyboardAccessoryBar: Bool
    @ObservedObject var controller: WebViewController
    let onOpenSettings: () -> Void
    let onRequestQRScan: () -> Void
    let onOpenExternalURL: (URL) -> Void
    let onFileDownloaded: (URL) -> Void
    let onShareItems: ([Any]) -> Void
    let onAudioKeepAliveHint: (Bool, String?, String?, Bool) -> Void
    let onIdleTimerChange: (Bool) -> Void
    let onSyncAuth: (WKWebView) -> Void

    func makeCoordinator() -> Coordinator {
        Coordinator(parent: self)
    }

    func makeUIView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .default()
        config.allowsInlineMediaPlayback = true
        config.mediaTypesRequiringUserActionForPlayback = []
        config.allowsAirPlayForMediaPlayback = true
        config.allowsPictureInPictureMediaPlayback = true
        config.defaultWebpagePreferences.allowsContentJavaScript = true

        let appVersion = Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "0.1"
        config.applicationNameForUserAgent = "AstrorderIOS/\(appVersion)"

        let userContentController = WKUserContentController()
        let weakHandler = WeakScriptMessageHandler(target: context.coordinator)
        userContentController.add(weakHandler, name: "astrorderIOS")

        let initialPerm = NotificationManager.shared.webPermissionString
        let initialOnline = NetworkMonitor.shared.isOnline
        let initialIface = NetworkMonitor.shared.interfaceType
        let initialHasClipboardImg = UIPasteboard.general.hasImages
        let initialClipboardCount = UIPasteboard.general.changeCount

        let bridgeScript = WKUserScript(
            source: Self.bridgeJavaScript(
                version: appVersion,
                notificationPermission: initialPerm,
                networkOnline: initialOnline,
                interfaceType: initialIface,
                hasClipboardImage: initialHasClipboardImg,
                clipboardChangeCount: initialClipboardCount
            ),
            injectionTime: .atDocumentStart,
            forMainFrameOnly: true
        )
        userContentController.addUserScript(bridgeScript)
        config.userContentController = userContentController

        let webView = WKWebView(frame: .zero, configuration: config)
        webView.navigationDelegate = context.coordinator
        webView.uiDelegate = context.coordinator
        webView.allowsBackForwardNavigationGestures = false
        webView.allowsLinkPreview = true
        webView.isOpaque = false
        webView.backgroundColor = .clear
        webView.scrollView.backgroundColor = .clear
        webView.scrollView.bounces = false
        webView.scrollView.keyboardDismissMode = .interactive
        webView.scrollView.contentInsetAdjustmentBehavior = .never
        KeyboardAccessoryHelper.apply(to: webView, hide: hideKeyboardAccessoryBar)

        #if DEBUG
        if #available(iOS 16.4, *) {
            webView.isInspectable = true
        }
        #endif

        // 3-finger tap anywhere opens native Settings sheet without conflicting with SPA gestures.
        let threeFingerTap = UITapGestureRecognizer(
            target: context.coordinator,
            action: #selector(Coordinator.handleThreeFingerTap(_:))
        )
        threeFingerTap.numberOfTouchesRequired = 3
        threeFingerTap.numberOfTapsRequired = 1
        threeFingerTap.cancelsTouchesInView = false
        webView.addGestureRecognizer(threeFingerTap)

        context.coordinator.bindObservers(to: webView)
        controller.webView = webView
        controller.load(url: initialURL)
        return webView
    }

    func updateUIView(_ webView: WKWebView, context: Context) {
        context.coordinator.parent = self
        KeyboardAccessoryHelper.apply(to: webView, hide: hideKeyboardAccessoryBar)
        if let hex = controller.pageThemeHex, let color = UIColor(astrorderHex: hex) {
            webView.backgroundColor = color
            webView.scrollView.backgroundColor = color
        }
    }

    static func dismantleUIView(_ uiView: WKWebView, coordinator: Coordinator) {
        coordinator.unbindObservers()
        uiView.configuration.userContentController.removeScriptMessageHandler(forName: "astrorderIOS")
    }

    private static func bridgeJavaScript(
        version: String,
        notificationPermission: String,
        networkOnline: Bool,
        interfaceType: String,
        hasClipboardImage: Bool,
        clipboardChangeCount: Int
    ) -> String {
        """
        (function() {
          if (window.astrorderIOS && window.astrorderIOS.isNativeShell) return;
          var cbSeq = 1;
          var callbacks = Object.create(null);

          function post(payload) {
            try {
              window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.astrorderIOS &&
                window.webkit.messageHandlers.astrorderIOS.postMessage(payload);
            } catch (_) {}
          }

          function callAsync(type, payload) {
            return new Promise(function(resolve) {
              var id = "cb_" + (cbSeq++);
              callbacks[id] = resolve;
              var msg = Object.assign({ type: type, callbackId: id }, payload || {});
              post(msg);
              setTimeout(function() {
                if (callbacks[id]) {
                  delete callbacks[id];
                  resolve(false);
                }
              }, 20000);
            });
          }

          window.__astrorderIOSResolve = function(id, value) {
            var fn = callbacks[id];
            if (fn) {
              delete callbacks[id];
              try { fn(value); } catch (_) {}
            }
          };

          var bridgeState = {
            version: "\(version)",
            isNativeShell: true,
            notificationPermission: "\(notificationPermission)",
            isForeground: true,
            network: { online: \(networkOnline ? "true" : "false"), interfaceType: "\(interfaceType)" },
            hasClipboardImage: \(hasClipboardImage ? "true" : "false"),
            clipboardChangeCount: \(clipboardChangeCount),
            openSettings: function() { post({ type: "openSettings" }); },
            scanQR: function() { post({ type: "scanQR" }); },
            signalReady: function() { post({ type: "ready" }); },
            setAudioKeepAlive: function(enabled, meta) {
              var payload = { type: "audioKeepAlive", enabled: Boolean(enabled) };
              if (meta && typeof meta === "object") {
                if (typeof meta.title === "string") payload.title = meta.title;
                if (typeof meta.subtitle === "string") payload.subtitle = meta.subtitle;
                if (typeof meta.paused === "boolean") payload.paused = meta.paused;
              }
              post(payload);
            },
            setIdleTimerDisabled: function(disabled) { post({ type: "idleTimer", disabled: Boolean(disabled) }); },
            setBadge: function(count) { post({ type: "setBadge", count: Number(count) || 0 }); },
            haptic: function(style) { post({ type: "haptic", style: String(style || "light") }); },
            requestNotificationPermission: function() { return callAsync("requestNotificationPermission"); },
            notify: function(notice) { return callAsync("notify", notice || {}); },
            share: function(opts) { return callAsync("share", opts || {}); },
            saveImage: function(src, fileName) { return callAsync("saveImage", { src: String(src || ""), fileName: String(fileName || "") }); },
            readClipboardImage: function() { return callAsync("readClipboardImage"); }
          };

          window.__astrorderIOSSyncState = function(patch) {
            if (!patch || typeof patch !== "object") return;
            var permChanged = false;
            if (typeof patch.notificationPermission === "string" && patch.notificationPermission !== bridgeState.notificationPermission) {
              bridgeState.notificationPermission = patch.notificationPermission;
              permChanged = true;
            }
            if (typeof patch.isForeground === "boolean") {
              bridgeState.isForeground = patch.isForeground;
            }
            if (typeof patch.networkOnline === "boolean") {
              bridgeState.network = {
                online: patch.networkOnline,
                interfaceType: typeof patch.interfaceType === "string" ? patch.interfaceType : bridgeState.network.interfaceType
              };
            }
            if (typeof patch.hasClipboardImage === "boolean") {
              bridgeState.hasClipboardImage = patch.hasClipboardImage;
            }
            if (typeof patch.clipboardChangeCount === "number") {
              bridgeState.clipboardChangeCount = patch.clipboardChangeCount;
            }
            if (permChanged) {
              try { window.dispatchEvent(new Event("astrorder:notification-settings")); } catch (_) {}
              try { window.dispatchEvent(new Event("astrorder:ios-notification-permission")); } catch (_) {}
            }
          };

          window.astrorderIOS = bridgeState;
          try {
            if (document.documentElement) {
              document.documentElement.dataset.astrorderIosShell = "1";
            }
          } catch (_) {}

          // Polyfill navigator.vibrate -> native iOS Taptic Engine (iOS WebKit lacks Vibration API).
          try {
            var vibrateImpl = function(pattern) {
              if (!pattern) return false;
              var style = "light";
              if (Array.isArray(pattern)) {
                var first = Number(pattern[0] || 0);
                if (first <= 0) return false;
                style = pattern.length >= 3 ? "success" : (first > 40 ? "heavy" : "medium");
              } else {
                var ms = Number(pattern);
                if (ms <= 0) return false;
                if (ms <= 15) style = "selection";
                else if (ms <= 35) style = "light";
                else if (ms <= 70) style = "medium";
                else style = "heavy";
              }
              post({ type: "haptic", style: style });
              return true;
            };
            Object.defineProperty(navigator, "vibrate", {
              value: vibrateImpl,
              configurable: true,
              writable: true
            });
          } catch (_) {}

          function resolveThemeMeta() {
            var metas = Array.prototype.slice.call(document.querySelectorAll('meta[name="theme-color"]'));
            if (!metas.length) return "";
            for (var i = metas.length - 1; i >= 0; i--) {
              var m = metas[i];
              var media = m.getAttribute("media");
              if (!media || (window.matchMedia && window.matchMedia(media).matches)) {
                var c = (m.getAttribute("content") || "").trim();
                if (c) return c;
              }
            }
            return (metas[0].getAttribute("content") || "").trim();
          }

          function cssColorToHex(raw) {
            if (!raw) return "";
            var trimmed = String(raw).trim();
            if (trimmed.charAt(0) === "#" && (trimmed.length === 4 || trimmed.length === 7)) return trimmed;
            var lower = trimmed.toLowerCase();
            if (lower.indexOf("rgb(") !== 0 && lower.indexOf("rgba(") !== 0) return "";
            var open = trimmed.indexOf("(");
            var close = trimmed.lastIndexOf(")");
            if (open < 0 || close <= open) return "";
            var parts = trimmed.slice(open + 1, close).split(",");
            if (parts.length < 3) return "";
            if (parts.length >= 4 && parseFloat(parts[3]) === 0) return "";
            var toHex = function(n) {
              var v = parseInt(n, 10);
              if (isNaN(v)) return "00";
              var s = Math.max(0, Math.min(255, v)).toString(16);
              return s.length === 1 ? "0" + s : s;
            };
            return "#" + toHex(parts[0]) + toHex(parts[1]) + toHex(parts[2]);
          }

          var lastSent = "";
          function syncTheme() {
            var scheme = "";
            var color = "";
            try {
              var root = document.documentElement;
              var attrTheme = (root.getAttribute("data-mantine-color-scheme") || root.getAttribute("data-theme") || "").toLowerCase();
              var styleScheme = (root.style && root.style.colorScheme || "").toLowerCase();
              scheme = attrTheme || styleScheme;
              var isOled = root.getAttribute("data-astrorder-oled") === "1";
              if (scheme.indexOf("dark") >= 0 && isOled) {
                color = "#000000";
              } else {
                var targetEl = document.querySelector(".mobile-workspace") || document.body;
                if (targetEl && window.getComputedStyle) {
                  color = cssColorToHex(window.getComputedStyle(targetEl).backgroundColor);
                }
              }
            } catch (_) {}
            if (!color) {
              color = resolveThemeMeta();
            }
            var key = color + "|" + scheme;
            if (key === lastSent) return;
            lastSent = key;
            post({ type: "theme", color: color, scheme: scheme });
          }

          function attachObserver() {
            syncTheme();
            try {
              var obs = new MutationObserver(syncTheme);
              if (document.head) {
                obs.observe(document.head, { childList: true, subtree: true, attributes: true, attributeFilter: ["content", "media"] });
              }
              if (document.documentElement) {
                obs.observe(document.documentElement, { attributes: true, attributeFilter: ["style", "data-mantine-color-scheme", "data-astrorder-oled", "data-theme", "class"] });
              }
            } catch (_) {}
          }

          if (document.readyState === "loading") {
            document.addEventListener("DOMContentLoaded", attachObserver, { once: true });
          } else {
            attachObserver();
          }
          window.addEventListener("load", function() {
            syncTheme();
            post({ type: "ready" });
          });
        })();
        """
    }

    final class Coordinator: NSObject, WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandler, WKDownloadDelegate {
        var parent: WebViewContainer
        private var progressObservation: NSKeyValueObservation?
        private var loadingObservation: NSKeyValueObservation?
        private var urlObservation: NSKeyValueObservation?
        private var downloadDestinations: [ObjectIdentifier: URL] = [:]

        init(parent: WebViewContainer) {
            self.parent = parent
        }

        func bindObservers(to webView: WKWebView) {
            progressObservation = webView.observe(\.estimatedProgress, options: [.new]) { [weak self] view, _ in
                DispatchQueue.main.async {
                    self?.parent.controller.estimatedProgress = view.estimatedProgress
                }
            }
            loadingObservation = webView.observe(\.isLoading, options: [.new]) { [weak self] view, _ in
                DispatchQueue.main.async {
                    self?.parent.controller.isLoading = view.isLoading
                }
            }
            urlObservation = webView.observe(\.url, options: [.new]) { [weak self] view, _ in
                DispatchQueue.main.async {
                    self?.parent.controller.currentURL = view.url
                }
            }
        }

        func unbindObservers() {
            progressObservation?.invalidate()
            loadingObservation?.invalidate()
            urlObservation?.invalidate()
            progressObservation = nil
            loadingObservation = nil
            urlObservation = nil
        }

        @objc func handleThreeFingerTap(_ recognizer: UITapGestureRecognizer) {
            guard recognizer.state == .ended else { return }
            Self.fireHaptic("medium")
            parent.onOpenSettings()
        }

        private static func fireHaptic(_ style: String) {
            switch style.lowercased() {
            case "selection":
                let g = UISelectionFeedbackGenerator()
                g.prepare()
                g.selectionChanged()
            case "success":
                let g = UINotificationFeedbackGenerator()
                g.prepare()
                g.notificationOccurred(.success)
            case "warning":
                let g = UINotificationFeedbackGenerator()
                g.prepare()
                g.notificationOccurred(.warning)
            case "error":
                let g = UINotificationFeedbackGenerator()
                g.prepare()
                g.notificationOccurred(.error)
            case "heavy":
                let g = UIImpactFeedbackGenerator(style: .heavy)
                g.prepare()
                g.impactOccurred()
            case "medium":
                let g = UIImpactFeedbackGenerator(style: .medium)
                g.prepare()
                g.impactOccurred()
            case "rigid":
                let g = UIImpactFeedbackGenerator(style: .rigid)
                g.prepare()
                g.impactOccurred()
            case "soft":
                let g = UIImpactFeedbackGenerator(style: .soft)
                g.prepare()
                g.impactOccurred()
            default:
                let g = UIImpactFeedbackGenerator(style: .light)
                g.prepare()
                g.impactOccurred()
            }
        }

        private func resolveCallback(_ callbackId: String?, value: Any) {
            guard let callbackId, !callbackId.isEmpty, let webView = parent.controller.webView else { return }
            let encoded: String
            if let str = value as? String {
                if let d = try? JSONSerialization.data(withJSONObject: [str]),
                   let arr = String(data: d, encoding: .utf8),
                   arr.count >= 2 {
                    encoded = String(arr.dropFirst().dropLast())
                } else {
                    encoded = "\"\""
                }
            } else if let b = value as? Bool {
                encoded = b ? "true" : "false"
            } else if let n = value as? NSNumber {
                encoded = n.stringValue
            } else if let dict = value as? [String: Any],
                      let d = try? JSONSerialization.data(withJSONObject: dict),
                      let objStr = String(data: d, encoding: .utf8) {
                encoded = objStr
            } else {
                encoded = "null"
            }
            let js = "window.__astrorderIOSResolve && window.__astrorderIOSResolve(\"\(callbackId)\", \(encoded));"
            DispatchQueue.main.async {
                webView.evaluateJavaScript(js, completionHandler: nil)
            }
        }

        // MARK: - WKScriptMessageHandler
        func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
            guard message.name == "astrorderIOS",
                  let body = message.body as? [String: Any],
                  let type = body["type"] as? String else {
                return
            }
            let callbackId = body["callbackId"] as? String

            DispatchQueue.main.async { [weak self] in
                guard let self else { return }
                switch type {
                case "openSettings":
                    self.parent.onOpenSettings()
                case "scanQR":
                    self.parent.onRequestQRScan()
                case "ready":
                    self.parent.controller.hasRenderedFirstFrame = true
                    self.parent.controller.flushPendingNavigationIfReady()
                    if let webView = self.parent.controller.webView {
                        self.parent.onSyncAuth(webView)
                    }
                case "audioKeepAlive":
                    let enabled = body["enabled"] as? Bool ?? true
                    let title = body["title"] as? String
                    let subtitle = body["subtitle"] as? String
                    let paused = body["paused"] as? Bool ?? false
                    self.parent.onAudioKeepAliveHint(enabled, title, subtitle, paused)
                case "idleTimer":
                    let disabled = body["disabled"] as? Bool ?? false
                    self.parent.onIdleTimerChange(disabled)
                case "setBadge":
                    let count = body["count"] as? Int ?? Int(body["count"] as? Double ?? 0)
                    NotificationManager.shared.setBadgeCount(count)
                case "haptic":
                    Self.fireHaptic(body["style"] as? String ?? "light")
                case "requestNotificationPermission":
                    NotificationManager.shared.requestPermission { [weak self] state in
                        self?.resolveCallback(callbackId, value: state)
                    }
                case "notify":
                    let title = body["title"] as? String ?? "星序"
                    let msgBody = body["body"] as? String ?? ""
                    let tag = body["tag"] as? String ?? ""
                    let targetUrl = body["url"] as? String
                    let force = body["force"] as? Bool ?? false
                    var approvalMeta: ApprovalNotificationMeta? = nil
                    if let metaDict = body["approvalMeta"] as? [String: Any],
                       let aid = metaDict["agentId"] as? String, !aid.isEmpty,
                       let sid = metaDict["sessionId"] as? String, !sid.isEmpty,
                       let tid = metaDict["targetId"] as? String, !tid.isEmpty {
                        approvalMeta = ApprovalNotificationMeta(agentId: aid, sessionId: sid, targetId: tid)
                        if let webView = self.parent.controller.webView {
                            self.parent.onSyncAuth(webView)
                        }
                    }
                    NotificationManager.shared.scheduleNotification(
                        id: tag,
                        title: title,
                        body: msgBody,
                        targetPath: targetUrl,
                        forceForeground: force,
                        approvalMeta: approvalMeta
                    ) { [weak self] accepted in
                        self?.resolveCallback(callbackId, value: accepted)
                    }
                case "share":
                    var items: [Any] = []
                    if let text = body["text"] as? String, !text.isEmpty {
                        items.append(text)
                    }
                    if let rawURL = body["url"] as? String, !rawURL.isEmpty, let url = URL(string: rawURL) {
                        items.append(url)
                    } else if let title = body["title"] as? String, !title.isEmpty, items.isEmpty {
                        items.append(title)
                    }
                    if items.isEmpty {
                        self.resolveCallback(callbackId, value: false)
                    } else {
                        self.parent.onShareItems(items)
                        self.resolveCallback(callbackId, value: true)
                    }
                case "saveImage":
                    let src = body["src"] as? String ?? ""
                    self.saveImageToPhotoLibrary(src: src) { [weak self] ok in
                        Self.fireHaptic(ok ? "success" : "error")
                        self?.resolveCallback(callbackId, value: ok)
                    }
                case "readClipboardImage":
                    self.readClipboardImage { [weak self] payload in
                        if let payload {
                            Self.fireHaptic("success")
                            self?.resolveCallback(callbackId, value: payload)
                        } else {
                            self?.resolveCallback(callbackId, value: NSNull())
                        }
                    }
                case "theme":
                    if let hex = body["color"] as? String, !hex.isEmpty {
                        self.parent.controller.pageThemeHex = hex
                    }
                    if let scheme = body["scheme"] as? String, !scheme.isEmpty {
                        self.parent.controller.pageColorScheme = scheme
                    }
                default:
                    break
                }
            }
        }

        private func readClipboardImage(completion: @escaping ([String: Any]?) -> Void) {
            guard UIPasteboard.general.hasImages, let image = UIPasteboard.general.image else {
                completion(nil)
                return
            }
            DispatchQueue.global(qos: .userInitiated).async {
                let resized = Self.downscaleImageIfNeeded(image, maxDimension: 2048)
                guard let jpegData = resized.jpegData(compressionQuality: 0.86) else {
                    DispatchQueue.main.async { completion(nil) }
                    return
                }
                let b64 = jpegData.base64EncodedString()
                let stamp = Int(Date().timeIntervalSince1970)
                let result: [String: Any] = [
                    "dataUrl": "data:image/jpeg;base64,\(b64)",
                    "mimeType": "image/jpeg",
                    "fileName": "clipboard-\(stamp).jpg"
                ]
                DispatchQueue.main.async {
                    completion(result)
                }
            }
        }

        private static func downscaleImageIfNeeded(_ image: UIImage, maxDimension: CGFloat) -> UIImage {
            let size = image.size
            let longest = max(size.width, size.height)
            guard longest > maxDimension, longest > 0 else { return image }
            let scale = maxDimension / longest
            let newSize = CGSize(width: floor(size.width * scale), height: floor(size.height * scale))
            let format = UIGraphicsImageRendererFormat()
            format.scale = 1
            let renderer = UIGraphicsImageRenderer(size: newSize, format: format)
            return renderer.image { _ in
                image.draw(in: CGRect(origin: .zero, size: newSize))
            }
        }

        private func saveImageToPhotoLibrary(src: String, completion: @escaping (Bool) -> Void) {
            let trimmed = src.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty else {
                completion(false)
                return
            }

            // 1. Handle data:image/...;base64,... directly
            if trimmed.lowercased().hasPrefix("data:"),
               let commaIdx = trimmed.firstIndex(of: ",") {
                let b64 = String(trimmed[trimmed.index(after: commaIdx)...])
                guard let data = Data(base64Encoded: b64, options: .ignoreUnknownCharacters) else {
                    completion(false)
                    return
                }
                Self.writeImageDataToPhotos(data, completion: completion)
                return
            }

            // 2. Resolve relative URLs against current WebView URL and attach WKWebView cookies
            let base = parent.controller.currentURL ?? parent.initialURL
            guard let resolvedURL = URL(string: trimmed, relativeTo: base)?.absoluteURL else {
                completion(false)
                return
            }

            guard let webView = parent.controller.webView else {
                completion(false)
                return
            }
            let trustedHosts = parent.trustedHosts
            let allowSelfSigned = parent.trustSelfSignedTLS

            webView.configuration.websiteDataStore.httpCookieStore.getAllCookies { cookies in
                var request = URLRequest(url: resolvedURL)
                let matching = cookies.filter { cookie in
                    guard let host = resolvedURL.host?.lowercased() else { return false }
                    let domain = cookie.domain.lowercased().trimmingCharacters(in: CharacterSet(charactersIn: "."))
                    return host == domain || host.hasSuffix("." + domain)
                }
                if !matching.isEmpty {
                    let headers = HTTPCookie.requestHeaderFields(with: matching)
                    for (k, v) in headers {
                        request.setValue(v, forHTTPHeaderField: k)
                    }
                }

                let delegate = TrustedHostsSessionDelegate(
                    trustedHosts: trustedHosts,
                    trustSelfSigned: allowSelfSigned
                )
                let session = URLSession(configuration: .ephemeral, delegate: delegate, delegateQueue: nil)
                session.dataTask(with: request) { data, response, error in
                    session.finishTasksAndInvalidate()
                    guard error == nil,
                          let http = response as? HTTPURLResponse,
                          (200...299).contains(http.statusCode),
                          let data, !data.isEmpty else {
                        DispatchQueue.main.async { completion(false) }
                        return
                    }
                    Self.writeImageDataToPhotos(data, completion: completion)
                }.resume()
            }
        }

        private static func writeImageDataToPhotos(_ data: Data, completion: @escaping (Bool) -> Void) {
            PHPhotoLibrary.requestAuthorization(for: .addOnly) { status in
                guard status == .authorized || status == .limited else {
                    DispatchQueue.main.async { completion(false) }
                    return
                }
                PHPhotoLibrary.shared().performChanges({
                    let req = PHAssetCreationRequest.forAsset()
                    req.addResource(with: .photo, data: data, options: nil)
                }) { success, _ in
                    DispatchQueue.main.async { completion(success) }
                }
            }
        }

        // MARK: - WKNavigationDelegate
        func webView(_ webView: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
            DispatchQueue.main.async { [weak self] in
                self?.parent.controller.loadError = nil
            }
        }

        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            DispatchQueue.main.async { [weak self] in
                guard let self else { return }
                KeyboardAccessoryHelper.apply(to: webView, hide: self.parent.hideKeyboardAccessoryBar)
                self.parent.controller.loadError = nil
                self.parent.controller.hasRenderedFirstFrame = true
                self.parent.controller.flushPendingNavigationIfReady()
                self.parent.controller.syncNativeState(
                    notificationPermission: NotificationManager.shared.webPermissionString,
                    isForeground: true,
                    networkOnline: NetworkMonitor.shared.isOnline,
                    interfaceType: NetworkMonitor.shared.interfaceType
                )
                self.parent.controller.syncClipboardState()
                self.parent.onSyncAuth(webView)
                DispatchQueue.main.asyncAfter(deadline: .now() + 1.8) { [weak self, weak webView] in
                    guard let self, let webView else { return }
                    self.parent.onSyncAuth(webView)
                }
            }
        }

        func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
            handleLoadError(error)
        }

        func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
            handleLoadError(error)
        }

        private func handleLoadError(_ error: Error) {
            let nsErr = error as NSError
            if nsErr.domain == NSURLErrorDomain && nsErr.code == NSURLErrorCancelled {
                return
            }
            if nsErr.domain == "WebKitErrorDomain" && nsErr.code == 102 {
                return
            }
            DispatchQueue.main.async { [weak self] in
                self?.parent.controller.hasRenderedFirstFrame = true
                self?.parent.controller.loadError = nsErr.localizedDescription
            }
        }

        func webView(
            _ webView: WKWebView,
            decidePolicyFor navigationAction: WKNavigationAction,
            preferences: WKWebpagePreferences,
            decisionHandler: @escaping (WKNavigationActionPolicy, WKWebpagePreferences) -> Void
        ) {
            preferences.allowsContentJavaScript = true
            guard let url = navigationAction.request.url else {
                decisionHandler(.allow, preferences)
                return
            }

            if navigationAction.shouldPerformDownload {
                decisionHandler(.download, preferences)
                return
            }

            let scheme = (url.scheme ?? "").lowercased()
            if scheme == "about" || scheme == "blob" || scheme == "data" {
                decisionHandler(.allow, preferences)
                return
            }

            if scheme != "http" && scheme != "https" {
                UIApplication.shared.open(url)
                decisionHandler(.cancel, preferences)
                return
            }

            if navigationAction.targetFrame == nil {
                if isTrustedHost(url.host) {
                    webView.load(navigationAction.request)
                } else {
                    parent.onOpenExternalURL(url)
                }
                decisionHandler(.cancel, preferences)
                return
            }

            decisionHandler(.allow, preferences)
        }

        func webView(
            _ webView: WKWebView,
            decidePolicyFor navigationResponse: WKNavigationResponse,
            decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void
        ) {
            if !navigationResponse.canShowMIMEType {
                decisionHandler(.download)
                return
            }
            decisionHandler(.allow)
        }

        func webView(_ webView: WKWebView, navigationAction: WKNavigationAction, didBecome download: WKDownload) {
            download.delegate = self
        }

        func webView(_ webView: WKWebView, navigationResponse: WKNavigationResponse, didBecome download: WKDownload) {
            download.delegate = self
        }

        func webView(
            _ webView: WKWebView,
            didReceive challenge: URLAuthenticationChallenge,
            completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void
        ) {
            guard challenge.protectionSpace.authenticationMethod == NSURLAuthenticationMethodServerTrust,
                  parent.trustSelfSignedTLS,
                  isTrustedHost(challenge.protectionSpace.host),
                  let trust = challenge.protectionSpace.serverTrust else {
                completionHandler(.performDefaultHandling, nil)
                return
            }
            completionHandler(.useCredential, URLCredential(trust: trust))
        }

        func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
            DispatchQueue.main.async { [weak self] in
                self?.parent.controller.hasRenderedFirstFrame = false
                webView.reload()
            }
        }

        // MARK: - WKDownloadDelegate
        func download(
            _ download: WKDownload,
            decideDestinationUsing response: URLResponse,
            suggestedFilename: String,
            completionHandler: @escaping (URL?) -> Void
        ) {
            let safeName = suggestedFilename.isEmpty ? "astrorder-download" : suggestedFilename
            let dir = FileManager.default.temporaryDirectory
                .appendingPathComponent("astrorder-downloads", isDirectory: true)
            try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            let dest = dir.appendingPathComponent("\(UUID().uuidString.prefix(8))-\(safeName)")
            downloadDestinations[ObjectIdentifier(download)] = dest
            completionHandler(dest)
        }

        func downloadDidFinish(_ download: WKDownload) {
            let key = ObjectIdentifier(download)
            if let fileURL = downloadDestinations.removeValue(forKey: key) {
                DispatchQueue.main.async { [weak self] in
                    self?.parent.onFileDownloaded(fileURL)
                }
            }
        }

        func download(_ download: WKDownload, didFailWithError error: Error, resumeData: Data?) {
            downloadDestinations.removeValue(forKey: ObjectIdentifier(download))
        }

        // MARK: - WKUIDelegate
        func webView(
            _ webView: WKWebView,
            createWebViewWith configuration: WKWebViewConfiguration,
            for navigationAction: WKNavigationAction,
            windowFeatures: WKWindowFeatures
        ) -> WKWebView? {
            if let url = navigationAction.request.url {
                if isTrustedHost(url.host) {
                    webView.load(navigationAction.request)
                } else if let scheme = url.scheme?.lowercased(), scheme == "http" || scheme == "https" {
                    parent.onOpenExternalURL(url)
                } else {
                    UIApplication.shared.open(url)
                }
            }
            return nil
        }

        func webView(
            _ webView: WKWebView,
            requestMediaCapturePermissionFor origin: WKSecurityOrigin,
            initiatedByFrame frame: WKFrameInfo,
            type: WKMediaCaptureType,
            decisionHandler: @escaping (WKPermissionDecision) -> Void
        ) {
            if isTrustedHost(origin.host) {
                decisionHandler(.grant)
            } else {
                decisionHandler(.prompt)
            }
        }

        func webView(
            _ webView: WKWebView,
            runJavaScriptAlertPanelWithMessage message: String,
            initiatedByFrame frame: WKFrameInfo,
            completionHandler: @escaping () -> Void
        ) {
            guard let presenter = Self.topViewController() else {
                completionHandler()
                return
            }
            let alert = UIAlertController(title: "星序", message: message, preferredStyle: .alert)
            alert.addAction(UIAlertAction(title: "好", style: .default) { _ in completionHandler() })
            presenter.present(alert, animated: true)
        }

        func webView(
            _ webView: WKWebView,
            runJavaScriptConfirmPanelWithMessage message: String,
            initiatedByFrame frame: WKFrameInfo,
            completionHandler: @escaping (Bool) -> Void
        ) {
            guard let presenter = Self.topViewController() else {
                completionHandler(false)
                return
            }
            let alert = UIAlertController(title: "星序", message: message, preferredStyle: .alert)
            alert.addAction(UIAlertAction(title: "取消", style: .cancel) { _ in completionHandler(false) })
            alert.addAction(UIAlertAction(title: "确定", style: .default) { _ in completionHandler(true) })
            presenter.present(alert, animated: true)
        }

        func webView(
            _ webView: WKWebView,
            runJavaScriptTextInputPanelWithPrompt prompt: String,
            defaultText: String?,
            initiatedByFrame frame: WKFrameInfo,
            completionHandler: @escaping (String?) -> Void
        ) {
            guard let presenter = Self.topViewController() else {
                completionHandler(nil)
                return
            }
            let alert = UIAlertController(title: "星序", message: prompt, preferredStyle: .alert)
            alert.addTextField { tf in
                tf.text = defaultText
            }
            alert.addAction(UIAlertAction(title: "取消", style: .cancel) { _ in completionHandler(nil) })
            alert.addAction(UIAlertAction(title: "确定", style: .default) { _ in
                completionHandler(alert.textFields?.first?.text)
            })
            presenter.present(alert, animated: true)
        }

        private func isTrustedHost(_ candidate: String?) -> Bool {
            guard let host = candidate?.lowercased(), !host.isEmpty else {
                return false
            }
            return parent.trustedHosts.contains(host)
        }

        private static func topViewController() -> UIViewController? {
            let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
            let keyWindow = scenes
                .flatMap { $0.windows }
                .first(where: { $0.isKeyWindow }) ?? scenes.first?.windows.first
            var top = keyWindow?.rootViewController
            while let presented = top?.presentedViewController {
                top = presented
            }
            return top
        }
    }
}

private enum KeyboardAccessoryHelper {
    private static let subclassName = "AstrorderNoAccessoryWKContentView"
    private static var originalContentClass: AnyClass? = nil

    @MainActor
    static func apply(to webView: WKWebView, hide: Bool) {
        guard let targetView = webView.scrollView.subviews.first(where: {
            let name = String(cString: class_getName(type(of: $0)))
            return name.hasPrefix("WKContent") || name == subclassName
        }) else {
            return
        }
        let currentClass: AnyClass = type(of: targetView)
        let currentName = String(cString: class_getName(currentClass))

        if !hide {
            if currentName == subclassName, let orig = originalContentClass {
                object_setClass(targetView, orig)
            }
            return
        }

        if currentName == subclassName {
            return
        }

        if originalContentClass == nil {
            originalContentClass = currentClass
        }

        let subClass: AnyClass
        if let existing = NSClassFromString(subclassName) {
            subClass = existing
        } else {
            guard let allocated = objc_allocateClassPair(currentClass, subclassName, 0) else {
                return
            }
            let nilBlock: @convention(block) (AnyObject) -> AnyObject? = { _ in nil }
            let imp = imp_implementationWithBlock(nilBlock as Any)
            let selector = #selector(getter: UIResponder.inputAccessoryView)
            class_addMethod(allocated, selector, imp, "@@:")
            objc_registerClassPair(allocated)
            subClass = allocated
        }
        object_setClass(targetView, subClass)
    }
}

private final class SelfSignedDownloadDelegate: NSObject, URLSessionDelegate {
    let trustedHost: String?
    let trustSelfSigned: Bool

    init(trustedHost: String?, trustSelfSigned: Bool) {
        self.trustedHost = trustedHost
        self.trustSelfSigned = trustSelfSigned
    }

    func urlSession(
        _ session: URLSession,
        didReceive challenge: URLAuthenticationChallenge,
        completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void
    ) {
        guard challenge.protectionSpace.authenticationMethod == NSURLAuthenticationMethodServerTrust,
              trustSelfSigned,
              let trustedHost, !trustedHost.isEmpty,
              challenge.protectionSpace.host.lowercased() == trustedHost,
              let trust = challenge.protectionSpace.serverTrust else {
            completionHandler(.performDefaultHandling, nil)
            return
        }
        completionHandler(.useCredential, URLCredential(trust: trust))
    }
}

private final class WeakScriptMessageHandler: NSObject, WKScriptMessageHandler {
    private weak var target: WKScriptMessageHandler?

    init(target: WKScriptMessageHandler) {
        self.target = target
    }

    func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
        target?.userContentController(userContentController, didReceive: message)
    }
}

extension UIColor {
    convenience init?(astrorderHex raw: String) {
        let cleaned = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            .replacingOccurrences(of: "#", with: "")
        guard cleaned.count == 6 || cleaned.count == 3 else { return nil }
        let expanded: String
        if cleaned.count == 3 {
            expanded = cleaned.map { "\($0)\($0)" }.joined()
        } else {
            expanded = cleaned
        }
        var value: UInt64 = 0
        guard Scanner(string: expanded).scanHexInt64(&value) else { return nil }
        let r = CGFloat((value & 0xFF0000) >> 16) / 255.0
        let g = CGFloat((value & 0x00FF00) >> 8) / 255.0
        let b = CGFloat(value & 0x0000FF) / 255.0
        self.init(red: r, green: g, blue: b, alpha: 1.0)
    }
}
