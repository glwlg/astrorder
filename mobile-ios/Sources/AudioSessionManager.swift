import Foundation
import AVFoundation

/// Manages iOS AVAudioSession so Noosphere voice streaming, TTS playback, and meeting
/// audio continue smoothly across Bluetooth routing and brief background transitions.
final class AudioSessionManager {
    static let shared = AudioSessionManager()

    private var isConfigured = false
    private var keepAliveEnabled = true

    private init() {
        NotificationCenter.default.addObserver(
            self,
            selector: #selector(handleInterruption(_:)),
            name: AVAudioSession.interruptionNotification,
            object: AVAudioSession.sharedInstance()
        )
    }

    func apply(keepAlive: Bool) {
        keepAliveEnabled = keepAlive
        if keepAlive {
            activateSession()
        } else {
            deactivateSession()
        }
    }

    func activateSession() {
        let session = AVAudioSession.sharedInstance()
        do {
            try session.setCategory(
                .playAndRecord,
                mode: .default,
                options: [.defaultToSpeaker, .allowBluetooth, .allowBluetoothA2DP, .mixWithOthers]
            )
            try session.setActive(true, options: [])
            isConfigured = true
        } catch {
            // Fallback to playback-only if microphone permission has not been granted yet
            do {
                try session.setCategory(.playback, mode: .default, options: [.mixWithOthers])
                try session.setActive(true, options: [])
                isConfigured = true
            } catch {
                // Keep app resilient even if audio hardware is unavailable
            }
        }
    }

    func deactivateSession() {
        guard isConfigured else { return }
        let session = AVAudioSession.sharedInstance()
        try? session.setActive(false, options: [.notifyOthersOnDeactivation])
        isConfigured = false
    }

    @objc private func handleInterruption(_ notification: Notification) {
        guard keepAliveEnabled,
              let info = notification.userInfo,
              let typeValue = info[AVAudioSessionInterruptionTypeKey] as? UInt,
              let type = AVAudioSession.InterruptionType(rawValue: typeValue) else {
            return
        }
        if type == .ended {
            activateSession()
        }
    }
}
