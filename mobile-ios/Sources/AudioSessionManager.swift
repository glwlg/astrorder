import Foundation
import AVFoundation
import MediaPlayer
import UIKit

/// Manages iOS AVAudioSession on demand AND publishes Lock Screen / Dynamic Island
/// Now Playing controls (MPNowPlayingInfoCenter + MPRemoteCommandCenter) while Noosphere
/// live voice or meeting recording is running — zero paid entitlements required.
///
/// Key iOS requirements satisfied here:
/// 1. To own the Lock Screen & Dynamic Island Now Playing slot, the audio session MUST NOT
///    include `.mixWithOthers`, and the app process itself (not only WebKit's XPC process)
///    must actively render audio output — achieved via an inaudible looping silent WAV player.
/// 2. Short hold-to-talk dictation (`title == nil`) keeps `.mixWithOthers` so it never steals
///    the user's active music player widget.
final class AudioSessionManager {
    static let shared = AudioSessionManager()

    var onRemoteMediaCommand: ((String) -> Void)?

    private var isActiveSession = false
    private var activeExclusiveMode = false
    private var voiceKeepAliveSetting = true
    private var voiceFeatureActive = false
    private var wantsNowPlaying = false
    private var remoteCommandsWired = false
    private var currentTitle: String = "星序语音"
    private var currentSubtitle: String = "实时语音会话中"
    private var currentPaused: Bool = false
    private var silentPlayer: AVAudioPlayer?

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
            wantsNowPlaying = active
        } else if !active {
            wantsNowPlaying = false
        }
        if let subtitle, !subtitle.isEmpty {
            currentSubtitle = subtitle
        }
        currentPaused = paused
        reconcileSession()
        if active && wantsNowPlaying {
            if paused {
                pauseSilentKeepAlivePlayer()
            } else {
                startSilentKeepAlivePlayer()
            }
            updateNowPlayingInfo()
        } else if !active {
            stopSilentKeepAlivePlayer()
            clearNowPlayingInfo()
        }
    }

    /// Backwards-compatible helper used when the web layer explicitly signals voice audio state.
    func apply(keepAlive: Bool) {
        setVoiceFeatureActive(keepAlive)
    }

    private func reconcileSession() {
        if (voiceKeepAliveSetting || wantsNowPlaying) && voiceFeatureActive {
            activateVoiceSession(exclusiveForNowPlaying: wantsNowPlaying)
        } else {
            stopSilentKeepAlivePlayer()
            deactivateSession()
        }
    }

    private func activateVoiceSession(exclusiveForNowPlaying: Bool) {
        let session = AVAudioSession.sharedInstance()
        // Never re-run setCategory/setActive mid-capture when `.playAndRecord` is already active
        // with the same exclusivity mode — doing so interrupts WKWebView's active microphone track.
        if isActiveSession && session.category == .playAndRecord && activeExclusiveMode == exclusiveForNowPlaying {
            return
        }
        let mixOpt: AVAudioSession.CategoryOptions = exclusiveForNowPlaying ? [] : [.mixWithOthers]
        // Try progressively simpler `.playAndRecord` option sets before EVER considering `.playback`,
        // because WebKit WKWebView immediately rejects `getUserMedia` with
        // "AudioSession category is not compatible with audio capture." whenever category != `.playAndRecord`.
        let recordAttempts: [AVAudioSession.CategoryOptions] = [
            [.defaultToSpeaker, .allowBluetooth, .allowBluetoothA2DP].union(mixOpt),
            [.defaultToSpeaker, .allowBluetooth].union(mixOpt),
            [.defaultToSpeaker].union(mixOpt),
            [],
        ]
        for opts in recordAttempts {
            do {
                try session.setCategory(.playAndRecord, mode: .default, options: opts)
                try session.setActive(true, options: [])
                isActiveSession = true
                activeExclusiveMode = exclusiveForNowPlaying
                return
            } catch {
                continue
            }
        }
        // Final fallback only if audio input hardware/permission is completely unavailable.
        do {
            try session.setCategory(.playback, mode: .default, options: mixOpt)
            try session.setActive(true, options: [])
            isActiveSession = true
            activeExclusiveMode = exclusiveForNowPlaying
        } catch {
            // Keep app resilient even if audio hardware is unavailable
        }
    }

    func deactivateSession() {
        guard isActiveSession else { return }
        let session = AVAudioSession.sharedInstance()
        // Keep category compatible with `.playAndRecord` before deactivating so subsequent
        // WKWebView getUserMedia calls never see a stale `.playback` category.
        try? session.setCategory(.playAndRecord, mode: .default, options: [.defaultToSpeaker, .allowBluetooth, .mixWithOthers])
        try? session.setActive(false, options: [.notifyOthersOnDeactivation])
        isActiveSession = false
    }

    /// Starts an inaudible looping silent PCM player inside the main app process so iOS
    /// promotes Astrorder to the Lock Screen & Dynamic Island Now Playing slot.
    private func startSilentKeepAlivePlayer() {
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            if let player = self.silentPlayer {
                if !player.isPlaying {
                    player.play()
                }
                return
            }
            let wavData = Self.makeSilentWavData(durationSeconds: 1, sampleRate: 8000)
            do {
                let player = try AVAudioPlayer(data: wavData)
                player.numberOfLoops = -1
                player.volume = 0.01
                player.prepareToPlay()
                player.play()
                self.silentPlayer = player
            } catch {
                // Non-fatal fallback
            }
        }
    }

    private func pauseSilentKeepAlivePlayer() {
        DispatchQueue.main.async { [weak self] in
            self?.silentPlayer?.pause()
        }
    }

    private func stopSilentKeepAlivePlayer() {
        DispatchQueue.main.async { [weak self] in
            self?.silentPlayer?.stop()
            self?.silentPlayer = nil
        }
    }

    private static func makeSilentWavData(durationSeconds: Int, sampleRate: UInt32) -> Data {
        let numChannels: UInt16 = 1
        let bitsPerSample: UInt16 = 16
        let numSamples = Int(sampleRate) * max(1, durationSeconds)
        let dataSize = UInt32(numSamples * Int(numChannels) * Int(bitsPerSample / 8))
        let byteRate = sampleRate * UInt32(numChannels) * UInt32(bitsPerSample / 8)
        let blockAlign = numChannels * (bitsPerSample / 8)
        let chunkSize = 36 + dataSize

        var data = Data(capacity: Int(44 + dataSize))
        func appendLE<T: FixedWidthInteger>(_ value: T) {
            var v = value.littleEndian
            withUnsafeBytes(of: &v) { data.append(contentsOf: $0) }
        }
        data.append(contentsOf: [0x52, 0x49, 0x46, 0x46]) // "RIFF"
        appendLE(chunkSize)
        data.append(contentsOf: [0x57, 0x41, 0x56, 0x45]) // "WAVE"
        data.append(contentsOf: [0x66, 0x6d, 0x74, 0x20]) // "fmt "
        appendLE(UInt32(16))                              // PCM subchunk size
        appendLE(UInt16(1))                               // PCM format
        appendLE(numChannels)
        appendLE(sampleRate)
        appendLE(byteRate)
        appendLE(blockAlign)
        appendLE(bitsPerSample)
        data.append(contentsOf: [0x64, 0x61, 0x74, 0x61]) // "data"
        appendLE(dataSize)
        data.append(Data(count: Int(dataSize)))           // pure silence
        return data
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
            UIApplication.shared.beginReceivingRemoteControlEvents()
            self.ensureRemoteCommandsWired()
            let center = MPRemoteCommandCenter.shared()
            center.togglePlayPauseCommand.isEnabled = true
            center.playCommand.isEnabled = true
            center.pauseCommand.isEnabled = true

            var info: [String: Any] = [
                MPMediaItemPropertyTitle: self.currentTitle,
                MPMediaItemPropertyArtist: self.currentSubtitle,
                MPNowPlayingInfoPropertyIsLiveStream: true,
                MPNowPlayingInfoPropertyPlaybackRate: self.currentPaused ? 0.0 : 1.0,
                MPNowPlayingInfoPropertyDefaultPlaybackRate: 1.0,
                MPMediaItemPropertyPlaybackDuration: 0.0,
                MPNowPlayingInfoPropertyElapsedPlaybackTime: 0.0
            ]
            if let brandImage = UIImage(named: "BrandMark") {
                info[MPMediaItemPropertyArtwork] = MPMediaItemArtwork(boundsSize: brandImage.size) { _ in
                    brandImage
                }
            }
            let nowPlaying = MPNowPlayingInfoCenter.default()
            nowPlaying.nowPlayingInfo = info
            nowPlaying.playbackState = self.currentPaused ? .paused : .playing
        }
    }

    private func clearNowPlayingInfo() {
        DispatchQueue.main.async {
            let nowPlaying = MPNowPlayingInfoCenter.default()
            nowPlaying.nowPlayingInfo = nil
            nowPlaying.playbackState = .stopped
            let center = MPRemoteCommandCenter.shared()
            center.togglePlayPauseCommand.isEnabled = false
            center.playCommand.isEnabled = false
            center.pauseCommand.isEnabled = false
            UIApplication.shared.endReceivingRemoteControlEvents()
        }
    }

    @objc private func handleInterruption(_ notification: Notification) {
        guard (voiceKeepAliveSetting || wantsNowPlaying) && voiceFeatureActive,
              let info = notification.userInfo,
              let typeValue = info[AVAudioSessionInterruptionTypeKey] as? UInt,
              let type = AVAudioSession.InterruptionType(rawValue: typeValue) else {
            return
        }
        if type == .ended {
            activateVoiceSession(exclusiveForNowPlaying: wantsNowPlaying)
            if wantsNowPlaying {
                startSilentKeepAlivePlayer()
                updateNowPlayingInfo()
            }
        }
    }
}
