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
	let r = e.itemRecords ? e.itemRecords.map((e) => {
		let n = {};
		for (let [r, i] of Object.entries(e.fields || {})) n[r] = s(i, t);
		return {
			...e,
			text: s(e.text, t),
			title: s(e.title, t),
			fields: n
		};
	}) : void 0;
	return {
		...e,
		text: s(e.text, t),
		items: (e.items || []).map((e) => s(e, t)),
		...r ? { itemRecords: r } : {},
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
		if (t === 0 || t === 6) return "已开启「仅工作日巡检」，周末自动暂停";
	}
	if (!t.quietHoursEnabled) return null;
	let n = d(t.quietStart), r = d(t.quietEnd);
	if (n === null || r === null || n === r) return null;
	let i = e.getHours() * 60 + e.getMinutes();
	return (n < r ? i >= n && i < r : i >= n || i < r) ? `夜间免打扰时段（${t.quietStart}–${t.quietEnd}）暂停巡检` : null;
}
function p(e, t) {
	return f(e, t) !== null;
}
function m(e, t, n, r, i) {
	let a = (i || "login,signin,sso,cas/login,oauth,authorize,auth/login,passport").split(",").map((e) => e.trim().toLowerCase()).filter(Boolean), o = (e || "").toLowerCase(), s = (t || "").toLowerCase();
	if (s && o && s !== o) {
		for (let e of a) if (!o.includes(e) && s.includes(e)) return `页面重定向至登录地址（匹配 ${e}）`;
	}
	let c = (n || "").toLowerCase();
	if (c.includes("登录") || c.includes("sign in") || c.includes("log in") || c.includes("统一身份认证") || c.includes("单点登录")) return `页面标题提示需要重新登录（${n}）`;
	let l = (r || "").toLowerCase();
	return l.includes("type=\"password\"") && (l.includes("登录") || l.includes("sign in") || l.includes("sso")) ? "页面出现密码登录表单，当前登录态可能已过期" : null;
}
function h(e) {
	let t = 0x811c9dc5;
	for (let n = 0; n < e.length; n++) t ^= e.charCodeAt(n), t = Math.imul(t, 16777619);
	return (t >>> 0).toString(16).padStart(8, "0");
}
function g(e) {
	return (e || "").replace(/-?\d+(?:[.,]\d+)?/g, "#").replace(/\s+/g, " ").trim();
}
function _(e, t) {
	let n = o(e);
	if (n === null) return !1;
	let r = g(e);
	if (!r.includes("#")) return !1;
	for (let e of t) {
		if (g(e) !== r) continue;
		let t = o(e);
		if (t !== null && n <= t) return !0;
	}
	return !1;
}
function v(e) {
	let t = (e || "").trim().toLowerCase();
	return !t || /^(加载中|正在加载|loading|please wait|刷新中)[.。…]*$/i.test(t);
}
function y(e) {
	let t = (e || "").trimStart().slice(0, 128).toLowerCase();
	return t.startsWith("<!doctype") || t.startsWith("<html") || t.startsWith("<head") || t.startsWith("<body") || t.startsWith("<script") || t.startsWith("<?xml");
}
function b(e, t, n, r = Date.now()) {
	let i = t || { triggerCount: 0 }, a = (n.text || "").trim(), s = n.items && n.items.length > 0 ? n.items : a ? a.split(/\r?\n/) : [], c = Array.from(new Set(s.map((e) => e.trim()).filter(Boolean))), l = o(a), u = h(e.captureMode === "list" || c.length > 1 ? c.join("\n") : a), d = i.lastCheckedAt === void 0 && i.lastFingerprint === void 0;
	if (!d && (c.length === 0 || v(a)) && (i.lastNonEmptyItems?.length || 0) > 0) {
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
	let m = new Set(f), g = new Set(c), y = c.filter((e) => !m.has(e)), b = f.filter((e) => !g.has(e)), x = y.filter((e) => !_(e, b)), S = i.lastNumber ?? null, C = S !== null && l !== null ? Number((l - S).toFixed(4)) : void 0, w = {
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
function x(e, t) {
	return (e || "").replace(/\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}/g, (e, n) => t[n] ?? "");
}
function S(e) {
	let t = (e || "").trim();
	if (!t || !/^https?:\/\//i.test(t) || t.includes("*")) return !1;
	try {
		return new URL(t), !0;
	} catch {
		return !1;
	}
}
function C(e) {
	let t = (e || "").trim();
	if (!t || t.startsWith("/")) return "";
	if (S(t)) return t;
	if (/^https?:\/\//i.test(t) && t.includes("*")) {
		let e = t.slice(0, t.indexOf("*")).trim();
		if (S(e)) return e;
	}
	return "";
}
function w(e, t, n) {
	if (e.captureMode !== "xhr") return !1;
	let r = t.trim();
	if (!r) return !1;
	if (n && r === n.trim()) return !0;
	let i = (e.xhrUrlPattern || "").trim();
	return !!(i && i !== "*" && a(r, i));
}
function T(e, t, n) {
	if (S(t) && !w(e, t, n)) return t.trim();
	let r = C(e.urlPattern), i = !!r && !w(e, r, n), o = S(e.targetUrl) && !w(e, e.targetUrl, n);
	return o && i && (e.urlPattern || "").includes("*") && a(e.targetUrl, e.urlPattern) ? e.targetUrl.trim() : i ? r : o || S(e.targetUrl) ? e.targetUrl.trim() : S(t) ? t.trim() : "";
}
// extensions/web-sentinel/src/shared/client.ts
function E(e) {
	return (e || "").trim().replace(/\/+$/, "");
}
function D(e) {
	return {
		"Content-Type": "application/json",
		Authorization: `Bearer ${(e || "").trim()}`,
		"X-Web-Sentinel-Token": (e || "").trim()
	};
}
async function O(e) {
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
async function k(e, t) {
	let n = E(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("未配置星序连接（请在「连接与设置」填入服务地址与配对 Token）");
	return O(await fetch(`${n}/api/v1/web-sentinel/bridge/events`, {
		method: "POST",
		headers: D(e.pairingToken),
		body: JSON.stringify(t)
	}));
}
async function ee(e, t) {
	let n = E(e.serverUrl);
	return !n || !e.pairingToken.trim() ? { ok: !1 } : O(await fetch(`${n}/api/v1/web-sentinel/bridge/catalog`, {
		method: "POST",
		headers: D(e.pairingToken),
		body: JSON.stringify({ rules: t })
	}));
}
async function te(e, t) {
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
	let a = e.bodyTemplate?.trim() ? x(e.bodyTemplate, i) : JSON.stringify(t), o = await fetch(n, {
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
async function ne(e, t) {
	let n = E(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("请先在「设置」连接星序后再使用 AI 一句话配置");
	let r = await O(await fetch(`${n}/api/v1/web-sentinel/bridge/ai/plan`, {
		method: "POST",
		headers: D(e.pairingToken),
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
async function re(e, t) {
	let n = E(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("未配置星序连接");
	let r = await O(await fetch(`${n}/api/v1/web-sentinel/bridge/ai/heal`, {
		method: "POST",
		headers: D(e.pairingToken),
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
async function ie(e, t) {
	let n = E(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("请先在「设置」连接星序后再使用 AI 清洗拆列");
	let r = await O(await fetch(`${n}/api/v1/web-sentinel/bridge/ai/clean`, {
		method: "POST",
		headers: D(e.pairingToken),
		body: JSON.stringify({
			columns: t.columns,
			rows: t.rows,
			instruction: t.goal || ""
		})
	}));
	return !r.summary && r.explanation && (r.summary = r.explanation), r;
}
async function ae(e, t) {
	let n = E(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("请先在「设置」连接星序");
	return O(await fetch(`${n}/api/v1/web-sentinel/bridge/series/ingest`, {
		method: "POST",
		headers: D(e.pairingToken),
		body: JSON.stringify({
			source_rule: t.sourceRule || "",
			page_url: t.pageUrl,
			rows: t.rows
		})
	}));
}
async function oe(e, t, n = 0) {
	let r = E(e.serverUrl);
	if (!r || !e.pairingToken.trim()) return {
		ok: !1,
		commands: []
	};
	let i = new AbortController(), a = setTimeout(() => i.abort(), Math.max(1e4, (n + 10) * 1e3));
	try {
		return await O(await fetch(`${r}/api/v1/web-sentinel/bridge/commands/poll`, {
			method: "POST",
			headers: D(e.pairingToken),
			body: JSON.stringify({
				tabs: t,
				wait_sec: n
			}),
			signal: i.signal
		}));
	} finally {
		clearTimeout(a);
	}
}
async function se(e, t, n) {
	let r = E(e.serverUrl);
	r && e.pairingToken.trim() && await fetch(`${r}/api/v1/web-sentinel/bridge/commands/${encodeURIComponent(t)}/result`, {
		method: "POST",
		headers: D(e.pairingToken),
		body: JSON.stringify(n)
	});
}
// extensions/web-sentinel/src/shared/scrape.ts
function ce(e) {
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
function le(e, t) {
	let n = (e || "").trim();
	if (!n || /^javascript:/i.test(n) || n === "#") return "";
	try {
		let e = n.startsWith("//") ? `https:${n}` : n;
		return new URL(e, t || "https://localhost").href;
	} catch {
		return n;
	}
}
function ue(e) {
	return Object.keys(e).sort().map((t) => `${t}=${(e[t] || "").trim()}`).join("");
}
function de(e, t, n, r) {
	let i = Math.max(1, r || 500), a = [...e], o = n ? new Set(e.map(ue)) : null, s = 0;
	for (let e of t) {
		if (a.length >= i) break;
		if (Object.values(e).some((e) => String(e || "").trim() !== "")) {
			if (o) {
				let t = ue(e);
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
function fe(e, t) {
	let n = [], r = /* @__PURE__ */ new Set();
	for (let e of t || []) {
		let t = e.name.trim();
		t && !r.has(t) && (r.add(t), n.push(t));
	}
	for (let t of e) for (let e of Object.keys(t)) r.has(e) || (r.add(e), n.push(e));
	return n;
}
function pe(e, t) {
	return !t || t.length === 0 ? e : e.map((e) => {
		let n = {};
		for (let [r, i] of Object.entries(e)) n[r] = s(String(i ?? ""), t);
		return n;
	});
}
function me(e) {
	return String(e ?? "").replace(/\|/g, "\\|").replace(/\r?\n/g, " ").trim();
}
function he(e, t, n = 50) {
	if (e.length === 0 || t.length === 0) return "（无数据）";
	let r = e.slice(0, n), i = [
		`| # | ${t.map(me).join(" | ")} |`,
		`| --- | ${t.map(() => "---").join(" | ")} |`,
		...r.map((e, n) => `| ${n + 1} | ${t.map((t) => me(e[t] || "")).join(" | ")} |`)
	];
	return e.length > r.length && i.push(`\n> 仅内联展示前 ${r.length} 条，完整 ${e.length} 条记录已作为数据附件一并附上。`), i.join("\n");
}
function ge(e) {
	let t = String(e ?? "");
	return /[",\r\n]/.test(t) ? `"${t.replace(/"/g, "\"\"")}"` : t;
}
function _e(e, t) {
	return t.length === 0 ? "" : "﻿" + [t.map(ge).join(","), ...e.map((e) => t.map((t) => ge(e[t] || "")).join(","))].join("\r\n");
}
function ve(e) {
	return JSON.stringify(e, null, 2);
}
function ye(e, t) {
	let n = e.deliverFormat || "markdown", r = n === "json" ? 25 : 40, i = "", a = "", o = "application/json", s = "", c = (e.name || "scrape").replace(/[^a-zA-Z0-9\u4e00-\u9fa5_-]+/g, "_").replace(/^_+|_+$/g, "").slice(0, 32) || "scrape";
	return n === "csv" ? (a = `${c}_${t.rows.length}rows.csv`, o = "text/csv", s = _e(t.rows, t.columns), i = he(t.rows, t.columns, r)) : n === "json" ? (a = `${c}_${t.rows.length}rows.json`, o = "application/json", s = ve(t.rows), i = t.rows.length <= r ? `\`\`\`json\n${s}\n\`\`\`` : `\`\`\`json\n${ve(t.rows.slice(0, r))}\n\`\`\`\n> 仅内联展示前 ${r} 条，完整 ${t.rows.length} 条记录已作为 JSON 附件附上。`) : (a = `${c}_${t.rows.length}rows.json`, o = "application/json", s = ve(t.rows), i = he(t.rows, t.columns, r)), {
		prompt: x(e.promptTemplate, {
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
var be = "目标页面登录已过期，请先重新登录后重试", xe = [
	"id",
	"item_id",
	"itemid",
	"task_id",
	"taskid",
	"affair_id",
	"affairid",
	"flow_id",
	"flowid",
	"process_id",
	"processid",
	"order_id",
	"orderid",
	"ticket_id",
	"ticketid",
	"doc_id",
	"docid",
	"record_id",
	"recordid",
	"sn",
	"uuid"
], Se = [
	"title",
	"subject",
	"taskName",
	"processName",
	"name",
	"summary",
	"affairTitle",
	"docTitle"
], Ce = [
	"detail_url",
	"detailUrl",
	"pc_url",
	"pcUrl",
	"open_url",
	"openUrl",
	"form_url",
	"formUrl",
	"jump_url",
	"jumpUrl",
	"url",
	"link",
	"href"
];
function we(e) {
	return `${e}_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`;
}
function Te(e) {
	return {
		id: we("sub"),
		name: "新详情分型",
		matchUrlPattern: "",
		matchKeyword: "",
		matchField: "",
		matchFieldPattern: "",
		detailMode: "tab",
		linkField: "",
		detailUrlTemplate: "",
		clickTargetSelector: "",
		autoExtractBody: !0,
		captureScreenshot: !1,
		refreshPendingDetails: !1,
		refreshIntervalMin: 10,
		fields: [],
		actions: [],
		...e
	};
}
function Ee(e, t) {
	let n = Object.entries(e || {}).map(([e, t]) => [e.trim(), (t || "").replace(/\r\n?/g, "\n").trim()]).filter(([e, t]) => e.length > 0 && t.length > 0).sort(([e], [t]) => e < t ? -1 : +(e > t)), r = (t || "").replace(/\r\n?/g, "\n").trim();
	return n.length === 0 && !r ? "" : Oe(n.map(([e, t]) => `${e}=${t}`).join("") + "" + r);
}
function De(e) {
	let t = Number(e);
	return !Number.isFinite(t) || t <= 0 ? 10 : Math.max(2, Math.min(180, Math.round(t)));
}
function Oe(e) {
	let t = 0x811c9dc5, n = 522970236;
	for (let r = 0; r < e.length; r++) {
		let i = e.charCodeAt(r);
		t ^= i, t = Math.imul(t, 16777619), n ^= i + r, n = Math.imul(n, 0x85ebca77);
	}
	return (t >>> 0).toString(16).padStart(8, "0") + (n >>> 0).toString(16).padStart(8, "0");
}
function ke(e, t) {
	if (!e || !t.trim()) return "";
	let n = t.trim();
	if (e[n] !== void 0) return String(e[n] || "").trim();
	let r = n.toLowerCase();
	for (let [t, n] of Object.entries(e)) if (t.toLowerCase() === r) return String(n || "").trim();
	return "";
}
function Ae(e, t) {
	let n = (e || "rule").trim();
	if (t.fields) for (let e of xe) {
		let r = ke(t.fields, e);
		if (r && r.length <= 160) return `wsi_${Oe(`${n}|id:${r}`)}`;
	}
	let r = (t.detailUrl || "").trim();
	return r && /^https?:\/\//i.test(r) ? `wsi_${Oe(`${n}|url:${r}`)}` : `wsi_${Oe(`${n}|txt:${(t.text || "").replace(/\s+/g, " ").trim()}`)}`;
}
var je = 9e4;
function Me(e, t) {
	let n = De(e) * 6e4;
	return t ? Math.min(n, je) : n;
}
function Ne(e) {
	return Object.entries(e || {}).map(([e, t]) => [e.trim(), (t || "").trim()]).filter(([e, t]) => e.length > 0 && t.length > 0).map(([e]) => e).sort();
}
function Pe(e, t) {
	let n = Ne(t.drilledFields), r = n.length, i = (t.detailBody || "").trim().length;
	if (!t.detailHash || r === 0 && i === 0) return {
		accept: !1,
		reason: "empty",
		fieldKeys: n,
		fieldCount: r,
		bodyLen: i
	};
	if (e?.detailHash && t.detailHash === e.detailHash) return {
		accept: !1,
		reason: "unchanged",
		fieldKeys: n,
		fieldCount: r,
		bodyLen: i
	};
	let a = e?.detailFieldCount || 0;
	if (a > 0 && r < a) {
		let t = new Set(n.map((e) => e.toLowerCase())), a = e?.detailFieldKeys || [];
		if (!(a.length > 0) || a.some((e) => !t.has(e.toLowerCase()))) return {
			accept: !1,
			reason: "partial_regression",
			fieldKeys: n,
			fieldCount: r,
			bodyLen: i
		};
	}
	let o = e?.detailBodyLen || 0;
	return a === 0 && r === 0 && o >= 200 && i < Math.floor(o * .6) ? {
		accept: !1,
		reason: "partial_regression",
		fieldKeys: n,
		fieldCount: r,
		bodyLen: i
	} : {
		accept: !0,
		fieldKeys: n,
		fieldCount: r,
		bodyLen: i
	};
}
function A(e, t) {
	let n = (e || "").trim();
	return !n || !/^https?:\/\//i.test(n) ? !1 : !j(n, t);
}
function Fe(e) {
	let t = (e || "").trim().toLowerCase();
	if (!t || !/^https?:\/\//i.test(t)) return !0;
	try {
		let e = new URL(t), n = `${e.pathname}${e.search}`.toLowerCase();
		return !!(/(?:^|\/)(?:sso|cas|oauth|authorize|redirect|jump|transfer|dispatch|openurl|logincheck|ticket|ssologin)(?:\/|\?|$|\.)/i.test(n) || /(?:^|[?&])(?:ssotoken|sso_token|ticket|authcode)=/i.test(e.search) && !/(?:^|[?&#/])(?:requestid|detail|id)=/i.test(e.hash));
	} catch {
		return !1;
	}
}
function Ie(e, t) {
	if (e.id === void 0 || e.id === t.targetTabId) return !1;
	if (e.openerTabId !== void 0) return e.openerTabId === t.targetTabId;
	if (t.hasPendingManagedCreate || t.targetWindowId !== void 0 && e.windowId !== void 0 && e.windowId !== t.targetWindowId) return !1;
	let n = (e.pendingUrl || e.url || "").trim().toLowerCase();
	return n.startsWith("chrome://") || n.startsWith("chrome-extension://") || n.startsWith("edge://") || n.startsWith("brave://") || n.startsWith("devtools://") || n.startsWith("about:newtab") ? !1 : t.targetTabIndex !== void 0 && e.index !== void 0 && e.index === t.targetTabIndex + 1;
}
function Le(e) {
	let t = Object.keys(e.fields || {}).length, n = !!(e.body || "").trim();
	return j(e.finalUrl, e.rule) && t === 0 ? {
		valid: !1,
		diagnostic: e.portalDiagnostic || "打开的页面仍停留在门户列表页，未成功跳转到详情页"
	} : e.configuredFieldCount > 0 && t === 0 ? {
		valid: !1,
		diagnostic: "详情页未匹配到任何已配置的详情字段，已跳过以防非详情页内容污染"
	} : t === 0 && !n ? {
		valid: !1,
		diagnostic: "详情页未提取到有效字段或正文内容"
	} : { valid: !0 };
}
function Re(e, t, n, r) {
	let i = /* @__PURE__ */ new Map();
	for (let e of n || []) {
		let t = (e.text || "").trim();
		t && !i.has(t) && i.set(t, e);
	}
	let a = {};
	for (let n of (t || []).slice(0, 200)) {
		let t = (n || "").trim();
		if (!t) continue;
		let o = i.get(t), s = r?.[t], c = o?.detailUrl || s?.detailUrl, l = (o?.title || s?.title || t).trim().slice(0, 180);
		a[t] = {
			itemId: s?.itemId || Ae(e, {
				text: t,
				detailUrl: c,
				fields: o?.fields
			}),
			title: l,
			...c ? { detailUrl: c } : {},
			...s?.detailHash ? { detailHash: s.detailHash } : {},
			...s?.detailFieldCount === void 0 ? {} : { detailFieldCount: s.detailFieldCount },
			...s?.detailFieldKeys?.length ? { detailFieldKeys: s.detailFieldKeys } : {},
			...s?.detailBodyLen === void 0 ? {} : { detailBodyLen: s.detailBodyLen },
			...s?.detailRefreshedAt ? { detailRefreshedAt: s.detailRefreshedAt } : {},
			...s?.detailRetryAfter ? { detailRetryAfter: s.detailRetryAfter } : {},
			...s?.detailDiagnostic ? { detailDiagnostic: s.detailDiagnostic } : {}
		};
	}
	return a;
}
function ze(e, t, n) {
	let r = [], i = [], a = /* @__PURE__ */ new Set();
	for (let o of t || []) {
		let t = (o || "").trim();
		if (!t) continue;
		let s = n?.[t], c = s?.itemId || Ae(e, { text: t });
		a.has(c) || (a.add(c), r.push(c), i.push((s?.title || t).slice(0, 180)));
	}
	return {
		removed_item_ids: r,
		removed_item_titles: i
	};
}
function Be(e, t = "", n = 0, r = {}) {
	if (n > 2) return r;
	for (let [i, a] of Object.entries(e)) {
		if (Object.keys(r).length >= 45) break;
		if (a == null) continue;
		let e = t ? `${t}.${i}` : i;
		if (typeof a == "string" || typeof a == "number" || typeof a == "boolean") {
			let t = String(a).trim();
			t && (r[e] = t.slice(0, 500));
		} else typeof a == "object" && !Array.isArray(a) && Be(a, e, n + 1, r);
	}
	return r;
}
function Ve(e) {
	let t = (e || "").trim();
	return t ? !!(/^https?:\/\//i.test(t) || t.startsWith("/") && !t.startsWith("//") && t.length > 1 || t.startsWith("//") && t.length > 4) : !1;
}
function He(e, t, n) {
	let r = (n || "").trim(), i = (e) => {
		let t = (e || "").trim();
		if (!t || t.startsWith("#") || /^javascript:/i.test(t)) return "";
		if (/^https?:\/\//i.test(t)) return t;
		if (r && Ve(t)) {
			let e = le(t, r);
			return /^https?:\/\//i.test(e) ? e : "";
		}
		return "";
	};
	if (e && t?.trim()) {
		let n = i(ke(e.fields, t));
		if (n) return n;
	}
	if (e?.detailUrl) {
		let t = i(e.detailUrl);
		if (t) return t;
	}
	if (e?.fields) for (let t of Ce) {
		let n = ke(e.fields, t);
		if (!n) continue;
		let r = i(n);
		if (r) return r;
	}
	return "";
}
function Ue(e, t) {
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
}
function We(e, t, n) {
	if (!Array.isArray(e)) return [];
	let r = [], i = /* @__PURE__ */ new Set();
	return e.forEach((e, a) => {
		let o = Ue(e, t);
		if (o && !i.has(o)) {
			if (i.add(o), e && typeof e == "object" && !Array.isArray(e)) {
				let t = Be(e), i = "";
				for (let e of Se) {
					let n = ke(t, e);
					if (n) {
						i = n;
						break;
					}
				}
				i ||= o;
				let s = He({ fields: t }, void 0, n);
				r.push({
					text: o,
					title: i.slice(0, 180),
					...s ? { detailUrl: s } : {},
					fields: t,
					rowIndex: a
				});
			} else r.push({
				text: o,
				title: o.slice(0, 180),
				fields: {},
				rowIndex: a
			});
		}
	}), r;
}
function Ge(e, t) {
	let n = (t || "").trim();
	if (!n) return !0;
	let r = (e || "").trim();
	if (!r) return !1;
	if (n.startsWith("/") && n.lastIndexOf("/") > 0) {
		let e = n.lastIndexOf("/"), t = n.slice(1, e), i = n.slice(e + 1);
		try {
			return new RegExp(t, i || "i").test(r);
		} catch {
			return r.toLowerCase().includes(n.toLowerCase());
		}
	}
	let i = n.split(/[|,，]/).map((e) => e.trim()).filter(Boolean);
	if (i.length === 0) return !0;
	let a = r.toLowerCase();
	return i.some((e) => {
		if (e.includes("*")) {
			let t = e.replace(/[.+?^${}()|[\]\\]/g, "\\$&").replace(/\*/g, ".*");
			try {
				return new RegExp(t, "i").test(r);
			} catch {
				return a.includes(e.replace(/\*/g, "").toLowerCase());
			}
		}
		return a.includes(e.toLowerCase());
	});
}
function Ke(e) {
	return !!(e.matchUrlPattern?.trim() || e.matchKeyword?.trim() || e.matchField?.trim() || e.matchFieldPattern?.trim());
}
function qe(e, t) {
	let n = (e || "").trim();
	if (!n || n.startsWith("#") || /^javascript:/i.test(n)) return "";
	let r = !1, i = n.replace(/\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}/g, (e, n) => {
		let i = n.trim(), a = ke(t.fields, i);
		if (!a) {
			let e = i.toLowerCase();
			e === "title" ? a = (t.title || "").trim() : (e === "itemtext" || e === "item_text") && (a = (t.itemText || "").trim());
		}
		return a || (r = !0, "");
	});
	if (r) return "";
	let a = i.trim();
	if (!a || a.startsWith("#") || /^javascript:/i.test(a)) return "";
	if (/^https?:\/\//i.test(a)) try {
		return new URL(a).href;
	} catch {
		return a;
	}
	let o = (t.pageUrl || "").trim();
	if (o && /^https?:\/\//i.test(o)) try {
		let e = new URL(a.startsWith("//") ? `https:${a}` : a, o).href;
		return /^https?:\/\//i.test(e) ? e : "";
	} catch {
		return "";
	}
	return "";
}
function Je(e, t) {
	if (!e || e.length === 0) return null;
	let n = [
		t.itemText || "",
		t.title || "",
		...Object.entries(t.fields || {}).map(([e, t]) => `${e} ${t}`)
	].filter(Boolean).join(" "), r = (e) => He({
		detailUrl: t.detailUrl,
		fields: t.fields || {}
	}, e.linkField, t.pageUrl) || (e.detailUrlTemplate?.trim() ? qe(e.detailUrlTemplate, t) : ""), i = e.filter(Ke), o = e.filter((e) => !Ke(e));
	for (let e of i) {
		let i = r(e);
		if ((!e.matchUrlPattern?.trim() || i && a(i, e.matchUrlPattern)) && (!e.matchKeyword?.trim() || Ge(n, e.matchKeyword))) {
			if (e.matchField?.trim()) {
				let n = ke(t.fields, e.matchField);
				if (!n || e.matchFieldPattern?.trim() && !Ge(n, e.matchFieldPattern)) continue;
			} else if (e.matchFieldPattern?.trim() && !Ge(Object.values(t.fields || {}).join(" "), e.matchFieldPattern)) continue;
			return {
				profile: e,
				resolvedDetailUrl: i
			};
		}
	}
	if (o.length > 0) {
		let e = o[0];
		return {
			profile: e,
			resolvedDetailUrl: r(e)
		};
	}
	return null;
}
var Ye = /* @__PURE__ */ new Set(/* @__PURE__ */ "id.objectid.subobjectid.affairid.affairread.attachment.hasattachments.hasattachment.g_l_index.dealtime.completetime.expectedprocesstime.importance.objectstate.substate.state.top.istop.workflow.templateid.subapp.app.bodytype.extprops.isdelete.deleted.read.isread.readflag.finish.isfinish.archived.isarchived.track.istrack.overtime.isovertime.hasten.hastentimes.urgent.nodepolicy.identifier.addition.sort.order.version.rowindex.rownum.__typename.avatar.icon.photo.preapprover.forwardmember.receiveaccountid.accountid.orgaccountid.formid.formrecordid.formappmainid.activityid.processid.caseid.memberid.senderid.startmemberid.startdepartmentid.tenantid.corpid.appid.userid.deptid.orgid.creatorid.updaterid.modifierid.backfromid.flag.flags.mask.bitmask".split(".")), Xe = {
	startmember: "发起人",
	sender: "发起人",
	startuser: "发起人",
	creator: "发起人",
	applicant: "申请人",
	startdepartment: "发起部门",
	startdept: "发起部门",
	department: "部门",
	dept: "部门",
	member: "当前处理人",
	approver: "当前处理人",
	handler: "当前处理人",
	receiver: "接收人",
	currentmember: "当前处理人",
	startaccount: "所属单位",
	receiveaccount: "接收单位"
};
function Ze(e) {
	let t = e.match(/^(.+?)___displayname(?:\.(.+))?$/i);
	if (!t) return null;
	let n = t[1].trim(), r = (t[2] || "").trim().toLowerCase();
	if (r && ![
		"name",
		"label",
		"title",
		"text",
		"displayname"
	].includes(r)) return "";
	let i = n.replace(/(?:Id|_id)$/i, "") || n;
	return Xe[i.toLowerCase().replace(/[^a-z0-9]/g, "")] || i;
}
function Qe(e, t) {
	let n = e.trim();
	if (!n) return !0;
	let r = n.toLowerCase();
	if (Ye.has(r) || n.startsWith("_") || r.startsWith("g_l_") || /(?:Id|ID)$/.test(n) || /(?:^|[_.-])id$/i.test(n)) return !0;
	if (/^[a-zA-Z0-9_.-]+$/.test(n)) {
		let e = t.trim().toLowerCase();
		if (e === "true" || e === "false" || e === "null" || e === "undefined" || e === "[object object]" || /^-?\d{10,}$/.test(t.trim())) return !0;
	}
	return !1;
}
function $e(e, t) {
	let n = {}, r = /* @__PURE__ */ new Set(), i = (e, t) => {
		let i = e.trim(), a = t.trim();
		if (!i || !a) return;
		let o = i.toLowerCase();
		r.has(o) || (r.add(o), n[i] = a);
	};
	for (let [e, n] of Object.entries(t || {})) typeof n == "string" && n.trim() && i(e, n);
	for (let [t, n] of Object.entries(e || {})) {
		if (typeof n != "string") continue;
		let e = n.trim();
		if (!e) continue;
		let r = Ze(t);
		r === null ? Qe(t, e) || i(t, e) : r && i(r, e);
	}
	return n;
}
function et(e) {
	try {
		let t = new URL(e.trim()), n = t.pathname.replace(/\/+$/, "") || "/";
		return `${t.origin.toLowerCase()}${n}`;
	} catch {
		return "";
	}
}
function tt(e) {
	try {
		let t = new URL(e.trim()).hash || "";
		return t.startsWith("#/") ? t.split("?")[0].replace(/\/+$/, "").toLowerCase() : "";
	} catch {
		return "";
	}
}
function nt(e, t) {
	let n = tt(e);
	if (!n) return !1;
	let r = tt(t);
	return !!(r && n !== r || !r && /\/(?:detail|summary|view|form|approve|approval|ticket|doc|task)\b/i.test(n));
}
function rt(e, t) {
	if (!e || !t) return !1;
	if (e === t) return !0;
	if (!e.startsWith(`${t}/`)) return !1;
	let n = t.indexOf("/", t.indexOf("://") + 3), r = n >= 0 ? t.slice(n).toLowerCase() : "/";
	if (!r || r === "/") return !1;
	let i = e.slice(t.length + 1).toLowerCase();
	return /(?:^|\/)(?:detail|summary|view|form|approve|approval|ticket|doc|workflow|req)(?:\/|$)/i.test(i) ? !1 : /(?:^|\/)(?:portal|home|index|main|workspace|dashboard|workbench)$/i.test(r) ? !0 : /(?:^|\/)(?:portal|spacemenu|menu|home|index|list|todo|pending|inbox|dashboard|workbench|workspace)(?:\/|$)/i.test(i);
}
function j(e, t) {
	let n = (e || "").trim();
	if (!n) return !0;
	if (!t) return !1;
	let r = (t.drilldownProfiles || []).filter((e) => !!e.matchUrlPattern?.trim());
	if (r.some((e) => a(n, e.matchUrlPattern))) return !1;
	let i = et(n), o = (t.targetUrl || "").trim();
	if (i && o && /^https?:\/\//i.test(o)) {
		let e = et(o);
		if (e && rt(i, e) && !nt(n, o)) return !0;
	}
	let s = (t.urlPattern || "").trim();
	if (s && s !== "*" && s !== "<all_urls>") {
		let e = s.replace(/\*+$/, "").trim(), t = o || (e && /^https?:\/\//i.test(e) ? e : "");
		if (t && nt(n, t)) return !1;
		if (r.length > 0 && a(n, s)) return !0;
		if (i && e && /^https?:\/\//i.test(e) && !e.includes("*")) {
			let t = et(e);
			if (t && rt(i, t)) return !0;
		}
	}
	return !1;
}
function it(e) {
	return e === "fill" || e === "wait" || e === "click" ? e : "click";
}
function at(e) {
	return e === "api_replay" ? "api_replay" : "dom_steps";
}
function ot(e) {
	return e === "primary" || e === "danger" || e === "default" ? e : "default";
}
function st(e) {
	let t = it(e.type), n = {
		type: t,
		optional: !!e.optional
	};
	return t === "wait" ? (n.ms = Math.max(0, Math.min(15e3, Number(e.ms) || 300)), n) : (n.selector = String(e.selector || "").trim(), t === "fill" && (n.value_from = e.value_from === "static" ? "static" : "user_input", (n.value_from === "static" || e.static_value) && (n.static_value = String(e.static_value || ""))), n);
}
function ct(e) {
	let t = at(e.kind), n = (Array.isArray(e.steps) ? e.steps : []).filter((e) => !!(e && typeof e == "object")).map((e) => st(e)), r = e.api_replay || e.apiReplay, i;
	if (t === "api_replay" || r?.url) {
		let e = {};
		if (r?.headers && typeof r.headers == "object") for (let [t, n] of Object.entries(r.headers)) t.trim() && n != null && (e[t.trim()] = String(n));
		i = {
			url: String(r?.url || "").trim(),
			method: String(r?.method || "POST").toUpperCase(),
			headers: e,
			body_template: String(r?.body_template || "")
		};
	}
	let a = {
		id: String(e.id || we("act")).trim(),
		label: String(e.label || "").trim(),
		kind: t,
		style: ot(e.style),
		high_risk: !!(e.high_risk ?? e.highRisk),
		supports_input: !!(e.supports_input ?? e.supportsInput),
		requires_input: !!(e.requires_input ?? e.requiresInput),
		input_selector: String(e.input_selector ?? e.inputSelector ?? "").trim(),
		default_input: String(e.default_input ?? e.defaultInput ?? ""),
		input_placeholder: String(e.input_placeholder ?? e.inputPlaceholder ?? ""),
		steps: n
	};
	return i && (a.api_replay = i), a;
}
function lt(e) {
	let t = (e.drilldownProfiles || []).map((e) => {
		let t = (e.fields || []).filter((e) => e.name?.trim() || e.selector?.trim()).map((e) => ({
			name: (e.name || "").trim() || e.selector.trim(),
			selector: (e.selector || "").trim(),
			extract_type: e.extractType || "text",
			attr_name: (e.attrName || "").trim(),
			...e.extractType === "list" && Array.isArray(e.subFields) && e.subFields.length > 0 ? { sub_fields: e.subFields.filter((e) => e.name?.trim() || e.selector?.trim()).map((e) => ({
				name: (e.name || "").trim() || e.selector.trim(),
				selector: (e.selector || "").trim(),
				extract_type: e.extractType || "text",
				attr_name: (e.attrName || "").trim()
			})) } : {},
			...e.extractType === "list" && e.joiner ? { joiner: e.joiner } : {},
			...e.extractType === "list" && e.maxItems ? { max_items: e.maxItems } : {}
		})), n = (e.actions || []).filter((e) => e.label?.trim() || e.steps?.length > 0 || e.api_replay?.url?.trim()).map((e) => ct(e)), r = (e.detailUrlTemplate || "").trim();
		return {
			id: (e.id || "").trim() || we("sub"),
			name: (e.name || "").trim() || "默认分型",
			match_url_pattern: (e.matchUrlPattern || "").trim(),
			match_keyword: (e.matchKeyword || "").trim(),
			match_field: (e.matchField || "").trim(),
			match_field_pattern: (e.matchFieldPattern || "").trim(),
			detail_mode: e.detailMode === "fetch" || e.detailMode === "click_row" ? e.detailMode : "tab",
			link_field: (e.linkField || "").trim(),
			...r ? { detail_url_template: r } : {},
			click_target_selector: (e.clickTargetSelector || "").trim(),
			auto_extract_body: !!e.autoExtractBody,
			...e.refreshPendingDetails ? {
				refresh_pending_details: !0,
				refresh_interval_min: De(e.refreshIntervalMin)
			} : {},
			fields: t,
			actions: n
		};
	});
	return {
		id: e.id,
		name: e.name,
		enabled: !!e.enabled,
		url_pattern: e.urlPattern || "",
		target_url: e.targetUrl || "",
		capture_mode: e.captureMode,
		auth_redirect_patterns: e.authRedirectPatterns || "login,signin,sso,cas/login,oauth,authorize,auth/login,passport",
		subtypes: t,
		updated_at: e.updatedAt || e.createdAt || (/* @__PURE__ */ new Date()).toISOString()
	};
}
function ut(e) {
	return (e || []).map(lt);
}
function dt(e) {
	if (!e || typeof e != "object") return {
		ok: !1,
		error_code: "invalid_payload",
		error: "缺少远程动作参数"
	};
	let t = e, n = t.action;
	if (!n || typeof n != "object") return {
		ok: !1,
		error_code: "invalid_action",
		error: "缺少动作定义（action）"
	};
	let r = ct(n), i = typeof t.user_input == "string" ? t.user_input : "", a = i.trim() ? i : r.default_input || "";
	if (r.requires_input && !a.trim()) return {
		ok: !1,
		error_code: "input_required",
		error: `执行「${r.label || "该操作"}」前必须填写输入内容`
	};
	if (r.kind === "api_replay") {
		if (!r.api_replay?.url?.trim()) return {
			ok: !1,
			error_code: "invalid_action",
			error: "接口回放动作缺少目标 URL"
		};
	} else if (ft(r, a).length === 0) return {
		ok: !1,
		error_code: "invalid_action",
		error: "DOM 动作未配置任何执行步骤"
	};
	return {
		ok: !0,
		effectiveInput: a,
		payload: {
			rule_id: typeof t.rule_id == "string" ? t.rule_id.trim() : void 0,
			subtype_id: typeof t.subtype_id == "string" ? t.subtype_id.trim() : void 0,
			item_id: typeof t.item_id == "string" ? t.item_id.trim() : void 0,
			item_title: typeof t.item_title == "string" ? t.item_title.trim() : void 0,
			detail_url: typeof t.detail_url == "string" ? t.detail_url.trim() : void 0,
			action: r,
			user_input: i,
			auth_redirect_patterns: typeof t.auth_redirect_patterns == "string" ? t.auth_redirect_patterns.trim() : void 0
		}
	};
}
function ft(e, t = "") {
	let n = (e.steps || []).map((e) => st(e)), r = n.some((e) => e.type === "fill"), i = t.trim() ? t : e.default_input || "";
	return !r && e.input_selector?.trim() && (e.requires_input || i.trim()) ? [{
		type: "fill",
		selector: e.input_selector.trim(),
		value_from: "user_input",
		optional: !e.requires_input
	}, ...n] : n;
}
function pt(e, t, n, r, i) {
	let a = m(e, t, n, r, i);
	if (a) return a;
	let o = (e || "").toLowerCase(), s = (t || "").toLowerCase();
	if (s && !o) {
		let e = (i || "login,signin,sso,cas/login,oauth,authorize,auth/login,passport").split(",").map((e) => e.trim().toLowerCase()).filter(Boolean);
		for (let t of e) if (s.includes(t)) return `当前页面位于登录地址（匹配 ${t}）`;
	}
	return null;
}
var mt = 12e4, ht = 9e4, gt = 9e4;
function _t(e, t = Date.now(), n = 1) {
	if (!e || e.periodInMinutes !== n) return !0;
	let r = typeof e.scheduledTime == "number" ? e.scheduledTime : 0;
	return r <= 0 || r < t - mt;
}
function vt(e, t, n = Date.now()) {
	if (!e.enabled || !e.scheduleEnabled) return !1;
	let r = Math.max(1, e.scheduleIntervalMin || 5) * 60 * 1e3;
	return n - (t?.lastCheckedAt || 0) >= r - 1e4;
}
function yt(e, t = Date.now(), n = ht) {
	if (!e || e <= 0) return !1;
	let r = t - e;
	return r >= 0 && r < n;
}
function bt(e, t, n) {
	if (!n || yt(e?.inProgressSince, t)) return !1;
	let r = e?.lastTickAt || 0;
	return !r || t - r >= gt;
}
async function M(e, t, n) {
	let r;
	try {
		return await Promise.race([e, new Promise((e, i) => {
			r = setTimeout(() => {
				i(/* @__PURE__ */ Error(`${n}超时（>${Math.round(t / 1e3)}s）`));
			}, t);
		})]);
	} finally {
		r !== void 0 && clearTimeout(r);
	}
}
async function xt(e, t = {}, n = 12e3) {
	let r = new AbortController(), i = setTimeout(() => r.abort(), n);
	try {
		return await fetch(e, {
			...t,
			signal: r.signal
		});
	} catch (e) {
		throw r.signal.aborted || e instanceof DOMException && e.name === "AbortError" ? Error(`请求超时（>${Math.round(n / 1e3)}s）：目标地址不可达或响应过慢`) : e;
	} finally {
		clearTimeout(i);
	}
}
// extensions/web-sentinel/src/shared/presets.ts
function St() {
	return {
		astrorderAgent: {
			enabled: !1,
			mode: "existing",
			sessionKey: "",
			agentId: "",
			workspace: "",
			bot: "",
			sessionTitle: "[哨兵] {{rule.name}}",
			promptTemplate: "【网页哨兵 · {{rule.name}}】\n页面：{{page.title}}\n链接：{{page.url}}\n摘要：{{diff.summary}}\n\n新增条目：\n{{diff.added}}\n\n请帮我梳理审批要点、潜在风险并给出处理建议。",
			attachScreenshot: !0
		},
		astrorderTodo: {
			enabled: !0,
			titleTemplate: "[{{rule.name}}] {{diff.summary}}",
			priority: "high",
			dueToday: !0,
			owner: "",
			projectKey: "web-sentinel"
		},
		astrorderDynamicIsland: {
			enabled: !0,
			kind: "approval_pending",
			titleTemplate: "网页哨兵 · {{rule.name}}",
			messageTemplate: "{{diff.summary}}"
		},
		astrorderIM: {
			enabled: !1,
			channel: "",
			target: "",
			messageTemplate: "【{{rule.name}}】\n{{diff.summary}}\n{{diff.added}}\n直达：{{page.url}}",
			sendScreenshot: !0
		},
		browserNotification: { enabled: !0 },
		webhook: {
			enabled: !1,
			url: "",
			method: "POST",
			headersJson: "{}",
			bodyTemplate: "{\n  \"rule\": \"{{rule.name}}\",\n  \"url\": \"{{page.url}}\",\n  \"summary\": \"{{diff.summary}}\",\n  \"timestamp\": \"{{timestamp}}\"\n}"
		}
	};
}
function Ct(e) {
	let t = (/* @__PURE__ */ new Date()).toISOString();
	return {
		id: `rule_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`,
		name: "新网页监控规则",
		enabled: !0,
		urlPattern: "",
		targetUrl: "",
		captureMode: "dom",
		selector: "",
		itemSelector: "",
		iframeUrlFilter: "",
		fields: [],
		xhrUrlPattern: "",
		xhrMethod: "ANY",
		xhrJsonPath: "",
		xhrItemField: "",
		conditionType: "any_change",
		conditionValue: "",
		debounceMs: 1500,
		cooldownSec: 60,
		ignoreFirstSnapshot: !0,
		redactPatterns: [],
		scheduleEnabled: !1,
		scheduleIntervalMin: 5,
		patrolMode: "auto",
		autoRefreshEnabled: !1,
		autoRefreshIntervalMin: 10,
		autoRefreshSkipActiveTab: !1,
		respectQuietHours: !0,
		detectAuthExpiry: !0,
		authRedirectPatterns: "login,signin,sso,cas/login,oauth,authorize,auth/login,passport",
		actions: St(),
		createdAt: t,
		updatedAt: t,
		...e
	};
}
// extensions/web-sentinel/src/shared/idb.ts
var wt = "astrorder_web_sentinel_db", Tt = 1, Et = "scrape_results", Dt = "scrape_checkpoints", Ot = null;
function kt() {
	return typeof indexedDB > "u" ? Promise.reject(/* @__PURE__ */ Error("IndexedDB unavailable")) : Ot ||= new Promise((e, t) => {
		let n = indexedDB.open(wt, Tt);
		n.onupgradeneeded = () => {
			let e = n.result;
			e.objectStoreNames.contains(Et) || e.createObjectStore(Et), e.objectStoreNames.contains(Dt) || e.createObjectStore(Dt);
		}, n.onsuccess = () => e(n.result), n.onerror = () => {
			Ot = null, t(n.error || /* @__PURE__ */ Error("IndexedDB open failed"));
		};
	});
}
async function At(e, t) {
	let n = await kt();
	return new Promise((r, i) => {
		let a = n.transaction(e, "readonly").objectStore(e).get(t);
		a.onsuccess = () => r(a.result ?? null), a.onerror = () => i(a.error);
	});
}
async function jt(e, t, n) {
	let r = await kt();
	return new Promise((i, a) => {
		let o = r.transaction(e, "readwrite");
		o.objectStore(e).put(n, t), o.oncomplete = () => i(), o.onerror = () => a(o.error);
	});
}
async function Mt(e, t) {
	let n = await kt();
	return new Promise((r, i) => {
		let a = n.transaction(e, "readwrite");
		a.objectStore(e).delete(t), a.oncomplete = () => r(), a.onerror = () => i(a.error);
	});
}
async function Nt(e) {
	try {
		e ? await jt(Et, "last", e) : await Mt(Et, "last");
	} catch {}
}
async function Pt() {
	try {
		return await At(Et, "last");
	} catch {
		return null;
	}
}
async function Ft(e) {
	try {
		e ? await jt(Dt, "active", e) : await Mt(Dt, "active");
	} catch {}
}
async function It() {
	try {
		return await At(Dt, "active");
	} catch {
		return null;
	}
}
// extensions/web-sentinel/src/shared/storage.ts
var Lt = "ws_settings_v1", Rt = "ws_rules_v1", zt = "ws_rule_states_v1", Bt = "ws_patrol_health_v1", Vt = "ws_event_logs_v1", Ht = "ws_unread_badge_v1", Ut = "ws_scrape_tasks_v1", Wt = "ws_scrape_progress_v1", Gt = "ws_scrape_last_result_v1", Kt = "ws_scrape_checkpoint_meta_v1", qt = "ws_scrape_cancel_v1", Jt = 150, Yt = {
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
async function N() {
	let e = await chrome.storage.local.get(Lt);
	return {
		...Yt,
		...e[Lt] || {}
	};
}
async function P() {
	let e = await chrome.storage.local.get(Rt);
	return Array.isArray(e[Rt]) ? e[Rt] : [];
}
var Xt = Promise.resolve();
async function F() {
	return (await chrome.storage.local.get(zt))[zt] || {};
}
async function Zt(e, t) {
	let n = Xt.then(async () => {
		let n = await F();
		n[e] = t, await chrome.storage.local.set({ [zt]: n });
	});
	return Xt = n.catch(() => {}), n;
}
async function I(e, t) {
	let n = {
		triggerCount: 0,
		...t
	}, r = Xt.then(async () => {
		let r = await F();
		n = {
			...r[e] || { triggerCount: 0 },
			...t
		}, r[e] = n, await chrome.storage.local.set({ [zt]: r });
	});
	return Xt = r.catch(() => {}), await r, n;
}
var Qt = Promise.resolve();
async function $t() {
	return (await chrome.storage.local.get(Bt))[Bt] || {};
}
async function en(e) {
	let t = {}, n = Qt.then(async () => {
		t = {
			...await $t(),
			...e
		};
		for (let e of Object.keys(t)) t[e] === void 0 && delete t[e];
		await chrome.storage.local.set({ [Bt]: t });
	});
	return Qt = n.catch(() => {}), await n, t;
}
async function tn() {
	let e = await chrome.storage.local.get(Vt);
	return Array.isArray(e[Vt]) ? e[Vt] : [];
}
async function nn(e) {
	let t = await tn();
	t.unshift(e), t.length > Jt && (t.length = Jt), await chrome.storage.local.set({ [Vt]: t });
}
async function rn() {
	let e = await chrome.storage.local.get(Ht);
	return typeof e[Ht] == "number" ? e[Ht] : 0;
}
async function an(e) {
	let t = Math.max(0, Math.floor(e));
	await chrome.storage.local.set({ [Ht]: t });
	try {
		await chrome.action.setBadgeText({ text: t > 0 ? t > 99 ? "99+" : String(t) : "" }), await chrome.action.setBadgeBackgroundColor({ color: "#E86228" });
	} catch {}
}
async function on() {
	let e = await chrome.storage.local.get(Ut);
	return Array.isArray(e[Ut]) ? e[Ut] : [];
}
async function sn(e) {
	await chrome.storage.local.set({ [Ut]: e });
}
async function cn(e) {
	let t = await on(), n = t.findIndex((t) => t.id === e.id), r = {
		...e,
		updatedAt: (/* @__PURE__ */ new Date()).toISOString()
	};
	return n >= 0 ? t[n] = r : t.unshift(r), await sn(t), t;
}
async function L(e) {
	e === null ? await chrome.storage.local.remove(Wt) : await chrome.storage.local.set({ [Wt]: e });
}
async function ln() {
	let e = await Pt();
	if (e) return e;
	let t = (await chrome.storage.local.get(Gt))[Gt];
	return !t || t.__idb ? null : t;
}
async function un(e) {
	if (await Nt(e), e === null) await chrome.storage.local.remove(Gt);
	else {
		let t = {
			__idb: !0,
			id: e.id,
			rowCount: e.rows.length,
			updatedAt: Date.now()
		};
		await chrome.storage.local.set({ [Gt]: t });
	}
}
async function dn() {
	return It();
}
async function fn(e) {
	await Ft(e), e ? await chrome.storage.local.set({ [Kt]: {
		taskId: e.taskId,
		taskName: e.taskName,
		currentPage: e.currentPage,
		rowCount: e.rows.length,
		updatedAt: e.updatedAt
	} }) : await chrome.storage.local.remove(Kt);
}
async function R() {
	return !!(await chrome.storage.local.get(qt))[qt];
}
async function pn(e) {
	await chrome.storage.local.set({ [qt]: e });
}
var mn = {
	setTimeout: (e, t) => globalThis.setTimeout(e, t),
	clearTimeout: (e) => globalThis.clearTimeout(e),
	setInterval: (e, t) => globalThis.setInterval(e, t),
	clearInterval: (e) => globalThis.clearInterval(e),
	now: () => Date.now()
};
function hn(e) {
	let t = (e || "").trim();
	if (!t) return null;
	try {
		let e = new URL(t), n = e.protocol.toLowerCase();
		if (n === "http:") e.protocol = "ws:";
		else if (n === "https:") e.protocol = "wss:";
		else if (n !== "ws:" && n !== "wss:") return null;
		let r = e.pathname.replace(/\/+$/, ""), i = "/api/v1/web-sentinel/bridge/ws";
		return e.pathname = r.endsWith(i) ? r : `${r}${i}`, e.search = "", e.hash = "", e.toString();
	} catch {
		return null;
	}
}
function gn(e) {
	return !!(e && typeof e.then == "function");
}
function _n(e) {
	let t = e.command && typeof e.command == "object" ? e.command : e, n = typeof t.id == "string" ? t.id.trim() : "", r = typeof t.action == "string" ? t.action.trim() : "";
	return !n || !r ? null : {
		id: n,
		action: r,
		payload: t.payload && typeof t.payload == "object" ? t.payload : void 0,
		created_at: typeof t.created_at == "string" && t.created_at.trim() ? t.created_at.trim() : (/* @__PURE__ */ new Date()).toISOString(),
		expires_at: typeof t.expires_at == "string" && t.expires_at.trim() ? t.expires_at.trim() : void 0
	};
}
function vn(e) {
	return `${(e.serverUrl || "").trim().replace(/\/+$/, "")}::${(e.pairingToken || "").trim()}`;
}
var yn = class {
	options;
	timers;
	pingIntervalMs;
	pongTimeoutMs;
	initialBackoffMs;
	maxBackoffMs;
	openFailuresForFallback;
	ws = null;
	authenticated = !1;
	disposed = !1;
	connectInFlight = null;
	activeSettingsKey = "";
	authPausedKey = null;
	reconnectTimer = null;
	pingTimer = null;
	pongWatchdogTimer = null;
	reconnectAttempt = 0;
	consecutiveOpenFailures = 0;
	constructor(e) {
		this.options = e, this.timers = {
			...mn,
			...e.timers || {}
		}, this.pingIntervalMs = e.pingIntervalMs ?? 2e4, this.pongTimeoutMs = e.pongTimeoutMs ?? 1e4, this.initialBackoffMs = e.initialBackoffMs ?? 1e3, this.maxBackoffMs = e.maxBackoffMs ?? 15e3, this.openFailuresForFallback = e.openFailuresForFallback ?? 3;
	}
	isConnected() {
		return !!(this.ws && this.ws.readyState === 1 && this.authenticated);
	}
	isAuthPaused() {
		return this.authPausedKey !== null;
	}
	getConsecutiveOpenFailures() {
		return this.consecutiveOpenFailures;
	}
	async ensureConnected(e) {
		if (this.disposed || this.ws && (this.ws.readyState === 0 || this.ws.readyState === 1)) return;
		if (this.connectInFlight) return this.connectInFlight;
		let t = this.connectInternal(!!e?.force);
		this.connectInFlight = t;
		try {
			await t;
		} finally {
			this.connectInFlight === t && (this.connectInFlight = null);
		}
	}
	async handleSettingsChanged() {
		if (this.disposed) return;
		let e = await this.readSettingsSafe();
		if (!e) {
			this.teardownSocket(!0);
			return;
		}
		let t = vn(e), n = !!(e.serverUrl?.trim() && e.pairingToken?.trim());
		this.authPausedKey !== null && this.authPausedKey !== t && (this.authPausedKey = null), n ? t === this.activeSettingsKey ? !this.isConnected() && this.authPausedKey === null && await this.ensureConnected({ force: !0 }) : (this.reconnectAttempt = 0, this.consecutiveOpenFailures = 0, this.teardownSocket(!0), await this.ensureConnected({ force: !0 })) : (this.activeSettingsKey = "", this.reconnectAttempt = 0, this.consecutiveOpenFailures = 0, this.teardownSocket(!0));
	}
	sendProgress(e, t, n) {
		return !e || !this.isConnected() ? !1 : this.sendJsonFrame({
			type: "command_progress",
			command_id: e,
			step: t,
			message: n
		});
	}
	async sendResult(e, t, n) {
		if (e && this.isConnected() && this.sendJsonFrame({
			type: "command_result",
			command_id: e,
			ok: t.ok,
			...t.data === void 0 ? {} : { data: t.data },
			...t.error === void 0 ? {} : { error: t.error }
		})) return;
		let r = n || await this.readSettingsSafe();
		r?.serverUrl?.trim() && r?.pairingToken?.trim() && await this.options.postResultFallback(r, e, t);
	}
	async syncCatalog(e, t) {
		let n = e ?? await this.readCatalogRulesSafe();
		if (this.isConnected() && this.sendJsonFrame({
			type: "catalog",
			rules: n
		})) return !0;
		let r = t || await this.readSettingsSafe();
		return !r?.serverUrl?.trim() || !r?.pairingToken?.trim() ? !1 : (await this.options.syncCatalogFallback(r, n), !0);
	}
	dispose() {
		this.disposed = !0, this.teardownSocket(!0);
	}
	async connectInternal(e) {
		let t = await this.readSettingsSafe();
		if (this.disposed || !t) return;
		let n = (t.pairingToken || "").trim(), r = hn(t.serverUrl);
		if (!r || !n) return;
		let i = vn(t);
		if (this.authPausedKey !== null) {
			if (this.authPausedKey === i) return;
			this.authPausedKey = null, this.reconnectAttempt = 0, this.consecutiveOpenFailures = 0;
		}
		if (this.ws && (this.ws.readyState === 0 || this.ws.readyState === 1)) return;
		if (this.reconnectTimer !== null) {
			if (!e) return;
			this.clearReconnectTimer();
		}
		let a = this.resolveWebSocketCtor();
		if (!a) {
			this.consecutiveOpenFailures += 1, this.consecutiveOpenFailures >= this.openFailuresForFallback && this.options.onHttpFallback?.(), this.scheduleReconnect();
			return;
		}
		this.activeSettingsKey = i, this.authenticated = !1;
		let o;
		try {
			o = new a(r);
		} catch {
			this.consecutiveOpenFailures += 1, this.consecutiveOpenFailures >= this.openFailuresForFallback && this.options.onHttpFallback?.(), this.scheduleReconnect();
			return;
		}
		this.ws = o;
		let s = !1, c = !1, l = (e) => {
			c || (c = !0, this.stopHeartbeatTimers(), this.ws === o && (this.ws = null, this.authenticated = !1), this.disposed || ((typeof e?.code == "number" ? e.code : 1006) === 4401 ? (this.authPausedKey = i, this.clearReconnectTimer()) : (s || (this.consecutiveOpenFailures += 1, this.consecutiveOpenFailures >= this.openFailuresForFallback && this.options.onHttpFallback?.()), this.scheduleReconnect())));
		};
		o.onopen = () => {
			if (this.disposed || this.ws !== o) return;
			s = !0, this.consecutiveOpenFailures = 0;
			let e = (e) => {
				this.disposed || this.ws !== o || o.readyState !== 1 || (this.sendJsonFrameOnSocket(o, {
					type: "hello",
					token: n,
					version: this.options.getVersion(),
					tabs: e
				}), this.startPingTimer(o, () => l({
					code: 4e3,
					reason: "pong timeout"
				})));
			};
			try {
				let t = this.options.getTabs();
				gn(t) ? (async () => {
					try {
						let n = await t;
						e(Array.isArray(n) ? n : []);
					} catch {
						e([]);
					}
				})() : e(Array.isArray(t) ? t : []);
			} catch {
				e([]);
			}
		}, o.onmessage = (e) => {
			if (this.disposed || this.ws !== o || typeof e?.data != "string") return;
			let t;
			try {
				t = JSON.parse(e.data);
			} catch {
				return;
			}
			if (!t || typeof t != "object") return;
			let n = t, r = typeof n.type == "string" ? n.type : "";
			if (r === "welcome") this.authenticated = !0, this.reconnectAttempt = 0, this.consecutiveOpenFailures = 0, this.authPausedKey = null, this.clearPongWatchdog(), this.sendCatalogOnWelcome(o);
			else if (r === "pong") this.clearPongWatchdog();
			else if (r === "command") {
				let e = _n(n);
				if (!e) return;
				if (e.expires_at) {
					let t = Date.parse(e.expires_at);
					if (Number.isFinite(t) && this.timers.now() > t) return;
				}
				let t = (t, n) => {
					this.sendProgress(e.id, t, n);
				}, r = async (t) => {
					await this.sendResult(e.id, t);
				};
				try {
					this.options.onCommand(e, t, r);
				} catch {}
			}
		}, o.onerror = () => {
			if (this.ws === o && (this.stopHeartbeatTimers(), !c && o.readyState !== 3)) try {
				o.close();
			} catch {
				l({ code: 1006 });
			}
		}, o.onclose = (e) => {
			l(e);
		};
	}
	sendCatalogOnWelcome(e) {
		let t = (t) => {
			!this.disposed && this.ws === e && this.authenticated && e.readyState === 1 && this.sendJsonFrameOnSocket(e, {
				type: "catalog",
				rules: t
			});
		};
		try {
			let e = this.options.getCatalogRules();
			gn(e) ? (async () => {
				try {
					let n = await e;
					t(Array.isArray(n) ? n : []);
				} catch {}
			})() : t(Array.isArray(e) ? e : []);
		} catch {}
	}
	startPingTimer(e, t) {
		this.stopHeartbeatTimers(), this.pingTimer = this.timers.setInterval(() => {
			if (this.disposed || this.ws !== e || e.readyState !== 1) {
				this.stopHeartbeatTimers();
				return;
			}
			let n = (n) => {
				this.disposed || this.ws !== e || e.readyState !== 1 || this.sendJsonFrameOnSocket(e, {
					type: "ping",
					tabs: n
				}) && this.armPongWatchdog(e, t);
			};
			try {
				let e = this.options.getTabs();
				gn(e) ? (async () => {
					try {
						let t = await e;
						n(Array.isArray(t) ? t : []);
					} catch {
						n([]);
					}
				})() : n(Array.isArray(e) ? e : []);
			} catch {
				n([]);
			}
		}, this.pingIntervalMs);
	}
	armPongWatchdog(e, t) {
		this.clearPongWatchdog(), this.pongWatchdogTimer = this.timers.setTimeout(() => {
			if (this.pongWatchdogTimer = null, !(this.disposed || this.ws !== e)) {
				try {
					e.close(4e3, "pong timeout");
				} catch {}
				t();
			}
		}, this.pongTimeoutMs);
	}
	clearPongWatchdog() {
		this.pongWatchdogTimer !== null && (this.timers.clearTimeout(this.pongWatchdogTimer), this.pongWatchdogTimer = null);
	}
	stopHeartbeatTimers() {
		this.pingTimer !== null && (this.timers.clearInterval(this.pingTimer), this.pingTimer = null), this.clearPongWatchdog();
	}
	clearReconnectTimer() {
		this.reconnectTimer !== null && (this.timers.clearTimeout(this.reconnectTimer), this.reconnectTimer = null);
	}
	scheduleReconnect() {
		if (this.disposed || this.authPausedKey !== null || this.reconnectTimer !== null) return;
		let e = Math.min(this.maxBackoffMs, this.initialBackoffMs * 2 ** this.reconnectAttempt);
		this.reconnectAttempt += 1, this.reconnectTimer = this.timers.setTimeout(() => {
			this.reconnectTimer = null, this.ensureConnected();
		}, e);
	}
	teardownSocket(e) {
		this.stopHeartbeatTimers(), e && this.clearReconnectTimer();
		let t = this.ws;
		if (this.ws = null, this.authenticated = !1, t) {
			t.onopen = null, t.onmessage = null, t.onerror = null, t.onclose = null;
			try {
				t.close(1e3, "client reset");
			} catch {}
		}
	}
	sendJsonFrame(e) {
		return !this.ws || this.ws.readyState !== 1 ? !1 : this.sendJsonFrameOnSocket(this.ws, e);
	}
	sendJsonFrameOnSocket(e, t) {
		if (e.readyState !== 1) return !1;
		try {
			return e.send(JSON.stringify(t)), !0;
		} catch {
			return !1;
		}
	}
	resolveWebSocketCtor() {
		return this.options.WebSocketCtor ? this.options.WebSocketCtor : typeof globalThis.WebSocket == "function" ? globalThis.WebSocket : null;
	}
	async readSettingsSafe() {
		try {
			return await this.options.getSettings();
		} catch {
			return null;
		}
	}
	async readCatalogRulesSafe() {
		try {
			let e = await this.options.getCatalogRules();
			return Array.isArray(e) ? e : [];
		} catch {
			return [];
		}
	}
}, z = "web-sentinel-patrol", bn = "web-sentinel-remote-bridge", xn = "ws_notif_url_", Sn = "ws-root", Cn = "ws-clip-agent", wn = "ws-clip-todo", Tn = "ws-clip-im", En = "ws-pick-new";
function Dn() {
	try {
		return chrome.runtime.getManifest().version || "2.3.2";
	} catch {
		return "2.3.2";
	}
}
var B = new yn({
	getSettings: N,
	getTabs: () => Tr(),
	getCatalogRules: async () => ut(await P()),
	getVersion: Dn,
	onCommand: async (e, t, n) => {
		await kr(await N(), e, {
			reportProgress: t,
			sendResult: n
		});
	},
	postResultFallback: (e, t, n) => se(e, t, n),
	syncCatalogFallback: (e, t) => ee(e, t),
	onHttpFallback: () => {
		Ar();
	}
});
async function V(e = !1) {
	try {
		let t = await chrome.alarms.get(z), n = Date.now();
		if (e || _t(t, n, 1)) {
			t && await chrome.alarms.clear(z).catch(() => {}), await chrome.alarms.create(z, {
				delayInMinutes: e ? .5 : 1,
				periodInMinutes: 1
			});
			let r = (await chrome.alarms.get(z).catch(() => void 0))?.scheduledTime || n + 6e4;
			return await en({ nextAlarmAt: r }).catch(() => {}), r;
		}
		return t?.scheduledTime;
	} catch {
		return;
	}
}
async function On() {
	try {
		await chrome.alarms.get(bn) || await chrome.alarms.create(bn, {
			delayInMinutes: .5,
			periodInMinutes: .5
		});
	} catch {
		try {
			await chrome.alarms.create(bn, {
				delayInMinutes: 1,
				periodInMinutes: 1
			});
		} catch {}
	}
}
async function kn() {
	try {
		await chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: !0 });
	} catch {}
	await V(), await On();
	try {
		await chrome.contextMenus.removeAll(), chrome.contextMenus.create({
			id: Sn,
			title: "星序网页哨兵",
			contexts: [
				"page",
				"selection",
				"link"
			]
		}), chrome.contextMenus.create({
			id: Cn,
			parentId: Sn,
			title: "投喂当前内容给星序 Agent",
			contexts: [
				"page",
				"selection",
				"link"
			]
		}), chrome.contextMenus.create({
			id: wn,
			parentId: Sn,
			title: "写入星序「待我决策」个人待办",
			contexts: [
				"page",
				"selection",
				"link"
			]
		}), chrome.contextMenus.create({
			id: Tn,
			parentId: Sn,
			title: "转发到微信 / 钉钉 / Telegram",
			contexts: [
				"page",
				"selection",
				"link"
			]
		}), chrome.contextMenus.create({
			id: En,
			parentId: Sn,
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
	(async () => {
		await kn(), B.ensureConnected({ force: !0 }), zn(), await hr("startup");
	})();
}), chrome.runtime.onStartup.addListener(() => {
	(async () => {
		await kn(), B.ensureConnected({ force: !0 }), zn(), await hr("startup");
	})();
}), chrome.action.onClicked.addListener((e) => {
	e.windowId !== void 0 && chrome.sidePanel.open({ windowId: e.windowId }).catch(() => {});
}), chrome.notifications.onClicked.addListener((e) => {
	(async () => {
		let t = xn + e, n = (await chrome.storage.local.get(t))[t], r = typeof n == "string" ? n : n && typeof n == "object" && typeof n.url == "string" ? n.url : "", i = n && typeof n == "object" && typeof n.urlPattern == "string" ? n.urlPattern.trim() : "";
		await chrome.storage.local.remove(t), await chrome.notifications.clear(e);
		let o = r.trim(), s = o.split("#")[0], c = (await chrome.tabs.query({})).find((e) => !e.url || !/^https?:\/\//i.test(e.url) ? !1 : !!(o && (e.url === o || s && e.url.startsWith(s)) || i && i !== "*" && a(e.url, i)));
		c && c.id !== void 0 ? (await chrome.tabs.update(c.id, { active: !0 }), c.windowId !== void 0 && await chrome.windows.update(c.windowId, { focused: !0 })) : /^https?:\/\//i.test(o) && await chrome.tabs.create({
			url: o,
			active: !0
		});
	})();
});
async function An(e, t, n, r) {
	let i = `ws_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`, a = (n || "").trim(), o = (r || "").trim();
	(a || o) && await chrome.storage.local.set({ [xn + i]: {
		url: a,
		urlPattern: o
	} }), await chrome.notifications.create(i, {
		type: "basic",
		iconUrl: chrome.runtime.getURL("icons/icon-128.png"),
		title: e,
		message: t.slice(0, 260),
		priority: 2
	});
}
async function H(e, t, n = !1) {
	if (e !== void 0) try {
		await chrome.tabs.sendMessage(e, {
			type: "SENTINEL_TOAST",
			message: t,
			isError: n
		});
	} catch {}
}
async function jn(e) {
	let t = new Uint8Array(await e.arrayBuffer()), n = "", r = 32768;
	for (let e = 0; e < t.length; e += r) n += String.fromCharCode(...t.subarray(e, e + r));
	return `data:${e.type || "image/jpeg"};base64,${btoa(n)}`;
}
async function Mn(e, t) {
	if (!e || !t || t.width < 16 || t.height < 16 || typeof OffscreenCanvas > "u" || typeof createImageBitmap > "u") return e;
	try {
		let n = await (await fetch(e)).blob(), r = await createImageBitmap(n);
		try {
			let n = t.viewportWidth > 0 ? r.width / t.viewportWidth : t.dpr || 1, i = t.viewportHeight > 0 ? r.height / t.viewportHeight : t.dpr || 1, a = Math.max(0, Math.min(r.width - 1, Math.round(t.x * n))), o = Math.max(0, Math.min(r.height - 1, Math.round(t.y * i))), s = Math.min(r.width - a, Math.max(1, Math.round(t.width * n))), c = Math.min(r.height - o, Math.max(1, Math.round(t.height * i)));
			if (s < 16 || c < 16) return e;
			let l = new OffscreenCanvas(s, c), u = l.getContext("2d");
			return u ? (u.drawImage(r, a, o, s, c, 0, 0, s, c), await jn(await l.convertToBlob({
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
async function Nn(e, t) {
	try {
		let n = await chrome.tabs.captureVisibleTab(e ?? chrome.windows.WINDOW_ID_CURRENT, {
			format: "jpeg",
			quality: 85
		});
		return n ? t ? await Mn(n, t) : n : "";
	} catch {
		return "";
	}
}
async function Pn() {
	await chrome.offscreen.hasDocument?.().catch(() => !1) || await chrome.offscreen.createDocument({
		url: "offscreen/offscreen.html",
		reasons: [chrome.offscreen.Reason.DOM_PARSER],
		justification: "Parse HTML pages for Web Sentinel patrols and detail-page scraping"
	});
}
async function Fn(e, t, n, r = !1) {
	await Pn();
	let i = await chrome.runtime.sendMessage({
		type: "OFFSCREEN_PARSE_SCRAPE_FIELDS",
		html: e,
		baseUrl: t,
		fields: n,
		autoExtractBody: r
	});
	return i?.ok && i.values ? i.values : {};
}
async function In(e, t, n = "") {
	let r = chrome.runtime.getURL("offscreen/offscreen.html");
	(await chrome.runtime.getContexts({
		contextTypes: [chrome.runtime.ContextType.OFFSCREEN_DOCUMENT],
		documentUrls: [r]
	})).length === 0 && await chrome.offscreen.createDocument({
		url: r,
		reasons: [chrome.offscreen.Reason.DOM_PARSER],
		justification: "Parse HTML responses from scheduled cookie-authenticated webpage patrols"
	});
	let i = await chrome.runtime.sendMessage({
		type: "OFFSCREEN_PARSE_HTML",
		html: e,
		baseUrl: n,
		captureMode: t.captureMode === "list" ? "list" : "dom",
		selector: t.selector,
		itemSelector: t.itemSelector,
		fields: t.fields || []
	});
	if (!i?.ok) throw Error(i?.error || "Offscreen HTML parse failed");
	return {
		title: i.title || "",
		text: i.text || "",
		items: i.items || [],
		itemRecords: i.itemRecords,
		fields: i.fields || {},
		matchedCount: i.matchedCount || 0
	};
}
var Ln = !1, Rn = !1;
async function zn() {
	if (Ln) Rn = !0;
	else {
		Ln = !0;
		try {
			do {
				Rn = !1;
				let [e, t] = await Promise.all([N(), P()]);
				if (!e.serverUrl?.trim() || !e.pairingToken?.trim()) break;
				await B.syncCatalog(ut(t), e);
			} while (Rn);
		} catch {} finally {
			Ln = !1;
		}
	}
}
chrome.storage.onChanged.addListener((e, t) => {
	t === "local" && (e.ws_settings_v1 && B.handleSettingsChanged(), (e.ws_rules_v1 || e.ws_settings_v1) && zn());
});
async function Bn(e, t, n, r, i) {
	let a = (await F())[e.id] || { triggerCount: 0 }, o = Date.now();
	if (a.lastAuthAlertAt && o - a.lastAuthAlertAt < 18e5) {
		await Zt(e.id, {
			...a,
			lastCheckedAt: o,
			lastStatus: "auth_expired",
			lastError: t
		});
		return;
	}
	await Zt(e.id, {
		...a,
		lastCheckedAt: o,
		lastAuthAlertAt: o,
		lastStatus: "auth_expired",
		lastError: t
	});
	let s = [], c = new Date(o).toISOString();
	if (i.pairingToken.trim()) try {
		await k(i, {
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
	e.actions.browserNotification.enabled && (await An(`登录态已过期 · ${e.name}`, `${t}（点击重新登录）`, n, e.urlPattern), s.push({
		channel: "浏览器通知",
		ok: !0,
		detail: "已弹窗提醒"
	})), await nn({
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
	}), await an(await rn() + 1);
}
function U(e) {
	return !!(e && /^https?:\/\//i.test(e.trim()));
}
async function W(e, t = 15e3, n) {
	let r = Date.now() + Math.max(2e3, t), i = async (t) => {
		let n = await chrome.tabs.get(e).catch(() => null);
		return n ? n.status === "complete" && U(n.url) || t <= 0 ? n : await new Promise((n) => {
			let r = !1, i = (e) => {
				r || (r = !0, clearTimeout(s), chrome.tabs.onUpdated.removeListener(a), chrome.tabs.onRemoved.removeListener(o), n(e));
			}, a = (t, n, r) => {
				t === e && r.status === "complete" && U(r.url) && i(r);
			}, o = (t) => {
				t === e && i(null);
			}, s = setTimeout(() => {
				chrome.tabs.get(e).then(i, () => i(null));
			}, t);
			chrome.tabs.onUpdated.addListener(a), chrome.tabs.onRemoved.addListener(o), chrome.tabs.get(e).then((e) => {
				e && e.status === "complete" && U(e.url) && i(e);
			}, () => i(null));
		}) : null;
	}, a = null;
	for (let t = 0; t < 6; t++) {
		let t = r - Date.now();
		if (t <= 0) break;
		let o = await i(t);
		if (!o) return null;
		a = o;
		let s = o.url || "", c = !!n?.shouldKeepWaiting?.(s), l = Math.min(c ? n?.maxHoldMs ?? 5500 : 1200, Math.max(0, r - Date.now()));
		if (c && l > 0) {
			let t = Date.now() + l, n = !1;
			for (; Date.now() < t;) {
				await new Promise((e) => setTimeout(e, 350));
				let t = await chrome.tabs.get(e).catch(() => null);
				if (!t) return null;
				if (a = t, t.url !== s || t.status !== "complete") {
					n = !0;
					break;
				}
			}
			if (n) continue;
			return a;
		}
		l > 0 && await new Promise((e) => setTimeout(e, l));
		let u = await chrome.tabs.get(e).catch(() => null);
		if (!u) return null;
		if (a = u, u.status === "complete" && U(u.url) && u.url === s) return u;
	}
	return a;
}
async function Vn(e) {
	try {
		let t = (await chrome.scripting.executeScript({
			target: {
				tabId: e,
				allFrames: !0
			},
			func: () => window.location.href
		})).map((e) => e.frameId).filter((e) => typeof e == "number");
		if (t.length > 0) {
			let e = Array.from(new Set(t));
			return e.sort((e, t) => e === 0 ? -1 : t === 0 ? 1 : e - t), e;
		}
	} catch {}
	return [0];
}
async function G(e, t, n, r = 8e3) {
	try {
		return await M(chrome.tabs.sendMessage(e, n, { frameId: t }), r, "页面帧通信");
	} catch (i) {
		let a = i instanceof Error ? i.message : String(i);
		if (/receiving end does not exist|could not establish connection|message port closed/i.test(a)) return await chrome.scripting.executeScript({
			target: {
				tabId: e,
				frameIds: [t]
			},
			files: ["content/content.js"]
		}).catch(() => {}), await M(chrome.tabs.sendMessage(e, n, { frameId: t }), r, "页面帧通信");
		throw i;
	}
}
async function Hn(e, t, n, r = 7500) {
	await $(e).catch(() => {});
	let i = await G(e, 0, {
		type: "SENTINEL_EXTRACT_DETAIL_FIELDS",
		fields: t,
		autoExtractBody: n,
		waitForFieldsMs: r
	}, Math.max(12e3, r + 5e3)).catch(() => void 0), a = { ...i?.values || {} }, o = i?.url || "", s = t.filter((e) => {
		if (!e.selector?.trim()) return !1;
		let t = (e.name || "").trim() || e.selector || "详情字段";
		return !(a[t] || "").trim();
	}), c = n && (a.详情正文 || "").trim().length < 40;
	if (s.length > 0 || c) {
		let t = Math.min(3500, Math.max(2200, Math.floor(r * .5))), n = (await Vn(e)).filter((e) => e !== 0);
		for (let r of n) {
			let n = await G(e, r, {
				type: "SENTINEL_EXTRACT_DETAIL_FIELDS",
				fields: s,
				autoExtractBody: c,
				waitForFieldsMs: t,
				allowSubframe: !0
			}, Math.max(8e3, t + 4e3)).catch(() => void 0);
			if (!n?.ok || !n.values) continue;
			for (let [e, t] of Object.entries(n.values)) {
				let n = (t || "").trim();
				n && (e === "详情正文" ? (a.详情正文 || "").trim().length < n.length && (a.详情正文 = n) : (a[e] || "").trim() || (a[e] = n));
			}
			let i = s.some((e) => {
				let t = (e.name || "").trim() || e.selector || "详情字段";
				return !(a[t] || "").trim();
			}), o = c && (a.详情正文 || "").trim().length < 40;
			if (!i && !o) break;
		}
	}
	return {
		values: a,
		url: o
	};
}
async function Un(e, t) {
	await $(e).catch(() => {});
	let n;
	try {
		n = await G(e, 0, {
			type: "SENTINEL_CLICK_ROW_FOR_DETAIL",
			...t
		}, Math.max(8e3, (t.waitMs || 2200) + (t.waitForSelectorMs || 0) + 4e3));
	} catch {
		return {
			clickRes: void 0,
			channelClosedForNav: !0
		};
	}
	if (n?.ok) return {
		clickRes: n,
		channelClosedForNav: !1
	};
	let r = (await Vn(e)).filter((e) => e !== 0);
	for (let i of r) try {
		let r = await G(e, i, {
			type: "SENTINEL_CLICK_ROW_FOR_DETAIL",
			...t,
			waitForSelectorMs: Math.min(1200, t.waitForSelectorMs || 0),
			allowSubframe: !0
		}, Math.max(7e3, (t.waitMs || 2200) + 3500));
		if (r?.ok) return {
			clickRes: r,
			channelClosedForNav: !1
		};
		r?.error && !n?.error && (n = r);
	} catch {
		return {
			clickRes: void 0,
			channelClosedForNav: !0
		};
	}
	return {
		clickRes: n,
		channelClosedForNav: !1
	};
}
async function Wn(e, t, n) {
	if (await $(e).catch(() => {}), t.action.kind === "api_replay") return n?.(), await G(e, 0, {
		type: "SENTINEL_EXECUTE_ACTION",
		...t
	}, 3e4);
	if ((await Vn(e)).length <= 1) return n?.(), await G(e, 0, {
		type: "SENTINEL_EXECUTE_ACTION",
		...t,
		waitForSelectorsMs: 4500
	}, 3e4);
	let r = Date.now() + 4500, i;
	n?.();
	let a = await G(e, 0, {
		type: "SENTINEL_EXECUTE_ACTION",
		...t,
		waitForSelectorsMs: 1200
	}, 2e4).catch(() => void 0);
	if (a && (a.ok || a.error_code !== "selector_not_found")) return a;
	if (a) i = a;
	else if (!await chrome.tabs.get(e).catch(() => null)) return;
	for (;;) {
		if (!await chrome.tabs.get(e).catch(() => null)) return;
		let n = await Vn(e);
		for (let r of n) {
			let n = await G(e, r, {
				type: "SENTINEL_EXECUTE_ACTION",
				...t,
				waitForSelectorsMs: 0,
				allowSubframe: r !== 0
			}, 2e4).catch(() => void 0);
			if (n) {
				if (n.ok || n.error_code !== "selector_not_found") return n;
				r !== 0 && i || (i = n);
			} else if (!await chrome.tabs.get(e).catch(() => null)) return;
		}
		if (Date.now() >= r) break;
		await new Promise((e) => setTimeout(e, 350));
	}
	return i;
}
async function Gn(e) {
	if (!e?.active || e.windowId === void 0) return !1;
	let t = await chrome.windows.getLastFocused().catch(() => null);
	return !!(t?.focused && t.id === e.windowId);
}
var Kn = 0;
async function K(e) {
	Kn++;
	try {
		return await chrome.tabs.create(e);
	} finally {
		Kn = Math.max(0, Kn - 1);
	}
}
var qn = /* @__PURE__ */ new Map(), Jn = /* @__PURE__ */ new Set(), Yn = /* @__PURE__ */ new Map(), Xn = 6e5;
async function Zn(e, t) {
	let n = (e || "").trim();
	if (!n) return await t();
	let r = qn.get(n) || Promise.resolve(), i, a = new Promise((e) => {
		i = e;
	}), o = r.then(() => a);
	qn.set(n, o), await r, Jn.add(n);
	try {
		return await t();
	} finally {
		Jn.delete(n), i(), qn.get(n) === o && qn.delete(n);
	}
}
async function Qn(e, t, n, r, i, a = "", o) {
	let s = (t.fields || []).map((e, t) => ({
		id: e.id || `wdf_${t}`,
		name: e.name,
		selector: e.selector,
		extractType: e.extractType || "text",
		attrName: e.attrName,
		...e.subFields ? { subFields: e.subFields } : {},
		...e.joiner === void 0 ? {} : { joiner: e.joiner },
		...e.maxItems ? { maxItems: e.maxItems } : {}
	})), c = s.filter((e) => !!e.selector?.trim()).length, l = !!(t.autoExtractBody || s.length === 0), u = A(n, e) ? n.trim() : "", d = !!u, f = (r?.title || a || r?.text || "").trim(), p = (t) => j(t, e) || Fe(t), h = async (e, t, n) => {
		let r = await chrome.tabs.get(e).catch(() => null);
		return U(r?.url) ? r.url : U(t) ? t : n;
	}, g = (e) => {
		let t = "", n = {};
		for (let [r, i] of Object.entries(e || {})) i && (r === "详情正文" ? t = i : n[r] = i);
		return {
			fields: n,
			body: t
		};
	};
	if (t.detailMode === "fetch" && d) {
		try {
			let t = await xt(u, {
				method: "GET",
				credentials: "include",
				redirect: "follow"
			}, 9e3);
			if (t.ok) {
				let n = await t.text(), r = t.url || u, i = e.detectAuthExpiry ? m(u, r, "", n.slice(0, 4e3), e.authRedirectPatterns) : null;
				if (!i) {
					let t = g(await Fn(n, r, s, l)), i = Le({
						finalUrl: r,
						fields: t.fields,
						body: t.body,
						configuredFieldCount: c,
						rule: e,
						portalDiagnostic: "详情请求被重定向回门户列表页，未获取到有效详情字段"
					});
					return i.valid ? {
						detailUrl: A(r, e) ? r : "",
						detailFields: t.fields,
						detailBody: t.body,
						screenshotBase64: ""
					} : {
						detailUrl: "",
						detailFields: {},
						detailBody: "",
						screenshotBase64: "",
						diagnostic: i.diagnostic
					};
				}
				return {
					detailUrl: "",
					detailFields: {},
					detailBody: "",
					screenshotBase64: "",
					diagnostic: i
				};
			}
		} catch (e) {
			return {
				detailUrl: u,
				detailFields: {},
				detailBody: "",
				screenshotBase64: "",
				diagnostic: e instanceof Error ? e.message : "详情页 Fetch 失败"
			};
		}
		return {
			detailUrl: u,
			detailFields: {},
			detailBody: "",
			screenshotBase64: ""
		};
	}
	let _ = "";
	if (t.detailMode !== "click_row" && d) {
		let n;
		try {
			if (n = (await K({
				url: u,
				active: !1
			})).id, n !== void 0) {
				let r = await W(n, 18e3, {
					shouldKeepWaiting: p,
					maxHoldMs: 5500
				}), i = r?.url || u, a = e.detectAuthExpiry ? m(u, i, r?.title || "", "", e.authRedirectPatterns) : null;
				if (a) return {
					detailUrl: "",
					detailFields: {},
					detailBody: "",
					screenshotBase64: "",
					diagnostic: a
				};
				let o = await Hn(n, s, l, 7500), d = g(o.values), v = await h(n, o.url, U(r?.url) ? r.url : i), y = Le({
					finalUrl: v,
					fields: d.fields,
					body: d.body,
					configuredFieldCount: c,
					rule: e,
					portalDiagnostic: "详情标签页最终停留在门户列表页，未提取到详情字段"
				});
				if (y.valid) {
					let n = "";
					return t.captureScreenshot && r?.active && (n = await Nn(r.windowId)), {
						detailUrl: A(v, e) ? v : "",
						detailFields: d.fields,
						detailBody: d.body,
						screenshotBase64: n
					};
				}
				if (_ = y.diagnostic || "", !f) return {
					detailUrl: "",
					detailFields: {},
					detailBody: "",
					screenshotBase64: "",
					diagnostic: _
				};
			}
		} catch (e) {
			if (_ = e instanceof Error ? e.message : "后台标签页下钻异常", !f) return {
				detailUrl: "",
				detailFields: {},
				detailBody: "",
				screenshotBase64: "",
				diagnostic: _
			};
		} finally {
			n !== void 0 && await chrome.tabs.remove(n).catch(() => {});
		}
	}
	if (t.detailMode === "click_row" || !d || _) {
		let n;
		if (i?.id !== void 0) {
			let e = await chrome.tabs.get(i.id).catch(() => null);
			e?.id !== void 0 && (n = e);
		}
		n ||= X(e, await chrome.tabs.query({}))[0];
		let a = async (n, i) => {
			let a = await chrome.tabs.get(n).catch(() => null), o, c = null, u = new Promise((e) => {
				c = e;
			}), d = (e) => {
				o === void 0 && Ie(e, {
					targetTabId: n,
					targetWindowId: a?.windowId,
					targetTabIndex: a?.index,
					hasPendingManagedCreate: Kn > 0
				}) && (o = e.id, c?.(e.id));
			};
			chrome.tabs.onCreated.addListener(d);
			let p, m = !1;
			try {
				let a = await Un(n, {
					itemSelector: e.captureMode === "xhr" ? "" : e.itemSelector || "",
					rowIndex: typeof r?.rowIndex == "number" ? r.rowIndex : -1,
					matchText: f,
					clickTargetSelector: t.clickTargetSelector || "",
					fields: s,
					autoExtractBody: l,
					waitMs: 2600,
					waitForSelectorMs: i
				});
				p = a.clickRes, m = a.channelClosedForNav;
			} finally {
				o === void 0 && !m && p?.ok !== !1 && p?.outcome === "none" && await Promise.race([u, new Promise((e) => setTimeout(e, 3500))]), chrome.tabs.onCreated.removeListener(d);
			}
			return p?.ok === !1 && (o = void 0), {
				clickRes: p,
				channelClosedForNav: m,
				openedTabId: o
			};
		}, v, y = n?.id, b, x = !1, S;
		try {
			if (n?.id !== void 0) {
				n.discarded && (await Y(n.id, 14e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1500)));
				let e = await a(n.id, 1800);
				b = e.clickRes, x = e.channelClosedForNav, S = e.openedTabId;
			}
			if (n?.id === void 0 || S === void 0 && !x && !b?.ok) {
				let t = T(e, n?.url) || e.targetUrl || "", r;
				if (o?.tempPortalTabId !== void 0) {
					let e = await chrome.tabs.get(o.tempPortalTabId).catch(() => null);
					e?.id === void 0 ? o.tempPortalTabId = void 0 : r = e.id;
				}
				if (r === void 0 && n?.id !== void 0 && !o?.refreshedTabIds.has(n.id) && !await Gn(n)) await Y(n.id, 15e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1500)), o?.refreshedTabIds.add(n.id), r = n.id;
				else if (r === void 0 && U(t)) {
					let e = await K({
						url: t,
						active: !1
					}).catch(() => null);
					e?.id !== void 0 && (o ? o.tempPortalTabId = e.id : v = e.id, await W(e.id, 15e3).catch(() => null), await new Promise((e) => setTimeout(e, 1500)), r = e.id);
				}
				if (r !== void 0) {
					y = r;
					let e = await a(r, 6500);
					b = e.clickRes, x = e.channelClosedForNav, S = e.openedTabId;
				} else if (n?.id === void 0) return {
					detailUrl: "",
					detailFields: {},
					detailBody: "",
					screenshotBase64: "",
					diagnostic: _ || "未找到已打开的门户列表标签页，且无法静默打开门户页进行自动点击下钻"
				};
			}
			if (b?.outcome === "modal" && b.values) {
				let e = g(b.values);
				return c > 0 && Object.keys(e.fields).length === 0 ? {
					detailUrl: "",
					detailFields: {},
					detailBody: "",
					screenshotBase64: "",
					diagnostic: "门户页出现弹窗但未匹配任何详情字段，已跳过防止门户内容污染"
				} : {
					detailUrl: d && !_ ? u : "",
					detailFields: e.fields,
					detailBody: e.body,
					screenshotBase64: ""
				};
			}
			if (S !== void 0) try {
				let n = await W(S, 18e3, {
					shouldKeepWaiting: p,
					maxHoldMs: 5500
				}), r = n?.url || "", i = e.detectAuthExpiry ? m("", r, n?.title || "", "", e.authRedirectPatterns) : null;
				if (i) return {
					detailUrl: "",
					detailFields: {},
					detailBody: "",
					screenshotBase64: "",
					diagnostic: i
				};
				let a = await Hn(S, s, l, 7500), o = g(a.values), u = await h(S, a.url, U(n?.url) ? n.url : r), d = Le({
					finalUrl: u,
					fields: o.fields,
					body: o.body,
					configuredFieldCount: c,
					rule: e,
					portalDiagnostic: "点击条目后打开的新标签页仍停留在门户列表页，未成功跳转到详情页"
				});
				if (!d.valid) return {
					detailUrl: "",
					detailFields: {},
					detailBody: "",
					screenshotBase64: "",
					diagnostic: d.diagnostic
				};
				let f = "";
				return t.captureScreenshot && n?.active && (f = await Nn(n.windowId)), {
					detailUrl: A(u, e) ? u : "",
					detailFields: o.fields,
					detailBody: o.body,
					screenshotBase64: f
				};
			} finally {
				await chrome.tabs.remove(S).catch(() => {});
			}
			if ((b?.outcome === "navigated" || x) && y !== void 0) try {
				let t = await W(y, 18e3, {
					shouldKeepWaiting: p,
					maxHoldMs: 5500
				}), n = await Hn(y, s, l, 7500), r = g(n.values), i = await h(y, n.url, t?.url || b?.newUrl || ""), a = Le({
					finalUrl: i,
					fields: r.fields,
					body: r.body,
					configuredFieldCount: c,
					rule: e,
					portalDiagnostic: "页面导航后仍停留在门户列表页，未获取到有效详情内容"
				});
				return a.valid ? {
					detailUrl: A(i, e) ? i : "",
					detailFields: r.fields,
					detailBody: r.body,
					screenshotBase64: ""
				} : {
					detailUrl: "",
					detailFields: {},
					detailBody: "",
					screenshotBase64: "",
					diagnostic: a.diagnostic
				};
			} finally {
				y !== v && y !== o?.tempPortalTabId && (await chrome.tabs.goBack(y).catch(() => {}), await new Promise((e) => setTimeout(e, 900)));
			}
			return {
				detailUrl: "",
				detailFields: {},
				detailBody: "",
				screenshotBase64: "",
				diagnostic: b?.error || _ || (f ? `已尝试在门户页点击「${f.slice(0, 36)}」，但未检测到新标签页、页面跳转或详情弹窗` : "点击列表行后未检测到详情页打开")
			};
		} catch (e) {
			return {
				detailUrl: "",
				detailFields: {},
				detailBody: "",
				screenshotBase64: "",
				diagnostic: e instanceof Error ? e.message : "门户点击下钻异常"
			};
		} finally {
			v !== void 0 && await chrome.tabs.remove(v).catch(() => {});
		}
	}
	return {
		detailUrl: "",
		detailFields: {},
		detailBody: "",
		screenshotBase64: ""
	};
}
async function $n(e, t, n, r, i, a) {
	if (!n || n.length === 0) return {
		items: [],
		statsByItemId: {}
	};
	let o = n.slice(0, 10), c = /* @__PURE__ */ new Map();
	for (let e of t.itemRecords || []) {
		let t = (e.text || "").trim();
		t && !c.has(t) && c.set(t, e);
	}
	let l = Date.now() + 75e3, u = [], d = {}, f = { refreshedTabIds: /* @__PURE__ */ new Set() };
	try {
		for (let n of o) {
			let o = (n || "").trim();
			if (!o) continue;
			let p = c.get(o), m = r[o], h = m?.itemId || Ae(e.id, {
				text: o,
				detailUrl: p?.detailUrl,
				fields: p?.fields
			}), g = Je(e.drilldownProfiles, {
				itemText: o,
				title: p?.title || m?.title,
				detailUrl: p?.detailUrl || m?.detailUrl,
				fields: p?.fields,
				pageUrl: t.pageUrl
			}), _ = g?.resolvedDetailUrl || p?.detailUrl || m?.detailUrl || "", v = A(_, e) ? _ : "", y = {}, b = "", x = "", S = "";
			if (g?.profile && Date.now() < l) {
				let t = await Qn(e, g.profile, v, p, a, o, f);
				A(t.detailUrl, e) && (v = t.detailUrl), y = t.detailFields, b = t.detailBody, x = t.screenshotBase64, S = (t.diagnostic || "").trim();
			} else g?.profile && (S = "本轮新增条目下钻超时，已排入下次巡检自动补抓");
			let C = $e(p?.fields, y), w = {};
			for (let [e, t] of Object.entries(C)) w[e] = s(t, i);
			let T = s(p?.title || m?.title || o, i).slice(0, 180), E = s(b, i), D = s(o.length > 0 ? o : E.slice(0, 180) || T, i).slice(0, 260), O = Ne(y), k = O.length > 0 || E.trim().length > 0;
			d[h] = {
				hasDrilledData: k,
				fieldKeys: O,
				fieldCount: O.length,
				bodyLen: E.trim().length,
				refreshIntervalMin: g?.profile?.refreshIntervalMin,
				...S && !k ? { diagnostic: S } : {}
			};
			let ee = g?.profile ? g.profile.actions.filter((e) => e.label?.trim() || e.steps?.length > 0 || e.api_replay?.url?.trim()).map((e) => ct(e)) : [];
			u.push({
				item_id: h,
				title: T,
				summary: D,
				detail_url: v,
				subtype_id: g?.profile?.id || "",
				subtype_name: g?.profile?.name || "",
				detail_fields: w,
				detail_body: E,
				...S && !k ? { detail_diagnostic: S } : {},
				...x ? { screenshot_base64: x } : {},
				actions: ee
			});
		}
	} finally {
		f.tempPortalTabId !== void 0 && await chrome.tabs.remove(f.tempPortalTabId).catch(() => {});
	}
	return {
		items: u,
		statsByItemId: d
	};
}
async function er(e, t, n, r, i, a, o, c) {
	let l = { ...n };
	if (!c.pairingToken.trim() || !e.drilldownProfiles?.some((e) => e.refreshPendingDetails) || !t.items || t.items.length === 0) return {
		refreshedCount: 0,
		updatedMeta: l,
		metaChanged: !1
	};
	let u = /* @__PURE__ */ new Map();
	for (let e of t.itemRecords || []) {
		let t = (e.text || "").trim();
		t && !u.has(t) && u.set(t, e);
	}
	let d = [];
	for (let n of t.items.slice(0, 80)) {
		let i = (n || "").trim();
		if (!i || r.has(i)) continue;
		let a = u.get(i), s = l[i], c = Je(e.drilldownProfiles, {
			itemText: i,
			title: a?.title || s?.title,
			detailUrl: a?.detailUrl || s?.detailUrl,
			fields: a?.fields,
			pageUrl: t.pageUrl
		});
		if (!c?.profile?.refreshPendingDetails) continue;
		let f = De(c.profile.refreshIntervalMin) * 6e4, p = s?.detailRefreshedAt || 0, m = s?.detailRetryAfter ?? (p > 0 ? p + f : 0);
		if (m > 0 && o < m) continue;
		let h = s?.itemId || Ae(e.id, {
			text: i,
			detailUrl: a?.detailUrl || s?.detailUrl,
			fields: a?.fields
		}), g = c.resolvedDetailUrl || a?.detailUrl || s?.detailUrl || "", _ = A(g, e) ? g : "", v = (c.profile.fields || []).filter((e) => !!e.selector?.trim()).length, y = !!(s?.detailUrl && j(s.detailUrl, e)), b = !s?.detailHash || y || (v > 0 ? (s?.detailFieldCount || 0) === 0 : (s?.detailFieldCount || 0) === 0 && (s?.detailBodyLen || 0) === 0);
		d.push({
			itemText: i,
			itemId: h,
			meta: s,
			record: a,
			profile: c.profile,
			detailUrl: _,
			lastRefreshedAt: p,
			needsBackfill: b
		});
	}
	if (d.length === 0) return {
		refreshedCount: 0,
		updatedMeta: l,
		metaChanged: !1
	};
	d.sort((e, t) => e.needsBackfill === t.needsBackfill ? e.lastRefreshedAt - t.lastRefreshedAt : e.needsBackfill ? -1 : 1);
	let f = d.slice(0, 3), p = Date.now() + 6e4, m = [], h = !1, g = { refreshedTabIds: /* @__PURE__ */ new Set() };
	try {
		for (let t of f) {
			if (Date.now() >= p) break;
			let n = De(t.profile.refreshIntervalMin) * 6e4, r = await Qn(e, t.profile, t.detailUrl, t.record, a, t.itemText, g), c = A(r.detailUrl, e) ? r.detailUrl : A(t.detailUrl, e) ? t.detailUrl : "", u = A(t.meta?.detailUrl, e) ? t.meta.detailUrl : "", d = $e(t.record?.fields, r.detailFields), f = {};
			for (let [e, t] of Object.entries(d)) f[e] = s(t, i);
			let _ = s(r.detailBody || "", i), v = Object.keys(r.detailFields || {}).length > 0 || !!_.trim(), y = v ? Ee(f, _) : "", b = t.meta?.detailHash || "", x = Pe(t.meta, {
				drilledFields: r.detailFields,
				detailBody: _,
				detailHash: y
			});
			if (!v) l[t.itemText] = {
				itemId: t.itemId,
				title: (t.record?.title || t.meta?.title || t.itemText).slice(0, 180),
				...c ? { detailUrl: c } : u ? { detailUrl: u } : {},
				...b ? { detailHash: b } : {},
				...t.meta?.detailFieldCount === void 0 ? {} : { detailFieldCount: t.meta.detailFieldCount },
				...t.meta?.detailFieldKeys?.length ? { detailFieldKeys: t.meta.detailFieldKeys } : {},
				...t.meta?.detailBodyLen === void 0 ? {} : { detailBodyLen: t.meta.detailBodyLen },
				...t.meta?.detailRefreshedAt ? { detailRefreshedAt: t.meta.detailRefreshedAt } : {},
				detailRetryAfter: o + Me(t.profile.refreshIntervalMin, !0),
				...r.diagnostic ? { detailDiagnostic: r.diagnostic } : {}
			}, h = !0;
			else if (x.reason === "partial_regression") l[t.itemText] = {
				itemId: t.itemId,
				title: (t.record?.title || t.meta?.title || t.itemText).slice(0, 180),
				...c ? { detailUrl: c } : u ? { detailUrl: u } : {},
				...b ? { detailHash: b } : {},
				...t.meta?.detailFieldCount === void 0 ? {} : { detailFieldCount: t.meta.detailFieldCount },
				...t.meta?.detailFieldKeys?.length ? { detailFieldKeys: t.meta.detailFieldKeys } : {},
				...t.meta?.detailBodyLen === void 0 ? {} : { detailBodyLen: t.meta.detailBodyLen },
				...t.meta?.detailRefreshedAt ? { detailRefreshedAt: t.meta.detailRefreshedAt } : {},
				detailRetryAfter: o + Me(t.profile.refreshIntervalMin, !0),
				detailDiagnostic: "本次重抓字段不完整（异步内容可能未加载完），已保留上次完整详情并延后重试"
			}, h = !0;
			else if (l[t.itemText] = {
				itemId: t.itemId,
				title: (t.record?.title || t.meta?.title || t.itemText).slice(0, 180),
				...c ? { detailUrl: c } : u ? { detailUrl: u } : {},
				...y ? { detailHash: y } : b ? { detailHash: b } : {},
				detailFieldCount: Math.max(t.meta?.detailFieldCount || 0, x.fieldCount),
				...x.fieldKeys.length > 0 ? { detailFieldKeys: x.fieldKeys } : t.meta?.detailFieldKeys?.length ? { detailFieldKeys: t.meta.detailFieldKeys } : {},
				detailBodyLen: Math.max(t.meta?.detailBodyLen || 0, x.bodyLen),
				detailRefreshedAt: o,
				detailRetryAfter: o + n
			}, h = !0, x.accept) {
				let e = s(t.record?.title || t.meta?.title || t.itemText, i).slice(0, 180), n = s(t.itemText.length > 0 ? t.itemText : _.slice(0, 180) || e, i).slice(0, 260), a = t.profile.actions.filter((e) => e.label?.trim() || e.steps?.length > 0 || e.api_replay?.url?.trim()).map((e) => ct(e));
				m.push({
					item_id: t.itemId,
					title: e,
					summary: n,
					detail_url: c,
					subtype_id: t.profile.id,
					subtype_name: t.profile.name,
					detail_fields: f,
					detail_body: _,
					...r.screenshotBase64 ? { screenshot_base64: r.screenshotBase64 } : {},
					actions: a
				});
			}
		}
	} finally {
		g.tempPortalTabId !== void 0 && await chrome.tabs.remove(g.tempPortalTabId).catch(() => {});
	}
	return h && await I(e.id, { lastItemMeta: l }).catch(() => {}), m.length > 0 && await k(c, {
		rule_id: e.id,
		rule_name: e.name,
		source: t.source,
		page_url: t.pageUrl,
		page_title: t.pageTitle,
		selector: e.captureMode === "list" ? e.itemSelector : e.selector,
		matched_count: t.matchedCount,
		fields: t.fields,
		items: m,
		detail_refresh: !0,
		timestamp: new Date(o).toISOString(),
		actions: {}
	}).catch(() => {}), {
		refreshedCount: m.length,
		updatedMeta: l,
		metaChanged: h
	};
}
async function q(e, t, n = !1) {
	return await Zn(e.ruleId, () => tr(e, t, n));
}
async function tr(e, t, n = !1) {
	let [r, i, a] = await Promise.all([
		P(),
		F(),
		N()
	]), o = r.find((t) => t.id === e.ruleId);
	if (!o || !o.enabled && !n) return {
		status: "ignored",
		summary: "规则未启用或不存在",
		triggered: !1
	};
	let s = T(o, e.pageUrl, e.xhrRequest?.url || e.fields?.api_url) || e.pageUrl;
	if (e.authExpired) return o.detectAuthExpiry && await Bn(o, e.authReason || "检测到目标页面登录态已过期", s, e.pageTitle, a), {
		status: "auth_expired",
		summary: e.authReason || "登录态过期",
		triggered: !0
	};
	let l = [...a.globalRedactPatterns || [], ...o.redactPatterns || []], u = {
		...c(e, l),
		pageUrl: s
	}, d = Date.now(), f = i[o.id], m = b(o, f, u, d), h = !m.shouldTrigger && !m.isBaseline && m.nextState.emptySinceAt !== void 0, g = h ? f?.lastItemMeta || {} : Re(o.id, m.nextState.lastItems || [], u.itemRecords, f?.lastItemMeta);
	await Zt(o.id, {
		...m.nextState,
		lastItemMeta: g
	});
	let _ = !h && !m.isBaseline && (m.diff.removed_items?.length || 0) > 0 ? ze(o.id, m.diff.removed_items, f?.lastItemMeta) : {
		removed_item_ids: [],
		removed_item_titles: []
	}, v = (o.captureMode === "list" || o.captureMode === "xhr") && !h && !u.authExpired ? (() => {
		let e = ze(o.id, m.nextState.lastItems || [], g);
		return {
			active_snapshot: !0,
			active_item_ids: e.removed_item_ids,
			active_item_titles: e.removed_item_titles
		};
	})() : void 0;
	if (!m.shouldTrigger) {
		let e = _.removed_item_ids.length > 0, n = !e && !!v && d - (Yn.get(o.id) || 0) >= Xn;
		if ((e || n) && a.pairingToken.trim() && await k(a, {
			rule_id: o.id,
			rule_name: o.name,
			source: u.source,
			page_url: u.pageUrl,
			page_title: u.pageTitle,
			selector: o.captureMode === "list" ? o.itemSelector : o.selector,
			matched_count: u.matchedCount,
			diff: m.diff,
			fields: u.fields,
			items: [],
			...e ? {
				removed_item_ids: _.removed_item_ids,
				removed_item_titles: _.removed_item_titles
			} : { reconcile_only: !0 },
			...v || {},
			fingerprint: m.fingerprint,
			timestamp: new Date(d).toISOString(),
			actions: {}
		}).then(() => {
			v && Yn.set(o.id, d);
		}).catch(() => {}), !h && !m.isBaseline && (!o.respectQuietHours || !p(new Date(d), a))) {
			let e = await er(o, u, g, /* @__PURE__ */ new Set(), l, t, d, a).catch(() => ({
				refreshedCount: 0,
				updatedMeta: g,
				metaChanged: !1
			}));
			if (e.refreshedCount > 0) return {
				status: "refreshed",
				summary: `已刷新 ${e.refreshedCount} 条待办最新详情并同步识海重审`,
				triggered: !1
			};
		}
		return {
			status: m.isBaseline ? "baseline" : "unchanged",
			summary: m.reason,
			triggered: !1
		};
	}
	if (!n && o.respectQuietHours && p(new Date(d), a)) return {
		status: "quiet_hours",
		summary: "免打扰时段内跳过推送",
		triggered: !1
	};
	let y = m.diff.added_items && m.diff.added_items.length > 0 ? await $n(o, u, m.diff.added_items, g, l, t) : {
		items: [],
		statsByItemId: {}
	}, x = y.items, S = { ...g };
	if (x.length > 0) {
		let e = !1;
		for (let t of x) {
			let n = y.statsByItemId[t.item_id], r = !!n?.hasDrilledData, i = r ? Ee(t.detail_fields, t.detail_body) : "", a = Me(n?.refreshIntervalMin, !r), s = A(t.detail_url, o) ? t.detail_url : "";
			for (let [c, l] of Object.entries(S)) if (l.itemId === t.item_id) {
				let t = A(l.detailUrl, o) ? l.detailUrl : "";
				S[c] = {
					...l,
					...s ? { detailUrl: s } : t ? { detailUrl: t } : { detailUrl: void 0 },
					...i ? { detailHash: i } : {},
					...r ? {
						detailFieldCount: n?.fieldCount || 0,
						detailFieldKeys: n?.fieldKeys || [],
						detailBodyLen: n?.bodyLen || 0,
						detailRefreshedAt: d,
						detailRetryAfter: d + a,
						detailDiagnostic: void 0
					} : {
						detailRetryAfter: d + a,
						...n?.diagnostic ? { detailDiagnostic: n.diagnostic } : {}
					}
				}, e = !0;
			}
		}
		e && await I(o.id, { lastItemMeta: S }).catch(() => {});
	}
	!h && !m.isBaseline && Date.now() - d < 35e3 && o.drilldownProfiles?.some((e) => e.refreshPendingDetails) && await er(o, u, S, new Set((m.diff.added_items || []).map((e) => (e || "").trim()).filter(Boolean)), l, t, d, a).catch(() => {});
	let C = "";
	(o.actions.astrorderAgent.enabled && o.actions.astrorderAgent.attachScreenshot || o.actions.astrorderIM.enabled && o.actions.astrorderIM.sendScreenshot) && t?.active && (C = await Nn(t.windowId, u.captureRect));
	let w = await nr(o, u, m.diff, m.fingerprint, C, a, x, _, v);
	v && w.some((e) => e.channel === "astrorder" && e.ok) && Yn.set(o.id, d);
	let E = x.filter((e) => !!e.detail_diagnostic).map((e) => `「${e.title.slice(0, 24)}」${e.detail_diagnostic}`);
	E.length > 0 && w.push({
		channel: "detail_drilldown",
		ok: !1,
		detail: `部分条目详情下钻未成功（将在下次巡检自动补抓）：${E.join("；")}`.slice(0, 260)
	});
	let D = new Date(d).toISOString(), O = {
		id: `log_${d.toString(36)}_${Math.random().toString(36).slice(2, 5)}`,
		ruleId: o.id,
		ruleName: o.name,
		source: u.source,
		pageUrl: u.pageUrl,
		pageTitle: u.pageTitle,
		summary: m.diff.summary || m.reason,
		diff: m.diff,
		fields: u.fields,
		timestamp: D,
		results: w
	};
	return await nn(O), await an(await rn() + 1), {
		status: "triggered",
		summary: O.summary,
		triggered: !0
	};
}
async function nr(e, t, n, r, i, a, o = [], s = {
	removed_item_ids: [],
	removed_item_titles: []
}, c) {
	let l = [], u = (/* @__PURE__ */ new Date()).toISOString(), d = e.actions.astrorderAgent.enabled || e.actions.astrorderTodo.enabled || e.actions.astrorderDynamicIsland.enabled || e.actions.astrorderIM.enabled;
	if (d || a.pairingToken.trim()) {
		let f = {
			rule_id: e.id,
			rule_name: e.name,
			source: t.source,
			page_url: t.pageUrl,
			page_title: t.pageTitle,
			selector: e.captureMode === "list" ? e.itemSelector : e.selector,
			matched_count: t.matchedCount,
			diff: n,
			fields: t.fields,
			...o.length > 0 ? { items: o } : {},
			...s.removed_item_ids.length > 0 ? {
				removed_item_ids: s.removed_item_ids,
				removed_item_titles: s.removed_item_titles
			} : {},
			...c || {},
			raw_text: t.text.slice(0, 4e3),
			screenshot_base64: i || void 0,
			fingerprint: r,
			timestamp: u,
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
			let e = (await k(a, f)).event?.actions || [];
			if (e.length > 0) for (let t of e) l.push({
				channel: `星序:${t.kind}`,
				ok: t.status === "ok",
				detail: t.status === "ok" ? t.detail || "完成" : t.error || "失败"
			});
			else l.push({
				channel: "星序桥接",
				ok: !0,
				detail: o.length > 0 ? `已送达星序（${o.length} 项）` : "已送达星序"
			});
		} catch (e) {
			d && l.push({
				channel: "星序桥接",
				ok: !1,
				detail: e instanceof Error ? e.message : String(e)
			});
		}
	}
	if (e.actions.browserNotification.enabled) try {
		let r = T(e, t.pageUrl, t.xhrRequest?.url || t.fields?.api_url);
		await An(`星序哨兵 · ${e.name}`, n.summary || t.text.slice(0, 140), r || t.pageUrl, e.urlPattern), l.push({
			channel: "浏览器通知",
			ok: !0,
			detail: "已弹出桌面通知"
		});
	} catch (e) {
		l.push({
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
			timestamp: u
		};
		for (let [e, n] of Object.entries(t.fields || {})) r[`fields.${e}`] = n;
		let i = await te(e.actions.webhook, r);
		l.push({
			channel: "Webhook",
			ok: !0,
			detail: i.detail
		});
	} catch (e) {
		l.push({
			channel: "Webhook",
			ok: !1,
			detail: e instanceof Error ? e.message : String(e)
		});
	}
	return l;
}
var J = /* @__PURE__ */ new Map();
function rr(e, t) {
	let n = J.get(e);
	if (n && n.length !== 0) {
		J.delete(e);
		for (let e of n) try {
			e(t);
		} catch {}
	}
}
function ir(e, t = 16e3) {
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
async function ar(e, t = 15e3) {
	return new Promise((n, r) => {
		let i = setTimeout(() => {
			chrome.tabs.onUpdated.removeListener(a), r(/* @__PURE__ */ Error("后台巡检标签页加载超时"));
		}, t), a = (t, r, o) => {
			t === e && r.status === "complete" && (clearTimeout(i), chrome.tabs.onUpdated.removeListener(a), n(o));
		};
		chrome.tabs.onUpdated.addListener(a);
	});
}
async function or(e) {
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
async function sr(e) {
	await or(e), await chrome.tabs.reload(e);
}
async function Y(e, t = 15e3) {
	let n = ar(e, t).catch(() => null);
	await sr(e), await n;
}
async function cr(e, t) {
	let n = /* @__PURE__ */ new Set();
	for (let r of e) if (r.enabled) for (let e of X(r, t)) e.id !== void 0 && e.autoDiscardable !== !1 && !n.has(e.id) && (n.add(e.id), await chrome.tabs.update(e.id, { autoDiscardable: !1 }).catch(() => {}));
}
function X(e, t) {
	let n = (e.urlPattern || "").trim(), r = (e.targetUrl || "").trim().split("#")[0];
	return t.filter((e) => e.id === void 0 || !e.url || !/^https?:\/\//i.test(e.url) ? !1 : n ? a(e.url, n) : r && /^https?:\/\//i.test(r) ? e.url.split("#")[0] === r || e.url.startsWith(r) : !1);
}
async function lr(e, t = Date.now()) {
	await I(e, { lastRefreshedAt: t });
}
async function Z(e, t, n) {
	let r = n?.timeoutMs ?? 8e3, i = n?.retryInject !== !1;
	try {
		return await M(chrome.tabs.sendMessage(e, t), r, "页面通信");
	} catch (n) {
		let a = n instanceof Error ? n.message : String(n), o = /receiving end does not exist|could not establish connection|message port closed/i.test(a);
		if (i && o) return await $(e).catch(() => {}), await M(chrome.tabs.sendMessage(e, t), r, "页面通信");
		throw n;
	}
}
async function ur(e, t, n, r, i, a, o, s, c) {
	let d = T(e, i, t.url) || i;
	if (n === 401 || n === 403) return {
		handled: !0,
		result: await q({
			ruleId: e.id,
			source: "scheduled",
			pageUrl: d,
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
	if (!r || y(r)) {
		if (e.detectAuthExpiry && r) {
			let n = m(t.url, c || d, "", r.slice(0, 4e3), e.authRedirectPatterns);
			if (n) return {
				handled: !0,
				result: await q({
					ruleId: e.id,
					source: "scheduled",
					pageUrl: d,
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
		let n = l(JSON.parse(r), e.xhrJsonPath), i = u(n, e.xhrItemField), c = We(n, e.xhrItemField, d);
		return {
			handled: !0,
			result: await q({
				ruleId: e.id,
				source: "scheduled",
				pageUrl: d,
				pageTitle: a,
				text: i.text,
				items: i.items,
				...c.length > 0 ? { itemRecords: c } : {},
				fields: { api_url: t.url },
				matchedCount: i.items.length || +!!i.text,
				xhrRequest: t
			}, o, s)
		};
	} catch {
		return { handled: !1 };
	}
}
async function dr(e, t, n) {
	let r = (await F())[e.id]?.lastXhrRequest || null, i = "";
	if (t?.id !== void 0 && t.discarded) try {
		await Y(t.id, 15e3), await new Promise((e) => setTimeout(e, 2200));
	} catch {}
	if (t?.id !== void 0) try {
		let n = await Z(t.id, {
			type: "SENTINEL_GET_MATCHING_XHR",
			ruleId: e.id,
			xhrUrlPattern: e.xhrUrlPattern,
			xhrMethod: e.xhrMethod
		}, {
			timeoutMs: 8e3,
			retryInject: !0
		});
		n?.ok && n.request && (!r || n.request.capturedAt >= r.capturedAt) && (r = n.request);
	} catch {}
	let o = T(e, t?.url, r?.url) || t?.url || e.targetUrl || e.urlPattern, s = t?.title || e.name;
	if (r && e.patrolMode !== "background_tab") {
		if (t?.id !== void 0) try {
			let a = await Z(t.id, {
				type: "SENTINEL_API_REPLAY_FETCH",
				url: r.url,
				method: r.method || "GET",
				headers: r.headers || {},
				body: r.method && r.method !== "GET" ? r.body : void 0
			}, {
				timeoutMs: 12e3,
				retryInject: !0
			});
			if (a && (a.status || 0) > 0) {
				let i = await ur(e, {
					...r,
					capturedAt: Date.now()
				}, a.status || 0, a.text || "", o, s, t, n);
				if (i.handled && i.result) return i.result;
			} else a?.error && (i = a.error);
		} catch (e) {
			i = e instanceof Error ? e.message : String(e);
		}
		try {
			let a = (r.method || "GET").toUpperCase(), c = {
				method: a,
				credentials: "include",
				redirect: "follow",
				headers: r.headers || {}
			};
			a !== "GET" && a !== "HEAD" && r.body !== void 0 && (c.body = r.body);
			let l = await xt(r.url, c, 12e3), u = await l.text(), d = await ur(e, {
				...r,
				capturedAt: Date.now()
			}, l.status, u, o, s, t, n, l.url);
			if (d.handled && d.result) return d.result;
			i = `接口返回非 JSON 内容（HTTP ${l.status}），登录态可能已失效`;
		} catch (e) {
			i = e instanceof Error ? e.message : String(e);
		}
	}
	let c = (e.targetUrl || "").trim();
	if (c && /^https?:\/\//i.test(c) && (!e.xhrUrlPattern.trim() || a(c, e.xhrUrlPattern)) && (e.xhrMethod === "ANY" || e.xhrMethod === "GET") && e.patrolMode !== "background_tab") try {
		let r = await xt(c, {
			method: "GET",
			credentials: "include",
			redirect: "follow"
		}, 12e3), i = await r.text(), a = await ur(e, {
			url: c,
			method: "GET",
			headers: {},
			body: "",
			capturedAt: Date.now()
		}, r.status, i, o, e.name, t, n, r.url || c);
		if (a.handled && a.result) return a.result;
	} catch (e) {
		i = e instanceof Error ? e.message : String(e);
	}
	if (t?.id !== void 0 && e.patrolMode !== "background_tab") {
		let r = ir(e.id, 16e3);
		try {
			await lr(e.id), await sr(t.id);
			let i = await r.promise;
			if (i) return i;
			let a = await chrome.tabs.get(t.id).catch(() => t);
			if (e.detectAuthExpiry && a?.url) {
				let t = m(o, a.url, a.title || "", "", e.authRedirectPatterns);
				if (t) return await q({
					ruleId: e.id,
					source: "scheduled",
					pageUrl: a.url,
					pageTitle: a.title || e.name,
					text: "",
					items: [],
					fields: {},
					matchedCount: 0,
					authExpired: !0,
					authReason: t
				}, a, n);
			}
			let s = `已刷新页面但 16 秒内未捕获到匹配「${e.xhrUrlPattern || "接口"}」的 JSON 响应`;
			return await I(e.id, {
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
			let n = t instanceof Error ? t.message : String(t);
			return await I(e.id, {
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
	let l = T(e, void 0, r?.url) || c;
	if (!l || !/^https?:\/\//i.test(l)) {
		let t = i ? `后台接口回放失败（${i}），且未打开匹配网页或填写目标 URL` : "未打开匹配网页且未填写巡检目标 URL（打开目标页触发一次接口后即可自动录制回放）";
		return await I(e.id, {
			lastCheckedAt: Date.now(),
			lastStatus: i ? "error" : "skipped",
			lastError: t
		}), {
			status: i ? "error" : "skipped",
			summary: t,
			triggered: !1
		};
	}
	let u, d = ir(e.id, 18e3);
	try {
		if (u = (await K({
			url: l,
			active: !1
		})).id, u === void 0) throw Error("无法创建后台巡检标签页");
		let t = await d.promise;
		if (t) return t;
		let r = await chrome.tabs.get(u).catch(() => null), a = r?.url || l, o = r?.title || e.name;
		if (e.detectAuthExpiry) {
			let t = m(l, a, o, "", e.authRedirectPatterns);
			if (t) return await q({
				ruleId: e.id,
				source: "scheduled",
				pageUrl: a,
				pageTitle: o,
				text: "",
				items: [],
				fields: {},
				matchedCount: 0,
				authExpired: !0,
				authReason: t
			}, void 0, n);
		}
		let s = i ? `接口回放失败（${i}），后台打开目标页 18 秒内也未捕获到 JSON 响应` : `后台静默打开目标页 18 秒内未捕获到匹配「${e.xhrUrlPattern || "接口"}」的 JSON 响应`;
		return await I(e.id, {
			lastCheckedAt: Date.now(),
			lastStatus: "error",
			lastError: s
		}), {
			status: "error",
			summary: s,
			triggered: !1
		};
	} catch (t) {
		d.cancel();
		let n = t instanceof Error ? t.message : String(t);
		return await I(e.id, {
			lastCheckedAt: Date.now(),
			lastStatus: "error",
			lastError: n
		}), {
			status: "error",
			summary: n,
			triggered: !1
		};
	} finally {
		u !== void 0 && await chrome.tabs.remove(u).catch(() => {});
	}
}
async function fr(e, t = !1) {
	let n = X(e, await chrome.tabs.query({}))[0];
	if (e.captureMode === "xhr") return await dr(e, n, t);
	if (n && n.id !== void 0) try {
		if (n.discarded) await Y(n.id, 15e3), await new Promise((e) => setTimeout(e, 2200));
		else if (e.autoRefreshEnabled) {
			let r = await F(), i = Math.max(1, e.autoRefreshIntervalMin || 10) * 60 * 1e3, a = r[e.id]?.lastRefreshedAt || 0, o = t || Date.now() - a >= i - 1e4, s = !1;
			if (!t && e.autoRefreshSkipActiveTab && n.active) {
				let e = await chrome.windows.getLastFocused().catch(() => null);
				e?.focused && e.id === n.windowId && (s = !0);
			}
			o && !s && (await Y(n.id, 15e3), await lr(e.id), await new Promise((e) => setTimeout(e, 2200)));
		}
		let r = await Z(n.id, {
			type: "SENTINEL_EXTRACT_RULE",
			rule: e
		}, {
			timeoutMs: 8e3,
			retryInject: !0
		});
		if (r?.ok && r.snapshot) return await q(r.snapshot, n, t);
	} catch {}
	let r = (e.targetUrl || "").trim();
	if (!r || !/^https?:\/\//i.test(r)) {
		let t = "未配置后台巡检目标 URL（请打开目标页或填写完整 URL）";
		return await I(e.id, {
			lastCheckedAt: Date.now(),
			lastStatus: "skipped",
			lastError: t
		}), {
			status: "skipped",
			summary: t,
			triggered: !1
		};
	}
	if (e.patrolMode === "fetch") try {
		let n = await xt(r, {
			method: "GET",
			credentials: "include",
			redirect: "follow"
		}, 12e3);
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
			let a = m(r, n.url || r, "", i.slice(0, 4e3), e.authRedirectPatterns);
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
		let a = await In(i, e, n.url || r);
		if (e.detectAuthExpiry) {
			let o = m(r, n.url || r, a.title, i.slice(0, 4e3), e.authRedirectPatterns);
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
			...a.itemRecords ? { itemRecords: a.itemRecords } : {},
			fields: a.fields,
			matchedCount: a.matchedCount
		}, void 0, t);
	} catch (t) {
		let n = t instanceof Error ? t.message : String(t);
		return await I(e.id, {
			lastCheckedAt: Date.now(),
			lastStatus: "error",
			lastError: n
		}), {
			status: "error",
			summary: n,
			triggered: !1
		};
	}
	let i;
	try {
		if (i = (await K({
			url: r,
			active: !1
		})).id, i === void 0) throw Error("无法创建后台巡检标签页");
		let n = await ar(i, 16e3);
		await new Promise((e) => setTimeout(e, 2500));
		let a = await chrome.tabs.get(i), o = a.url || n.url || r, s = a.title || n.title || e.name;
		if (e.detectAuthExpiry) {
			let n = m(r, o, s, "", e.authRedirectPatterns);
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
		let c = await Z(i, {
			type: "SENTINEL_EXTRACT_RULE",
			rule: e
		}, {
			timeoutMs: 8e3,
			retryInject: !0
		});
		if (c?.ok && c.snapshot && c.snapshot.matchedCount !== 0 || (await new Promise((e) => setTimeout(e, 2500)), c = await Z(i, {
			type: "SENTINEL_EXTRACT_RULE",
			rule: e
		}, {
			timeoutMs: 8e3,
			retryInject: !0
		})), c?.ok && c.snapshot && c.snapshot.matchedCount > 0) return await q(c.snapshot, void 0, t);
		let l = "后台巡检页未匹配到目标选择器（页面可能需重新登录、正在加载或结构已变更）";
		return await I(e.id, {
			lastCheckedAt: Date.now(),
			lastStatus: "error",
			lastError: l
		}), {
			status: "empty",
			summary: l,
			triggered: !1
		};
	} catch (t) {
		let n = t instanceof Error ? t.message : String(t);
		return await I(e.id, {
			lastCheckedAt: Date.now(),
			lastStatus: "error",
			lastError: n
		}), {
			status: "error",
			summary: n,
			triggered: !1
		};
	} finally {
		i !== void 0 && await chrome.tabs.remove(i).catch(() => {});
	}
}
var pr = 12e4, Q = 0, mr = 0;
async function hr(e, t) {
	let n = Date.now(), r = e === "manual" || !!t?.forceAll, i = Q > 0 && n - Q >= 0 && n - Q < pr;
	if (!r && i) return {
		checkedRules: 0,
		skippedQuietRules: 0,
		errorRules: 0,
		busy: !0
	};
	let a = await $t().catch(() => ({}));
	if (!r && yt(a.inProgressSince, n)) return {
		checkedRules: 0,
		skippedQuietRules: 0,
		errorRules: 0,
		busy: !0
	};
	let o = Math.max(n, Q + 1);
	Q = o;
	let s = 0, c = 0, l = 0, u = "";
	try {
		let r = await V(e === "manual");
		await en({
			lastTickAt: n,
			lastTriggerSource: e,
			inProgressSince: n,
			...r ? { nextAlarmAt: r } : {}
		}), B.ensureConnected(), zn();
		let [i, a, o, d, f] = await Promise.all([
			P(),
			F(),
			N(),
			chrome.tabs.query({}),
			chrome.windows.getLastFocused().catch(() => null)
		]), m = new Date(n), h = !t?.ignoreQuietHours && p(m, o), g = /* @__PURE__ */ new Set(), _ = [];
		try {
			await M((async () => {
				await cr(i, d);
				let e = [];
				for (let r of i) {
					if (!r.enabled || !r.autoRefreshEnabled || r.respectQuietHours && h) continue;
					let i = Math.max(1, r.autoRefreshIntervalMin || 10) * 60 * 1e3, o = a[r.id]?.lastRefreshedAt || 0;
					if (!t?.forceAll && n - o < i - 1e4) continue;
					let s = X(r, d);
					if (s.length === 0) continue;
					let c = !1, l;
					for (let n of s) n.id !== void 0 && (!t?.forceAll && r.autoRefreshSkipActiveTab && n.active && f?.focused && f.id === n.windowId || (g.has(n.id) || (g.add(n.id), e.push(Y(n.id, 15e3).catch(() => {}))), l ||= n, c = !0));
					c && (await lr(r.id, n), !r.scheduleEnabled && l && (r.captureMode === "dom" || r.captureMode === "list") && _.push({
						rule: r,
						tab: l
					}));
				}
				e.length > 0 && (await Promise.allSettled(e), await new Promise((e) => setTimeout(e, 3e3)));
			})(), 25e3, "巡检刷新阶段");
		} catch (e) {
			u = e instanceof Error ? e.message : String(e);
		}
		for (let { rule: e, tab: t } of _) if (t.id !== void 0) try {
			let n = await Z(t.id, {
				type: "SENTINEL_EXTRACT_RULE",
				rule: e
			}, {
				timeoutMs: 8e3,
				retryInject: !0
			});
			n?.ok && n.snapshot && n.snapshot.matchedCount > 0 && await q(n.snapshot, t, !1);
		} catch {}
		let v = g.size > 0 ? await F() : a;
		for (let e of i) if (e.enabled && e.scheduleEnabled) {
			if (e.respectQuietHours && h) c++;
			else if ((t?.forceAll || vt(e, v[e.id], Date.now())) && !Jn.has(e.id)) {
				s++;
				try {
					let n = (e.drilldownProfiles?.length || 0) > 0 ? 95e3 : 45e3, r = await M(fr(e, !!t?.forceAll), n, `规则「${e.name}」巡检`);
					(r.status === "error" || r.status === "empty") && (l++, u = `${e.name}：${r.summary}`);
				} catch (t) {
					l++;
					let n = t instanceof Error ? t.message : String(t);
					u = `${e.name}：${n}`, await I(e.id, {
						lastCheckedAt: Date.now(),
						lastStatus: "error",
						lastError: n
					}).catch(() => {});
				}
			}
		}
		return {
			checkedRules: s,
			skippedQuietRules: c,
			errorRules: l
		};
	} catch (e) {
		return u = e instanceof Error ? e.message : String(e), {
			checkedRules: s,
			skippedQuietRules: c,
			errorRules: l
		};
	} finally {
		Q === o && (Q = 0);
		let e = await chrome.alarms.get(z).catch(() => void 0);
		await en({
			lastCompletedAt: Date.now(),
			inProgressSince: void 0,
			lastCheckedRules: s,
			lastSkippedQuietRules: c,
			lastErrorRules: l,
			lastErrorMessage: u || void 0,
			...e?.scheduledTime ? { nextAlarmAt: e.scheduledTime } : {}
		}).catch(() => {});
	}
}
function gr() {
	let e = Date.now();
	e - mr < 3e4 || (mr = e, (async () => {
		let [e, t] = await Promise.all([P(), $t()]), n = e.some((e) => e.enabled && (e.scheduleEnabled || e.autoRefreshEnabled));
		await V(), bt(t, Date.now(), n) && await hr("watchdog");
	})());
}
chrome.alarms.onAlarm.addListener((e) => {
	e.name === bn ? B.ensureConnected({ force: !0 }) : e.name === z && (B.ensureConnected(), hr("alarm"));
}), chrome.windows.onFocusChanged.addListener((e) => {
	e !== chrome.windows.WINDOW_ID_NONE && (B.ensureConnected(), gr());
}), chrome.tabs.onActivated.addListener(() => {
	B.ensureConnected(), gr();
});
async function _r(e) {
	let t = await N(), n = e.pageUrl || e.tab?.url || "", r = e.pageTitle || e.tab?.title || n, i = [e.note?.trim(), e.text.trim()].filter(Boolean).join("\n\n"), a = e.includeScreenshot ? await Nn(e.tab?.windowId) : "", o = { dynamic_island: {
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
	let s = (await k(t, {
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
	return await nn({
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
		if (e.menuItemId === En) {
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
		let r = e.menuItemId === wn ? "todo" : e.menuItemId === Tn ? "im" : "agent";
		try {
			let i = await _r({
				tab: t,
				destination: r,
				text: n,
				includeScreenshot: r !== "todo",
				pageUrl: e.pageUrl || t?.url || "",
				pageTitle: t?.title || e.pageUrl || ""
			});
			await H(t?.id, i.ok ? `星序哨兵：${i.detail}` : `发送失败：${i.detail}`, !i.ok);
		} catch (e) {
			let n = e instanceof Error ? e.message : String(e);
			await H(t?.id, `星序哨兵发送失败：${n}`, !0);
		}
	})();
});
var vr = 11;
async function $(e) {
	try {
		let t = await chrome.tabs.sendMessage(e, { type: "SENTINEL_PING" }, { frameId: 0 });
		if (t?.ok && (t.version || 0) >= vr) return;
	} catch {}
	await chrome.scripting.executeScript({
		target: {
			tabId: e,
			allFrames: !0
		},
		files: ["content/content.js"]
	});
}
async function yr(e, t, n) {
	let r = await N(), i = ye(e, t), a = e.agentMode || (e.bot ? "bot" : e.sessionKey ? "existing" : "new_session"), o = e.sessionKey || r.defaultClipSessionKey, s = e.agentId || r.defaultClipAgentId, c = e.bot || r.defaultClipBot, l = (await k(r, {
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
	return await nn({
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
	}), await H(n, u ? `星序采集：${d}` : `投递失败：${d}`, !u), {
		ok: u,
		detail: d
	};
}
async function br(e, t, n) {
	if (!n.serverUrl?.trim() || !n.pairingToken?.trim()) return null;
	try {
		let r = (await chrome.tabs.sendMessage(e, { type: "SENTINEL_SNIFF_PAGE" }))?.sniff;
		if (!r) return null;
		let i = ((await re(n, {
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
async function xr(e, t, n, r) {
	let i = t.detailEnrich;
	if (!i?.enabled || i.mode !== "click_row") return n;
	let a = !(!i.autoExtractBody && i.fields && i.fields.length !== 0), o = Math.max(250, Math.min(8e3, i.delayMs || 700)), s = n.map((e) => ({ ...e }));
	for (let n = 0; n < s.length && !(r.drilled >= r.maxDetails || await R()); n++) {
		await L({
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
		let c = await chrome.tabs.get(e).catch(() => null), l, u = (t) => {
			l === void 0 && Ie(t, {
				targetTabId: e,
				targetWindowId: c?.windowId,
				targetTabIndex: c?.index,
				hasPendingManagedCreate: Kn > 0
			}) && (l = t.id);
		};
		chrome.tabs.onCreated.addListener(u);
		let d, f = !1;
		try {
			await $(e), d = await chrome.tabs.sendMessage(e, {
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
			f = !0;
		} finally {
			l === void 0 && d?.ok !== !1 && d?.outcome === "none" && await new Promise((e) => setTimeout(e, 450)), chrome.tabs.onCreated.removeListener(u);
		}
		d?.ok === !1 && (l = void 0);
		try {
			if (d?.outcome === "modal" && d.values) {
				for (let [e, t] of Object.entries(d.values)) t && (s[n][e] = t);
				r.drilled++;
			} else if (l !== void 0) try {
				await ar(l, 14e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1200)), await $(l);
				let e = await chrome.tabs.sendMessage(l, {
					type: "SENTINEL_EXTRACT_DETAIL_FIELDS",
					fields: i.fields || [],
					autoExtractBody: a
				});
				if (e?.ok && e.values) for (let [t, r] of Object.entries(e.values)) r && (s[n][t] = r);
				e?.url && !s[n].详情链接 && (s[n].详情链接 = e.url), r.drilled++;
			} finally {
				await chrome.tabs.remove(l).catch(() => {}), await chrome.tabs.update(e, { active: !0 }).catch(() => {});
			}
			else if (d?.outcome === "navigated" || f) try {
				f && await ar(e, 14e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1100)), await $(e);
				let t = await chrome.tabs.sendMessage(e, {
					type: "SENTINEL_EXTRACT_DETAIL_FIELDS",
					fields: i.fields || [],
					autoExtractBody: a
				});
				if (t?.ok && t.values) for (let [e, r] of Object.entries(t.values)) r && (s[n][e] = r);
				t?.url && !s[n].详情链接 && (s[n].详情链接 = t.url), r.drilled++;
			} finally {
				await chrome.tabs.goBack(e).catch(() => {}), await new Promise((e) => setTimeout(e, 1200)), await $(e).catch(() => {});
			}
		} catch {}
		await new Promise((e) => setTimeout(e, o));
	}
	return s;
}
async function Sr(e, t, n, r, i) {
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
		await L({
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
				if (await R()) return;
				let t = u[e++], n = d[t][s];
				try {
					let e = await fetch(n, {
						method: "GET",
						credentials: "include"
					});
					if (e.ok) {
						let r = await Fn(await e.text(), n, a.fields || [], o);
						for (let [e, n] of Object.entries(r)) n && (d[t][e] = n);
					}
				} catch {}
				f++, await p(), await new Promise((e) => setTimeout(e, l));
			}
		};
		return await Promise.all(Array.from({ length: Math.min(2, u.length) }, () => t())), d;
	}
	for (let e of u) {
		if (await R()) break;
		let t = d[e][s], n;
		try {
			if (n = (await K({
				url: t,
				active: !1
			})).id, n !== void 0) {
				await ar(n, 14e3), await new Promise((e) => setTimeout(e, 1200)), await $(n);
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
async function Cr(e, n, r) {
	let o;
	if (r?.targetTabId !== void 0 && (o = await chrome.tabs.get(r.targetTabId).catch(() => void 0)), o || ([o] = await chrome.tabs.query({
		active: !0,
		lastFocusedWindow: !0
	})), !o?.id || !o.url || !/^https?:\/\//i.test(o.url)) return await L({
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
	await pn(!1);
	let f = l ? [...l.rows] : [], p = l ? l.currentPage : 0, m = l ? Math.max(1, l.currentPage + 1) : 1, h = !1, g = l?.pageUrl || o.url || "", _ = l?.pageTitle || o.title || g, v = 0, y = e;
	await L({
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
		await fn({
			taskId: y.id,
			taskName: y.name,
			tabId: s,
			pageUrl: g,
			pageTitle: _,
			currentPage: e,
			maxPages: u,
			columns: fe(f, y.fields),
			rows: f,
			seenFingerprints: [],
			updatedAt: (/* @__PURE__ */ new Date()).toISOString()
		});
	};
	try {
		let e = await N();
		if (y.paginationMode === "api_replay") {
			let e = y.apiReplay;
			if (!e?.urlTemplate?.trim()) throw Error("请先在 API 协议直采设置中选择已录制的接口或填写接口 URL");
			await $(s);
			let n = Math.max(120, Math.min(5e3, y.waitMs || 350));
			for (let r = m; r <= u; r++) {
				if (await R()) {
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
						h = !0, await H(s, `API 返回 HTTP ${o.status}，登录态可能过期，已保存断点`, !0);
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
				let m = i(l, e.arrayPath, e.fieldMap || []), { merged: g, addedCount: _ } = de(f, m, y.dedupeByRow !== !1, d);
				if (f = g, p = r, await b(r), await L({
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
				if (await R()) {
					h = !0;
					break;
				}
				let t = n[e];
				if (t.id !== void 0) try {
					await $(t.id), y.preScrollPage && await chrome.tabs.sendMessage(t.id, { type: "SENTINEL_SCRAPE_PRESCROLL" }).catch(() => {});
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
					})), { merged: a, addedCount: o } = de(f, i, y.dedupeByRow !== !1, d);
					f = a, p = e + 1, await b(p), await L({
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
			await $(s);
			let t = {
				drilled: 0,
				maxDetails: Math.max(1, Math.min(200, y.detailEnrich?.maxDetails || 20)),
				startedAt: c,
				page: 1,
				maxPages: u,
				totalSoFar: f.length
			};
			for (let n = m; n <= u; n++) {
				if (await R()) {
					h = !0;
					break;
				}
				y.preScrollPage && (await L({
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
					await L({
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
					let t = await br(s, y, e);
					if (t) {
						y = {
							...y,
							itemSelector: t
						};
						let e = await chrome.tabs.sendMessage(s, {
							type: "SENTINEL_SCRAPE_EXTRACT_PAGE",
							task: y
						});
						e?.ok && (e.rows?.length || 0) > 0 && (r = e, await cn(y).catch(() => {}), await H(s, `AI 已自动自愈选择器并恢复提取（命中 ${e.rows.length} 条）`));
					}
				}
				if (!r?.ok) throw Error(`第 ${n} 页提取失败（请确认选择器有效并保持页面打开）`);
				if (r.challengeDetected) {
					h = !0, await b(p), await H(s, `${r.challengeDetected}（已保存断点，完成验证后可一键继续）`, !0);
					break;
				}
				p = n, g = r.pageUrl || g, _ = r.pageTitle || _;
				let i = r.rows || [];
				y.detailEnrich?.enabled && y.detailEnrich.mode === "click_row" && i.length > 0 && t.drilled < t.maxDetails && (t.page = n, t.totalSoFar = f.length, i = await xr(s, y, i, t), await R() && (h = !0));
				let { merged: a, addedCount: o } = de(f, i, y.dedupeByRow !== !1, d);
				if (f = a, await b(n), await L({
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
				if (await R()) {
					h = !0;
					break;
				}
				if (y.humanDelayJitter) {
					let e = 450 + Math.floor(Math.random() * 1250);
					await new Promise((t) => setTimeout(t, e));
				}
				await L({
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
						await ar(s, 16e3), await new Promise((e) => setTimeout(e, Math.max(800, y.waitMs || 1500))), await $(s);
					} catch {
						break;
					}
				}
			}
		}
		!h && y.detailEnrich?.enabled && f.length > 0 && (f = await Sr(y, f, c, p, u));
		let r = [...e.globalRedactPatterns || [], ...y.redactPatterns || []], l = pe(f, r), x = fe(l, y.fields), S = {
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
		await un(S), h ? f.length > 0 && await b(p) : await fn(null);
		let C = h ? `已暂停并保存断点：共保留 ${p} 页 / ${l.length} 条数据` : `采集完成：共 ${p} 页 / ${l.length} 条数据`;
		if (n && l.length > 0) try {
			let e = await yr(y, S, s);
			C = e.ok ? `${C} · ${e.detail}` : `${C}（投递失败：${e.detail}）`;
		} catch (e) {
			C = `${C}（投递失败：${e instanceof Error ? e.message : String(e)}）`;
		}
		else await H(s, C);
		return await L({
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
		return f.length > 0 && await b(p), await L({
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
		}), await H(s, `采集失败：${t}`, !0), null;
	}
}
var wr = !1;
async function Tr() {
	return (await chrome.tabs.query({})).filter((e) => e.id !== void 0 && e.url && /^https?:\/\//i.test(e.url)).slice(0, 30).map((e) => ({
		id: e.id,
		title: (e.title || e.url || "").slice(0, 120),
		url: e.url || "",
		active: !!e.active
	}));
}
async function Er(e) {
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
async function Dr(e, t, n, r, i, a) {
	let o = X(e, r)[0], s;
	if (o?.id !== void 0) o.discarded && (await Y(o.id, 14e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1200)), o = await chrome.tabs.get(o.id).catch(() => o) || o);
	else if (e.targetUrl && U(e.targetUrl)) {
		let t = await K({
			url: e.targetUrl,
			active: !1
		});
		t.id !== void 0 && (s = t.id, o = await W(t.id, 16e3) || t);
	}
	if (!o?.id) return {
		ok: !1,
		error_code: "target_tab_not_found",
		error: "未找到已打开的门户标签页，且规则未配置可用的目标 URL"
	};
	let c = o.id, l = await chrome.tabs.get(c).catch(() => o), u = l?.url || e.targetUrl || "";
	if (pt(e.targetUrl || "", u, l?.title || "", "", i)) return {
		ok: !1,
		error_code: "auth_expired",
		error: be,
		page_url: u,
		tempPortalTabId: s
	};
	let d = (n || "").trim();
	if (!d) return {
		ok: !1,
		error_code: "drilldown_failed",
		error: "缺少待办条目标题，无法在门户页自动定位下钻",
		page_url: u,
		tempPortalTabId: s
	};
	let f = await chrome.tabs.get(c).catch(() => null), p, m = null, h = new Promise((e) => {
		m = e;
	}), g = (e) => {
		p === void 0 && Ie(e, {
			targetTabId: c,
			targetWindowId: f?.windowId,
			targetTabIndex: f?.index,
			hasPendingManagedCreate: Kn > 0
		}) && (p = e.id, m?.(e.id));
	};
	chrome.tabs.onCreated.addListener(g);
	let _, v = !1;
	try {
		let e = await Un(c, {
			itemSelector: "",
			rowIndex: -1,
			matchText: d,
			clickTargetSelector: t?.clickTargetSelector || "",
			fields: [],
			autoExtractBody: !1,
			stayOpen: !0,
			waitMs: 3e3,
			waitForSelectorMs: s === void 0 ? 2e3 : 4500
		});
		_ = e.clickRes, v = e.channelClosedForNav;
	} finally {
		p === void 0 && !v && _?.ok !== !1 && _?.outcome === "none" && await Promise.race([h, new Promise((e) => setTimeout(e, 2500))]), chrome.tabs.onCreated.removeListener(g);
	}
	if (_?.ok === !1 && (p = void 0), p !== void 0) {
		a?.("opening_detail", "正在打开详情页并等待加载…");
		let e = await W(p, 16e3);
		return {
			ok: !0,
			targetTabId: p,
			targetTabWindowId: e?.windowId,
			createdTempTab: !0,
			tempPortalTabId: s,
			openedModal: !1,
			navigatedBack: !1
		};
	}
	return _?.outcome === "modal" ? (a?.("opening_detail", "正在打开详情页并等待加载…"), {
		ok: !0,
		targetTabId: c,
		targetTabWindowId: l?.windowId,
		createdTempTab: s !== void 0,
		openedModal: !0,
		navigatedBack: !1
	}) : _?.outcome === "navigated" || v ? (a?.("opening_detail", "正在打开详情页并等待加载…"), {
		ok: !0,
		targetTabId: c,
		targetTabWindowId: (await W(c, 16e3))?.windowId ?? l?.windowId,
		createdTempTab: s !== void 0,
		openedModal: !1,
		navigatedBack: s === void 0
	}) : {
		ok: !1,
		error_code: "drilldown_failed",
		error: _?.error || `未能在门户页通过标题「${d.slice(0, 36)}」打开对应详情页（条目可能已处理或不在当前页）`,
		page_url: u,
		tempPortalTabId: s
	};
}
async function Or(e, t, n, r, i, a, o, s, c) {
	c?.("verifying_page", "正在校验登录态与页面操作按钮…");
	let l = await chrome.tabs.get(e).catch(() => null);
	if (!l) return {
		curUrl: s || "",
		authExpired: !1,
		execRes: {
			ok: !1,
			error_code: "target_tab_not_found",
			page_url: s || "",
			error: "目标详情页标签页已关闭"
		}
	};
	let u = l.url || s || "";
	if (pt(t, u, l.title || "", "", n)) return {
		curUrl: u,
		authExpired: !0
	};
	let d = () => ({
		ok: !0,
		detail: `已完成「${r.label || "操作"}」（目标详情页提交后已自动关闭）`,
		page_url: u
	}), f = !1, p = !1, m = (t) => {
		t === e && f && (p = !0);
	};
	chrome.tabs.onRemoved.addListener(m);
	try {
		c?.("executing_action", `正在执行「${r.label || "操作"}」…`);
		let l = await Wn(e, {
			requestedUrl: t,
			authRedirectPatterns: n,
			action: r,
			userInput: i,
			itemId: a,
			itemTitle: o,
			detailUrl: s
		}, () => {
			f = !0;
		});
		return !l && f && (p || !await chrome.tabs.get(e).catch(() => null)) ? {
			curUrl: u,
			authExpired: !1,
			execRes: d()
		} : {
			curUrl: u,
			authExpired: !1,
			execRes: l
		};
	} catch (t) {
		let n = t instanceof Error ? t.message : String(t), r = p || /no tab with id|message channel closed|message port closed|receiving end does not exist|tab was closed|could not establish connection/i.test(n);
		if (f && r) {
			p || await new Promise((e) => setTimeout(e, 150));
			let t = p ? null : await chrome.tabs.get(e).catch(() => null);
			if (p || !t) return {
				curUrl: u,
				authExpired: !1,
				execRes: d()
			};
		}
		throw t;
	} finally {
		chrome.tabs.onRemoved.removeListener(m);
	}
}
async function kr(e, t, n) {
	let r = (e, t) => {
		try {
			n?.reportProgress?.(e, t);
		} catch {}
	}, i = async (r) => {
		n?.sendResult ? await n.sendResult(r) : await se(e, t.id, r);
	};
	try {
		if (t.action === "list_tabs") {
			await i({
				ok: !0,
				data: { tabs: await Tr() }
			});
			return;
		}
		if (t.action === "sniff_page") {
			let e = await Er(t.payload?.tab_id);
			if (!e?.id) {
				await i({
					ok: !1,
					error: "未找到可嗅探的 http/https 标签页"
				});
				return;
			}
			await $(e.id);
			let n = await chrome.tabs.sendMessage(e.id, { type: "SENTINEL_SNIFF_PAGE" });
			if (!n?.ok || !n.sniff) {
				await i({
					ok: !1,
					error: n?.error || "页面嗅探失败"
				});
				return;
			}
			await i({
				ok: !0,
				data: {
					tab_id: e.id,
					page_url: n.sniff.pageUrl,
					page_title: n.sniff.pageTitle,
					candidates: n.sniff.candidates,
					next_page_candidates: n.sniff.nextPageCandidates,
					recorded_apis: n.sniff.recordedApis.map((e) => ({
						url: e.url,
						method: e.method,
						array_paths: e.arrayPaths
					}))
				}
			});
			return;
		}
		if (t.action === "run_scrape") {
			let n = await Er(t.payload?.tab_id);
			if (!n?.id || !n.url) {
				await i({
					ok: !1,
					error: "未找到可采集的 http/https 标签页"
				});
				return;
			}
			await $(n.id);
			let r = (await chrome.tabs.sendMessage(n.id, { type: "SENTINEL_SNIFF_PAGE" }))?.sniff;
			if (!r) {
				await i({
					ok: !1,
					error: "无法嗅探目标页面结构"
				});
				return;
			}
			let a = String(t.payload?.goal || "提取页面列表结构化数据").trim(), o = await ne(e, {
				goal: a,
				mode: "scrape",
				sniff: r
			}), s = ce({
				urlPattern: n.url.split("#")[0],
				name: o.task_name || o.name || n.title || "远程采集"
			});
			s.itemSelector = o.item_selector, s.fields = (o.fields || []).map((e, t) => ({
				id: `rf_${t}_${Date.now().toString(36)}`,
				name: e.name,
				selector: e.selector,
				extractType: e.extract_type || "text"
			})), o.detail_enrich?.enabled && (s.detailEnrich = {
				enabled: !0,
				mode: o.detail_enrich.mode || (o.detail_enrich.link_column ? "tab" : "click_row"),
				linkColumn: o.detail_enrich.link_column || "",
				clickTargetSelector: o.detail_enrich.click_target_selector || "",
				autoExtractBody: o.detail_enrich.auto_extract_body !== !1,
				maxDetails: o.detail_enrich.max_details || 20,
				delayMs: o.detail_enrich.delay_ms || 650,
				fields: (o.detail_enrich.fields || []).map((e, t) => ({
					id: `rdf_${t}_${Date.now().toString(36)}`,
					name: e.name,
					selector: e.selector,
					extractType: e.extract_type || "text"
				}))
			}), s.paginationMode = o.pagination_mode || "none", s.nextPageSelector = o.next_page_selector || "";
			let c = Number(t.payload?.max_pages), l = Number(t.payload?.max_items);
			s.maxPages = Number.isFinite(c) && c > 0 ? Math.min(50, c) : o.max_pages || 5, s.maxItems = Number.isFinite(l) && l > 0 ? Math.min(5e3, l) : 200, await chrome.tabs.sendMessage(n.id, {
				type: "SENTINEL_PREVIEW_HIGHLIGHT",
				itemSelector: s.itemSelector,
				nextSelector: s.nextPageSelector,
				message: `星序 Agent 正在远程采集：${s.name}`
			}).catch(() => {});
			let u = await Cr(s, !1, { targetTabId: n.id });
			if (!u) {
				await i({
					ok: !1,
					error: "远程采集未返回结果"
				});
				return;
			}
			let d = u.rows, f = u.columns, p = "";
			if (t.payload?.auto_clean && d.length > 0) try {
				let t = await ie(e, {
					columns: f,
					rows: d.slice(0, 150),
					goal: a
				});
				t.rows?.length && (d = t.rows, f = [...f, ...t.added_columns || []], p = t.summary || "");
			} catch {}
			let m = 0, h = [];
			if (t.payload?.track_price && d.length > 0) try {
				let t = await ae(e, {
					sourceRule: s.name,
					pageUrl: u.pageUrl,
					rows: d.slice(0, 200)
				});
				m = t.ingested, h = t.alerts || [];
			} catch {}
			await i({
				ok: !0,
				data: {
					task_name: s.name,
					plan_explanation: o.explanation,
					page_url: u.pageUrl,
					page_title: u.pageTitle,
					pages_scraped: u.pagesScraped,
					row_count: d.length,
					columns: f,
					rows: d.slice(0, 150),
					cleaned_summary: p || void 0,
					series_ingested: m || void 0,
					series_alerts: h.length > 0 ? h : void 0
				}
			});
			return;
		}
		if (t.action === "execute_action") {
			let e = dt(t.payload);
			if (!e.ok) {
				await i({
					ok: !1,
					data: { error_code: e.error_code },
					error: e.error
				});
				return;
			}
			let { payload: n, effectiveInput: a } = e, o = await P(), s = n.rule_id ? o.find((e) => e.id === n.rule_id) : void 0, c = s?.drilldownProfiles?.find((e) => e.id === n.subtype_id) || s?.drilldownProfiles?.[0], l = n.auth_redirect_patterns || s?.authRedirectPatterns || "login,signin,sso,cas/login,oauth,authorize,auth/login,passport", u = (n.detail_url || "").trim(), d = (n.item_title || "").trim(), f = await chrome.tabs.query({}), p = U(u) && !j(u, s), m = async (e, t, a, o) => {
				r("capturing_receipt", "操作已触发，正在确认结果与截取回执…"), await new Promise((e) => setTimeout(e, 1e3));
				let s = await chrome.tabs.get(e).catch(() => null), c = "";
				s?.active && (c = await Nn(s.windowId ?? t)), await i({
					ok: !0,
					data: {
						detail: a.detail || `已完成「${n.action.label || "操作"}」`,
						page_url: s?.url || a.page_url || o,
						...c ? { screenshot_base64: c } : {}
					}
				});
			}, h = async (e, t) => {
				await i({
					ok: !1,
					data: {
						error_code: e?.error_code || "execution_error",
						...e?.missing_selector ? { missing_selector: e.missing_selector } : {},
						...e?.status ? { status: e.status } : {},
						...e?.response_snippet ? { response_snippet: e.response_snippet } : {},
						page_url: e?.page_url || t
					},
					error: e?.error || "页面操作执行失败"
				});
			}, g = !p;
			if (p) {
				r("opening_detail", "正在打开详情页并等待加载…");
				let e, t, o = !1;
				try {
					let c = u.replace(/\/+$/, ""), p = f.find((e) => e.id === void 0 || !e.url ? !1 : e.url === u || e.url.replace(/\/+$/, "") === c);
					if (p?.id !== void 0) e = p.id, t = p.windowId, p.discarded && (await Y(e, 14e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1200)));
					else {
						let n = await K({
							url: u,
							active: !1
						});
						e = n.id, t = n.windowId, o = !0, e !== void 0 && await W(e, 16e3);
					}
					if (e === void 0) {
						await i({
							ok: !1,
							data: { error_code: "target_tab_not_found" },
							error: "无法打开目标详情页标签页"
						});
						return;
					}
					let _ = await Or(e, u, l, n.action, a, n.item_id, d || void 0, u, r);
					if (_.authExpired) {
						await i({
							ok: !1,
							data: {
								error_code: "auth_expired",
								page_url: _.curUrl
							},
							error: be
						});
						return;
					}
					if (_.execRes?.ok) {
						await m(e, t, _.execRes, _.curUrl);
						return;
					}
					if (_.execRes?.error_code === "selector_not_found" && s && d) g = !0;
					else {
						await h(_.execRes, _.curUrl);
						return;
					}
				} finally {
					o && e !== void 0 && await chrome.tabs.remove(e).catch(() => {});
				}
			}
			if (g && s && d) {
				r("locating_portal", "正在门户页面定位条目…");
				let e;
				try {
					if (e = await Dr(s, c, d, f, l, r), !e.ok) {
						await i({
							ok: !1,
							data: {
								error_code: e.error_code,
								...e.page_url ? { page_url: e.page_url } : {}
							},
							error: e.error
						});
						return;
					}
					let t = await Or(e.targetTabId, "", l, n.action, a, n.item_id, d, u, r);
					if (t.authExpired) {
						await i({
							ok: !1,
							data: {
								error_code: "auth_expired",
								page_url: t.curUrl
							},
							error: be
						});
						return;
					}
					if (!t.execRes?.ok) {
						await h(t.execRes, t.curUrl);
						return;
					}
					await m(e.targetTabId, e.targetTabWindowId, t.execRes, t.curUrl);
					return;
				} finally {
					e?.ok ? (e.createdTempTab ? await chrome.tabs.remove(e.targetTabId).catch(() => {}) : e.navigatedBack && await chrome.tabs.goBack(e.targetTabId).catch(() => {}), e.tempPortalTabId !== void 0 && e.tempPortalTabId !== e.targetTabId && await chrome.tabs.remove(e.tempPortalTabId).catch(() => {})) : e?.tempPortalTabId !== void 0 && await chrome.tabs.remove(e.tempPortalTabId).catch(() => {});
				}
			}
			r("locating_portal", "正在门户页面定位条目…");
			let _, v, y = !1, b = u || s?.targetUrl || s?.urlPattern || "";
			try {
				let e = s ? X(s, f)[0] : void 0;
				if (e?.id !== void 0) _ = e.id, v = e.windowId, e.discarded && (await Y(_, 14e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1200)));
				else if (s?.targetUrl && U(s.targetUrl)) {
					r("opening_detail", "正在打开详情页并等待加载…");
					let e = await K({
						url: s.targetUrl,
						active: !1
					});
					_ = e.id, v = e.windowId, y = !0, _ !== void 0 && await W(_, 16e3);
				}
				if (_ === void 0) {
					await i({
						ok: !1,
						data: { error_code: "target_tab_not_found" },
						error: "未找到目标详情页或匹配的已打开规则标签页"
					});
					return;
				}
				let t = await Or(_, b, l, n.action, a, n.item_id, d || void 0, u, r);
				if (t.authExpired) {
					await i({
						ok: !1,
						data: {
							error_code: "auth_expired",
							page_url: t.curUrl
						},
						error: be
					});
					return;
				}
				if (!t.execRes?.ok) {
					await h(t.execRes, t.curUrl);
					return;
				}
				await m(_, v, t.execRes, t.curUrl);
			} finally {
				y && _ !== void 0 && await chrome.tabs.remove(_).catch(() => {});
			}
			return;
		}
		if (t.action === "refresh_detail") {
			let e = t.payload || {}, n = String(e.rule_id || "").trim(), o = String(e.subtype_id || "").trim(), c = String(e.item_id || "").trim(), l = String(e.item_title || "").trim(), u = String(e.detail_url || "").trim(), d = await P();
			await Zn(((n ? d.find((e) => e.id === n) : void 0) || (u ? d.find((e) => e.urlPattern && a(u, e.urlPattern)) : void 0))?.id || n, async () => {
				let [t, d, f, p] = await Promise.all([
					P(),
					F(),
					N(),
					chrome.tabs.query({})
				]), m = (n ? t.find((e) => e.id === n) : void 0) || (u ? t.find((e) => e.urlPattern && a(u, e.urlPattern)) : void 0), h = m ? d[m.id] : void 0, g = "";
				if (h?.lastItemMeta) {
					for (let [e, t] of Object.entries(h.lastItemMeta)) if (c && t.itemId === c || l && (t.title === l || e === l)) {
						g = e, (!U(u) || m && j(u, m)) && t.detailUrl && A(t.detailUrl, m) && (u = t.detailUrl);
						break;
					}
				}
				m && j(u, m) && (u = "");
				let _ = m?.captureMode === "list" || m?.captureMode === "xhr", v = h?.lastCheckedAt ? Date.now() - h.lastCheckedAt : 1e400, y = !!h && v < 9e5 && h?.emptySinceAt === void 0 && h?.lastStatus !== "auth_expired" && h?.lastStatus !== "error" && h?.lastStatus !== "skipped";
				if (_ && y && !g && (c || l)) {
					let e = l.toLowerCase();
					if (!(h?.lastItems || []).some((t) => {
						let n = (t || "").trim().toLowerCase();
						return !!(n && e && (n.includes(e) || e.includes(n)));
					})) {
						await i({
							ok: !1,
							data: { error_code: "item_not_found" },
							error: "源站待办列表中已不存在该条目，已自动销项"
						});
						return;
					}
				}
				let b = o && m?.drilldownProfiles ? m.drilldownProfiles.find((e) => e.id === o) : void 0, x = !b && m?.drilldownProfiles?.length ? Je(m.drilldownProfiles, {
					itemText: l || g,
					title: l,
					detailUrl: u,
					pageUrl: m.targetUrl || m.urlPattern || u
				})?.profile : void 0, S = b || x || m?.drilldownProfiles?.[0] || Te({
					name: "实时详情刷新",
					detailMode: U(u) ? "tab" : "click_row",
					autoExtractBody: !0
				}), C = m || Ct({
					id: n || "adhoc_refresh",
					name: "实时详情刷新",
					urlPattern: u,
					targetUrl: u,
					selector: "body",
					detectAuthExpiry: !0,
					authRedirectPatterns: String(e.auth_redirect_patterns || "login,signin,sso,cas/login,oauth,authorize,auth/login,passport"),
					drilldownProfiles: [S]
				});
				r("opening_detail", "正在重新抓取最新详情页字段…");
				let w = m ? X(m, p)[0] : void 0, T;
				if ((S.detailMode === "click_row" || !A(u, m)) && m && !w && m.targetUrl && U(m.targetUrl)) {
					r("locating_portal", "正在后台打开门户列表定位条目…");
					let e = await K({
						url: m.targetUrl,
						active: !1
					});
					T = e.id, T !== void 0 && (w = await W(T, 15e3) || e);
				}
				try {
					let e = l || g ? {
						text: g || l,
						title: l || g,
						...A(u, m) ? { detailUrl: u } : {},
						fields: {}
					} : void 0, t = await Qn(C, S, u, e, w, l || g), n = [...f.globalRedactPatterns || [], ...C.redactPatterns || []], r = {};
					for (let [e, i] of Object.entries(t.detailFields || {})) {
						let t = s(i, n);
						t && (r[e] = t);
					}
					let a = s(t.detailBody || "", n), o = A(t.detailUrl, m) ? t.detailUrl : A(u, m) ? u : "", c = Object.keys(r).length > 0 || a.length > 0;
					if (!c && t.diagnostic) {
						let e = /登录|auth|sso/i.test(t.diagnostic);
						await i({
							ok: !1,
							data: {
								error_code: e ? "auth_expired" : "detail_extract_failed",
								detail_url: o
							},
							error: t.diagnostic
						});
						return;
					}
					let d = (/* @__PURE__ */ new Date()).toISOString();
					if (m && g && h?.lastItemMeta?.[g]) {
						let e = Ee(r, a), t = Ne(r), n = De(S.refreshIntervalMin) * 6e4, i = Date.now(), s = h.lastItemMeta[g], l = A(s.detailUrl, m) ? s.detailUrl : void 0, u = {
							...h.lastItemMeta,
							[g]: {
								...s,
								detailUrl: A(o, m) ? o : l,
								...e ? { detailHash: e } : {},
								...c ? {
									detailFieldCount: t.length,
									detailFieldKeys: t,
									detailBodyLen: a.length,
									detailRefreshedAt: i,
									detailRetryAfter: i + n,
									detailDiagnostic: void 0
								} : { detailRetryAfter: i + Me(S.refreshIntervalMin, !0) }
							}
						};
						await I(m.id, { lastItemMeta: u }).catch(() => {});
					}
					await i({
						ok: !0,
						data: {
							detail_url: o,
							detail_fields: r,
							detail_body: a,
							...t.screenshotBase64 ? { screenshot_base64: t.screenshotBase64 } : {},
							subtype_id: S.id,
							subtype_name: S.name,
							refreshed_at: d
						}
					});
				} finally {
					T !== void 0 && await chrome.tabs.remove(T).catch(() => {});
				}
			});
			return;
		}
		await i({
			ok: !1,
			error: `未知远程指令: ${t.action}`
		});
	} catch (e) {
		await i({
			ok: !1,
			error: e instanceof Error ? e.message : String(e)
		}).catch(() => {});
	}
}
async function Ar() {
	if (!(wr || B.isConnected() || B.isAuthPaused())) {
		wr = !0;
		try {
			let e = 0;
			for (let t = 0; t < 10 && !(B.isConnected() || B.isAuthPaused()); t++) {
				let t = await N();
				if (!t.serverUrl?.trim() || !t.pairingToken?.trim()) break;
				try {
					let n = await oe(t, await Tr(), 14);
					if (e = 0, n.commands && n.commands.length > 0) for (let e of n.commands) {
						if (e.expires_at) {
							let t = Date.parse(e.expires_at);
							if (Number.isFinite(t) && Date.now() > t) continue;
						}
						kr(t, e);
					}
				} catch {
					if (e += 1, e >= 4) break;
					await new Promise((t) => setTimeout(t, Math.min(8e3, 1200 * e)));
				}
			}
		} finally {
			wr = !1;
		}
	}
}
chrome.tabs.onUpdated.addListener((e, t, n) => {
	t.status === "complete" && n.url && /^https?:\/\//i.test(n.url) && (B.ensureConnected(), n.autoDiscardable !== !1 && (async () => {
		(await P()).some((e) => e.enabled && X(e, [n]).length > 0) && await chrome.tabs.update(e, { autoDiscardable: !1 }).catch(() => {});
	})());
}), V(), On(), B.ensureConnected({ force: !0 }), zn(), chrome.runtime.onMessage.addListener((e, t, n) => {
	if (!e || typeof e != "object") return !1;
	if (e.type === "SENTINEL_SNAPSHOT") return (async () => {
		try {
			let r = e.payload, i = await q(r, t.tab, !1);
			r?.ruleId && r.source === "xhr" && rr(r.ruleId, i), n({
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
			t && r?.url && await Zt(t, {
				...(await F())[t] || { triggerCount: 0 },
				lastXhrRequest: r
			}), n({ ok: !0 });
		} catch (e) {
			n({
				ok: !1,
				error: e instanceof Error ? e.message : String(e)
			});
		}
	})(), !0;
	if (e.type === "SENTINEL_TEST_DRILLDOWN") return (async () => {
		try {
			let t = e.rule, r = String(e.profileId || "").trim();
			if (!t) {
				n({
					ok: !1,
					error: "缺少规则配置"
				});
				return;
			}
			let i = (t.drilldownProfiles || []).find((e) => e.id === r);
			if (!i) {
				n({
					ok: !1,
					error: "未找到对应的详情分型配置"
				});
				return;
			}
			let [a, o] = await Promise.all([chrome.tabs.query({}), F()]), s = X(t, a)[0], c = o[t.id], d = s?.url || t.targetUrl || t.urlPattern || "", f = [], p = [];
			if (t.captureMode === "xhr") {
				let e = c?.lastXhrRequest || null;
				if (s?.id !== void 0) try {
					let n = await Z(s.id, {
						type: "SENTINEL_GET_MATCHING_XHR",
						ruleId: t.id,
						xhrUrlPattern: t.xhrUrlPattern,
						xhrMethod: t.xhrMethod
					}, {
						timeoutMs: 5e3,
						retryInject: !0
					});
					n?.ok && n.request && (!e || n.request.capturedAt >= e.capturedAt) && (e = n.request);
				} catch {}
				if (e) {
					let n = "";
					if (s?.id !== void 0) try {
						let t = await Z(s.id, {
							type: "SENTINEL_API_REPLAY_FETCH",
							url: e.url,
							method: e.method || "GET",
							headers: e.headers || {},
							body: e.method && e.method !== "GET" ? e.body : void 0
						}, {
							timeoutMs: 1e4,
							retryInject: !0
						});
						t?.ok && t.text && (n = t.text);
					} catch {}
					if (!n) try {
						let t = (e.method || "GET").toUpperCase(), r = {
							method: t,
							credentials: "include",
							redirect: "follow",
							headers: e.headers || {}
						};
						t !== "GET" && t !== "HEAD" && e.body !== void 0 && (r.body = e.body);
						let i = await xt(e.url, r, 1e4);
						i.ok && (n = await i.text());
					} catch {}
					if (n && !y(n)) try {
						let e = l(JSON.parse(n), t.xhrJsonPath);
						p = u(e, t.xhrItemField).items, f = We(e, t.xhrItemField, d);
					} catch {}
				}
			} else if (s?.id !== void 0) try {
				let e = await Z(s.id, {
					type: "SENTINEL_EXTRACT_RULE",
					rule: t
				}, {
					timeoutMs: 6e3,
					retryInject: !0
				});
				e?.ok && e.snapshot && (p = e.snapshot.items || [], f = e.snapshot.itemRecords || []);
			} catch {}
			p.length === 0 && c?.lastItems && c.lastItems.length > 0 && (p = c.lastItems);
			let m, h = "", g;
			f.length > 0 ? (m = f.find((e) => !!Je([i], {
				itemText: e.text,
				title: e.title,
				detailUrl: e.detailUrl,
				fields: e.fields,
				pageUrl: d
			})) || f[0], h = m.text, g = c?.lastItemMeta?.[h]) : p.length > 0 && (h = p[0], g = c?.lastItemMeta?.[h]);
			let _ = (m?.title || g?.title || h).trim(), v = He({
				detailUrl: m?.detailUrl || g?.detailUrl,
				fields: m?.fields || {}
			}, i.linkField, d) || qe(i.detailUrlTemplate, {
				itemText: h,
				title: _,
				fields: m?.fields,
				pageUrl: d
			});
			if (!_ && !v) {
				n({
					ok: !1,
					error: "未获取到可测试的列表条目，请先打开目标门户页（必要时刷新页面或点击一次“立即检测”）后再试"
				});
				return;
			}
			let b = await Qn(t, i, v, m, s, h), x = b.detailUrl || v, S = Object.keys(b.detailFields || {}).length > 0 || !!(b.detailBody || "").trim() || U(x) && !b.diagnostic;
			n({
				ok: S,
				itemTitle: _,
				detailUrl: x,
				detailFields: b.detailFields || {},
				detailBody: b.detailBody || "",
				error: b.diagnostic || (S ? void 0 : "已触发下钻，但未提取到详情字段或正文（请核对详情页字段选择器、URL 模板或确保门户页保持打开）")
			});
		} catch (e) {
			n({
				ok: !1,
				error: e instanceof Error ? e.message : String(e)
			});
		}
	})(), !0;
	if (e.type === "SENTINEL_RUN_RULE_NOW") return (async () => {
		try {
			let t = (await P()).find((t) => t.id === e.ruleId);
			if (!t) {
				n({
					ok: !1,
					error: "未找到对应规则"
				});
				return;
			}
			n({
				ok: !0,
				...await fr(t, !0)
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
			n(await _r({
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
			await an(0), n({ ok: !0 });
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
		return t ? (Cr(t, r), n({
			ok: !0,
			started: !0
		}), !1) : (n({
			ok: !1,
			error: "采集任务配置缺失"
		}), !1);
	}
	if (e.type === "SENTINEL_STOP_SCRAPE") return (async () => {
		await pn(!0), n({ ok: !0 });
	})(), !0;
	if (e.type === "SENTINEL_RESUME_SCRAPE") return (async () => {
		try {
			let t = await dn();
			if (!t) {
				n({
					ok: !1,
					error: "当前没有可恢复的采集断点"
				});
				return;
			}
			let r = await on(), i = e.task || r.find((e) => e.id === t.taskId);
			if (!i) {
				n({
					ok: !1,
					error: "未找到断点对应的采集任务"
				});
				return;
			}
			Cr(i, !!e.autoDeliver, {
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
				await sr(t), n({ ok: !0 });
			} catch (e) {
				n({
					ok: !1,
					error: e instanceof Error ? e.message : String(e)
				});
			}
		})(), !0);
	}
	return e.type === "SENTINEL_PING_REMOTE_BRIDGE" ? (V(), B.ensureConnected({ force: !0 }), zn(), n({ ok: !0 }), !1) : e.type === "SENTINEL_GET_PATROL_HEALTH" ? ((async () => {
		try {
			let e = await V(), [t, r, i] = await Promise.all([
				$t(),
				N(),
				P()
			]), a = i.some((e) => e.enabled && (e.scheduleEnabled || e.autoRefreshEnabled));
			bt(t, Date.now(), a) && hr("watchdog"), n({
				ok: !0,
				health: {
					...t,
					...e ? { nextAlarmAt: e } : {}
				},
				quietReason: f(/* @__PURE__ */ new Date(), r)
			});
		} catch (e) {
			n({
				ok: !1,
				error: e instanceof Error ? e.message : String(e)
			});
		}
	})(), !0) : e.type === "SENTINEL_RUN_PATROL_NOW" ? ((async () => {
		try {
			n({
				ok: !0,
				summary: await hr("manual", {
					forceAll: !!e.forceAll,
					ignoreQuietHours: !!e.ignoreQuietHours
				}),
				health: await $t()
			});
		} catch (e) {
			n({
				ok: !1,
				error: e instanceof Error ? e.message : String(e)
			});
		}
	})(), !0) : e.type === "SENTINEL_DELIVER_SCRAPE" && ((async () => {
		try {
			let t = e.task, r = e.result || await ln();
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
			n(await yr(t, r, i?.id));
		} catch (e) {
			n({
				ok: !1,
				detail: e instanceof Error ? e.message : String(e)
			});
		}
	})(), !0);
});
