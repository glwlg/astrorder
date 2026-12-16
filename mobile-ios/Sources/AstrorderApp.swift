import SwiftUI

@main
struct AstrorderApp: App {
    @StateObject private var serverStore = ServerConfigStore()
    @Environment(\.scenePhase) private var scenePhase

    var body: some Scene {
        WindowGroup {
            ContentView()
                .environmentObject(serverStore)
                .onAppear {
                    AudioSessionManager.shared.apply(keepAlive: serverStore.voiceBackgroundKeepAlive)
                }
                .onChange(of: scenePhase) { phase in
                    if phase == .active {
                        AudioSessionManager.shared.apply(keepAlive: serverStore.voiceBackgroundKeepAlive)
                    }
                }
        }
    }
}
