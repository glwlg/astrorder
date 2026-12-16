import SwiftUI
import UIKit
import WebKit
import Combine

@MainActor
final class WebViewController: ObservableObject {
    weak var webView: WKWebView?

    @Published var isLoading: Bool = false
    @Published var estimatedProgress: Double = 0
    @Published var loadError: String? = nil
    @Published var currentURL: URL? = nil
    @Published var pageThemeHex: String? = nil
    @Published var pageColorScheme: String? = nil

    private var lastRequestedURL: URL?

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
    let trustedHost: String?
    let trustSelfSignedTLS: Bool
    @ObservedObject var controller: WebViewController
    let onOpenSettings: () -> Void
    let onRequestQRScan: () -> Void
    let onOpenExternalURL: (URL) -> Void
    let onFileDownloaded: (URL) -> Void
    let onAudioKeepAliveHint: (Bool) -> Void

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

        let bridgeScript = WKUserScript(
            source: Self.bridgeJavaScript(version: appVersion),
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
        webView.scrollView.contentInsetAdjustmentBehavior = .never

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
        if let hex = controller.pageThemeHex, let color = UIColor(astrorderHex: hex) {
            webView.backgroundColor = color
            webView.scrollView.backgroundColor = color
        }
    }

    static func dismantleUIView(_ uiView: WKWebView, coordinator: Coordinator) {
        coordinator.unbindObservers()
        uiView.configuration.userContentController.removeScriptMessageHandler(forName: "astrorderIOS")
    }

    private static func bridgeJavaScript(version: String) -> String {
        """
        (function() {
          if (window.astrorderIOS) return;
          function post(payload) {
            try {
              window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.astrorderIOS &&
                window.webkit.messageHandlers.astrorderIOS.postMessage(payload);
            } catch (_) {}
          }
          window.astrorderIOS = Object.freeze({
            version: "\(version)",
            isNativeShell: true,
            openSettings: function() { post({ type: "openSettings" }); },
            scanQR: function() { post({ type: "scanQR" }); },
            setAudioKeepAlive: function(enabled) { post({ type: "audioKeepAlive", enabled: Boolean(enabled) }); },
            haptic: function(style) { post({ type: "haptic", style: String(style || "light") }); }
          });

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

          var lastSent = "";
          function syncTheme() {
            var color = resolveThemeMeta();
            var scheme = "";
            try {
              var root = document.documentElement;
              var attrTheme = (root.getAttribute("data-mantine-color-scheme") || root.getAttribute("data-theme") || "").toLowerCase();
              var styleScheme = (root.style && root.style.colorScheme || "").toLowerCase();
              scheme = attrTheme || styleScheme;
            } catch (_) {}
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
                obs.observe(document.documentElement, { attributes: true, attributeFilter: ["style", "data-mantine-color-scheme", "data-theme", "class"] });
              }
            } catch (_) {}
          }

          if (document.readyState === "loading") {
            document.addEventListener("DOMContentLoaded", attachObserver, { once: true });
          } else {
            attachObserver();
          }
          window.addEventListener("load", syncTheme);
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
            let impact = UIImpactFeedbackGenerator(style: .medium)
            impact.impactOccurred()
            parent.onOpenSettings()
        }

        // MARK: - WKScriptMessageHandler
        func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
            guard message.name == "astrorderIOS",
                  let body = message.body as? [String: Any],
                  let type = body["type"] as? String else {
                return
            }

            DispatchQueue.main.async { [weak self] in
                guard let self else { return }
                switch type {
                case "openSettings":
                    self.parent.onOpenSettings()
                case "scanQR":
                    self.parent.onRequestQRScan()
                case "audioKeepAlive":
                    let enabled = body["enabled"] as? Bool ?? true
                    self.parent.onAudioKeepAliveHint(enabled)
                case "haptic":
                    let style = (body["style"] as? String ?? "light").lowercased()
                    let generator: UIImpactFeedbackGenerator
                    switch style {
                    case "heavy": generator = UIImpactFeedbackGenerator(style: .heavy)
                    case "medium": generator = UIImpactFeedbackGenerator(style: .medium)
                    default: generator = UIImpactFeedbackGenerator(style: .light)
                    }
                    generator.impactOccurred()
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

        // MARK: - WKNavigationDelegate
        func webView(_ webView: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
            DispatchQueue.main.async { [weak self] in
                self?.parent.controller.loadError = nil
            }
        }

        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            DispatchQueue.main.async { [weak self] in
                self?.parent.controller.loadError = nil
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
            // Ignore benign cancellations and frame-load-interrupted (download handoff).
            if nsErr.domain == NSURLErrorDomain && nsErr.code == NSURLErrorCancelled {
                return
            }
            if nsErr.domain == "WebKitErrorDomain" && nsErr.code == 102 {
                return
            }
            DispatchQueue.main.async { [weak self] in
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

            // Open external links clicked by user in native SFSafariViewController when targeting a new window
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
            webView.reload()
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
            guard let trusted = parent.trustedHost?.lowercased(), !trusted.isEmpty,
                  let host = candidate?.lowercased(), !host.isEmpty else {
                return false
            }
            return host == trusted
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
