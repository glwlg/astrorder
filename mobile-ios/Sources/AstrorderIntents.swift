import AppIntents
import Foundation

// MARK: - Foreground Open-Page Intents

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

// MARK: - Headless Background Siri Intents (openAppWhenRun = false)

struct CreateTodoIntent: AppIntent {
    static var title: LocalizedStringResource = "星序记待办"
    static var description = IntentDescription("无需打开 App，直接通过 Siri 向星序记录一条待办事项。")
    static var openAppWhenRun: Bool = false

    @Parameter(title: "待办内容", requestValueDialog: IntentDialog("请说要记录的待办内容"))
    var text: String

    func perform() async throws -> some IntentResult & ProvidesDialog {
        let outcome = await NativeAPIClient.createTodo(text: text)
        return .result(dialog: IntentDialog(stringLiteral: outcome.message))
    }
}

struct TellNoosphereIntent: AppIntent {
    static var title: LocalizedStringResource = "告诉星序识海"
    static var description = IntentDescription("无需打开 App，直接将一句话发送给星序识海总管并播报回复。")
    static var openAppWhenRun: Bool = false

    @Parameter(title: "要说的话", requestValueDialog: IntentDialog("想对星序识海说什么？"))
    var message: String

    func perform() async throws -> some IntentResult & ProvidesDialog {
        let outcome = await NativeAPIClient.sendConciergeUtterance(text: message)
        return .result(dialog: IntentDialog(stringLiteral: outcome.message))
    }
}

struct CheckPendingApprovalsIntent: AppIntent {
    static var title: LocalizedStringResource = "查询星序待审批"
    static var description = IntentDescription("无需打开 App，直接播报星序当前等待确认的审批与决策数量。")
    static var openAppWhenRun: Bool = false

    func perform() async throws -> some IntentResult & ProvidesDialog {
        let outcome = await NativeAPIClient.fetchPendingApprovalSummary()
        return .result(dialog: IntentDialog(stringLiteral: outcome.message))
    }
}

// MARK: - App Shortcuts Registration (iOS 16+)

struct AstrorderShortcutsProvider: AppShortcutsProvider {
    static var appShortcuts: [AppShortcut] {
        AppShortcut(
            intent: CreateTodoIntent(),
            phrases: [
                "让\(.applicationName)记待办",
                "用\(.applicationName)添加待办"
            ]
        )
        AppShortcut(
            intent: TellNoosphereIntent(),
            phrases: [
                "告诉\(.applicationName)识海",
                "给\(.applicationName)传话"
            ]
        )
        AppShortcut(
            intent: CheckPendingApprovalsIntent(),
            phrases: [
                "\(.applicationName)现在有几个待审批",
                "查询\(.applicationName)待审批"
            ]
        )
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
