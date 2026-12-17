import Foundation

/// Headless authenticated HTTP client used by iOS Lock Screen notification actions
/// (Approve / Reject) and background Siri AppIntents (`openAppWhenRun = false`).
/// Automatically tries LAN first with short timeout when configured, then falls back
/// to the primary/public origin.
enum NativeAPIClient {
    struct ActionOutcome {
        let ok: Bool
        let message: String
    }

    // MARK: - Inline Command Approval (Notification Banner Actions)
    static func submitCommandApproval(
        agentId: String,
        sessionId: String,
        targetId: String,
        approve: Bool
    ) async -> ActionOutcome {
        guard let snap = NativeAuthBridge.load() else {
            return ActionOutcome(ok: false, message: "尚未配置星序服务器，请先打开星序登录。")
        }
        let body: [String: Any] = [
            "id": UUID().uuidString.lowercased(),
            "agent_id": agentId,
            "session_id": sessionId,
            "action": approve ? "approve" : "cancel",
            "target_id": targetId,
            "text": "",
            "attachment_ids": [String]()
        ]
        let result = await performJSONRequest(
            snapshot: snap,
            method: "POST",
            path: "/api/v1/commands",
            body: body,
            timeout: 18
        )
        guard result.ok else {
            return ActionOutcome(ok: false, message: result.errorMessage ?? "审批请求失败，请打开星序查看。")
        }
        if let json = result.json {
            let state = (json["state"] as? String ?? "").lowercased()
            let errText = (json["error"] as? String ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if state == "failed" || state == "unknown" {
                return ActionOutcome(ok: false, message: errText.isEmpty ? "原生审批未确认，请打开星序复核。" : errText)
            }
        }
        return ActionOutcome(ok: true, message: approve ? "已允许该操作继续执行" : "已拒绝该操作")
    }

    // MARK: - Headless Siri: Create Todo
    static func createTodo(text: String, priority: String = "medium") async -> ActionOutcome {
        let cleaned = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleaned.isEmpty else {
            return ActionOutcome(ok: false, message: "待办内容为空，未创建。")
        }
        guard let snap = NativeAuthBridge.load() else {
            return ActionOutcome(ok: false, message: "尚未连接星序服务器，请先打开星序完成登录。")
        }
        let result = await performJSONRequest(
            snapshot: snap,
            method: "POST",
            path: "/api/v1/todos",
            body: [
                "text": cleaned,
                "priority": priority
            ],
            timeout: 12
        )
        guard result.ok else {
            return ActionOutcome(ok: false, message: result.errorMessage ?? "记录待办失败，请稍后重试。")
        }
        return ActionOutcome(ok: true, message: "已帮你记入星序待办：\(cleaned)")
    }

    // MARK: - Headless Siri: Send Utterance to Noosphere Steward
    static func sendConciergeUtterance(text: String) async -> ActionOutcome {
        let cleaned = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleaned.isEmpty else {
            return ActionOutcome(ok: false, message: "没有听清要告诉识海的内容。")
        }
        guard let snap = NativeAuthBridge.load() else {
            return ActionOutcome(ok: false, message: "尚未连接星序服务器，请先打开星序完成登录。")
        }
        let result = await performJSONRequest(
            snapshot: snap,
            method: "POST",
            path: "/api/v1/concierge/utterance",
            body: [
                "text": cleaned,
                "source": "siri_intent",
                "auto_route_realm": true,
                "voice_mode": true
            ],
            timeout: 24
        )
        guard result.ok else {
            return ActionOutcome(ok: false, message: result.errorMessage ?? "识海暂时无法响应，请稍后重试。")
        }
        if let json = result.json {
            let reply = (json["spoken_reply"] as? String)
                ?? (json["reply"] as? String)
                ?? (json["summary"] as? String)
                ?? ""
            let trimmed = reply.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty {
                return ActionOutcome(ok: true, message: trimmed)
            }
        }
        return ActionOutcome(ok: true, message: "已转达给星序识海处理。")
    }

    // MARK: - Headless Siri: Query Pending Approvals & Decisions
    static func fetchPendingApprovalSummary() async -> ActionOutcome {
        guard let snap = NativeAuthBridge.load() else {
            return ActionOutcome(ok: false, message: "尚未连接星序服务器，请先打开星序完成登录。")
        }

        async let bootstrapTask = performJSONRequest(
            snapshot: snap,
            method: "GET",
            path: "/api/v1/bootstrap",
            body: nil,
            timeout: 10
        )
        async let conciergeTask = performJSONRequest(
            snapshot: snap,
            method: "GET",
            path: "/api/v1/concierge/state",
            body: nil,
            timeout: 10
        )

        let bootstrapRes = await bootstrapTask
        let conciergeRes = await conciergeTask

        guard bootstrapRes.ok || conciergeRes.ok else {
            return ActionOutcome(
                ok: false,
                message: bootstrapRes.errorMessage ?? conciergeRes.errorMessage ?? "暂时无法连接星序查询审批状态。"
            )
        }

        var agentApprovalCount = 0
        var questionCount = 0
        var sampleTitles: [String] = []

        if let approvals = bootstrapRes.json?["approvals"] as? [[String: Any]] {
            for item in approvals {
                let state = (item["state"] as? String ?? "pending").lowercased()
                guard state == "pending" else { continue }
                let method = item["method"] as? String ?? ""
                if method == "item/tool/requestUserInput" {
                    questionCount += 1
                } else {
                    agentApprovalCount += 1
                }
                if sampleTitles.count < 2,
                   let title = (item["title"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines),
                   !title.isEmpty {
                    sampleTitles.append(title)
                }
            }
        }

        var noosphereDecisionCount = 0
        if let decisions = conciergeRes.json?["pending_decisions"] as? [[String: Any]] {
            for d in decisions {
                let source = (d["source"] as? String ?? "").lowercased()
                // Avoid double-counting live agent approvals already tallied from bootstrap
                if source == "agent_approval" { continue }
                noosphereDecisionCount += 1
                if sampleTitles.count < 2,
                   let title = (d["title"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines),
                   !title.isEmpty {
                    sampleTitles.append(title)
                }
            }
        }

        let total = agentApprovalCount + questionCount + noosphereDecisionCount
        if total == 0 {
            return ActionOutcome(ok: true, message: "星序目前没有待审批或待确认事项，一切运行顺畅。")
        }

        var parts: [String] = []
        if agentApprovalCount > 0 { parts.append("\(agentApprovalCount) 项命令审批") }
        if questionCount > 0 { parts.append("\(questionCount) 项待回答问题") }
        if noosphereDecisionCount > 0 { parts.append("\(noosphereDecisionCount) 项识海待决策") }

        var summary = "星序当前共有 \(total) 项待你确认，包括\(parts.joined(separator: "、"))。"
        if !sampleTitles.isEmpty {
            summary += "例如：\(sampleTitles.joined(separator: "；"))。"
        }
        return ActionOutcome(ok: true, message: summary)
    }

    // MARK: - Core Transport (LAN-first with automatic Public fallback)
    private struct RawResponse {
        let ok: Bool
        let statusCode: Int
        let json: [String: Any]?
        let errorMessage: String?
    }

    private static func candidateOrigins(from snapshot: NativeAuthSnapshot) -> [(origin: String, timeoutCap: TimeInterval?)] {
        var list: [(String, TimeInterval?)] = []
        func appendUnique(_ raw: String?, cap: TimeInterval?) {
            guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else { return }
            if !list.contains(where: { $0.0.caseInsensitiveCompare(trimmed) == .orderedSame }) {
                list.append((trimmed, cap))
            }
        }
        // Prefer LAN with a tight connect budget if configured, then active/public baseURL
        if let lan = snapshot.lanURL, !lan.isEmpty {
            appendUnique(lan, cap: 2.0)
        }
        appendUnique(snapshot.baseURL, cap: nil)
        appendUnique(snapshot.fallbackBaseURL, cap: nil)
        return list
    }

    private static func performJSONRequest(
        snapshot: NativeAuthSnapshot,
        method: String,
        path: String,
        body: [String: Any]?,
        timeout: TimeInterval
    ) async -> RawResponse {
        let origins = candidateOrigins(from: snapshot)
        guard !origins.isEmpty else {
            return RawResponse(ok: false, statusCode: 0, json: nil, errorMessage: "服务端地址未配置。")
        }

        let bodyData: Data?
        if let body {
            bodyData = try? JSONSerialization.data(withJSONObject: body)
        } else {
            bodyData = nil
        }

        let trustedHosts = Set(snapshot.trustedHosts.map { $0.lowercased() })
        var lastError: RawResponse = RawResponse(ok: false, statusCode: 0, json: nil, errorMessage: "无法连接星序服务端。")

        for (index, candidate) in origins.enumerated() {
            let hasMore = index < origins.count - 1
            let effectiveTimeout = hasMore ? min(timeout, candidate.timeoutCap ?? timeout) : timeout
            let res = await sendOnce(
                origin: candidate.origin,
                method: method,
                path: path,
                bodyData: bodyData,
                snapshot: snapshot,
                trustedHosts: trustedHosts,
                timeout: effectiveTimeout
            )
            if res.ok || res.statusCode > 0 {
                // Got an HTTP response from the server (success or 4xx/5xx); do not replay POST on fallback!
                return res
            }
            lastError = res
        }
        return lastError
    }

    private static func sendOnce(
        origin: String,
        method: String,
        path: String,
        bodyData: Data?,
        snapshot: NativeAuthSnapshot,
        trustedHosts: Set<String>,
        timeout: TimeInterval
    ) async -> RawResponse {
        guard var comps = URLComponents(string: origin) else {
            return RawResponse(ok: false, statusCode: 0, json: nil, errorMessage: "服务端地址无效。")
        }
        comps.path = path
        comps.query = nil
        comps.fragment = nil
        guard let url = comps.url else {
            return RawResponse(ok: false, statusCode: 0, json: nil, errorMessage: "请求地址构建失败。")
        }

        var request = URLRequest(url: url)
        request.httpMethod = method
        request.timeoutInterval = timeout
        request.cachePolicy = .reloadIgnoringLocalAndRemoteCacheData
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if let bodyData {
            request.httpBody = bodyData
            request.setValue("application/json; charset=utf-8", forHTTPHeaderField: "Content-Type")
        }
        if let token = snapshot.bearerToken, !token.isEmpty {
            request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        if let cookie = snapshot.cookieHeader, !cookie.isEmpty {
            request.setValue(cookie, forHTTPHeaderField: "Cookie")
        }

        let config = URLSessionConfiguration.ephemeral
        config.timeoutIntervalForRequest = timeout
        config.timeoutIntervalForResource = timeout + 3
        config.waitsForConnectivity = false

        var hosts = trustedHosts
        if let h = url.host?.lowercased(), !h.isEmpty {
            hosts.insert(h)
        }
        let delegate = TrustedHostsSessionDelegate(
            trustedHosts: hosts,
            trustSelfSigned: snapshot.trustSelfSignedTLS
        )
        let session = URLSession(configuration: config, delegate: delegate, delegateQueue: nil)
        defer { session.finishTasksAndInvalidate() }

        do {
            let (data, response) = try await session.data(for: request)
            guard let http = response as? HTTPURLResponse else {
                return RawResponse(ok: false, statusCode: 0, json: nil, errorMessage: "服务端响应异常。")
            }
            let parsedJSON = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]
            if (200...299).contains(http.statusCode) {
                return RawResponse(ok: true, statusCode: http.statusCode, json: parsedJSON, errorMessage: nil)
            }
            if http.statusCode == 401 || http.statusCode == 403 {
                return RawResponse(
                    ok: false,
                    statusCode: http.statusCode,
                    json: parsedJSON,
                    errorMessage: "登录凭证已过期，请先打开星序重新登录。"
                )
            }
            let detail = (parsedJSON?["detail"] as? String)
                ?? (parsedJSON?["error"] as? String)
                ?? (parsedJSON?["message"] as? String)
                ?? "请求失败 (HTTP \(http.statusCode))"
            return RawResponse(ok: false, statusCode: http.statusCode, json: parsedJSON, errorMessage: detail)
        } catch {
            return RawResponse(ok: false, statusCode: 0, json: nil, errorMessage: error.localizedDescription)
        }
    }
}
