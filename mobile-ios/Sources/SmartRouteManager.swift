import Foundation
import Combine

/// Automatically selects a profile's high-speed LAN URL when on Wi-Fi and reachable within 650ms,
/// and seamlessly falls back to the public URL when on 5G/cellular or away from home Wi-Fi.
@MainActor
final class SmartRouteManager: ObservableObject {
    static let shared = SmartRouteManager()

    @Published private(set) var isUsingLAN: Bool = false
    @Published private(set) var activeOriginURL: String? = nil

    private var probeSequence: Int = 0

    private init() {}

    func resolveOrigin(
        for profile: ServerProfile,
        interfaceType: String,
        completion: @escaping (_ origin: String, _ usingLAN: Bool) -> Void
    ) {
        probeSequence += 1
        let seq = probeSequence

        guard let rawLan = profile.lanURL?.trimmingCharacters(in: .whitespacesAndNewlines),
              !rawLan.isEmpty,
              rawLan.caseInsensitiveCompare(profile.baseURL) != .orderedSame,
              interfaceType == "wifi",
              let lanBase = URL(string: rawLan) else {
            isUsingLAN = false
            activeOriginURL = profile.baseURL
            completion(profile.baseURL, false)
            return
        }

        probeReachable(
            baseURL: lanBase,
            trustedHosts: profile.trustedHosts,
            trustSelfSigned: profile.trustSelfSignedTLS
        ) { [weak self] reachable in
            Task { @MainActor [weak self] in
                guard let self, self.probeSequence == seq else { return }
                let chosen = reachable ? rawLan : profile.baseURL
                self.isUsingLAN = reachable
                self.activeOriginURL = chosen
                completion(chosen, reachable)
            }
        }
    }

    /// Preserves the active SPA path/query/fragment when swapping between LAN and public origins.
    static func swapOrigin(of currentURL: URL?, to targetOrigin: String, defaultToMobile: Bool) -> URL? {
        guard var dest = URLComponents(string: targetOrigin) else {
            return URL(string: targetOrigin)
        }
        if let currentURL, let cur = URLComponents(url: currentURL, resolvingAgainstBaseURL: false) {
            if !cur.path.isEmpty && cur.path != "/" {
                dest.path = cur.path
                dest.query = cur.query
                dest.fragment = cur.fragment
                return dest.url
            }
        }
        if defaultToMobile && (dest.path.isEmpty || dest.path == "/") {
            dest.path = "/mobile"
        }
        return dest.url ?? URL(string: targetOrigin)
    }

    static func originString(of url: URL?) -> String? {
        guard let url, let comps = URLComponents(url: url, resolvingAgainstBaseURL: false),
              let scheme = comps.scheme?.lowercased(),
              let host = comps.host?.lowercased() else {
            return nil
        }
        var rebuilt = URLComponents()
        rebuilt.scheme = scheme
        rebuilt.host = host
        rebuilt.port = comps.port
        return rebuilt.url?.absoluteString.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
    }

    private func probeReachable(
        baseURL: URL,
        trustedHosts: Set<String>,
        trustSelfSigned: Bool,
        completion: @escaping (Bool) -> Void
    ) {
        guard var comps = URLComponents(url: baseURL, resolvingAgainstBaseURL: false) else {
            completion(false)
            return
        }
        comps.path = "/api/v1/health"
        comps.query = nil
        comps.fragment = nil
        let probeURL = comps.url ?? baseURL

        var request = URLRequest(url: probeURL)
        request.httpMethod = "GET"
        request.timeoutInterval = 0.65
        request.cachePolicy = .reloadIgnoringLocalAndRemoteCacheData

        let config = URLSessionConfiguration.ephemeral
        config.timeoutIntervalForRequest = 0.65
        config.timeoutIntervalForResource = 0.75
        config.waitsForConnectivity = false

        let delegate = TrustedHostsSessionDelegate(
            trustedHosts: trustedHosts,
            trustSelfSigned: trustSelfSigned
        )
        let session = URLSession(configuration: config, delegate: delegate, delegateQueue: nil)
        session.dataTask(with: request) { _, response, error in
            session.finishTasksAndInvalidate()
            if error != nil {
                completion(false)
                return
            }
            if let http = response as? HTTPURLResponse {
                completion((200...499).contains(http.statusCode))
            } else {
                completion(false)
            }
        }.resume()
    }
}
