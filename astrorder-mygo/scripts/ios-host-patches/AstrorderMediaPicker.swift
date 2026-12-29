// Native iOS Photo Library (PHPickerViewController) & Camera picker bridge for Astrorder MyGo.
// Compiled into MyGoHost by scripts/build-ios-unsigned.sh and invoked via Host.openFiles sentinel titles.

import UIKit
import PhotosUI
import UniformTypeIdentifiers

final class AstrorderMediaPicker: NSObject, PHPickerViewControllerDelegate, UIImagePickerControllerDelegate, UINavigationControllerDelegate {
    static let shared = AstrorderMediaPicker()

    private var photoPickers: [ObjectIdentifier: Int] = [:]
    private var cameraPickers: [ObjectIdentifier: Int] = [:]

    func openPhotoLibrary(req: Int, multiple: Bool) {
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
        guard UIImagePickerController.isSourceTypeAvailable(.camera) else {
            openPhotoLibrary(req: req, multiple: false)
            return
        }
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

        for (index, result) in results.enumerated() {
            let provider = result.itemProvider
            let suggested = sanitizeBaseName(provider.suggestedName ?? "photo-\(index + 1)")

            if provider.hasItemConformingToTypeIdentifier(UTType.movie.identifier) {
                group.enter()
                provider.loadFileRepresentation(forTypeIdentifier: UTType.movie.identifier) { url, _ in
                    defer { group.leave() }
                    guard let src = url else { return }
                    let ext = src.pathExtension.isEmpty ? "mov" : src.pathExtension.lowercased()
                    let dst = dir.appendingPathComponent("\(suggested)-\(index + 1).\(ext)")
                    try? FileManager.default.removeItem(at: dst)
                    if (try? FileManager.default.copyItem(at: src, to: dst)) != nil {
                        lock.lock()
                        ordered.append((index, dst.path))
                        lock.unlock()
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
                    try? FileManager.default.removeItem(at: dst)
                    if (try? FileManager.default.copyItem(at: src, to: dst)) != nil {
                        lock.lock()
                        ordered.append((index, dst.path))
                        lock.unlock()
                    }
                }
                continue
            }

            if provider.hasItemConformingToTypeIdentifier(UTType.png.identifier) {
                group.enter()
                provider.loadFileRepresentation(forTypeIdentifier: UTType.png.identifier) { url, _ in
                    defer { group.leave() }
                    guard let src = url else { return }
                    let dst = dir.appendingPathComponent("\(suggested)-\(index + 1).png")
                    try? FileManager.default.removeItem(at: dst)
                    if (try? FileManager.default.copyItem(at: src, to: dst)) != nil {
                        lock.lock()
                        ordered.append((index, dst.path))
                        lock.unlock()
                    }
                }
                continue
            }

            if provider.canLoadObject(ofClass: UIImage.self) {
                group.enter()
                provider.loadObject(ofClass: UIImage.self) { obj, _ in
                    defer { group.leave() }
                    guard let img = obj as? UIImage else { return }
                    let normalized = Self.normalizedOrientation(img)
                    let jpeg = normalized.jpegData(compressionQuality: 0.90)
                    guard let data = jpeg ?? normalized.pngData() else { return }
                    let ext = jpeg != nil ? "jpg" : "png"
                    let dst = dir.appendingPathComponent("\(suggested)-\(index + 1).\(ext)")
                    if (try? data.write(to: dst, options: .atomic)) != nil {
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
                    defer { group.leave() }
                    guard let src = url else { return }
                    if let raw = try? Data(contentsOf: src), let img = UIImage(data: raw) {
                        let normalized = Self.normalizedOrientation(img)
                        if let jpeg = normalized.jpegData(compressionQuality: 0.90) {
                            let dst = dir.appendingPathComponent("\(suggested)-\(index + 1).jpg")
                            if (try? jpeg.write(to: dst, options: .atomic)) != nil {
                                lock.lock()
                                ordered.append((index, dst.path))
                                lock.unlock()
                                return
                            }
                        }
                    }
                    let ext = src.pathExtension.isEmpty ? "jpg" : src.pathExtension.lowercased()
                    let dst = dir.appendingPathComponent("\(suggested)-\(index + 1).\(ext)")
                    try? FileManager.default.removeItem(at: dst)
                    if (try? FileManager.default.copyItem(at: src, to: dst)) != nil {
                        lock.lock()
                        ordered.append((index, dst.path))
                        lock.unlock()
                    }
                }
            }
        }

        group.notify(queue: .main) {
            let paths = ordered.sorted { $0.0 < $1.0 }.map { $0.1 }
            Go.send(Event.filesResult(req: req, paths: paths, error: ""))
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
        let normalized = Self.normalizedOrientation(img)
        guard let data = normalized.jpegData(compressionQuality: 0.90) else {
            Go.send(Event.filesResult(req: req, paths: [], error: "failed to encode captured photo"))
            return
        }
        let dir = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
            .appendingPathComponent("astrorder-camera-\(UUID().uuidString)", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let dst = dir.appendingPathComponent("camera-\(Int(Date().timeIntervalSince1970)).jpg")
        do {
            try data.write(to: dst, options: .atomic)
            Go.send(Event.filesResult(req: req, paths: [dst.path], error: ""))
        } catch {
            Go.send(Event.filesResult(req: req, paths: [], error: error.localizedDescription))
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

    private func sanitizeBaseName(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { return "photo" }
        let allowed = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "-_"))
        let cleaned = trimmed.unicodeScalars.map { allowed.contains($0) ? Character($0) : "_" }
        let out = String(cleaned).trimmingCharacters(in: CharacterSet(charactersIn: "_"))
        return out.isEmpty ? "photo" : String(out.prefix(40))
    }

    private static func normalizedOrientation(_ image: UIImage) -> UIImage {
        if image.imageOrientation == .up { return image }
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        let renderer = UIGraphicsImageRenderer(size: image.size, format: format)
        return renderer.image { _ in
            image.draw(in: CGRect(origin: .zero, size: image.size))
        }
    }
}
