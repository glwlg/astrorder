import Foundation
import UIKit

/// Requests a short (~25-30s) iOS background execution window when switching apps so active
/// uploads, SSE streams, and imminent Agent replies/approvals stay alive and can trigger
/// local iOS notifications instead of immediately freezing.
@MainActor
final class BackgroundTaskManager {
    static let shared = BackgroundTaskManager()

    private var taskID: UIBackgroundTaskIdentifier = .invalid

    private init() {}

    func beginShortKeepAlive() {
        endIfNeeded()
        let newID = UIApplication.shared.beginBackgroundTask(withName: "dev.astrorder.background-keepalive") { [weak self] in
            Task { @MainActor [weak self] in
                self?.endIfNeeded()
            }
        }
        taskID = newID
    }

    func endIfNeeded() {
        guard taskID != .invalid else { return }
        let current = taskID
        taskID = .invalid
        UIApplication.shared.endBackgroundTask(current)
    }
}
