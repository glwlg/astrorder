import AppIntents
import Foundation

struct OpenNoosphereVoiceIntent: AppIntent {
    static var title: LocalizedStringResource = "打开星序识海语音"
    static var description = IntentDescription("立即进入星序识海全屏实时语音对话模式。")
    static var openAppWhenRun: Bool = true

    @MainActor
    func perform() async throws -> some IntentResult {
        DeepLinkRouter.shared.dispatch(.path("/mobile/noosphere/voice"))
        return .result()
    }
}

struct OpenApprovalsInboxIntent: AppIntent {
    static var title: LocalizedStringResource = "查看星序待办与审批"
    static var description = IntentDescription("直接打开星序移动端的待办与审批收件箱。")
    static var openAppWhenRun: Bool = true

    @MainActor
    func perform() async throws -> some IntentResult {
        DeepLinkRouter.shared.dispatch(.path("/mobile/inbox"))
        return .result()
    }
}

struct OpenNoosphereOverviewIntent: AppIntent {
    static var title: LocalizedStringResource = "打开星序识海"
    static var description = IntentDescription("打开星序识海记忆与决策总览。")
    static var openAppWhenRun: Bool = true

    @MainActor
    func perform() async throws -> some IntentResult {
        DeepLinkRouter.shared.dispatch(.path("/mobile/noosphere"))
        return .result()
    }
}

struct OpenQRScannerIntent: AppIntent {
    static var title: LocalizedStringResource = "星序扫码登录电脑"
    static var description = IntentDescription("呼出星序原生扫码器，扫码登录电脑端或切换服务器。")
    static var openAppWhenRun: Bool = true

    @MainActor
    func perform() async throws -> some IntentResult {
        DeepLinkRouter.shared.dispatch(.scanQR)
        return .result()
    }
}

struct AstrorderShortcutsProvider: AppShortcutsProvider {
    static var appShortcuts: [AppShortcut] {
        AppShortcut(
            intent: OpenNoosphereVoiceIntent(),
            phrases: [
                "用\(.applicationName)打开识海语音",
                "打开\(.applicationName)语音"
            ]
        )
        AppShortcut(
            intent: OpenApprovalsInboxIntent(),
            phrases: [
                "用\(.applicationName)查看待审批",
                "打开\(.applicationName)收件箱"
            ]
        )
        AppShortcut(
            intent: OpenNoosphereOverviewIntent(),
            phrases: [
                "打开\(.applicationName)识海"
            ]
        )
        AppShortcut(
            intent: OpenQRScannerIntent(),
            phrases: [
                "用\(.applicationName)扫码登录"
            ]
        )
    }
}
