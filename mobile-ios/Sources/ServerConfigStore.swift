import Foundation
import Combine

struct ServerProfile: Identifiable, Codable, Equatable {
    var id: UUID
    var name: String
    var baseURL: String
    var lanURL: String?
    var trustSelfSignedTLS: Bool
    var lastUsedAt: Date

    init(
        id: UUID = UUID(),
        name: String,
        baseURL: String,
        lanURL: String? = nil,
        trustSelfSignedTLS: Bool = false,
        lastUsedAt: Date = Date()
    ) {
        self.id = id
        self.name = name
        self.baseURL = baseURL
        self.lanURL = lanURL
        self.trustSelfSignedTLS = trustSelfSignedTLS
        self.lastUsedAt = lastUsedAt
    }

    var host: String? {
        URL(string: baseURL)?.host?.lowercased()
    }

    var lanHost: String? {
        guard let lanURL, !lanURL.isEmpty else { return nil }
        return URL(string: lanURL)?.host?.lowercased()
    }

    var trustedHosts: Set<String> {
        var out = Set<String>()
        if let h = host, !h.isEmpty { out.insert(h) }
        if let lh = lanHost, !lh.isEmpty { out.insert(lh) }
        return out
    }
}

struct ParsedServerInput {
    let origin: String
    let targetURL: URL
    let suggestedName: String
    let hasExplicitDeepPath: Bool
}

@MainActor
final class ServerConfigStore: ObservableObject {
    @Published var profiles: [ServerProfile] = []
    @Published var activeProfileID: UUID?
    @Published var voiceBackgroundKeepAlive: Bool = true {
        didSet { persist() }
    }
    @Published var openMobileEntryByDefault: Bool = true {
        didSet { persist() }
    }
    @Published var biometricLockEnabled: Bool = false {
        didSet { persist() }
    }
    @Published var privacyBlurInSwitcher: Bool = true {
        didSet { persist() }
    }
    @Published var hideKeyboardAccessoryBar: Bool = true {
        didSet { persist() }
    }

    private let defaults = UserDefaults.standard
    private let profilesKey = "astrorder.ios.server_profiles.v1"
    private let activeIDKey = "astrorder.ios.active_profile_id.v1"
    private let voiceKeepAliveKey = "astrorder.ios.voice_keep_alive.v1"
    private let mobileEntryKey = "astrorder.ios.mobile_entry_default.v1"
    private let biometricLockKey = "astrorder.ios.biometric_lock.v1"
    private let privacyBlurKey = "astrorder.ios.privacy_blur.v1"
    private let hideAccessoryKey = "astrorder.ios.hide_keyboard_accessory.v1"
    private var isHydrating = false

    private struct DiskSnapshot: Codable {
        var profiles: [ServerProfile]
        var activeProfileID: UUID?
        var voiceBackgroundKeepAlive: Bool
        var openMobileEntryByDefault: Bool
        var biometricLockEnabled: Bool?
        var privacyBlurInSwitcher: Bool?
        var hideKeyboardAccessoryBar: Bool?
    }

    init() {
        load()
    }

    var activeProfile: ServerProfile? {
        if let id = activeProfileID, let found = profiles.first(where: { $0.id == id }) {
            return found
        }
        return profiles.first
    }

    func entryURL(for profile: ServerProfile, overrideOrigin: String? = nil) -> URL? {
        let base = overrideOrigin ?? profile.baseURL
        guard var components = URLComponents(string: base) else {
            return URL(string: base)
        }
        if openMobileEntryByDefault && (components.path.isEmpty || components.path == "/") {
            components.path = "/mobile"
        }
        return components.url ?? URL(string: base)
    }

    @discardableResult
    func upsertAndActivate(
        rawInput: String,
        customName: String? = nil,
        lanInput: String? = nil,
        trustSelfSignedTLS: Bool? = nil
    ) -> (profile: ServerProfile, launchURL: URL)? {
        guard let parsed = Self.parseInput(rawInput, defaultToMobile: openMobileEntryByDefault) else {
            return nil
        }

        let trimmedName = customName?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let resolvedName = trimmedName.isEmpty ? parsed.suggestedName : trimmedName
        let parsedLan = lanInput.flatMap { Self.parseInput($0, defaultToMobile: false)?.origin }

        if let index = profiles.firstIndex(where: { $0.baseURL.caseInsensitiveCompare(parsed.origin) == .orderedSame }) {
            var existing = profiles[index]
            if !trimmedName.isEmpty {
                existing.name = trimmedName
            }
            if let parsedLan, !parsedLan.isEmpty {
                existing.lanURL = parsedLan
            }
            if let trust = trustSelfSignedTLS {
                existing.trustSelfSignedTLS = trust
            }
            existing.lastUsedAt = Date()
            profiles[index] = existing
            activeProfileID = existing.id
            sortProfiles()
            persist()
            let url = parsed.hasExplicitDeepPath ? parsed.targetURL : (entryURL(for: existing) ?? parsed.targetURL)
            return (existing, url)
        }

        let created = ServerProfile(
            name: resolvedName,
            baseURL: parsed.origin,
            lanURL: parsedLan,
            trustSelfSignedTLS: trustSelfSignedTLS ?? false,
            lastUsedAt: Date()
        )
        profiles.insert(created, at: 0)
        activeProfileID = created.id
        sortProfiles()
        persist()
        let url = parsed.hasExplicitDeepPath ? parsed.targetURL : (entryURL(for: created) ?? parsed.targetURL)
        return (created, url)
    }

    func activate(_ profile: ServerProfile) -> URL? {
        guard let idx = profiles.firstIndex(where: { $0.id == profile.id }) else { return nil }
        profiles[idx].lastUsedAt = Date()
        activeProfileID = profile.id
        sortProfiles()
        persist()
        return entryURL(for: profiles.first(where: { $0.id == profile.id }) ?? profile)
    }

    func updateTrustSelfSigned(_ enabled: Bool, for profileID: UUID) {
        guard let idx = profiles.firstIndex(where: { $0.id == profileID }) else { return }
        profiles[idx].trustSelfSignedTLS = enabled
        persist()
    }

    @discardableResult
    func updateLanURL(_ rawInput: String?, for profileID: UUID) -> Bool {
        guard let idx = profiles.firstIndex(where: { $0.id == profileID }) else { return false }
        let trimmed = rawInput?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if trimmed.isEmpty {
            profiles[idx].lanURL = nil
            persist()
            return true
        }
        guard let parsed = Self.parseInput(trimmed, defaultToMobile: false) else {
            return false
        }
        profiles[idx].lanURL = parsed.origin
        persist()
        return true
    }

    func remove(id: UUID) {
        profiles.removeAll { $0.id == id }
        if activeProfileID == id {
            activeProfileID = profiles.first?.id
        }
        persist()
    }

    static func parseInput(_ raw: String, defaultToMobile: Bool = true) -> ParsedServerInput? {
        var text = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return nil }

        var jsonName: String?
        if text.hasPrefix("{"), let data = text.data(using: .utf8),
           let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
            if let u = (obj["url"] as? String) ?? (obj["server"] as? String) ?? (obj["origin"] as? String) {
                text = u.trimmingCharacters(in: .whitespacesAndNewlines)
            }
            if let n = (obj["name"] as? String) ?? (obj["label"] as? String) {
                jsonName = n.trimmingCharacters(in: .whitespacesAndNewlines)
            }
        }

        guard !text.isEmpty else { return nil }

        // Add an appropriate scheme if the user typed a bare host or IP:port
        if !text.contains("://") {
            let lower = text.lowercased()
            let looksLocal = lower.hasPrefix("192.168.") ||
                lower.hasPrefix("10.") ||
                lower.hasPrefix("172.") ||
                lower.hasPrefix("100.") ||
                lower.hasPrefix("127.") ||
                lower.hasPrefix("localhost") ||
                lower.contains(".local") ||
                lower.contains(":")
            text = (looksLocal ? "http://" : "https://") + text
        }

        guard var comps = URLComponents(string: text),
              let scheme = comps.scheme?.lowercased(),
              scheme == "http" || scheme == "https",
              let host = comps.host, !host.isEmpty else {
            return nil
        }
        comps.scheme = scheme

        var originComps = URLComponents()
        originComps.scheme = scheme
        originComps.host = host
        originComps.port = comps.port
        guard let origin = originComps.url?.absoluteString.trimmingCharacters(in: CharacterSet(charactersIn: "/")) else {
            return nil
        }

        let path = comps.path
        let hasDeepPath = (!path.isEmpty && path != "/") || comps.query != nil || comps.fragment != nil
        if !hasDeepPath && defaultToMobile {
            comps.path = "/mobile"
        }

        guard let targetURL = comps.url else { return nil }

        let suggested: String
        if let n = jsonName, !n.isEmpty {
            suggested = n
        } else if let port = comps.port {
            suggested = "\(host):\(port)"
        } else {
            suggested = host
        }

        return ParsedServerInput(
            origin: origin,
            targetURL: targetURL,
            suggestedName: suggested,
            hasExplicitDeepPath: hasDeepPath
        )
    }

    private func sortProfiles() {
        profiles.sort { $0.lastUsedAt > $1.lastUsedAt }
    }

    private func snapshotFileURL() -> URL? {
        guard let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first else {
            return nil
        }
        let dir = base.appendingPathComponent("Astrorder", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir.appendingPathComponent("server-config.v1.json")
    }

    private func load() {
        isHydrating = true
        defer { isHydrating = false }

        if let fileURL = snapshotFileURL(),
           let fileData = try? Data(contentsOf: fileURL),
           let snap = try? JSONDecoder().decode(DiskSnapshot.self, from: fileData) {
            profiles = snap.profiles
            activeProfileID = snap.activeProfileID ?? snap.profiles.first?.id
            voiceBackgroundKeepAlive = snap.voiceBackgroundKeepAlive
            openMobileEntryByDefault = snap.openMobileEntryByDefault
            if let bio = snap.biometricLockEnabled {
                biometricLockEnabled = bio
            }
            if let blur = snap.privacyBlurInSwitcher {
                privacyBlurInSwitcher = blur
            }
            if let hideBar = snap.hideKeyboardAccessoryBar {
                hideKeyboardAccessoryBar = hideBar
            }
            if !profiles.isEmpty {
                return
            }
        }

        if let data = defaults.data(forKey: profilesKey),
           let decoded = try? JSONDecoder().decode([ServerProfile].self, from: data) {
            profiles = decoded
        }
        if let rawID = defaults.string(forKey: activeIDKey), let uuid = UUID(uuidString: rawID) {
            activeProfileID = uuid
        } else {
            activeProfileID = profiles.first?.id
        }
        if defaults.object(forKey: voiceKeepAliveKey) != nil {
            voiceBackgroundKeepAlive = defaults.bool(forKey: voiceKeepAliveKey)
        }
        if defaults.object(forKey: mobileEntryKey) != nil {
            openMobileEntryByDefault = defaults.bool(forKey: mobileEntryKey)
        }
        if defaults.object(forKey: biometricLockKey) != nil {
            biometricLockEnabled = defaults.bool(forKey: biometricLockKey)
        }
        if defaults.object(forKey: privacyBlurKey) != nil {
            privacyBlurInSwitcher = defaults.bool(forKey: privacyBlurKey)
        }
        if defaults.object(forKey: hideAccessoryKey) != nil {
            hideKeyboardAccessoryBar = defaults.bool(forKey: hideAccessoryKey)
        }
    }

    private func persist() {
        guard !isHydrating else { return }
        defaults.set(voiceBackgroundKeepAlive, forKey: voiceKeepAliveKey)
        defaults.set(openMobileEntryByDefault, forKey: mobileEntryKey)
        defaults.set(biometricLockEnabled, forKey: biometricLockKey)
        defaults.set(privacyBlurInSwitcher, forKey: privacyBlurKey)
        defaults.set(hideKeyboardAccessoryBar, forKey: hideAccessoryKey)
        if let data = try? JSONEncoder().encode(profiles) {
            defaults.set(data, forKey: profilesKey)
        }
        if let id = activeProfileID {
            defaults.set(id.uuidString, forKey: activeIDKey)
        } else {
            defaults.removeObject(forKey: activeIDKey)
        }
        defaults.synchronize()

        if let fileURL = snapshotFileURL() {
            let snap = DiskSnapshot(
                profiles: profiles,
                activeProfileID: activeProfileID,
                voiceBackgroundKeepAlive: voiceBackgroundKeepAlive,
                openMobileEntryByDefault: openMobileEntryByDefault,
                biometricLockEnabled: biometricLockEnabled,
                privacyBlurInSwitcher: privacyBlurInSwitcher,
                hideKeyboardAccessoryBar: hideKeyboardAccessoryBar
            )
            if let encoded = try? JSONEncoder().encode(snap) {
                try? encoded.write(to: fileURL, options: .atomic)
            }
        }
    }
}
