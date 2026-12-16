import Foundation
import WebKit
import UniformTypeIdentifiers

/// Uploads files received via iOS "Open in Astrorder" (or `astrorder://share`) directly to
/// Astrorder's `/api/v1/share-inbox/ingest` endpoint using the WebView's existing auth session
/// (cookies + optional Bearer token), so `<ShareInboxModal />` opens immediately on mobile.
enum ShareIngestClient {
    static let maxUploadBytes = 25 * 1024 * 1024

    struct IngestResult {
        let ok: Bool
        let itemJSON: String?
        let errorMessage: String?
    }

    @MainActor
    static func ingestFile(
        fileURL: URL,
        baseOriginURL: URL,
        trustedHosts: Set<String>,
        trustSelfSignedTLS: Bool,
        webView: WKWebView?,
        completion: @escaping (IngestResult) -> Void
    ) {
        let displayName = cleanedOriginalFileName(fileURL.lastPathComponent)
        let mimeType = detectMimeType(for: fileURL)

        DispatchQueue.global(qos: .userInitiated).async {
            defer {
                try? FileManager.default.removeItem(at: fileURL)
            }
            guard let data = try? Data(contentsOf: fileURL), !data.isEmpty else {
                DispatchQueue.main.async {
                    completion(IngestResult(ok: false, itemJSON: nil, errorMessage: "无法读取待转发文件"))
                }
                return
            }
            guard data.count <= maxUploadBytes else {
                DispatchQueue.main.async {
                    completion(IngestResult(ok: false, itemJSON: nil, errorMessage: "文件超过 25MB 转发限制"))
                }
                return
            }

            let boundary = "AstrorderBoundary-\(UUID().uuidString)"
            var body = Data()
            appendFormField(&body, boundary: boundary, name: "source_app", value: "iOS 外部应用")
            appendFormField(&body, boundary: boundary, name: "title", value: displayName)
            appendFormFile(
                &body,
                boundary: boundary,
                fieldName: "files",
                fileName: displayName,
                mimeType: mimeType,
                data: data
            )
            body.append("--\(boundary)--\r\n".data(using: .utf8)!)

            DispatchQueue.main.async {
                sendAuthenticatedRequest(
                    baseOriginURL: baseOriginURL,
                    contentType: "multipart/form-data; boundary=\(boundary)",
                    body: body,
                    trustedHosts: trustedHosts,
                    trustSelfSignedTLS: trustSelfSignedTLS,
                    webView: webView,
                    completion: completion
                )
            }
        }
    }

    @MainActor
    static func ingestText(
        title: String?,
        text: String?,
        url: String?,
        baseOriginURL: URL,
        trustedHosts: Set<String>,
        trustSelfSignedTLS: Bool,
        webView: WKWebView?,
        completion: @escaping (IngestResult) -> Void
    ) {
        var payload: [String: Any] = ["source_app": "iOS 快捷转发"]
        if let title, !title.isEmpty { payload["title"] = title }
        if let text, !text.isEmpty { payload["text"] = text }
        if let url, !url.isEmpty { payload["url"] = url }
        guard let body = try? JSONSerialization.data(withJSONObject: payload) else {
            completion(IngestResult(ok: false, itemJSON: nil, errorMessage: "编码转发内容失败"))
            return
        }
        sendAuthenticatedRequest(
            baseOriginURL: baseOriginURL,
            contentType: "application/json",
            body: body,
            trustedHosts: trustedHosts,
            trustSelfSignedTLS: trustSelfSignedTLS,
            webView: webView,
            completion: completion
        )
    }

    @MainActor
    private static func sendAuthenticatedRequest(
        baseOriginURL: URL,
        contentType: String,
        body: Data,
        trustedHosts: Set<String>,
        trustSelfSignedTLS: Bool,
        webView: WKWebView?,
        completion: @escaping (IngestResult) -> Void
    ) {
        guard var comps = URLComponents(url: baseOriginURL, resolvingAgainstBaseURL: false) else {
            completion(IngestResult(ok: false, itemJSON: nil, errorMessage: "服务端地址无效"))
            return
        }
        comps.path = "/api/v1/share-inbox/ingest"
        comps.query = nil
        comps.fragment = nil
        guard let endpoint = comps.url else {
            completion(IngestResult(ok: false, itemJSON: nil, errorMessage: "无法构建共享收件箱地址"))
            return
        }

        let performUpload: (String?, [HTTPCookie]) -> Void = { bearerToken, cookies in
            var request = URLRequest(url: endpoint)
            request.httpMethod = "POST"
            request.timeoutInterval = 30
            request.setValue(contentType, forHTTPHeaderField: "Content-Type")
            request.httpBody = body

            if let token = bearerToken?.trimmingCharacters(in: .whitespacesAndNewlines), !token.isEmpty {
                request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
            }

            let matching = cookies.filter { cookie in
                guard let host = endpoint.host?.lowercased() else { return false }
                let domain = cookie.domain.lowercased().trimmingCharacters(in: CharacterSet(charactersIn: "."))
                return host == domain || host.hasSuffix("." + domain)
            }
            if !matching.isEmpty {
                for (k, v) in HTTPCookie.requestHeaderFields(with: matching) {
                    request.setValue(v, forHTTPHeaderField: k)
                }
            }

            let delegate = TrustedHostsSessionDelegate(
                trustedHosts: trustedHosts,
                trustSelfSigned: trustSelfSignedTLS
            )
            let session = URLSession(configuration: .ephemeral, delegate: delegate, delegateQueue: nil)
            session.dataTask(with: request) { data, response, error in
                session.finishTasksAndInvalidate()
                if let error {
                    DispatchQueue.main.async {
                        completion(IngestResult(ok: false, itemJSON: nil, errorMessage: error.localizedDescription))
                    }
                    return
                }
                guard let http = response as? HTTPURLResponse,
                      (200...299).contains(http.statusCode) else {
                    let status = (response as? HTTPURLResponse)?.statusCode ?? 0
                    let msg = status == 401 ? "请先在星序中完成登录" : "转发失败 (HTTP \(status))"
                    DispatchQueue.main.async {
                        completion(IngestResult(ok: false, itemJSON: nil, errorMessage: msg))
                    }
                    return
                }

                var itemJSON: String? = nil
                if let data,
                   let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
                   let item = obj["item"],
                   let itemData = try? JSONSerialization.data(withJSONObject: item),
                   let str = String(data: itemData, encoding: .utf8) {
                    itemJSON = str
                }
                DispatchQueue.main.async {
                    completion(IngestResult(ok: true, itemJSON: itemJSON, errorMessage: nil))
                }
            }.resume()
        }

        let fetchCookiesAndUpload: (String?) -> Void = { token in
            let cookieStore = webView?.configuration.websiteDataStore.httpCookieStore
                ?? WKWebsiteDataStore.default().httpCookieStore
            cookieStore.getAllCookies { cookies in
                performUpload(token, cookies)
            }
        }

        if let webView {
            webView.evaluateJavaScript("try { localStorage.getItem('astrorder:token') || '' } catch (e) { '' }") { res, _ in
                fetchCookiesAndUpload(res as? String)
            }
        } else {
            fetchCookiesAndUpload(nil)
        }
    }

    private static func cleanedOriginalFileName(_ stagedName: String) -> String {
        // Strip the 9-char "<8-hex>-" staging prefix added by DeepLinkRouter.stageIncomingFile
        let parts = stagedName.split(separator: "-", maxSplits: 1, omittingEmptySubsequences: false)
        if parts.count == 2 && parts[0].count == 8 {
            let rest = String(parts[1])
            if !rest.isEmpty { return rest }
        }
        return stagedName
    }

    private static func detectMimeType(for url: URL) -> String {
        let ext = url.pathExtension
        if !ext.isEmpty, let utType = UTType(filenameExtension: ext), let mime = utType.preferredMIMEType {
            return mime
        }
        return "application/octet-stream"
    }

    private static func appendFormField(_ data: inout Data, boundary: String, name: String, value: String) {
        data.append("--\(boundary)\r\n".data(using: .utf8)!)
        data.append("Content-Disposition: form-data; name=\"\(name)\"\r\n\r\n".data(using: .utf8)!)
        data.append("\(value)\r\n".data(using: .utf8)!)
    }

    private static func appendFormFile(
        _ data: inout Data,
        boundary: String,
        fieldName: String,
        fileName: String,
        mimeType: String,
        data fileData: Data
    ) {
        let safeFileName = fileName.replacingOccurrences(of: "\"", with: "_")
        data.append("--\(boundary)\r\n".data(using: .utf8)!)
        data.append("Content-Disposition: form-data; name=\"\(fieldName)\"; filename=\"\(safeFileName)\"\r\n".data(using: .utf8)!)
        data.append("Content-Type: \(mimeType)\r\n\r\n".data(using: .utf8)!)
        data.append(fileData)
        data.append("\r\n".data(using: .utf8)!)
    }
}

final class TrustedHostsSessionDelegate: NSObject, URLSessionDelegate {
    let trustedHosts: Set<String>
    let trustSelfSigned: Bool

    init(trustedHosts: Set<String>, trustSelfSigned: Bool) {
        self.trustedHosts = trustedHosts
        self.trustSelfSigned = trustSelfSigned
    }

    func urlSession(
        _ session: URLSession,
        didReceive challenge: URLAuthenticationChallenge,
        completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void
    ) {
        guard challenge.protectionSpace.authenticationMethod == NSURLAuthenticationMethodServerTrust,
              trustSelfSigned,
              trustedHosts.contains(challenge.protectionSpace.host.lowercased()),
              let trust = challenge.protectionSpace.serverTrust else {
            completionHandler(.performDefaultHandling, nil)
            return
        }
        completionHandler(.useCredential, URLCredential(trust: trust))
    }
}
