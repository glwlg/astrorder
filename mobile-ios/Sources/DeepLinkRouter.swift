import Foundation
import UIKit
import Combine

/// Unified deep-link / quick-action / Siri Intent / URL Scheme / Open-In-App file router.
@MainActor
final class DeepLinkRouter: ObservableObject {
    static let shared = DeepLinkRouter()

    enum RouteAction: Equatable {
        case path(String)
        case scanQR
        case openSettings
        case incomingFile(URL)
        case incomingShareText(title: String?, text: String?, url: String?)
    }

    @Published private(set) var pendingAction: RouteAction? = nil
    var onRouteAction: ((RouteAction) -> Void)?

    private var lastHandledURLKey: String? = nil
    private var lastHandledURLTime: Date = .distantPast

    private init() {}

    func dispatch(_ action: RouteAction) {
        if let handler = onRouteAction {
            handler(action)
        } else {
            pendingAction = action
        }
    }

    func consumePendingAction() -> RouteAction? {
        let action = pendingAction
        pendingAction = nil
        return action
    }

    /// Parses incoming external files ("Open in Astrorder" / "Copy to Astrorder") and custom URLs:
    /// - file:///.../Documents/Inbox/foo.pdf
    /// - astrorder://share?title=...&text=...&url=...
    /// - astrorder://voice | inbox | noosphere | chat | scan | settings
    /// - astrorder://open?path=/mobile/chat/abc
    @discardableResult
    func handleURL(_ url: URL) -> Bool {
        let dedupKey = url.isFileURL ? url.standardizedFileURL.path : url.absoluteString
        let now = Date()
        if dedupKey == lastHandledURLKey && now.timeIntervalSince(lastHandledURLTime) < 2.5 {
            return true
        }
        lastHandledURLKey = dedupKey
        lastHandledURLTime = now

        if url.isFileURL {
            if let staged = Self.stageIncomingFile(url) {
                dispatch(.incomingFile(staged))
                return true
            }
            return false
        }

        guard (url.scheme ?? "").lowercased() == "astrorder" else {
            return false
        }
        let host = (url.host ?? "").lowercased()
        let comps = URLComponents(url: url, resolvingAgainstBaseURL: false)

        if host == "share" {
            let items = comps?.queryItems ?? []
            let title = items.first(where: { $0.name == "title" })?.value
            let text = items.first(where: { $0.name == "text" })?.value
            let sharedURL = items.first(where: { $0.name == "url" })?.value
            if (title?.isEmpty == false) || (text?.isEmpty == false) || (sharedURL?.isEmpty == false) {
                dispatch(.incomingShareText(title: title, text: text, url: sharedURL))
                return true
            }
            return false
        }

        if let pathParam = comps?.queryItems?.first(where: { $0.name == "path" })?.value,
           !pathParam.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            let trimmed = pathParam.trimmingCharacters(in: .whitespacesAndNewlines)
            let safePath = trimmed.hasPrefix("/") ? trimmed : "/\(trimmed)"
            dispatch(.path(safePath))
            return true
        }

        switch host {
        case "voice", "noosphere-voice":
            dispatch(.path("/mobile/noosphere/voice"))
        case "inbox", "approvals":
            dispatch(.path("/mobile/inbox"))
        case "noosphere":
            dispatch(.path("/mobile/noosphere"))
        case "chat", "home", "mobile", "":
            dispatch(.path("/mobile"))
        case "scan", "qr":
            dispatch(.scanQR)
        case "settings":
            dispatch(.openSettings)
        default:
            let path = url.path
            if !path.isEmpty && path != "/" {
                dispatch(.path(path))
            } else {
                dispatch(.path("/mobile"))
            }
        }
        return true
    }

    @discardableResult
    func handleShortcutItem(_ item: UIApplicationShortcutItem) -> Bool {
        switch item.type {
        case "dev.astrorder.shortcut.voice":
            dispatch(.path("/mobile/noosphere/voice"))
            return true
        case "dev.astrorder.shortcut.inbox":
            dispatch(.path("/mobile/inbox"))
            return true
        case "dev.astrorder.shortcut.noosphere":
            dispatch(.path("/mobile/noosphere"))
            return true
        case "dev.astrorder.shortcut.scan":
            dispatch(.scanQR)
            return true
        default:
            return false
        }
    }

    /// Copies an incoming external file out of security-scoped/Inbox storage into temp staging
    /// and removes the Inbox copy so app storage never bloats.
    private static func stageIncomingFile(_ sourceURL: URL) -> URL? {
        let accessed = sourceURL.startAccessingSecurityScopedResource()
        defer {
            if accessed {
                sourceURL.stopAccessingSecurityScopedResource()
            }
        }
        let fm = FileManager.default
        let stagingDir = fm.temporaryDirectory.appendingPathComponent("astrorder-incoming-share", isDirectory: true)
        try? fm.createDirectory(at: stagingDir, withIntermediateDirectories: true)

        let rawName = sourceURL.lastPathComponent.trimmingCharacters(in: .whitespacesAndNewlines)
        let safeName = rawName.isEmpty ? "shared-file" : rawName
        let dest = stagingDir.appendingPathComponent("\(UUID().uuidString.prefix(8))-\(safeName)")
        do {
            if fm.fileExists(atPath: dest.path) {
                try fm.removeItem(at: dest)
            }
            try fm.copyItem(at: sourceURL, to: dest)
            // Clean up Documents/Inbox copy created by iOS when LSSupportsOpeningDocumentsInPlace = false
            if sourceURL.path.contains("/Documents/Inbox/") {
                try? fm.removeItem(at: sourceURL)
            }
            return dest
        } catch {
            return nil
        }
    }
}
