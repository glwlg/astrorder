import Foundation
import AVFoundation
import MediaPlayer
import UIKit

/// Manages iOS AVAudioSession on demand AND publishes Lock Screen / Dynamic Island
/// Now Playing controls (MPNowPlayingInfoCenter + MPRemoteCommandCenter) while Noosphere
/// live voice or meeting recording is running — zero paid entitlements required.
final class AudioSessionManager {
    static let shared = AudioSessionManager()

    var onRemoteMediaCommand: ((String) -> Void)?

    private var isActiveSession = false
    private var voiceKeepAliveSetting = true
    private var voiceFeatureActive = false
    private var remoteCommandsWired = false
    private var currentTitle: String = "星序语音"
    private var currentSubtitle: String = "实时语音会话中"
    private var currentPaused: Bool = false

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

    func setVoiceFeatureActive(
        _ active: Bool,
        title: String? = nil,
        subtitle: String? = nil,
        paused: Bool = false
    ) {
        voiceFeatureActive = active
        if let title, !title.isEmpty {
            currentTitle = title
        }
        if let subtitle, !subtitle.isEmpty {
            currentSubtitle = subtitle
        }
        currentPaused = paused
        reconcileSession()
        if active && title != nil {
            updateNowPlayingInfo()
        } else if !active {
            clearNowPlayingInfo()
        }
    }

    /// Backwards-compatible helper used when the web layer explicitly signals voice audio state.
    func apply(keepAlive: Bool) {
        setVoiceFeatureActive(keepAlive)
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

    private func ensureRemoteCommandsWired() {
        guard !remoteCommandsWired else { return }
        remoteCommandsWired = true
        let center = MPRemoteCommandCenter.shared()
        center.togglePlayPauseCommand.addTarget { [weak self] _ in
            DispatchQueue.main.async {
                self?.onRemoteMediaCommand?("toggle")
            }
            return .success
        }
        center.playCommand.addTarget { [weak self] _ in
            DispatchQueue.main.async {
                self?.onRemoteMediaCommand?("play")
            }
            return .success
        }
        center.pauseCommand.addTarget { [weak self] _ in
            DispatchQueue.main.async {
                self?.onRemoteMediaCommand?("pause")
            }
            return .success
        }
    }

    private func updateNowPlayingInfo() {
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.ensureRemoteCommandsWired()
            let center = MPRemoteCommandCenter.shared()
            center.togglePlayPauseCommand.isEnabled = true
            center.playCommand.isEnabled = true
            center.pauseCommand.isEnabled = true

            var info: [String: Any] = [
                MPMediaItemPropertyTitle: self.currentTitle,
                MPMediaItemPropertyArtist: self.currentSubtitle,
                MPNowPlayingInfoPropertyIsLiveStream: true,
                MPNowPlayingInfoPropertyPlaybackRate: self.currentPaused ? 0.0 : 1.0
            ]
            if let brandImage = UIImage(named: "BrandMark") {
                info[MPMediaItemPropertyArtwork] = MPMediaItemArtwork(boundsSize: brandImage.size) { _ in
                    brandImage
                }
            }
            MPNowPlayingInfoCenter.default().nowPlayingInfo = info
        }
    }

    private func clearNowPlayingInfo() {
        DispatchQueue.main.async {
            MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
            let center = MPRemoteCommandCenter.shared()
            center.togglePlayPauseCommand.isEnabled = false
            center.playCommand.isEnabled = false
            center.pauseCommand.isEnabled = false
        }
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
            updateNowPlayingInfo()
        }
    }
}
