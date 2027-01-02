#!/usr/bin/env python3
"""Applies Astrorder surgical fixes to a staging copy of MyGoHost Swift sources
(aligned with github.com/egoist/mygo v1.0.0-beta.20):
1. SurfaceWindow.swift + App.swift: prevents the iOS software keyboard from
   immediately re-opening after dismissal when keyboardWillHide triggers a
   SafeArea relayout and updates caret.Y, while preserving upstream v1.0.0-beta.20
   ProMotion 120Hz CADisplayLink keep-warm and spring-animated keyboard tracking.
2. App.swift: stages incoming external file URLs ("Open in Astrorder" / WeChat
   forward) out of security-scoped or Documents/Inbox storage into temp staging.
3. Host.swift: routes sentinel openFiles extensions (astrorder-photo-library and
   astrorder-camera) to native iOS PHPickerViewController / UIImagePickerController.
"""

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


def verify_present(path: Path, needle: str, label: str) -> None:
    text = path.read_text(encoding="utf-8")
    if needle not in text:
        raise RuntimeError(f"[{path.name}] expected upstream invariant missing for {label}: {needle!r}")


def patch_surface_window(src_dir: Path) -> None:
    p = src_dir / "SurfaceWindow.swift"
    # Verify upstream MyGo v1.0.0-beta.20 ProMotion 120Hz CADisplayLink keep-warm
    # and coalesced touch-driven frame arming remain intact.
    verify_present(p, "private var frameWanted = false", "upstream CADisplayLink frameWanted")
    verify_present(p, "private var idleTicks = 0", "upstream CADisplayLink idleTicks")
    verify_present(
        p,
        "CAFrameRateRange(minimum: 80, maximum: 120, preferred: 120)",
        "upstream ProMotion 120Hz displayRate",
    )
    verify_present(
        p,
        "Go.send(Event.frame(id: id, time: l.targetTimestamp))",
        "upstream display-timestamped frame event",
    )

    replace_exact(
        p,
        "    private var shows = 0\n    private var serial = 0",
        "    private var shows = 0\n    private var serial = 0\n    private var userDismissedKeyboard = false",
        "userDismissedKeyboard state field",
    )
    replace_exact(
        p,
        "        if editing && !isFirstResponder { becomeFirstResponder() }",
        "        if editing && !userDismissedKeyboard && !isFirstResponder { becomeFirstResponder() }",
        "didMoveToWindow keyboard re-open guard",
    )
    replace_exact(
        p,
        """        if editing && !isFirstResponder {
            becomeFirstResponder()
        } else if !editing && wasEditing && isFirstResponder {
            resignFirstResponder()
        } else if editing && (c.show != shows || traitsChanged || another || !wasEditing) {
            // Already the first responder, becomeFirstResponder does nothing:
            // from the edit menu's, without a keyboard, to one, or a tap
            // asking for the keyboard again, the input views are reloaded.
            reloadInputViews()
        }
        shows = c.show""",
        """        let wantShow = !wasEditing || another || c.show != shows
        if !editing || wantShow {
            userDismissedKeyboard = false
        }
        if editing && !userDismissedKeyboard && !isFirstResponder {
            becomeFirstResponder()
        } else if !editing && wasEditing && isFirstResponder {
            resignFirstResponder()
        } else if editing && !userDismissedKeyboard && (c.show != shows || traitsChanged || another || !wasEditing) {
            // Already the first responder, becomeFirstResponder does nothing:
            // from the edit menu's, without a keyboard, to one, or a tap
            // asking for the keyboard again, the input views are reloaded.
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
        """    func noteKeyboardWillShow() {
        userDismissedKeyboard = false
    }

    func noteKeyboardWillHide() {
        if editing {
            userDismissedKeyboard = true
        }
    }

    override func becomeFirstResponder() -> Bool {
        let r = super.becomeFirstResponder()
        if r {
            userDismissedKeyboard = false
        }
        return r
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
        """    func scene(_ scene: UIScene, openURLContexts contexts: Set<UIOpenURLContext>) {
        Go.send(Event.openURLs(urls: Self.openedURLs(contexts)))
    }

    /// The URLs the app is asked to open. A document opened in place (the
    /// app's file associations) is outside the app's sandbox: the app may
    /// read and write it once it starts accessing it, which it keeps doing,
    /// as for the documents of Dialog.Open.
    static func openedURLs(_ contexts: Set<UIOpenURLContext>) -> [String] {
        contexts.map { c in
            if c.url.isFileURL && c.options.openInPlace { _ = c.url.startAccessingSecurityScopedResource() }
            return c.url.absoluteString
        }
    }""",
        """    func scene(_ scene: UIScene, openURLContexts contexts: Set<UIOpenURLContext>) {
        let urls = Self.openedURLs(contexts)
        if !urls.isEmpty { Go.send(Event.openURLs(urls: urls)) }
    }

    /// The URLs the app is asked to open. Copies incoming external file URLs
    /// ("Open in Astrorder" / WeChat forward) out of security-scoped or
    /// Documents/Inbox storage into temp staging before forwarding to Go.
    static func openedURLs(_ contexts: Set<UIOpenURLContext>) -> [String] {
        contexts.map { Self.stageIncomingURLIfNeeded($0.url) }
    }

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
        let duration = n.userInfo?[UIResponder.keyboardAnimationDurationUserInfoKey] as? Double ?? 0
        var target: CGRect?
        if n.name != UIResponder.keyboardWillHideNotification {
            target = (n.userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? NSValue)?.cgRectValue
        }
        // A keyboard that ends below the screen or has zero size (e.g. floating on iPad)
        // covers none of the window.
        if let t = target, t.isEmpty || t.minY >= screenHeight { target = nil }""",
        """    @objc func keyboardChanged(_ n: Notification) {
        let duration = n.userInfo?[UIResponder.keyboardAnimationDurationUserInfoKey] as? Double ?? 0
        var target: CGRect?
        if n.name == UIResponder.keyboardWillHideNotification {
            for w in Host.shared.windows.values {
                (w as? SurfaceWindow)?.noteKeyboardWillHide()
            }
        } else {
            target = (n.userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? NSValue)?.cgRectValue
        }
        // A keyboard that ends below the screen or has zero size (e.g. floating on iPad)
        // covers none of the window.
        if let t = target, t.isEmpty || t.minY >= screenHeight { target = nil }
        if target != nil {
            for w in Host.shared.windows.values {
                (w as? SurfaceWindow)?.noteKeyboardWillShow()
            }
        }""",
        "keyboardWillHideNotification guard",
    )


def patch_host_swift(src_dir: Path) -> None:
    p = src_dir / "Host.swift"
    replace_exact(
        p,
        """    func openFiles(_ c: OpenFilesCall) {
        // UTType knows no wildcards.
        let kinds: [String: UTType] = ["image/*": .image, "audio/*": .audio, "video/*": .movie, "text/*": .text, "font/*": .font]
        var types = c.extensions.compactMap { UTType(filenameExtension: $0) }""",
        """    func openFiles(_ c: OpenFilesCall) {
        if c.extensions.contains("astrorder-photo-library") {
            AstrorderMediaPicker.shared.openPhotoLibrary(req: c.req, multiple: c.multiple)
            return
        }
        if c.extensions.contains("astrorder-camera") {
            AstrorderMediaPicker.shared.openCamera(req: c.req)
            return
        }
        // UTType knows no wildcards.
        let kinds: [String: UTType] = ["image/*": .image, "audio/*": .audio, "video/*": .movie, "text/*": .text, "font/*": .font]
        var types = c.extensions.compactMap { UTType(filenameExtension: $0) }""",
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
