import SwiftUI
import UIKit

final class AstrorderSceneDelegate: NSObject, UIWindowSceneDelegate {
    func scene(
        _ scene: UIScene,
        willConnectTo session: UISceneSession,
        options connectionOptions: UIScene.ConnectionOptions
    ) {
        if let shortcutItem = connectionOptions.shortcutItem {
            Task { @MainActor in
                DeepLinkRouter.shared.handleShortcutItem(shortcutItem)
            }
        }
        if !connectionOptions.urlContexts.isEmpty {
            let urls = connectionOptions.urlContexts.map(\.url)
            Task { @MainActor in
                for url in urls {
                    DeepLinkRouter.shared.handleURL(url)
                }
            }
        }
    }

    func scene(_ scene: UIScene, openURLContexts URLContexts: Set<UIOpenURLContext>) {
        let urls = URLContexts.map(\.url)
        Task { @MainActor in
            for url in urls {
                DeepLinkRouter.shared.handleURL(url)
            }
        }
    }

    func windowScene(
        _ windowScene: UIWindowScene,
        performActionFor shortcutItem: UIApplicationShortcutItem,
        completionHandler: @escaping (Bool) -> Void
    ) {
        Task { @MainActor in
            let handled = DeepLinkRouter.shared.handleShortcutItem(shortcutItem)
            completionHandler(handled)
        }
    }
}

final class AstrorderAppDelegate: NSObject, UIApplicationDelegate {
    func application(
        _ application: UIApplication,
        configurationForConnecting connectingSceneSession: UISceneSession,
        options: UIScene.ConnectionOptions
    ) -> UISceneConfiguration {
        let config = UISceneConfiguration(name: nil, sessionRole: connectingSceneSession.role)
        config.delegateClass = AstrorderSceneDelegate.self
        return config
    }

    func application(
        _ app: UIApplication,
        open url: URL,
        options: [UIApplication.OpenURLOptionsKey: Any] = [:]
    ) -> Bool {
        Task { @MainActor in
            DeepLinkRouter.shared.handleURL(url)
        }
        return true
    }
}

@main
struct AstrorderApp: App {
    @UIApplicationDelegateAdaptor(AstrorderAppDelegate.self) private var appDelegate
    @StateObject private var serverStore = ServerConfigStore()
    @Environment(\.scenePhase) private var scenePhase

    init() {
        _ = NotificationManager.shared
        NetworkMonitor.shared.start()
        AstrorderShortcutsProvider.updateAppShortcutParameters()
    }

    var body: some Scene {
        WindowGroup {
            ContentView()
                .environmentObject(serverStore)
                .onOpenURL { url in
                    DeepLinkRouter.shared.handleURL(url)
                }
                .onAppear {
                    AudioSessionManager.shared.setKeepAlivePreference(serverStore.voiceBackgroundKeepAlive)
                    NotificationManager.shared.refreshStatus()
                    BiometricLockManager.shared.prepareOnLaunch(enabled: serverStore.biometricLockEnabled)
                }
                .onChange(of: serverStore.voiceBackgroundKeepAlive) { enabled in
                    AudioSessionManager.shared.setKeepAlivePreference(enabled)
                }
                .onChange(of: scenePhase) { phase in
                    switch phase {
                    case .active:
                        BackgroundTaskManager.shared.endIfNeeded()
                        NotificationManager.shared.refreshStatus()
                        BiometricLockManager.shared.handleSceneActive(enabled: serverStore.biometricLockEnabled)
                    case .background:
                        BackgroundTaskManager.shared.beginShortKeepAlive()
                        BiometricLockManager.shared.handleSceneBackground(enabled: serverStore.biometricLockEnabled)
                    default:
                        break
                    }
                }
        }
    }
}
