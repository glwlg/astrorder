#!/usr/bin/env python3
"""Applies Astrorder surgical fixes to a staging copy of MyGoHost Swift sources:
1. SurfaceWindow.swift + App.swift: prevents the iOS software keyboard from
   immediately re-opening after dismissal when keyboardWillHide triggers a
   SafeArea relayout and updates caret.Y.
2. Host.swift: routes sentinel openFiles titles (__astrorder_photo_library__ and
   __astrorder_camera__) to native iOS PHPickerViewController / UIImagePickerController.
"""

import os
from pathlib import Path
import stat
import sys


def replace_exact(path: Path, old: str, new: str, label: str) -> None:
    text = path.read_text(encoding="utf-8")
    if new in text:
        return
    if old not in text:
        raise RuntimeError(f"[{path.name}] anchor not found for {label}")
    if text.count(old) != 1:
        raise RuntimeError(f"[{path.name}] anchor matched {text.count(old)} times for {label}")
    path.chmod(path.stat().st_mode | stat.S_IWUSR)
    path.write_text(text.replace(old, new, 1), encoding="utf-8")


def patch_surface_window(src_dir: Path) -> None:
    p = src_dir / "SurfaceWindow.swift"
    replace_exact(
        p,
        "    private var shows = 0\n    private var serial = 0",
        "    private var shows = 0\n    private var serial = 0\n    private var userDismissedKeyboard = false\n    private var frameWanted = false\n    private var displayLinkHoldTicks = 0",
        "userDismissedKeyboard + displayLink state fields",
    )
    replace_exact(
        p,
        """    func requestFrame() { link?.isPaused = false }

    /// The link's rate while the content asks for a frame each refresh.
    private static let displayRate = CAFrameRateRange(minimum: 30, maximum: 120, preferred: 120)

    /// Has the link tick fps times a second while frames follow each other,
    /// or at the display's rate for 0: a ProMotion display then refreshes as
    /// often, and a drawing asking for fewer frames wakes the app no more.
    func setFrameRate(_ fps: Double) {
        let f = Float(fps)
        link?.preferredFrameRateRange = fps > 0 ? CAFrameRateRange(minimum: f, maximum: f, preferred: f) : SurfaceWindow.displayRate
    }

    @objc private func tick() {
        // One frame per request: Go asks again while it animates.
        link?.isPaused = true
        Go.send(Event.frame(id: id))
    }""",
        """    func requestFrame() {
        frameWanted = true
        displayLinkHoldTicks = 18
        link?.isPaused = false
    }

    /// The link's rate while the content asks for a frame each refresh.
    /// Minimum 60Hz keeps ProMotion locked to high-refresh cadence during scroll & fling.
    private static let displayRate = CAFrameRateRange(minimum: 60, maximum: 120, preferred: 120)

    /// Has the link tick fps times a second while frames follow each other,
    /// or at the display's rate for 0: a ProMotion display then refreshes as
    /// often, and a drawing asking for fewer frames wakes the app no more.
    func setFrameRate(_ fps: Double) {
        let f = Float(fps)
        link?.preferredFrameRateRange = fps > 0 ? CAFrameRateRange(minimum: f, maximum: f, preferred: f) : SurfaceWindow.displayRate
    }

    @objc private func tick() {
        // Keep CADisplayLink warm across consecutive scroll/fling frames so ProMotion
        // stays locked at 120Hz VSync without per-frame pause/resume VRR dips.
        if frameWanted {
            frameWanted = false
            displayLinkHoldTicks = 18
            Go.send(Event.frame(id: id))
            return
        }
        if !fingers.isEmpty {
            displayLinkHoldTicks = 18
            return
        }
        if displayLinkHoldTicks > 0 {
            displayLinkHoldTicks -= 1
            return
        }
        link?.isPaused = true
    }""",
        "ProMotion 120Hz CADisplayLink keep-warm",
    )
    replace_exact(
        p,
        """        send(t, "down")
    }
    override func touchesMoved(_ t: Set<UITouch>, with e: UIEvent?) { send(t, "move") }""",
        """        displayLinkHoldTicks = 18
        link?.isPaused = false
        send(t, "down")
    }
    override func touchesMoved(_ t: Set<UITouch>, with e: UIEvent?) {
        displayLinkHoldTicks = 18
        link?.isPaused = false
        send(t, "move")
    }""",
        "touch-driven ProMotion warm-up",
    )
    replace_exact(
        p,
        """        if editing && (!isFirstResponder || c.show != shows) {
            becomeFirstResponder()
        } else if !editing && wasEditing && isFirstResponder {
            resignFirstResponder()
        } else if editing && (traitsChanged || another) {
            reloadInputViews()
        }
        shows = c.show""",
        """        let wantShow = !wasEditing || another || c.show != shows
        if !editing || wantShow {
            userDismissedKeyboard = false
        }
        if editing && !userDismissedKeyboard && (!isFirstResponder || c.show != shows) {
            becomeFirstResponder()
        } else if !editing && wasEditing && isFirstResponder {
            resignFirstResponder()
        } else if editing && isFirstResponder && (traitsChanged || another) {
            reloadInputViews()
        }
        shows = c.show""",
        "setTextInput keyboard re-open guard",
    )
    replace_exact(
        p,
        """    override func resignFirstResponder() -> Bool {
        let r = super.resignFirstResponder()
        if editing { Go.send(Event.textInputEnded(id: id)) }
        return r
    }""",
        """    func noteKeyboardWillHide() {
        if editing {
            userDismissedKeyboard = true
        }
    }

    override func resignFirstResponder() -> Bool {
        let r = super.resignFirstResponder()
        if r && editing {
            userDismissedKeyboard = true
            Go.send(Event.textInputEnded(id: id))
        }
        return r
    }""",
        "resignFirstResponder + noteKeyboardWillHide",
    )


def patch_app_swift(src_dir: Path) -> None:
    p = src_dir / "App.swift"
    replace_exact(
        p,
        """        let urls = options.urlContexts.map { $0.url.absoluteString } + options.userActivities.compactMap { $0.webpageURL?.absoluteString }
        if !urls.isEmpty { Go.send(Event.openURLs(urls: urls)) }
    }

    func scene(_ scene: UIScene, openURLContexts contexts: Set<UIOpenURLContext>) {
        Go.send(Event.openURLs(urls: contexts.map { $0.url.absoluteString }))
    }""",
        """        let urls = options.urlContexts.map { Self.stageIncomingURLIfNeeded($0.url) } + options.userActivities.compactMap { $0.webpageURL?.absoluteString }
        if !urls.isEmpty { Go.send(Event.openURLs(urls: urls)) }
    }

    func scene(_ scene: UIScene, openURLContexts contexts: Set<UIOpenURLContext>) {
        let urls = contexts.map { Self.stageIncomingURLIfNeeded($0.url) }
        if !urls.isEmpty { Go.send(Event.openURLs(urls: urls)) }
    }

    /// Copies incoming external file URLs ("Open in Astrorder" / WeChat forward) out of
    /// security-scoped or Documents/Inbox storage into temp staging before forwarding to Go.
    private static func stageIncomingURLIfNeeded(_ url: URL) -> String {
        guard url.isFileURL else { return url.absoluteString }
        let accessed = url.startAccessingSecurityScopedResource()
        defer {
            if accessed { url.stopAccessingSecurityScopedResource() }
        }
        let fm = FileManager.default
        let stagingDir = fm.temporaryDirectory.appendingPathComponent("astrorder-incoming-share", isDirectory: true)
        try? fm.createDirectory(at: stagingDir, withIntermediateDirectories: true)
        let rawName = url.lastPathComponent.trimmingCharacters(in: .whitespacesAndNewlines)
        let safeName = rawName.isEmpty ? "shared-file" : rawName
        let prefix = UUID().uuidString.replacingOccurrences(of: "-", with: "").prefix(8)
        let dest = stagingDir.appendingPathComponent("\\(prefix)-\\(safeName)")
        do {
            if fm.fileExists(atPath: dest.path) {
                try fm.removeItem(at: dest)
            }
            try fm.copyItem(at: url, to: dest)
            if url.path.contains("/Documents/Inbox/") {
                try? fm.removeItem(at: url)
            }
            return dest.absoluteString
        } catch {
            return url.absoluteString
        }
    }""",
        "stageIncomingURLIfNeeded file share staging",
    )
    replace_exact(
        p,
        """    @objc func keyboardChanged(_ n: Notification) {
        var frame: CGRect?
        if n.name != UIResponder.keyboardWillHideNotification {
            frame = (n.userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? NSValue)?.cgRectValue
        }
        if frame != keyboardFrame {
            keyboardFrame = frame
            for w in Host.shared.windows.values { w.reportSize() }
        }
    }""",
        """    @objc func keyboardChanged(_ n: Notification) {
        var frame: CGRect?
        if n.name == UIResponder.keyboardWillHideNotification {
            for w in Host.shared.windows.values {
                (w as? SurfaceWindow)?.noteKeyboardWillHide()
            }
        } else {
            frame = (n.userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? NSValue)?.cgRectValue
        }
        if frame != keyboardFrame {
            keyboardFrame = frame
            for w in Host.shared.windows.values { w.reportSize() }
        }
    }""",
        "keyboardWillHideNotification guard",
    )


def patch_host_swift(src_dir: Path) -> None:
    p = src_dir / "Host.swift"
    replace_exact(
        p,
        """    func openFiles(_ c: OpenFilesCall) {
        var types: [UTType] = c.extensions.compactMap { UTType(filenameExtension: $0) }""",
        """    func openFiles(_ c: OpenFilesCall) {
        if c.extensions.contains("astrorder-photo-library") {
            AstrorderMediaPicker.shared.openPhotoLibrary(req: c.req, multiple: c.multiple)
            return
        }
        if c.extensions.contains("astrorder-camera") {
            AstrorderMediaPicker.shared.openCamera(req: c.req)
            return
        }
        var types: [UTType] = c.extensions.compactMap { UTType(filenameExtension: $0) }""",
        "openFiles PhotosUI/Camera dispatch",
    )


def main() -> int:
    if len(sys.argv) != 2:
        print("usage: patch-mygo-host.py <MyGoHost-sources-dir>", file=sys.stderr)
        return 2
    src_dir = Path(sys.argv[1])
    if not src_dir.is_dir():
        print(f"ERROR: directory not found: {src_dir}", file=sys.stderr)
        return 1
    patch_surface_window(src_dir)
    patch_app_swift(src_dir)
    patch_host_swift(src_dir)
    print(f"Patched MyGoHost Swift sources cleanly in {src_dir}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
