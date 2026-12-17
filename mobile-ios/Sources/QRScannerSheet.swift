import SwiftUI
import AVFoundation
import UIKit

struct QRScannerSheet: View {
    let onScanned: (String) -> Void
    @Environment(\.dismiss) private var dismiss

    @State private var authStatus: AVAuthorizationStatus = AVCaptureDevice.authorizationStatus(for: .video)
    @State private var torchOn = false
    @State private var cameraUnavailable = false

    var body: some View {
        NavigationStack {
            ZStack {
                Color.black.ignoresSafeArea()

                if cameraUnavailable {
                    VStack(spacing: 14) {
                        Image(systemName: "camera.fill")
                            .font(.system(size: 40))
                            .foregroundStyle(.secondary)
                        Text("当前设备不支持相机扫码")
                            .font(.headline)
                            .foregroundStyle(.white)
                        Text("请返回手动输入或粘贴星序服务器地址。")
                            .font(.subheadline)
                            .foregroundStyle(.gray)
                    }
                    .padding()
                } else if authStatus == .authorized {
                    QRScannerCameraView(
                        torchOn: $torchOn,
                        onUnavailable: { cameraUnavailable = true },
                        onScanned: { payload in
                            let generator = UINotificationFeedbackGenerator()
                            generator.notificationOccurred(.success)
                            onScanned(payload)
                            dismiss()
                        }
                    )
                    .ignoresSafeArea()

                    scannerOverlay
                } else if authStatus == .denied || authStatus == .restricted {
                    VStack(spacing: 16) {
                        Image(systemName: "camera.badge.ellipsis")
                            .font(.system(size: 42))
                            .foregroundStyle(.orange)
                        Text("未开启相机权限")
                            .font(.headline)
                            .foregroundStyle(.white)
                        Text("请在系统设置中允许「星序」访问相机，以便扫描配对或登录二维码。")
                            .font(.subheadline)
                            .foregroundStyle(.gray)
                            .multilineTextAlignment(.center)
                            .padding(.horizontal, 28)
                        Button("前往系统设置") {
                            if let url = URL(string: UIApplication.openSettingsURLString) {
                                UIApplication.shared.open(url)
                            }
                        }
                        .buttonStyle(.borderedProminent)
                    }
                } else {
                    ProgressView("正在请求相机权限…")
                        .tint(.white)
                        .foregroundStyle(.white)
                }
            }
            .navigationTitle("扫描星序二维码")
            .navigationBarTitleDisplayMode(.inline)
            .toolbarColorScheme(.dark, for: .navigationBar)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button("关闭") { dismiss() }
                        .foregroundStyle(.white)
                }
                if authStatus == .authorized && !cameraUnavailable {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button {
                            torchOn.toggle()
                        } label: {
                            Image(systemName: torchOn ? "flashlight.on.fill" : "flashlight.off.fill")
                                .foregroundStyle(torchOn ? .yellow : .white)
                        }
                        .accessibilityLabel(torchOn ? "关闭手电筒" : "打开手电筒")
                    }
                }
            }
            .task {
                if authStatus == .notDetermined {
                    let granted = await AVCaptureDevice.requestAccess(for: .video)
                    authStatus = granted ? .authorized : .denied
                }
            }
        }
    }

    private var scannerOverlay: some View {
        VStack(spacing: 22) {
            Spacer()
            RoundedRectangle(cornerRadius: 20, style: .continuous)
                .strokeBorder(Color.white.opacity(0.85), lineWidth: 2.5)
                .frame(width: 248, height: 248)
                .background(Color.clear)
                .shadow(color: .black.opacity(0.45), radius: 12)
            Text("对准星序服务器地址或桌面端登录二维码")
                .font(.footnote.weight(.medium))
                .foregroundStyle(.white)
                .padding(.horizontal, 14)
                .padding(.vertical, 8)
                .background(.ultraThinMaterial, in: Capsule())
            Spacer()
        }
        .allowsHitTesting(false)
    }
}

private struct QRScannerCameraView: UIViewControllerRepresentable {
    @Binding var torchOn: Bool
    let onUnavailable: () -> Void
    let onScanned: (String) -> Void

    func makeUIViewController(context: Context) -> QRScannerViewController {
        let vc = QRScannerViewController()
        vc.onUnavailable = onUnavailable
        vc.onScanned = onScanned
        return vc
    }

    func updateUIViewController(_ uiViewController: QRScannerViewController, context: Context) {
        uiViewController.setTorch(enabled: torchOn)
    }
}

private final class QRScannerViewController: UIViewController, AVCaptureMetadataOutputObjectsDelegate {
    var onUnavailable: (() -> Void)?
    var onScanned: ((String) -> Void)?

    private let session = AVCaptureSession()
    private var previewLayer: AVCaptureVideoPreviewLayer?
    private var captureDevice: AVCaptureDevice?
    private var didEmit = false

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black
        configureCaptureSession()
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        previewLayer?.frame = view.bounds
    }

    override func viewWillAppear(_ animated: Bool) {
        super.viewWillAppear(animated)
        didEmit = false
        startRunning()
    }

    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        setTorch(enabled: false)
        stopRunning()
    }

    func setTorch(enabled: Bool) {
        guard let device = captureDevice, device.hasTorch else { return }
        do {
            try device.lockForConfiguration()
            device.torchMode = enabled ? .on : .off
            device.unlockForConfiguration()
        } catch {
            // Ignore torch toggle failures
        }
    }

    private func configureCaptureSession() {
        guard let videoDevice = AVCaptureDevice.default(for: .video),
              let videoInput = try? AVCaptureDeviceInput(device: videoDevice),
              session.canAddInput(videoInput) else {
            DispatchQueue.main.async { [weak self] in
                self?.onUnavailable?()
            }
            return
        }

        captureDevice = videoDevice
        session.addInput(videoInput)

        let metadataOutput = AVCaptureMetadataOutput()
        guard session.canAddOutput(metadataOutput) else {
            DispatchQueue.main.async { [weak self] in
                self?.onUnavailable?()
            }
            return
        }
        session.addOutput(metadataOutput)
        metadataOutput.setMetadataObjectsDelegate(self, queue: DispatchQueue.main)
        metadataOutput.metadataObjectTypes = [.qr]

        let preview = AVCaptureVideoPreviewLayer(session: session)
        preview.videoGravity = .resizeAspectFill
        preview.frame = view.bounds
        view.layer.addSublayer(preview)
        previewLayer = preview
    }

    private func startRunning() {
        guard !session.isRunning else { return }
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            self?.session.startRunning()
        }
    }

    private func stopRunning() {
        guard session.isRunning else { return }
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            self?.session.stopRunning()
        }
    }

    func metadataOutput(
        _ output: AVCaptureMetadataOutput,
        didOutput metadataObjects: [AVMetadataObject],
        from connection: AVCaptureConnection
    ) {
        guard !didEmit,
              let readable = metadataObjects.first as? AVMetadataMachineReadableCodeObject,
              let value = readable.stringValue,
              !value.isEmpty else {
            return
        }
        didEmit = true
        stopRunning()
        onScanned?(value)
    }
}
