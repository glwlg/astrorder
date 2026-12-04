// extensions/web-sentinel/src/shared/api_replay.ts
function e(e, t, n) {
	let r = t.split(".").filter(Boolean);
	if (r.length === 0) return;
	let i = e;
	for (let e = 0; e < r.length - 1; e++) {
		let t = r[e];
		(!i[t] || typeof i[t] != "object" || Array.isArray(i[t])) && (i[t] = {}), i = i[t];
	}
	let a = r[r.length - 1];
	i[a] = typeof i[a] == "string" ? String(n) : n;
}
function t(t, n) {
	let r = (t.startPage ?? 1) + Math.max(0, n - 1) * (t.pageStep || 1), i = { ...t.headers || {} }, a = (t.urlTemplate || "").replace(/\{\{\s*page\s*\}\}/g, String(r)), o = t.bodyTemplate ? t.bodyTemplate.replace(/\{\{\s*page\s*\}\}/g, String(r)) : void 0;
	if (t.pageParamName) {
		if (t.pageParamLocation === "query") try {
			let e = new URL(a);
			e.searchParams.set(t.pageParamName, String(r)), a = e.toString();
		} catch {}
		else if (t.pageParamLocation === "body_json" && o) try {
			let n = JSON.parse(o);
			e(n, t.pageParamName, r), o = JSON.stringify(n);
		} catch {}
		else if (t.pageParamLocation === "body_form" && o) {
			let e = new URLSearchParams(o);
			e.set(t.pageParamName, String(r)), o = e.toString();
		}
	}
	return {
		url: a,
		method: t.method === "POST" ? "POST" : "GET",
		headers: i,
		body: o
	};
}
function n(e, t) {
	let n = (t || "").trim();
	if (!n || n === "$") return e;
	let r = n.replace(/^\$\.?/, "").split(".").filter(Boolean), i = e;
	for (let e of r) {
		if (i == null) return;
		if (Array.isArray(i)) {
			let t = Number(e);
			i = Number.isInteger(t) ? i[t] : void 0;
		} else if (typeof i == "object") i = i[e];
		else return;
	}
	return i;
}
function r(e) {
	return e == null ? "" : typeof e == "string" ? e.trim() : typeof e == "number" || typeof e == "boolean" ? String(e) : Array.isArray(e) ? e.map((e) => typeof e == "object" ? "" : r(e)).filter(Boolean).join(", ") : "";
}
function i(e, t, i) {
	let a = n(e, t);
	if (!Array.isArray(a)) return [];
	let o = [];
	for (let e of a) {
		if (!e || typeof e != "object") continue;
		let t = e, a = {};
		if (i.length > 0) for (let e of i) {
			let i = e.name.trim() || e.jsonPath.trim();
			i && (a[i] = r(n(t, e.jsonPath)));
		}
		else for (let [e, n] of Object.entries(t)) {
			let t = r(n);
			t && (a[e] = t);
		}
		Object.values(a).some((e) => e.trim() !== "") && o.push(a);
	}
	return o;
}
function a(e, t) {
	let n = (e || "").trim(), r = (t || "").trim();
	if (!r || r === "*" || r === "<all_urls>") return !0;
	if (!n) return !1;
	if (r.startsWith("/") && r.lastIndexOf("/") > 0) {
		let e = r.lastIndexOf("/"), t = r.slice(1, e), i = r.slice(e + 1);
		try {
			return new RegExp(t, i || "i").test(n);
		} catch {
			return n.toLowerCase().includes(r.toLowerCase());
		}
	}
	if (r.includes("*")) {
		let e = r.replace(/[.+?^${}()|[\]\\]/g, "\\$&").replace(/\*/g, ".*");
		try {
			return RegExp(`^${e}$`, "i").test(n) || new RegExp(e, "i").test(n);
		} catch {
			return n.toLowerCase().includes(r.replace(/\*/g, "").toLowerCase());
		}
	}
	return n.toLowerCase().includes(r.toLowerCase());
}
function o(e) {
	if (!e) return null;
	let t = e.replace(/,/g, "").match(/-?\d+(?:\.\d+)?/);
	if (!t) return null;
	let n = Number.parseFloat(t[0]);
	return Number.isFinite(n) ? n : null;
}
function s(e, t) {
	if (!e) return "";
	let n = e;
	for (let e of t || []) {
		let t = (e || "").trim();
		if (t) try {
			let e = new RegExp(t, "gi");
			n = n.replace(e, "[已脱敏]");
		} catch {}
	}
	return n;
}
function c(e, t) {
	if (!t || t.length === 0) return e;
	let n = {};
	for (let [r, i] of Object.entries(e.fields || {})) n[r] = s(i, t);
	return {
		...e,
		text: s(e.text, t),
		items: (e.items || []).map((e) => s(e, t)),
		fields: n
	};
}
function l(e, t) {
	let n = (t || "").trim();
	if (!n) return e;
	let r = n.replace(/^\$\.?/, "");
	if (!r) return e;
	let i = r.split(".").filter(Boolean), a = e;
	for (let e of i) {
		if (a == null) return;
		let t = e.match(/^([^\[]*)\[(\d*)\]$/);
		if (t) {
			let e = t[1], n = t[2];
			if (e) {
				if (typeof a != "object" || !a) return;
				a = a[e];
			}
			if (!Array.isArray(a)) return;
			if (n === "") continue;
			a = a[Number.parseInt(n, 10)];
		} else if (Array.isArray(a)) a = a.map((t) => t && typeof t == "object" ? t[e] : void 0);
		else if (typeof a == "object") a = a[e];
		else return;
	}
	return a;
}
function u(e, t) {
	if (e == null) return {
		text: "",
		items: []
	};
	if (Array.isArray(e)) {
		let n = e.map((e) => {
			if (e == null) return "";
			if (typeof e == "string" || typeof e == "number" || typeof e == "boolean") return String(e).trim();
			if (typeof e == "object") {
				let n = e;
				if (t && t.trim()) {
					let e = t.split(",").map((e) => e.trim()).filter(Boolean).map((e) => l(n, e)).filter((e) => e != null && String(e).trim() !== "").map((e) => String(e).trim());
					if (e.length > 0) return e.join(" · ");
				}
				let r = [
					"title",
					"name",
					"subject",
					"taskName",
					"processName",
					"summary",
					"id"
				].map((e) => n[e]).filter((e) => typeof e == "string" || typeof e == "number").slice(0, 3).map((e) => String(e).trim());
				return r.length > 0 ? r.join(" · ") : JSON.stringify(n).slice(0, 180);
			}
			return String(e);
		}).filter(Boolean);
		return {
			text: n.join("\n"),
			items: n
		};
	}
	if (typeof e == "object") return {
		text: JSON.stringify(e).slice(0, 2e3),
		items: []
	};
	let n = String(e).trim();
	return {
		text: n,
		items: n ? [n] : []
	};
}
function d(e) {
	let t = (e || "").trim().match(/^(\d{1,2}):(\d{2})$/);
	if (!t) return null;
	let n = Number.parseInt(t[1], 10), r = Number.parseInt(t[2], 10);
	return n < 0 || n > 23 || r < 0 || r > 59 ? null : n * 60 + r;
}
function f(e, t) {
	if (t.workdaysOnly) {
		let t = e.getDay();
		if (t === 0 || t === 6) return !0;
	}
	if (!t.quietHoursEnabled) return !1;
	let n = d(t.quietStart), r = d(t.quietEnd);
	if (n === null || r === null || n === r) return !1;
	let i = e.getHours() * 60 + e.getMinutes();
	return n < r ? i >= n && i < r : i >= n || i < r;
}
function p(e, t, n, r, i) {
	let a = (i || "login,signin,sso,cas/login,oauth,authorize,auth/login,passport").split(",").map((e) => e.trim().toLowerCase()).filter(Boolean), o = (e || "").toLowerCase(), s = (t || "").toLowerCase();
	if (s && o && s !== o) {
		for (let e of a) if (!o.includes(e) && s.includes(e)) return `页面重定向至登录地址（匹配 ${e}）`;
	}
	let c = (n || "").toLowerCase();
	if (c.includes("登录") || c.includes("sign in") || c.includes("log in") || c.includes("统一身份认证") || c.includes("单点登录")) return `页面标题提示需要重新登录（${n}）`;
	let l = (r || "").toLowerCase();
	return l.includes("type=\"password\"") && (l.includes("登录") || l.includes("sign in") || l.includes("sso")) ? "页面出现密码登录表单，当前登录态可能已过期" : null;
}
function m(e) {
	let t = 2166136261;
	for (let n = 0; n < e.length; n++) t ^= e.charCodeAt(n), t = Math.imul(t, 16777619);
	return (t >>> 0).toString(16).padStart(8, "0");
}
function h(e) {
	return (e || "").replace(/-?\d+(?:[.,]\d+)?/g, "#").replace(/\s+/g, " ").trim();
}
function g(e, t) {
	let n = o(e);
	if (n === null) return !1;
	let r = h(e);
	if (!r.includes("#")) return !1;
	for (let e of t) {
		if (h(e) !== r) continue;
		let t = o(e);
		if (t !== null && n <= t) return !0;
	}
	return !1;
}
function _(e) {
	let t = (e || "").trim().toLowerCase();
	return !t || /^(加载中|正在加载|loading|please wait|刷新中)[.。…]*$/i.test(t);
}
function v(e) {
	let t = (e || "").trimStart().slice(0, 128).toLowerCase();
	return t.startsWith("<!doctype") || t.startsWith("<html") || t.startsWith("<head") || t.startsWith("<body") || t.startsWith("<script") || t.startsWith("<?xml");
}
function y(e, t, n, r = Date.now()) {
	let i = t || { triggerCount: 0 }, a = (n.text || "").trim(), s = n.items && n.items.length > 0 ? n.items : a ? a.split(/\r?\n/) : [], c = Array.from(new Set(s.map((e) => e.trim()).filter(Boolean))), l = o(a), u = m(e.captureMode === "list" || c.length > 1 ? c.join("\n") : a), d = i.lastCheckedAt === void 0 && i.lastFingerprint === void 0;
	if (!d && (c.length === 0 || _(a)) && (i.lastNonEmptyItems?.length || 0) > 0) {
		let e = i.emptySinceAt || r;
		if (r - e < 15e3) return {
			shouldTrigger: !1,
			isBaseline: !1,
			reason: "页面短暂空态/加载中，保持基线防止误报",
			diff: {
				before: i.lastText || "",
				after: a,
				summary: "加载中/空态防抖"
			},
			fingerprint: i.lastFingerprint || u,
			nextState: {
				...i,
				emptySinceAt: e,
				lastCheckedAt: r,
				lastXhrRequest: n.xhrRequest || i.lastXhrRequest,
				lastStatus: "ok",
				lastError: void 0
			}
		};
	}
	let f = i.lastItems && i.lastItems.length > 0 ? i.lastItems : i.lastNonEmptyItems || [], p = {
		...i,
		lastText: a,
		lastItems: c,
		lastNonEmptyItems: c.length > 0 ? c : [],
		emptySinceAt: void 0,
		lastNumber: l,
		lastFingerprint: u,
		lastCheckedAt: r,
		lastXhrRequest: n.xhrRequest || i.lastXhrRequest,
		lastStatus: "ok",
		lastError: void 0
	};
	if (d && e.ignoreFirstSnapshot) return {
		shouldTrigger: !1,
		isBaseline: !0,
		reason: "已建立首次基线快照",
		diff: {
			after: a,
			summary: "已建立首次监控基线"
		},
		fingerprint: u,
		nextState: p
	};
	let h = new Set(f), v = new Set(c), y = c.filter((e) => !h.has(e)), b = f.filter((e) => !v.has(e)), x = y.filter((e) => !g(e, b)), S = i.lastNumber ?? null, C = S !== null && l !== null ? Number((l - S).toFixed(4)) : void 0, w = {
		before: i.lastText || "",
		after: a,
		added_items: x.length > 0 ? x : void 0,
		removed_items: b.length > 0 ? b : void 0,
		numeric_before: S === null ? void 0 : S,
		numeric_after: l === null ? void 0 : l,
		numeric_delta: C
	}, T = !1, E = "", D = i.lastFingerprint !== u;
	switch (e.conditionType) {
		case "list_added":
			!(e.captureMode === "dom" && f.length <= 1 && c.length <= 1 && S !== null && l !== null && l <= S) && x.length > 0 && (T = !0, E = `新增 ${x.length} 项：${x[0].slice(0, 64)}${x.length > 1 ? " 等" : ""}`);
			break;
		case "number_increased":
			S !== null && l !== null && l > S ? (T = !0, E = `数值增大：${S} → ${l}（+${C}）`) : S === null && l !== null && l > 0 && !e.ignoreFirstSnapshot && (T = !0, E = `检测到数值 ${l}`);
			break;
		case "number_gt": {
			let t = Number.parseFloat(e.conditionValue || "0");
			l !== null && Number.isFinite(t) && l > t && D && (T = !0, E = `数值 ${l} 大于阈值 ${t}`);
			break;
		}
		case "number_lt": {
			let t = Number.parseFloat(e.conditionValue || "0");
			l !== null && Number.isFinite(t) && l < t && D && (T = !0, E = `数值 ${l} 小于阈值 ${t}`);
			break;
		}
		case "contains": {
			let t = (e.conditionValue || "").trim();
			t && a.toLowerCase().includes(t.toLowerCase()) && D && (T = !0, E = `内容出现关键词「${t}」`);
			break;
		}
		case "not_contains": {
			let t = (e.conditionValue || "").trim();
			t && !a.toLowerCase().includes(t.toLowerCase()) && D && (T = !0, E = `内容不再包含关键词「${t}」`);
			break;
		}
		case "regex": {
			let t = (e.conditionValue || "").trim();
			if (t && D) try {
				new RegExp(t, "i").test(a) && (T = !0, E = `内容命中正则 /${t}/`);
			} catch {
				T = !1;
			}
			break;
		}
		default: D && (T = !0, E = x.length > 0 ? `新增 ${x.length} 项：${x[0].slice(0, 64)}` : S !== null && l !== null && S !== l ? `数值变化：${S} → ${l}` : `元素内容已变更：${a.slice(0, 90)}`);
	}
	if (w.summary = E || "无变更", !T) return {
		shouldTrigger: !1,
		isBaseline: !1,
		reason: "未满足触发条件",
		diff: w,
		fingerprint: u,
		nextState: p
	};
	let O = Math.max(0, (e.cooldownSec || 0) * 1e3);
	return O > 0 && i.lastTriggeredAt && r - i.lastTriggeredAt < O && i.lastFingerprint === u ? {
		shouldTrigger: !1,
		isBaseline: !1,
		reason: "冷却期内跳过重复告警",
		diff: w,
		fingerprint: u,
		nextState: p
	} : {
		shouldTrigger: !0,
		isBaseline: !1,
		reason: E,
		diff: w,
		fingerprint: u,
		nextState: {
			...p,
			lastTriggeredAt: r,
			lastStatus: "changed",
			triggerCount: (i.triggerCount || 0) + 1
		}
	};
}
function b(e, t) {
	return (e || "").replace(/\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}/g, (e, n) => t[n] ?? "");
}
// extensions/web-sentinel/src/shared/client.ts
function x(e) {
	return (e || "").trim().replace(/\/+$/, "");
}
function S(e) {
	return {
		"Content-Type": "application/json",
		Authorization: `Bearer ${(e || "").trim()}`,
		"X-Web-Sentinel-Token": (e || "").trim()
	};
}
async function C(e) {
	let t = await e.text(), n = null;
	if (t) try {
		n = JSON.parse(t);
	} catch {
		n = { detail: t };
	}
	if (!e.ok) {
		let t = n && typeof n == "object" && "detail" in n ? String(n.detail || e.statusText) : `HTTP ${e.status} ${e.statusText}`;
		throw Error(t);
	}
	return n;
}
async function w(e, t) {
	let n = x(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("未配置星序连接（请在「连接与设置」填入服务地址与配对 Token）");
	return C(await fetch(`${n}/api/v1/web-sentinel/bridge/events`, {
		method: "POST",
		headers: S(e.pairingToken),
		body: JSON.stringify(t)
	}));
}
async function T(e, t) {
	let n = (e.url || "").trim();
	if (!n) throw Error("Webhook URL 为空");
	let r = { "Content-Type": "application/json" };
	if (e.headersJson && e.headersJson.trim()) try {
		let t = JSON.parse(e.headersJson);
		for (let [e, n] of Object.entries(t)) typeof n == "string" && (r[e] = n);
	} catch {
		throw Error("Webhook Headers JSON 格式错误");
	}
	let i = {};
	for (let [e, n] of Object.entries(t)) i[e] = JSON.stringify(n).slice(1, -1);
	let a = e.bodyTemplate?.trim() ? b(e.bodyTemplate, i) : JSON.stringify(t), o = await fetch(n, {
		method: e.method === "PUT" ? "PUT" : "POST",
		headers: r,
		body: a
	});
	if (!o.ok) throw Error(`Webhook HTTP ${o.status}`);
	return {
		status: o.status,
		detail: `HTTP ${o.status}`
	};
}
async function E(e, t) {
	let n = x(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("请先在「设置」连接星序后再使用 AI 一句话配置");
	let r = await C(await fetch(`${n}/api/v1/web-sentinel/bridge/ai/plan`, {
		method: "POST",
		headers: S(e.pairingToken),
		body: JSON.stringify({
			goal: t.goal,
			intent: t.mode === "monitor" ? "watch" : "scrape",
			page_url: t.sniff.pageUrl,
			page_title: t.sniff.pageTitle,
			dom_outline: t.sniff.domOutline,
			candidates: t.sniff.candidates.map((e, t) => ({
				id: `cand_${t + 1}`,
				kind: e.kind === "ecommerce_grid" ? "product_grid" : e.kind,
				label: e.label,
				item_selector: e.itemSelector,
				matched_count: e.matchedCount,
				has_real_links: !!e.hasRealLinks,
				sample_text: e.sampleText,
				detected_fields: e.fields.map((e) => ({
					name: e.name,
					selector: e.selector,
					extract_type: e.extractType,
					sample: e.sample || ""
				}))
			})),
			next_buttons: t.sniff.nextPageCandidates.map((e) => ({
				text: e.label,
				selector: e.selector,
				disabled: !1
			})),
			recent_apis: (t.sniff.recordedApis || []).slice(0, 6).map((e) => ({
				id: e.id,
				url: e.url,
				method: e.method,
				status: e.status,
				array_paths: e.arrayPaths
			}))
		})
	}));
	return !r.task_name && r.name && (r.task_name = r.name), r;
}
async function D(e, t) {
	let n = x(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("未配置星序连接");
	let r = await C(await fetch(`${n}/api/v1/web-sentinel/bridge/ai/heal`, {
		method: "POST",
		headers: S(e.pairingToken),
		body: JSON.stringify({
			page_url: t.pageUrl,
			page_title: t.pageTitle,
			old_selector: t.brokenSelector,
			rule_name: t.expectedSample,
			sample_before: t.expectedSample,
			dom_outline: t.domOutline,
			candidates: t.candidateSelectors.map((e, t) => ({
				id: `c_${t}`,
				kind: "list",
				item_selector: e,
				matched_count: 1
			}))
		})
	}));
	return !r.healed_selector && r.new_selector && (r.healed_selector = r.new_selector), r;
}
async function O(e, t) {
	let n = x(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("请先在「设置」连接星序后再使用 AI 清洗拆列");
	let r = await C(await fetch(`${n}/api/v1/web-sentinel/bridge/ai/clean`, {
		method: "POST",
		headers: S(e.pairingToken),
		body: JSON.stringify({
			columns: t.columns,
			rows: t.rows,
			instruction: t.goal || ""
		})
	}));
	return !r.summary && r.explanation && (r.summary = r.explanation), r;
}
async function ee(e, t) {
	let n = x(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("请先在「设置」连接星序");
	return C(await fetch(`${n}/api/v1/web-sentinel/bridge/series/ingest`, {
		method: "POST",
		headers: S(e.pairingToken),
		body: JSON.stringify({
			source_rule: t.sourceRule || "",
			page_url: t.pageUrl,
			rows: t.rows
		})
	}));
}
async function te(e, t, n = 0) {
	let r = x(e.serverUrl);
	return !r || !e.pairingToken.trim() ? {
		ok: !1,
		commands: []
	} : C(await fetch(`${r}/api/v1/web-sentinel/bridge/commands/poll`, {
		method: "POST",
		headers: S(e.pairingToken),
		body: JSON.stringify({
			tabs: t,
			wait_sec: n
		})
	}));
}
async function k(e, t, n) {
	let r = x(e.serverUrl);
	r && e.pairingToken.trim() && await fetch(`${r}/api/v1/web-sentinel/bridge/commands/${encodeURIComponent(t)}/result`, {
		method: "POST",
		headers: S(e.pairingToken),
		body: JSON.stringify(n)
	});
}
// extensions/web-sentinel/src/shared/scrape.ts
function ne(e) {
	let t = (/* @__PURE__ */ new Date()).toISOString();
	return {
		id: `scrape_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`,
		name: "网页结构化采集任务",
		urlPattern: "",
		mode: "list",
		itemSelector: "",
		fields: [],
		paginationMode: "click_next",
		nextPageSelector: "",
		scrollContainerSelector: "",
		maxPages: 10,
		maxItems: 500,
		waitMs: 1500,
		preScrollPage: !1,
		humanDelayJitter: !0,
		dedupeByRow: !0,
		deliverFormat: "markdown",
		agentMode: "existing",
		sessionKey: "",
		agentId: "",
		workspace: "",
		bot: "",
		sessionTitle: "[采集] {{task.name}}（{{scrape.count}} 条）",
		promptTemplate: "【网页哨兵 · 自动翻页采集数据】\n任务：{{task.name}}\n来源：{{page.title}}\n链接：{{page.url}}\n共采集 {{scrape.pages}} 页，合计 {{scrape.count}} 条结构化记录：\n\n{{scrape.data}}\n\n请帮我汇总分析这些数据，提炼核心结论、异常项与待跟进建议。",
		redactPatterns: [],
		createdAt: t,
		updatedAt: t,
		...e
	};
}
function re(e) {
	return Object.keys(e).sort().map((t) => `${t}=${(e[t] || "").trim()}`).join("");
}
function ie(e, t, n, r) {
	let i = Math.max(1, r || 500), a = [...e], o = n ? new Set(e.map(re)) : null, s = 0;
	for (let e of t) {
		if (a.length >= i) break;
		if (Object.values(e).some((e) => String(e || "").trim() !== "")) {
			if (o) {
				let t = re(e);
				if (o.has(t)) continue;
				o.add(t);
			}
			a.push(e), s++;
		}
	}
	return {
		merged: a,
		addedCount: s
	};
}
function ae(e, t) {
	let n = [], r = /* @__PURE__ */ new Set();
	for (let e of t || []) {
		let t = e.name.trim();
		t && !r.has(t) && (r.add(t), n.push(t));
	}
	for (let t of e) for (let e of Object.keys(t)) r.has(e) || (r.add(e), n.push(e));
	return n;
}
function oe(e, t) {
	return !t || t.length === 0 ? e : e.map((e) => {
		let n = {};
		for (let [r, i] of Object.entries(e)) n[r] = s(String(i ?? ""), t);
		return n;
	});
}
function se(e) {
	return String(e ?? "").replace(/\|/g, "\\|").replace(/\r?\n/g, " ").trim();
}
function ce(e, t, n = 50) {
	if (e.length === 0 || t.length === 0) return "（无数据）";
	let r = e.slice(0, n), i = [
		`| # | ${t.map(se).join(" | ")} |`,
		`| --- | ${t.map(() => "---").join(" | ")} |`,
		...r.map((e, n) => `| ${n + 1} | ${t.map((t) => se(e[t] || "")).join(" | ")} |`)
	];
	return e.length > r.length && i.push(`\n> 仅内联展示前 ${r.length} 条，完整 ${e.length} 条记录已作为数据附件一并附上。`), i.join("\n");
}
function le(e) {
	let t = String(e ?? "");
	return /[",\r\n]/.test(t) ? `"${t.replace(/"/g, "\"\"")}"` : t;
}
function ue(e, t) {
	return t.length === 0 ? "" : "﻿" + [t.map(le).join(","), ...e.map((e) => t.map((t) => le(e[t] || "")).join(","))].join("\r\n");
}
function A(e) {
	return JSON.stringify(e, null, 2);
}
function de(e, t) {
	let n = e.deliverFormat || "markdown", r = n === "json" ? 25 : 40, i = "", a = "", o = "application/json", s = "", c = (e.name || "scrape").replace(/[^a-zA-Z0-9\u4e00-\u9fa5_-]+/g, "_").replace(/^_+|_+$/g, "").slice(0, 32) || "scrape";
	return n === "csv" ? (a = `${c}_${t.rows.length}rows.csv`, o = "text/csv", s = ue(t.rows, t.columns), i = ce(t.rows, t.columns, r)) : n === "json" ? (a = `${c}_${t.rows.length}rows.json`, o = "application/json", s = A(t.rows), i = t.rows.length <= r ? `\`\`\`json\n${s}\n\`\`\`` : `\`\`\`json\n${A(t.rows.slice(0, r))}\n\`\`\`\n> 仅内联展示前 ${r} 条，完整 ${t.rows.length} 条记录已作为 JSON 附件附上。`) : (a = `${c}_${t.rows.length}rows.json`, o = "application/json", s = A(t.rows), i = ce(t.rows, t.columns, r)), {
		prompt: b(e.promptTemplate, {
			"task.name": e.name,
			"page.title": t.pageTitle || t.pageUrl,
			"page.url": t.pageUrl,
			"scrape.count": String(t.rows.length),
			"scrape.pages": String(t.pagesScraped),
			"scrape.columns": t.columns.join(", "),
			"scrape.data": i,
			timestamp: t.createdAt
		}),
		dataFileName: a,
		dataFileType: o,
		dataFileContent: s
	};
}
// extensions/web-sentinel/src/shared/idb.ts
var j = "scrape_results", M = "scrape_checkpoints", fe = null;
function pe() {
	return typeof indexedDB > "u" ? Promise.reject(/* @__PURE__ */ Error("IndexedDB unavailable")) : (fe ||= new Promise((e, t) => {
		let n = indexedDB.open("astrorder_web_sentinel_db", 1);
		n.onupgradeneeded = () => {
			let e = n.result;
			e.objectStoreNames.contains(j) || e.createObjectStore(j), e.objectStoreNames.contains(M) || e.createObjectStore(M);
		}, n.onsuccess = () => e(n.result), n.onerror = () => {
			fe = null, t(n.error || /* @__PURE__ */ Error("IndexedDB open failed"));
		};
	}), fe);
}
async function me(e, t) {
	let n = await pe();
	return new Promise((r, i) => {
		let a = n.transaction(e, "readonly").objectStore(e).get(t);
		a.onsuccess = () => r(a.result ?? null), a.onerror = () => i(a.error);
	});
}
async function he(e, t, n) {
	let r = await pe();
	return new Promise((i, a) => {
		let o = r.transaction(e, "readwrite");
		o.objectStore(e).put(n, t), o.oncomplete = () => i(), o.onerror = () => a(o.error);
	});
}
async function ge(e, t) {
	let n = await pe();
	return new Promise((r, i) => {
		let a = n.transaction(e, "readwrite");
		a.objectStore(e).delete(t), a.oncomplete = () => r(), a.onerror = () => i(a.error);
	});
}
async function _e(e) {
	try {
		e ? await he(j, "last", e) : await ge(j, "last");
	} catch {}
}
async function ve() {
	try {
		return await me(j, "last");
	} catch {
		return null;
	}
}
async function ye(e) {
	try {
		e ? await he(M, "active", e) : await ge(M, "active");
	} catch {}
}
async function be() {
	try {
		return await me(M, "active");
	} catch {
		return null;
	}
}
// extensions/web-sentinel/src/shared/storage.ts
var xe = "ws_settings_v1", Se = "ws_rules_v1", Ce = "ws_rule_states_v1", N = "ws_event_logs_v1", P = "ws_unread_badge_v1", F = "ws_scrape_tasks_v1", we = "ws_scrape_progress_v1", I = "ws_scrape_last_result_v1", Te = "ws_scrape_checkpoint_meta_v1", L = "ws_scrape_cancel_v1", Ee = {
	serverUrl: "http://127.0.0.1:30001",
	pairingToken: "",
	quietHoursEnabled: !1,
	quietStart: "22:00",
	quietEnd: "08:30",
	workdaysOnly: !1,
	globalRedactPatterns: ["(?:password|passwd|secret|token|authorization)\\s*[:=]\\s*\\S+"],
	defaultClipSessionKey: "",
	defaultClipAgentId: "",
	defaultClipBot: "",
	defaultClipIMChannel: ""
};
async function R() {
	let e = await chrome.storage.local.get(xe);
	return {
		...Ee,
		...e[xe] || {}
	};
}
async function z() {
	let e = await chrome.storage.local.get(Se);
	return Array.isArray(e[Se]) ? e[Se] : [];
}
async function B() {
	return (await chrome.storage.local.get(Ce))[Ce] || {};
}
async function V(e, t) {
	let n = await B();
	n[e] = t, await chrome.storage.local.set({ [Ce]: n });
}
async function De() {
	let e = await chrome.storage.local.get(N);
	return Array.isArray(e[N]) ? e[N] : [];
}
async function H(e) {
	let t = await De();
	t.unshift(e), t.length > 150 && (t.length = 150), await chrome.storage.local.set({ [N]: t });
}
async function Oe() {
	let e = await chrome.storage.local.get(P);
	return typeof e[P] == "number" ? e[P] : 0;
}
async function ke(e) {
	let t = Math.max(0, Math.floor(e));
	await chrome.storage.local.set({ [P]: t });
	try {
		await chrome.action.setBadgeText({ text: t > 0 ? t > 99 ? "99+" : String(t) : "" }), await chrome.action.setBadgeBackgroundColor({ color: "#E86228" });
	} catch {}
}
async function Ae() {
	let e = await chrome.storage.local.get(F);
	return Array.isArray(e[F]) ? e[F] : [];
}
async function je(e) {
	await chrome.storage.local.set({ [F]: e });
}
async function Me(e) {
	let t = await Ae(), n = t.findIndex((t) => t.id === e.id), r = {
		...e,
		updatedAt: (/* @__PURE__ */ new Date()).toISOString()
	};
	return n >= 0 ? t[n] = r : t.unshift(r), await je(t), t;
}
async function U(e) {
	e === null ? await chrome.storage.local.remove(we) : await chrome.storage.local.set({ [we]: e });
}
async function Ne() {
	let e = await ve();
	if (e) return e;
	let t = (await chrome.storage.local.get(I))[I];
	return !t || t.__idb ? null : t;
}
async function Pe(e) {
	if (await _e(e), e === null) await chrome.storage.local.remove(I);
	else {
		let t = {
			__idb: !0,
			id: e.id,
			rowCount: e.rows.length,
			updatedAt: Date.now()
		};
		await chrome.storage.local.set({ [I]: t });
	}
}
async function Fe() {
	return be();
}
async function Ie(e) {
	await ye(e), e ? await chrome.storage.local.set({ [Te]: {
		taskId: e.taskId,
		taskName: e.taskName,
		currentPage: e.currentPage,
		rowCount: e.rows.length,
		updatedAt: e.updatedAt
	} }) : await chrome.storage.local.remove(Te);
}
async function W() {
	return !!(await chrome.storage.local.get(L))[L];
}
async function Le(e) {
	await chrome.storage.local.set({ [L]: e });
}
// extensions/web-sentinel/src/background/service-worker.ts
var Re = "web-sentinel-patrol", ze = "ws_notif_url_", G = "ws-root", Be = "ws-clip-agent", Ve = "ws-clip-todo", He = "ws-clip-im", Ue = "ws-pick-new";
async function We() {
	try {
		await chrome.alarms.get(Re) || await chrome.alarms.create(Re, { periodInMinutes: 1 });
	} catch {}
}
async function Ge() {
	try {
		await chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: !0 });
	} catch {}
	await We();
	try {
		await chrome.contextMenus.removeAll(), chrome.contextMenus.create({
			id: G,
			title: "星序网页哨兵",
			contexts: [
				"page",
				"selection",
				"link"
			]
		}), chrome.contextMenus.create({
			id: Be,
			parentId: G,
			title: "投喂当前内容给星序 Agent",
			contexts: [
				"page",
				"selection",
				"link"
			]
		}), chrome.contextMenus.create({
			id: Ve,
			parentId: G,
			title: "写入星序「待我决策」个人待办",
			contexts: [
				"page",
				"selection",
				"link"
			]
		}), chrome.contextMenus.create({
			id: He,
			parentId: G,
			title: "转发到微信 / 钉钉 / Telegram",
			contexts: [
				"page",
				"selection",
				"link"
			]
		}), chrome.contextMenus.create({
			id: Ue,
			parentId: G,
			title: "可视化圈选元素并新建监控规则",
			contexts: [
				"page",
				"selection",
				"link"
			]
		});
	} catch {}
}
chrome.runtime.onInstalled.addListener(() => {
	Ge();
}), chrome.runtime.onStartup.addListener(() => {
	Ge();
}), chrome.action.onClicked.addListener((e) => {
	e.windowId !== void 0 && chrome.sidePanel.open({ windowId: e.windowId }).catch(() => {});
}), chrome.notifications.onClicked.addListener((e) => {
	(async () => {
		let t = ze + e, n = await chrome.storage.local.get(t), r = typeof n[t] == "string" ? n[t] : "";
		if (await chrome.storage.local.remove(t), await chrome.notifications.clear(e), !r) return;
		let i = (await chrome.tabs.query({})).find((e) => e.url === r || e.url && e.url.startsWith(r.split("#")[0]));
		i && i.id !== void 0 ? (await chrome.tabs.update(i.id, { active: !0 }), i.windowId !== void 0 && await chrome.windows.update(i.windowId, { focused: !0 })) : await chrome.tabs.create({
			url: r,
			active: !0
		});
	})();
});
async function Ke(e, t, n) {
	let r = `ws_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`;
	n && await chrome.storage.local.set({ [ze + r]: n }), await chrome.notifications.create(r, {
		type: "basic",
		iconUrl: chrome.runtime.getURL("icons/icon-128.png"),
		title: e,
		message: t.slice(0, 260),
		priority: 2
	});
}
async function K(e, t, n = !1) {
	if (e !== void 0) try {
		await chrome.tabs.sendMessage(e, {
			type: "SENTINEL_TOAST",
			message: t,
			isError: n
		});
	} catch {}
}
async function qe(e) {
	let t = new Uint8Array(await e.arrayBuffer()), n = "", r = 32768;
	for (let e = 0; e < t.length; e += r) n += String.fromCharCode(...t.subarray(e, e + r));
	return `data:${e.type || "image/jpeg"};base64,${btoa(n)}`;
}
async function Je(e, t) {
	if (!e || !t || t.width < 16 || t.height < 16 || typeof OffscreenCanvas > "u" || typeof createImageBitmap > "u") return e;
	try {
		let n = await (await fetch(e)).blob(), r = await createImageBitmap(n);
		try {
			let n = t.viewportWidth > 0 ? r.width / t.viewportWidth : t.dpr || 1, i = t.viewportHeight > 0 ? r.height / t.viewportHeight : t.dpr || 1, a = Math.max(0, Math.min(r.width - 1, Math.round(t.x * n))), o = Math.max(0, Math.min(r.height - 1, Math.round(t.y * i))), s = Math.min(r.width - a, Math.max(1, Math.round(t.width * n))), c = Math.min(r.height - o, Math.max(1, Math.round(t.height * i)));
			if (s < 16 || c < 16) return e;
			let l = new OffscreenCanvas(s, c), u = l.getContext("2d");
			return u ? (u.drawImage(r, a, o, s, c, 0, 0, s, c), await qe(await l.convertToBlob({
				type: "image/jpeg",
				quality: .86
			}))) : e;
		} finally {
			r.close();
		}
	} catch {
		return e;
	}
}
async function Ye(e, t) {
	try {
		let n = await chrome.tabs.captureVisibleTab(e ?? chrome.windows.WINDOW_ID_CURRENT, {
			format: "jpeg",
			quality: 85
		});
		return n ? t ? await Je(n, t) : n : "";
	} catch {
		return "";
	}
}
async function Xe() {
	await chrome.offscreen.hasDocument?.().catch(() => !1) || await chrome.offscreen.createDocument({
		url: "offscreen/offscreen.html",
		reasons: [chrome.offscreen.Reason.DOM_PARSER],
		justification: "Parse HTML pages for Web Sentinel patrols and detail-page scraping"
	});
}
async function Ze(e, t, n, r = !1) {
	await Xe();
	let i = await chrome.runtime.sendMessage({
		type: "OFFSCREEN_PARSE_SCRAPE_FIELDS",
		html: e,
		baseUrl: t,
		fields: n,
		autoExtractBody: r
	});
	return i?.ok && i.values ? i.values : {};
}
async function Qe(e, t) {
	let n = chrome.runtime.getURL("offscreen/offscreen.html");
	(await chrome.runtime.getContexts({
		contextTypes: [chrome.runtime.ContextType.OFFSCREEN_DOCUMENT],
		documentUrls: [n]
	})).length === 0 && await chrome.offscreen.createDocument({
		url: n,
		reasons: [chrome.offscreen.Reason.DOM_PARSER],
		justification: "Parse HTML responses from scheduled cookie-authenticated webpage patrols"
	});
	let r = await chrome.runtime.sendMessage({
		type: "OFFSCREEN_PARSE_HTML",
		html: e,
		captureMode: t.captureMode === "list" ? "list" : "dom",
		selector: t.selector,
		itemSelector: t.itemSelector,
		fields: t.fields || []
	});
	if (!r?.ok) throw Error(r?.error || "Offscreen HTML parse failed");
	return {
		title: r.title || "",
		text: r.text || "",
		items: r.items || [],
		fields: r.fields || {},
		matchedCount: r.matchedCount || 0
	};
}
async function $e(e, t, n, r, i) {
	let a = (await B())[e.id] || { triggerCount: 0 }, o = Date.now();
	if (a.lastAuthAlertAt && o - a.lastAuthAlertAt < 18e5) {
		await V(e.id, {
			...a,
			lastCheckedAt: o,
			lastStatus: "auth_expired",
			lastError: t
		});
		return;
	}
	await V(e.id, {
		...a,
		lastCheckedAt: o,
		lastAuthAlertAt: o,
		lastStatus: "auth_expired",
		lastError: t
	});
	let s = [], c = new Date(o).toISOString();
	if (i.pairingToken.trim()) try {
		await w(i, {
			rule_id: e.id,
			rule_name: e.name,
			source: "auth_expired",
			page_url: n,
			page_title: r,
			auth_expired: !0,
			diff: { summary: t },
			timestamp: c,
			actions: {
				dynamic_island: {
					enabled: !0,
					kind: "task_failed",
					title_template: `登录态过期 · ${e.name}`,
					message_template: t
				},
				im: e.actions.astrorderIM.enabled ? {
					enabled: !0,
					channel: e.actions.astrorderIM.channel,
					target: e.actions.astrorderIM.target,
					message_template: `【网页哨兵 · 登录态过期】\n规则：${e.name}\n原因：${t}\n请点击重新登录：${n}`
				} : void 0
			}
		}), s.push({
			channel: "星序提醒",
			ok: !0,
			detail: "已上报登录态过期"
		});
	} catch (e) {
		s.push({
			channel: "星序提醒",
			ok: !1,
			detail: e instanceof Error ? e.message : String(e)
		});
	}
	e.actions.browserNotification.enabled && (await Ke(`登录态已过期 · ${e.name}`, `${t}（点击重新登录）`, n), s.push({
		channel: "浏览器通知",
		ok: !0,
		detail: "已弹窗提醒"
	})), await H({
		id: `log_${o.toString(36)}`,
		ruleId: e.id,
		ruleName: e.name,
		source: "auth_expired",
		pageUrl: n,
		pageTitle: r,
		summary: t,
		authExpired: !0,
		timestamp: c,
		results: s
	}), await ke(await Oe() + 1);
}
async function q(e, t, n = !1) {
	let [r, i, a] = await Promise.all([
		z(),
		B(),
		R()
	]), o = r.find((t) => t.id === e.ruleId);
	if (!o || !o.enabled && !n) return {
		status: "ignored",
		summary: "规则未启用或不存在",
		triggered: !1
	};
	if (e.authExpired) return o.detectAuthExpiry && await $e(o, e.authReason || "检测到目标页面登录态已过期", e.pageUrl, e.pageTitle, a), {
		status: "auth_expired",
		summary: e.authReason || "登录态过期",
		triggered: !0
	};
	let s = c(e, [...a.globalRedactPatterns || [], ...o.redactPatterns || []]), l = Date.now(), u = y(o, i[o.id], s, l);
	if (await V(o.id, u.nextState), !u.shouldTrigger) return {
		status: u.isBaseline ? "baseline" : "unchanged",
		summary: u.reason,
		triggered: !1
	};
	if (!n && o.respectQuietHours && f(new Date(l), a)) return {
		status: "quiet_hours",
		summary: "免打扰时段内跳过推送",
		triggered: !1
	};
	let d = "";
	(o.actions.astrorderAgent.enabled && o.actions.astrorderAgent.attachScreenshot || o.actions.astrorderIM.enabled && o.actions.astrorderIM.sendScreenshot) && t?.active && (d = await Ye(t.windowId, s.captureRect));
	let p = await et(o, s, u.diff, u.fingerprint, d, a), m = new Date(l).toISOString(), h = {
		id: `log_${l.toString(36)}_${Math.random().toString(36).slice(2, 5)}`,
		ruleId: o.id,
		ruleName: o.name,
		source: s.source,
		pageUrl: s.pageUrl,
		pageTitle: s.pageTitle,
		summary: u.diff.summary || u.reason,
		diff: u.diff,
		fields: s.fields,
		timestamp: m,
		results: p
	};
	return await H(h), await ke(await Oe() + 1), {
		status: "triggered",
		summary: h.summary,
		triggered: !0
	};
}
async function et(e, t, n, r, i, a) {
	let o = [], s = (/* @__PURE__ */ new Date()).toISOString();
	if (e.actions.astrorderAgent.enabled || e.actions.astrorderTodo.enabled || e.actions.astrorderDynamicIsland.enabled || e.actions.astrorderIM.enabled) {
		let c = {
			rule_id: e.id,
			rule_name: e.name,
			source: t.source,
			page_url: t.pageUrl,
			page_title: t.pageTitle,
			selector: e.captureMode === "list" ? e.itemSelector : e.selector,
			matched_count: t.matchedCount,
			diff: n,
			fields: t.fields,
			raw_text: t.text.slice(0, 4e3),
			screenshot_base64: i || void 0,
			fingerprint: r,
			timestamp: s,
			actions: {
				agent: e.actions.astrorderAgent.enabled ? {
					enabled: !0,
					mode: e.actions.astrorderAgent.mode,
					session_key: e.actions.astrorderAgent.sessionKey,
					agent_id: e.actions.astrorderAgent.agentId,
					workspace: e.actions.astrorderAgent.workspace,
					bot: e.actions.astrorderAgent.bot,
					session_title: e.actions.astrorderAgent.sessionTitle,
					prompt_template: e.actions.astrorderAgent.promptTemplate,
					attach_screenshot: e.actions.astrorderAgent.attachScreenshot
				} : void 0,
				todo: e.actions.astrorderTodo.enabled ? {
					enabled: !0,
					title_template: e.actions.astrorderTodo.titleTemplate,
					priority: e.actions.astrorderTodo.priority,
					due_today: e.actions.astrorderTodo.dueToday,
					owner: e.actions.astrorderTodo.owner,
					project_key: e.actions.astrorderTodo.projectKey
				} : void 0,
				dynamic_island: e.actions.astrorderDynamicIsland.enabled ? {
					enabled: !0,
					kind: e.actions.astrorderDynamicIsland.kind,
					title_template: e.actions.astrorderDynamicIsland.titleTemplate,
					message_template: e.actions.astrorderDynamicIsland.messageTemplate
				} : void 0,
				im: e.actions.astrorderIM.enabled ? {
					enabled: !0,
					channel: e.actions.astrorderIM.channel,
					target: e.actions.astrorderIM.target,
					message_template: e.actions.astrorderIM.messageTemplate,
					send_screenshot: e.actions.astrorderIM.sendScreenshot
				} : void 0
			}
		};
		try {
			let e = (await w(a, c)).event?.actions || [];
			if (e.length > 0) for (let t of e) o.push({
				channel: `星序:${t.kind}`,
				ok: t.status === "ok",
				detail: t.status === "ok" ? t.detail || "完成" : t.error || "失败"
			});
			else o.push({
				channel: "星序桥接",
				ok: !0,
				detail: "已送达星序"
			});
		} catch (e) {
			o.push({
				channel: "星序桥接",
				ok: !1,
				detail: e instanceof Error ? e.message : String(e)
			});
		}
	}
	if (e.actions.browserNotification.enabled) try {
		await Ke(`星序哨兵 · ${e.name}`, n.summary || t.text.slice(0, 140), t.pageUrl), o.push({
			channel: "浏览器通知",
			ok: !0,
			detail: "已弹出桌面通知"
		});
	} catch (e) {
		o.push({
			channel: "浏览器通知",
			ok: !1,
			detail: e instanceof Error ? e.message : String(e)
		});
	}
	if (e.actions.webhook.enabled && e.actions.webhook.url.trim()) try {
		let r = {
			"rule.id": e.id,
			"rule.name": e.name,
			"page.url": t.pageUrl,
			"page.title": t.pageTitle,
			"diff.summary": n.summary || "",
			"diff.before": n.before || "",
			"diff.after": n.after || "",
			"diff.added": (n.added_items || []).join("\n"),
			"diff.removed": (n.removed_items || []).join("\n"),
			raw_text: t.text,
			timestamp: s
		};
		for (let [e, n] of Object.entries(t.fields || {})) r[`fields.${e}`] = n;
		let i = await T(e.actions.webhook, r);
		o.push({
			channel: "Webhook",
			ok: !0,
			detail: i.detail
		});
	} catch (e) {
		o.push({
			channel: "Webhook",
			ok: !1,
			detail: e instanceof Error ? e.message : String(e)
		});
	}
	return o;
}
var J = /* @__PURE__ */ new Map();
function tt(e, t) {
	let n = J.get(e);
	if (n && n.length !== 0) {
		J.delete(e);
		for (let e of n) try {
			e(t);
		} catch {}
	}
}
function nt(e, t = 16e3) {
	let n = !1, r = null, i = null, a = () => {
		if (r &&= (clearTimeout(r), null), i) {
			let t = J.get(e);
			if (t) {
				let n = t.filter((e) => e !== i);
				n.length > 0 ? J.set(e, n) : J.delete(e);
			}
			i = null;
		}
	};
	return {
		promise: new Promise((o) => {
			let s = (e) => {
				n || (n = !0, a(), o(e));
			};
			i = s;
			let c = J.get(e) || [];
			c.push(s), J.set(e, c), r = setTimeout(() => {
				n || (n = !0, a(), o(null));
			}, t);
		}),
		cancel: () => {
			n || (n = !0, a());
		}
	};
}
async function Y(e, t = 15e3) {
	return new Promise((n, r) => {
		let i = setTimeout(() => {
			chrome.tabs.onUpdated.removeListener(a), r(/* @__PURE__ */ Error("后台巡检标签页加载超时"));
		}, t), a = (t, r, o) => {
			t === e && r.status === "complete" && (clearTimeout(i), chrome.tabs.onUpdated.removeListener(a), n(o));
		};
		chrome.tabs.onUpdated.addListener(a);
	});
}
async function rt(e) {
	try {
		await chrome.scripting.executeScript({
			target: {
				tabId: e,
				allFrames: !0
			},
			world: "MAIN",
			func: () => {
				let e = "__ASTRORDER_SENTINEL_BYPASS_BEFOREUNLOAD_UNTIL__", t = "__ASTRORDER_SENTINEL_CAPTURE_GUARD__", n = window;
				n[e] = Date.now() + 1e4;
				try {
					window.onbeforeunload = null;
				} catch {}
				try {
					document.body?.removeAttribute("onbeforeunload"), document.documentElement?.removeAttribute("onbeforeunload");
				} catch {}
				if (!n[t]) {
					n[t] = !0;
					try {
						window.addEventListener("beforeunload", (t) => {
							let r = Number(n[e] || 0);
							if (r > 0 && Date.now() < r) {
								t.stopImmediatePropagation();
								try {
									delete t.returnValue;
								} catch {}
							}
						}, { capture: !0 });
					} catch {}
				}
			}
		});
	} catch {}
}
async function it(e) {
	await rt(e), await chrome.tabs.reload(e);
}
async function at(e, t = 15e3) {
	let n = Y(e, t).catch(() => null);
	await it(e), await n;
}
async function ot(e, t) {
	let n = /* @__PURE__ */ new Set();
	for (let r of e) if (r.enabled) for (let e of X(r, t)) e.id !== void 0 && e.autoDiscardable !== !1 && !n.has(e.id) && (n.add(e.id), await chrome.tabs.update(e.id, { autoDiscardable: !1 }).catch(() => {}));
}
function X(e, t) {
	let n = (e.urlPattern || "").trim(), r = (e.targetUrl || "").trim().split("#")[0];
	return t.filter((e) => e.id === void 0 || !e.url || !/^https?:\/\//i.test(e.url) ? !1 : n ? a(e.url, n) : r && /^https?:\/\//i.test(r) ? e.url.split("#")[0] === r || e.url.startsWith(r) : !1);
}
async function st(e, t = Date.now()) {
	await V(e, {
		...(await B())[e] || { triggerCount: 0 },
		lastRefreshedAt: t
	});
}
async function Z(e, t, n, r, i, a, o, s) {
	if (n === 401 || n === 403) return {
		handled: !0,
		result: await q({
			ruleId: e.id,
			source: "scheduled",
			pageUrl: i,
			pageTitle: a,
			text: `接口返回 HTTP ${n}`,
			items: [],
			fields: {
				api_url: t.url,
				status: String(n)
			},
			matchedCount: 0,
			xhrRequest: t,
			authExpired: !0,
			authReason: `接口 ${t.url} 返回 HTTP ${n}，需要重新登录`
		}, o, s)
	};
	if (!r || v(r)) {
		if (e.detectAuthExpiry && r) {
			let n = p(t.url, i, "", r.slice(0, 4e3), e.authRedirectPatterns);
			if (n) return {
				handled: !0,
				result: await q({
					ruleId: e.id,
					source: "scheduled",
					pageUrl: i,
					pageTitle: a,
					text: "",
					items: [],
					fields: { api_url: t.url },
					matchedCount: 0,
					xhrRequest: t,
					authExpired: !0,
					authReason: n
				}, o, s)
			};
		}
		return { handled: !1 };
	}
	try {
		let n = u(l(JSON.parse(r), e.xhrJsonPath), e.xhrItemField);
		return {
			handled: !0,
			result: await q({
				ruleId: e.id,
				source: "scheduled",
				pageUrl: i,
				pageTitle: a,
				text: n.text,
				items: n.items,
				fields: { api_url: t.url },
				matchedCount: n.items.length || +!!n.text,
				xhrRequest: t
			}, o, s)
		};
	} catch {
		return { handled: !1 };
	}
}
async function ct(e, t, n) {
	let r = (await B())[e.id]?.lastXhrRequest || null;
	if (t?.id !== void 0) try {
		let n = await chrome.tabs.sendMessage(t.id, {
			type: "SENTINEL_GET_MATCHING_XHR",
			ruleId: e.id,
			xhrUrlPattern: e.xhrUrlPattern,
			xhrMethod: e.xhrMethod
		});
		n?.ok && n.request && (!r || n.request.capturedAt >= r.capturedAt) && (r = n.request);
	} catch {}
	let i = t?.url || e.targetUrl || e.urlPattern, o = t?.title || e.name;
	if (r && e.patrolMode !== "background_tab") {
		if (t?.id !== void 0) try {
			let a = await chrome.tabs.sendMessage(t.id, {
				type: "SENTINEL_API_REPLAY_FETCH",
				url: r.url,
				method: r.method || "GET",
				headers: r.headers || {},
				body: r.method && r.method !== "GET" ? r.body : void 0
			});
			if (a && (a.status || 0) > 0) {
				let s = await Z(e, {
					...r,
					capturedAt: Date.now()
				}, a.status || 0, a.text || "", i, o, t, n);
				if (s.handled && s.result) return s.result;
			}
		} catch {}
		try {
			let a = (r.method || "GET").toUpperCase(), s = {
				method: a,
				credentials: "include",
				redirect: "follow",
				headers: r.headers || {}
			};
			a !== "GET" && a !== "HEAD" && r.body !== void 0 && (s.body = r.body);
			let c = await fetch(r.url, s), l = await c.text(), u = await Z(e, {
				...r,
				capturedAt: Date.now()
			}, c.status, l, c.url || i, o, t, n);
			if (u.handled && u.result) return u.result;
		} catch {}
	}
	let s = (e.targetUrl || "").trim();
	if (s && /^https?:\/\//i.test(s) && (!e.xhrUrlPattern.trim() || a(s, e.xhrUrlPattern)) && (e.xhrMethod === "ANY" || e.xhrMethod === "GET") && e.patrolMode !== "background_tab") try {
		let r = await fetch(s, {
			method: "GET",
			credentials: "include",
			redirect: "follow"
		}), i = await r.text(), a = await Z(e, {
			url: s,
			method: "GET",
			headers: {},
			body: "",
			capturedAt: Date.now()
		}, r.status, i, r.url || s, e.name, t, n);
		if (a.handled && a.result) return a.result;
	} catch {}
	if (t?.id !== void 0 && e.patrolMode !== "background_tab") {
		let r = nt(e.id, 16e3);
		try {
			await st(e.id), await it(t.id);
			let a = await r.promise;
			if (a) return a;
			let o = await chrome.tabs.get(t.id).catch(() => t);
			if (e.detectAuthExpiry && o?.url) {
				let t = p(i, o.url, o.title || "", "", e.authRedirectPatterns);
				if (t) return await q({
					ruleId: e.id,
					source: "scheduled",
					pageUrl: o.url,
					pageTitle: o.title || e.name,
					text: "",
					items: [],
					fields: {},
					matchedCount: 0,
					authExpired: !0,
					authReason: t
				}, o, n);
			}
			let s = `已刷新页面但 16 秒内未捕获到匹配「${e.xhrUrlPattern || "接口"}」的 JSON 响应`, c = await B();
			return await V(e.id, {
				...c[e.id] || { triggerCount: 0 },
				lastCheckedAt: Date.now(),
				lastStatus: "error",
				lastError: s
			}), {
				status: "error",
				summary: s,
				triggered: !1
			};
		} catch (t) {
			r.cancel();
			let n = t instanceof Error ? t.message : String(t), i = await B();
			return await V(e.id, {
				...i[e.id] || { triggerCount: 0 },
				lastCheckedAt: Date.now(),
				lastStatus: "error",
				lastError: n
			}), {
				status: "error",
				summary: n,
				triggered: !1
			};
		}
	}
	if (!s || !/^https?:\/\//i.test(s)) return {
		status: "skipped",
		summary: "未打开匹配网页且未填写巡检目标 URL（打开目标页触发一次接口后即可自动录制回放）",
		triggered: !1
	};
	let c, l = nt(e.id, 18e3);
	try {
		if (c = (await chrome.tabs.create({
			url: s,
			active: !1
		})).id, c === void 0) throw Error("无法创建后台巡检标签页");
		let t = await l.promise;
		if (t) return t;
		let r = await chrome.tabs.get(c).catch(() => null), i = r?.url || s, a = r?.title || e.name;
		if (e.detectAuthExpiry) {
			let t = p(s, i, a, "", e.authRedirectPatterns);
			if (t) return await q({
				ruleId: e.id,
				source: "scheduled",
				pageUrl: i,
				pageTitle: a,
				text: "",
				items: [],
				fields: {},
				matchedCount: 0,
				authExpired: !0,
				authReason: t
			}, void 0, n);
		}
		let o = `后台静默打开目标页 18 秒内未捕获到匹配「${e.xhrUrlPattern || "接口"}」的 JSON 响应`, u = await B();
		return await V(e.id, {
			...u[e.id] || { triggerCount: 0 },
			lastCheckedAt: Date.now(),
			lastStatus: "error",
			lastError: o
		}), {
			status: "error",
			summary: o,
			triggered: !1
		};
	} catch (t) {
		l.cancel();
		let n = t instanceof Error ? t.message : String(t), r = await B();
		return await V(e.id, {
			...r[e.id] || { triggerCount: 0 },
			lastCheckedAt: Date.now(),
			lastStatus: "error",
			lastError: n
		}), {
			status: "error",
			summary: n,
			triggered: !1
		};
	} finally {
		c !== void 0 && await chrome.tabs.remove(c).catch(() => {});
	}
}
async function lt(e, t = !1) {
	let n = X(e, await chrome.tabs.query({}))[0];
	if (e.captureMode === "xhr") return await ct(e, n, t);
	if (n && n.id !== void 0) try {
		if (n.discarded) await at(n.id, 15e3), await new Promise((e) => setTimeout(e, 2200));
		else if (e.autoRefreshEnabled) {
			let r = await B(), i = Math.max(1, e.autoRefreshIntervalMin || 10) * 60 * 1e3, a = r[e.id]?.lastRefreshedAt || 0, o = t || Date.now() - a >= i - 1e4, s = !1;
			if (!t && e.autoRefreshSkipActiveTab && n.active) {
				let e = await chrome.windows.getLastFocused().catch(() => null);
				e?.focused && e.id === n.windowId && (s = !0);
			}
			o && !s && (await at(n.id, 15e3), await st(e.id), await new Promise((e) => setTimeout(e, 2200)));
		}
		let r = await chrome.tabs.sendMessage(n.id, {
			type: "SENTINEL_EXTRACT_RULE",
			rule: e
		});
		if (r?.ok && r.snapshot) return await q(r.snapshot, n, t);
	} catch {}
	let r = (e.targetUrl || "").trim();
	if (!r || !/^https?:\/\//i.test(r)) return {
		status: "skipped",
		summary: "未配置后台巡检目标 URL（请打开目标页或填写完整 URL）",
		triggered: !1
	};
	if (e.patrolMode === "fetch") try {
		let n = await fetch(r, {
			method: "GET",
			credentials: "include",
			redirect: "follow"
		});
		if (n.status === 401 || n.status === 403) return await q({
			ruleId: e.id,
			source: "scheduled",
			pageUrl: r,
			pageTitle: e.name,
			text: "",
			items: [],
			fields: {},
			matchedCount: 0,
			authExpired: !0,
			authReason: `后台巡检返回 HTTP ${n.status}，需要重新登录`
		}, void 0, t);
		let i = await n.text();
		if (e.detectAuthExpiry) {
			let a = p(r, n.url || r, "", i.slice(0, 4e3), e.authRedirectPatterns);
			if (a) return await q({
				ruleId: e.id,
				source: "scheduled",
				pageUrl: n.url || r,
				pageTitle: e.name,
				text: "",
				items: [],
				fields: {},
				matchedCount: 0,
				authExpired: !0,
				authReason: a
			}, void 0, t);
		}
		let a = await Qe(i, e);
		if (e.detectAuthExpiry) {
			let o = p(r, n.url || r, a.title, i.slice(0, 4e3), e.authRedirectPatterns);
			if (o) return await q({
				ruleId: e.id,
				source: "scheduled",
				pageUrl: n.url || r,
				pageTitle: a.title || e.name,
				text: "",
				items: [],
				fields: {},
				matchedCount: 0,
				authExpired: !0,
				authReason: o
			}, void 0, t);
		}
		return await q({
			ruleId: e.id,
			source: "scheduled",
			pageUrl: n.url || r,
			pageTitle: a.title || e.name,
			text: a.text,
			items: a.items,
			fields: a.fields,
			matchedCount: a.matchedCount
		}, void 0, t);
	} catch (t) {
		let n = await B();
		return await V(e.id, {
			...n[e.id] || { triggerCount: 0 },
			lastCheckedAt: Date.now(),
			lastStatus: "error",
			lastError: t instanceof Error ? t.message : String(t)
		}), {
			status: "error",
			summary: t instanceof Error ? t.message : String(t),
			triggered: !1
		};
	}
	let i;
	try {
		if (i = (await chrome.tabs.create({
			url: r,
			active: !1
		})).id, i === void 0) throw Error("无法创建后台巡检标签页");
		let n = await Y(i, 16e3);
		await new Promise((e) => setTimeout(e, 2500));
		let a = await chrome.tabs.get(i), o = a.url || n.url || r, s = a.title || n.title || e.name;
		if (e.detectAuthExpiry) {
			let n = p(r, o, s, "", e.authRedirectPatterns);
			if (n) return await q({
				ruleId: e.id,
				source: "scheduled",
				pageUrl: o,
				pageTitle: s,
				text: "",
				items: [],
				fields: {},
				matchedCount: 0,
				authExpired: !0,
				authReason: n
			}, void 0, t);
		}
		let c = await chrome.tabs.sendMessage(i, {
			type: "SENTINEL_EXTRACT_RULE",
			rule: e
		});
		return c?.ok && c.snapshot ? await q(c.snapshot, void 0, t) : {
			status: "empty",
			summary: "后台标签页未匹配到目标选择器",
			triggered: !1
		};
	} catch (t) {
		let n = await B();
		return await V(e.id, {
			...n[e.id] || { triggerCount: 0 },
			lastCheckedAt: Date.now(),
			lastStatus: "error",
			lastError: t instanceof Error ? t.message : String(t)
		}), {
			status: "error",
			summary: t instanceof Error ? t.message : String(t),
			triggered: !1
		};
	} finally {
		i !== void 0 && await chrome.tabs.remove(i).catch(() => {});
	}
}
chrome.alarms.onAlarm.addListener((e) => {
	e.name === Re && (async () => {
		$();
		let [e, t, n, r, i] = await Promise.all([
			z(),
			B(),
			R(),
			chrome.tabs.query({}),
			chrome.windows.getLastFocused().catch(() => null)
		]), a = Date.now(), o = new Date(a);
		await ot(e, r);
		let s = /* @__PURE__ */ new Set(), c = [], l = [];
		for (let u of e) {
			if (!u.enabled || !u.autoRefreshEnabled || u.respectQuietHours && f(o, n)) continue;
			let e = Math.max(1, u.autoRefreshIntervalMin || 10) * 60 * 1e3;
			if (a - (t[u.id]?.lastRefreshedAt || 0) < e - 1e4) continue;
			let d = X(u, r);
			if (d.length === 0) continue;
			let p = !1, m;
			for (let e of d) e.id !== void 0 && (u.autoRefreshSkipActiveTab && e.active && i?.focused && i.id === e.windowId || (s.has(e.id) || (s.add(e.id), l.push(at(e.id, 15e3).catch(() => {}))), m ||= e, p = !0));
			p && (await st(u.id, a), !u.scheduleEnabled && m && (u.captureMode === "dom" || u.captureMode === "list") && c.push({
				rule: u,
				tab: m
			}));
		}
		l.length > 0 && (await Promise.allSettled(l), await new Promise((e) => setTimeout(e, 3e3)));
		for (let { rule: e, tab: t } of c) if (t.id !== void 0) try {
			let n = await chrome.tabs.sendMessage(t.id, {
				type: "SENTINEL_EXTRACT_RULE",
				rule: e
			});
			n?.ok && n.snapshot && n.snapshot.matchedCount > 0 && await q(n.snapshot, t, !1);
		} catch {}
		let u = s.size > 0 ? await B() : t;
		for (let t of e) {
			if (!t.enabled || !t.scheduleEnabled || t.respectQuietHours && f(o, n)) continue;
			let e = Math.max(1, t.scheduleIntervalMin || 5) * 60 * 1e3, r = u[t.id]?.lastCheckedAt || 0;
			Date.now() - r < e - 1e4 || await lt(t, !1);
		}
	})();
});
async function ut(e) {
	let t = await R(), n = e.pageUrl || e.tab?.url || "", r = e.pageTitle || e.tab?.title || n, i = [e.note?.trim(), e.text.trim()].filter(Boolean).join("\n\n"), a = e.includeScreenshot ? await Ye(e.tab?.windowId) : "", o = { dynamic_island: {
		enabled: !0,
		kind: "task_completed",
		title_template: "网页哨兵 · 快捷投喂已送达",
		message_template: `${r}`
	} };
	e.destination === "agent" ? o.agent = {
		enabled: !0,
		mode: e.mode || (e.bot ? "bot" : e.sessionKey ? "existing" : "new_session"),
		session_key: e.sessionKey || t.defaultClipSessionKey,
		agent_id: e.agentId || t.defaultClipAgentId,
		bot: e.bot || t.defaultClipBot,
		session_title: `[投喂] ${r.slice(0, 28)}`,
		prompt_template: `【网页快捷投喂】\n来源：${r}\n链接：${n}\n\n${i}`,
		attach_screenshot: !!a
	} : e.destination === "todo" ? o.todo = {
		enabled: !0,
		title_template: i.slice(0, 80) || r,
		priority: "high",
		due_today: !0,
		project_key: "web-sentinel"
	} : e.destination === "im" && (o.im = {
		enabled: !0,
		channel: e.imChannel || t.defaultClipIMChannel || "",
		message_template: `【网页速递 · ${r}】\n${i.slice(0, 1200)}\n链接：${n}`,
		send_screenshot: !!a
	});
	let s = (await w(t, {
		rule_id: "quick-clip",
		rule_name: "快捷投喂",
		source: "clip",
		page_url: n,
		page_title: r,
		raw_text: i,
		diff: { summary: i.slice(0, 120) || r },
		screenshot_base64: a || void 0,
		timestamp: (/* @__PURE__ */ new Date()).toISOString(),
		actions: o
	})).event?.actions?.find((e) => e.kind !== "dynamic_island"), c = !s || s.status === "ok", l = s?.status === "error" ? s.error || "执行失败" : s?.detail || "已送达星序";
	return await H({
		id: `clip_${Date.now().toString(36)}`,
		ruleId: "quick-clip",
		ruleName: "快捷投喂",
		source: "clip",
		pageUrl: n,
		pageTitle: r,
		summary: i.slice(0, 120) || r,
		timestamp: (/* @__PURE__ */ new Date()).toISOString(),
		results: [{
			channel: e.destination,
			ok: c,
			detail: l
		}]
	}), {
		ok: c,
		detail: l
	};
}
chrome.contextMenus.onClicked.addListener((e, t) => {
	(async () => {
		if (e.menuItemId === Ue) {
			t?.windowId !== void 0 && await chrome.sidePanel.open({ windowId: t.windowId }).catch(() => {}), t?.id !== void 0 && await chrome.tabs.sendMessage(t.id, {
				type: "SENTINEL_START_PICKER",
				listMode: !1
			}).catch(() => {});
			return;
		}
		let n = (e.selectionText || e.linkUrl || "").trim();
		if (!n && t?.id !== void 0) try {
			n = (await chrome.tabs.sendMessage(t.id, { type: "SENTINEL_GET_PAGE_CLIP" }))?.bodyText?.slice(0, 2e3) || t.title || "";
		} catch {
			n = t.title || e.pageUrl || "";
		}
		let r = e.menuItemId === Ve ? "todo" : e.menuItemId === He ? "im" : "agent";
		try {
			let i = await ut({
				tab: t,
				destination: r,
				text: n,
				includeScreenshot: r !== "todo",
				pageUrl: e.pageUrl || t?.url || "",
				pageTitle: t?.title || e.pageUrl || ""
			});
			await K(t?.id, i.ok ? `星序哨兵：${i.detail}` : `发送失败：${i.detail}`, !i.ok);
		} catch (e) {
			let n = e instanceof Error ? e.message : String(e);
			await K(t?.id, `星序哨兵发送失败：${n}`, !0);
		}
	})();
});
async function Q(e) {
	try {
		await chrome.tabs.sendMessage(e, { type: "SENTINEL_STOP_PICKER" });
	} catch {
		await chrome.scripting.executeScript({
			target: {
				tabId: e,
				allFrames: !0
			},
			files: ["content/content.js"]
		});
	}
}
async function dt(e, t, n) {
	let r = await R(), i = de(e, t), a = e.agentMode || (e.bot ? "bot" : e.sessionKey ? "existing" : "new_session"), o = e.sessionKey || r.defaultClipSessionKey, s = e.agentId || r.defaultClipAgentId, c = e.bot || r.defaultClipBot, l = (await w(r, {
		rule_id: e.id,
		rule_name: e.name || "网页结构化采集",
		source: "scrape",
		page_url: t.pageUrl,
		page_title: t.pageTitle,
		diff: { summary: `自动采集 ${t.pagesScraped} 页，共 ${t.rows.length} 条记录（字段：${t.columns.join("、") || "内容"}）` },
		raw_text: i.prompt.slice(0, 8e3),
		data_file_name: i.dataFileName,
		data_file_type: i.dataFileType,
		data_file_content: i.dataFileContent,
		scrape_rows: t.rows.length,
		scrape_pages: t.pagesScraped,
		timestamp: (/* @__PURE__ */ new Date()).toISOString(),
		actions: {
			agent: {
				enabled: !0,
				mode: a,
				session_key: o,
				agent_id: s,
				workspace: e.workspace || "",
				bot: c,
				session_title: e.sessionTitle?.replace(/\{\{\s*task\.name\s*\}\}/g, e.name).replace(/\{\{\s*scrape\.count\s*\}\}/g, String(t.rows.length)) || `[采集] ${e.name}（${t.rows.length} 条）`,
				prompt_template: i.prompt
			},
			dynamic_island: {
				enabled: !0,
				kind: "task_completed",
				title_template: `网页采集完成 · ${e.name}`,
				message_template: `共采集 ${t.pagesScraped} 页 / ${t.rows.length} 条，已投递给 Agent`
			}
		}
	})).event?.actions?.find((e) => e.kind === "agent"), u = !l || l.status === "ok", d = l?.status === "error" ? l.error || "投递 Agent 失败" : l?.detail || `已投递 ${t.rows.length} 条采集数据`;
	return await H({
		id: `scrape_${Date.now().toString(36)}`,
		ruleId: e.id,
		ruleName: e.name,
		source: "clip",
		pageUrl: t.pageUrl,
		pageTitle: t.pageTitle,
		summary: `翻页采集 ${t.pagesScraped} 页，共 ${t.rows.length} 条`,
		timestamp: (/* @__PURE__ */ new Date()).toISOString(),
		results: [{
			channel: "Agent 采集投递",
			ok: u,
			detail: d
		}]
	}), await K(n, u ? `星序采集：${d}` : `投递失败：${d}`, !u), {
		ok: u,
		detail: d
	};
}
async function ft(e, t, n) {
	if (!n.serverUrl?.trim() || !n.pairingToken?.trim()) return null;
	try {
		let r = (await chrome.tabs.sendMessage(e, { type: "SENTINEL_SNIFF_PAGE" }))?.sniff;
		if (!r) return null;
		let i = ((await D(n, {
			pageUrl: r.pageUrl,
			pageTitle: r.pageTitle,
			brokenSelector: t.itemSelector,
			expectedSample: t.name,
			domOutline: r.domOutline,
			candidateSelectors: r.candidates.map((e) => e.itemSelector)
		})).healed_selector || "").trim();
		if (i && i !== t.itemSelector) return i;
	} catch {}
	return null;
}
async function pt(e, t, n, r) {
	let i = t.detailEnrich;
	if (!i?.enabled || i.mode !== "click_row") return n;
	let a = !(!i.autoExtractBody && i.fields && i.fields.length !== 0), o = Math.max(250, Math.min(8e3, i.delayMs || 700)), s = n.map((e) => ({ ...e }));
	for (let n = 0; n < s.length && !(r.drilled >= r.maxDetails || await W()); n++) {
		await U({
			taskId: t.id,
			taskName: t.name,
			status: "running",
			currentPage: r.page,
			maxPages: r.maxPages,
			rowCount: r.totalSoFar + s.length,
			lastPageAdded: 0,
			message: `第 ${r.page} 页 · 正在点击第 ${n + 1} 行下钻详情（累计 ${r.drilled + 1}/${r.maxDetails}）…`,
			previewRows: s.slice(Math.max(0, n - 4), n + 1),
			startedAt: r.startedAt,
			updatedAt: Date.now()
		});
		let c, l = (t) => {
			t.id !== void 0 && t.id !== e && c === void 0 && (c = t.id);
		};
		chrome.tabs.onCreated.addListener(l);
		let u, d = !1;
		try {
			await Q(e), u = await chrome.tabs.sendMessage(e, {
				type: "SENTINEL_CLICK_ROW_FOR_DETAIL",
				itemSelector: t.itemSelector,
				rowIndex: n,
				clickTargetSelector: i.clickTargetSelector || "",
				closeModalSelector: i.closeModalSelector || "",
				fields: i.fields || [],
				autoExtractBody: a,
				waitMs: Math.max(1500, o + 1200)
			});
		} catch {
			d = !0;
		} finally {
			c === void 0 && u?.outcome === "none" && await new Promise((e) => setTimeout(e, 450)), chrome.tabs.onCreated.removeListener(l);
		}
		try {
			if (u?.outcome === "modal" && u.values) {
				for (let [e, t] of Object.entries(u.values)) t && (s[n][e] = t);
				r.drilled++;
			} else if (c !== void 0) try {
				await Y(c, 14e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1200)), await Q(c);
				let e = await chrome.tabs.sendMessage(c, {
					type: "SENTINEL_EXTRACT_DETAIL_FIELDS",
					fields: i.fields || [],
					autoExtractBody: a
				});
				if (e?.ok && e.values) for (let [t, r] of Object.entries(e.values)) r && (s[n][t] = r);
				e?.url && !s[n].详情链接 && (s[n].详情链接 = e.url), r.drilled++;
			} finally {
				await chrome.tabs.remove(c).catch(() => {}), await chrome.tabs.update(e, { active: !0 }).catch(() => {});
			}
			else if (u?.outcome === "navigated" || d) try {
				d && await Y(e, 14e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1100)), await Q(e);
				let t = await chrome.tabs.sendMessage(e, {
					type: "SENTINEL_EXTRACT_DETAIL_FIELDS",
					fields: i.fields || [],
					autoExtractBody: a
				});
				if (t?.ok && t.values) for (let [e, r] of Object.entries(t.values)) r && (s[n][e] = r);
				t?.url && !s[n].详情链接 && (s[n].详情链接 = t.url), r.drilled++;
			} finally {
				await chrome.tabs.goBack(e).catch(() => {}), await new Promise((e) => setTimeout(e, 1200)), await Q(e).catch(() => {});
			}
		} catch {}
		await new Promise((e) => setTimeout(e, o));
	}
	return s;
}
async function mt(e, t, n, r, i) {
	let a = e.detailEnrich;
	if (!a?.enabled || a.mode === "click_row") return t;
	let o = !(!a.autoExtractBody && a.fields && a.fields.length !== 0);
	if (!a.linkColumn?.trim() || !o && (!a.fields || a.fields.length === 0)) return t;
	let s = a.linkColumn.trim(), c = Math.max(1, Math.min(200, a.maxDetails || 30)), l = Math.max(150, Math.min(8e3, a.delayMs || 600)), u = [];
	for (let e = 0; e < t.length && u.length < c; e++) {
		let n = (t[e][s] || "").trim();
		/^https?:\/\//i.test(n) && u.push(e);
	}
	if (u.length === 0) return t;
	let d = t.map((e) => ({ ...e })), f = 0, p = async () => {
		await U({
			taskId: e.id,
			taskName: e.name,
			status: "running",
			currentPage: r,
			maxPages: i,
			rowCount: d.length,
			lastPageAdded: 0,
			message: `二级详情页钻取中：${f} / ${u.length}…`,
			previewRows: d.slice(-6),
			startedAt: n,
			updatedAt: Date.now()
		});
	};
	if (await p(), a.mode === "fetch") {
		let e = 0, t = async () => {
			for (; e < u.length;) {
				if (await W()) return;
				let t = u[e++], n = d[t][s];
				try {
					let e = await fetch(n, {
						method: "GET",
						credentials: "include"
					});
					if (e.ok) {
						let r = await Ze(await e.text(), n, a.fields || [], o);
						for (let [e, n] of Object.entries(r)) n && (d[t][e] = n);
					}
				} catch {}
				f++, await p(), await new Promise((e) => setTimeout(e, l));
			}
		};
		return await Promise.all(Array.from({ length: Math.min(2, u.length) }, () => t())), d;
	}
	for (let e of u) {
		if (await W()) break;
		let t = d[e][s], n;
		try {
			if (n = (await chrome.tabs.create({
				url: t,
				active: !1
			})).id, n !== void 0) {
				await Y(n, 14e3), await new Promise((e) => setTimeout(e, 1200)), await Q(n);
				let t = await chrome.tabs.sendMessage(n, {
					type: "SENTINEL_EXTRACT_DETAIL_FIELDS",
					fields: a.fields || [],
					autoExtractBody: o
				});
				if (t?.ok && t.values) for (let [n, r] of Object.entries(t.values)) r && (d[e][n] = r);
			}
		} catch {} finally {
			n !== void 0 && await chrome.tabs.remove(n).catch(() => {});
		}
		f++, await p(), await new Promise((e) => setTimeout(e, l));
	}
	return d;
}
async function ht(e, n, r) {
	let o;
	if (r?.targetTabId !== void 0 && (o = await chrome.tabs.get(r.targetTabId).catch(() => void 0)), o || ([o] = await chrome.tabs.query({
		active: !0,
		lastFocusedWindow: !0
	})), !o?.id || !o.url || !/^https?:\/\//i.test(o.url)) return await U({
		taskId: e.id,
		taskName: e.name,
		status: "error",
		currentPage: 0,
		maxPages: e.maxPages,
		rowCount: 0,
		lastPageAdded: 0,
		message: "请先切到要采集的普通网页（http/https）",
		previewRows: [],
		startedAt: Date.now(),
		updatedAt: Date.now()
	}), null;
	let s = o.id, c = Date.now(), l = r?.resumeCheckpoint, u = e.mode === "single" || e.paginationMode === "none" ? 1 : Math.max(1, Math.min(500, e.maxPages || 10)), d = Math.max(1, Math.min(5e4, e.maxItems || 1e3));
	await Le(!1);
	let f = l ? [...l.rows] : [], p = l ? l.currentPage : 0, m = l ? Math.max(1, l.currentPage + 1) : 1, h = !1, g = l?.pageUrl || o.url || "", _ = l?.pageTitle || o.title || g, v = 0, y = e;
	await U({
		taskId: e.id,
		taskName: e.name,
		status: "running",
		currentPage: m,
		maxPages: u,
		rowCount: f.length,
		lastPageAdded: 0,
		message: l ? `从第 ${m} 页断点继续（已恢复 ${f.length} 条）…` : e.paginationMode === "api_replay" ? "准备通过 API 协议直采引擎发起高速翻页请求…" : "准备连接当前页面并提取第 1 页…",
		previewRows: f.slice(-6),
		startedAt: c,
		updatedAt: Date.now()
	});
	let b = async (e) => {
		await Ie({
			taskId: y.id,
			taskName: y.name,
			tabId: s,
			pageUrl: g,
			pageTitle: _,
			currentPage: e,
			maxPages: u,
			columns: ae(f, y.fields),
			rows: f,
			seenFingerprints: [],
			updatedAt: (/* @__PURE__ */ new Date()).toISOString()
		});
	};
	try {
		let e = await R();
		if (y.paginationMode === "api_replay") {
			let e = y.apiReplay;
			if (!e?.urlTemplate?.trim()) throw Error("请先在 API 协议直采设置中选择已录制的接口或填写接口 URL");
			await Q(s);
			let n = Math.max(120, Math.min(5e3, y.waitMs || 350));
			for (let r = m; r <= u; r++) {
				if (await W()) {
					h = !0;
					break;
				}
				let a = t(e, r), o = await chrome.tabs.sendMessage(s, {
					type: "SENTINEL_API_REPLAY_FETCH",
					url: a.url,
					method: a.method,
					headers: a.headers,
					body: a.body
				});
				if (!o?.ok) {
					if (o?.status === 401 || o?.status === 403) {
						h = !0, await K(s, `API 返回 HTTP ${o.status}，登录态可能过期，已保存断点`, !0);
						break;
					}
					throw Error(o?.error || `API 直采第 ${r} 页失败（HTTP ${o?.status || 0}）`);
				}
				let l;
				try {
					l = JSON.parse(o.text || "null");
				} catch {
					throw Error(`第 ${r} 页接口未返回有效 JSON`);
				}
				let m = i(l, e.arrayPath, e.fieldMap || []), { merged: g, addedCount: _ } = ie(f, m, y.dedupeByRow !== !1, d);
				if (f = g, p = r, await b(r), await U({
					taskId: y.id,
					taskName: y.name,
					status: "running",
					currentPage: r,
					maxPages: u,
					rowCount: f.length,
					lastPageAdded: _,
					message: `⚡ API 协议直采第 ${r} / ${u} 页（本页 +${_}，累计 ${f.length} 条）`,
					previewRows: f.slice(-6),
					startedAt: c,
					updatedAt: Date.now()
				}), f.length >= d || r >= u || m.length === 0 || _ === 0) break;
				let v = y.humanDelayJitter ? Math.floor(Math.random() * 250) : 0;
				await new Promise((e) => setTimeout(e, n + v));
			}
		} else if (y.paginationMode === "all_matching_tabs") {
			let e = await chrome.tabs.query({ windowId: o.windowId }), t = (y.urlPattern || "").trim();
			if (!t) try {
				t = `${new URL(o.url).origin}/*`;
			} catch {
				t = "*";
			}
			let n = e.filter((e) => e.id !== void 0 && e.url && /^https?:\/\//i.test(e.url) && a(e.url, t)), r = Math.min(u, Math.max(1, n.length));
			for (let e = Math.max(0, m - 1); e < r; e++) {
				if (await W()) {
					h = !0;
					break;
				}
				let t = n[e];
				if (t.id !== void 0) try {
					await Q(t.id), y.preScrollPage && await chrome.tabs.sendMessage(t.id, { type: "SENTINEL_SCRAPE_PRESCROLL" }).catch(() => {});
					let n = await chrome.tabs.sendMessage(t.id, {
						type: "SENTINEL_SCRAPE_EXTRACT_PAGE",
						task: y
					});
					if (n?.challengeDetected) {
						h = !0;
						break;
					}
					let i = (n?.rows || []).map((e) => ({
						...e,
						来源页面: e.来源页面 || n?.pageTitle || t.title || "",
						页面链接: e.页面链接 || n?.pageUrl || t.url || ""
					})), { merged: a, addedCount: o } = ie(f, i, y.dedupeByRow !== !1, d);
					f = a, p = e + 1, await b(p), await U({
						taskId: y.id,
						taskName: y.name,
						status: "running",
						currentPage: e + 1,
						maxPages: r,
						rowCount: f.length,
						lastPageAdded: o,
						message: `已采集第 ${e + 1} / ${r} 个标签页（累计 ${f.length} 条）`,
						previewRows: f.slice(-6),
						startedAt: c,
						updatedAt: Date.now()
					});
				} catch {}
			}
		} else {
			await Q(s);
			let t = {
				drilled: 0,
				maxDetails: Math.max(1, Math.min(200, y.detailEnrich?.maxDetails || 20)),
				startedAt: c,
				page: 1,
				maxPages: u,
				totalSoFar: f.length
			};
			for (let n = m; n <= u; n++) {
				if (await W()) {
					h = !0;
					break;
				}
				y.preScrollPage && (await U({
					taskId: y.id,
					taskName: y.name,
					status: "running",
					currentPage: n,
					maxPages: u,
					rowCount: f.length,
					lastPageAdded: 0,
					message: `第 ${n} 页：正在慢速滚屏以触发懒加载商品与主图…`,
					previewRows: f.slice(-6),
					startedAt: c,
					updatedAt: Date.now()
				}), await chrome.tabs.sendMessage(s, { type: "SENTINEL_SCRAPE_PRESCROLL" }).catch(() => {}));
				let r = await chrome.tabs.sendMessage(s, {
					type: "SENTINEL_SCRAPE_EXTRACT_PAGE",
					task: y
				});
				if (n === 1 && y.mode === "list" && y.itemSelector.trim() && r?.ok && !r.challengeDetected && (r.rows?.length || 0) === 0) {
					await U({
						taskId: y.id,
						taskName: y.name,
						status: "running",
						currentPage: 1,
						maxPages: u,
						rowCount: f.length,
						lastPageAdded: 0,
						message: "检测到原选择器失效，正在呼叫 AI 自动自愈修复选择器…",
						previewRows: f.slice(-6),
						startedAt: c,
						updatedAt: Date.now()
					});
					let t = await ft(s, y, e);
					if (t) {
						y = {
							...y,
							itemSelector: t
						};
						let e = await chrome.tabs.sendMessage(s, {
							type: "SENTINEL_SCRAPE_EXTRACT_PAGE",
							task: y
						});
						e?.ok && (e.rows?.length || 0) > 0 && (r = e, await Me(y).catch(() => {}), await K(s, `AI 已自动自愈选择器并恢复提取（命中 ${e.rows.length} 条）`));
					}
				}
				if (!r?.ok) throw Error(`第 ${n} 页提取失败（请确认选择器有效并保持页面打开）`);
				if (r.challengeDetected) {
					h = !0, await b(p), await K(s, `${r.challengeDetected}（已保存断点，完成验证后可一键继续）`, !0);
					break;
				}
				p = n, g = r.pageUrl || g, _ = r.pageTitle || _;
				let i = r.rows || [];
				y.detailEnrich?.enabled && y.detailEnrich.mode === "click_row" && i.length > 0 && t.drilled < t.maxDetails && (t.page = n, t.totalSoFar = f.length, i = await pt(s, y, i, t), await W() && (h = !0));
				let { merged: a, addedCount: o } = ie(f, i, y.dedupeByRow !== !1, d);
				if (f = a, await b(n), await U({
					taskId: y.id,
					taskName: y.name,
					status: "running",
					currentPage: n,
					maxPages: u,
					rowCount: f.length,
					lastPageAdded: o,
					message: `已完成第 ${n} / ${u} 页（本页新增 ${o} 条，累计 ${f.length} 条）`,
					previewRows: f.slice(-6),
					startedAt: c,
					updatedAt: Date.now()
				}), h || f.length >= d || n >= u || y.paginationMode === "none" || y.mode === "single") break;
				if (n > m && o === 0) {
					if (v++, y.paginationMode === "click_next" || v >= 2) break;
				} else v = 0;
				if (y.paginationMode === "click_next" && (!r.nextPageFound || r.nextPageDisabled)) break;
				if (await W()) {
					h = !0;
					break;
				}
				if (y.humanDelayJitter) {
					let e = 450 + Math.floor(Math.random() * 1250);
					await new Promise((t) => setTimeout(t, e));
				}
				await U({
					taskId: y.id,
					taskName: y.name,
					status: "running",
					currentPage: n,
					maxPages: u,
					rowCount: f.length,
					lastPageAdded: o,
					message: y.paginationMode === "scroll_load" ? `正在向下滚动加载第 ${n + 1} 批数据…` : `正在点击翻页前往第 ${n + 1} 页…`,
					previewRows: f.slice(-6),
					startedAt: c,
					updatedAt: Date.now()
				});
				try {
					if (!(await chrome.tabs.sendMessage(s, {
						type: "SENTINEL_SCRAPE_ADVANCE",
						task: y,
						prevFingerprint: r.pageFingerprint || ""
					}))?.advanced) break;
				} catch {
					try {
						await Y(s, 16e3), await new Promise((e) => setTimeout(e, Math.max(800, y.waitMs || 1500))), await Q(s);
					} catch {
						break;
					}
				}
			}
		}
		!h && y.detailEnrich?.enabled && f.length > 0 && (f = await mt(y, f, c, p, u));
		let r = [...e.globalRedactPatterns || [], ...y.redactPatterns || []], l = oe(f, r), x = ae(l, y.fields), S = {
			id: `sres_${Date.now().toString(36)}`,
			taskId: y.id,
			taskName: y.name,
			pageUrl: g,
			pageTitle: _,
			pagesScraped: p,
			stoppedByUser: h,
			columns: x,
			rows: l,
			createdAt: (/* @__PURE__ */ new Date()).toISOString()
		};
		await Pe(S), h ? f.length > 0 && await b(p) : await Ie(null);
		let C = h ? `已暂停并保存断点：共保留 ${p} 页 / ${l.length} 条数据` : `采集完成：共 ${p} 页 / ${l.length} 条数据`;
		if (n && l.length > 0) try {
			let e = await dt(y, S, s);
			C = e.ok ? `${C} · ${e.detail}` : `${C}（投递失败：${e.detail}）`;
		} catch (e) {
			C = `${C}（投递失败：${e instanceof Error ? e.message : String(e)}）`;
		}
		else await K(s, C);
		return await U({
			taskId: y.id,
			taskName: y.name,
			status: h ? "stopped" : "done",
			currentPage: p,
			maxPages: u,
			rowCount: l.length,
			lastPageAdded: 0,
			message: C,
			previewRows: l.slice(0, 8),
			startedAt: c,
			updatedAt: Date.now()
		}), S;
	} catch (e) {
		let t = e instanceof Error ? e.message : String(e);
		return f.length > 0 && await b(p), await U({
			taskId: y.id,
			taskName: y.name,
			status: "error",
			currentPage: p,
			maxPages: u,
			rowCount: f.length,
			lastPageAdded: 0,
			message: `采集中断：${t}${f.length > 0 ? "（已保留断点，可一键续采）" : ""}`,
			previewRows: f.slice(0, 6),
			startedAt: c,
			updatedAt: Date.now()
		}), await K(s, `采集失败：${t}`, !0), null;
	}
}
var gt = !1;
async function _t() {
	return (await chrome.tabs.query({})).filter((e) => e.id !== void 0 && e.url && /^https?:\/\//i.test(e.url)).slice(0, 30).map((e) => ({
		id: e.id,
		title: (e.title || e.url || "").slice(0, 120),
		url: e.url || "",
		active: !!e.active
	}));
}
async function vt(e) {
	let t = typeof e == "number" ? e : Number(e);
	if (Number.isInteger(t) && t > 0) {
		let e = await chrome.tabs.get(t).catch(() => void 0);
		if (e?.id && e.url && /^https?:\/\//i.test(e.url)) return e;
	}
	let [n] = await chrome.tabs.query({
		active: !0,
		lastFocusedWindow: !0
	});
	return n?.id && n.url && /^https?:\/\//i.test(n.url) ? n : (await chrome.tabs.query({})).find((e) => e.id !== void 0 && e.url && /^https?:\/\//i.test(e.url));
}
async function yt(e, t) {
	try {
		if (t.action === "list_tabs") {
			let n = await _t();
			await k(e, t.id, {
				ok: !0,
				data: { tabs: n }
			});
			return;
		}
		if (t.action === "sniff_page") {
			let n = await vt(t.payload?.tab_id);
			if (!n?.id) {
				await k(e, t.id, {
					ok: !1,
					error: "未找到可嗅探的 http/https 标签页"
				});
				return;
			}
			await Q(n.id);
			let r = await chrome.tabs.sendMessage(n.id, { type: "SENTINEL_SNIFF_PAGE" });
			if (!r?.ok || !r.sniff) {
				await k(e, t.id, {
					ok: !1,
					error: r?.error || "页面嗅探失败"
				});
				return;
			}
			await k(e, t.id, {
				ok: !0,
				data: {
					tab_id: n.id,
					page_url: r.sniff.pageUrl,
					page_title: r.sniff.pageTitle,
					candidates: r.sniff.candidates,
					next_page_candidates: r.sniff.nextPageCandidates,
					recorded_apis: r.sniff.recordedApis.map((e) => ({
						url: e.url,
						method: e.method,
						array_paths: e.arrayPaths
					}))
				}
			});
			return;
		}
		if (t.action === "run_scrape") {
			let n = await vt(t.payload?.tab_id);
			if (!n?.id || !n.url) {
				await k(e, t.id, {
					ok: !1,
					error: "未找到可采集的 http/https 标签页"
				});
				return;
			}
			await Q(n.id);
			let r = (await chrome.tabs.sendMessage(n.id, { type: "SENTINEL_SNIFF_PAGE" }))?.sniff;
			if (!r) {
				await k(e, t.id, {
					ok: !1,
					error: "无法嗅探目标页面结构"
				});
				return;
			}
			let i = String(t.payload?.goal || "提取页面列表结构化数据").trim(), a = await E(e, {
				goal: i,
				mode: "scrape",
				sniff: r
			}), o = ne({
				urlPattern: n.url.split("#")[0],
				name: a.task_name || a.name || n.title || "远程采集"
			});
			o.itemSelector = a.item_selector, o.fields = (a.fields || []).map((e, t) => ({
				id: `rf_${t}_${Date.now().toString(36)}`,
				name: e.name,
				selector: e.selector,
				extractType: e.extract_type || "text"
			})), a.detail_enrich?.enabled && (o.detailEnrich = {
				enabled: !0,
				mode: a.detail_enrich.mode || (a.detail_enrich.link_column ? "tab" : "click_row"),
				linkColumn: a.detail_enrich.link_column || "",
				clickTargetSelector: a.detail_enrich.click_target_selector || "",
				autoExtractBody: a.detail_enrich.auto_extract_body !== !1,
				maxDetails: a.detail_enrich.max_details || 20,
				delayMs: a.detail_enrich.delay_ms || 650,
				fields: (a.detail_enrich.fields || []).map((e, t) => ({
					id: `rdf_${t}_${Date.now().toString(36)}`,
					name: e.name,
					selector: e.selector,
					extractType: e.extract_type || "text"
				}))
			}), o.paginationMode = a.pagination_mode || "none", o.nextPageSelector = a.next_page_selector || "";
			let s = Number(t.payload?.max_pages), c = Number(t.payload?.max_items);
			o.maxPages = Number.isFinite(s) && s > 0 ? Math.min(50, s) : a.max_pages || 5, o.maxItems = Number.isFinite(c) && c > 0 ? Math.min(5e3, c) : 200, await chrome.tabs.sendMessage(n.id, {
				type: "SENTINEL_PREVIEW_HIGHLIGHT",
				itemSelector: o.itemSelector,
				nextSelector: o.nextPageSelector,
				message: `星序 Agent 正在远程采集：${o.name}`
			}).catch(() => {});
			let l = await ht(o, !1, { targetTabId: n.id });
			if (!l) {
				await k(e, t.id, {
					ok: !1,
					error: "远程采集未返回结果"
				});
				return;
			}
			let u = l.rows, d = l.columns, f = "";
			if (t.payload?.auto_clean && u.length > 0) try {
				let t = await O(e, {
					columns: d,
					rows: u.slice(0, 150),
					goal: i
				});
				t.rows?.length && (u = t.rows, d = [...d, ...t.added_columns || []], f = t.summary || "");
			} catch {}
			let p = 0, m = [];
			if (t.payload?.track_price && u.length > 0) try {
				let t = await ee(e, {
					sourceRule: o.name,
					pageUrl: l.pageUrl,
					rows: u.slice(0, 200)
				});
				p = t.ingested, m = t.alerts || [];
			} catch {}
			await k(e, t.id, {
				ok: !0,
				data: {
					task_name: o.name,
					plan_explanation: a.explanation,
					page_url: l.pageUrl,
					page_title: l.pageTitle,
					pages_scraped: l.pagesScraped,
					row_count: u.length,
					columns: d,
					rows: u.slice(0, 150),
					cleaned_summary: f || void 0,
					series_ingested: p || void 0,
					series_alerts: m.length > 0 ? m : void 0
				}
			});
			return;
		}
		await k(e, t.id, {
			ok: !1,
			error: `未知远程指令: ${t.action}`
		});
	} catch (n) {
		await k(e, t.id, {
			ok: !1,
			error: n instanceof Error ? n.message : String(n)
		}).catch(() => {});
	}
}
async function $() {
	if (!gt) {
		gt = !0;
		try {
			for (let e = 0; e < 4; e++) {
				let e = await R();
				if (!e.serverUrl?.trim() || !e.pairingToken?.trim()) break;
				try {
					let t = await te(e, await _t(), 12);
					if (t.commands && t.commands.length > 0) for (let n of t.commands) await yt(e, n);
				} catch {
					break;
				}
			}
		} finally {
			gt = !1;
		}
	}
}
chrome.tabs.onUpdated.addListener((e, t, n) => {
	t.status === "complete" && n.url && /^https?:\/\//i.test(n.url) && n.autoDiscardable !== !1 && (async () => {
		(await z()).some((e) => e.enabled && X(e, [n]).length > 0) && await chrome.tabs.update(e, { autoDiscardable: !1 }).catch(() => {});
	})();
}), We(), $(), chrome.runtime.onMessage.addListener((e, t, n) => {
	if (!e || typeof e != "object") return !1;
	if (e.type === "SENTINEL_SNAPSHOT") return (async () => {
		try {
			let r = e.payload, i = await q(r, t.tab, !1);
			r?.ruleId && r.source === "xhr" && tt(r.ruleId, i), n({
				ok: !0,
				...i
			});
		} catch (e) {
			n({
				ok: !1,
				error: e instanceof Error ? e.message : String(e)
			});
		}
	})(), !0;
	if (e.type === "SENTINEL_SEED_RULE_XHR") return (async () => {
		try {
			let t = String(e.ruleId || "").trim(), r = e.request;
			t && r?.url && await V(t, {
				...(await B())[t] || { triggerCount: 0 },
				lastXhrRequest: r
			}), n({ ok: !0 });
		} catch (e) {
			n({
				ok: !1,
				error: e instanceof Error ? e.message : String(e)
			});
		}
	})(), !0;
	if (e.type === "SENTINEL_RUN_RULE_NOW") return (async () => {
		try {
			let t = (await z()).find((t) => t.id === e.ruleId);
			if (!t) {
				n({
					ok: !1,
					error: "未找到对应规则"
				});
				return;
			}
			n({
				ok: !0,
				...await lt(t, !0)
			});
		} catch (e) {
			n({
				ok: !1,
				error: e instanceof Error ? e.message : String(e)
			});
		}
	})(), !0;
	if (e.type === "SENTINEL_QUICK_CLIP") return (async () => {
		try {
			let [t] = await chrome.tabs.query({
				active: !0,
				lastFocusedWindow: !0
			});
			n(await ut({
				tab: t,
				...e.payload
			}));
		} catch (e) {
			n({
				ok: !1,
				detail: e instanceof Error ? e.message : String(e)
			});
		}
	})(), !0;
	if (e.type === "SENTINEL_CLEAR_BADGE") return (async () => {
		try {
			await ke(0), n({ ok: !0 });
		} catch {
			n({ ok: !1 });
		}
	})(), !0;
	if (e.type === "SENTINEL_PICK_RESULT") return (async () => {
		await chrome.storage.local.set({ ws_last_pick_v1: {
			...e.payload,
			pickedAt: Date.now()
		} }), n({ ok: !0 });
	})(), !0;
	if (e.type === "SENTINEL_START_SCRAPE") {
		let t = e.task, r = !!e.autoDeliver;
		return t ? (ht(t, r), n({
			ok: !0,
			started: !0
		}), !1) : (n({
			ok: !1,
			error: "采集任务配置缺失"
		}), !1);
	}
	if (e.type === "SENTINEL_STOP_SCRAPE") return (async () => {
		await Le(!0), n({ ok: !0 });
	})(), !0;
	if (e.type === "SENTINEL_RESUME_SCRAPE") return (async () => {
		try {
			let t = await Fe();
			if (!t) {
				n({
					ok: !1,
					error: "当前没有可恢复的采集断点"
				});
				return;
			}
			let r = await Ae(), i = e.task || r.find((e) => e.id === t.taskId);
			if (!i) {
				n({
					ok: !1,
					error: "未找到断点对应的采集任务"
				});
				return;
			}
			ht(i, !!e.autoDeliver, {
				resumeCheckpoint: t,
				targetTabId: t.tabId
			}), n({
				ok: !0,
				started: !0
			});
		} catch (e) {
			n({
				ok: !1,
				error: e instanceof Error ? e.message : String(e)
			});
		}
	})(), !0;
	if (e.type === "SENTINEL_SILENT_RELOAD_TAB") {
		let t = Number(e.tabId);
		return !Number.isInteger(t) || t <= 0 ? (n({
			ok: !1,
			error: "无效的标签页 ID"
		}), !1) : ((async () => {
			try {
				await it(t), n({ ok: !0 });
			} catch (e) {
				n({
					ok: !1,
					error: e instanceof Error ? e.message : String(e)
				});
			}
		})(), !0);
	}
	return e.type === "SENTINEL_PING_REMOTE_BRIDGE" ? ($(), n({ ok: !0 }), !1) : e.type === "SENTINEL_DELIVER_SCRAPE" && ((async () => {
		try {
			let t = e.task, r = e.result || await Ne();
			if (!r || r.rows.length === 0) {
				n({
					ok: !1,
					detail: "当前没有可投递的采集结果"
				});
				return;
			}
			let [i] = await chrome.tabs.query({
				active: !0,
				lastFocusedWindow: !0
			});
			n(await dt(t, r, i?.id));
		} catch (e) {
			n({
				ok: !1,
				detail: e instanceof Error ? e.message : String(e)
			});
		}
	})(), !0);
});
