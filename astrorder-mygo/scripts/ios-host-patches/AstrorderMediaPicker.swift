// Native iOS Photo Library (PHPickerViewController) & Camera picker bridge for Astrorder MyGo.
// Compiled into MyGoHost by scripts/build-ios-unsigned.sh and invoked via Host.openFiles sentinel titles.
//
// Hardened against Jetsam OOM & UI freeze (P1-9 / P2-4):
// - Pre-checks AVCaptureDevice.authorizationStatus(for: .video) before opening camera (no black screen).
// - Streams 4K videos in 64KB chunks with 50MB size cap instead of loading full video bytes into heap.
// - Decodes/downscales 48MP photos via ImageIO / background queue (<=2560px) off the main thread.
// - Automatically prunes stale temporary astrorder-picked-* / astrorder-camera-* staging directories.

import AVFoundation
import ImageIO
import PhotosUI
import UIKit
import UniformTypeIdentifiers

final class AstrorderMediaPicker: NSObject, PHPickerViewControllerDelegate, UIImagePickerControllerDelegate, UINavigationControllerDelegate {
    static let shared = AstrorderMediaPicker()

    private static let maxVideoBytes: Int64 = 50 * 1024 * 1024
    private static let maxImageDimension: CGFloat = 2560
    private static let streamChunkSize = 64 * 1024

    private let encodeQueue = DispatchQueue(label: "com.astrorder.media.encode", qos: .userInitiated)
    private var photoPickers: [ObjectIdentifier: Int] = [:]
    private var cameraPickers: [ObjectIdentifier: Int] = [:]

    func openPhotoLibrary(req: Int, multiple: Bool) {
        cleanupStaleTempDirectoriesAsync()

        var config = PHPickerConfiguration(photoLibrary: .shared())
        config.selectionLimit = multiple ? 9 : 1
        config.filter = .any(of: [.images, .videos])
        config.preferredAssetRepresentationMode = .current

        let picker = PHPickerViewController(configuration: config)
        picker.delegate = self
        photoPickers[ObjectIdentifier(picker)] = req
        Host.shared.present(picker)
    }

    func openCamera(req: Int) {
        cleanupStaleTempDirectoriesAsync()

        guard UIImagePickerController.isSourceTypeAvailable(.camera) else {
            Go.send(Event.filesResult(req: req, paths: [], error: "当前设备不支持拍照"))
            return
        }

        switch AVCaptureDevice.authorizationStatus(for: .video) {
        case .authorized:
            presentCameraPicker(req: req)
        case .notDetermined:
            AVCaptureDevice.requestAccess(for: .video) { granted in
                DispatchQueue.main.async {
                    if granted {
                        self.presentCameraPicker(req: req)
                    } else {
                        Go.send(Event.filesResult(req: req, paths: [], error: "未获得相机权限，请在系统设置中开启相机访问"))
                    }
                }
            }
        case .denied, .restricted:
            Go.send(Event.filesResult(req: req, paths: [], error: "相机权限已关闭，请在 iOS 设置中允许星序访问相机"))
        @unknown default:
            Go.send(Event.filesResult(req: req, paths: [], error: "当前无法访问相机，请检查系统权限设置"))
        }
    }

    private func presentCameraPicker(req: Int) {
        let picker = UIImagePickerController()
        picker.sourceType = .camera
        picker.mediaTypes = [UTType.image.identifier]
        picker.delegate = self
        cameraPickers[ObjectIdentifier(picker)] = req
        Host.shared.present(picker)
    }

    // MARK: - PHPickerViewControllerDelegate

    func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
        let req = photoPickers.removeValue(forKey: ObjectIdentifier(picker))
        picker.dismiss(animated: true)
        guard let req else { return }
        if results.isEmpty {
            Go.send(Event.filesResult(req: req, paths: [], error: ""))
            return
        }

        let dir = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
            .appendingPathComponent("astrorder-picked-\(UUID().uuidString)", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)

        let group = DispatchGroup()
        let lock = NSLock()
        var ordered: [(Int, String)] = []
        var firstError = ""

        let recordError: (String) -> Void = { msg in
            guard !msg.isEmpty else { return }
            lock.lock()
            if firstError.isEmpty {
                firstError = msg
            }
            lock.unlock()
        }

        for (index, result) in results.enumerated() {
            let provider = result.itemProvider
            let suggested = sanitizeBaseName(provider.suggestedName ?? "photo-\(index + 1)")

            if provider.hasItemConformingToTypeIdentifier(UTType.movie.identifier) {
                group.enter()
                provider.loadFileRepresentation(forTypeIdentifier: UTType.movie.identifier) { url, err in
                    defer { group.leave() }
                    guard let src = url else {
                        if let err { recordError(err.localizedDescription) }
                        return
                    }
                    let ext = src.pathExtension.isEmpty ? "mov" : src.pathExtension.lowercased()
                    let dst = dir.appendingPathComponent("\(suggested)-\(index + 1).\(ext)")
                    do {
                        try Self.streamCopyFile(from: src, to: dst, maxBytes: Self.maxVideoBytes)
                        lock.lock()
                        ordered.append((index, dst.path))
                        lock.unlock()
                    } catch {
                        recordError(error.localizedDescription)
                    }
                }
                continue
            }

            if provider.hasItemConformingToTypeIdentifier(UTType.gif.identifier) {
                group.enter()
                provider.loadFileRepresentation(forTypeIdentifier: UTType.gif.identifier) { url, _ in
                    defer { group.leave() }
                    guard let src = url else { return }
                    let dst = dir.appendingPathComponent("\(suggested)-\(index + 1).gif")
                    if (try? Self.streamCopyFile(from: src, to: dst, maxBytes: Self.maxVideoBytes)) != nil {
                        lock.lock()
                        ordered.append((index, dst.path))
                        lock.unlock()
                    }
                }
                continue
            }

            if provider.hasItemConformingToTypeIdentifier(UTType.image.identifier) {
                group.enter()
                provider.loadFileRepresentation(forTypeIdentifier: UTType.image.identifier) { url, _ in
                    guard let src = url else {
                        group.leave()
                        return
                    }
                    // Copy out immediately because PHPicker removes `src` when this callback returns;
                    // then downsample/encode on encodeQueue without holding a 48MP bitmap on main thread.
                    let rawExt = src.pathExtension.isEmpty ? "img" : src.pathExtension.lowercased()
                    let staged = dir.appendingPathComponent("raw-\(index + 1).\(rawExt)")
                    let copied = (try? Self.streamCopyFile(from: src, to: staged, maxBytes: Self.maxVideoBytes)) != nil
                    if !copied {
                        group.leave()
                        return
                    }
                    self.encodeQueue.async {
                        defer {
                            try? FileManager.default.removeItem(at: staged)
                            group.leave()
                        }
                        autoreleasepool {
                            if rawExt == "png",
                               let attrs = try? FileManager.default.attributesOfItem(atPath: staged.path),
                               let sz = attrs[.size] as? NSNumber,
                               sz.int64Value <= 8 * 1024 * 1024 {
                                let dst = dir.appendingPathComponent("\(suggested)-\(index + 1).png")
                                try? FileManager.default.removeItem(at: dst)
                                if (try? FileManager.default.moveItem(at: staged, to: dst)) != nil {
                                    lock.lock()
                                    ordered.append((index, dst.path))
                                    lock.unlock()
                                    return
                                }
                            }
                            if let downscaled = Self.downsampledImage(at: staged, maxDimension: Self.maxImageDimension),
                               let jpeg = downscaled.jpegData(compressionQuality: 0.85) {
                                let dst = dir.appendingPathComponent("\(suggested)-\(index + 1).jpg")
                                if (try? jpeg.write(to: dst, options: .atomic)) != nil {
                                    lock.lock()
                                    ordered.append((index, dst.path))
                                    lock.unlock()
                                    return
                                }
                            }
                            let fallbackExt = rawExt == "img" ? "jpg" : rawExt
                            let dst = dir.appendingPathComponent("\(suggested)-\(index + 1).\(fallbackExt)")
                            try? FileManager.default.removeItem(at: dst)
                            if (try? FileManager.default.moveItem(at: staged, to: dst)) != nil {
                                lock.lock()
                                ordered.append((index, dst.path))
                                lock.unlock()
                            }
                        }
                    }
                }
                continue
            }

            if provider.canLoadObject(ofClass: UIImage.self) {
                group.enter()
                provider.loadObject(ofClass: UIImage.self) { obj, _ in
                    guard let img = obj as? UIImage else {
                        group.leave()
                        return
                    }
                    self.encodeQueue.async {
                        defer { group.leave() }
                        autoreleasepool {
                            let normalized = Self.downscaledAndNormalized(img, maxDimension: Self.maxImageDimension)
                            let jpeg = normalized.jpegData(compressionQuality: 0.85)
                            guard let data = jpeg ?? normalized.pngData() else { return }
                            let ext = jpeg != nil ? "jpg" : "png"
                            let dst = dir.appendingPathComponent("\(suggested)-\(index + 1).\(ext)")
                            if (try? data.write(to: dst, options: .atomic)) != nil {
                                lock.lock()
                                ordered.append((index, dst.path))
                                lock.unlock()
                            }
                        }
                    }
                }
            }
        }

        group.notify(queue: .main) {
            let paths = ordered.sorted { $0.0 < $1.0 }.map { $0.1 }
            if paths.isEmpty {
                try? FileManager.default.removeItem(at: dir)
            }
            Go.send(Event.filesResult(req: req, paths: paths, error: paths.isEmpty ? firstError : ""))
        }
    }

    // MARK: - UIImagePickerControllerDelegate (Camera)

    func imagePickerController(_ picker: UIImagePickerController, didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]) {
        let req = cameraPickers.removeValue(forKey: ObjectIdentifier(picker))
        picker.dismiss(animated: true)
        guard let req else { return }
        guard let img = (info[.editedImage] as? UIImage) ?? (info[.originalImage] as? UIImage) else {
            Go.send(Event.filesResult(req: req, paths: [], error: ""))
            return
        }
        // Encode & downscale 12MP-48MP camera captures strictly off the main thread (P1-9).
        encodeQueue.async {
            autoreleasepool {
                let normalized = Self.downscaledAndNormalized(img, maxDimension: Self.maxImageDimension)
                guard let data = normalized.jpegData(compressionQuality: 0.85) else {
                    DispatchQueue.main.async {
                        Go.send(Event.filesResult(req: req, paths: [], error: "拍摄照片编码失败"))
                    }
                    return
                }
                let dir = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
                    .appendingPathComponent("astrorder-camera-\(UUID().uuidString)", isDirectory: true)
                try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
                let dst = dir.appendingPathComponent("camera-\(Int(Date().timeIntervalSince1970)).jpg")
                do {
                    try data.write(to: dst, options: .atomic)
                    DispatchQueue.main.async {
                        Go.send(Event.filesResult(req: req, paths: [dst.path], error: ""))
                    }
                } catch {
                    try? FileManager.default.removeItem(at: dir)
                    DispatchQueue.main.async {
                        Go.send(Event.filesResult(req: req, paths: [], error: error.localizedDescription))
                    }
                }
            }
        }
    }

    func imagePickerControllerDidCancel(_ picker: UIImagePickerController) {
        let req = cameraPickers.removeValue(forKey: ObjectIdentifier(picker))
        picker.dismiss(animated: true)
        if let req {
            Go.send(Event.filesResult(req: req, paths: [], error: ""))
        }
    }

    // MARK: - Helpers

    private func cleanupStaleTempDirectoriesAsync() {
        encodeQueue.async {
            let fm = FileManager.default
            let tmpURL = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
            guard let items = try? fm.contentsOfDirectory(at: tmpURL, includingPropertiesForKeys: [.contentModificationDateKey], options: .skipsHiddenFiles) else {
                return
            }
            let cutoff = Date().addingTimeInterval(-3600)
            for item in items {
                let name = item.lastPathComponent
                guard name.hasPrefix("astrorder-picked-") || name.hasPrefix("astrorder-camera-") else {
                    continue
                }
                if let vals = try? item.resourceValues(forKeys: [.contentModificationDateKey]),
                   let mod = vals.contentModificationDate,
                   mod < cutoff {
                    try? fm.removeItem(at: item)
                }
            }
        }
    }

    private static func streamCopyFile(from src: URL, to dst: URL, maxBytes: Int64) throws {
        let fm = FileManager.default
        if let vals = try? src.resourceValues(forKeys: [.fileSizeKey]),
           let fileSize = vals.fileSize,
           Int64(fileSize) > maxBytes {
            throw NSError(
                domain: "AstrorderMediaPicker",
                code: 413,
                userInfo: [NSLocalizedDescriptionKey: "所选媒体超过 \(maxBytes / (1024 * 1024))MB 限制，请压缩后再试"]
            )
        }
        try? fm.removeItem(at: dst)
        guard fm.createFile(atPath: dst.path, contents: nil, attributes: nil) else {
            throw NSError(domain: "AstrorderMediaPicker", code: 500, userInfo: [NSLocalizedDescriptionKey: "无法创建临时媒体文件"])
        }
        let reader = try FileHandle(forReadingFrom: src)
        let writer = try FileHandle(forWritingTo: dst)
        defer {
            try? reader.close()
            try? writer.close()
        }
        var total: Int64 = 0
        while true {
            var eof = false
            try autoreleasepool {
                guard let chunk = try reader.read(upToCount: streamChunkSize), !chunk.isEmpty else {
                    eof = true
                    return
                }
                total += Int64(chunk.count)
                if total > maxBytes {
                    try? fm.removeItem(at: dst)
                    throw NSError(
                        domain: "AstrorderMediaPicker",
                        code: 413,
                        userInfo: [NSLocalizedDescriptionKey: "所选媒体超过 \(maxBytes / (1024 * 1024))MB 限制，请压缩后再试"]
                    )
                }
                try writer.write(contentsOf: chunk)
            }
            if eof {
                break
            }
        }
    }

    private static func downsampledImage(at url: URL, maxDimension: CGFloat) -> UIImage? {
        let srcOpts: [CFString: Any] = [kCGImageSourceShouldCache: false]
        guard let source = CGImageSourceCreateWithURL(url as CFURL, srcOpts as CFDictionary) else {
            return nil
        }
        let thumbOpts: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceShouldCacheImmediately: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: Int(maxDimension),
        ]
        guard let cgImage = CGImageSourceCreateThumbnailAtIndex(source, 0, thumbOpts as CFDictionary) else {
            return nil
        }
        return UIImage(cgImage: cgImage)
    }

    private func sanitizeBaseName(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { return "photo" }
        let allowed = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "-_"))
        let cleaned = trimmed.unicodeScalars.map { allowed.contains($0) ? Character($0) : "_" }
        let out = String(cleaned).trimmingCharacters(in: CharacterSet(charactersIn: "_"))
        return out.isEmpty ? "photo" : String(out.prefix(40))
    }

    private static func downscaledAndNormalized(_ image: UIImage, maxDimension: CGFloat) -> UIImage {
        let pixelW = image.size.width * image.scale
        let pixelH = image.size.height * image.scale
        let maxSide = max(pixelW, pixelH)
        let scaleFactor: CGFloat = maxSide > maxDimension && maxSide > 0 ? (maxDimension / maxSide) : 1.0
        if image.imageOrientation == .up && scaleFactor >= 0.999 {
            return image
        }
        let targetSize = CGSize(
            width: max(1, floor(pixelW * scaleFactor)),
            height: max(1, floor(pixelH * scaleFactor))
        )
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        let renderer = UIGraphicsImageRenderer(size: targetSize, format: format)
        return renderer.image { _ in
            image.draw(in: CGRect(origin: .zero, size: targetSize))
        }
    }
}
