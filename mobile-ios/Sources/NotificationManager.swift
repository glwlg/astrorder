import Foundation
import UIKit
import UserNotifications
import Combine

struct ApprovalNotificationMeta {
    let agentId: String
    let sessionId: String
    let targetId: String
}

/// Handles local iOS notifications, App Icon badges, inline banner Approve/Reject actions,
/// background recording reminders, and notification-tap deep linking without requiring any
/// paid APNs entitlement (100% compatible with free Sideloadly signing).
@MainActor
final class NotificationManager: NSObject, ObservableObject, UNUserNotificationCenterDelegate {
    static let shared = NotificationManager()

    static let approvalCategoryId = "ASTRORDER_APPROVAL"
    static let approveActionId = "APPROVE_ACTION"
    static let rejectActionId = "REJECT_ACTION"
    static let bgRecordingNotificationId = "astrorder-bg-recording"

    @Published private(set) var authorizationStatus: UNAuthorizationStatus = .notDetermined
    @Published var pendingTargetPath: String? = nil

    var onStatusChanged: ((String) -> Void)?
    var onOpenTargetPath: ((String) -> Void)?
    var onInlineApprovalCompleted: ((String, String) -> Void)?

    private var lastBadgeCount: Int = 0

    private override init() {
        super.init()
        UNUserNotificationCenter.current().delegate = self
        registerCategories()
        refreshStatus()
    }

    private func registerCategories() {
        let approve = UNNotificationAction(
            identifier: Self.approveActionId,
            title: "同意",
            options: [.authenticationRequired]
        )
        let reject = UNNotificationAction(
            identifier: Self.rejectActionId,
            title: "拒绝",
            options: [.destructive, .authenticationRequired]
        )
        let approvalCategory = UNNotificationCategory(
            identifier: Self.approvalCategoryId,
            actions: [approve, reject],
            intentIdentifiers: [],
            options: []
        )
        UNUserNotificationCenter.current().setNotificationCategories([approvalCategory])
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
        approvalMeta: ApprovalNotificationMeta? = nil,
        quiet: Bool = false,
        completion: @escaping (Bool) -> Void
    ) {
        let content = UNMutableNotificationContent()
        content.title = title.isEmpty ? "星序" : title
        content.body = body
        content.sound = quiet ? nil : .default
        content.interruptionLevel = quiet ? .passive : .active

        var info: [AnyHashable: Any] = ["forceForeground": forceForeground]
        if let targetPath, !targetPath.isEmpty {
            info["targetPath"] = targetPath
        }
        if let meta = approvalMeta,
           !meta.agentId.isEmpty,
           !meta.sessionId.isEmpty,
           !meta.targetId.isEmpty {
            content.categoryIdentifier = Self.approvalCategoryId
            info["approvalAgentId"] = meta.agentId
            info["approvalSessionId"] = meta.sessionId
            info["approvalTargetId"] = meta.targetId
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

    func scheduleBackgroundRecordingReminder(title: String?, subtitle: String?, targetPath: String) {
        guard authorizationStatus == .authorized || authorizationStatus == .provisional || authorizationStatus == .ephemeral else {
            return
        }
        let center = UNUserNotificationCenter.current()
        center.removePendingNotificationRequests(withIdentifiers: [Self.bgRecordingNotificationId])
        center.removeDeliveredNotifications(withIdentifiers: [Self.bgRecordingNotificationId])

        let content = UNMutableNotificationContent()
        let cleanTitle = title?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        content.title = cleanTitle.isEmpty ? "星序正在后台录音" : "\(cleanTitle) · 后台进行中"
        let cleanSub = subtitle?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        content.body = cleanSub.isEmpty ? "点击通知可一键返回星序控制录音" : "\(cleanSub) · 点击返回星序"
        content.sound = nil
        content.interruptionLevel = .passive
        content.userInfo = [
            "forceForeground": false,
            "targetPath": targetPath
        ]

        let trigger = UNTimeIntervalNotificationTrigger(timeInterval: 0.6, repeats: false)
        let request = UNNotificationRequest(
            identifier: Self.bgRecordingNotificationId,
            content: content,
            trigger: trigger
        )
        center.add(request, withCompletionHandler: nil)
    }

    func cancelBackgroundRecordingReminder() {
        let center = UNUserNotificationCenter.current()
        center.removePendingNotificationRequests(withIdentifiers: [Self.bgRecordingNotificationId])
        center.removeDeliveredNotifications(withIdentifiers: [Self.bgRecordingNotificationId])
    }

    func setBadgeCount(_ count: Int) {
        let clamped = max(0, count)
        lastBadgeCount = clamped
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
        let actionId = response.actionIdentifier
        let userInfo = response.notification.request.content.userInfo
        let targetPath = userInfo["targetPath"] as? String
        let approvalAgentId = userInfo["approvalAgentId"] as? String
        let approvalSessionId = userInfo["approvalSessionId"] as? String
        let approvalTargetId = userInfo["approvalTargetId"] as? String

        if (actionId == Self.approveActionId || actionId == Self.rejectActionId),
           let agentId = approvalAgentId, !agentId.isEmpty,
           let sessionId = approvalSessionId, !sessionId.isEmpty,
           let targetId = approvalTargetId, !targetId.isEmpty {
            let approve = (actionId == Self.approveActionId)
            Task { @MainActor [weak self] in
                final class BackgroundTaskBox {
                    var id: UIBackgroundTaskIdentifier = .invalid
                }
                let bgBox = BackgroundTaskBox()
                bgBox.id = UIApplication.shared.beginBackgroundTask(withName: "AstrorderInlineApproval") {
                    DispatchQueue.main.async {
                        if bgBox.id != .invalid {
                            UIApplication.shared.endBackgroundTask(bgBox.id)
                            bgBox.id = .invalid
                        }
                    }
                }
                defer {
                    if bgBox.id != .invalid {
                        UIApplication.shared.endBackgroundTask(bgBox.id)
                        bgBox.id = .invalid
                    }
                    completionHandler()
                }

                let outcome = await NativeAPIClient.submitCommandApproval(
                    agentId: agentId,
                    sessionId: sessionId,
                    targetId: targetId,
                    approve: approve
                )
                if outcome.ok, let self {
                    if self.lastBadgeCount > 0 {
                        self.setBadgeCount(self.lastBadgeCount - 1)
                    }
                    self.onInlineApprovalCompleted?(agentId, sessionId)
                }

                let resultTitle: String
                if outcome.ok {
                    resultTitle = approve ? "星序 · 已同意操作" : "星序 · 已拒绝操作"
                } else {
                    resultTitle = "星序 · 审批提交失败"
                }
                self?.scheduleNotification(
                    id: "astrorder-approval-result-\(targetId)",
                    title: resultTitle,
                    body: outcome.message,
                    targetPath: targetPath,
                    forceForeground: false,
                    approvalMeta: nil,
                    quiet: outcome.ok
                ) { _ in }
            }
            return
        }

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
