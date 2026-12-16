# 星序 iOS 原生壳层（Astrorder iOS）

面向自签分发（Sideloadly / AltStore / Feather）与个人开发者的轻量原生 SwiftUI + `WKWebView` 远程壳层工程：

- **免重复打包升级**：首次扫码或输入星序服务器地址后，后续星序服务端与前端更新自动生效，无需重打 IPA。
- **零付费 Entitlement**：不声明 Push Notifications / App Groups / iCloud 等付费开发者专属权限，免费 Apple ID 通过 Sideloadly 可一次签过。
- **原生体验增强**：
  - 完整全屏安全区适配（自动同步 `<meta name="theme-color">` 与深/浅色状态栏）；
  - 原生相机二维码扫描（同时兼容服务器地址与星序桌面端登录二维码 `/auth/qr#...`）；
  - 麦克风 / 相机 / 相册 / 局域网权限内置，信任当前服务器来源自动免重复弹窗；
  - `AVAudioSession` + `UIBackgroundModes: audio` 支持识海实时语音与播报后台音频保活；
  - 可选单服务器「信任自签名 HTTPS 证书」开关，方便局域网自签 HTTPS 使用麦克风与 WebRTC；
  - 原生文件/图片下载调起系统分享表单，外部链接调起 `SFSafariViewController`；
  - 任意全屏界面下**三指轻点屏幕**或**双击顶部状态栏**随时唤出原生设置与服务器切换面板。

## 云端自动打包 IPA（GitHub Actions）

本仓库提供 `.github/workflows/build-ios-ipa.yml`，可在 `macos-latest` 上自动生成未签名 `Astrorder-ios-unsigned.ipa`：

1. 在 GitHub 仓库的 **Actions → Build iOS IPA (Unsigned)** 点击 **Run workflow**（或推送至 `ios/**` 分支自动触发）；
2. 构建完成后从 Workflow Artifacts（或 `ios-preview` 预发布页）下载 `Astrorder-ios-unsigned.ipa`；
3. 将 `.ipa` 拖入 **Sideloadly** 自签安装到 iPhone（开启 Wi-Fi Auto-Refresh 即可后台自动续签）。

## 本地 macOS 手动构建

```bash
brew install xcodegen
xcodegen generate --spec mobile-ios/project.yml
xcodebuild \
  -project mobile-ios/Astrorder.xcodeproj \
  -scheme Astrorder \
  -configuration Release \
  -sdk iphoneos \
  -arch arm64 \
  -derivedDataPath build/ios-derived \
  CODE_SIGNING_ALLOWED=NO \
  CODE_SIGNING_REQUIRED=NO \
  CODE_SIGN_IDENTITY="" \
  DEVELOPMENT_TEAM="" \
  build
mkdir -p build/ipa/Payload
cp -R build/ios-derived/Build/Products/Release-iphoneos/Astrorder.app build/ipa/Payload/
(cd build/ipa && zip -qr ../../Astrorder-ios-unsigned.ipa Payload)
```
