import SwiftUI
import SafariServices
import UIKit

struct ContentView: View {
    @EnvironmentObject private var store: ServerConfigStore
    @StateObject private var webController = WebViewController()

    @State private var showSettingsSheet = false
    @State private var showQRScanner = false
    @State private var externalSafariURL: IdentifiableURL? = nil
    @State private var downloadedFileURL: IdentifiableURL? = nil
    @State private var activeLaunchURL: URL? = nil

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
                        webController.load(url: launchURL)
                    },
                    onReload: nil,
                    onGoHome: nil,
                    onClearCache: nil
                )
            }
        }
        .preferredColorScheme(resolvedColorScheme)
        .onChange(of: store.activeProfileID) { newID in
            if newID == nil {
                activeLaunchURL = nil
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
                if let result = store.upsertAndActivate(rawInput: payload) {
                    activeLaunchURL = result.launchURL
                    webController.load(url: result.launchURL)
                }
            }
        }
        .sheet(item: $externalSafariURL) { item in
            SafariSheetView(url: item.url)
                .ignoresSafeArea()
        }
        .sheet(item: $downloadedFileURL) { item in
            ActivityShareSheet(items: [item.url])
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
                        downloadedFileURL = IdentifiableURL(url: fileURL)
                    },
                    onAudioKeepAliveHint: { enabled in
                        if store.voiceBackgroundKeepAlive {
                            AudioSessionManager.shared.apply(keepAlive: enabled)
                        }
                    }
                )
                .ignoresSafeArea(.container, edges: [.top, .bottom, .leading, .trailing])

                // Subtle loading progress indicator at top edge
                if webController.isLoading && webController.estimatedProgress > 0 && webController.estimatedProgress < 0.99 {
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

    private func offlineOverlay(profile: ServerProfile, errorText: String) -> some View {
        ZStack {
            shellBackgroundColor.opacity(0.96).ignoresSafeArea()
            VStack(spacing: 18) {
                Image("BrandMark")
                    .resizable()
                    .scaledToFit()
                    .frame(width: 64, height: 64)
                    .opacity(0.9)

                Text("无法连接到星序服务端")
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
