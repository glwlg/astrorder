// Native iOS real-time 16kHz mono PCM16 microphone capture bridge for Astrorder MyGo.
// Compiled into MyGoHost by scripts/build-ios-unsigned.sh and invoked from Go via C ABI.

import AVFoundation
import Foundation
import UIKit

public typealias AstrorderVoicePCMCallback = @convention(c) (UnsafeMutablePointer<UInt8>?, Int32) -> Void
public typealias AstrorderVoiceStateCallback = @convention(c) (Int32, UnsafeMutablePointer<CChar>?) -> Void

private enum AstrorderVoiceStateCode: Int32 {
    case recording = 1
    case stopped = 2
    case permissionDenied = -1
    case error = -2
}

final class AstrorderVoiceCapture {
    static let shared = AstrorderVoiceCapture()

    // Dedicated serial queue serializing all AVAudioSession, AVAudioEngine,
    // NotificationCenter observer, and lifecycle transitions off the main thread.
    private let captureQueue = DispatchQueue(label: "com.astrorder.voice.capture", qos: .userInitiated)

    // Short lock protecting only state shared between the caller thread,
    // captureQueue, and CoreAudio's real-time audio tap callback.
    private let stateLock = NSLock()
    private var activeGeneration: UInt64 = 0
    private var tapRunning = false
    private var pcmCallback: AstrorderVoicePCMCallback?
    private var stateCallback: AstrorderVoiceStateCallback?
    private var converter: AVAudioConverter?
    private var targetFormat: AVAudioFormat?

    // Owned exclusively by captureQueue.
    private var engine: AVAudioEngine?
    private var sessionActive = false
    private var observerTokens: [NSObjectProtocol] = []

    func start(
        pcmCB: AstrorderVoicePCMCallback?,
        stateCB: AstrorderVoiceStateCallback?
    ) -> Int32 {
        stateLock.lock()
        activeGeneration &+= 1
        let gen = activeGeneration
        tapRunning = false
        pcmCallback = pcmCB
        stateCallback = stateCB
        converter = nil
        targetFormat = nil
        stateLock.unlock()

        // Never block the UI main thread with AVAudioSession/AVAudioEngine teardown.
        captureQueue.async { [weak self] in
            guard let self else { return }
            self.teardownOnQueue(deactivateSession: true)
            guard self.isCurrent(gen) else { return }
            self.requestPermissionAndStartOnQueue(generation: gen)
        }
        return 0
    }

    func stop() {
        stateLock.lock()
        activeGeneration &+= 1
        let wasRunning = tapRunning
        tapRunning = false
        let cb = stateCallback
        pcmCallback = nil
        stateCallback = nil
        converter = nil
        targetFormat = nil
        stateLock.unlock()

        captureQueue.async { [weak self] in
            guard let self else { return }
            self.teardownOnQueue(deactivateSession: true)
        }
        if wasRunning, let cb {
            cb(AstrorderVoiceStateCode.stopped.rawValue, nil)
        }
    }

    private func isCurrent(_ gen: UInt64) -> Bool {
        stateLock.lock()
        let ok = (activeGeneration == gen)
        stateLock.unlock()
        return ok
    }

    private func isAnyCaptureRunning() -> Bool {
        stateLock.lock()
        let active = tapRunning
        stateLock.unlock()
        return active
    }

    private func requestPermissionAndStartOnQueue(generation gen: UInt64) {
        let onDecision: (Bool) -> Void = { [weak self] granted in
            guard let self else { return }
            self.captureQueue.async {
                guard self.isCurrent(gen) else { return }
                if !granted {
                    self.failAndTeardownOnQueue(
                        generation: gen,
                        code: .permissionDenied,
                        message: "请在 iOS 设置中允许星序访问麦克风",
                        deactivateSession: false
                    )
                    return
                }
                self.startEngineOnQueue(generation: gen)
            }
        }

        if #available(iOS 17.0, *) {
            switch AVAudioApplication.shared.recordPermission {
            case .granted:
                onDecision(true)
            case .denied:
                onDecision(false)
            case .undetermined:
                AVAudioApplication.requestRecordPermission(completionHandler: onDecision)
            @unknown default:
                AVAudioApplication.requestRecordPermission(completionHandler: onDecision)
            }
        } else {
            let session = AVAudioSession.sharedInstance()
            switch session.recordPermission {
            case .granted:
                onDecision(true)
            case .denied:
                onDecision(false)
            case .undetermined:
                session.requestRecordPermission(onDecision)
            @unknown default:
                session.requestRecordPermission(onDecision)
            }
        }
    }

    private func startEngineOnQueue(generation gen: UInt64) {
        guard isCurrent(gen) else { return }

        let session = AVAudioSession.sharedInstance()
        do {
            // Keep .mixWithOthers for short hold-to-talk dictation so music widgets aren't stolen.
            let optSets: [AVAudioSession.CategoryOptions] = [
                [.defaultToSpeaker, .allowBluetooth, .mixWithOthers],
                [.defaultToSpeaker, .mixWithOthers],
                [.mixWithOthers],
                [],
            ]
            var configured = false
            var lastErr: Error?
            for opts in optSets {
                do {
                    try session.setCategory(.playAndRecord, mode: .measurement, options: opts)
                    configured = true
                    break
                } catch {
                    lastErr = error
                }
            }
            if !configured, let lastErr {
                throw lastErr
            }
            guard isCurrent(gen) else { return }
            try session.setActive(true, options: [])
            sessionActive = true
        } catch {
            failAndTeardownOnQueue(
                generation: gen,
                code: .error,
                message: "无法启动 iOS 音频会话: \(error.localizedDescription)",
                deactivateSession: true
            )
            return
        }

        guard isCurrent(gen) else {
            teardownOnQueue(deactivateSession: true)
            return
        }

        let newEngine = AVAudioEngine()
        let inputNode = newEngine.inputNode
        let hwFormat = inputNode.outputFormat(forBus: 0)
        guard hwFormat.sampleRate > 0, hwFormat.channelCount > 0 else {
            failAndTeardownOnQueue(
                generation: gen,
                code: .error,
                message: "未检测到可用的麦克风输入格式",
                deactivateSession: true
            )
            return
        }

        guard let outFormat = AVAudioFormat(
            commonFormat: .pcmFormatInt16,
            sampleRate: 16000,
            channels: 1,
            interleaved: true
        ) else {
            failAndTeardownOnQueue(
                generation: gen,
                code: .error,
                message: "无法初始化 16kHz PCM 输出格式",
                deactivateSession: true
            )
            return
        }

        guard let conv = AVAudioConverter(from: hwFormat, to: outFormat) else {
            failAndTeardownOnQueue(
                generation: gen,
                code: .error,
                message: "无法创建音频重采样转换器",
                deactivateSession: true
            )
            return
        }

        guard isCurrent(gen) else {
            teardownOnQueue(deactivateSession: true)
            return
        }

        engine = newEngine
        stateLock.lock()
        guard activeGeneration == gen else {
            stateLock.unlock()
            engine = nil
            teardownOnQueue(deactivateSession: true)
            return
        }
        converter = conv
        targetFormat = outFormat
        tapRunning = true
        stateLock.unlock()

        // ~100ms chunks at hardware sample rate
        let tapFrames = AVAudioFrameCount(max(1024, Int(hwFormat.sampleRate * 0.1)))
        inputNode.installTap(onBus: 0, bufferSize: tapFrames, format: hwFormat) { [weak self] buffer, _ in
            self?.handleTapBuffer(buffer, generation: gen)
        }

        registerAudioObserversOnQueue(engine: newEngine, generation: gen)

        newEngine.prepare()
        do {
            try newEngine.start()
        } catch {
            failAndTeardownOnQueue(
                generation: gen,
                code: .error,
                message: "启动麦克风采集失败: \(error.localizedDescription)",
                deactivateSession: true
            )
            return
        }

        // Re-check generation after start() to eliminate any orphan AVAudioEngine or leaked idleTimer.
        guard isCurrent(gen) else {
            teardownOnQueue(deactivateSession: true)
            return
        }

        DispatchQueue.main.async { [weak self] in
            guard let self, self.isCurrent(gen), self.isAnyCaptureRunning() else { return }
            UIApplication.shared.isIdleTimerDisabled = true
        }
        emitState(.recording, message: nil, generation: gen)
    }

    private func registerAudioObserversOnQueue(engine eng: AVAudioEngine, generation gen: UInt64) {
        unregisterAudioObserversOnQueue()
        let nc = NotificationCenter.default
        let session = AVAudioSession.sharedInstance()

        let interruptToken = nc.addObserver(
            forName: AVAudioSession.interruptionNotification,
            object: session,
            queue: nil
        ) { [weak self] note in
            guard let self else { return }
            let rawType = note.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt
            let type = rawType.flatMap(AVAudioSession.InterruptionType.init(rawValue:))
            guard type == .began else { return }
            self.captureQueue.async {
                guard self.isCurrent(gen), self.engine != nil else { return }
                self.failAndTeardownOnQueue(
                    generation: gen,
                    code: .error,
                    message: "录音已被系统音频中断，请重试",
                    deactivateSession: false
                )
            }
        }

        let routeToken = nc.addObserver(
            forName: AVAudioSession.routeChangeNotification,
            object: session,
            queue: nil
        ) { [weak self] note in
            guard let self else { return }
            let rawReason = note.userInfo?[AVAudioSessionRouteChangeReasonKey] as? UInt
            let reason = rawReason.flatMap(AVAudioSession.RouteChangeReason.init(rawValue:))
            guard reason == .oldDeviceUnavailable || reason == .noSuitableRouteForCategory else { return }
            self.captureQueue.async {
                guard self.isCurrent(gen), self.engine != nil else { return }
                self.failAndTeardownOnQueue(
                    generation: gen,
                    code: .error,
                    message: "音频输入设备已变更，请重新按住说话",
                    deactivateSession: true
                )
            }
        }

        let configToken = nc.addObserver(
            forName: NSNotification.Name.AVAudioEngineConfigurationChange,
            object: eng,
            queue: nil
        ) { [weak self] _ in
            guard let self else { return }
            self.captureQueue.async {
                guard self.isCurrent(gen), self.engine != nil else { return }
                self.failAndTeardownOnQueue(
                    generation: gen,
                    code: .error,
                    message: "音频路由配置已切换，请重新按住说话",
                    deactivateSession: true
                )
            }
        }

        observerTokens = [interruptToken, routeToken, configToken]
    }

    private func unregisterAudioObserversOnQueue() {
        guard !observerTokens.isEmpty else { return }
        let nc = NotificationCenter.default
        for token in observerTokens {
            nc.removeObserver(token)
        }
        observerTokens.removeAll()
    }

    private func handleTapBuffer(_ buffer: AVAudioPCMBuffer, generation gen: UInt64) {
        stateLock.lock()
        guard tapRunning, activeGeneration == gen,
              let conv = converter,
              let outFormat = targetFormat,
              let cb = pcmCallback else {
            stateLock.unlock()
            return
        }
        stateLock.unlock()

        let ratio = outFormat.sampleRate / buffer.format.sampleRate
        let outCap = AVAudioFrameCount(max(256, ceil(Double(buffer.frameLength) * ratio) + 64))
        guard let outBuffer = AVAudioPCMBuffer(pcmFormat: outFormat, frameCapacity: outCap) else {
            return
        }

        var consumed = false
        var convError: NSError?
        let status = conv.convert(to: outBuffer, error: &convError) { _, outStatus in
            if consumed {
                outStatus.pointee = .noDataNow
                return nil
            }
            consumed = true
            outStatus.pointee = .haveData
            return buffer
        }

        if status == .error || convError != nil || outBuffer.frameLength == 0 {
            return
        }
        guard let int16Ptr = outBuffer.int16ChannelData?[0] else {
            return
        }
        let byteLen = Int32(outBuffer.frameLength) * Int32(MemoryLayout<Int16>.size)
        if byteLen <= 0 {
            return
        }
        int16Ptr.withMemoryRebound(to: UInt8.self, capacity: Int(byteLen)) { bytePtr in
            cb(bytePtr, byteLen)
        }
    }

    private func teardownOnQueue(deactivateSession: Bool) {
        unregisterAudioObserversOnQueue()

        stateLock.lock()
        tapRunning = false
        converter = nil
        targetFormat = nil
        stateLock.unlock()

        if let eng = engine {
            engine = nil
            eng.inputNode.removeTap(onBus: 0)
            eng.stop()
        }
        if sessionActive {
            sessionActive = false
            if deactivateSession {
                try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
            }
        }
        DispatchQueue.main.async { [weak self] in
            guard let self, !self.isAnyCaptureRunning() else { return }
            UIApplication.shared.isIdleTimerDisabled = false
        }
    }

    private func failAndTeardownOnQueue(
        generation gen: UInt64,
        code: AstrorderVoiceStateCode,
        message: String,
        deactivateSession: Bool
    ) {
        stateLock.lock()
        let cb: AstrorderVoiceStateCallback?
        if activeGeneration == gen {
            activeGeneration &+= 1
            cb = stateCallback
            pcmCallback = nil
            stateCallback = nil
            tapRunning = false
            converter = nil
            targetFormat = nil
        } else {
            cb = nil
        }
        stateLock.unlock()

        teardownOnQueue(deactivateSession: deactivateSession)

        guard let cb else { return }
        message.withCString { cstr in
            cb(code.rawValue, UnsafeMutablePointer(mutating: cstr))
        }
    }

    private func emitState(_ code: AstrorderVoiceStateCode, message: String?, generation gen: UInt64) {
        stateLock.lock()
        let cb = (activeGeneration == gen) ? stateCallback : nil
        stateLock.unlock()
        guard let cb else { return }
        if let message {
            message.withCString { cstr in
                cb(code.rawValue, UnsafeMutablePointer(mutating: cstr))
            }
        } else {
            cb(code.rawValue, nil)
        }
    }
}

@_cdecl("astrorder_ios_voice_start")
public func astrorder_ios_voice_start(
    _ pcmCB: AstrorderVoicePCMCallback?,
    _ stateCB: AstrorderVoiceStateCallback?
) -> Int32 {
    return AstrorderVoiceCapture.shared.start(pcmCB: pcmCB, stateCB: stateCB)
}

@_cdecl("astrorder_ios_voice_stop")
public func astrorder_ios_voice_stop() {
    AstrorderVoiceCapture.shared.stop()
}
