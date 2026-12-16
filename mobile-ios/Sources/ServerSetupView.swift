import SwiftUI

struct ServerSetupView: View {
    @ObservedObject var store: ServerConfigStore
    let isSheet: Bool
    let currentURL: URL?
    let onConnect: (ServerProfile, URL) -> Void
    let onReload: (() -> Void)?
    let onGoHome: (() -> Void)?
    let onClearCache: ((Bool) -> Void)?

    @Environment(\.dismiss) private var dismiss

    @State private var urlInput: String = ""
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

                Text("输入你部署的星序服务地址，或直接扫描桌面端二维码一键接入。后续星序服务端升级时，本 App 会自动同步最新版界面，无需重新自签。")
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
            Text("支持公网 HTTPS、Tailscale / 局域网 IP，也支持直接扫星序桌面端生成的登录二维码。")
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
            Toggle(isOn: $store.voiceBackgroundKeepAlive) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("语音与识海后台音频保活")
                    Text("启用 iOS 音频会话，切屏或锁屏时保持语音播报与通话连接")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
            .onChange(of: store.voiceBackgroundKeepAlive) { enabled in
                AudioSessionManager.shared.apply(keepAlive: enabled)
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

    private var quickActionsSection: some View {
        Section("当前会话操作") {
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
                Label("扫描桌面登录 / 配对二维码", systemImage: "qrcode.viewfinder")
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
            Text("快捷手势：进入星序全屏界面后，三指轻点屏幕任意位置或双击顶部状态栏，即可随时唤出此设置面板。")
        }
    }

    private func connectTypedServer() {
        validationError = nil
        statusBanner = nil
        guard let result = store.upsertAndActivate(
            rawInput: urlInput,
            customName: nameInput,
            trustSelfSignedTLS: trustSelfSigned
        ) else {
            validationError = "请输入有效的 http:// 或 https:// 星序地址"
            return
        }
        urlInput = ""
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
