import Foundation
import LocalAuthentication
import Combine

/// Manages optional Face ID / Touch ID / device-passcode app lock with a brief background grace window.
@MainActor
final class BiometricLockManager: ObservableObject {
    static let shared = BiometricLockManager()

    @Published private(set) var isLocked: Bool = false
    @Published private(set) var lastError: String? = nil
    @Published private(set) var isAuthenticating: Bool = false

    private var backgroundedAt: Date? = nil
    private let graceWindowSeconds: TimeInterval = 30

    private init() {}

    var biometricDisplayName: String {
        let context = LAContext()
        var error: NSError?
        _ = context.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: &error)
        switch context.biometryType {
        case .faceID:
            return "面容 ID"
        case .touchID:
            return "触控 ID"
        default:
            return "设备密码"
        }
    }

    var biometricSystemImage: String {
        let context = LAContext()
        var error: NSError?
        _ = context.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: &error)
        switch context.biometryType {
        case .faceID:
            return "faceid"
        case .touchID:
            return "touchid"
        default:
            return "lock.shield"
        }
    }

    func prepareOnLaunch(enabled: Bool) {
        if enabled {
            isLocked = true
            authenticate()
        } else {
            isLocked = false
        }
    }

    func handleSceneBackground(enabled: Bool) {
        guard enabled else {
            backgroundedAt = nil
            isLocked = false
            return
        }
        backgroundedAt = Date()
    }

    func handleSceneActive(enabled: Bool) {
        guard enabled else {
            isLocked = false
            backgroundedAt = nil
            return
        }
        if let leftAt = backgroundedAt, Date().timeIntervalSince(leftAt) >= graceWindowSeconds {
            isLocked = true
        }
        backgroundedAt = nil
        if isLocked {
            authenticate()
        }
    }

    func unlockWithoutLock() {
        isLocked = false
        lastError = nil
        backgroundedAt = nil
    }

    func authenticate(reason: String = "验证身份以解锁星序") {
        guard !isAuthenticating else { return }
        isAuthenticating = true
        lastError = nil

        let context = LAContext()
        context.localizedFallbackTitle = "使用设备密码"
        var authError: NSError?

        let policy: LAPolicy = context.canEvaluatePolicy(.deviceOwnerAuthentication, error: &authError)
            ? .deviceOwnerAuthentication
            : .deviceOwnerAuthenticationWithBiometrics

        guard context.canEvaluatePolicy(policy, error: &authError) else {
            isAuthenticating = false
            isLocked = false
            lastError = authError?.localizedDescription
            return
        }

        context.evaluatePolicy(policy, localizedReason: reason) { [weak self] success, error in
            Task { @MainActor [weak self] in
                guard let self else { return }
                self.isAuthenticating = false
                if success {
                    self.isLocked = false
                    self.lastError = nil
                } else if let laErr = error as? LAError,
                          laErr.code == .userCancel || laErr.code == .appCancel || laErr.code == .systemCancel {
                    self.lastError = nil
                } else {
                    self.lastError = error?.localizedDescription ?? "身份验证未通过，请重试"
                }
            }
        }
    }
}
