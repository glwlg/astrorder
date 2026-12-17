import Foundation
import WebKit

/// Encrypted-at-rest local snapshot of Astrorder's server origin and session credentials
/// (Bearer token + matching HTTP cookies), protected with `.completeUntilFirstUserAuthentication`
/// so headless Siri AppIntents and Lock Screen notification actions can call Astrorder APIs
/// immediately without needing an active WKWebView — zero paid entitlements required.
struct NativeAuthSnapshot: Codable {
    var baseURL: String
    var fallbackBaseURL: String?
    var lanURL: String?
    var trustedHosts: [String]
    var trustSelfSignedTLS: Bool
    var bearerToken: String?
    var cookieHeader: String?
    var updatedAt: Date
}

enum NativeAuthBridge {
    private static let lock = NSLock()

    private static func snapshotFileURL() -> URL? {
        guard let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first else {
            return nil
        }
        let dir = base.appendingPathComponent("Astrorder", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir.appendingPathComponent("auth-bridge.v1.json")
    }

    private static func serverConfigFallbackURL() -> URL? {
        guard let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first else {
            return nil
        }
        return base
            .appendingPathComponent("Astrorder", isDirectory: true)
            .appendingPathComponent("server-config.v1.json")
    }

    static func save(_ snapshot: NativeAuthSnapshot) {
        guard let url = snapshotFileURL(),
              let encoded = try? JSONEncoder().encode(snapshot) else {
            return
        }
        lock.lock()
        defer { lock.unlock() }
        do {
            try encoded.write(to: url, options: [.atomic])
            try FileManager.default.setAttributes(
                [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication],
                ofItemAtPath: url.path
            )
        } catch {
            // Non-fatal persistence failure
        }
    }

    static func clear() {
        guard let url = snapshotFileURL() else { return }
        lock.lock()
        defer { lock.unlock() }
        try? FileManager.default.removeItem(at: url)
    }

    static func load() -> NativeAuthSnapshot? {
        lock.lock()
        let directData = snapshotFileURL().flatMap { try? Data(contentsOf: $0) }
        lock.unlock()

        if let directData,
           let snap = try? JSONDecoder().decode(NativeAuthSnapshot.self, from: directData),
           !snap.baseURL.isEmpty {
            return snap
        }

        // Fallback to ServerConfigStore's disk snapshot before the first WebView sync finishes
        if let fallbackURL = serverConfigFallbackURL(),
           let raw = try? Data(contentsOf: fallbackURL),
           let parsed = try? JSONDecoder().decode(ServerConfigDiskFallback.self, from: raw) {
            let active = parsed.activeProfileID.flatMap { id in
                parsed.profiles.first(where: { $0.id == id })
            } ?? parsed.profiles.first
            if let active {
                return NativeAuthSnapshot(
                    baseURL: active.baseURL,
                    fallbackBaseURL: nil,
                    lanURL: active.lanURL,
                    trustedHosts: Array(active.trustedHosts),
                    trustSelfSignedTLS: active.trustSelfSignedTLS,
                    bearerToken: nil,
                    cookieHeader: nil,
                    updatedAt: Date()
                )
            }
        }
        return nil
    }

    @MainActor
    static func syncFromWebView(
        _ webView: WKWebView,
        profile: ServerProfile,
        activeOrigin: String?
    ) {
        let primaryOrigin = (activeOrigin?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false)
            ? activeOrigin!
            : profile.baseURL
        let fallbackOrigin: String? = (primaryOrigin.caseInsensitiveCompare(profile.baseURL) == .orderedSame)
            ? profile.lanURL
            : profile.baseURL

        var hosts = profile.trustedHosts
        if let h = URL(string: primaryOrigin)?.host?.lowercased(), !h.isEmpty {
            hosts.insert(h)
        }
        let trustedHostList = Array(hosts)
        let trustSelfSigned = profile.trustSelfSignedTLS
        let lanURL = profile.lanURL

        webView.evaluateJavaScript("try { localStorage.getItem('astrorder:token') || '' } catch (e) { '' }") { res, _ in
            let rawToken = (res as? String)?.trimmingCharacters(in: .whitespacesAndNewlines)
            let token = (rawToken?.isEmpty == false) ? rawToken : nil

            let cookieStore = webView.configuration.websiteDataStore.httpCookieStore
            cookieStore.getAllCookies { cookies in
                let matching = cookies.filter { cookie in
                    let domain = cookie.domain.lowercased().trimmingCharacters(in: CharacterSet(charactersIn: "."))
                    guard !domain.isEmpty else { return false }
                    return hosts.contains(where: { host in
                        host == domain || host.hasSuffix("." + domain)
                    })
                }
                let headerFields = HTTPCookie.requestHeaderFields(with: matching)
                let cookieHeader = headerFields["Cookie"]?.trimmingCharacters(in: .whitespacesAndNewlines)

                let snapshot = NativeAuthSnapshot(
                    baseURL: primaryOrigin,
                    fallbackBaseURL: fallbackOrigin,
                    lanURL: lanURL,
                    trustedHosts: trustedHostList,
                    trustSelfSignedTLS: trustSelfSigned,
                    bearerToken: token,
                    cookieHeader: (cookieHeader?.isEmpty == false) ? cookieHeader : nil,
                    updatedAt: Date()
                )
                DispatchQueue.global(qos: .utility).async {
                    Self.save(snapshot)
                }
            }
        }
    }

    private struct ServerConfigDiskFallback: Codable {
        var profiles: [ServerProfile]
        var activeProfileID: UUID?
    }
}
