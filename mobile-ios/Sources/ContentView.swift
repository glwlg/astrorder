import SwiftUI
import SafariServices
import UIKit
import WebKit

struct ContentView: View {
    @EnvironmentObject private var store: ServerConfigStore
    @Environment(\.scenePhase) private var scenePhase
    @StateObject private var webController = WebViewController()
    @ObservedObject private var networkMonitor = NetworkMonitor.shared
    @ObservedObject private var biometricLock = BiometricLockManager.shared

    @State private var showSettingsSheet = false
    @State private var showQRScanner = false
    @State private var externalSafariURL: IdentifiableURL? = nil
    @State private var previewFileURL: IdentifiableURL? = nil
    @State private var sharePayload: SharePayload? = nil
    @State private var activeLaunchURL: URL? = nil
    @State private var launchVeilDismissed = false
    @State private var networkBanner: NetworkBanner? = nil
    @State private var networkBannerTask: Task<Void, Never>? = nil
    @State private var backgroundedAt: Date? = nil
    @State private var isVoiceRecordingActive = false
    @State private var voiceRecordingTitle: String? = nil
    @State private var voiceRecordingSubtitle: String? = nil
    @State private var queuedIncomingActions: [DeepLinkRouter.RouteAction] = []

    var body: some View {
        ZStack {
            Group {
                if let activeProfile = store.activeProfile,
                   let targetURL = activeLaunchURL ?? store.entryURL(for: activeProfile) {
                    mainWebShell(profile: activeProfile, url: targetURL)
                } else {
                    ServerSetupView(
                        store: store,
                        isSheet: false,
                        currentURL: nil,
                        onConnect: { _, launchURL in
                            activeLaunchURL = launchURL
                            launchVeilDismissed = false
                            webController.hasRenderedFirstFrame = false
                            webController.load(url: launchURL)
                        },
                        onReload: nil,
                        onGoHome: nil,
                        onClearCache: nil
                    )
                }
            }

            // App Switcher privacy blur curtain (protects work chats/approvals when swiping up)
            if store.privacyBlurInSwitcher && scenePhase != .active && !biometricLock.isLocked {
                privacyBlurOverlay
                    .transition(.opacity)
            }

            // Optional Face ID / Touch ID / device passcode lock curtain
            if store.biometricLockEnabled && biometricLock.isLocked {
                biometricLockOverlay
                    .transition(.opacity)
            }
        }
        .preferredColorScheme(resolvedColorScheme)
        .onAppear {
            wireNativeDelegates()
        }
        .onChange(of: store.activeProfileID) { newID in
            if newID == nil {
                activeLaunchURL = nil
            }
        }
        .onChange(of: scenePhase) { phase in
            let isActive = (phase == .active)
            webController.syncIdleTimerForScene(active: isActive)
            if phase == .background {
                backgroundedAt = Date()
                if let profile = store.activeProfile, let webView = webController.webView {
                    syncAuthSnapshot(webView: webView, profile: profile)
                }
                if isVoiceRecordingActive {
                    let curPath = webController.currentURL?.path.lowercased() ?? ""
                    let titleHint = voiceRecordingTitle ?? ""
                    let targetPath = (curPath.contains("/meetings") || titleHint.contains("会议"))
                        ? "/mobile/meetings"
                        : "/mobile/noosphere/voice"
                    NotificationManager.shared.scheduleBackgroundRecordingReminder(
                        title: voiceRecordingTitle,
                        subtitle: voiceRecordingSubtitle,
                        targetPath: targetPath
                    )
                }
            } else if isActive {
                let bgSeconds = backgroundedAt.map { Int(Date().timeIntervalSince($0)) } ?? 0
                backgroundedAt = nil
                NotificationManager.shared.cancelBackgroundRecordingReminder()
                NotificationManager.shared.refreshStatus()
                webController.notifyForegroundResume(backgroundSeconds: bgSeconds)
            }
            webController.syncNativeState(
                notificationPermission: NotificationManager.shared.webPermissionString,
                isForeground: isActive,
                networkOnline: networkMonitor.isOnline,
                interfaceType: networkMonitor.interfaceType
            )
        }
        .onReceive(NotificationCenter.default.publisher(for: UIPasteboard.changedNotification)) { _ in
            if scenePhase == .active {
                webController.syncClipboardState()
            }
        }
        .onChange(of: webController.hasRenderedFirstFrame) { rendered in
            if rendered {
                withAnimation(.easeOut(duration: 0.24)) {
                    launchVeilDismissed = true
                }
                if !queuedIncomingActions.isEmpty {
                    let pending = queuedIncomingActions
                    queuedIncomingActions.removeAll()
                    Task {
                        try? await Task.sleep(nanoseconds: 450_000_000)
                        await MainActor.run {
                            for action in pending {
                                handleRouteAction(action)
                            }
                        }
                    }
                }
            }
        }
        .sheet(isPresented: $showSettingsSheet) {
            ServerSetupView(
                store: store,
                isSheet: true,
                currentURL: webController.currentURL,
                onConnect: { _, launchURL in
                    activeLaunchURL = launchURL
                    webController.load(url: launchURL)
                },
                onReload: {
                    webController.reload()
                },
                onGoHome: {
                    if let profile = store.activeProfile, let homeURL = store.entryURL(for: profile) {
                        activeLaunchURL = homeURL
                        webController.load(url: homeURL)
                    }
                },
                onClearCache: { resetAll in
                    if resetAll {
                        NativeAuthBridge.clear()
                    }
                    webController.clearCache(includeCookiesAndStorage: resetAll) {
                        webController.reload()
                    }
                },
                onSmartRouteChanged: {
                    evaluateSmartRoute(announceIfChanged: true)
                }
            )
        }
        .sheet(isPresented: $showQRScanner) {
            QRScannerSheet { payload in
                let trimmed = payload.trimmingCharacters(in: .whitespacesAndNewlines)
                if let comps = URLComponents(string: trimmed),
                   comps.path == "/auth/qr",
                   let activeProfile = store.activeProfile,
                   var target = URLComponents(string: activeProfile.baseURL) {
                    target.path = "/auth/qr"
                    target.query = comps.query
                    target.fragment = comps.fragment
                    if let targetURL = target.url {
                        let gen = UINotificationFeedbackGenerator()
                        gen.notificationOccurred(.success)
                        webController.load(url: targetURL)
                        return
                    }
                }
                if let result = store.upsertAndActivate(rawInput: trimmed) {
                    let gen = UINotificationFeedbackGenerator()
                    gen.notificationOccurred(.success)
                    activeLaunchURL = result.launchURL
                    webController.load(url: result.launchURL)
                }
            }
        }
        .sheet(item: $externalSafariURL) { item in
            SafariSheetView(url: item.url)
                .ignoresSafeArea()
        }
        .sheet(item: $previewFileURL) { item in
            QuickLookPreviewSheet(fileURL: item.url) {
                previewFileURL = nil
            }
            .ignoresSafeArea()
        }
        .sheet(item: $sharePayload) { payload in
            ActivityShareSheet(items: payload.items)
        }
    }

    private func handleRouteAction(_ action: DeepLinkRouter.RouteAction) {
        switch action {
        case .path(let path):
            webController.navigateToPath(path)
        case .scanQR:
            showQRScanner = true
        case .openSettings:
            showSettingsSheet = true
        case .incomingFile(let fileURL):
            if !webController.hasRenderedFirstFrame {
                queuedIncomingActions.append(.incomingFile(fileURL))
                return
            }
            handleIncomingSharedFile(fileURL)
        case .incomingShareText(let title, let text, let url):
            if !webController.hasRenderedFirstFrame {
                queuedIncomingActions.append(.incomingShareText(title: title, text: text, url: url))
                return
            }
            handleIncomingSharedText(title: title, text: text, url: url)
        }
    }

    private func resolveCurrentOriginForUpload() -> URL? {
        if let cur = webController.currentURL, let origin = SmartRouteManager.originString(of: cur), let u = URL(string: origin) {
            return u
        }
        if let active = store.activeProfile {
            return URL(string: SmartRouteManager.shared.activeOriginURL ?? active.baseURL)
        }
        return nil
    }

    private func handleIncomingSharedFile(_ fileURL: URL) {
        guard let profile = store.activeProfile, let originURL = resolveCurrentOriginForUpload() else {
            showTransientCapsule(text: "请先连接星序服务器后再转发文件", icon: "exclamationmark.triangle", positive: false)
            return
        }
        showTransientCapsule(text: "正在转发文件到星序…", icon: "square.and.arrow.up", positive: true, durationNs: 10_000_000_000)
        ShareIngestClient.ingestFile(
            fileURL: fileURL,
            baseOriginURL: originURL,
            trustedHosts: profile.trustedHosts,
            trustSelfSignedTLS: profile.trustSelfSignedTLS,
            webView: webController.webView
        ) { result in
            if result.ok {
                let gen = UINotificationFeedbackGenerator()
                gen.notificationOccurred(.success)
                showTransientCapsule(text: "已送入星序转发框", icon: "checkmark.circle.fill", positive: true)
                webController.dispatchShareInboxReceived(itemJSON: result.itemJSON)
            } else {
                let gen = UINotificationFeedbackGenerator()
                gen.notificationOccurred(.error)
                showTransientCapsule(text: result.errorMessage ?? "文件转发失败", icon: "exclamationmark.triangle", positive: false, durationNs: 3_500_000_000)
            }
        }
    }

    private func handleIncomingSharedText(title: String?, text: String?, url: String?) {
        guard let profile = store.activeProfile, let originURL = resolveCurrentOriginForUpload() else {
            showTransientCapsule(text: "请先连接星序服务器后再转发内容", icon: "exclamationmark.triangle", positive: false)
            return
        }
        showTransientCapsule(text: "正在转发内容到星序…", icon: "square.and.arrow.up", positive: true, durationNs: 8_000_000_000)
        ShareIngestClient.ingestText(
            title: title,
            text: text,
            url: url,
            baseOriginURL: originURL,
            trustedHosts: profile.trustedHosts,
            trustSelfSignedTLS: profile.trustSelfSignedTLS,
            webView: webController.webView
        ) { result in
            if result.ok {
                let gen = UINotificationFeedbackGenerator()
                gen.notificationOccurred(.success)
                showTransientCapsule(text: "已送入星序转发框", icon: "checkmark.circle.fill", positive: true)
                webController.dispatchShareInboxReceived(itemJSON: result.itemJSON)
            } else {
                let gen = UINotificationFeedbackGenerator()
                gen.notificationOccurred(.error)
                showTransientCapsule(text: result.errorMessage ?? "转发失败", icon: "exclamationmark.triangle", positive: false, durationNs: 3_500_000_000)
            }
        }
    }

    private func evaluateSmartRoute(announceIfChanged: Bool) {
        guard let profile = store.activeProfile,
              let lan = profile.lanURL, !lan.isEmpty,
              !isVoiceRecordingActive else {
            return
        }
        SmartRouteManager.shared.resolveOrigin(for: profile, interfaceType: networkMonitor.interfaceType) { chosenOrigin, usingLAN in
            let currentOrigin = SmartRouteManager.originString(of: webController.currentURL)
            guard currentOrigin?.caseInsensitiveCompare(chosenOrigin) != .orderedSame else {
                return
            }
            if let swapped = SmartRouteManager.swapOrigin(
                of: webController.currentURL,
                to: chosenOrigin,
                defaultToMobile: store.openMobileEntryByDefault
            ) {
                activeLaunchURL = swapped
                webController.load(url: swapped)
                if announceIfChanged {
                    showTransientCapsule(
                        text: usingLAN ? "已切换至局域网极速直连" : "已切换至公网穿透通道",
                        icon: usingLAN ? "bolt.horizontal.fill" : "globe",
                        positive: true
                    )
                }
            }
        }
    }

    private func showTransientCapsule(text: String, icon: String, positive: Bool, durationNs: UInt64 = 2_400_000_000) {
        networkBannerTask?.cancel()
        withAnimation(.spring(response: 0.3, dampingFraction: 0.85)) {
            networkBanner = NetworkBanner(text: text, icon: icon, isOnline: positive)
        }
        networkBannerTask = Task {
            try? await Task.sleep(nanoseconds: durationNs)
            if !Task.isCancelled {
                await MainActor.run {
                    withAnimation(.easeOut(duration: 0.25)) {
                        if networkBanner?.text == text {
                            networkBanner = nil
                        }
                    }
                }
            }
        }
    }

    private func wireNativeDelegates() {
        NotificationManager.shared.onStatusChanged = { perm in
            webController.syncNativeState(
                notificationPermission: perm,
                isForeground: scenePhase == .active,
                networkOnline: networkMonitor.isOnline,
                interfaceType: networkMonitor.interfaceType
            )
        }
        NotificationManager.shared.onOpenTargetPath = { path in
            webController.navigateToPath(path)
        }
        NotificationManager.shared.onInlineApprovalCompleted = { _, _ in
            webController.notifyForegroundResume(backgroundSeconds: 10)
        }
        if let pending = NotificationManager.shared.consumePendingTargetPath() {
            webController.navigateToPath(pending)
        }

        AudioSessionManager.shared.onRemoteMediaCommand = { action in
            webController.dispatchMediaCommand(action)
        }

        DeepLinkRouter.shared.onRouteAction = { action in
            handleRouteAction(action)
        }
        if let pendingAction = DeepLinkRouter.shared.consumePendingAction() {
            handleRouteAction(pendingAction)
        }

        networkMonitor.onNetworkChanged = { online, iface, recoveredFromOffline in
            webController.notifyNetworkChanged(online: online, interfaceType: iface)
            showNetworkStatusBanner(online: online, interfaceType: iface, recovered: recoveredFromOffline)
            if online {
                evaluateSmartRoute(announceIfChanged: true)
            }
            if recoveredFromOffline && webController.loadError != nil {
                webController.reload()
            }
        }

        // Initial fast LAN probe on launch when connected to Wi-Fi
        evaluateSmartRoute(announceIfChanged: false)
    }

    private func showNetworkStatusBanner(online: Bool, interfaceType: String, recovered: Bool) {
        networkBannerTask?.cancel()
        if !online {
            withAnimation(.spring(response: 0.3, dampingFraction: 0.85)) {
                networkBanner = NetworkBanner(
                    text: "网络已断开 · 等待恢复",
                    icon: "wifi.slash",
                    isOnline: false
                )
            }
            return
        }

        let label: String
        switch interfaceType {
        case "wifi": label = "Wi-Fi"
        case "cellular": label = "蜂窝网络"
        case "wired": label = "有线网络"
        default: label = "网络"
        }
        let msg = recovered ? "已恢复 \(label) · 正在同步" : "已切换至 \(label)"
        withAnimation(.spring(response: 0.3, dampingFraction: 0.85)) {
            networkBanner = NetworkBanner(
                text: msg,
                icon: interfaceType == "cellular" ? "antenna.radiowaves.left.and.right" : "wifi",
                isOnline: true
            )
        }
        networkBannerTask = Task {
            try? await Task.sleep(nanoseconds: 2_300_000_000)
            if !Task.isCancelled {
                await MainActor.run {
                    withAnimation(.easeOut(duration: 0.25)) {
                        if networkBanner?.isOnline == true {
                            networkBanner = nil
                        }
                    }
                }
            }
        }
    }

    private func mainWebShell(profile: ServerProfile, url: URL) -> some View {
        GeometryReader { proxy in
            ZStack(alignment: .top) {
                shellBackgroundColor
                    .ignoresSafeArea()

                WebViewContainer(
                    initialURL: url,
                    trustedHosts: profile.trustedHosts,
                    trustSelfSignedTLS: profile.trustSelfSignedTLS,
                    hideKeyboardAccessoryBar: store.hideKeyboardAccessoryBar,
                    controller: webController,
                    onOpenSettings: { showSettingsSheet = true },
                    onRequestQRScan: { showQRScanner = true },
                    onOpenExternalURL: { extURL in
                        externalSafariURL = IdentifiableURL(url: extURL)
                    },
                    onFileDownloaded: { fileURL in
                        previewFileURL = IdentifiableURL(url: fileURL)
                    },
                    onShareItems: { items in
                        sharePayload = SharePayload(items: items)
                    },
                    onAudioKeepAliveHint: { enabled, title, subtitle, paused in
                        isVoiceRecordingActive = enabled
                        voiceRecordingTitle = enabled ? title : nil
                        voiceRecordingSubtitle = enabled ? subtitle : nil
                        if !enabled {
                            NotificationManager.shared.cancelBackgroundRecordingReminder()
                        }
                        AudioSessionManager.shared.setVoiceFeatureActive(
                            enabled,
                            title: title,
                            subtitle: subtitle,
                            paused: paused
                        )
                    },
                    onIdleTimerChange: { disabled in
                        webController.setIdleTimerDisabled(disabled, appIsActive: scenePhase == .active)
                    },
                    onSyncAuth: { webView in
                        syncAuthSnapshot(webView: webView, profile: profile)
                    }
                )
                .ignoresSafeArea(.container, edges: [.top, .bottom, .leading, .trailing])

                // Smooth native launch veil eliminates any WebView cold-boot white flash.
                if !launchVeilDismissed && webController.loadError == nil {
                    launchVeilOverlay
                        .transition(.opacity)
                        .task {
                            try? await Task.sleep(nanoseconds: 3_500_000_000)
                            if !launchVeilDismissed {
                                withAnimation(.easeOut(duration: 0.25)) {
                                    launchVeilDismissed = true
                                }
                            }
                        }
                }

                // Subtle loading progress indicator at top edge
                if launchVeilDismissed && webController.isLoading && webController.estimatedProgress > 0 && webController.estimatedProgress < 0.99 {
                    ProgressView(value: webController.estimatedProgress)
                        .progressViewStyle(.linear)
                        .tint(.accentColor)
                        .padding(.top, max(proxy.safeAreaInsets.top - 2, 0))
                        .allowsHitTesting(false)
                }

                // Native floating glass capsule for Wi-Fi / 5G transitions & offline alerts
                if let banner = networkBanner, launchVeilDismissed, webController.loadError == nil {
                    HStack(spacing: 7) {
                        Image(systemName: banner.icon)
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(banner.isOnline ? Color.green : Color.orange)
                        Text(banner.text)
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.primary)
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 8)
                    .background(.ultraThinMaterial, in: Capsule())
                    .overlay(
                        Capsule()
                            .strokeBorder(Color.primary.opacity(0.08), lineWidth: 0.5)
                    )
                    .shadow(color: Color.black.opacity(0.14), radius: 10, y: 4)
                    .padding(.top, max(proxy.safeAreaInsets.top + 8, 16))
                    .transition(.move(edge: .top).combined(with: .opacity))
                    .allowsHitTesting(false)
                }

                // Native status-bar tap zone: single tap smoothly scrolls to top, double tap opens Settings.
                if proxy.safeAreaInsets.top >= 36 {
                    Color.clear
                        .frame(height: 24)
                        .contentShape(Rectangle())
                        .onTapGesture(count: 2) {
                            let impact = UIImpactFeedbackGenerator(style: .light)
                            impact.impactOccurred()
                            showSettingsSheet = true
                        }
                        .onTapGesture(count: 1) {
                            let gen = UISelectionFeedbackGenerator()
                            gen.selectionChanged()
                            webController.scrollToTop()
                        }
                        .ignoresSafeArea(edges: .top)
                }

                // Offline / unreachable recovery overlay
                if let errorText = webController.loadError {
                    offlineOverlay(profile: profile, errorText: errorText)
                }
            }
        }
    }

    private var launchVeilOverlay: some View {
        ZStack {
            Color("LaunchBackground").ignoresSafeArea()
            VStack(spacing: 14) {
                Image("BrandMark")
                    .resizable()
                    .scaledToFit()
                    .frame(width: 68, height: 68)
                    .shadow(color: Color.accentColor.opacity(0.28), radius: 18, y: 6)
                Text("星序")
                    .font(.headline.weight(.semibold))
                    .foregroundStyle(.primary.opacity(0.86))
                ProgressView()
                    .controlSize(.small)
                    .padding(.top, 2)
            }
        }
        .allowsHitTesting(false)
    }

    private var privacyBlurOverlay: some View {
        ZStack {
            Rectangle()
                .fill(.ultraThinMaterial)
                .ignoresSafeArea()
            VStack(spacing: 12) {
                Image("BrandMark")
                    .resizable()
                    .scaledToFit()
                    .frame(width: 60, height: 60)
                    .opacity(0.92)
                Text("星序隐私保护中")
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(.secondary)
            }
        }
    }

    private var biometricLockOverlay: some View {
        ZStack {
            Rectangle()
                .fill(.ultraThinMaterial)
                .ignoresSafeArea()

            VStack(spacing: 20) {
                Image("BrandMark")
                    .resizable()
                    .scaledToFit()
                    .frame(width: 72, height: 72)
                    .shadow(color: Color.accentColor.opacity(0.28), radius: 16, y: 6)

                VStack(spacing: 6) {
                    Text("星序已锁定")
                        .font(.title3.weight(.semibold))
                    Text("使用\(biometricLock.biometricDisplayName)解锁以继续访问会话与审批")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                }

                if let err = biometricLock.lastError {
                    Text(err)
                        .font(.caption)
                        .foregroundStyle(.orange)
                        .multilineTextAlignment(.center)
                        .padding(.horizontal, 28)
                }

                Button {
                    biometricLock.authenticate()
                } label: {
                    Label(
                        biometricLock.isAuthenticating ? "正在验证..." : "使用\(biometricLock.biometricDisplayName)解锁",
                        systemImage: biometricLock.biometricSystemImage
                    )
                    .frame(minWidth: 210)
                }
                .buttonStyle(.borderedProminent)
                .controlSize(.large)
                .disabled(biometricLock.isAuthenticating)
            }
            .padding(28)
        }
    }

    private func offlineOverlay(profile: ServerProfile, errorText: String) -> some View {
        ZStack {
            shellBackgroundColor.opacity(0.96).ignoresSafeArea()
            VStack(spacing: 18) {
                Image("BrandMark")
                    .resizable()
                    .scaledToFit()
                    .frame(width: 64, height: 64)
                    .opacity(0.9)

                Text(networkMonitor.isOnline ? "无法连接到星序服务端" : "当前网络已断开")
                    .font(.title3.weight(.semibold))

                Text(profile.baseURL)
                    .font(.footnote.monospaced())
                    .foregroundStyle(.secondary)

                Text(errorText)
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, 24)

                VStack(spacing: 10) {
                    Button {
                        webController.reload()
                    } label: {
                        Label("重新连接", systemImage: "arrow.clockwise")
                            .frame(maxWidth: 240)
                    }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.large)

                    Button {
                        showSettingsSheet = true
                    } label: {
                        Label("切换服务器 / 扫码设置", systemImage: "gearshape")
                            .frame(maxWidth: 240)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.large)
                }
                .padding(.top, 6)

                Text("如果使用自签名 HTTPS 证书，请在设置中开启「信任自签名 HTTPS 证书」；如果连接局域网 IP，请确认手机与电脑在同一 Wi-Fi 或已连通组网。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, 30)
                    .padding(.top, 4)
            }
            .padding(24)
        }
    }

    private func syncAuthSnapshot(webView: WKWebView, profile: ServerProfile) {
        let origin = SmartRouteManager.originString(of: webView.url)
            ?? SmartRouteManager.shared.activeOriginURL
            ?? profile.baseURL
        NativeAuthBridge.syncFromWebView(webView, profile: profile, activeOrigin: origin)
    }

    private var shellBackgroundColor: Color {
        if let hex = webController.pageThemeHex, let uiColor = UIColor(astrorderHex: hex) {
            return Color(uiColor)
        }
        return Color("LaunchBackground")
    }

    private var resolvedColorScheme: ColorScheme? {
        guard let raw = webController.pageColorScheme?.lowercased() else { return nil }
        if raw.contains("dark") { return .dark }
        if raw.contains("light") { return .light }
        return nil
    }
}

private struct IdentifiableURL: Identifiable {
    let id = UUID()
    let url: URL
}

private struct SharePayload: Identifiable {
    let id = UUID()
    let items: [Any]
}

private struct NetworkBanner: Equatable {
    let text: String
    let icon: String
    let isOnline: Bool
}

private struct SafariSheetView: UIViewControllerRepresentable {
    let url: URL

    func makeUIViewController(context: Context) -> SFSafariViewController {
        let vc = SFSafariViewController(url: url)
        vc.dismissButtonStyle = .close
        return vc
    }

    func updateUIViewController(_ uiViewController: SFSafariViewController, context: Context) {}
}

private struct ActivityShareSheet: UIViewControllerRepresentable {
    let items: [Any]

    func makeUIViewController(context: Context) -> UIActivityViewController {
        UIActivityViewController(activityItems: items, applicationActivities: nil)
    }

    func updateUIViewController(_ uiViewController: UIActivityViewController, context: Context) {}
}
