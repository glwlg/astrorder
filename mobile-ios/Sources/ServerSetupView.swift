import SwiftUI
import UIKit

struct ServerSetupView: View {
    @ObservedObject var store: ServerConfigStore
    @ObservedObject private var notificationManager = NotificationManager.shared
    @ObservedObject private var networkMonitor = NetworkMonitor.shared
    @ObservedObject private var smartRoute = SmartRouteManager.shared

    let isSheet: Bool
    let currentURL: URL?
    let onConnect: (ServerProfile, URL) -> Void
    let onReload: (() -> Void)?
    let onGoHome: (() -> Void)?
    let onClearCache: ((Bool) -> Void)?
    var onSmartRouteChanged: (() -> Void)? = nil

    @Environment(\.dismiss) private var dismiss

    @State private var urlInput: String = ""
    @State private var lanUrlInput: String = ""
    @State private var activeLanEdit: String = ""
    @State private var nameInput: String = ""
    @State private var trustSelfSigned: Bool = false
    @State private var validationError: String? = nil
    @State private var showQRScanner: Bool = false
    @State private var showResetConfirm: Bool = false
    @State private var statusBanner: String? = nil

    var body: some View {
        NavigationStack {
            List {
                if !isSheet {
                    onboardingHeaderSection
                }

                addServerSection

                if !store.profiles.isEmpty {
                    savedServersSection
                }

                nativeOptionsSection
                privacySecuritySection

                if isSheet {
                    quickActionsSection
                }

                tipsFooterSection
            }
            .listStyle(.insetGrouped)
            .navigationTitle(isSheet ? "星序原生设置" : "连接星序")
            .navigationBarTitleDisplayMode(isSheet ? .inline : .large)
            .toolbar {
                if isSheet {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button("完成") { dismiss() }
                            .fontWeight(.semibold)
                    }
                }
            }
            .onAppear {
                notificationManager.refreshStatus()
                activeLanEdit = store.activeProfile?.lanURL ?? ""
            }
            .sheet(isPresented: $showQRScanner) {
                QRScannerSheet { payload in
                    handleScannedPayload(payload)
                }
            }
            .confirmationDialog(
                "将清除所有登录态、Cookie 与本地缓存，是否继续？",
                isPresented: $showResetConfirm,
                titleVisibility: .visible
            ) {
                Button("重置全部站点数据", role: .destructive) {
                    onClearCache?(true)
                    statusBanner = "已重置站点数据"
                }
                Button("取消", role: .cancel) {}
            }
        }
    }

    private var onboardingHeaderSection: some View {
        Section {
            VStack(spacing: 12) {
                Image("BrandMark")
                    .resizable()
                    .scaledToFit()
                    .frame(width: 72, height: 72)
                    .shadow(color: Color.accentColor.opacity(0.25), radius: 14, y: 6)

                Text("星序 · Astrorder")
                    .font(.title2.weight(.bold))

                Text("输入或扫描电脑端「设置 → 网络与远程访问」中的星序直连二维码即可接入。后续服务端升级自动同步，无需重装 IPA。")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 10)
        }
        .listRowBackground(Color.clear)
    }

    private var addServerSection: some View {
        Section {
            TextField("例如：https://astrorder.example.com 或 192.168.1.8:30001", text: $urlInput)
                .keyboardType(.URL)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .submitLabel(.go)
                .onSubmit { connectTypedServer() }

            TextField("同 Wi-Fi 局域网加速地址（可选，如 192.168.1.50:30001）", text: $lanUrlInput)
                .keyboardType(.URL)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()

            TextField("备注名称（可选，如：家里电脑 / 公司节点）", text: $nameInput)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()

            Toggle("信任自签名 HTTPS 证书", isOn: $trustSelfSigned)

            if let validationError {
                Text(validationError)
                    .font(.footnote)
                    .foregroundStyle(.red)
            }

            if let statusBanner {
                Text(statusBanner)
                    .font(.footnote)
                    .foregroundStyle(.green)
            }

            HStack(spacing: 12) {
                Button {
                    showQRScanner = true
                } label: {
                    Label("扫码接入", systemImage: "qrcode.viewfinder")
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(.bordered)
                .controlSize(.large)

                Button {
                    connectTypedServer()
                } label: {
                    Label("连接进入", systemImage: "arrow.right.circle.fill")
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(.borderedProminent)
                .controlSize(.large)
                .disabled(urlInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
            .padding(.vertical, 4)
        } header: {
            Text(isSheet ? "添加或切换星序地址" : "星序服务器地址")
        } footer: {
            Text("支持公网 HTTPS、Tailscale / 局域网 IP，也支持直接扫电脑端直连二维码或登录码。")
        }
    }

    private var savedServersSection: some View {
        Section("已保存的服务器") {
            ForEach(store.profiles) { profile in
                let isActive = store.activeProfile?.id == profile.id
                Button {
                    if let url = store.activate(profile) {
                        onConnect(profile, url)
                        if isSheet { dismiss() }
                    }
                } label: {
                    HStack(spacing: 12) {
                        VStack(alignment: .leading, spacing: 3) {
                            HStack(spacing: 6) {
                                Text(profile.name)
                                    .font(.body.weight(.medium))
                                    .foregroundStyle(.primary)
                                if profile.trustSelfSignedTLS {
                                    Text("自签证书")
                                        .font(.caption2.weight(.semibold))
                                        .padding(.horizontal, 6)
                                        .padding(.vertical, 2)
                                        .background(Color.orange.opacity(0.15), in: Capsule())
                                        .foregroundStyle(.orange)
                                }
                            }
                            Text(profile.baseURL)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                            if let lan = profile.lanURL, !lan.isEmpty {
                                Text("局域网加速：\(lan)")
                                    .font(.caption2)
                                    .foregroundStyle(.teal)
                                    .lineLimit(1)
                            }
                        }
                        Spacer()
                        if isActive {
                            Image(systemName: "checkmark.circle.fill")
                                .foregroundStyle(Color.accentColor)
                        }
                    }
                }
            }
            .onDelete { offsets in
                let ids = offsets.map { store.profiles[$0].id }
                for id in ids {
                    store.remove(id: id)
                }
            }
        }
    }

    private var nativeOptionsSection: some View {
        Section {
            // Native iOS System Notification status & quick action
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text("iOS 原生系统通知与角标")
                    Text(notificationStatusSubtitle)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                Spacer()
                switch notificationManager.authorizationStatus {
                case .authorized, .provisional, .ephemeral:
                    Button("发送测试") {
                        notificationManager.scheduleNotification(
                            id: "astrorder-native-test-\(Int(Date().timeIntervalSince1970))",
                            title: "星序 · 原生通知已就绪",
                            body: "待审批、任务完成与失败提醒都会通过 iOS 系统横幅推送。",
                            targetPath: "/mobile",
                            forceForeground: true
                        ) { ok in
                            statusBanner = ok ? "测试通知已发送" : "发送测试通知失败"
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                case .denied:
                    Button("去系统开启") {
                        if let url = URL(string: UIApplication.openSettingsURLString) {
                            UIApplication.shared.open(url)
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                default:
                    Button("立即开启") {
                        notificationManager.requestPermission { state in
                            statusBanner = state == "granted" ? "已开启 iOS 原生通知" : "未获得通知权限"
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.small)
                }
            }

            Toggle(isOn: $store.voiceBackgroundKeepAlive) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("语音与识海后台音频保活")
                    Text("仅在进入识海语音或会议录音时按需启用音频会话，常态不干扰蓝牙听歌")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
            .onChange(of: store.voiceBackgroundKeepAlive) { enabled in
                AudioSessionManager.shared.setKeepAlivePreference(enabled)
            }

            Toggle(isOn: $store.hideKeyboardAccessoryBar) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("隐藏键盘上方工具栏")
                    Text("移除 WebKit 默认的 < > 完成灰条，恢复原生聊天输入手感")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }

            Toggle(isOn: $store.openMobileEntryByDefault) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("默认进入移动工作台 (/mobile)")
                    Text("关闭后加载根路径，由服务端按屏幕宽度自动适配")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }

            if let active = store.activeProfile {
                VStack(alignment: .leading, spacing: 8) {
                    HStack {
                        Text("同 Wi-Fi 局域网自动加速")
                            .font(.body)
                        Spacer()
                        Text(smartRoute.isUsingLAN ? "当前：局域网直连" : "当前：主地址")
                            .font(.caption2.weight(.semibold))
                            .padding(.horizontal, 7)
                            .padding(.vertical, 2)
                            .background((smartRoute.isUsingLAN ? Color.teal : Color.secondary).opacity(0.14), in: Capsule())
                            .foregroundStyle(smartRoute.isUsingLAN ? .teal : .secondary)
                    }
                    Text("绑定家里局域网 IP 后，连 Wi-Fi 自动 650ms 探测走局域网直连，出门切 5G 无缝回落公网穿透地址。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    HStack(spacing: 8) {
                        TextField("例如：192.168.1.50:30001（留空清除）", text: $activeLanEdit)
                            .keyboardType(.URL)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .textFieldStyle(.roundedBorder)
                            .font(.footnote)
                        Button("保存") {
                            if store.updateLanURL(activeLanEdit, for: active.id) {
                                activeLanEdit = store.activeProfile?.lanURL ?? ""
                                statusBanner = activeLanEdit.isEmpty ? "已清除局域网加速地址" : "已绑定局域网加速地址，正在探测"
                                onSmartRouteChanged?()
                            } else {
                                validationError = "局域网加速地址格式无效"
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.small)
                    }
                }
                .padding(.vertical, 2)

                Toggle(isOn: Binding(
                    get: { active.trustSelfSignedTLS },
                    set: { next in
                        store.updateTrustSelfSigned(next, for: active.id)
                    }
                )) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("当前服务器信任自签 HTTPS")
                        Text(active.baseURL)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            }
        } header: {
            Text("原生能力选项")
        }
    }

    private var notificationStatusSubtitle: String {
        switch notificationManager.authorizationStatus {
        case .authorized, .provisional, .ephemeral:
            return "已授权 · 实时同步审批、任务提醒与图标红点"
        case .denied:
            return "系统设置中已关闭通知，点击右侧前往开启"
        default:
            return "开启后可接收原生横幅通知并点击直达会话"
        }
    }

    private var privacySecuritySection: some View {
        Section {
            Toggle(isOn: $store.biometricLockEnabled) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("\(BiometricLockManager.shared.biometricDisplayName)应用锁")
                    Text("冷启动或切至后台超过 30 秒后自动锁定，保护会话与审批安全")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
            .onChange(of: store.biometricLockEnabled) { enabled in
                if !enabled {
                    BiometricLockManager.shared.unlockWithoutLock()
                }
            }

            Toggle(isOn: $store.privacyBlurInSwitcher) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("后台切屏隐私模糊")
                    Text("上滑多任务切屏时自动以毛玻璃遮罩隐藏对话与审批内容")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
        } header: {
            Text("安全与隐私")
        }
    }

    private var quickActionsSection: some View {
        Section("当前会话操作") {
            LabeledContent("当前网络") {
                HStack(spacing: 6) {
                    Circle()
                        .fill(networkMonitor.isOnline ? Color.green : Color.orange)
                        .frame(width: 8, height: 8)
                    Text(networkMonitor.displayLabel)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }

            if let currentURL {
                LabeledContent("当前页面") {
                    Text(currentURL.absoluteString)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
            }

            Button {
                onReload?()
                dismiss()
            } label: {
                Label("刷新当前页面", systemImage: "arrow.clockwise")
            }

            Button {
                onGoHome?()
                dismiss()
            } label: {
                Label("返回星序首页", systemImage: "house")
            }

            Button {
                showQRScanner = true
            } label: {
                Label("扫描星序直连 / 登录二维码", systemImage: "qrcode.viewfinder")
            }

            Button {
                onClearCache?(false)
                statusBanner = "已清理静态缓存并保留登录态"
            } label: {
                Label("清理缓存（保留登录态）", systemImage: "trash")
            }

            Button(role: .destructive) {
                showResetConfirm = true
            } label: {
                Label("重置全部站点数据（含登录态）", systemImage: "exclamationmark.arrow.triangle.2.circlepath")
            }
        }
    }

    private var tipsFooterSection: some View {
        Section {
            let version = Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "0.1"
            let build = Bundle.main.infoDictionary?["CFBundleVersion"] as? String ?? "1"
            LabeledContent("原生壳版本", value: "v\(version) (\(build))")
        } footer: {
            Text("快捷入口：支持长按桌面星序图标直达识海语音/待办/扫码、Siri 快捷指令（「用星序打开识海语音」），单点顶部状态栏可回到顶部，双击状态栏或三指轻点随时打开原生设置。")
        }
    }

    private func connectTypedServer() {
        validationError = nil
        statusBanner = nil
        guard let result = store.upsertAndActivate(
            rawInput: urlInput,
            customName: nameInput,
            lanInput: lanUrlInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : lanUrlInput,
            trustSelfSignedTLS: trustSelfSigned
        ) else {
            validationError = "请输入有效的 http:// 或 https:// 星序地址"
            return
        }
        urlInput = ""
        lanUrlInput = ""
        nameInput = ""
        onConnect(result.profile, result.launchURL)
        if isSheet {
            dismiss()
        }
    }

    private func handleScannedPayload(_ payload: String) {
        validationError = nil
        statusBanner = nil
        guard let result = store.upsertAndActivate(
            rawInput: payload,
            customName: nameInput.isEmpty ? nil : nameInput,
            trustSelfSignedTLS: trustSelfSigned ? true : nil
        ) else {
            validationError = "未能从二维码识别有效的星序地址：\(payload.prefix(80))"
            return
        }
        onConnect(result.profile, result.launchURL)
        if isSheet {
            dismiss()
        }
    }
}
