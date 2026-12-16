import SwiftUI
import SafariServices
import UIKit

struct ContentView: View {
    @EnvironmentObject private var store: ServerConfigStore
    @Environment(\.scenePhase) private var scenePhase
    @StateObject private var webController = WebViewController()
    @ObservedObject private var networkMonitor = NetworkMonitor.shared

    @State private var showSettingsSheet = false
    @State private var showQRScanner = false
    @State private var externalSafariURL: IdentifiableURL? = nil
    @State private var sharePayload: SharePayload? = nil
    @State private var activeLaunchURL: URL? = nil
    @State private var launchVeilDismissed = false

    var body: some View {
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
            if isActive {
                NotificationManager.shared.refreshStatus()
            }
            webController.syncNativeState(
                notificationPermission: NotificationManager.shared.webPermissionString,
                isForeground: isActive,
                networkOnline: networkMonitor.isOnline,
                interfaceType: networkMonitor.interfaceType
            )
        }
        .onChange(of: webController.hasRenderedFirstFrame) { rendered in
            if rendered {
                withAnimation(.easeOut(duration: 0.24)) {
                    launchVeilDismissed = true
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
                    webController.clearCache(includeCookiesAndStorage: resetAll) {
                        webController.reload()
                    }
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
                        webController.load(url: targetURL)
                        return
                    }
                }
                if let result = store.upsertAndActivate(rawInput: trimmed) {
                    activeLaunchURL = result.launchURL
                    webController.load(url: result.launchURL)
                }
            }
        }
        .sheet(item: $externalSafariURL) { item in
            SafariSheetView(url: item.url)
                .ignoresSafeArea()
        }
        .sheet(item: $sharePayload) { payload in
            ActivityShareSheet(items: payload.items)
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
        if let pending = NotificationManager.shared.consumePendingTargetPath() {
            webController.navigateToPath(pending)
        }

        networkMonitor.onNetworkChanged = { online, iface, recoveredFromOffline in
            webController.notifyNetworkChanged(online: online, interfaceType: iface)
            if recoveredFromOffline && webController.loadError != nil {
                webController.reload()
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
                    trustedHost: profile.host,
                    trustSelfSignedTLS: profile.trustSelfSignedTLS,
                    controller: webController,
                    onOpenSettings: { showSettingsSheet = true },
                    onRequestQRScan: { showQRScanner = true },
                    onOpenExternalURL: { extURL in
                        externalSafariURL = IdentifiableURL(url: extURL)
                    },
                    onFileDownloaded: { fileURL in
                        sharePayload = SharePayload(items: [fileURL])
                    },
                    onShareItems: { items in
                        sharePayload = SharePayload(items: items)
                    },
                    onAudioKeepAliveHint: { enabled in
                        if store.voiceBackgroundKeepAlive {
                            AudioSessionManager.shared.apply(keepAlive: enabled)
                        }
                    },
                    onIdleTimerChange: { disabled in
                        webController.setIdleTimerDisabled(disabled, appIsActive: scenePhase == .active)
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

                // Discreet double-tap trigger strictly inside top status-bar inset (never overlaps app header).
                if proxy.safeAreaInsets.top >= 36 {
                    Color.clear
                        .frame(height: 24)
                        .contentShape(Rectangle())
                        .onTapGesture(count: 2) {
                            let impact = UIImpactFeedbackGenerator(style: .light)
                            impact.impactOccurred()
                            showSettingsSheet = true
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
