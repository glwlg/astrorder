import Foundation
import AVFoundation

/// Manages iOS AVAudioSession on demand:
/// - Keeps AirPods / Bluetooth music at full A2DP fidelity during normal text browsing.
/// - Activates `.playAndRecord` background audio keep-alive ONLY when Noosphere live voice
///   or meeting recording is actually running (and releases cleanly on exit).
final class AudioSessionManager {
    static let shared = AudioSessionManager()

    private var isActiveSession = false
    private var voiceKeepAliveSetting = true
    private var voiceFeatureActive = false

    private init() {
        NotificationCenter.default.addObserver(
            self,
            selector: #selector(handleInterruption(_:)),
            name: AVAudioSession.interruptionNotification,
            object: AVAudioSession.sharedInstance()
        )
    }

    func setKeepAlivePreference(_ enabled: Bool) {
        voiceKeepAliveSetting = enabled
        reconcileSession()
    }

    func setVoiceFeatureActive(_ active: Bool) {
        voiceFeatureActive = active
        reconcileSession()
    }

    /// Backwards-compatible helper used when the web layer explicitly signals voice audio state.
    func apply(keepAlive: Bool) {
        voiceFeatureActive = keepAlive
        reconcileSession()
    }

    private func reconcileSession() {
        if voiceKeepAliveSetting && voiceFeatureActive {
            activateVoiceSession()
        } else {
            deactivateSession()
        }
    }

    private func activateVoiceSession() {
        let session = AVAudioSession.sharedInstance()
        do {
            try session.setCategory(
                .playAndRecord,
                mode: .voiceChat,
                options: [.defaultToSpeaker, .allowBluetooth, .allowBluetoothA2DP, .mixWithOthers]
            )
            try session.setActive(true, options: [])
            isActiveSession = true
        } catch {
            do {
                try session.setCategory(.playback, mode: .default, options: [.mixWithOthers])
                try session.setActive(true, options: [])
                isActiveSession = true
            } catch {
                // Keep app resilient even if audio hardware is unavailable
            }
        }
    }

    func deactivateSession() {
        guard isActiveSession else { return }
        let session = AVAudioSession.sharedInstance()
        try? session.setActive(false, options: [.notifyOthersOnDeactivation])
        isActiveSession = false
    }

    @objc private func handleInterruption(_ notification: Notification) {
        guard voiceKeepAliveSetting && voiceFeatureActive,
              let info = notification.userInfo,
              let typeValue = info[AVAudioSessionInterruptionTypeKey] as? UInt,
              let type = AVAudioSession.InterruptionType(rawValue: typeValue) else {
            return
        }
        if type == .ended {
            activateVoiceSession()
        }
    }
}
