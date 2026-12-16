import SwiftUI

@main
struct AstrorderApp: App {
    @StateObject private var serverStore = ServerConfigStore()
    @Environment(\.scenePhase) private var scenePhase

    init() {
        _ = NotificationManager.shared
        NetworkMonitor.shared.start()
    }

    var body: some Scene {
        WindowGroup {
            ContentView()
                .environmentObject(serverStore)
                .onAppear {
                    AudioSessionManager.shared.apply(keepAlive: serverStore.voiceBackgroundKeepAlive)
                    NotificationManager.shared.refreshStatus()
                }
                .onChange(of: scenePhase) { phase in
                    if phase == .active {
                        AudioSessionManager.shared.apply(keepAlive: serverStore.voiceBackgroundKeepAlive)
                        NotificationManager.shared.refreshStatus()
                    }
                }
        }
    }
}
