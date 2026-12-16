import Foundation
import UIKit
import UserNotifications
import Combine

/// Handles local iOS notifications, App Icon badges, and notification-tap deep linking
/// without requiring any paid APNs entitlement (100% compatible with free Sideloadly signing).
@MainActor
final class NotificationManager: NSObject, ObservableObject, UNUserNotificationCenterDelegate {
    static let shared = NotificationManager()

    @Published private(set) var authorizationStatus: UNAuthorizationStatus = .notDetermined
    @Published var pendingTargetPath: String? = nil

    var onStatusChanged: ((String) -> Void)?
    var onOpenTargetPath: ((String) -> Void)?

    private override init() {
        super.init()
        UNUserNotificationCenter.current().delegate = self
        refreshStatus()
    }

    var webPermissionString: String {
        Self.mapStatus(authorizationStatus)
    }

    static func mapStatus(_ status: UNAuthorizationStatus) -> String {
        switch status {
        case .authorized, .provisional, .ephemeral:
            return "granted"
        case .denied:
            return "denied"
        case .notDetermined:
            return "default"
        @unknown default:
            return "default"
        }
    }

    func refreshStatus(completion: ((String) -> Void)? = nil) {
        UNUserNotificationCenter.current().getNotificationSettings { [weak self] settings in
            let status = settings.authorizationStatus
            let mapped = Self.mapStatus(status)
            Task { @MainActor [weak self] in
                guard let self else {
                    completion?(mapped)
                    return
                }
                self.authorizationStatus = status
                self.onStatusChanged?(mapped)
                completion?(mapped)
            }
        }
    }

    func requestPermission(completion: @escaping (String) -> Void) {
        UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .badge, .sound]) { [weak self] _, _ in
            Task { @MainActor [weak self] in
                self?.refreshStatus(completion: completion)
            }
        }
    }

    func scheduleNotification(
        id: String,
        title: String,
        body: String,
        targetPath: String?,
        forceForeground: Bool,
        completion: @escaping (Bool) -> Void
    ) {
        let content = UNMutableNotificationContent()
        content.title = title.isEmpty ? "星序" : title
        content.body = body
        content.sound = .default
        content.interruptionLevel = .active

        var info: [AnyHashable: Any] = ["forceForeground": forceForeground]
        if let targetPath, !targetPath.isEmpty {
            info["targetPath"] = targetPath
        }
        content.userInfo = info

        let identifier = id.isEmpty ? "astrorder-\(UUID().uuidString)" : id
        let request = UNNotificationRequest(identifier: identifier, content: content, trigger: nil)
        UNUserNotificationCenter.current().add(request) { error in
            DispatchQueue.main.async {
                completion(error == nil)
            }
        }
    }

    func setBadgeCount(_ count: Int) {
        let clamped = max(0, count)
        UNUserNotificationCenter.current().setBadgeCount(clamped) { _ in }
    }

    func consumePendingTargetPath() -> String? {
        let path = pendingTargetPath
        pendingTargetPath = nil
        return path
    }

    // MARK: - UNUserNotificationCenterDelegate
    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification,
        withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void
    ) {
        let force = notification.request.content.userInfo["forceForeground"] as? Bool ?? false
        if force {
            completionHandler([.banner, .sound, .list])
        } else {
            // Keep foreground uncluttered while still recording in Notification Center
            completionHandler([.list])
        }
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse,
        withCompletionHandler completionHandler: @escaping () -> Void
    ) {
        let targetPath = response.notification.request.content.userInfo["targetPath"] as? String
        Task { @MainActor [weak self] in
            if let path = targetPath, !path.isEmpty {
                if let handler = self?.onOpenTargetPath {
                    handler(path)
                } else {
                    self?.pendingTargetPath = path
                }
            }
            completionHandler()
        }
    }
}
