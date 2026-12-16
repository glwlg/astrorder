import Foundation
import UIKit
import Combine

/// Unified deep-link / quick-action / Siri Intent / URL Scheme router for the iOS native shell.
@MainActor
final class DeepLinkRouter: ObservableObject {
    static let shared = DeepLinkRouter()

    enum RouteAction: Equatable {
        case path(String)
        case scanQR
        case openSettings
    }

    @Published private(set) var pendingAction: RouteAction? = nil
    var onRouteAction: ((RouteAction) -> Void)?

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

    /// Parses custom URLs such as:
    /// - astrorder://voice
    /// - astrorder://inbox
    /// - astrorder://noosphere
    /// - astrorder://chat
    /// - astrorder://scan
    /// - astrorder://settings
    /// - astrorder://open?path=/mobile/chat/abc
    @discardableResult
    func handleURL(_ url: URL) -> Bool {
        guard (url.scheme ?? "").lowercased() == "astrorder" else {
            return false
        }
        let host = (url.host ?? "").lowercased()
        let comps = URLComponents(url: url, resolvingAgainstBaseURL: false)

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
}
