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
function t(e, t, n) {
	let r = e.trim();
	if (r) {
		if (r === "page") return String(t);
		if (r.startsWith("param.")) {
			let e = r.slice(6).trim();
			return n?.params && Object.prototype.hasOwnProperty.call(n.params, e) ? String(n.params[e] ?? "") : void 0;
		}
		if (r.startsWith("row.")) {
			let e = r.slice(4).trim();
			return n?.row && Object.prototype.hasOwnProperty.call(n.row, e) ? String(n.row[e] ?? "") : void 0;
		}
		if (n?.params && Object.prototype.hasOwnProperty.call(n.params, r)) return String(n.params[r] ?? "");
		if (n?.row && Object.prototype.hasOwnProperty.call(n.row, r)) return String(n.row[r] ?? "");
	}
}
var n = /\{\{\s*([^{}]+?)\s*\}\}/g;
function r(e, r, i) {
	let a = e.indexOf("?");
	return e.replace(n, (e, n, o) => {
		let s = t(n, r, i);
		return s === void 0 ? e : a >= 0 && o > a ? encodeURIComponent(s) : s;
	});
}
function i(e, r, i) {
	return e.replace(n, (e, n) => {
		let a = t(n, r, i);
		return a === void 0 ? e : a;
	});
}
function a(e) {
	let t = e.trim();
	if (!t) return !1;
	if (t === "true" || t === "false" || t === "null" || /^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?$/.test(t)) return !0;
	if (t.startsWith("[") && t.endsWith("]") || t.startsWith("{") && t.endsWith("}")) try {
		return JSON.parse(t), !0;
	} catch {
		return !1;
	}
	return !1;
}
function o(e, n, r) {
	let i = "", o = !1, s = !1, c = 0;
	for (; c < e.length;) {
		let l = e[c];
		if (l === "{" && e[c + 1] === "{") {
			let s = e.indexOf("}}", c + 2);
			if (s > c + 2) {
				let l = t(e.slice(c + 2, s), n, r);
				if (l !== void 0) {
					i += o ? JSON.stringify(l).slice(1, -1) : a(l) ? l.trim() : JSON.stringify(l), c = s + 2;
					continue;
				}
			}
		}
		o ? s ? s = !1 : l === "\\" ? s = !0 : l === "\"" && (o = !1) : l === "\"" && (o = !0), i += l, c++;
	}
	return i;
}
function s(t, n, a) {
	let s = (t.startPage ?? 1) + Math.max(0, n - 1) * (t.pageStep || 1), c = {};
	for (let [e, n] of Object.entries(t.headers || {})) c[e] = i(String(n ?? ""), s, a);
	let l = r(t.urlTemplate || "", s, a), u;
	if (t.bodyTemplate) {
		let e = t.bodyTemplate.trim();
		u = e.startsWith("{") || e.startsWith("[") ? o(t.bodyTemplate, s, a) : i(t.bodyTemplate, s, a);
	}
	if (t.pageParamName) {
		if (t.pageParamLocation === "query") try {
			let e = new URL(l);
			e.searchParams.set(t.pageParamName, String(s)), l = e.toString();
		} catch {}
		else if (t.pageParamLocation === "body_json" && u) try {
			let n = JSON.parse(u);
			e(n, t.pageParamName, s), u = JSON.stringify(n);
		} catch {}
		else if (t.pageParamLocation === "body_form" && u) {
			let e = new URLSearchParams(u);
			e.set(t.pageParamName, String(s)), u = e.toString();
		}
	}
	return {
		url: l,
		method: t.method === "POST" ? "POST" : "GET",
		headers: c,
		body: u
	};
}
function c(e, t) {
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
function l(e) {
	return e == null ? "" : typeof e == "string" ? e.trim() : typeof e == "number" || typeof e == "boolean" ? String(e) : Array.isArray(e) ? e.map((e) => typeof e == "object" ? "" : l(e)).filter(Boolean).join(", ") : "";
}
function u(e, t, n) {
	let r = c(e, t);
	if (!Array.isArray(r)) return [];
	let i = [];
	for (let e of r) {
		if (!e || typeof e != "object") continue;
		let t = e, r = {};
		if (n.length > 0) for (let e of n) {
			let n = e.name.trim() || e.jsonPath.trim();
			n && (r[n] = l(c(t, e.jsonPath)));
		}
		else for (let [e, n] of Object.entries(t)) {
			let t = l(n);
			t && (r[e] = t);
		}
		Object.values(r).some((e) => e.trim() !== "") && i.push(r);
	}
	return i;
}
function d(e, t) {
	if (!e || typeof e != "object") return {};
	let n = {};
	if (t.length > 0) {
		for (let r of t) {
			let t = r.name.trim() || r.jsonPath.trim();
			if (!t) continue;
			let i = l(c(e, r.jsonPath));
			i && (n[t] = i);
		}
		return n;
	}
	let r = e;
	for (let [e, t] of Object.entries(r)) {
		let r = l(t);
		r && (n[e] = r);
	}
	return n;
}
function f(e, t) {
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
function p(e) {
	if (!e) return null;
	let t = e.replace(/,/g, "").match(/-?\d+(?:\.\d+)?/);
	if (!t) return null;
	let n = Number.parseFloat(t[0]);
	return Number.isFinite(n) ? n : null;
}
function m(e, t) {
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
function h(e, t) {
	if (!t || t.length === 0) return e;
	let n = {};
	for (let [r, i] of Object.entries(e.fields || {})) n[r] = m(i, t);
	let r = e.itemRecords ? e.itemRecords.map((e) => {
		let n = {};
		for (let [r, i] of Object.entries(e.fields || {})) n[r] = m(i, t);
		return {
			...e,
			text: m(e.text, t),
			title: m(e.title, t),
			fields: n
		};
	}) : void 0;
	return {
		...e,
		text: m(e.text, t),
		items: (e.items || []).map((e) => m(e, t)),
		...r ? { itemRecords: r } : {},
		fields: n
	};
}
function g(e, t) {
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
function _(e, t) {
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
					let e = t.split(",").map((e) => e.trim()).filter(Boolean).map((e) => g(n, e)).filter((e) => e != null && String(e).trim() !== "").map((e) => String(e).trim());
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
function v(e) {
	let t = (e || "").trim().match(/^(\d{1,2}):(\d{2})$/);
	if (!t) return null;
	let n = Number.parseInt(t[1], 10), r = Number.parseInt(t[2], 10);
	return n < 0 || n > 23 || r < 0 || r > 59 ? null : n * 60 + r;
}
function y(e, t) {
	if (t.workdaysOnly) {
		let t = e.getDay();
		if (t === 0 || t === 6) return "已开启「仅工作日巡检」，周末自动暂停";
	}
	if (!t.quietHoursEnabled) return null;
	let n = v(t.quietStart), r = v(t.quietEnd);
	if (n === null || r === null || n === r) return null;
	let i = e.getHours() * 60 + e.getMinutes();
	return (n < r ? i >= n && i < r : i >= n || i < r) ? `夜间免打扰时段（${t.quietStart}–${t.quietEnd}）暂停巡检` : null;
}
function b(e, t) {
	return y(e, t) !== null;
}
function x(e, t, n, r, i) {
	let a = (i || "login,signin,sso,cas/login,oauth,authorize,auth/login,passport").split(",").map((e) => e.trim().toLowerCase()).filter(Boolean), o = (e || "").toLowerCase(), s = (t || "").toLowerCase();
	if (s && o && s !== o) {
		for (let e of a) if (!o.includes(e) && s.includes(e)) return `页面重定向至登录地址（匹配 ${e}）`;
	}
	let c = (n || "").toLowerCase();
	if (c.includes("登录") || c.includes("sign in") || c.includes("log in") || c.includes("统一身份认证") || c.includes("单点登录")) return `页面标题提示需要重新登录（${n}）`;
	let l = (r || "").toLowerCase();
	return l.includes("type=\"password\"") && (l.includes("登录") || l.includes("sign in") || l.includes("sso")) ? "页面出现密码登录表单，当前登录态可能已过期" : null;
}
function S(e) {
	let t = 0x811c9dc5;
	for (let n = 0; n < e.length; n++) t ^= e.charCodeAt(n), t = Math.imul(t, 16777619);
	return (t >>> 0).toString(16).padStart(8, "0");
}
function C(e) {
	return (e || "").replace(/-?\d+(?:[.,]\d+)?/g, "#").replace(/\s+/g, " ").trim();
}
function w(e, t) {
	let n = p(e);
	if (n === null) return !1;
	let r = C(e);
	if (!r.includes("#")) return !1;
	for (let e of t) {
		if (C(e) !== r) continue;
		let t = p(e);
		if (t !== null && n <= t) return !0;
	}
	return !1;
}
function T(e) {
	let t = (e || "").trim().toLowerCase();
	return !t || /^(加载中|正在加载|loading|please wait|刷新中)[.。…]*$/i.test(t);
}
function E(e) {
	let t = (e || "").trimStart().slice(0, 128).toLowerCase();
	return t.startsWith("<!doctype") || t.startsWith("<html") || t.startsWith("<head") || t.startsWith("<body") || t.startsWith("<script") || t.startsWith("<?xml");
}
function D(e, t, n, r = Date.now()) {
	let i = t || { triggerCount: 0 }, a = (n.text || "").trim(), o = n.items && n.items.length > 0 ? n.items : a ? a.split(/\r?\n/) : [], s = Array.from(new Set(o.map((e) => e.trim()).filter(Boolean))), c = p(a), l = S(e.captureMode === "list" || s.length > 1 ? s.join("\n") : a), u = i.lastCheckedAt === void 0 && i.lastFingerprint === void 0;
	if (!u && (s.length === 0 || T(a)) && (i.lastNonEmptyItems?.length || 0) > 0) {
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
			fingerprint: i.lastFingerprint || l,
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
	let d = i.lastItems && i.lastItems.length > 0 ? i.lastItems : i.lastNonEmptyItems || [], f = {
		...i,
		lastText: a,
		lastItems: s,
		lastNonEmptyItems: s.length > 0 ? s : [],
		emptySinceAt: void 0,
		lastNumber: c,
		lastFingerprint: l,
		lastCheckedAt: r,
		lastXhrRequest: n.xhrRequest || i.lastXhrRequest,
		lastStatus: "ok",
		lastError: void 0
	};
	if (u && e.ignoreFirstSnapshot) return {
		shouldTrigger: !1,
		isBaseline: !0,
		reason: "已建立首次基线快照",
		diff: {
			after: a,
			summary: "已建立首次监控基线"
		},
		fingerprint: l,
		nextState: f
	};
	let m = new Set(d), h = new Set(s), g = s.filter((e) => !m.has(e)), _ = d.filter((e) => !h.has(e)), v = g.filter((e) => !w(e, _)), y = i.lastNumber ?? null, b = y !== null && c !== null ? Number((c - y).toFixed(4)) : void 0, x = {
		before: i.lastText || "",
		after: a,
		added_items: v.length > 0 ? v : void 0,
		removed_items: _.length > 0 ? _ : void 0,
		numeric_before: y === null ? void 0 : y,
		numeric_after: c === null ? void 0 : c,
		numeric_delta: b
	}, C = !1, E = "", D = i.lastFingerprint !== l;
	switch (e.conditionType) {
		case "list_added":
			!(e.captureMode === "dom" && d.length <= 1 && s.length <= 1 && y !== null && c !== null && c <= y) && v.length > 0 && (C = !0, E = `新增 ${v.length} 项：${v[0].slice(0, 64)}${v.length > 1 ? " 等" : ""}`);
			break;
		case "number_increased":
			y !== null && c !== null && c > y ? (C = !0, E = `数值增大：${y} → ${c}（+${b}）`) : y === null && c !== null && c > 0 && !e.ignoreFirstSnapshot && (C = !0, E = `检测到数值 ${c}`);
			break;
		case "number_gt": {
			let t = Number.parseFloat(e.conditionValue || "0");
			c !== null && Number.isFinite(t) && c > t && D && (C = !0, E = `数值 ${c} 大于阈值 ${t}`);
			break;
		}
		case "number_lt": {
			let t = Number.parseFloat(e.conditionValue || "0");
			c !== null && Number.isFinite(t) && c < t && D && (C = !0, E = `数值 ${c} 小于阈值 ${t}`);
			break;
		}
		case "contains": {
			let t = (e.conditionValue || "").trim();
			t && a.toLowerCase().includes(t.toLowerCase()) && D && (C = !0, E = `内容出现关键词「${t}」`);
			break;
		}
		case "not_contains": {
			let t = (e.conditionValue || "").trim();
			t && !a.toLowerCase().includes(t.toLowerCase()) && D && (C = !0, E = `内容不再包含关键词「${t}」`);
			break;
		}
		case "regex": {
			let t = (e.conditionValue || "").trim();
			if (t && D) try {
				new RegExp(t, "i").test(a) && (C = !0, E = `内容命中正则 /${t}/`);
			} catch {
				C = !1;
			}
			break;
		}
		default: D && (C = !0, E = v.length > 0 ? `新增 ${v.length} 项：${v[0].slice(0, 64)}` : y !== null && c !== null && y !== c ? `数值变化：${y} → ${c}` : `元素内容已变更：${a.slice(0, 90)}`);
	}
	if (x.summary = E || "无变更", !C) return {
		shouldTrigger: !1,
		isBaseline: !1,
		reason: "未满足触发条件",
		diff: x,
		fingerprint: l,
		nextState: f
	};
	let ee = Math.max(0, (e.cooldownSec || 0) * 1e3);
	return ee > 0 && i.lastTriggeredAt && r - i.lastTriggeredAt < ee && i.lastFingerprint === l ? {
		shouldTrigger: !1,
		isBaseline: !1,
		reason: "冷却期内跳过重复告警",
		diff: x,
		fingerprint: l,
		nextState: f
	} : {
		shouldTrigger: !0,
		isBaseline: !1,
		reason: E,
		diff: x,
		fingerprint: l,
		nextState: {
			...f,
			lastTriggeredAt: r,
			lastStatus: "changed",
			triggerCount: (i.triggerCount || 0) + 1
		}
	};
}
function ee(e, t) {
	return (e || "").replace(/\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}/g, (e, n) => t[n] ?? "");
}
function O(e) {
	let t = (e || "").trim();
	if (!t || !/^https?:\/\//i.test(t) || t.includes("*")) return !1;
	try {
		return new URL(t), !0;
	} catch {
		return !1;
	}
}
function te(e) {
	let t = (e || "").trim();
	if (!t || t.startsWith("/")) return "";
	if (O(t)) return t;
	if (/^https?:\/\//i.test(t) && t.includes("*")) {
		let e = t.slice(0, t.indexOf("*")).trim();
		if (O(e)) return e;
	}
	return "";
}
function ne(e, t, n) {
	if (e.captureMode !== "xhr") return !1;
	let r = t.trim();
	if (!r) return !1;
	if (n && r === n.trim()) return !0;
	let i = (e.xhrUrlPattern || "").trim();
	return !!(i && i !== "*" && f(r, i));
}
function k(e, t, n) {
	if (O(t) && !ne(e, t, n)) return t.trim();
	let r = te(e.urlPattern), i = !!r && !ne(e, r, n), a = O(e.targetUrl) && !ne(e, e.targetUrl, n);
	return a && i && (e.urlPattern || "").includes("*") && f(e.targetUrl, e.urlPattern) ? e.targetUrl.trim() : i ? r : a || O(e.targetUrl) ? e.targetUrl.trim() : O(t) ? t.trim() : "";
}
// extensions/web-sentinel/src/shared/client.ts
function A(e) {
	return (e || "").trim().replace(/\/+$/, "");
}
function j(e) {
	return {
		"Content-Type": "application/json",
		Authorization: `Bearer ${(e || "").trim()}`,
		"X-Web-Sentinel-Token": (e || "").trim()
	};
}
async function M(e) {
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
async function re(e, t) {
	let n = A(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("未配置星序连接（请在「连接与设置」填入服务地址与配对 Token）");
	return M(await fetch(`${n}/api/v1/web-sentinel/bridge/events`, {
		method: "POST",
		headers: j(e.pairingToken),
		body: JSON.stringify(t)
	}));
}
async function ie(e, t) {
	let n = A(e.serverUrl);
	return !n || !e.pairingToken.trim() ? { ok: !1 } : M(await fetch(`${n}/api/v1/web-sentinel/bridge/catalog`, {
		method: "POST",
		headers: j(e.pairingToken),
		body: JSON.stringify({ rules: t })
	}));
}
async function ae(e, t) {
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
	let a = e.bodyTemplate?.trim() ? ee(e.bodyTemplate, i) : JSON.stringify(t), o = await fetch(n, {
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
async function oe(e, t) {
	let n = A(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("请先在「设置」连接星序后再使用 AI 一句话配置");
	let r = await M(await fetch(`${n}/api/v1/web-sentinel/bridge/ai/plan`, {
		method: "POST",
		headers: j(e.pairingToken),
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
async function se(e, t) {
	let n = A(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("未配置星序连接");
	let r = await M(await fetch(`${n}/api/v1/web-sentinel/bridge/ai/heal`, {
		method: "POST",
		headers: j(e.pairingToken),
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
async function ce(e, t) {
	let n = A(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("请先在「设置」连接星序后再使用 AI 清洗拆列");
	let r = await M(await fetch(`${n}/api/v1/web-sentinel/bridge/ai/clean`, {
		method: "POST",
		headers: j(e.pairingToken),
		body: JSON.stringify({
			columns: t.columns,
			rows: t.rows,
			instruction: t.goal || ""
		})
	}));
	return !r.summary && r.explanation && (r.summary = r.explanation), r;
}
async function le(e, t) {
	let n = A(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("请先在「设置」连接星序");
	return M(await fetch(`${n}/api/v1/web-sentinel/bridge/series/ingest`, {
		method: "POST",
		headers: j(e.pairingToken),
		body: JSON.stringify({
			source_rule: t.sourceRule || "",
			page_url: t.pageUrl,
			rows: t.rows
		})
	}));
}
async function ue(e, t, n = 0) {
	let r = A(e.serverUrl);
	if (!r || !e.pairingToken.trim()) return {
		ok: !1,
		commands: []
	};
	let i = new AbortController(), a = setTimeout(() => i.abort(), Math.max(1e4, (n + 10) * 1e3));
	try {
		return await M(await fetch(`${r}/api/v1/web-sentinel/bridge/commands/poll`, {
			method: "POST",
			headers: j(e.pairingToken),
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
async function de(e, t, n) {
	let r = A(e.serverUrl);
	r && e.pairingToken.trim() && await fetch(`${r}/api/v1/web-sentinel/bridge/commands/${encodeURIComponent(t)}/result`, {
		method: "POST",
		headers: j(e.pairingToken),
		body: JSON.stringify(n)
	});
}
async function fe(e) {
	let t = A(e.serverUrl);
	if (!t || !e.pairingToken.trim()) throw Error("请先配置星序服务地址与配对 Token");
	return M(await fetch(`${t}/api/v1/web-sentinel/bridge/config`, {
		method: "GET",
		headers: j(e.pairingToken)
	}));
}
async function pe(e, t) {
	let n = A(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("请先配置星序服务地址与配对 Token");
	let r = await fetch(`${n}/api/v1/web-sentinel/bridge/config`, {
		method: "POST",
		headers: j(e.pairingToken),
		body: JSON.stringify(t)
	});
	if (r.status === 409) {
		let e = {};
		try {
			e = await r.json();
		} catch {}
		return {
			ok: !1,
			conflict: !0,
			config: e.config ?? null,
			detail: e.detail
		};
	}
	return {
		ok: !0,
		conflict: !1,
		config: (await M(r)).config
	};
}
// extensions/web-sentinel/src/shared/idb.ts
var me = "scrape_results", he = "scrape_checkpoints", ge = null;
function _e() {
	return typeof indexedDB > "u" ? Promise.reject(/* @__PURE__ */ Error("IndexedDB unavailable")) : ge ||= new Promise((e, t) => {
		let n = indexedDB.open("astrorder_web_sentinel_db", 1);
		n.onupgradeneeded = () => {
			let e = n.result;
			e.objectStoreNames.contains(me) || e.createObjectStore(me), e.objectStoreNames.contains(he) || e.createObjectStore(he);
		}, n.onsuccess = () => e(n.result), n.onerror = () => {
			ge = null, t(n.error || /* @__PURE__ */ Error("IndexedDB open failed"));
		};
	});
}
async function ve(e, t) {
	let n = await _e();
	return new Promise((r, i) => {
		let a = n.transaction(e, "readonly").objectStore(e).get(t);
		a.onsuccess = () => r(a.result ?? null), a.onerror = () => i(a.error);
	});
}
async function ye(e, t, n) {
	let r = await _e();
	return new Promise((i, a) => {
		let o = r.transaction(e, "readwrite");
		o.objectStore(e).put(n, t), o.oncomplete = () => i(), o.onerror = () => a(o.error);
	});
}
async function be(e, t) {
	let n = await _e();
	return new Promise((r, i) => {
		let a = n.transaction(e, "readwrite");
		a.objectStore(e).delete(t), a.oncomplete = () => r(), a.onerror = () => i(a.error);
	});
}
async function xe(e) {
	try {
		e ? await ye(me, "last", e) : await be(me, "last");
	} catch {}
}
async function Se() {
	try {
		return await ve(me, "last");
	} catch {
		return null;
	}
}
async function Ce(e) {
	try {
		e ? await ye(he, "active", e) : await be(he, "active");
	} catch {}
}
async function we() {
	try {
		return await ve(he, "active");
	} catch {
		return null;
	}
}
// extensions/web-sentinel/src/shared/storage.ts
var Te = "ws_settings_v1", Ee = "ws_rules_v1", De = "ws_rule_states_v1", Oe = "ws_patrol_health_v1", ke = "ws_event_logs_v1", Ae = "ws_unread_badge_v1", je = "ws_scrape_tasks_v1", Me = "ws_scrape_progress_v1", Ne = "ws_scrape_last_result_v1", Pe = "ws_scrape_checkpoint_meta_v1", Fe = "ws_scrape_cancel_v1", Ie = "ws_auto_click_rules_v1", Le = "ws_auto_click_states_v1", Re = "ws_config_sync_meta_v1", N = {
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
async function P() {
	let e = await chrome.storage.local.get(Te);
	return {
		...N,
		...e[Te] || {}
	};
}
async function F() {
	let e = await chrome.storage.local.get(Ee);
	return Array.isArray(e[Ee]) ? e[Ee] : [];
}
var ze = Promise.resolve();
async function I() {
	return (await chrome.storage.local.get(De))[De] || {};
}
async function Be(e, t) {
	let n = ze.then(async () => {
		let n = await I();
		n[e] = t, await chrome.storage.local.set({ [De]: n });
	});
	return ze = n.catch(() => {}), n;
}
async function L(e, t) {
	let n = {
		triggerCount: 0,
		...t
	}, r = ze.then(async () => {
		let r = await I();
		n = {
			...r[e] || { triggerCount: 0 },
			...t
		}, r[e] = n, await chrome.storage.local.set({ [De]: r });
	});
	return ze = r.catch(() => {}), await r, n;
}
var Ve = Promise.resolve();
async function He() {
	return (await chrome.storage.local.get(Oe))[Oe] || {};
}
async function Ue(e) {
	let t = {}, n = Ve.then(async () => {
		t = {
			...await He(),
			...e
		};
		for (let e of Object.keys(t)) t[e] === void 0 && delete t[e];
		await chrome.storage.local.set({ [Oe]: t });
	});
	return Ve = n.catch(() => {}), await n, t;
}
async function We() {
	let e = await chrome.storage.local.get(ke);
	return Array.isArray(e[ke]) ? e[ke] : [];
}
async function Ge(e) {
	let t = await We();
	t.unshift(e), t.length > 150 && (t.length = 150), await chrome.storage.local.set({ [ke]: t });
}
async function Ke() {
	let e = await chrome.storage.local.get(Ae);
	return typeof e[Ae] == "number" ? e[Ae] : 0;
}
async function qe(e) {
	let t = Math.max(0, Math.floor(e));
	await chrome.storage.local.set({ [Ae]: t });
	try {
		await chrome.action.setBadgeText({ text: t > 0 ? t > 99 ? "99+" : String(t) : "" }), await chrome.action.setBadgeBackgroundColor({ color: "#E86228" });
	} catch {}
}
async function Je() {
	let e = await chrome.storage.local.get(je);
	return Array.isArray(e[je]) ? e[je] : [];
}
async function Ye(e) {
	await chrome.storage.local.set({ [je]: e });
}
async function Xe(e) {
	let t = await Je(), n = t.findIndex((t) => t.id === e.id), r = {
		...e,
		updatedAt: (/* @__PURE__ */ new Date()).toISOString()
	};
	return n >= 0 ? t[n] = r : t.unshift(r), await Ye(t), t;
}
async function Ze() {
	return (await chrome.storage.local.get(Me))[Me] || null;
}
async function R(e) {
	e === null ? await chrome.storage.local.remove(Me) : await chrome.storage.local.set({ [Me]: e });
}
async function Qe() {
	let e = await Se();
	if (e) return e;
	let t = (await chrome.storage.local.get(Ne))[Ne];
	return !t || t.__idb ? null : t;
}
async function $e(e) {
	if (await xe(e), e === null) await chrome.storage.local.remove(Ne);
	else {
		let t = {
			__idb: !0,
			id: e.id,
			rowCount: e.rows.length,
			updatedAt: Date.now()
		};
		await chrome.storage.local.set({ [Ne]: t });
	}
}
async function et() {
	return we();
}
async function tt(e) {
	await Ce(e), e ? await chrome.storage.local.set({ [Pe]: {
		taskId: e.taskId,
		taskName: e.taskName,
		currentPage: e.currentPage,
		rowCount: e.rows.length,
		updatedAt: e.updatedAt
	} }) : await chrome.storage.local.remove(Pe);
}
async function z() {
	return !!(await chrome.storage.local.get(Fe))[Fe];
}
async function nt(e) {
	await chrome.storage.local.set({ [Fe]: e });
}
async function rt() {
	let e = await chrome.storage.local.get(Ie);
	return Array.isArray(e[Ie]) ? e[Ie] : [];
}
var it = Promise.resolve();
async function at() {
	return (await chrome.storage.local.get(Le))[Le] || {};
}
async function ot(e, t) {
	let n = { clickCount: 1 }, r = it.then(async () => {
		let r = await at(), i = r[e] || { clickCount: 0 };
		n = {
			clickCount: (i.clickCount || 0) + 1,
			lastClickedAt: Date.now(),
			lastPageUrl: t.pageUrl || i.lastPageUrl,
			lastMatchedText: t.matchedText || i.lastMatchedText
		}, r[e] = n, await chrome.storage.local.set({ [Le]: r });
	});
	return it = r.catch(() => {}), await r, n;
}
async function st() {
	let e = (await chrome.storage.local.get(Re))[Re];
	return !e || typeof e != "object" ? null : e;
}
async function ct(e) {
	await chrome.storage.local.set({ [Re]: e });
}
async function lt(e, t) {
	let n = await P(), { serverUrl: r, pairingToken: i, ...a } = {
		...N,
		...e.settings || {}
	}, o = {
		...N,
		...a,
		serverUrl: n.serverUrl,
		pairingToken: n.pairingToken
	};
	return await chrome.storage.local.set({
		[Re]: t,
		[Te]: o,
		[Ee]: Array.isArray(e.rules) ? e.rules : [],
		[je]: Array.isArray(e.scrape_tasks) ? e.scrape_tasks : [],
		[Ie]: Array.isArray(e.auto_click_rules) ? e.auto_click_rules : []
	}), o;
}
// extensions/web-sentinel/src/shared/config_sync.ts
function ut(e) {
	return (e || "").trim().replace(/\/+$/, "").toLowerCase();
}
function dt(e) {
	let t = {
		...N,
		...e && typeof e == "object" ? e : {}
	};
	return delete t.serverUrl, delete t.pairingToken, delete t.server_url, delete t.pairing_token, {
		quietHoursEnabled: !!t.quietHoursEnabled,
		quietStart: typeof t.quietStart == "string" ? t.quietStart : N.quietStart,
		quietEnd: typeof t.quietEnd == "string" ? t.quietEnd : N.quietEnd,
		workdaysOnly: !!t.workdaysOnly,
		globalRedactPatterns: Array.isArray(t.globalRedactPatterns) ? t.globalRedactPatterns.map((e) => String(e)).filter(Boolean) : [...N.globalRedactPatterns],
		defaultClipSessionKey: typeof t.defaultClipSessionKey == "string" ? t.defaultClipSessionKey : "",
		defaultClipAgentId: typeof t.defaultClipAgentId == "string" ? t.defaultClipAgentId : "",
		defaultClipBot: typeof t.defaultClipBot == "string" ? t.defaultClipBot : "",
		defaultClipIMChannel: typeof t.defaultClipIMChannel == "string" ? t.defaultClipIMChannel : ""
	};
}
var ft = dt(N);
function B(e) {
	return {
		settings: dt(e?.settings),
		rules: Array.isArray(e?.rules) ? e.rules : [],
		scrape_tasks: Array.isArray(e?.scrape_tasks) ? e.scrape_tasks : [],
		auto_click_rules: Array.isArray(e?.auto_click_rules) ? e.auto_click_rules : []
	};
}
function pt(e) {
	if (typeof e != "object" || !e) return JSON.stringify(e);
	if (Array.isArray(e)) return `[${e.map((e) => pt(e)).join(",")}]`;
	let t = e, n = Object.keys(t).sort(), r = [];
	for (let e of n) t[e] !== void 0 && r.push(`${JSON.stringify(e)}:${pt(t[e])}`);
	return `{${r.join(",")}}`;
}
function mt(e) {
	let t = pt(e), n = 0x811c9dc5, r = 16777619;
	for (let e = 0; e < t.length; e++) {
		let i = t.charCodeAt(e);
		n ^= i, n = Math.imul(n, 16777619), r ^= i + (e & 255), r = Math.imul(r, 16777619);
	}
	return `${(n >>> 0).toString(16).padStart(8, "0")}${(r >>> 0).toString(16).padStart(8, "0")}:${t.length}`;
}
function ht(e) {
	return mt(B(e));
}
var gt = mt(ft);
function _t(e) {
	let t = B(e);
	return t.rules.length === 0 && t.scrape_tasks.length === 0 && (t.auto_click_rules?.length || 0) === 0 && mt(t.settings) === gt;
}
function vt(e) {
	if (!e) return 0;
	let t = Date.parse(e);
	return Number.isFinite(t) ? t : 0;
}
function yt(e, t) {
	let n = /* @__PURE__ */ new Map(), r = [];
	for (let e of t) e?.id && (n.has(e.id) || r.push(e.id), n.set(e.id, e));
	for (let t of e) {
		if (!t?.id) continue;
		let e = n.get(t.id);
		e ? vt(t.updatedAt) > vt(e.updatedAt) && n.set(t.id, t) : (r.push(t.id), n.set(t.id, t));
	}
	return r.map((e) => n.get(e)).filter(Boolean);
}
function bt(e, t) {
	let n = (n) => pt(t[n]) === pt(ft[n]) ? e[n] : t[n];
	return {
		quietHoursEnabled: n("quietHoursEnabled"),
		quietStart: n("quietStart"),
		quietEnd: n("quietEnd"),
		workdaysOnly: n("workdaysOnly"),
		globalRedactPatterns: n("globalRedactPatterns"),
		defaultClipSessionKey: n("defaultClipSessionKey"),
		defaultClipAgentId: n("defaultClipAgentId"),
		defaultClipBot: n("defaultClipBot"),
		defaultClipIMChannel: n("defaultClipIMChannel")
	};
}
function xt(e, t) {
	let n = B(e), r = B(t);
	return {
		settings: bt(n.settings, r.settings),
		rules: yt(n.rules, r.rules),
		scrape_tasks: yt(n.scrape_tasks, r.scrape_tasks),
		auto_click_rules: yt(n.auto_click_rules || [], r.auto_click_rules || [])
	};
}
async function St(e, t) {
	let n = t?.mode ?? "auto", [r, i, a, o, s] = await Promise.all([
		e.getSettings(),
		e.getRules(),
		e.getScrapeTasks(),
		e.getAutoClickRules ? e.getAutoClickRules() : Promise.resolve([]),
		e.getMeta()
	]), c = ut(r.serverUrl);
	if (!c || !r.pairingToken.trim()) return {
		status: "skipped",
		revision: 0,
		rulesCount: i.length,
		scrapeTasksCount: a.length,
		autoClickRulesCount: o.length
	};
	let l = s && s.serverKey === c, u = l ? Math.max(0, Number(s.revision) || 0) : 0, d = l && s.lastHash || "", f = B({
		settings: dt(r),
		rules: i,
		scrape_tasks: a,
		auto_click_rules: o
	}), p = ht(f), m = async (t, n) => {
		let r = B(t), i = {
			serverKey: c,
			revision: t.revision,
			syncedAt: t.updated_at || (/* @__PURE__ */ new Date()).toISOString(),
			lastHash: ht(r)
		};
		return await e.applyLocal(r, i), {
			status: n,
			revision: i.revision,
			rulesCount: r.rules.length,
			scrapeTasksCount: r.scrape_tasks.length,
			autoClickRulesCount: r.auto_click_rules?.length || 0,
			syncedAt: i.syncedAt
		};
	}, h = async (t, n) => {
		let i = await e.pushRemote(r, {
			...t,
			base_revision: n
		});
		if (i.ok) {
			let t = B(i.config), n = {
				serverKey: c,
				revision: i.config.revision,
				syncedAt: i.config.updated_at || (/* @__PURE__ */ new Date()).toISOString(),
				lastHash: ht(t)
			};
			return await e.saveMeta(n), {
				status: "pushed",
				revision: n.revision,
				rulesCount: t.rules.length,
				scrapeTasksCount: t.scrape_tasks.length,
				syncedAt: n.syncedAt
			};
		}
		let a = i.config || (await e.fetchRemote(r)).config;
		if (!a) throw Error(i.detail || "同步冲突且无法获取星序最新配置");
		if (d && p === d || _t(t)) return m(a, "pulled");
		let o = xt(a, t), s = await e.pushRemote(r, {
			...o,
			base_revision: a.revision
		});
		if (!s.ok) throw Error(s.detail || "合并配置后仍发生版本冲突，请稍后重试");
		return m(s.config, "merged");
	};
	if (n === "pull") {
		let t = await e.fetchRemote(r);
		return !t.exists || !t.config ? {
			status: "idle",
			revision: u,
			rulesCount: f.rules.length,
			scrapeTasksCount: f.scrape_tasks.length
		} : m(t.config, "pulled");
	}
	if (n === "push" && u > 0) return d && p === d ? {
		status: "up_to_date",
		revision: u,
		rulesCount: f.rules.length,
		scrapeTasksCount: f.scrape_tasks.length,
		syncedAt: s?.syncedAt
	} : h(f, u);
	let g = await e.fetchRemote(r);
	if (!g.exists || !g.config) return _t(f) ? {
		status: "idle",
		revision: 0,
		rulesCount: 0,
		scrapeTasksCount: 0
	} : h(f, 0);
	let _ = g.config, v = B(_);
	if (ht(v) === p) {
		let t = {
			serverKey: c,
			revision: _.revision,
			syncedAt: _.updated_at || (/* @__PURE__ */ new Date()).toISOString(),
			lastHash: p
		};
		return await e.saveMeta(t), {
			status: "up_to_date",
			revision: t.revision,
			rulesCount: f.rules.length,
			scrapeTasksCount: f.scrape_tasks.length,
			syncedAt: t.syncedAt
		};
	}
	if (u === _.revision) return h(f, _.revision);
	if (_t(f) || d && p === d) return m(_, "pulled");
	let y = xt(v, f), b = await e.pushRemote(r, {
		...y,
		base_revision: _.revision
	});
	if (!b.ok) throw Error(b.detail || "合并同步配置失败，请重试");
	return m(b.config, "merged");
}
// extensions/web-sentinel/src/shared/scrape.ts
function Ct(e, t) {
	let n = {};
	for (let t of e.inputParams || []) {
		let e = (t.key || "").trim();
		e && (n[e] = t.defaultValue ?? "");
	}
	if (t) for (let [e, r] of Object.entries(t)) {
		let t = e.trim();
		t && r != null && (n[t] = String(r));
	}
	return n;
}
function wt(e, t, n) {
	let r = (t.inputParams || []).filter((e) => (e.key || "").trim());
	if (r.length === 0 || t.attachParamsToRows === !1) return e;
	let i = [];
	for (let e of r) {
		let t = e.key.trim(), r = (e.label || t).trim(), a = (n[t] ?? e.defaultValue ?? "").trim();
		r && a && i.push([r, a]);
	}
	return i.length === 0 ? e : e.map((e) => {
		let t = {};
		for (let [n, r] of i) e[n] || (t[n] = r);
		return {
			...t,
			...e
		};
	});
}
function Tt(e, t, n) {
	if (e.length === 0 || t.size === 0) return e;
	let r = n?.expandRows !== !1, i = (n?.columnPrefix || "").trim(), a = (n?.tableColumnName || "明细表格").trim() || "明细表格";
	if (!r) return e.map((e, n) => {
		let r = t.get(n);
		return !r || r.rows.length === 0 ? e : {
			...e,
			明细行数: String(r.rows.length),
			[a]: JSON.stringify(r.rows)
		};
	});
	let o = [];
	for (let n = 0; n < e.length; n++) {
		let r = e[n], a = t.get(n);
		if (!a || a.rows.length === 0) {
			o.push({ ...r });
			continue;
		}
		let s = new Set(Object.keys(r));
		for (let e of a.rows) {
			let t = { ...r };
			for (let [n, r] of Object.entries(e)) {
				let e = n.trim();
				if (!e) continue;
				let a = i ? `${i}${e}` : e;
				!i && s.has(a) && (a = `明细_${e}`), t[a] = r ?? "";
			}
			o.push(t);
		}
	}
	return o;
}
function Et(e) {
	let t = (/* @__PURE__ */ new Date()).toISOString();
	return {
		id: `scrape_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`,
		name: "网页结构化采集任务",
		urlPattern: "",
		targetUrl: "",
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
function Dt(e) {
	let t = (e.targetUrl || "").trim();
	if (/^https?:\/\//i.test(t)) return t;
	let n = (e.urlPattern || "").trim();
	return /^https?:\/\//i.test(n) && !n.includes("*") ? n : "";
}
function Ot(e, t) {
	let n = (e || "").trim();
	if (!n || /^javascript:/i.test(n) || n === "#") return "";
	try {
		let e = n.startsWith("//") ? `https:${n}` : n;
		return new URL(e, t || "https://localhost").href;
	} catch {
		return n;
	}
}
function kt(e) {
	return Object.keys(e).sort().map((t) => `${t}=${(e[t] || "").trim()}`).join("");
}
function At(e, t, n, r) {
	let i = Math.max(1, r || 500), a = [...e], o = n ? new Set(e.map(kt)) : null, s = 0;
	for (let e of t) {
		if (a.length >= i) break;
		if (Object.values(e).some((e) => String(e || "").trim() !== "")) {
			if (o) {
				let t = kt(e);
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
function jt(e, t) {
	let n = [], r = /* @__PURE__ */ new Set();
	for (let e of t || []) {
		let t = e.name.trim();
		t && !r.has(t) && (r.add(t), n.push(t));
	}
	for (let t of e) for (let e of Object.keys(t)) r.has(e) || (r.add(e), n.push(e));
	return n;
}
function Mt(e, t) {
	return !t || t.length === 0 ? e : e.map((e) => {
		let n = {};
		for (let [r, i] of Object.entries(e)) n[r] = m(String(i ?? ""), t);
		return n;
	});
}
function Nt(e) {
	return String(e ?? "").replace(/\|/g, "\\|").replace(/\r?\n/g, " ").trim();
}
function Pt(e, t, n = 50) {
	if (e.length === 0 || t.length === 0) return "（无数据）";
	let r = e.slice(0, n), i = [
		`| # | ${t.map(Nt).join(" | ")} |`,
		`| --- | ${t.map(() => "---").join(" | ")} |`,
		...r.map((e, n) => `| ${n + 1} | ${t.map((t) => Nt(e[t] || "")).join(" | ")} |`)
	];
	return e.length > r.length && i.push(`\n> 仅内联展示前 ${r.length} 条，完整 ${e.length} 条记录已作为数据附件一并附上。`), i.join("\n");
}
function Ft(e) {
	let t = String(e ?? "");
	return /[",\r\n]/.test(t) ? `"${t.replace(/"/g, "\"\"")}"` : t;
}
function It(e, t) {
	return t.length === 0 ? "" : "﻿" + [t.map(Ft).join(","), ...e.map((e) => t.map((t) => Ft(e[t] || "")).join(","))].join("\r\n");
}
function Lt(e) {
	return JSON.stringify(e, null, 2);
}
function Rt(e, t) {
	let n = e.deliverFormat || "markdown", r = n === "json" ? 25 : 40, i = "", a = "", o = "application/json", s = "", c = (e.name || "scrape").replace(/[^a-zA-Z0-9\u4e00-\u9fa5_-]+/g, "_").replace(/^_+|_+$/g, "").slice(0, 32) || "scrape";
	return n === "csv" ? (a = `${c}_${t.rows.length}rows.csv`, o = "text/csv", s = It(t.rows, t.columns), i = Pt(t.rows, t.columns, r)) : n === "json" ? (a = `${c}_${t.rows.length}rows.json`, o = "application/json", s = Lt(t.rows), i = t.rows.length <= r ? `\`\`\`json\n${s}\n\`\`\`` : `\`\`\`json\n${Lt(t.rows.slice(0, r))}\n\`\`\`\n> 仅内联展示前 ${r} 条，完整 ${t.rows.length} 条记录已作为 JSON 附件附上。`) : (a = `${c}_${t.rows.length}rows.json`, o = "application/json", s = Lt(t.rows), i = Pt(t.rows, t.columns, r)), {
		prompt: ee(e.promptTemplate, {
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
var zt = "目标页面登录已过期，请先重新登录后重试", Bt = [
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
], Vt = [
	"title",
	"subject",
	"taskName",
	"processName",
	"name",
	"summary",
	"affairTitle",
	"docTitle"
], Ht = [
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
function Ut(e) {
	return `${e}_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`;
}
function Wt(e) {
	return {
		id: Ut("sub"),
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
function V(e) {
	if (!Array.isArray(e)) return [];
	let t = [], n = /* @__PURE__ */ new Set();
	for (let r of e) {
		if (!r || typeof r != "object") continue;
		let e = r, i = String(e.key ?? e.label ?? "").replace(/\s+/g, " ").trim().slice(0, 64);
		if (!i) continue;
		let a = i.toLowerCase();
		if (n.has(a)) continue;
		let o = Array.isArray(e.options) ? e.options : [], s = [], c = /* @__PURE__ */ new Set();
		for (let e of o) {
			let t = String(e ?? "").replace(/\s+/g, " ").trim().slice(0, 80);
			if (t && !c.has(t) && (c.add(t), s.push(t), s.length >= 40)) break;
		}
		if (s.length === 0) continue;
		n.add(a);
		let l = String(e.label ?? i).replace(/\s+/g, " ").trim().slice(0, 64) || i, u = String(e.selector ?? "").trim().slice(0, 320), d = String(e.current_value ?? e.currentValue ?? "").replace(/\s+/g, " ").trim().slice(0, 80), f = String(e.placeholder ?? "").replace(/\s+/g, " ").trim().slice(0, 80);
		if (t.push({
			key: i,
			label: l,
			kind: "select",
			...u ? { selector: u } : {},
			options: s,
			...d ? { current_value: d } : {},
			...e.required ? { required: !0 } : {},
			...f ? { placeholder: f } : {}
		}), t.length >= 16) break;
	}
	return t;
}
function Gt(e, t) {
	let n = V(e), r = V(t);
	if (r.length === 0) return n;
	if (n.length === 0) return r;
	let i = /* @__PURE__ */ new Map(), a = [];
	for (let e of n) {
		let t = e.key.toLowerCase();
		i.set(t, e), a.push(t);
	}
	for (let e of r) {
		let t = e.key.toLowerCase();
		i.has(t) || a.push(t), i.set(t, e);
	}
	return a.slice(0, 16).map((e) => i.get(e));
}
function Kt(e) {
	if (!e || typeof e != "object" || Array.isArray(e)) return {};
	let t = {};
	for (let [n, r] of Object.entries(e)) {
		let e = String(n || "").replace(/\s+/g, " ").trim().slice(0, 64), i = String(r ?? "").replace(/\s+/g, " ").trim().slice(0, 200);
		e && i && (t[e] = i);
	}
	return t;
}
function qt(e, t, n) {
	let r = Object.entries(e || {}).map(([e, t]) => [e.trim(), (t || "").replace(/\r\n?/g, "\n").trim()]).filter(([e, t]) => e.length > 0 && t.length > 0).sort(([e], [t]) => e < t ? -1 : +(e > t)), i = (t || "").replace(/\r\n?/g, "\n").trim(), a = V(n);
	if (r.length === 0 && !i && a.length === 0) return "";
	let o = a.map((e) => `${e.key}:${e.required ? "1" : "0"}:${e.current_value || ""}:${e.options.join("|")}`).sort().join("");
	return Yt(r.map(([e, t]) => `${e}=${t}`).join("") + "" + i + (o ? "" + o : ""));
}
function Jt(e) {
	let t = Number(e);
	return !Number.isFinite(t) || t <= 0 ? 10 : Math.max(2, Math.min(180, Math.round(t)));
}
function Yt(e) {
	let t = 0x811c9dc5, n = 522970236;
	for (let r = 0; r < e.length; r++) {
		let i = e.charCodeAt(r);
		t ^= i, t = Math.imul(t, 16777619), n ^= i + r, n = Math.imul(n, 0x85ebca77);
	}
	return (t >>> 0).toString(16).padStart(8, "0") + (n >>> 0).toString(16).padStart(8, "0");
}
function Xt(e, t) {
	if (!e || !t.trim()) return "";
	let n = t.trim();
	if (e[n] !== void 0) return String(e[n] || "").trim();
	let r = n.toLowerCase();
	for (let [t, n] of Object.entries(e)) if (t.toLowerCase() === r) return String(n || "").trim();
	return "";
}
function Zt(e, t) {
	let n = (e || "rule").trim();
	if (t.fields) for (let e of Bt) {
		let r = Xt(t.fields, e);
		if (r && r.length <= 160) return `wsi_${Yt(`${n}|id:${r}`)}`;
	}
	let r = (t.detailUrl || "").trim();
	return r && /^https?:\/\//i.test(r) ? `wsi_${Yt(`${n}|url:${r}`)}` : `wsi_${Yt(`${n}|txt:${(t.text || "").replace(/\s+/g, " ").trim()}`)}`;
}
var Qt = 9e4;
function $t(e, t) {
	let n = Jt(e) * 6e4;
	return t ? Math.min(n, Qt) : n;
}
function en(e) {
	return Object.entries(e || {}).map(([e, t]) => [e.trim(), (t || "").trim()]).filter(([e, t]) => e.length > 0 && t.length > 0).map(([e]) => e).sort();
}
function tn(e, t) {
	let n = en(t.drilledFields), r = n.length, i = (t.detailBody || "").trim().length;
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
function H(e, t) {
	let n = (e || "").trim();
	return !n || !/^https?:\/\//i.test(n) ? !1 : !U(n, t);
}
function nn(e) {
	let t = (e || "").trim().toLowerCase();
	if (!t || !/^https?:\/\//i.test(t)) return !0;
	try {
		let e = new URL(t), n = `${e.pathname}${e.search}`.toLowerCase();
		return !!(/(?:^|\/)(?:sso|cas|oauth|authorize|redirect|jump|transfer|dispatch|openurl|logincheck|oalogin|ticket|ssologin)(?:\/|\?|$|\.)/i.test(n) || /\/transit\/agent(?:\/|\?|$)/i.test(n) || /(?:^|[?&])(?:ssotoken|sso_token|ticket|authcode)=/i.test(e.search) && !/(?:^|[?&#/])(?:requestid|detail|id)=/i.test(e.hash));
	} catch {
		return !1;
	}
}
function rn(e) {
	let t = (e || "").trim();
	if (!t || !/^https?:\/\//i.test(t)) return "";
	try {
		return new URL(t).hostname.toLowerCase();
	} catch {
		return "";
	}
}
function an(e, t) {
	let n = rn(e), r = rn(t);
	return !!(n && r && n === r);
}
function on(e) {
	return e.startsWith("chrome://") || e.startsWith("chrome-extension://") || e.startsWith("edge://") || e.startsWith("brave://") || e.startsWith("devtools://") || e.startsWith("about:newtab");
}
function sn(e, t) {
	if (e.id === void 0 || e.id === t.targetTabId) return !1;
	if (e.openerTabId !== void 0) return e.openerTabId === t.targetTabId;
	if (t.hasPendingManagedCreate) return !1;
	let n = (e.pendingUrl || e.url || "").trim().toLowerCase();
	if (on(n)) return !1;
	let r = n === "" || n === "about:blank", i = an(t.targetUrl, n);
	return t.targetWindowId === void 0 || e.windowId === void 0 || e.windowId === t.targetWindowId ? !!(t.targetTabIndex !== void 0 && e.index !== void 0 && e.index === t.targetTabIndex + 1 || r || i) : r || i;
}
function cn(e, t) {
	if (e.id === void 0 || e.id === t.targetTabId || t.hasPendingManagedCreate || t.targetWindowId !== void 0 && e.windowId !== void 0 && e.windowId !== t.targetWindowId) return !1;
	let n = (e.pendingUrl || e.url || "").trim().toLowerCase();
	return on(n) ? !1 : n === "" || n === "about:blank" || an(t.targetUrl, n);
}
function ln(e) {
	let t = Object.keys(e.fields || {}).length, n = !!(e.body || "").trim();
	return U(e.finalUrl, e.rule) && t === 0 ? {
		valid: !1,
		diagnostic: e.portalDiagnostic || "打开的页面仍停留在来源列表页，未成功跳转到详情页"
	} : e.configuredFieldCount > 0 && t === 0 ? {
		valid: !1,
		diagnostic: "详情页未匹配到任何已配置的详情字段，已跳过以防非详情页内容污染"
	} : t === 0 && !n ? {
		valid: !1,
		diagnostic: "详情页未提取到有效字段或正文内容"
	} : { valid: !0 };
}
var un = [
	"id",
	"affairId",
	"objectId",
	"requestId",
	"requestid",
	"taskId",
	"workItemId",
	"billCode",
	"appName"
];
function dn(e) {
	if (!e) return;
	let t = {}, n = Object.keys(e), r = [...un.filter((t) => Object.prototype.hasOwnProperty.call(e, t)), ...n.filter((e) => !un.includes(e))];
	for (let n of r) {
		if (Object.keys(t).length >= 16) break;
		let r = String(e[n] ?? "").trim();
		!r || r.length > 240 || (t[n] = r);
	}
	return Object.keys(t).length > 0 ? t : void 0;
}
function fn(e, t, n, r) {
	let i = /* @__PURE__ */ new Map();
	for (let e of n || []) {
		let t = (e.text || "").trim();
		t && !i.has(t) && i.set(t, e);
	}
	let a = {};
	for (let n of (t || []).slice(0, 200)) {
		let t = (n || "").trim();
		if (!t) continue;
		let o = i.get(t), s = r?.[t], c = o?.detailUrl || s?.detailUrl, l = dn(o?.fields) || s?.sourceFields, u = (o?.title || s?.title || t).trim().slice(0, 180);
		a[t] = {
			itemId: s?.itemId || Zt(e, {
				text: t,
				detailUrl: c,
				fields: o?.fields || l
			}),
			title: u,
			...c ? { detailUrl: c } : {},
			...l ? { sourceFields: l } : {},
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
function pn(e, t, n) {
	let r = [], i = [], a = /* @__PURE__ */ new Set();
	for (let o of t || []) {
		let t = (o || "").trim();
		if (!t) continue;
		let s = n?.[t], c = s?.itemId || Zt(e, { text: t });
		a.has(c) || (a.add(c), r.push(c), i.push((s?.title || t).slice(0, 180)));
	}
	return {
		removed_item_ids: r,
		removed_item_titles: i
	};
}
function mn(e, t = "", n = 0, r = {}) {
	if (n > 2) return r;
	for (let [i, a] of Object.entries(e)) {
		if (Object.keys(r).length >= 45) break;
		if (a == null) continue;
		let e = t ? `${t}.${i}` : i;
		if (typeof a == "string" || typeof a == "number" || typeof a == "boolean") {
			let t = String(a).trim();
			t && (r[e] = t.slice(0, 500));
		} else typeof a == "object" && !Array.isArray(a) && mn(a, e, n + 1, r);
	}
	return r;
}
function hn(e) {
	let t = (e || "").trim();
	return t ? !!(/^https?:\/\//i.test(t) || t.startsWith("/") && !t.startsWith("//") && t.length > 1 || t.startsWith("//") && t.length > 4) : !1;
}
function gn(e, t, n) {
	let r = (n || "").trim(), i = (e) => {
		let t = (e || "").trim();
		if (!t || t.startsWith("#") || /^javascript:/i.test(t)) return "";
		if (/^https?:\/\//i.test(t)) return t;
		if (r && hn(t)) {
			let e = Ot(t, r);
			return /^https?:\/\//i.test(e) ? e : "";
		}
		return "";
	};
	if (e && t?.trim()) {
		let n = i(Xt(e.fields, t));
		if (n) return n;
	}
	if (e?.detailUrl) {
		let t = i(e.detailUrl);
		if (t) return t;
	}
	if (e?.fields) for (let t of Ht) {
		let n = Xt(e.fields, t);
		if (!n) continue;
		let r = i(n);
		if (r) return r;
	}
	return "";
}
function _n(e, t) {
	if (e == null) return "";
	if (typeof e == "string" || typeof e == "number" || typeof e == "boolean") return String(e).trim();
	if (typeof e == "object") {
		let n = e;
		if (t && t.trim()) {
			let e = t.split(",").map((e) => e.trim()).filter(Boolean).map((e) => g(n, e)).filter((e) => e != null && String(e).trim() !== "").map((e) => String(e).trim());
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
function vn(e, t, n) {
	if (!Array.isArray(e)) return [];
	let r = [], i = /* @__PURE__ */ new Set();
	return e.forEach((e, a) => {
		let o = _n(e, t);
		if (o && !i.has(o)) {
			if (i.add(o), e && typeof e == "object" && !Array.isArray(e)) {
				let t = mn(e), i = "";
				for (let e of Vt) {
					let n = Xt(t, e);
					if (n) {
						i = n;
						break;
					}
				}
				i ||= o;
				let s = gn({ fields: t }, void 0, n);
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
function yn(e, t) {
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
function bn(e) {
	return !!(e.matchUrlPattern?.trim() || e.matchKeyword?.trim() || e.matchField?.trim() || e.matchFieldPattern?.trim());
}
function xn(e, t) {
	let n = (e || "").trim();
	if (!n || n.startsWith("#") || /^javascript:/i.test(n)) return "";
	let r = !1, i = n.replace(/\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}/g, (e, n) => {
		let i = n.trim(), a = Xt(t.fields, i);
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
function Sn(e, t, n = !1) {
	let r = (e || "").trim();
	if (!r) return "";
	let i = !1, a = r.replace(/\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}/g, (e, r) => {
		let a = Xt(t, r.trim());
		return a ? n ? JSON.stringify(a).slice(1, -1) : a : (i = !0, "");
	});
	return i ? "" : a;
}
function Cn(e, t, n = !0) {
	let r = {}, i = (e || "").trim(), a = (t || "").trim();
	if (!i || !a) return r;
	if (r[i] = a, n && a.includes("?")) try {
		new URL(a, "http://sentinel.local").searchParams.forEach((e, t) => {
			t && e && (r[`${i}.${t}`] = e);
		});
	} catch {}
	return r;
}
function wn(e, t) {
	if (!e || e.length === 0) return null;
	let n = [
		t.itemText || "",
		t.title || "",
		...Object.entries(t.fields || {}).map(([e, t]) => `${e} ${t}`)
	].filter(Boolean).join(" "), r = (e) => gn({
		detailUrl: t.detailUrl,
		fields: t.fields || {}
	}, e.linkField, t.pageUrl) || (e.detailUrlTemplate?.trim() ? xn(e.detailUrlTemplate, t) : ""), i = e.filter(bn), a = e.filter((e) => !bn(e));
	for (let e of i) {
		let i = r(e);
		if ((!e.matchUrlPattern?.trim() || i && f(i, e.matchUrlPattern)) && (!e.matchKeyword?.trim() || yn(n, e.matchKeyword))) {
			if (e.matchField?.trim()) {
				let n = Xt(t.fields, e.matchField);
				if (!n || e.matchFieldPattern?.trim() && !yn(n, e.matchFieldPattern)) continue;
			} else if (e.matchFieldPattern?.trim() && !yn(Object.values(t.fields || {}).join(" "), e.matchFieldPattern)) continue;
			return {
				profile: e,
				resolvedDetailUrl: i
			};
		}
	}
	if (a.length > 0) {
		let e = a[0];
		return {
			profile: e,
			resolvedDetailUrl: r(e)
		};
	}
	return null;
}
var Tn = /* @__PURE__ */ new Set(/* @__PURE__ */ "id.objectid.subobjectid.affairid.affairread.attachment.hasattachments.hasattachment.g_l_index.dealtime.completetime.expectedprocesstime.importance.objectstate.substate.state.top.istop.workflow.templateid.subapp.app.bodytype.extprops.isdelete.deleted.read.isread.readflag.finish.isfinish.archived.isarchived.track.istrack.overtime.isovertime.hasten.hastentimes.urgent.nodepolicy.identifier.addition.sort.order.version.rowindex.rownum.__typename.avatar.icon.photo.preapprover.forwardmember.receiveaccountid.accountid.orgaccountid.formid.formrecordid.formappmainid.activityid.processid.caseid.memberid.senderid.startmemberid.startdepartmentid.tenantid.corpid.appid.userid.deptid.orgid.creatorid.updaterid.modifierid.backfromid.flag.flags.mask.bitmask".split(".")), En = {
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
function Dn(e) {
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
	return En[i.toLowerCase().replace(/[^a-z0-9]/g, "")] || i;
}
function On(e, t) {
	let n = e.trim();
	if (!n) return !0;
	let r = n.toLowerCase();
	if (Tn.has(r) || n.startsWith("_") || r.startsWith("g_l_") || /(?:Id|ID)$/.test(n) || /(?:^|[_.-])id$/i.test(n)) return !0;
	if (/^[a-zA-Z0-9_.-]+$/.test(n)) {
		let e = t.trim().toLowerCase();
		if (e === "true" || e === "false" || e === "null" || e === "undefined" || e === "[object object]" || /^-?\d{10,}$/.test(t.trim())) return !0;
	}
	return !1;
}
function kn(e, t) {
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
		let r = Dn(t);
		r === null ? On(t, e) || i(t, e) : r && i(r, e);
	}
	return n;
}
function An(e) {
	try {
		let t = new URL(e.trim()), n = t.pathname.replace(/\/+$/, "") || "/";
		return `${t.origin.toLowerCase()}${n}`;
	} catch {
		return "";
	}
}
function jn(e) {
	try {
		let t = new URL(e.trim()).hash || "";
		return t.startsWith("#/") ? t.split("?")[0].replace(/\/+$/, "").toLowerCase() : "";
	} catch {
		return "";
	}
}
function Mn(e, t) {
	let n = jn(e);
	if (!n) return !1;
	let r = jn(t);
	return !!(r && n !== r || !r && /\/(?:detail|summary|view|form|approve|approval|ticket|doc|task)\b/i.test(n));
}
function Nn(e, t) {
	if (!e || !t) return !1;
	if (e === t) return !0;
	if (!e.startsWith(`${t}/`)) return !1;
	let n = t.indexOf("/", t.indexOf("://") + 3), r = n >= 0 ? t.slice(n).toLowerCase() : "/";
	if (!r || r === "/") return !1;
	let i = e.slice(t.length + 1).toLowerCase();
	return /(?:^|\/)(?:detail|summary|view|form|approve|approval|ticket|doc|workflow|req)(?:\/|$)/i.test(i) ? !1 : /(?:^|\/)(?:portal|home|index|main|workspace|dashboard|workbench)$/i.test(r) ? !0 : /(?:^|\/)(?:portal|spacemenu|menu|home|index|list|todo|pending|inbox|dashboard|workbench|workspace)(?:\/|$)/i.test(i);
}
function U(e, t) {
	let n = (e || "").trim();
	if (!n) return !0;
	if (!t) return !1;
	let r = (t.drilldownProfiles || []).filter((e) => !!e.matchUrlPattern?.trim());
	if (r.some((e) => f(n, e.matchUrlPattern))) return !1;
	let i = An(n), a = (t.targetUrl || "").trim();
	if (i && a && /^https?:\/\//i.test(a)) {
		let e = An(a);
		if (e && Nn(i, e) && !Mn(n, a)) return !0;
	}
	let o = (t.urlPattern || "").trim();
	if (o && o !== "*" && o !== "<all_urls>") {
		let e = o.replace(/\*+$/, "").trim(), t = a || (e && /^https?:\/\//i.test(e) ? e : "");
		if (t && Mn(n, t)) return !1;
		if (r.length > 0 && f(n, o)) return !0;
		if (i && e && /^https?:\/\//i.test(e) && !e.includes("*")) {
			let t = An(e);
			if (t && Nn(i, t)) return !0;
		}
	}
	return !1;
}
function Pn(e) {
	return e === "fill" || e === "wait" || e === "click" || e === "select" ? e : "click";
}
function Fn(e) {
	return e === "api_replay" ? "api_replay" : "dom_steps";
}
function In(e) {
	return e === "primary" || e === "danger" || e === "default" ? e : "default";
}
function Ln(e) {
	let t = Pn(e.type), n = {
		type: t,
		optional: !!e.optional
	};
	if (t === "wait") return n.ms = Math.max(0, Math.min(15e3, Number(e.ms) || 300)), n;
	n.selector = String(e.selector || "").trim();
	let r = String(e.field_key || "").trim();
	if (r && (n.field_key = r), t === "fill" || t === "select") {
		let r = t === "select" ? "static" : "user_input";
		n.value_from = e.value_from === "static" || e.value_from === "user_input" || e.value_from === "form_field" ? e.value_from : r, (n.value_from === "static" || n.value_from === "form_field" || e.static_value) && (n.static_value = String(e.static_value || ""));
	}
	return n;
}
function Rn(e) {
	let t = Fn(e.kind), n = (Array.isArray(e.steps) ? e.steps : []).filter((e) => !!(e && typeof e == "object")).map((e) => Ln(e)), r = e.api_replay || e.apiReplay, i;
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
		id: String(e.id || Ut("act")).trim(),
		label: String(e.label || "").trim(),
		kind: t,
		style: In(e.style),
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
function zn(e) {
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
		})), n = (e.actions || []).filter((e) => e.label?.trim() || e.steps?.length > 0 || e.api_replay?.url?.trim()).map((e) => Rn(e)), r = (e.detailUrlTemplate || "").trim();
		return {
			id: (e.id || "").trim() || Ut("sub"),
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
				refresh_interval_min: Jt(e.refreshIntervalMin)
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
function Bn(e) {
	return (e || []).map(zn);
}
function Vn(e) {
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
	let r = Rn(n), i = typeof t.user_input == "string" ? t.user_input : "", a = i.trim() ? i : r.default_input || "", o = Kt(t.form_values), s = V(t.form_fields);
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
	} else if (Hn(r, a, o, s).length === 0) return {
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
			...Object.keys(o).length > 0 ? { form_values: o } : {},
			...s.length > 0 ? { form_fields: s } : {},
			auth_redirect_patterns: typeof t.auth_redirect_patterns == "string" ? t.auth_redirect_patterns.trim() : void 0
		}
	};
}
function Hn(e, t = "", n, r) {
	let i = (e.steps || []).map((e) => Ln(e)), a = i.some((e) => e.type === "fill"), o = t.trim() ? t : e.default_input || "", s = Kt(n), c = V(r), l = Object.entries(s), u = [...i];
	if (l.length > 0) {
		let e = /* @__PURE__ */ new Map(), t = /* @__PURE__ */ new Map();
		for (let n of c) e.set(n.key.toLowerCase(), n), n.label && e.set(n.label.toLowerCase(), n), n.selector && t.set(n.selector.trim(), n);
		let n = /* @__PURE__ */ new Map();
		for (let [e, t] of l) n.set(e.toLowerCase(), {
			key: e,
			value: t
		});
		let r = /* @__PURE__ */ new Set();
		u = u.map((e) => {
			if (e.type !== "select") return e;
			let i = (e.field_key || "").trim().toLowerCase(), a = i ? n.get(i) : void 0;
			if (!a && e.selector) {
				let r = t.get(e.selector.trim());
				r && (a = n.get(r.key.toLowerCase()) || (r.label ? n.get(r.label.toLowerCase()) : void 0));
			}
			return !a && e.selector && (a = n.get(e.selector.trim().toLowerCase())), a ? (r.add(a.key.toLowerCase()), {
				...e,
				field_key: a.key,
				value_from: "form_field",
				static_value: a.value,
				optional: !1
			}) : e;
		});
		let i = [];
		for (let [t, n] of l) {
			let a = t.toLowerCase();
			if (r.has(a)) continue;
			let o = e.get(a);
			i.push({
				type: "select",
				selector: o?.selector || "",
				field_key: o?.key || t,
				value_from: "form_field",
				static_value: n,
				optional: !1
			});
		}
		if (i.length > 0) {
			let e = u.findIndex((e) => e.type === "click");
			u = e >= 0 ? [
				...u.slice(0, e),
				...i,
				...u.slice(e)
			] : [...i, ...u];
		}
	}
	return !a && e.input_selector?.trim() && (e.requires_input || o.trim()) ? [{
		type: "fill",
		selector: e.input_selector.trim(),
		value_from: "user_input",
		optional: !e.requires_input
	}, ...u] : u;
}
function Un(e, t, n, r, i) {
	let a = x(e, t, n, r, i);
	if (a) return a;
	let o = (e || "").toLowerCase(), s = (t || "").toLowerCase();
	if (s && !o) {
		let e = (i || "login,signin,sso,cas/login,oauth,authorize,auth/login,passport").split(",").map((e) => e.trim().toLowerCase()).filter(Boolean);
		for (let t of e) if (s.includes(t)) return `当前页面位于登录地址（匹配 ${t}）`;
	}
	return null;
}
var Wn = 12e4, Gn = 9e4, Kn = 9e4;
function qn(e, t = Date.now(), n = 1) {
	if (!e || e.periodInMinutes !== n) return !0;
	let r = typeof e.scheduledTime == "number" ? e.scheduledTime : 0;
	return r <= 0 || r < t - Wn;
}
function Jn(e, t, n = Date.now()) {
	if (!e.enabled || !e.scheduleEnabled) return !1;
	let r = Math.max(1, e.scheduleIntervalMin || 5) * 60 * 1e3;
	return n - (t?.lastCheckedAt || 0) >= r - 1e4;
}
function Yn(e, t = Date.now(), n = Gn) {
	if (!e || e <= 0) return !1;
	let r = t - e;
	return r >= 0 && r < n;
}
function Xn(e, t, n) {
	if (!n || Yn(e?.inProgressSince, t)) return !1;
	let r = e?.lastTickAt || 0;
	return !r || t - r >= Kn;
}
async function Zn(e, t, n) {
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
async function Qn(e, t = {}, n = 12e3) {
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
function $n() {
	return {
		astrorderAgent: {
			enabled: !1,
			mode: "existing",
			sessionKey: "",
			agentId: "",
			workspace: "",
			bot: "",
			sessionTitle: "[哨兵] {{rule.name}}",
			promptTemplate: "【网页哨兵 · {{rule.name}}】\n页面：{{page.title}}\n链接：{{page.url}}\n摘要：{{diff.summary}}\n\n新增条目：\n{{diff.added}}\n\n请帮我梳理核心变化、潜在风险并给出处理建议。",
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
function er(e) {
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
		actions: $n(),
		createdAt: t,
		updatedAt: t,
		...e
	};
}
var tr = {
	setTimeout: (e, t) => globalThis.setTimeout(e, t),
	clearTimeout: (e) => globalThis.clearTimeout(e),
	setInterval: (e, t) => globalThis.setInterval(e, t),
	clearInterval: (e) => globalThis.clearInterval(e),
	now: () => Date.now()
};
function nr(e) {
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
function rr(e) {
	return !!(e && typeof e.then == "function");
}
function ir(e) {
	let t = e.command && typeof e.command == "object" ? e.command : e, n = typeof t.id == "string" ? t.id.trim() : "", r = typeof t.action == "string" ? t.action.trim() : "";
	return !n || !r ? null : {
		id: n,
		action: r,
		payload: t.payload && typeof t.payload == "object" ? t.payload : void 0,
		created_at: typeof t.created_at == "string" && t.created_at.trim() ? t.created_at.trim() : (/* @__PURE__ */ new Date()).toISOString(),
		expires_at: typeof t.expires_at == "string" && t.expires_at.trim() ? t.expires_at.trim() : void 0
	};
}
function ar(e) {
	return `${(e.serverUrl || "").trim().replace(/\/+$/, "")}::${(e.pairingToken || "").trim()}`;
}
var or = class {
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
			...tr,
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
		let t = ar(e), n = !!(e.serverUrl?.trim() && e.pairingToken?.trim());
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
		let n = (t.pairingToken || "").trim(), r = nr(t.serverUrl);
		if (!r || !n) return;
		let i = ar(t);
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
				rr(t) ? (async () => {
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
			if (r === "welcome") {
				this.authenticated = !0, this.reconnectAttempt = 0, this.consecutiveOpenFailures = 0, this.authPausedKey = null, this.clearPongWatchdog(), this.sendCatalogOnWelcome(o);
				try {
					this.options.onConnected?.();
				} catch {}
			} else if (r === "pong") this.clearPongWatchdog();
			else if (r === "command") {
				let e = ir(n);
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
			rr(e) ? (async () => {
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
				rr(e) ? (async () => {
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
}, sr = "web-sentinel-patrol", cr = "web-sentinel-remote-bridge", lr = "ws_notif_url_", ur = "ws-root", dr = "ws-clip-agent", fr = "ws-clip-todo", pr = "ws-clip-im", mr = "ws-pick-new";
function hr() {
	try {
		return chrome.runtime.getManifest().version || "2.3.2";
	} catch {
		return "2.3.2";
	}
}
var W = new or({
	getSettings: P,
	getTabs: () => Mi(),
	getCatalogRules: async () => Bn(await F()),
	getVersion: hr,
	onCommand: async (e, t, n) => {
		await Ii(await P(), e, {
			reportProgress: t,
			sendResult: n
		});
	},
	postResultFallback: (e, t, n) => de(e, t, n),
	syncCatalogFallback: (e, t) => ie(e, t),
	onConnected: () => {
		Lr("auto", 0);
	},
	onHttpFallback: () => {
		Li();
	}
});
async function gr(e = !1) {
	try {
		let t = await chrome.alarms.get(sr), n = Date.now();
		if (e || qn(t, n, 1)) {
			t && await chrome.alarms.clear(sr).catch(() => {}), await chrome.alarms.create(sr, {
				delayInMinutes: e ? .5 : 1,
				periodInMinutes: 1
			});
			let r = (await chrome.alarms.get(sr).catch(() => void 0))?.scheduledTime || n + 6e4;
			return await Ue({ nextAlarmAt: r }).catch(() => {}), r;
		}
		return t?.scheduledTime;
	} catch {
		return;
	}
}
async function _r() {
	try {
		await chrome.alarms.get(cr) || await chrome.alarms.create(cr, {
			delayInMinutes: .5,
			periodInMinutes: .5
		});
	} catch {
		try {
			await chrome.alarms.create(cr, {
				delayInMinutes: 1,
				periodInMinutes: 1
			});
		} catch {}
	}
}
async function vr() {
	try {
		await chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: !0 });
	} catch {}
	await gr(), await _r();
	try {
		await chrome.contextMenus.removeAll(), chrome.contextMenus.create({
			id: ur,
			title: "星序网页哨兵",
			contexts: [
				"page",
				"selection",
				"link"
			]
		}), chrome.contextMenus.create({
			id: dr,
			parentId: ur,
			title: "投喂当前内容给星序 Agent",
			contexts: [
				"page",
				"selection",
				"link"
			]
		}), chrome.contextMenus.create({
			id: fr,
			parentId: ur,
			title: "写入星序「待我决策」个人待办",
			contexts: [
				"page",
				"selection",
				"link"
			]
		}), chrome.contextMenus.create({
			id: pr,
			parentId: ur,
			title: "转发到微信 / 钉钉 / Telegram",
			contexts: [
				"page",
				"selection",
				"link"
			]
		}), chrome.contextMenus.create({
			id: mr,
			parentId: ur,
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
		await vr(), W.ensureConnected({ force: !0 }), kr(), Lr("auto", 0), await Si("startup");
	})();
}), chrome.runtime.onStartup.addListener(() => {
	(async () => {
		await vr(), W.ensureConnected({ force: !0 }), kr(), Lr("auto", 0), await Si("startup");
	})();
}), chrome.action.onClicked.addListener((e) => {
	e.windowId !== void 0 && chrome.sidePanel.open({ windowId: e.windowId }).catch(() => {});
}), chrome.notifications.onClicked.addListener((e) => {
	(async () => {
		let t = lr + e, n = (await chrome.storage.local.get(t))[t], r = typeof n == "string" ? n : n && typeof n == "object" && typeof n.url == "string" ? n.url : "", i = n && typeof n == "object" && typeof n.urlPattern == "string" ? n.urlPattern.trim() : "";
		await chrome.storage.local.remove(t), await chrome.notifications.clear(e);
		let a = r.trim(), o = a.split("#")[0], s = (await chrome.tabs.query({})).find((e) => !e.url || !/^https?:\/\//i.test(e.url) ? !1 : !!(a && (e.url === a || o && e.url.startsWith(o)) || i && i !== "*" && f(e.url, i)));
		s && s.id !== void 0 ? (await chrome.tabs.update(s.id, { active: !0 }), s.windowId !== void 0 && await chrome.windows.update(s.windowId, { focused: !0 })) : /^https?:\/\//i.test(a) && await chrome.tabs.create({
			url: a,
			active: !0
		});
	})();
});
async function yr(e, t, n, r) {
	let i = `ws_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`, a = (n || "").trim(), o = (r || "").trim();
	(a || o) && await chrome.storage.local.set({ [lr + i]: {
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
async function br(e, t, n = !1) {
	if (e !== void 0) try {
		await chrome.tabs.sendMessage(e, {
			type: "SENTINEL_TOAST",
			message: t,
			isError: n
		});
	} catch {}
}
async function xr(e) {
	let t = new Uint8Array(await e.arrayBuffer()), n = "", r = 32768;
	for (let e = 0; e < t.length; e += r) n += String.fromCharCode(...t.subarray(e, e + r));
	return `data:${e.type || "image/jpeg"};base64,${btoa(n)}`;
}
async function Sr(e, t) {
	if (!e || !t || t.width < 16 || t.height < 16 || typeof OffscreenCanvas > "u" || typeof createImageBitmap > "u") return e;
	try {
		let n = await (await fetch(e)).blob(), r = await createImageBitmap(n);
		try {
			let n = t.viewportWidth > 0 ? r.width / t.viewportWidth : t.dpr || 1, i = t.viewportHeight > 0 ? r.height / t.viewportHeight : t.dpr || 1, a = Math.max(0, Math.min(r.width - 1, Math.round(t.x * n))), o = Math.max(0, Math.min(r.height - 1, Math.round(t.y * i))), s = Math.min(r.width - a, Math.max(1, Math.round(t.width * n))), c = Math.min(r.height - o, Math.max(1, Math.round(t.height * i)));
			if (s < 16 || c < 16) return e;
			let l = new OffscreenCanvas(s, c), u = l.getContext("2d");
			return u ? (u.drawImage(r, a, o, s, c, 0, 0, s, c), await xr(await l.convertToBlob({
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
async function Cr(e, t) {
	try {
		let n = await chrome.tabs.captureVisibleTab(e ?? chrome.windows.WINDOW_ID_CURRENT, {
			format: "jpeg",
			quality: 85
		});
		return n ? t ? await Sr(n, t) : n : "";
	} catch {
		return "";
	}
}
async function wr() {
	await chrome.offscreen.hasDocument?.().catch(() => !1) || await chrome.offscreen.createDocument({
		url: "offscreen/offscreen.html",
		reasons: [chrome.offscreen.Reason.DOM_PARSER],
		justification: "Parse HTML pages for Web Sentinel patrols and detail-page scraping"
	});
}
async function Tr(e, t, n, r = !1) {
	await wr();
	let i = await chrome.runtime.sendMessage({
		type: "OFFSCREEN_PARSE_SCRAPE_FIELDS",
		html: e,
		baseUrl: t,
		fields: n,
		autoExtractBody: r
	});
	return i?.ok && i.values ? i.values : {};
}
async function Er(e, t, n = "") {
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
var Dr = !1, Or = !1;
async function kr() {
	if (Dr) Or = !0;
	else {
		Dr = !0;
		try {
			do {
				Or = !1;
				let [e, t] = await Promise.all([P(), F()]);
				if (!e.serverUrl?.trim() || !e.pairingToken?.trim()) break;
				await W.syncCatalog(Bn(t), e);
			} while (Or);
		} catch {} finally {
			Dr = !1;
		}
	}
}
var Ar = 600, jr = Promise.resolve(), Mr = null, Nr = null, Pr = {
	push: 1,
	auto: 2,
	pull: 3
}, Fr = {
	getSettings: P,
	getRules: F,
	getScrapeTasks: Je,
	getAutoClickRules: rt,
	getMeta: st,
	saveMeta: ct,
	applyLocal: lt,
	fetchRemote: fe,
	pushRemote: pe
};
function Ir(e) {
	Mr !== null && (clearTimeout(Mr), Mr = null, Nr = null);
	let t = jr.then(() => St(Fr, { mode: e }));
	return jr = t.then(() => void 0, () => void 0), t;
}
function Lr(e, t = Ar) {
	(!Nr || Pr[e] > Pr[Nr]) && (Nr = e), Mr !== null && (clearTimeout(Mr), Mr = null);
	let n = () => {
		let t = Nr || e;
		Nr = null, Mr = null, Ir(t).catch(() => {});
	};
	t <= 0 ? n() : Mr = setTimeout(n, t);
}
chrome.storage.onChanged.addListener((e, t) => {
	if (t === "local" && (e.ws_settings_v1 && W.handleSettingsChanged(), (e.ws_rules_v1 || e.ws_settings_v1) && kr(), !e.ws_config_sync_meta_v1)) {
		if (e.ws_rules_v1 || e.ws_scrape_tasks_v1 || e.ws_auto_click_rules_v1) Lr("push");
		else if (e.ws_settings_v1) {
			let t = mt(dt(e.ws_settings_v1.oldValue)), n = mt(dt(e.ws_settings_v1.newValue));
			Lr(t === n ? "auto" : "push", t === n ? 0 : Ar);
		}
	}
});
async function Rr(e, t, n, r, i) {
	let a = (await I())[e.id] || { triggerCount: 0 }, o = Date.now();
	if (a.lastAuthAlertAt && o - a.lastAuthAlertAt < 18e5) {
		await Be(e.id, {
			...a,
			lastCheckedAt: o,
			lastStatus: "auth_expired",
			lastError: t
		});
		return;
	}
	await Be(e.id, {
		...a,
		lastCheckedAt: o,
		lastAuthAlertAt: o,
		lastStatus: "auth_expired",
		lastError: t
	});
	let s = [], c = new Date(o).toISOString();
	if (i.pairingToken.trim()) try {
		await re(i, {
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
	e.actions.browserNotification.enabled && (await yr(`登录态已过期 · ${e.name}`, `${t}（点击重新登录）`, n, e.urlPattern), s.push({
		channel: "浏览器通知",
		ok: !0,
		detail: "已弹窗提醒"
	})), await Ge({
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
	}), await qe(await Ke() + 1);
}
function G(e) {
	return !!(e && /^https?:\/\//i.test(e.trim()));
}
async function K(e, t = 15e3, n) {
	let r = Date.now() + Math.max(2e3, t), i = async (t) => {
		let n = await chrome.tabs.get(e).catch(() => null);
		return n ? n.status === "complete" && G(n.url) || t <= 0 ? n : await new Promise((n) => {
			let r = !1, i = (e) => {
				r || (r = !0, clearTimeout(s), chrome.tabs.onUpdated.removeListener(a), chrome.tabs.onRemoved.removeListener(o), n(e));
			}, a = (t, n, r) => {
				t === e && r.status === "complete" && G(r.url) && i(r);
			}, o = (t) => {
				t === e && i(null);
			}, s = setTimeout(() => {
				chrome.tabs.get(e).then(i, () => i(null));
			}, t);
			chrome.tabs.onUpdated.addListener(a), chrome.tabs.onRemoved.addListener(o), chrome.tabs.get(e).then((e) => {
				e && e.status === "complete" && G(e.url) && i(e);
			}, () => i(null));
		}) : null;
	}, a = null;
	for (let t = 0; t < 6; t++) {
		let t = r - Date.now();
		if (t <= 0) break;
		let o = await i(t);
		if (!o) return null;
		a = o;
		let s = o.url || "", c = !!n?.shouldKeepWaiting?.(s), l = Math.min(c ? n?.maxHoldMs ?? 5500 : 350, Math.max(0, r - Date.now()));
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
		if (a = u, u.status === "complete" && G(u.url) && u.url === s) return u;
	}
	return a;
}
async function zr(e) {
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
async function q(e, t, n, r = 8e3) {
	try {
		return await Zn(chrome.tabs.sendMessage(e, n, { frameId: t }), r, "页面帧通信");
	} catch (i) {
		let a = i instanceof Error ? i.message : String(i);
		if (/receiving end does not exist|could not establish connection|message port closed/i.test(a)) return await chrome.scripting.executeScript({
			target: {
				tabId: e,
				frameIds: [t]
			},
			files: ["content/content.js"]
		}).catch(() => {}), await Zn(chrome.tabs.sendMessage(e, n, { frameId: t }), r, "页面帧通信");
		throw i;
	}
}
async function Br(e, t, n, r = 7500) {
	await $(e).catch(() => {});
	let i = await q(e, 0, {
		type: "SENTINEL_EXTRACT_DETAIL_FIELDS",
		fields: t,
		autoExtractBody: n,
		waitForFieldsMs: r,
		formFieldsBudgetMs: 2400
	}, Math.max(16e3, r + 7e3)).catch(() => void 0), a = { ...i?.values || {} }, o = V(i?.formFields), s = i?.url || "", c = t.filter((e) => !!e.selector?.trim()), l = c.filter((e) => {
		let t = (e.name || "").trim() || e.selector || "详情字段";
		return !(a[t] || "").trim();
	}), u = c.length - l.length, d = n && (a.详情正文 || "").trim().length < 40, f = (await zr(e)).filter((e) => e !== 0);
	if (f.length > 0 && (l.length > 0 || d)) {
		let t = u === 0 && (c.length > 0 || d), n = t ? Math.min(2400, Math.max(1200, Math.floor(r * .35))) : 0, i = t ? Math.max(5500, n + 3e3) : 1800, s = o.length === 0, p = await Promise.all(f.slice(0, 6).map((t) => q(e, t, {
			type: "SENTINEL_EXTRACT_DETAIL_FIELDS",
			fields: l,
			autoExtractBody: d,
			waitForFieldsMs: n,
			extractFormFields: s,
			formFieldsBudgetMs: s ? 1e3 : 0,
			allowSubframe: !0
		}, i).catch(() => void 0)));
		for (let e of p) if (e?.ok) {
			if (e.values) for (let [t, n] of Object.entries(e.values)) {
				let e = (n || "").trim();
				e && (t === "详情正文" ? (a.详情正文 || "").trim().length < e.length && (a.详情正文 = e) : (a[t] || "").trim() || (a[t] = e));
			}
			e.formFields?.length && (o = Gt(o, e.formFields));
		}
	} else if (f.length > 0 && o.length === 0) {
		let t = await Promise.all(f.slice(0, 3).map((t) => q(e, t, {
			type: "SENTINEL_EXTRACT_DETAIL_FIELDS",
			fields: [],
			autoExtractBody: !1,
			waitForFieldsMs: 0,
			formFieldsBudgetMs: 1e3,
			allowSubframe: !0
		}, 1800).catch(() => void 0)));
		for (let e of t) e?.ok && e.formFields?.length && (o = Gt(o, e.formFields));
	}
	return {
		values: a,
		formFields: o,
		url: s
	};
}
async function Vr(e, t) {
	await $(e).catch(() => {});
	let n;
	try {
		n = await q(e, 0, {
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
	let r = (await zr(e)).filter((e) => e !== 0);
	for (let i of r) try {
		let r = await q(e, i, {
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
async function Hr(e, t, n) {
	if (await $(e).catch(() => {}), t.action.kind === "api_replay") return n?.(), await q(e, 0, {
		type: "SENTINEL_EXECUTE_ACTION",
		...t
	}, 3e4);
	if ((await zr(e)).length <= 1) return n?.(), await q(e, 0, {
		type: "SENTINEL_EXECUTE_ACTION",
		...t,
		waitForSelectorsMs: 4500
	}, 3e4);
	let r = Date.now() + 4500, i;
	n?.();
	let a = await q(e, 0, {
		type: "SENTINEL_EXECUTE_ACTION",
		...t,
		waitForSelectorsMs: 1200
	}, 2e4).catch(() => void 0);
	if (a && (a.ok || a.error_code !== "selector_not_found")) return a;
	if (a) i = a;
	else if (!await chrome.tabs.get(e).catch(() => null)) return;
	for (;;) {
		if (!await chrome.tabs.get(e).catch(() => null)) return;
		let n = await zr(e);
		for (let r of n) {
			let n = await q(e, r, {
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
async function Ur(e) {
	if (!e?.active || e.windowId === void 0) return !1;
	let t = await chrome.windows.getLastFocused().catch(() => null);
	return !!(t?.focused && t.id === e.windowId);
}
var Wr = 0;
async function J(e) {
	Wr++;
	try {
		return await chrome.tabs.create(e);
	} finally {
		Wr = Math.max(0, Wr - 1);
	}
}
var Gr = /* @__PURE__ */ new Map(), Kr = /* @__PURE__ */ new Set(), qr = /* @__PURE__ */ new Map(), Jr = /* @__PURE__ */ new Map(), Yr = 6e5;
function Xr(e) {
	let t = (e || "").trim();
	return !!(t && (qr.get(t) || 0) > 0);
}
async function Zr(e, t) {
	let n = (e || "").trim();
	n && qr.set(n, (qr.get(n) || 0) + 1);
	try {
		return await Qr(n, t);
	} finally {
		if (n) {
			let e = (qr.get(n) || 1) - 1;
			e <= 0 ? qr.delete(n) : qr.set(n, e);
		}
	}
}
async function Qr(e, t) {
	let n = (e || "").trim();
	if (!n) return await t();
	let r = Gr.get(n) || Promise.resolve(), i, a = new Promise((e) => {
		i = e;
	}), o = r.then(() => a);
	Gr.set(n, o), await r, Kr.add(n);
	try {
		return await t();
	} finally {
		Kr.delete(n), i(), Gr.get(n) === o && Gr.delete(n);
	}
}
async function $r(e, t) {
	let n = (await I())[e.id]?.lastXhrRequest || null, r = t;
	if (r?.id || (r = Z(e, await chrome.tabs.query({}).catch(() => []))[0]), r?.id !== void 0 && !r.discarded && e.xhrUrlPattern) {
		let t = await Q(r.id, {
			type: "SENTINEL_GET_MATCHING_XHR",
			ruleId: e.id,
			xhrUrlPattern: e.xhrUrlPattern,
			xhrMethod: e.xhrMethod
		}, {
			timeoutMs: 4e3,
			retryInject: !1
		}).catch(() => void 0);
		t?.ok && t.request && (!n || t.request.capturedAt >= n.capturedAt) && (n = t.request);
	}
	return {
		blueprint: n,
		liveTab: r
	};
}
async function ei(e, t, n, r, i) {
	if (i?.id !== void 0 && !i.discarded) try {
		let a = await Q(i.id, {
			type: "SENTINEL_API_REPLAY_FETCH",
			url: e,
			method: t,
			headers: n,
			body: t === "GET" ? void 0 : r
		}, {
			timeoutMs: 1e4,
			retryInject: !0
		});
		if (a && (a.status || 0) > 0) return {
			ok: !!(a.ok || (a.status || 0) >= 200 && (a.status || 0) < 300),
			status: a.status || 0,
			text: a.text || "",
			error: a.error
		};
	} catch {}
	try {
		let i = {
			method: t,
			credentials: "include",
			redirect: "follow",
			headers: n
		};
		t !== "GET" && r !== void 0 && (i.body = r);
		let a = await Qn(e, i, 1e4);
		return {
			ok: a.ok,
			status: a.status,
			text: await a.text()
		};
	} catch (e) {
		return {
			ok: !1,
			status: 0,
			text: "",
			error: e instanceof Error ? e.message : String(e)
		};
	}
}
async function ti(e, t, n, r) {
	if (e.captureMode !== "xhr" || !e.xhrJsonPath) return;
	let { blueprint: i, liveTab: a } = await $r(e, r);
	if (!i?.url) return;
	let o = (i.method || "GET").toUpperCase() === "POST" ? "POST" : "GET", s = await ei(i.url, o, i.headers || {}, i.body, a);
	if (s.ok && s.text) try {
		let r = g(JSON.parse(s.text), e.xhrJsonPath), o = k(e, a?.url, i.url) || e.targetUrl || "", c = vn(r, e.xhrItemField, o), l = (n || "").trim().toLowerCase();
		for (let n of c) {
			let r = Zt(e.id, {
				text: n.text,
				detailUrl: n.detailUrl,
				fields: n.fields
			}), i = (n.title || n.text || "").trim().toLowerCase();
			if (t && r === t || l && i && (i === l || i.includes(l) || l.includes(i))) return dn(n.fields);
		}
	} catch {}
}
async function ni(e, t, n, r) {
	let i = t.detailUrlResolveSteps;
	if (!i || i.length === 0) return { url: "" };
	let a = {};
	for (let [e, t] of Object.entries(n || {})) t && (a[e] = String(t));
	let { blueprint: o, liveTab: s } = await $r(e, r), c = {};
	for (let [e, t] of Object.entries(o?.headers || {})) {
		let n = e.toLowerCase();
		t && n !== "content-length" && n !== "host" && n !== "origin" && n !== "referer" && n !== "cookie" && (c[e] = t);
	}
	let l = "", u = k(e, s?.url, o?.url) || e.targetUrl || "";
	for (let e = 0; e < i.length; e++) {
		let t = i[e], n = Sn(t.url, a, !1);
		if (!n) return {
			url: "",
			error: `跳转解析步骤 ${e + 1} 缺少模板变量`
		};
		let r = n;
		if (!/^https?:\/\//i.test(r) && u && /^https?:\/\//i.test(u)) try {
			r = new URL(r, u).href;
		} catch {
			return {
				url: "",
				error: `跳转解析步骤 ${e + 1} URL 无效`
			};
		}
		let o = (t.method || (t.body ? "POST" : "GET")).toUpperCase() === "POST" ? "POST" : "GET", d = { ...c };
		if (o === "GET") for (let e of Object.keys(d)) e.toLowerCase() === "content-type" && delete d[e];
		else Object.keys(d).some((e) => e.toLowerCase() === "content-type") || (d["Content-Type"] = "application/json");
		for (let [e, n] of Object.entries(t.headers || {})) d[e] = n;
		let f = t.body ? Sn(t.body, a, !0) : void 0;
		if (t.body && !f) return {
			url: "",
			error: `跳转解析步骤 ${e + 1} 请求体缺少变量`
		};
		let p = await ei(r, o, d, f, s);
		if (p.status === 401 || p.status === 403) return {
			url: "",
			authExpired: !0,
			error: `跳转解析接口返回 HTTP ${p.status}，请重新登录目标站点`
		};
		if (!p.ok || !p.text) return {
			url: "",
			error: p.error || `跳转解析接口步骤 ${e + 1} 失败（HTTP ${p.status}）`
		};
		let m;
		try {
			m = JSON.parse(p.text);
		} catch {
			return {
				url: "",
				error: `跳转解析接口步骤 ${e + 1} 返回非 JSON 内容`
			};
		}
		let h = g(m, t.extractPath), _ = typeof h == "string" ? h.trim() : h == null ? "" : String(h).trim();
		if (!_) return {
			url: "",
			error: `跳转解析接口步骤 ${e + 1} 未提取到 ${t.extractPath}`
		};
		l = _, t.saveAs && Object.assign(a, Cn(t.saveAs, _, t.parseQueryParams !== !1));
	}
	let d = l;
	if (d && !/^https?:\/\//i.test(d) && u && /^https?:\/\//i.test(u)) try {
		d = new URL(d, u).href;
	} catch {
		d = "";
	}
	return { url: G(d) ? d : "" };
}
async function ri(e, t, n, r, i, a = "", o) {
	let s = (t.fields || []).map((e, t) => ({
		id: e.id || `wdf_${t}`,
		name: e.name,
		selector: e.selector,
		extractType: e.extractType || "text",
		attrName: e.attrName,
		...e.subFields ? { subFields: e.subFields } : {},
		...e.joiner === void 0 ? {} : { joiner: e.joiner },
		...e.maxItems ? { maxItems: e.maxItems } : {}
	})), c = s.filter((e) => !!e.selector?.trim()).length, l = !!(t.autoExtractBody || s.length === 0), u = "", d = "";
	if (t.detailUrlResolveSteps?.length && t.detailMode !== "click_row") {
		let n = await ni(e, t, r?.fields, i);
		if (n.url && H(n.url, e)) d = n.url;
		else if (n.authExpired) return {
			detailUrl: "",
			detailFields: {},
			detailBody: "",
			screenshotBase64: "",
			diagnostic: n.error || "目标页面登录已过期，请先重新登录后重试"
		};
		else n.error && (u = n.error);
	}
	let f = d || (H(n, e) ? n.trim() : ""), p = !!f, m = (r?.title || a || r?.text || "").trim(), h = (t) => U(t, e) || nn(t), g = async (e, t, n) => {
		let r = await chrome.tabs.get(e).catch(() => null);
		return G(r?.url) ? r.url : G(t) ? t : n;
	}, _ = (e) => {
		let t = "", n = {};
		for (let [r, i] of Object.entries(e || {})) i && (r === "详情正文" ? t = i : n[r] = i);
		return {
			fields: n,
			body: t
		};
	};
	if (t.detailMode === "fetch" && p) {
		try {
			let t = await Qn(f, {
				method: "GET",
				credentials: "include",
				redirect: "follow"
			}, 9e3);
			if (t.ok) {
				let n = await t.text(), r = t.url || f, i = e.detectAuthExpiry ? x(f, r, "", n.slice(0, 4e3), e.authRedirectPatterns) : null;
				if (!i) {
					let t = _(await Tr(n, r, s, l)), i = ln({
						finalUrl: r,
						fields: t.fields,
						body: t.body,
						configuredFieldCount: c,
						rule: e,
						portalDiagnostic: "详情请求被重定向回来源列表页，未获取到有效详情字段"
					});
					return i.valid ? {
						detailUrl: H(r, e) ? r : "",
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
				detailUrl: f,
				detailFields: {},
				detailBody: "",
				screenshotBase64: "",
				diagnostic: e instanceof Error ? e.message : "详情页 Fetch 失败"
			};
		}
		return {
			detailUrl: f,
			detailFields: {},
			detailBody: "",
			screenshotBase64: ""
		};
	}
	let v = u;
	if (t.detailMode !== "click_row" && p) {
		let n;
		try {
			if (n = (await J({
				url: f,
				active: !1
			})).id, n !== void 0) {
				let r = await K(n, 18e3, {
					shouldKeepWaiting: h,
					maxHoldMs: 1e4
				}), i = r?.url || f, a = e.detectAuthExpiry ? x(f, i, r?.title || "", "", e.authRedirectPatterns) : null;
				if (a) {
					if (!d && m) v = a;
					else return {
						detailUrl: "",
						detailFields: {},
						detailBody: "",
						screenshotBase64: "",
						diagnostic: a
					};
				} else {
					let a = await Br(n, s, l, 7500), o = _(a.values), u = await g(n, a.url, G(r?.url) ? r.url : i), d = ln({
						finalUrl: u,
						fields: o.fields,
						body: o.body,
						configuredFieldCount: c,
						rule: e,
						portalDiagnostic: "详情标签页最终停留在来源列表页，未提取到详情字段"
					});
					if (d.valid) {
						let n = "";
						return t.captureScreenshot && r?.active && (n = await Cr(r.windowId)), {
							detailUrl: H(u, e) ? u : "",
							detailFields: o.fields,
							formFields: a.formFields,
							detailBody: o.body,
							screenshotBase64: n
						};
					}
					if (v = d.diagnostic || "", !m) return {
						detailUrl: "",
						detailFields: {},
						detailBody: "",
						screenshotBase64: "",
						diagnostic: v
					};
				}
			}
		} catch (e) {
			if (v = e instanceof Error ? e.message : "后台标签页下钻异常", !m) return {
				detailUrl: "",
				detailFields: {},
				detailBody: "",
				screenshotBase64: "",
				diagnostic: v
			};
		} finally {
			n !== void 0 && await chrome.tabs.remove(n).catch(() => {});
		}
	}
	if (t.detailMode === "click_row" || !p || v) {
		let n;
		if (i?.id !== void 0) {
			let e = await chrome.tabs.get(i.id).catch(() => null);
			e?.id !== void 0 && (n = e);
		}
		n ||= Z(e, await chrome.tabs.query({}))[0];
		let a = async (n, i) => {
			let a = await chrome.tabs.get(n).catch(() => null), o = a?.url || e.targetUrl || "", c, u = "", d = /* @__PURE__ */ new Set(), f = null, p = new Promise((e) => {
				f = e;
			}), h = (e) => {
				c === void 0 && (c = e, f?.(e));
			}, g = (t) => {
				if (c !== void 0) return;
				let r = {
					targetTabId: n,
					targetWindowId: a?.windowId,
					targetTabIndex: a?.index,
					targetUrl: o,
					hasPendingManagedCreate: Wr > 0
				};
				if (sn(t, r)) h(t.id);
				else {
					if (t.id !== void 0 && cn(t, r)) {
						let n = t, r = (n.pendingUrl || n.url || "").trim();
						if (an(o, r) && !U(r, e)) {
							h(t.id);
							return;
						}
						d.add(t.id);
					}
					if (!u && Wr === 0) {
						let e = t, n = (e.pendingUrl || e.url || "").slice(0, 80);
						u = `ignoredTab(op=${e.openerTabId ?? "none"},w=${e.windowId ?? "?"}!=${a?.windowId ?? "?"},idx=${e.index ?? "?"}/${a?.index ?? "?"},u=${n})`;
					}
				}
			}, _ = (t, n, r) => {
				if (c !== void 0 || !d.has(t)) return;
				let i = (n.url || r.url || "").trim();
				i && i !== "about:blank" && (an(o, i) && !U(i, e) || /^https?:\/\//i.test(i) && !U(i, e) && nn(i)) && h(t);
			};
			chrome.tabs.onCreated.addListener(g), chrome.tabs.onUpdated.addListener(_);
			let v, y = !1;
			try {
				let a = await Vr(n, {
					itemSelector: e.captureMode === "xhr" ? "" : e.itemSelector || "",
					rowIndex: typeof r?.rowIndex == "number" ? r.rowIndex : -1,
					matchText: m,
					clickTargetSelector: t.clickTargetSelector || "",
					fields: s,
					autoExtractBody: l,
					waitMs: 2600,
					waitForSelectorMs: i
				});
				v = a.clickRes, y = a.channelClosedForNav;
			} finally {
				if (c === void 0 && d.size > 0) for (let t of d) {
					let n = ((await chrome.tabs.get(t).catch(() => null))?.url || "").trim();
					if (n && an(o, n) && !U(n, e)) {
						h(t);
						break;
					}
				}
				c === void 0 && !y && v?.ok !== !1 && v?.outcome === "none" && await Promise.race([p, new Promise((e) => setTimeout(e, 3500))]), chrome.tabs.onCreated.removeListener(g), chrome.tabs.onUpdated.removeListener(_);
			}
			return v?.ok === !1 && (c = void 0), c === void 0 && u && v && !v.error && (v = {
				...v,
				error: `${m ? `已尝试点击「${m.slice(0, 32)}」但未匹配到新标签` : "未匹配到新标签"} (${u})`
			}), {
				clickRes: v,
				channelClosedForNav: y,
				openedTabId: c
			};
		}, u, d = n?.id, y, b = !1, S;
		try {
			let r = n?.id !== void 0 && o?.tempPortalTabId === n.id;
			if (n?.id !== void 0) {
				n.discarded && (await X(n.id, 14e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1500)));
				let e = await a(n.id, r ? 9500 : 2200);
				y = e.clickRes, b = e.channelClosedForNav, S = e.openedTabId;
			}
			if (!r && (n?.id === void 0 || S === void 0 && !b && !y?.ok)) {
				let t = (G(e.targetUrl) ? e.targetUrl.trim() : "") || k(e, n?.url) || "", r = !!(n?.url && U(n.url, e)), i;
				if (o?.tempPortalTabId !== void 0) {
					let e = await chrome.tabs.get(o.tempPortalTabId).catch(() => null);
					e?.id === void 0 ? o.tempPortalTabId = void 0 : i = e.id;
				}
				if (i === void 0 && n?.id !== void 0 && r && !o?.refreshedTabIds.has(n.id) && !await Ur(n)) await X(n.id, 12e3).catch(() => {}), await new Promise((e) => setTimeout(e, 2e3)), o?.refreshedTabIds.add(n.id), i = n.id;
				else if (i === void 0 && G(t)) {
					let e = await J({
						url: t,
						active: !1
					}).catch(() => null);
					e?.id !== void 0 && (o ? o.tempPortalTabId = e.id : u = e.id, await K(e.id, 14e3).catch(() => null), await new Promise((e) => setTimeout(e, 2e3)), i = e.id);
				}
				if (i !== void 0) {
					d = i;
					let e = await a(i, 9500);
					y = e.clickRes, b = e.channelClosedForNav, S = e.openedTabId;
				} else if (n?.id === void 0) return {
					detailUrl: "",
					detailFields: {},
					detailBody: "",
					screenshotBase64: "",
					diagnostic: v || "未找到已打开的来源列表标签页，且无法静默打开来源页进行自动点击下钻"
				};
			}
			if (y?.outcome === "modal" && y.values) {
				let e = _(y.values);
				return c > 0 && Object.keys(e.fields).length === 0 ? {
					detailUrl: "",
					detailFields: {},
					detailBody: "",
					screenshotBase64: "",
					diagnostic: "列表页出现弹窗但未匹配任何详情字段，已跳过防止列表页内容污染"
				} : {
					detailUrl: p && !v ? f : "",
					detailFields: e.fields,
					formFields: V(y.formFields),
					detailBody: e.body,
					screenshotBase64: ""
				};
			}
			if (S !== void 0) try {
				let n = await K(S, 18e3, {
					shouldKeepWaiting: h,
					maxHoldMs: 5500
				}), r = n?.url || "", i = e.detectAuthExpiry ? x("", r, n?.title || "", "", e.authRedirectPatterns) : null;
				if (i) return {
					detailUrl: "",
					detailFields: {},
					detailBody: "",
					screenshotBase64: "",
					diagnostic: i
				};
				let a = await Br(S, s, l, 7500), o = _(a.values), u = await g(S, a.url, G(n?.url) ? n.url : r), d = ln({
					finalUrl: u,
					fields: o.fields,
					body: o.body,
					configuredFieldCount: c,
					rule: e,
					portalDiagnostic: "点击条目后打开的新标签页仍停留在来源列表页，未成功跳转到详情页"
				});
				if (!d.valid) return {
					detailUrl: "",
					detailFields: {},
					detailBody: "",
					screenshotBase64: "",
					diagnostic: d.diagnostic
				};
				let f = "";
				return t.captureScreenshot && n?.active && (f = await Cr(n.windowId)), {
					detailUrl: H(u, e) ? u : "",
					detailFields: o.fields,
					formFields: a.formFields,
					detailBody: o.body,
					screenshotBase64: f
				};
			} finally {
				await chrome.tabs.remove(S).catch(() => {});
			}
			if ((y?.outcome === "navigated" || b) && d !== void 0) try {
				let t = await K(d, 18e3, {
					shouldKeepWaiting: h,
					maxHoldMs: 5500
				}), n = await Br(d, s, l, 7500), r = _(n.values), i = await g(d, n.url, t?.url || y?.newUrl || ""), a = ln({
					finalUrl: i,
					fields: r.fields,
					body: r.body,
					configuredFieldCount: c,
					rule: e,
					portalDiagnostic: "页面导航后仍停留在来源列表页，未获取到有效详情内容"
				});
				return a.valid ? {
					detailUrl: H(i, e) ? i : "",
					detailFields: r.fields,
					formFields: n.formFields,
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
				d !== u && d !== o?.tempPortalTabId && (await chrome.tabs.goBack(d).catch(() => {}), await new Promise((e) => setTimeout(e, 900)));
			}
			return {
				detailUrl: "",
				detailFields: {},
				detailBody: "",
				screenshotBase64: "",
				diagnostic: y?.error || v || (m ? `已尝试在来源列表页点击「${m.slice(0, 36)}」，但未检测到新标签页、页面跳转或详情弹窗` : "点击列表行后未检测到详情页打开")
			};
		} catch (e) {
			return {
				detailUrl: "",
				detailFields: {},
				detailBody: "",
				screenshotBase64: "",
				diagnostic: e instanceof Error ? e.message : "列表页点击下钻异常"
			};
		} finally {
			u !== void 0 && await chrome.tabs.remove(u).catch(() => {});
		}
	}
	return {
		detailUrl: "",
		detailFields: {},
		detailBody: "",
		screenshotBase64: ""
	};
}
async function ii(e, t, n, r, i, a) {
	if (!n || n.length === 0) return {
		items: [],
		statsByItemId: {}
	};
	let o = n.slice(0, 10), s = /* @__PURE__ */ new Map();
	for (let e of t.itemRecords || []) {
		let t = (e.text || "").trim();
		t && !s.has(t) && s.set(t, e);
	}
	let c = Date.now() + 75e3, l = [], u = {}, d = { refreshedTabIds: /* @__PURE__ */ new Set() };
	try {
		for (let n of o) {
			let o = (n || "").trim();
			if (!o) continue;
			let f = s.get(o), p = r[o], h = p?.itemId || Zt(e.id, {
				text: o,
				detailUrl: f?.detailUrl,
				fields: f?.fields
			}), g = wn(e.drilldownProfiles, {
				itemText: o,
				title: f?.title || p?.title,
				detailUrl: f?.detailUrl || p?.detailUrl,
				fields: f?.fields,
				pageUrl: t.pageUrl
			}), _ = g?.resolvedDetailUrl || f?.detailUrl || p?.detailUrl || "", v = H(_, e) ? _ : "", y = {}, b = [], x = "", S = "", C = "";
			if (g?.profile && Date.now() < c && !Xr(e.id)) {
				let t = await ri(e, g.profile, v, f, a, o, d);
				H(t.detailUrl, e) && (v = t.detailUrl), y = t.detailFields, b = V(t.formFields), x = t.detailBody, S = t.screenshotBase64, C = (t.diagnostic || "").trim();
			} else g?.profile && (C = "本轮新增条目下钻超时，已排入下次巡检自动补抓");
			let w = kn(f?.fields, y), T = {};
			for (let [e, t] of Object.entries(w)) T[e] = m(t, i);
			let E = m(f?.title || p?.title || o, i).slice(0, 180), D = m(x, i), ee = m(o.length > 0 ? o : D.slice(0, 180) || E, i).slice(0, 260), O = en(y), te = O.length > 0 || D.trim().length > 0;
			u[h] = {
				hasDrilledData: te,
				fieldKeys: O,
				fieldCount: O.length,
				bodyLen: D.trim().length,
				refreshIntervalMin: g?.profile?.refreshIntervalMin,
				...C && !te ? { diagnostic: C } : {}
			};
			let ne = g?.profile ? g.profile.actions.filter((e) => e.label?.trim() || e.steps?.length > 0 || e.api_replay?.url?.trim()).map((e) => Rn(e)) : [];
			l.push({
				item_id: h,
				title: E,
				summary: ee,
				detail_url: v,
				subtype_id: g?.profile?.id || "",
				subtype_name: g?.profile?.name || "",
				detail_fields: T,
				...b.length > 0 ? { form_fields: b } : {},
				detail_body: D,
				...C && !te ? { detail_diagnostic: C } : {},
				...S ? { screenshot_base64: S } : {},
				actions: ne
			});
		}
	} finally {
		d.tempPortalTabId !== void 0 && await chrome.tabs.remove(d.tempPortalTabId).catch(() => {});
	}
	return {
		items: l,
		statsByItemId: u
	};
}
async function ai(e, t, n, r, i, a, o, s) {
	let c = { ...n };
	if (!s.pairingToken.trim() || !e.drilldownProfiles?.some((e) => e.refreshPendingDetails) || !t.items || t.items.length === 0) return {
		refreshedCount: 0,
		updatedMeta: c,
		metaChanged: !1
	};
	let l = /* @__PURE__ */ new Map();
	for (let e of t.itemRecords || []) {
		let t = (e.text || "").trim();
		t && !l.has(t) && l.set(t, e);
	}
	let u = [];
	for (let n of t.items.slice(0, 80)) {
		let i = (n || "").trim();
		if (!i || r.has(i)) continue;
		let a = l.get(i), s = c[i], d = wn(e.drilldownProfiles, {
			itemText: i,
			title: a?.title || s?.title,
			detailUrl: a?.detailUrl || s?.detailUrl,
			fields: a?.fields,
			pageUrl: t.pageUrl
		});
		if (!d?.profile?.refreshPendingDetails) continue;
		let f = Jt(d.profile.refreshIntervalMin) * 6e4, p = s?.detailRefreshedAt || 0, m = s?.detailRetryAfter ?? (p > 0 ? p + f : 0);
		if (m > 0 && o < m) continue;
		let h = s?.itemId || Zt(e.id, {
			text: i,
			detailUrl: a?.detailUrl || s?.detailUrl,
			fields: a?.fields
		}), g = d.resolvedDetailUrl || a?.detailUrl || s?.detailUrl || "", _ = H(g, e) ? g : "", v = (d.profile.fields || []).filter((e) => !!e.selector?.trim()).length, y = !!(s?.detailUrl && U(s.detailUrl, e)), b = !s?.detailHash || y || (v > 0 ? (s?.detailFieldCount || 0) === 0 : (s?.detailFieldCount || 0) === 0 && (s?.detailBodyLen || 0) === 0);
		u.push({
			itemText: i,
			itemId: h,
			meta: s,
			record: a,
			profile: d.profile,
			detailUrl: _,
			lastRefreshedAt: p,
			needsBackfill: b
		});
	}
	if (u.length === 0) return {
		refreshedCount: 0,
		updatedMeta: c,
		metaChanged: !1
	};
	u.sort((e, t) => e.needsBackfill === t.needsBackfill ? e.lastRefreshedAt - t.lastRefreshedAt : e.needsBackfill ? -1 : 1);
	let d = u.slice(0, 3), f = Date.now() + 25e3, p = [], h = !1, g = { refreshedTabIds: /* @__PURE__ */ new Set() };
	try {
		for (let t of d) {
			if (Date.now() >= f || Xr(e.id)) break;
			let n = Jt(t.profile.refreshIntervalMin) * 6e4, r = dn(t.record?.fields) || t.meta?.sourceFields, s = t.record ? {
				...t.record,
				...r && !t.record.fields ? { fields: r } : {}
			} : r ? {
				text: t.itemText,
				title: t.meta?.title || t.itemText,
				...t.meta?.detailUrl ? { detailUrl: t.meta.detailUrl } : {},
				fields: r
			} : void 0, l = await ri(e, t.profile, t.detailUrl, s, a, t.itemText, g), u = H(l.detailUrl, e) ? l.detailUrl : H(t.detailUrl, e) ? t.detailUrl : "", d = H(t.meta?.detailUrl, e) ? t.meta.detailUrl : "", _ = kn(t.record?.fields, l.detailFields), v = {};
			for (let [e, t] of Object.entries(_)) v[e] = m(t, i);
			let y = m(l.detailBody || "", i), b = V(l.formFields), x = Object.keys(l.detailFields || {}).length > 0 || !!y.trim() || b.length > 0, S = x ? qt(v, y, b) : "", C = t.meta?.detailHash || "", w = tn(t.meta, {
				drilledFields: l.detailFields,
				detailBody: y,
				detailHash: S
			});
			if (!x) c[t.itemText] = {
				itemId: t.itemId,
				title: (t.record?.title || t.meta?.title || t.itemText).slice(0, 180),
				...u ? { detailUrl: u } : d ? { detailUrl: d } : {},
				...r ? { sourceFields: r } : {},
				...C ? { detailHash: C } : {},
				...t.meta?.detailFieldCount === void 0 ? {} : { detailFieldCount: t.meta.detailFieldCount },
				...t.meta?.detailFieldKeys?.length ? { detailFieldKeys: t.meta.detailFieldKeys } : {},
				...t.meta?.detailBodyLen === void 0 ? {} : { detailBodyLen: t.meta.detailBodyLen },
				...t.meta?.detailRefreshedAt ? { detailRefreshedAt: t.meta.detailRefreshedAt } : {},
				detailRetryAfter: o + $t(t.profile.refreshIntervalMin, !0),
				...l.diagnostic ? { detailDiagnostic: l.diagnostic } : {}
			}, h = !0;
			else if (w.reason === "partial_regression") c[t.itemText] = {
				itemId: t.itemId,
				title: (t.record?.title || t.meta?.title || t.itemText).slice(0, 180),
				...u ? { detailUrl: u } : d ? { detailUrl: d } : {},
				...r ? { sourceFields: r } : {},
				...C ? { detailHash: C } : {},
				...t.meta?.detailFieldCount === void 0 ? {} : { detailFieldCount: t.meta.detailFieldCount },
				...t.meta?.detailFieldKeys?.length ? { detailFieldKeys: t.meta.detailFieldKeys } : {},
				...t.meta?.detailBodyLen === void 0 ? {} : { detailBodyLen: t.meta.detailBodyLen },
				...t.meta?.detailRefreshedAt ? { detailRefreshedAt: t.meta.detailRefreshedAt } : {},
				detailRetryAfter: o + $t(t.profile.refreshIntervalMin, !0),
				detailDiagnostic: "本次重抓字段不完整（异步内容可能未加载完），已保留上次完整详情并延后重试"
			}, h = !0;
			else if (c[t.itemText] = {
				itemId: t.itemId,
				title: (t.record?.title || t.meta?.title || t.itemText).slice(0, 180),
				...u ? { detailUrl: u } : d ? { detailUrl: d } : {},
				...r ? { sourceFields: r } : {},
				...S ? { detailHash: S } : C ? { detailHash: C } : {},
				detailFieldCount: Math.max(t.meta?.detailFieldCount || 0, w.fieldCount),
				...w.fieldKeys.length > 0 ? { detailFieldKeys: w.fieldKeys } : t.meta?.detailFieldKeys?.length ? { detailFieldKeys: t.meta.detailFieldKeys } : {},
				detailBodyLen: Math.max(t.meta?.detailBodyLen || 0, w.bodyLen),
				detailRefreshedAt: o,
				detailRetryAfter: o + n
			}, h = !0, w.accept) {
				let e = m(t.record?.title || t.meta?.title || t.itemText, i).slice(0, 180), n = m(t.itemText.length > 0 ? t.itemText : y.slice(0, 180) || e, i).slice(0, 260), r = t.profile.actions.filter((e) => e.label?.trim() || e.steps?.length > 0 || e.api_replay?.url?.trim()).map((e) => Rn(e));
				p.push({
					item_id: t.itemId,
					title: e,
					summary: n,
					detail_url: u,
					subtype_id: t.profile.id,
					subtype_name: t.profile.name,
					detail_fields: v,
					...b.length > 0 ? { form_fields: b } : {},
					detail_body: y,
					...l.screenshotBase64 ? { screenshot_base64: l.screenshotBase64 } : {},
					actions: r
				});
			}
		}
	} finally {
		g.tempPortalTabId !== void 0 && await chrome.tabs.remove(g.tempPortalTabId).catch(() => {});
	}
	return h && await L(e.id, { lastItemMeta: c }).catch(() => {}), p.length > 0 && await re(s, {
		rule_id: e.id,
		rule_name: e.name,
		source: t.source,
		page_url: t.pageUrl,
		page_title: t.pageTitle,
		selector: e.captureMode === "list" ? e.itemSelector : e.selector,
		matched_count: t.matchedCount,
		fields: t.fields,
		items: p,
		detail_refresh: !0,
		timestamp: new Date(o).toISOString(),
		actions: {}
	}).catch(() => {}), {
		refreshedCount: p.length,
		updatedMeta: c,
		metaChanged: h
	};
}
async function Y(e, t, n = !1) {
	return await Qr(e.ruleId, () => oi(e, t, n));
}
async function oi(e, t, n = !1) {
	let [r, i, a] = await Promise.all([
		F(),
		I(),
		P()
	]), o = r.find((t) => t.id === e.ruleId);
	if (!o || !o.enabled && !n) return {
		status: "ignored",
		summary: "规则未启用或不存在",
		triggered: !1
	};
	let s = k(o, e.pageUrl, e.xhrRequest?.url || e.fields?.api_url) || e.pageUrl;
	if (e.authExpired) return o.detectAuthExpiry && await Rr(o, e.authReason || "检测到目标页面登录态已过期", s, e.pageTitle, a), {
		status: "auth_expired",
		summary: e.authReason || "登录态过期",
		triggered: !0
	};
	let c = [...a.globalRedactPatterns || [], ...o.redactPatterns || []], l = {
		...h(e, c),
		pageUrl: s
	}, u = Date.now(), d = i[o.id], f = D(o, d, l, u), p = !f.shouldTrigger && !f.isBaseline && f.nextState.emptySinceAt !== void 0, m = p ? d?.lastItemMeta || {} : fn(o.id, f.nextState.lastItems || [], l.itemRecords, d?.lastItemMeta);
	await Be(o.id, {
		...f.nextState,
		lastItemMeta: m
	});
	let g = !p && !f.isBaseline && (f.diff.removed_items?.length || 0) > 0 ? pn(o.id, f.diff.removed_items, d?.lastItemMeta) : {
		removed_item_ids: [],
		removed_item_titles: []
	}, _ = (o.captureMode === "list" || o.captureMode === "xhr") && !p && !l.authExpired ? (() => {
		let e = pn(o.id, f.nextState.lastItems || [], m);
		return {
			active_snapshot: !0,
			active_item_ids: e.removed_item_ids,
			active_item_titles: e.removed_item_titles
		};
	})() : void 0;
	if (!f.shouldTrigger) {
		let e = g.removed_item_ids.length > 0, n = !e && !!_ && u - (Jr.get(o.id) || 0) >= Yr;
		if ((e || n) && a.pairingToken.trim() && await re(a, {
			rule_id: o.id,
			rule_name: o.name,
			source: l.source,
			page_url: l.pageUrl,
			page_title: l.pageTitle,
			selector: o.captureMode === "list" ? o.itemSelector : o.selector,
			matched_count: l.matchedCount,
			diff: f.diff,
			fields: l.fields,
			items: [],
			...e ? {
				removed_item_ids: g.removed_item_ids,
				removed_item_titles: g.removed_item_titles
			} : { reconcile_only: !0 },
			..._ || {},
			fingerprint: f.fingerprint,
			timestamp: new Date(u).toISOString(),
			actions: {}
		}).then(() => {
			_ && Jr.set(o.id, u);
		}).catch(() => {}), !p && !f.isBaseline && (!o.respectQuietHours || !b(new Date(u), a))) {
			let e = await ai(o, l, m, /* @__PURE__ */ new Set(), c, t, u, a).catch(() => ({
				refreshedCount: 0,
				updatedMeta: m,
				metaChanged: !1
			}));
			if (e.refreshedCount > 0) return {
				status: "refreshed",
				summary: `已刷新 ${e.refreshedCount} 条条目最新详情并同步更新`,
				triggered: !1
			};
		}
		return {
			status: f.isBaseline ? "baseline" : "unchanged",
			summary: f.reason,
			triggered: !1
		};
	}
	if (!n && o.respectQuietHours && b(new Date(u), a)) return {
		status: "quiet_hours",
		summary: "免打扰时段内跳过推送",
		triggered: !1
	};
	let v = f.diff.added_items && f.diff.added_items.length > 0 ? await ii(o, l, f.diff.added_items, m, c, t) : {
		items: [],
		statsByItemId: {}
	}, y = v.items, x = { ...m };
	if (y.length > 0) {
		let e = !1;
		for (let t of y) {
			let n = v.statsByItemId[t.item_id], r = !!n?.hasDrilledData, i = r ? qt(t.detail_fields, t.detail_body) : "", a = $t(n?.refreshIntervalMin, !r), s = H(t.detail_url, o) ? t.detail_url : "";
			for (let [c, l] of Object.entries(x)) if (l.itemId === t.item_id) {
				let t = H(l.detailUrl, o) ? l.detailUrl : "";
				x[c] = {
					...l,
					...s ? { detailUrl: s } : t ? { detailUrl: t } : { detailUrl: void 0 },
					...i ? { detailHash: i } : {},
					...r ? {
						detailFieldCount: n?.fieldCount || 0,
						detailFieldKeys: n?.fieldKeys || [],
						detailBodyLen: n?.bodyLen || 0,
						detailRefreshedAt: u,
						detailRetryAfter: u + a,
						detailDiagnostic: void 0
					} : {
						detailRetryAfter: u + a,
						...n?.diagnostic ? { detailDiagnostic: n.diagnostic } : {}
					}
				}, e = !0;
			}
		}
		e && await L(o.id, { lastItemMeta: x }).catch(() => {});
	}
	!p && !f.isBaseline && Date.now() - u < 35e3 && o.drilldownProfiles?.some((e) => e.refreshPendingDetails) && await ai(o, l, x, new Set((f.diff.added_items || []).map((e) => (e || "").trim()).filter(Boolean)), c, t, u, a).catch(() => {});
	let S = "";
	(o.actions.astrorderAgent.enabled && o.actions.astrorderAgent.attachScreenshot || o.actions.astrorderIM.enabled && o.actions.astrorderIM.sendScreenshot) && t?.active && (S = await Cr(t.windowId, l.captureRect));
	let C = await si(o, l, f.diff, f.fingerprint, S, a, y, g, _);
	_ && C.some((e) => e.channel === "astrorder" && e.ok) && Jr.set(o.id, u);
	let w = y.filter((e) => !!e.detail_diagnostic).map((e) => `「${e.title.slice(0, 24)}」${e.detail_diagnostic}`);
	w.length > 0 && C.push({
		channel: "detail_drilldown",
		ok: !1,
		detail: `部分条目详情下钻未成功（将在下次巡检自动补抓）：${w.join("；")}`.slice(0, 260)
	});
	let T = new Date(u).toISOString(), E = {
		id: `log_${u.toString(36)}_${Math.random().toString(36).slice(2, 5)}`,
		ruleId: o.id,
		ruleName: o.name,
		source: l.source,
		pageUrl: l.pageUrl,
		pageTitle: l.pageTitle,
		summary: f.diff.summary || f.reason,
		diff: f.diff,
		fields: l.fields,
		timestamp: T,
		results: C
	};
	return await Ge(E), await qe(await Ke() + 1), {
		status: "triggered",
		summary: E.summary,
		triggered: !0
	};
}
async function si(e, t, n, r, i, a, o = [], s = {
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
			let e = (await re(a, f)).event?.actions || [];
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
		let r = k(e, t.pageUrl, t.xhrRequest?.url || t.fields?.api_url);
		await yr(`星序哨兵 · ${e.name}`, n.summary || t.text.slice(0, 140), r || t.pageUrl, e.urlPattern), l.push({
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
		let i = await ae(e.actions.webhook, r);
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
var ci = /* @__PURE__ */ new Map();
function li(e, t) {
	let n = ci.get(e);
	if (n && n.length !== 0) {
		ci.delete(e);
		for (let e of n) try {
			e(t);
		} catch {}
	}
}
function ui(e, t = 16e3) {
	let n = !1, r = null, i = null, a = () => {
		if (r &&= (clearTimeout(r), null), i) {
			let t = ci.get(e);
			if (t) {
				let n = t.filter((e) => e !== i);
				n.length > 0 ? ci.set(e, n) : ci.delete(e);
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
			let c = ci.get(e) || [];
			c.push(s), ci.set(e, c), r = setTimeout(() => {
				n || (n = !0, a(), o(null));
			}, t);
		}),
		cancel: () => {
			n || (n = !0, a());
		}
	};
}
async function di(e, t = 15e3) {
	return new Promise((n, r) => {
		let i = setTimeout(() => {
			chrome.tabs.onUpdated.removeListener(a), r(/* @__PURE__ */ Error("后台巡检标签页加载超时"));
		}, t), a = (t, r, o) => {
			t === e && r.status === "complete" && (clearTimeout(i), chrome.tabs.onUpdated.removeListener(a), n(o));
		};
		chrome.tabs.onUpdated.addListener(a);
	});
}
async function fi(e) {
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
async function pi(e) {
	await fi(e), await chrome.tabs.reload(e);
}
async function X(e, t = 15e3) {
	let n = di(e, t).catch(() => null);
	await pi(e), await n;
}
async function mi(e, t) {
	let n = /* @__PURE__ */ new Set();
	for (let r of e) if (r.enabled) for (let e of Z(r, t)) e.id !== void 0 && e.autoDiscardable !== !1 && !n.has(e.id) && (n.add(e.id), await chrome.tabs.update(e.id, { autoDiscardable: !1 }).catch(() => {}));
}
function Z(e, t) {
	let n = (e.urlPattern || "").trim(), r = (e.targetUrl || "").trim().split("#")[0];
	return t.filter((e) => e.id === void 0 || !e.url || !/^https?:\/\//i.test(e.url) ? !1 : n ? f(e.url, n) : r && /^https?:\/\//i.test(r) ? e.url.split("#")[0] === r || e.url.startsWith(r) : !1);
}
async function hi(e, t = Date.now()) {
	await L(e, { lastRefreshedAt: t });
}
async function Q(e, t, n) {
	let r = n?.timeoutMs ?? 8e3, i = n?.retryInject !== !1;
	try {
		return await Zn(chrome.tabs.sendMessage(e, t), r, "页面通信");
	} catch (n) {
		let a = n instanceof Error ? n.message : String(n), o = /receiving end does not exist|could not establish connection|message port closed/i.test(a);
		if (i && o) return await $(e).catch(() => {}), await Zn(chrome.tabs.sendMessage(e, t), r, "页面通信");
		throw n;
	}
}
async function gi(e, t, n, r, i, a, o, s, c) {
	let l = k(e, i, t.url) || i;
	if (n === 401 || n === 403) return {
		handled: !0,
		result: await Y({
			ruleId: e.id,
			source: "scheduled",
			pageUrl: l,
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
	if (!r || E(r)) {
		if (e.detectAuthExpiry && r) {
			let n = x(t.url, c || l, "", r.slice(0, 4e3), e.authRedirectPatterns);
			if (n) return {
				handled: !0,
				result: await Y({
					ruleId: e.id,
					source: "scheduled",
					pageUrl: l,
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
		let n = g(JSON.parse(r), e.xhrJsonPath), i = _(n, e.xhrItemField), c = vn(n, e.xhrItemField, l);
		return {
			handled: !0,
			result: await Y({
				ruleId: e.id,
				source: "scheduled",
				pageUrl: l,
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
async function _i(e, t, n) {
	let r = (await I())[e.id]?.lastXhrRequest || null, i = "";
	if (t?.id !== void 0 && t.discarded) try {
		await X(t.id, 15e3), await new Promise((e) => setTimeout(e, 2200));
	} catch {}
	if (t?.id !== void 0) try {
		let n = await Q(t.id, {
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
	let a = k(e, t?.url, r?.url) || t?.url || e.targetUrl || e.urlPattern, o = t?.title || e.name;
	if (r && e.patrolMode !== "background_tab") {
		if (t?.id !== void 0) try {
			let s = await Q(t.id, {
				type: "SENTINEL_API_REPLAY_FETCH",
				url: r.url,
				method: r.method || "GET",
				headers: r.headers || {},
				body: r.method && r.method !== "GET" ? r.body : void 0
			}, {
				timeoutMs: 12e3,
				retryInject: !0
			});
			if (s && (s.status || 0) > 0) {
				let i = await gi(e, {
					...r,
					capturedAt: Date.now()
				}, s.status || 0, s.text || "", a, o, t, n);
				if (i.handled && i.result) return i.result;
			} else s?.error && (i = s.error);
		} catch (e) {
			i = e instanceof Error ? e.message : String(e);
		}
		try {
			let s = (r.method || "GET").toUpperCase(), c = {
				method: s,
				credentials: "include",
				redirect: "follow",
				headers: r.headers || {}
			};
			s !== "GET" && s !== "HEAD" && r.body !== void 0 && (c.body = r.body);
			let l = await Qn(r.url, c, 12e3), u = await l.text(), d = await gi(e, {
				...r,
				capturedAt: Date.now()
			}, l.status, u, a, o, t, n, l.url);
			if (d.handled && d.result) return d.result;
			i = `接口返回非 JSON 内容（HTTP ${l.status}），登录态可能已失效`;
		} catch (e) {
			i = e instanceof Error ? e.message : String(e);
		}
	}
	let s = (e.targetUrl || "").trim();
	if (s && /^https?:\/\//i.test(s) && (!e.xhrUrlPattern.trim() || f(s, e.xhrUrlPattern)) && (e.xhrMethod === "ANY" || e.xhrMethod === "GET") && e.patrolMode !== "background_tab") try {
		let r = await Qn(s, {
			method: "GET",
			credentials: "include",
			redirect: "follow"
		}, 12e3), i = await r.text(), o = await gi(e, {
			url: s,
			method: "GET",
			headers: {},
			body: "",
			capturedAt: Date.now()
		}, r.status, i, a, e.name, t, n, r.url || s);
		if (o.handled && o.result) return o.result;
	} catch (e) {
		i = e instanceof Error ? e.message : String(e);
	}
	if (t?.id !== void 0 && e.patrolMode !== "background_tab") {
		let r = ui(e.id, 16e3);
		try {
			await hi(e.id), await pi(t.id);
			let i = await r.promise;
			if (i) return i;
			let o = await chrome.tabs.get(t.id).catch(() => t);
			if (e.detectAuthExpiry && o?.url) {
				let t = x(a, o.url, o.title || "", "", e.authRedirectPatterns);
				if (t) return await Y({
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
			let s = `已刷新页面但 16 秒内未捕获到匹配「${e.xhrUrlPattern || "接口"}」的 JSON 响应`;
			return await L(e.id, {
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
			return await L(e.id, {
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
	let c = k(e, void 0, r?.url) || s;
	if (!c || !/^https?:\/\//i.test(c)) {
		let t = i ? `后台接口回放失败（${i}），且未打开匹配网页或填写目标 URL` : "未打开匹配网页且未填写巡检目标 URL（打开目标页触发一次接口后即可自动录制回放）";
		return await L(e.id, {
			lastCheckedAt: Date.now(),
			lastStatus: i ? "error" : "skipped",
			lastError: t
		}), {
			status: i ? "error" : "skipped",
			summary: t,
			triggered: !1
		};
	}
	let l, u = ui(e.id, 18e3);
	try {
		if (l = (await J({
			url: c,
			active: !1
		})).id, l === void 0) throw Error("无法创建后台巡检标签页");
		let t = await u.promise;
		if (t) return t;
		let r = await chrome.tabs.get(l).catch(() => null), a = r?.url || c, o = r?.title || e.name;
		if (e.detectAuthExpiry) {
			let t = x(c, a, o, "", e.authRedirectPatterns);
			if (t) return await Y({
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
		return await L(e.id, {
			lastCheckedAt: Date.now(),
			lastStatus: "error",
			lastError: s
		}), {
			status: "error",
			summary: s,
			triggered: !1
		};
	} catch (t) {
		u.cancel();
		let n = t instanceof Error ? t.message : String(t);
		return await L(e.id, {
			lastCheckedAt: Date.now(),
			lastStatus: "error",
			lastError: n
		}), {
			status: "error",
			summary: n,
			triggered: !1
		};
	} finally {
		l !== void 0 && await chrome.tabs.remove(l).catch(() => {});
	}
}
async function vi(e, t = !1) {
	let n = Z(e, await chrome.tabs.query({}))[0];
	if (e.captureMode === "xhr") return await _i(e, n, t);
	if (n && n.id !== void 0) try {
		if (n.discarded) await X(n.id, 15e3), await new Promise((e) => setTimeout(e, 2200));
		else if (e.autoRefreshEnabled) {
			let r = await I(), i = Math.max(1, e.autoRefreshIntervalMin || 10) * 60 * 1e3, a = r[e.id]?.lastRefreshedAt || 0, o = t || Date.now() - a >= i - 1e4, s = !1;
			if (!t && e.autoRefreshSkipActiveTab && n.active) {
				let e = await chrome.windows.getLastFocused().catch(() => null);
				e?.focused && e.id === n.windowId && (s = !0);
			}
			o && !s && (await X(n.id, 15e3), await hi(e.id), await new Promise((e) => setTimeout(e, 2200)));
		}
		let r = await Q(n.id, {
			type: "SENTINEL_EXTRACT_RULE",
			rule: e
		}, {
			timeoutMs: 8e3,
			retryInject: !0
		});
		if (r?.ok && r.snapshot) return await Y(r.snapshot, n, t);
	} catch {}
	let r = (e.targetUrl || "").trim();
	if (!r || !/^https?:\/\//i.test(r)) {
		let t = "未配置后台巡检目标 URL（请打开目标页或填写完整 URL）";
		return await L(e.id, {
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
		let n = await Qn(r, {
			method: "GET",
			credentials: "include",
			redirect: "follow"
		}, 12e3);
		if (n.status === 401 || n.status === 403) return await Y({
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
			let a = x(r, n.url || r, "", i.slice(0, 4e3), e.authRedirectPatterns);
			if (a) return await Y({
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
		let a = await Er(i, e, n.url || r);
		if (e.detectAuthExpiry) {
			let o = x(r, n.url || r, a.title, i.slice(0, 4e3), e.authRedirectPatterns);
			if (o) return await Y({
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
		return await Y({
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
		return await L(e.id, {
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
		if (i = (await J({
			url: r,
			active: !1
		})).id, i === void 0) throw Error("无法创建后台巡检标签页");
		let n = await di(i, 16e3);
		await new Promise((e) => setTimeout(e, 2500));
		let a = await chrome.tabs.get(i), o = a.url || n.url || r, s = a.title || n.title || e.name;
		if (e.detectAuthExpiry) {
			let n = x(r, o, s, "", e.authRedirectPatterns);
			if (n) return await Y({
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
		let c = await Q(i, {
			type: "SENTINEL_EXTRACT_RULE",
			rule: e
		}, {
			timeoutMs: 8e3,
			retryInject: !0
		});
		if (c?.ok && c.snapshot && c.snapshot.matchedCount !== 0 || (await new Promise((e) => setTimeout(e, 2500)), c = await Q(i, {
			type: "SENTINEL_EXTRACT_RULE",
			rule: e
		}, {
			timeoutMs: 8e3,
			retryInject: !0
		})), c?.ok && c.snapshot && c.snapshot.matchedCount > 0) return await Y(c.snapshot, void 0, t);
		let l = "后台巡检页未匹配到目标选择器（页面可能需重新登录、正在加载或结构已变更）";
		return await L(e.id, {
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
		return await L(e.id, {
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
var yi = 12e4, bi = 0, xi = 0;
async function Si(e, t) {
	let n = Date.now(), r = e === "manual" || !!t?.forceAll, i = bi > 0 && n - bi >= 0 && n - bi < yi;
	if (!r && i) return {
		checkedRules: 0,
		skippedQuietRules: 0,
		errorRules: 0,
		busy: !0
	};
	let a = await He().catch(() => ({}));
	if (!r && Yn(a.inProgressSince, n)) return {
		checkedRules: 0,
		skippedQuietRules: 0,
		errorRules: 0,
		busy: !0
	};
	let o = Math.max(n, bi + 1);
	bi = o;
	let s = 0, c = 0, l = 0, u = "";
	try {
		let r = await gr(e === "manual");
		await Ue({
			lastTickAt: n,
			lastTriggerSource: e,
			inProgressSince: n,
			...r ? { nextAlarmAt: r } : {}
		}), W.ensureConnected(), kr();
		let [i, a, o, d, f] = await Promise.all([
			F(),
			I(),
			P(),
			chrome.tabs.query({}),
			chrome.windows.getLastFocused().catch(() => null)
		]), p = new Date(n), m = !t?.ignoreQuietHours && b(p, o), h = /* @__PURE__ */ new Set(), g = [];
		try {
			await Zn((async () => {
				await mi(i, d);
				let e = [];
				for (let r of i) {
					if (!r.enabled || !r.autoRefreshEnabled || r.respectQuietHours && m) continue;
					let i = Math.max(1, r.autoRefreshIntervalMin || 10) * 60 * 1e3, o = a[r.id]?.lastRefreshedAt || 0;
					if (!t?.forceAll && n - o < i - 1e4) continue;
					let s = Z(r, d);
					if (s.length === 0) continue;
					let c = !1, l;
					for (let n of s) n.id !== void 0 && (!t?.forceAll && r.autoRefreshSkipActiveTab && n.active && f?.focused && f.id === n.windowId || (h.has(n.id) || (h.add(n.id), e.push(X(n.id, 15e3).catch(() => {}))), l ||= n, c = !0));
					c && (await hi(r.id, n), !r.scheduleEnabled && l && (r.captureMode === "dom" || r.captureMode === "list") && g.push({
						rule: r,
						tab: l
					}));
				}
				e.length > 0 && (await Promise.allSettled(e), await new Promise((e) => setTimeout(e, 3e3)));
			})(), 25e3, "巡检刷新阶段");
		} catch (e) {
			u = e instanceof Error ? e.message : String(e);
		}
		for (let { rule: e, tab: t } of g) if (t.id !== void 0) try {
			let n = await Q(t.id, {
				type: "SENTINEL_EXTRACT_RULE",
				rule: e
			}, {
				timeoutMs: 8e3,
				retryInject: !0
			});
			n?.ok && n.snapshot && n.snapshot.matchedCount > 0 && await Y(n.snapshot, t, !1);
		} catch {}
		let _ = h.size > 0 ? await I() : a;
		for (let e of i) if (e.enabled && e.scheduleEnabled) {
			if (e.respectQuietHours && m) c++;
			else if ((t?.forceAll || Jn(e, _[e.id], Date.now())) && !Kr.has(e.id)) {
				s++;
				try {
					let n = (e.drilldownProfiles?.length || 0) > 0 ? 95e3 : 45e3, r = await Zn(vi(e, !!t?.forceAll), n, `规则「${e.name}」巡检`);
					(r.status === "error" || r.status === "empty") && (l++, u = `${e.name}：${r.summary}`);
				} catch (t) {
					l++;
					let n = t instanceof Error ? t.message : String(t);
					u = `${e.name}：${n}`, await L(e.id, {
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
		bi === o && (bi = 0);
		let e = await chrome.alarms.get(sr).catch(() => void 0);
		await Ue({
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
function Ci() {
	let e = Date.now();
	e - xi < 3e4 || (xi = e, (async () => {
		let [e, t] = await Promise.all([F(), He()]), n = e.some((e) => e.enabled && (e.scheduleEnabled || e.autoRefreshEnabled));
		await gr(), Xn(t, Date.now(), n) && await Si("watchdog");
	})());
}
chrome.alarms.onAlarm.addListener((e) => {
	e.name === cr ? W.ensureConnected({ force: !0 }) : e.name === sr && (W.ensureConnected(), Si("alarm"));
}), chrome.windows.onFocusChanged.addListener((e) => {
	e !== chrome.windows.WINDOW_ID_NONE && (W.ensureConnected(), Ci());
}), chrome.tabs.onActivated.addListener(() => {
	W.ensureConnected(), Ci();
});
async function wi(e) {
	let t = await P(), n = e.pageUrl || e.tab?.url || "", r = e.pageTitle || e.tab?.title || n, i = [e.note?.trim(), e.text.trim()].filter(Boolean).join("\n\n"), a = e.includeScreenshot ? await Cr(e.tab?.windowId) : "", o = { dynamic_island: {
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
	let s = (await re(t, {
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
	return await Ge({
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
		if (e.menuItemId === mr) {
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
		let r = e.menuItemId === fr ? "todo" : e.menuItemId === pr ? "im" : "agent";
		try {
			let i = await wi({
				tab: t,
				destination: r,
				text: n,
				includeScreenshot: r !== "todo",
				pageUrl: e.pageUrl || t?.url || "",
				pageTitle: t?.title || e.pageUrl || ""
			});
			await br(t?.id, i.ok ? `星序哨兵：${i.detail}` : `发送失败：${i.detail}`, !i.ok);
		} catch (e) {
			let n = e instanceof Error ? e.message : String(e);
			await br(t?.id, `星序哨兵发送失败：${n}`, !0);
		}
	})();
});
var Ti = 15;
async function $(e) {
	try {
		let t = await chrome.tabs.sendMessage(e, { type: "SENTINEL_PING" }, { frameId: 0 });
		if (t?.ok && (t.version || 0) >= Ti) return;
	} catch {}
	await chrome.scripting.executeScript({
		target: {
			tabId: e,
			allFrames: !0
		},
		files: ["content/content.js"]
	});
}
async function Ei(e, t, n) {
	let r = await P(), i = Rt(e, t), a = e.agentMode || (e.bot ? "bot" : e.sessionKey ? "existing" : "new_session"), o = e.sessionKey || r.defaultClipSessionKey, s = e.agentId || r.defaultClipAgentId, c = e.bot || r.defaultClipBot, l = (await re(r, {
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
	return await Ge({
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
	}), await br(n, u ? `星序采集：${d}` : `投递失败：${d}`, !u), {
		ok: u,
		detail: d
	};
}
async function Di(e, t, n) {
	if (!n.serverUrl?.trim() || !n.pairingToken?.trim()) return null;
	try {
		let r = (await chrome.tabs.sendMessage(e, { type: "SENTINEL_SNIFF_PAGE" }))?.sniff;
		if (!r) return null;
		let i = ((await se(n, {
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
async function Oi(e, t, n, r, i = {}) {
	let a = t.detailEnrich;
	if (!a?.enabled || a.mode !== "click_row") return n;
	let o = !!a.detailTable?.enabled, s = a.autoExtractBody === !0 || a.autoExtractBody !== !1 && !o && (!a.fields || a.fields.length === 0), c = Math.max(250, Math.min(8e3, a.delayMs || 700)), l = n.map((e) => ({ ...e })), u = /* @__PURE__ */ new Map(), d = (a.rowMatchColumn || "").trim();
	for (let n = 0; n < l.length && !(r.drilled >= r.maxDetails || await z()); n++) {
		await R({
			taskId: t.id,
			taskName: t.name,
			status: "running",
			currentPage: r.page,
			maxPages: r.maxPages,
			rowCount: r.totalSoFar + l.length,
			lastPageAdded: 0,
			message: `第 ${r.page} 页 · 正在点击第 ${n + 1} 行${o ? "提取抽屉明细表格" : "下钻详情"}（累计 ${r.drilled + 1}/${r.maxDetails}）…`,
			previewRows: l.slice(Math.max(0, n - 4), n + 1),
			startedAt: r.startedAt,
			updatedAt: Date.now()
		});
		let f = await chrome.tabs.get(e).catch(() => null), p, m = (t) => {
			p === void 0 && sn(t, {
				targetTabId: e,
				targetWindowId: f?.windowId,
				targetTabIndex: f?.index,
				targetUrl: f?.url || "",
				hasPendingManagedCreate: Wr > 0
			}) && (p = t.id);
		};
		chrome.tabs.onCreated.addListener(m);
		let h = "";
		d && l[n][d] ? h = l[n][d] : t.itemSelector?.trim() || (h = Object.values(l[n]).find((e) => {
			let t = (e || "").trim();
			return t.length >= 4 && !/^https?:\/\//i.test(t);
		}) || "");
		let g, _ = !1;
		try {
			await $(e), g = await chrome.tabs.sendMessage(e, {
				type: "SENTINEL_CLICK_ROW_FOR_DETAIL",
				itemSelector: t.itemSelector || "",
				rowIndex: n,
				matchText: h,
				clickTargetSelector: a.clickTargetSelector || "",
				clickTargetText: a.clickTargetText || "",
				drawerSelector: a.drawerSelector || "",
				closeModalSelector: a.closeModalSelector || "",
				drawerPreSteps: a.drawerPreSteps || [],
				detailTable: a.detailTable,
				runtimeParams: i,
				fields: a.fields || [],
				autoExtractBody: s,
				waitMs: Math.max(1800, c + 1400)
			});
		} catch {
			_ = !0;
		} finally {
			p === void 0 && g?.ok !== !1 && g?.outcome === "none" && await new Promise((e) => setTimeout(e, 450)), chrome.tabs.onCreated.removeListener(m);
		}
		g?.ok === !1 && (p = void 0);
		try {
			if (g?.outcome === "modal") {
				if (g.values) for (let [e, t] of Object.entries(g.values)) t && (l[n][e] = t);
				o && g.tableRows && g.tableRows.length > 0 && u.set(n, {
					columns: g.tableColumns || Object.keys(g.tableRows[0] || {}),
					rows: g.tableRows
				}), r.drilled++;
			} else if (p !== void 0) try {
				await di(p, 14e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1200)), await $(p);
				let e = await chrome.tabs.sendMessage(p, {
					type: "SENTINEL_EXTRACT_DETAIL_FIELDS",
					fields: a.fields || [],
					autoExtractBody: s,
					detailTable: a.detailTable,
					drawerPreSteps: a.drawerPreSteps || [],
					runtimeParams: i,
					drawerSelector: a.drawerSelector || ""
				});
				if (e?.ok && e.values) for (let [t, r] of Object.entries(e.values)) r && (l[n][t] = r);
				o && e?.tableRows && e.tableRows.length > 0 && u.set(n, {
					columns: e.tableColumns || Object.keys(e.tableRows[0] || {}),
					rows: e.tableRows
				}), e?.url && !l[n].详情链接 && (l[n].详情链接 = e.url), r.drilled++;
			} finally {
				await chrome.tabs.remove(p).catch(() => {}), await chrome.tabs.update(e, { active: !0 }).catch(() => {});
			}
			else if (g?.outcome === "navigated" || _) try {
				_ && await di(e, 14e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1100)), await $(e);
				let t = await chrome.tabs.sendMessage(e, {
					type: "SENTINEL_EXTRACT_DETAIL_FIELDS",
					fields: a.fields || [],
					autoExtractBody: s,
					detailTable: a.detailTable,
					drawerPreSteps: a.drawerPreSteps || [],
					runtimeParams: i,
					drawerSelector: a.drawerSelector || ""
				});
				if (t?.ok && t.values) for (let [e, r] of Object.entries(t.values)) r && (l[n][e] = r);
				o && t?.tableRows && t.tableRows.length > 0 && u.set(n, {
					columns: t.tableColumns || Object.keys(t.tableRows[0] || {}),
					rows: t.tableRows
				}), t?.url && !l[n].详情链接 && (l[n].详情链接 = t.url), r.drilled++;
			} finally {
				await chrome.tabs.goBack(e).catch(() => {}), await new Promise((e) => setTimeout(e, 1200)), await $(e).catch(() => {});
			}
		} catch {}
		await new Promise((e) => setTimeout(e, c));
	}
	return o && u.size > 0 ? Tt(l, u, a.detailTable) : l;
}
async function ki(e, t, n, r, i, a, o = {}) {
	let c = t.detailEnrich;
	if (!c?.enabled) return n;
	if (c.mode === "api_replay") {
		let l = c.detailApiReplay;
		if (!l?.urlTemplate?.trim()) return n;
		let f = Math.max(1, Math.min(500, c.maxDetails || 30)), p = Math.max(100, Math.min(8e3, c.delayMs || 350)), m = Math.min(n.length, f), h = n.map((e) => ({ ...e })), g = /* @__PURE__ */ new Map();
		await $(e);
		for (let n = 0; n < m && !await z(); n++) {
			await R({
				taskId: t.id,
				taskName: t.name,
				status: "running",
				currentPage: i,
				maxPages: a,
				rowCount: h.length,
				lastPageAdded: 0,
				message: `⚡ 详情接口直采中：${n + 1} / ${m}…`,
				previewRows: h.slice(-6),
				startedAt: r,
				updatedAt: Date.now()
			});
			try {
				let t = s(l, 1, {
					params: o,
					row: h[n]
				}), r = await chrome.tabs.sendMessage(e, {
					type: "SENTINEL_API_REPLAY_FETCH",
					url: t.url,
					method: t.method,
					headers: t.headers,
					body: t.body
				});
				if (r?.ok && r.text) {
					let e = JSON.parse(r.text), t = (l.arrayPath || "").trim(), i = t ? u(e, t, l.fieldMap || []) : [];
					if (i.length > 0) {
						let e = jt(i);
						g.set(n, {
							columns: e,
							rows: i
						});
					} else {
						let t = d(e, l.fieldMap || []);
						for (let [e, r] of Object.entries(t)) r && (h[n][e] = r);
					}
				}
			} catch {}
			n + 1 < m && await new Promise((e) => setTimeout(e, p));
		}
		return g.size > 0 ? Tt(h, g, c.detailTable || {
			enabled: !0,
			expandRows: !0
		}) : h;
	}
	if (c.mode === "click_row") return t.paginationMode === "api_replay" ? await Oi(e, t, n, {
		drilled: 0,
		maxDetails: Math.max(1, Math.min(200, c.maxDetails || 20)),
		startedAt: r,
		page: i || 1,
		maxPages: a,
		totalSoFar: 0
	}, o) : n;
	let l = !!c.detailTable?.enabled, f = c.autoExtractBody === !0 || c.autoExtractBody !== !1 && !l && (!c.fields || c.fields.length === 0);
	if (!c.linkColumn?.trim() || !f && !l && (!c.fields || c.fields.length === 0)) return n;
	let p = c.linkColumn.trim(), m = Math.max(1, Math.min(200, c.maxDetails || 30)), h = Math.max(150, Math.min(8e3, c.delayMs || 600)), g = [];
	for (let e = 0; e < n.length && g.length < m; e++) {
		let t = (n[e][p] || "").trim();
		/^https?:\/\//i.test(t) && g.push(e);
	}
	if (g.length === 0) return n;
	let _ = n.map((e) => ({ ...e })), v = /* @__PURE__ */ new Map(), y = 0, b = async () => {
		await R({
			taskId: t.id,
			taskName: t.name,
			status: "running",
			currentPage: i,
			maxPages: a,
			rowCount: _.length,
			lastPageAdded: 0,
			message: `二级详情页钻取中：${y} / ${g.length}…`,
			previewRows: _.slice(-6),
			startedAt: r,
			updatedAt: Date.now()
		});
	};
	if (await b(), c.mode === "fetch") {
		let e = 0, t = async () => {
			for (; e < g.length;) {
				if (await z()) return;
				let t = g[e++], n = _[t][p];
				try {
					let e = await fetch(n, {
						method: "GET",
						credentials: "include"
					});
					if (e.ok) {
						let r = await Tr(await e.text(), n, c.fields || [], f);
						for (let [e, n] of Object.entries(r)) n && (_[t][e] = n);
					}
				} catch {}
				y++, await b(), await new Promise((e) => setTimeout(e, h));
			}
		};
		return await Promise.all(Array.from({ length: Math.min(2, g.length) }, () => t())), _;
	}
	for (let e of g) {
		if (await z()) break;
		let t = _[e][p], n;
		try {
			if (n = (await J({
				url: t,
				active: !1
			})).id, n !== void 0) {
				await di(n, 14e3), await new Promise((e) => setTimeout(e, 1200)), await $(n);
				let t = await chrome.tabs.sendMessage(n, {
					type: "SENTINEL_EXTRACT_DETAIL_FIELDS",
					fields: c.fields || [],
					autoExtractBody: f,
					detailTable: c.detailTable,
					drawerPreSteps: c.drawerPreSteps || [],
					runtimeParams: o,
					drawerSelector: c.drawerSelector || ""
				});
				if (t?.ok && t.values) for (let [n, r] of Object.entries(t.values)) r && (_[e][n] = r);
				l && t?.tableRows && t.tableRows.length > 0 && v.set(e, {
					columns: t.tableColumns || Object.keys(t.tableRows[0] || {}),
					rows: t.tableRows
				});
			}
		} catch {} finally {
			n !== void 0 && await chrome.tabs.remove(n).catch(() => {});
		}
		y++, await b(), await new Promise((e) => setTimeout(e, h));
	}
	return l && v.size > 0 ? Tt(_, v, c.detailTable) : _;
}
async function Ai(e, t, n) {
	let r;
	if (n?.targetTabId !== void 0 && (r = await chrome.tabs.get(n.targetTabId).catch(() => void 0)), r || ([r] = await chrome.tabs.query({
		active: !0,
		lastFocusedWindow: !0
	})), !r?.id || !r.url || !/^https?:\/\//i.test(r.url)) return await R({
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
	let i = r.id, a = Date.now(), o = n?.resumeCheckpoint, c = e.mode === "single" || e.paginationMode === "none" ? 1 : Math.max(1, Math.min(500, e.maxPages || 10)), l = Math.max(1, Math.min(5e4, e.maxItems || 1e3));
	await nt(!1);
	let d = o ? [...o.rows] : [], p = o ? o.currentPage : 0, m = o ? Math.max(1, o.currentPage + 1) : 1, h = !1, g = o?.pageUrl || r.url || "", _ = o?.pageTitle || r.title || g, v = 0, y = e;
	await R({
		taskId: e.id,
		taskName: e.name,
		status: "running",
		currentPage: m,
		maxPages: c,
		rowCount: d.length,
		lastPageAdded: 0,
		message: o ? `从第 ${m} 页断点继续（已恢复 ${d.length} 条）…` : e.paginationMode === "api_replay" ? "准备通过 API 协议直采引擎发起高速翻页请求…" : "准备连接当前页面并提取第 1 页…",
		previewRows: d.slice(-6),
		startedAt: a,
		updatedAt: Date.now()
	});
	let b = async (e) => {
		await tt({
			taskId: y.id,
			taskName: y.name,
			tabId: i,
			pageUrl: g,
			pageTitle: _,
			currentPage: e,
			maxPages: c,
			columns: jt(d, y.fields),
			rows: d,
			seenFingerprints: [],
			updatedAt: (/* @__PURE__ */ new Date()).toISOString()
		});
	};
	try {
		let e = await P(), x = Ct(y, n?.runtimeParams);
		if (!o && y.preSteps && y.preSteps.length > 0) {
			await $(i), await R({
				taskId: y.id,
				taskName: y.name,
				status: "running",
				currentPage: 0,
				maxPages: c,
				rowCount: d.length,
				lastPageAdded: 0,
				message: `正在按入参执行前置筛选操作（共 ${y.preSteps.length} 步）…`,
				previewRows: [],
				startedAt: a,
				updatedAt: Date.now()
			});
			let e = await chrome.tabs.sendMessage(i, {
				type: "SENTINEL_RUN_SCRAPE_STEPS",
				steps: y.preSteps,
				params: x
			});
			if (!e?.ok) throw Error(e?.error || "前置筛选步骤执行失败，请检查选择器或入参配置");
			let t = await chrome.tabs.get(i).catch(() => null);
			t?.url && (g = t.url), t?.title && (_ = t.title), await new Promise((e) => setTimeout(e, 350));
		}
		if (y.paginationMode === "api_replay") {
			let e = y.apiReplay;
			if (!e?.urlTemplate?.trim()) throw Error("请先在 API 协议直采设置中选择已录制的接口或填写接口 URL");
			await $(i);
			let t = Math.max(120, Math.min(5e3, y.waitMs || 350));
			for (let n = m; n <= c; n++) {
				if (await z()) {
					h = !0;
					break;
				}
				let r = s(e, n, { params: x }), o = await chrome.tabs.sendMessage(i, {
					type: "SENTINEL_API_REPLAY_FETCH",
					url: r.url,
					method: r.method,
					headers: r.headers,
					body: r.body
				});
				if (!o?.ok) {
					if (o?.status === 401 || o?.status === 403) {
						h = !0, await br(i, `API 返回 HTTP ${o.status}，登录态可能过期，已保存断点`, !0);
						break;
					}
					throw Error(o?.error || `API 直采第 ${n} 页失败（HTTP ${o?.status || 0}）`);
				}
				let f;
				try {
					f = JSON.parse(o.text || "null");
				} catch {
					throw Error(`第 ${n} 页接口未返回有效 JSON`);
				}
				let m = u(f, e.arrayPath, e.fieldMap || []), { merged: g, addedCount: _ } = At(d, m, y.dedupeByRow !== !1, l);
				if (d = g, p = n, await b(n), await R({
					taskId: y.id,
					taskName: y.name,
					status: "running",
					currentPage: n,
					maxPages: c,
					rowCount: d.length,
					lastPageAdded: _,
					message: `⚡ API 协议直采第 ${n} / ${c} 页（本页 +${_}，累计 ${d.length} 条）`,
					previewRows: d.slice(-6),
					startedAt: a,
					updatedAt: Date.now()
				}), d.length >= l || n >= c || m.length === 0 || _ === 0) break;
				let v = y.humanDelayJitter ? Math.floor(Math.random() * 250) : 0;
				await new Promise((e) => setTimeout(e, t + v));
			}
		} else if (y.paginationMode === "all_matching_tabs") {
			let e = await chrome.tabs.query({ windowId: r.windowId }), t = (y.urlPattern || "").trim();
			if (!t) try {
				t = `${new URL(r.url).origin}/*`;
			} catch {
				t = "*";
			}
			let n = e.filter((e) => e.id !== void 0 && e.url && /^https?:\/\//i.test(e.url) && f(e.url, t)), i = Math.min(c, Math.max(1, n.length));
			for (let e = Math.max(0, m - 1); e < i; e++) {
				if (await z()) {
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
					let r = (n?.rows || []).map((e) => ({
						...e,
						来源页面: e.来源页面 || n?.pageTitle || t.title || "",
						页面链接: e.页面链接 || n?.pageUrl || t.url || ""
					})), { merged: o, addedCount: s } = At(d, r, y.dedupeByRow !== !1, l);
					d = o, p = e + 1, await b(p), await R({
						taskId: y.id,
						taskName: y.name,
						status: "running",
						currentPage: e + 1,
						maxPages: i,
						rowCount: d.length,
						lastPageAdded: s,
						message: `已采集第 ${e + 1} / ${i} 个标签页（累计 ${d.length} 条）`,
						previewRows: d.slice(-6),
						startedAt: a,
						updatedAt: Date.now()
					});
				} catch {}
			}
		} else {
			await $(i);
			let t = {
				drilled: 0,
				maxDetails: Math.max(1, Math.min(200, y.detailEnrich?.maxDetails || 20)),
				startedAt: a,
				page: 1,
				maxPages: c,
				totalSoFar: d.length
			};
			for (let n = m; n <= c; n++) {
				if (await z()) {
					h = !0;
					break;
				}
				y.preScrollPage && (await R({
					taskId: y.id,
					taskName: y.name,
					status: "running",
					currentPage: n,
					maxPages: c,
					rowCount: d.length,
					lastPageAdded: 0,
					message: `第 ${n} 页：正在慢速滚屏以触发懒加载商品与主图…`,
					previewRows: d.slice(-6),
					startedAt: a,
					updatedAt: Date.now()
				}), await chrome.tabs.sendMessage(i, { type: "SENTINEL_SCRAPE_PRESCROLL" }).catch(() => {}));
				let r = await chrome.tabs.sendMessage(i, {
					type: "SENTINEL_SCRAPE_EXTRACT_PAGE",
					task: y
				});
				if (n === 1 && y.mode === "list" && y.itemSelector.trim() && r?.ok && !r.challengeDetected && (r.rows?.length || 0) === 0) {
					await R({
						taskId: y.id,
						taskName: y.name,
						status: "running",
						currentPage: 1,
						maxPages: c,
						rowCount: d.length,
						lastPageAdded: 0,
						message: "检测到原选择器失效，正在呼叫 AI 自动自愈修复选择器…",
						previewRows: d.slice(-6),
						startedAt: a,
						updatedAt: Date.now()
					});
					let t = await Di(i, y, e);
					if (t) {
						y = {
							...y,
							itemSelector: t
						};
						let e = await chrome.tabs.sendMessage(i, {
							type: "SENTINEL_SCRAPE_EXTRACT_PAGE",
							task: y
						});
						e?.ok && (e.rows?.length || 0) > 0 && (r = e, await Xe(y).catch(() => {}), await br(i, `AI 已自动自愈选择器并恢复提取（命中 ${e.rows.length} 条）`));
					}
				}
				if (!r?.ok) throw Error(`第 ${n} 页提取失败（请确认选择器有效并保持页面打开）`);
				if (r.challengeDetected) {
					h = !0, await b(p), await br(i, `${r.challengeDetected}（已保存断点，完成验证后可一键继续）`, !0);
					break;
				}
				p = n, g = r.pageUrl || g, _ = r.pageTitle || _;
				let o = r.rows || [];
				y.detailEnrich?.enabled && y.detailEnrich.mode === "click_row" && o.length > 0 && t.drilled < t.maxDetails && (t.page = n, t.totalSoFar = d.length, o = await Oi(i, y, o, t, x), await z() && (h = !0));
				let { merged: s, addedCount: u } = At(d, o, y.dedupeByRow !== !1, l);
				if (d = s, await b(n), await R({
					taskId: y.id,
					taskName: y.name,
					status: "running",
					currentPage: n,
					maxPages: c,
					rowCount: d.length,
					lastPageAdded: u,
					message: `已完成第 ${n} / ${c} 页（本页新增 ${u} 条，累计 ${d.length} 条）`,
					previewRows: d.slice(-6),
					startedAt: a,
					updatedAt: Date.now()
				}), h || d.length >= l || n >= c || y.paginationMode === "none" || y.mode === "single") break;
				if (n > m && u === 0) {
					if (v++, y.paginationMode === "click_next" || v >= 2) break;
				} else v = 0;
				if (y.paginationMode === "click_next" && (!r.nextPageFound || r.nextPageDisabled)) break;
				if (await z()) {
					h = !0;
					break;
				}
				if (y.humanDelayJitter) {
					let e = 450 + Math.floor(Math.random() * 1250);
					await new Promise((t) => setTimeout(t, e));
				}
				await R({
					taskId: y.id,
					taskName: y.name,
					status: "running",
					currentPage: n,
					maxPages: c,
					rowCount: d.length,
					lastPageAdded: u,
					message: y.paginationMode === "scroll_load" ? `正在向下滚动加载第 ${n + 1} 批数据…` : `正在点击翻页前往第 ${n + 1} 页…`,
					previewRows: d.slice(-6),
					startedAt: a,
					updatedAt: Date.now()
				});
				try {
					if (!(await chrome.tabs.sendMessage(i, {
						type: "SENTINEL_SCRAPE_ADVANCE",
						task: y,
						prevFingerprint: r.pageFingerprint || ""
					}))?.advanced) break;
				} catch {
					try {
						await di(i, 16e3), await new Promise((e) => setTimeout(e, Math.max(800, y.waitMs || 1500))), await $(i);
					} catch {
						break;
					}
				}
			}
		}
		!h && y.detailEnrich?.enabled && d.length > 0 && (d = await ki(i, y, d, a, p, c, x)), d = wt(d, y, x);
		let S = [...e.globalRedactPatterns || [], ...y.redactPatterns || []], C = Mt(d, S), w = jt(C, y.fields), T = {
			id: `sres_${Date.now().toString(36)}`,
			taskId: y.id,
			taskName: y.name,
			pageUrl: g,
			pageTitle: _,
			pagesScraped: p,
			stoppedByUser: h,
			columns: w,
			rows: C,
			createdAt: (/* @__PURE__ */ new Date()).toISOString()
		};
		await $e(T), h ? d.length > 0 && await b(p) : await tt(null);
		let E = h ? `已暂停并保存断点：共保留 ${p} 页 / ${C.length} 条数据` : `采集完成：共 ${p} 页 / ${C.length} 条数据`;
		if (t && C.length > 0) try {
			let e = await Ei(y, T, i);
			E = e.ok ? `${E} · ${e.detail}` : `${E}（投递失败：${e.detail}）`;
		} catch (e) {
			E = `${E}（投递失败：${e instanceof Error ? e.message : String(e)}）`;
		}
		else await br(i, E);
		return await R({
			taskId: y.id,
			taskName: y.name,
			status: h ? "stopped" : "done",
			currentPage: p,
			maxPages: c,
			rowCount: C.length,
			lastPageAdded: 0,
			message: E,
			previewRows: C.slice(0, 8),
			startedAt: a,
			updatedAt: Date.now()
		}), T;
	} catch (e) {
		let t = e instanceof Error ? e.message : String(e);
		return d.length > 0 && await b(p), await R({
			taskId: y.id,
			taskName: y.name,
			status: "error",
			currentPage: p,
			maxPages: c,
			rowCount: d.length,
			lastPageAdded: 0,
			message: `采集中断：${t}${d.length > 0 ? "（已保留断点，可一键续采）" : ""}`,
			previewRows: d.slice(0, 6),
			startedAt: a,
			updatedAt: Date.now()
		}), await br(i, `采集失败：${t}`, !0), null;
	}
}
var ji = !1;
async function Mi() {
	return (await chrome.tabs.query({})).filter((e) => e.id !== void 0 && e.url && /^https?:\/\//i.test(e.url)).slice(0, 30).map((e) => ({
		id: e.id,
		title: (e.title || e.url || "").slice(0, 120),
		url: e.url || "",
		active: !!e.active
	}));
}
async function Ni(e) {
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
async function Pi(e, t, n, r, i, a) {
	let o = Z(e, r)[0], s;
	if (o?.id !== void 0) o.discarded && (await X(o.id, 14e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1200)), o = await chrome.tabs.get(o.id).catch(() => o) || o);
	else if (e.targetUrl && G(e.targetUrl)) {
		let t = await J({
			url: e.targetUrl,
			active: !1
		});
		t.id !== void 0 && (s = t.id, o = await K(t.id, 16e3) || t);
	}
	if (!o?.id) return {
		ok: !1,
		error_code: "target_tab_not_found",
		error: "未找到已打开的来源列表标签页，且规则未配置可用的目标 URL"
	};
	let c = o.id, l = await chrome.tabs.get(c).catch(() => o), u = l?.url || e.targetUrl || "";
	if (Un(e.targetUrl || "", u, l?.title || "", "", i)) return {
		ok: !1,
		error_code: "auth_expired",
		error: zt,
		page_url: u,
		tempPortalTabId: s
	};
	let d = (n || "").trim();
	if (!d) return {
		ok: !1,
		error_code: "drilldown_failed",
		error: "缺少目标条目标题，无法在来源列表页自动定位下钻",
		page_url: u,
		tempPortalTabId: s
	};
	let f = await chrome.tabs.get(c).catch(() => null), p = f?.url || e.targetUrl || "", m, h = /* @__PURE__ */ new Set(), g = null, _ = new Promise((e) => {
		g = e;
	}), v = (e) => {
		m === void 0 && (m = e, g?.(e));
	}, y = (t) => {
		if (m !== void 0) return;
		let n = {
			targetTabId: c,
			targetWindowId: f?.windowId,
			targetTabIndex: f?.index,
			targetUrl: p,
			hasPendingManagedCreate: Wr > 0
		};
		if (sn(t, n)) v(t.id);
		else if (t.id !== void 0 && cn(t, n)) {
			let n = t, r = (n.pendingUrl || n.url || "").trim();
			if (an(p, r) && !U(r, e)) {
				v(t.id);
				return;
			}
			h.add(t.id);
		}
	}, b = (t, n, r) => {
		if (m !== void 0 || !h.has(t)) return;
		let i = (n.url || r.url || "").trim();
		i && i !== "about:blank" && an(p, i) && !U(i, e) && v(t);
	};
	chrome.tabs.onCreated.addListener(y), chrome.tabs.onUpdated.addListener(b);
	let x, S = !1;
	try {
		let e = await Vr(c, {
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
		x = e.clickRes, S = e.channelClosedForNav;
	} finally {
		if (m === void 0 && h.size > 0) for (let t of h) {
			let n = ((await chrome.tabs.get(t).catch(() => null))?.url || "").trim();
			if (n && an(p, n) && !U(n, e)) {
				v(t);
				break;
			}
		}
		m === void 0 && !S && x?.ok !== !1 && x?.outcome === "none" && await Promise.race([_, new Promise((e) => setTimeout(e, 2500))]), chrome.tabs.onCreated.removeListener(y), chrome.tabs.onUpdated.removeListener(b);
	}
	if (x?.ok === !1 && (m = void 0), m !== void 0) {
		a?.("opening_detail", "正在打开详情页并等待加载…");
		let e = await K(m, 16e3);
		return {
			ok: !0,
			targetTabId: m,
			targetTabWindowId: e?.windowId,
			createdTempTab: !0,
			tempPortalTabId: s,
			openedModal: !1,
			navigatedBack: !1
		};
	}
	return x?.outcome === "modal" ? (a?.("opening_detail", "正在打开详情页并等待加载…"), {
		ok: !0,
		targetTabId: c,
		targetTabWindowId: l?.windowId,
		createdTempTab: s !== void 0,
		openedModal: !0,
		navigatedBack: !1
	}) : x?.outcome === "navigated" || S ? (a?.("opening_detail", "正在打开详情页并等待加载…"), {
		ok: !0,
		targetTabId: c,
		targetTabWindowId: (await K(c, 16e3))?.windowId ?? l?.windowId,
		createdTempTab: s !== void 0,
		openedModal: !1,
		navigatedBack: s === void 0
	}) : {
		ok: !1,
		error_code: "drilldown_failed",
		error: x?.error || `未能在来源列表页通过标题「${d.slice(0, 36)}」打开对应详情页（条目可能已处理或不在当前页）`,
		page_url: u,
		tempPortalTabId: s
	};
}
async function Fi(e, t, n, r, i, a, o, s, c, l, u) {
	c?.("verifying_page", "正在校验登录态与页面操作按钮…");
	let d = await chrome.tabs.get(e).catch(() => null);
	if (!d) return {
		curUrl: s || "",
		authExpired: !1,
		execRes: {
			ok: !1,
			error_code: "target_tab_not_found",
			page_url: s || "",
			error: "目标详情页标签页已关闭"
		}
	};
	let f = d.url || s || "";
	if (Un(t, f, d.title || "", "", n)) return {
		curUrl: f,
		authExpired: !0
	};
	let p = () => ({
		ok: !0,
		detail: `已完成「${r.label || "操作"}」（目标详情页提交后已自动关闭）`,
		page_url: f
	}), m = !1, h = !1, g = (t) => {
		t === e && m && (h = !0);
	};
	chrome.tabs.onRemoved.addListener(g);
	try {
		c?.("executing_action", `正在执行「${r.label || "操作"}」…`);
		let d = await Hr(e, {
			requestedUrl: t,
			authRedirectPatterns: n,
			action: r,
			userInput: i,
			formValues: l,
			formFields: u,
			itemId: a,
			itemTitle: o,
			detailUrl: s
		}, () => {
			m = !0;
		});
		return !d && m && (h || !await chrome.tabs.get(e).catch(() => null)) ? {
			curUrl: f,
			authExpired: !1,
			execRes: p()
		} : {
			curUrl: f,
			authExpired: !1,
			execRes: d
		};
	} catch (t) {
		let n = t instanceof Error ? t.message : String(t), r = h || /no tab with id|message channel closed|message port closed|receiving end does not exist|tab was closed|could not establish connection/i.test(n);
		if (m && r) {
			h || await new Promise((e) => setTimeout(e, 150));
			let t = h ? null : await chrome.tabs.get(e).catch(() => null);
			if (h || !t) return {
				curUrl: f,
				authExpired: !1,
				execRes: p()
			};
		}
		throw t;
	} finally {
		chrome.tabs.onRemoved.removeListener(g);
	}
}
async function Ii(e, t, n) {
	let r = (e, t) => {
		try {
			n?.reportProgress?.(e, t);
		} catch {}
	}, i = async (r) => {
		n?.sendResult ? await n.sendResult(r) : await de(e, t.id, r);
	};
	try {
		if (t.action === "list_tabs") {
			await i({
				ok: !0,
				data: { tabs: await Mi() }
			});
			return;
		}
		if (t.action === "list_scrape_tasks") {
			await i({
				ok: !0,
				data: { tasks: (await Je()).map((e) => ({
					id: e.id,
					name: e.name,
					target_url: Dt(e),
					url_pattern: e.urlPattern || "",
					mode: e.mode,
					pagination_mode: e.paginationMode,
					has_detail_table: !!(e.detailEnrich?.enabled && e.detailEnrich.detailTable?.enabled),
					input_params: (e.inputParams || []).map((e) => ({
						key: e.key,
						label: e.label,
						default_value: e.defaultValue,
						...e.options && e.options.length > 0 ? { options: e.options } : {}
					})),
					updated_at: e.updatedAt
				})) }
			});
			return;
		}
		if (t.action === "sniff_page") {
			let e = await Ni(t.payload?.tab_id);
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
			let n = t.payload?.params, a = {};
			if (n && typeof n == "object" && !Array.isArray(n)) for (let [e, t] of Object.entries(n)) e.trim() && t != null && (a[e.trim()] = String(t));
			let o = String(t.payload?.task_id || "").trim(), s = String(t.payload?.task_name || "").trim(), c;
			if (o || s) {
				let e = (await Je()).find((e) => o && e.id === o || s && e.name.trim().toLowerCase() === s.toLowerCase());
				if (!e) {
					await i({
						ok: !1,
						error: `未找到已保存的采集方案「${o || s}」`
					});
					return;
				}
				c = { ...e };
			}
			let l = t.payload?.tab_id, u = l != null && Number.isInteger(Number(l)) && Number(l) > 0, d = String(t.payload?.target_url || "").trim() || (c ? Dt(c) : ""), p = !u && /^https?:\/\//i.test(d) && t.payload?.open_new_tab !== !1 && t.payload?.reuse_tab !== !0, m, h = !1, g = !!t.payload?.keep_tab;
			try {
				if (u) m = await Ni(l);
				else if (p) {
					r("opening_tab", `正在新建标签页打开 ${d}…`);
					let e = await J({
						url: d,
						active: !1
					});
					e.id !== void 0 && (h = !0, m = await K(e.id, 22e3) || e, await new Promise((e) => setTimeout(e, 1800)));
				} else if (c && (c.urlPattern || d)) {
					let e = await chrome.tabs.query({}), t = (c.urlPattern || d).trim(), n = e.find((e) => e.id !== void 0 && e.url && /^https?:\/\//i.test(e.url) && f(e.url, t));
					if (n?.id !== void 0) m = n, n.discarded && (await X(n.id, 16e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1200)), m = await chrome.tabs.get(n.id).catch(() => n) || n);
					else if (/^https?:\/\//i.test(d)) {
						r("opening_tab", `未发现已打开页面，正在新建标签页打开 ${d}…`);
						let e = await J({
							url: d,
							active: !1
						});
						e.id !== void 0 && (h = !0, m = await K(e.id, 22e3) || e, await new Promise((e) => setTimeout(e, 1800)));
					}
				}
				if (m ||= await Ni(l), !m?.id || !m.url) {
					await i({
						ok: !1,
						error: "未找到可采集的 http/https 标签页（请在采集方案中配置目标网页 URL 或打开目标页）"
					});
					return;
				}
				await $(m.id);
				let n, o = "", s = String(t.payload?.goal || "提取页面列表结构化数据").trim();
				if (c) n = c, o = `使用已保存采集方案「${c.name}」执行`;
				else {
					let t = (await chrome.tabs.sendMessage(m.id, { type: "SENTINEL_SNIFF_PAGE" }))?.sniff;
					if (!t) {
						await i({
							ok: !1,
							error: "无法嗅探目标页面结构"
						});
						return;
					}
					let r = await oe(e, {
						goal: s,
						mode: "scrape",
						sniff: t
					});
					o = r.explanation || "", n = Et({
						urlPattern: m.url.split("#")[0],
						targetUrl: m.url.split("#")[0],
						name: r.task_name || r.name || m.title || "远程采集"
					}), n.itemSelector = r.item_selector, n.fields = (r.fields || []).map((e, t) => ({
						id: `rf_${t}_${Date.now().toString(36)}`,
						name: e.name,
						selector: e.selector,
						extractType: e.extract_type || "text"
					})), r.detail_enrich?.enabled && (n.detailEnrich = {
						enabled: !0,
						mode: r.detail_enrich.mode || (r.detail_enrich.link_column ? "tab" : "click_row"),
						linkColumn: r.detail_enrich.link_column || "",
						clickTargetSelector: r.detail_enrich.click_target_selector || "",
						clickTargetText: r.detail_enrich.click_target_text || "",
						autoExtractBody: r.detail_enrich.auto_extract_body !== !1,
						maxDetails: r.detail_enrich.max_details || 20,
						delayMs: r.detail_enrich.delay_ms || 650,
						...r.detail_enrich.detail_table?.enabled ? { detailTable: {
							enabled: !0,
							tableSelector: r.detail_enrich.detail_table.table_selector || "",
							expandRows: r.detail_enrich.detail_table.expand_rows !== !1,
							columnPrefix: r.detail_enrich.detail_table.column_prefix || "",
							maxRows: r.detail_enrich.detail_table.max_rows || 200,
							scrollToLoad: !0
						} } : {},
						fields: (r.detail_enrich.fields || []).map((e, t) => ({
							id: `rdf_${t}_${Date.now().toString(36)}`,
							name: e.name,
							selector: e.selector,
							extractType: e.extract_type || "text"
						}))
					}), n.paginationMode = r.pagination_mode || "none", n.nextPageSelector = r.next_page_selector || "", n.maxPages = r.max_pages || 5;
				}
				let _ = Number(t.payload?.max_pages), v = Number(t.payload?.max_items);
				Number.isFinite(_) && _ > 0 && (n.maxPages = Math.min(50, _)), Number.isFinite(v) && v > 0 && (n.maxItems = Math.min(1e4, v));
				let y = Ct(n, a);
				await chrome.tabs.sendMessage(m.id, {
					type: "SENTINEL_PREVIEW_HIGHLIGHT",
					itemSelector: n.itemSelector,
					nextSelector: n.nextPageSelector,
					message: `星序 Agent 正在远程采集：${n.name}`
				}).catch(() => {});
				let b = await Ai(n, !1, {
					targetTabId: m.id,
					runtimeParams: y
				});
				if (!b) {
					await i({
						ok: !1,
						error: (await Ze().catch(() => null))?.message || "远程采集未返回结果"
					});
					return;
				}
				b.stoppedByUser && (g = !0);
				let x = b.rows, S = b.columns, C = "";
				if (t.payload?.auto_clean && x.length > 0) try {
					let t = await ce(e, {
						columns: S,
						rows: x.slice(0, 150),
						goal: s
					});
					t.rows?.length && (x = t.rows, S = [...S, ...t.added_columns || []], C = t.summary || "");
				} catch {}
				let w = 0, T = [];
				if (t.payload?.track_price && x.length > 0) try {
					let t = await le(e, {
						sourceRule: n.name,
						pageUrl: b.pageUrl,
						rows: x.slice(0, 200)
					});
					w = t.ingested, T = t.alerts || [];
				} catch {}
				await i({
					ok: !0,
					data: {
						task_id: n.id,
						task_name: n.name,
						params: y,
						plan_explanation: o,
						page_url: b.pageUrl,
						page_title: b.pageTitle,
						pages_scraped: b.pagesScraped,
						stopped_by_user: !!b.stoppedByUser,
						opened_new_tab: h,
						row_count: x.length,
						columns: S,
						rows: x.slice(0, 5e3),
						cleaned_summary: C || void 0,
						series_ingested: w || void 0,
						series_alerts: T.length > 0 ? T : void 0
					}
				});
			} finally {
				h && m?.id !== void 0 && !g && await chrome.tabs.remove(m.id).catch(() => {});
			}
			return;
		}
		if (t.action === "execute_action") {
			let e = Vn(t.payload);
			if (!e.ok) {
				await i({
					ok: !1,
					data: { error_code: e.error_code },
					error: e.error
				});
				return;
			}
			let { payload: n, effectiveInput: a } = e, [o, s] = await Promise.all([F(), I()]), c = n.rule_id ? o.find((e) => e.id === n.rule_id) : void 0, l = c?.drilldownProfiles?.find((e) => e.id === n.subtype_id) || c?.drilldownProfiles?.[0], u = n.auth_redirect_patterns || c?.authRedirectPatterns || "login,signin,sso,cas/login,oauth,authorize,auth/login,passport", d = (n.detail_url || "").trim(), f = (n.item_title || "").trim(), p = await chrome.tabs.query({}), m = "";
			if (c && l?.detailUrlResolveSteps?.length) {
				let e = s[c.id], t;
				if (e?.lastItemMeta) {
					for (let [r, i] of Object.entries(e.lastItemMeta)) if (n.item_id && i.itemId === n.item_id || f && (i.title === f || r === f)) {
						t = i.sourceFields;
						break;
					}
				}
				if (t ||= await ti(c, n.item_id || "", f, Z(c, p)[0])) {
					r("opening_detail", "正在通过接口换取最新详情跳转链接…");
					let e = await ni(c, l, t, Z(c, p)[0]);
					e.url && H(e.url, c) && (m = e.url, d = e.url);
				}
			}
			let h = G(d) && !U(d, c), g = async (e, t, a, o) => {
				r("capturing_receipt", "操作已触发，正在确认结果与截取回执…"), await new Promise((e) => setTimeout(e, 1e3));
				let s = await chrome.tabs.get(e).catch(() => null), c = "";
				s?.active && (c = await Cr(s.windowId ?? t)), await i({
					ok: !0,
					data: {
						detail: a.detail || `已完成「${n.action.label || "操作"}」`,
						page_url: s?.url || a.page_url || o,
						...c ? { screenshot_base64: c } : {}
					}
				});
			}, _ = async (e, t) => {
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
			}, v = !h;
			if (h) {
				r("opening_detail", "正在打开详情页并等待加载…");
				let e, t, o = !1;
				try {
					let s = d.replace(/\/+$/, ""), l = p.find((e) => e.id === void 0 || !e.url ? !1 : e.url === d || e.url.replace(/\/+$/, "") === s);
					if (l?.id !== void 0) e = l.id, t = l.windowId, l.discarded && (await X(e, 14e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1200)));
					else {
						let n = await J({
							url: d,
							active: !1
						});
						e = n.id, t = n.windowId, o = !0, e !== void 0 && await K(e, 18e3, {
							shouldKeepWaiting: (e) => (c ? U(e, c) : !1) || nn(e),
							maxHoldMs: 1e4
						});
					}
					if (e === void 0) {
						await i({
							ok: !1,
							data: { error_code: "target_tab_not_found" },
							error: "无法打开目标详情页标签页"
						});
						return;
					}
					let h = await Fi(e, d, u, n.action, a, n.item_id, f || void 0, d, r, n.form_values, n.form_fields);
					if (h.authExpired) {
						if (!m && c && f) v = !0;
						else {
							await i({
								ok: !1,
								data: {
									error_code: "auth_expired",
									page_url: h.curUrl
								},
								error: zt
							});
							return;
						}
					} else if (h.execRes?.ok) {
						await g(e, t, h.execRes, h.curUrl);
						return;
					} else if (h.execRes?.error_code === "selector_not_found" && c && f) v = !0;
					else {
						await _(h.execRes, h.curUrl);
						return;
					}
				} finally {
					o && e !== void 0 && await chrome.tabs.remove(e).catch(() => {});
				}
			}
			if (v && c && f) {
				r("locating_portal", "正在来源列表页定位条目…");
				let e;
				try {
					if (e = await Pi(c, l, f, p, u, r), !e.ok) {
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
					let t = await Fi(e.targetTabId, "", u, n.action, a, n.item_id, f, d, r, n.form_values, n.form_fields);
					if (t.authExpired) {
						await i({
							ok: !1,
							data: {
								error_code: "auth_expired",
								page_url: t.curUrl
							},
							error: zt
						});
						return;
					}
					if (!t.execRes?.ok) {
						await _(t.execRes, t.curUrl);
						return;
					}
					await g(e.targetTabId, e.targetTabWindowId, t.execRes, t.curUrl);
					return;
				} finally {
					e?.ok ? (e.createdTempTab ? await chrome.tabs.remove(e.targetTabId).catch(() => {}) : e.navigatedBack && await chrome.tabs.goBack(e.targetTabId).catch(() => {}), e.tempPortalTabId !== void 0 && e.tempPortalTabId !== e.targetTabId && await chrome.tabs.remove(e.tempPortalTabId).catch(() => {})) : e?.tempPortalTabId !== void 0 && await chrome.tabs.remove(e.tempPortalTabId).catch(() => {});
				}
			}
			r("locating_portal", "正在来源列表页定位条目…");
			let y, b, x = !1, S = d || c?.targetUrl || c?.urlPattern || "";
			try {
				let e = c ? Z(c, p)[0] : void 0;
				if (e?.id !== void 0) y = e.id, b = e.windowId, e.discarded && (await X(y, 14e3).catch(() => {}), await new Promise((e) => setTimeout(e, 1200)));
				else if (c?.targetUrl && G(c.targetUrl)) {
					r("opening_detail", "正在打开详情页并等待加载…");
					let e = await J({
						url: c.targetUrl,
						active: !1
					});
					y = e.id, b = e.windowId, x = !0, y !== void 0 && await K(y, 16e3);
				}
				if (y === void 0) {
					await i({
						ok: !1,
						data: { error_code: "target_tab_not_found" },
						error: "未找到目标详情页或匹配的已打开规则标签页"
					});
					return;
				}
				let t = await Fi(y, S, u, n.action, a, n.item_id, f || void 0, d, r, n.form_values, n.form_fields);
				if (t.authExpired) {
					await i({
						ok: !1,
						data: {
							error_code: "auth_expired",
							page_url: t.curUrl
						},
						error: zt
					});
					return;
				}
				if (!t.execRes?.ok) {
					await _(t.execRes, t.curUrl);
					return;
				}
				await g(y, b, t.execRes, t.curUrl);
			} finally {
				x && y !== void 0 && await chrome.tabs.remove(y).catch(() => {});
			}
			return;
		}
		if (t.action === "refresh_detail") {
			let e = t.payload || {}, n = String(e.rule_id || "").trim(), a = String(e.subtype_id || "").trim(), o = String(e.item_id || "").trim(), s = String(e.item_title || "").trim(), c = String(e.detail_url || "").trim(), l = await F();
			await Zr(((n ? l.find((e) => e.id === n) : void 0) || (c ? l.find((e) => e.urlPattern && f(c, e.urlPattern)) : void 0))?.id || n, async () => {
				let [t, l, u, d] = await Promise.all([
					F(),
					I(),
					P(),
					chrome.tabs.query({})
				]), p = (n ? t.find((e) => e.id === n) : void 0) || (c ? t.find((e) => e.urlPattern && f(c, e.urlPattern)) : void 0), h = p ? l[p.id] : void 0, g = "";
				if (h?.lastItemMeta) {
					for (let [e, t] of Object.entries(h.lastItemMeta)) if (o && t.itemId === o || s && (t.title === s || e === s)) {
						g = e, (!G(c) || p && U(c, p)) && t.detailUrl && H(t.detailUrl, p) && (c = t.detailUrl);
						break;
					}
				}
				p && U(c, p) && (c = "");
				let _ = p?.captureMode === "list" || p?.captureMode === "xhr", v = h?.lastCheckedAt ? Date.now() - h.lastCheckedAt : 1e400, y = !!h && v < 9e5 && h?.emptySinceAt === void 0 && h?.lastStatus !== "auth_expired" && h?.lastStatus !== "error" && h?.lastStatus !== "skipped";
				if (_ && y && !g && (o || s)) {
					let e = s.toLowerCase();
					if (!(h?.lastItems || []).some((t) => {
						let n = (t || "").trim().toLowerCase();
						return !!(n && e && (n.includes(e) || e.includes(n)));
					})) {
						await i({
							ok: !1,
							data: { error_code: "item_not_found" },
							error: "源站列表中已不存在该条目，已自动销项"
						});
						return;
					}
				}
				let b = a && p?.drilldownProfiles ? p.drilldownProfiles.find((e) => e.id === a) : void 0, x = !b && p?.drilldownProfiles?.length ? wn(p.drilldownProfiles, {
					itemText: s || g,
					title: s,
					detailUrl: c,
					pageUrl: p.targetUrl || p.urlPattern || c
				})?.profile : void 0, S = b || x || p?.drilldownProfiles?.[0] || Wt({
					name: "实时详情刷新",
					detailMode: G(c) ? "tab" : "click_row",
					autoExtractBody: !0
				}), C = p || er({
					id: n || "adhoc_refresh",
					name: "实时详情刷新",
					urlPattern: c,
					targetUrl: c,
					selector: "body",
					detectAuthExpiry: !0,
					authRedirectPatterns: String(e.auth_redirect_patterns || "login,signin,sso,cas/login,oauth,authorize,auth/login,passport"),
					drilldownProfiles: [S]
				});
				r("opening_detail", "正在重新抓取最新详情页字段…");
				let w = p ? Z(p, d)[0] : void 0, T = g ? h?.lastItemMeta?.[g]?.sourceFields : void 0;
				p && S.detailUrlResolveSteps?.length && !T && (T = await ti(p, o, s || g, w));
				let E = !!(S.detailUrlResolveSteps?.length && T && S.detailMode !== "click_row"), D, ee = !E && (S.detailMode === "click_row" || !H(c, p)), O = { refreshedTabIds: /* @__PURE__ */ new Set() };
				if (ee && p && !w && p.targetUrl && G(p.targetUrl)) {
					r("locating_portal", "正在后台打开来源列表页定位条目…");
					let e = await J({
						url: p.targetUrl,
						active: !1
					});
					D = e.id, D !== void 0 && (O.tempPortalTabId = D, w = await K(D, 14e3) || e, await new Promise((e) => setTimeout(e, 1500)));
				}
				try {
					let e = s || g || T ? {
						text: g || s,
						title: s || g,
						...H(c, p) ? { detailUrl: c } : {},
						fields: T || {}
					} : void 0, t = await ri(C, S, c, e, w, s || g, O), n = [...u.globalRedactPatterns || [], ...C.redactPatterns || []], r = {};
					for (let [e, i] of Object.entries(t.detailFields || {})) {
						let t = m(i, n);
						t && (r[e] = t);
					}
					let a = m(t.detailBody || "", n), o = V(t.formFields), l = H(t.detailUrl, p) ? t.detailUrl : H(c, p) ? c : "", d = Object.keys(r).length > 0 || a.length > 0 || o.length > 0;
					if (!d && t.diagnostic) {
						let e = /登录|auth|sso/i.test(t.diagnostic);
						await i({
							ok: !1,
							data: {
								error_code: e ? "auth_expired" : "detail_extract_failed",
								detail_url: l
							},
							error: t.diagnostic
						});
						return;
					}
					let f = (/* @__PURE__ */ new Date()).toISOString();
					if (p && g && h?.lastItemMeta?.[g]) {
						let e = qt(r, a, o), t = en(r), n = Jt(S.refreshIntervalMin) * 6e4, i = Date.now(), s = h.lastItemMeta[g], c = H(s.detailUrl, p) ? s.detailUrl : void 0, u = {
							...h.lastItemMeta,
							[g]: {
								...s,
								detailUrl: H(l, p) ? l : c,
								...T ? { sourceFields: T } : {},
								...e ? { detailHash: e } : {},
								...d ? {
									detailFieldCount: t.length,
									detailFieldKeys: t,
									detailBodyLen: a.length,
									detailRefreshedAt: i,
									detailRetryAfter: i + n,
									detailDiagnostic: void 0
								} : { detailRetryAfter: i + $t(S.refreshIntervalMin, !0) }
							}
						};
						await L(p.id, { lastItemMeta: u }).catch(() => {});
					}
					await i({
						ok: !0,
						data: {
							detail_url: l,
							detail_fields: r,
							...o.length > 0 ? { form_fields: o } : {},
							detail_body: a,
							...t.screenshotBase64 ? { screenshot_base64: t.screenshotBase64 } : {},
							subtype_id: S.id,
							subtype_name: S.name,
							refreshed_at: f
						}
					});
				} finally {
					D !== void 0 && await chrome.tabs.remove(D).catch(() => {});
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
async function Li() {
	if (!(ji || W.isConnected() || W.isAuthPaused())) {
		ji = !0;
		try {
			let e = 0;
			for (let t = 0; t < 10 && !(W.isConnected() || W.isAuthPaused()); t++) {
				let t = await P();
				if (!t.serverUrl?.trim() || !t.pairingToken?.trim()) break;
				try {
					let n = await ue(t, await Mi(), 14);
					if (e = 0, n.commands && n.commands.length > 0) for (let e of n.commands) {
						if (e.expires_at) {
							let t = Date.parse(e.expires_at);
							if (Number.isFinite(t) && Date.now() > t) continue;
						}
						Ii(t, e);
					}
				} catch {
					if (e += 1, e >= 4) break;
					await new Promise((t) => setTimeout(t, Math.min(8e3, 1200 * e)));
				}
			}
		} finally {
			ji = !1;
		}
	}
}
chrome.tabs.onUpdated.addListener((e, t, n) => {
	t.status === "complete" && n.url && /^https?:\/\//i.test(n.url) && (W.ensureConnected(), n.autoDiscardable !== !1 && (async () => {
		(await F()).some((e) => e.enabled && Z(e, [n]).length > 0) && await chrome.tabs.update(e, { autoDiscardable: !1 }).catch(() => {});
	})());
}), gr(), _r(), W.ensureConnected({ force: !0 }), kr(), chrome.runtime.onMessage.addListener((e, t, n) => {
	if (!e || typeof e != "object") return !1;
	if (e.type === "SENTINEL_SNAPSHOT") return (async () => {
		try {
			let r = e.payload, i = await Y(r, t.tab, !1);
			r?.ruleId && r.source === "xhr" && li(r.ruleId, i), n({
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
			t && r?.url && await Be(t, {
				...(await I())[t] || { triggerCount: 0 },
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
			let [a, o] = await Promise.all([chrome.tabs.query({}), I()]), s = Z(t, a)[0], c = o[t.id], l = s?.url || t.targetUrl || t.urlPattern || "", u = [], d = [];
			if (t.captureMode === "xhr") {
				let e = c?.lastXhrRequest || null;
				if (s?.id !== void 0) try {
					let n = await Q(s.id, {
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
						let t = await Q(s.id, {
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
						let i = await Qn(e.url, r, 1e4);
						i.ok && (n = await i.text());
					} catch {}
					if (n && !E(n)) try {
						let e = g(JSON.parse(n), t.xhrJsonPath);
						d = _(e, t.xhrItemField).items, u = vn(e, t.xhrItemField, l);
					} catch {}
				}
			} else if (s?.id !== void 0) try {
				let e = await Q(s.id, {
					type: "SENTINEL_EXTRACT_RULE",
					rule: t
				}, {
					timeoutMs: 6e3,
					retryInject: !0
				});
				e?.ok && e.snapshot && (d = e.snapshot.items || [], u = e.snapshot.itemRecords || []);
			} catch {}
			d.length === 0 && c?.lastItems && c.lastItems.length > 0 && (d = c.lastItems);
			let f, p = "", m;
			u.length > 0 ? (f = u.find((e) => !!wn([i], {
				itemText: e.text,
				title: e.title,
				detailUrl: e.detailUrl,
				fields: e.fields,
				pageUrl: l
			})) || u[0], p = f.text, m = c?.lastItemMeta?.[p]) : d.length > 0 && (p = d[0], m = c?.lastItemMeta?.[p]);
			let h = (f?.title || m?.title || p).trim(), v = gn({
				detailUrl: f?.detailUrl || m?.detailUrl,
				fields: f?.fields || {}
			}, i.linkField, l) || xn(i.detailUrlTemplate, {
				itemText: p,
				title: h,
				fields: f?.fields,
				pageUrl: l
			});
			if (!h && !v) {
				n({
					ok: !1,
					error: "未获取到可测试的列表条目，请先打开目标列表页（必要时刷新页面或点击一次“立即检测”）后再试"
				});
				return;
			}
			let y = await ri(t, i, v, f, s, p), b = y.detailUrl || v, x = V(y.formFields), S = Object.keys(y.detailFields || {}).length > 0 || !!(y.detailBody || "").trim() || x.length > 0 || G(b) && !y.diagnostic;
			n({
				ok: S,
				itemTitle: h,
				detailUrl: b,
				detailFields: y.detailFields || {},
				formFields: x,
				detailBody: y.detailBody || "",
				error: y.diagnostic || (S ? void 0 : "已触发下钻，但未提取到详情字段或正文（请核对详情页字段选择器、URL 模板、跳转解析步骤或确保来源列表页保持打开）")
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
			let t = (await F()).find((t) => t.id === e.ruleId);
			if (!t) {
				n({
					ok: !1,
					error: "未找到对应规则"
				});
				return;
			}
			n({
				ok: !0,
				...await vi(t, !0)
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
			n(await wi({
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
			await qe(0), n({ ok: !0 });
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
		let t = e.task, r = !!e.autoDeliver, i = e.runtimeParams && typeof e.runtimeParams == "object" ? e.runtimeParams : void 0;
		return t ? (Ai(t, r, { runtimeParams: i }), n({
			ok: !0,
			started: !0
		}), !1) : (n({
			ok: !1,
			error: "采集任务配置缺失"
		}), !1);
	}
	if (e.type === "SENTINEL_STOP_SCRAPE") return (async () => {
		await nt(!0), n({ ok: !0 });
	})(), !0;
	if (e.type === "SENTINEL_RESUME_SCRAPE") return (async () => {
		try {
			let t = await et();
			if (!t) {
				n({
					ok: !1,
					error: "当前没有可恢复的采集断点"
				});
				return;
			}
			let r = await Je(), i = e.task || r.find((e) => e.id === t.taskId);
			if (!i) {
				n({
					ok: !1,
					error: "未找到断点对应的采集任务"
				});
				return;
			}
			Ai(i, !!e.autoDeliver, {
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
				await pi(t), n({ ok: !0 });
			} catch (e) {
				n({
					ok: !1,
					error: e instanceof Error ? e.message : String(e)
				});
			}
		})(), !0);
	}
	if (e.type === "SENTINEL_AUTO_CLICKED") {
		let t = e.payload || {};
		return t.ruleId ? ((async () => {
			try {
				await ot(t.ruleId, {
					pageUrl: t.pageUrl || "",
					matchedText: t.matchedText || ""
				}), await Ge({
					id: `aclog_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`,
					ruleId: t.ruleId,
					ruleName: t.ruleName || "弹框自动点击",
					source: "auto_click",
					pageUrl: t.pageUrl || "",
					pageTitle: t.pageTitle || "",
					summary: `自动点击弹框目标「${(t.matchedText || t.selectorUsed || "按钮").slice(0, 32)}」`,
					timestamp: (/* @__PURE__ */ new Date()).toISOString(),
					results: [{
						channel: "auto_click",
						ok: !0,
						detail: t.selectorUsed || "已点击"
					}]
				}), n({ ok: !0 });
			} catch {
				n({ ok: !1 });
			}
		})(), !0) : (n({ ok: !1 }), !1);
	}
	if (e.type === "SENTINEL_PING_REMOTE_BRIDGE") return gr(), W.ensureConnected({ force: !0 }), kr(), Lr("auto", 0), n({ ok: !0 }), !1;
	if (e.type === "SENTINEL_SYNC_CONFIG") {
		let t = e.mode === "pull" || e.mode === "push" ? e.mode : "auto";
		return (async () => {
			try {
				n({
					ok: !0,
					outcome: await Ir(t)
				});
			} catch (e) {
				n({
					ok: !1,
					error: e instanceof Error ? e.message : String(e)
				});
			}
		})(), !0;
	}
	return e.type === "SENTINEL_GET_PATROL_HEALTH" ? ((async () => {
		try {
			let e = await gr(), [t, r, i] = await Promise.all([
				He(),
				P(),
				F()
			]), a = i.some((e) => e.enabled && (e.scheduleEnabled || e.autoRefreshEnabled));
			Xn(t, Date.now(), a) && Si("watchdog"), n({
				ok: !0,
				health: {
					...t,
					...e ? { nextAlarmAt: e } : {}
				},
				quietReason: y(/* @__PURE__ */ new Date(), r)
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
				summary: await Si("manual", {
					forceAll: !!e.forceAll,
					ignoreQuietHours: !!e.ignoreQuietHours
				}),
				health: await He()
			});
		} catch (e) {
			n({
				ok: !1,
				error: e instanceof Error ? e.message : String(e)
			});
		}
	})(), !0) : e.type === "SENTINEL_DELIVER_SCRAPE" && ((async () => {
		try {
			let t = e.task, r = e.result || await Qe();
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
			n(await Ei(t, r, i?.id));
		} catch (e) {
			n({
				ok: !1,
				detail: e instanceof Error ? e.message : String(e)
			});
		}
	})(), !0);
});
