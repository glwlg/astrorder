// extensions/web-sentinel/src/shared/scrape.ts
function e(e) {
	let t = String(e ?? "").replace(/\s*\.\s*/g, ".").replace(/,/g, "").trim();
	if (!t) return "";
	let n = t.match(/(?:[¥￥$€£]|RMB|CNY|USD)?\s*(\d+(?:\.\d{1,2})?)/i);
	return n ? n[1] : t;
}
var t = /(?:^data:image\/(?:gif|svg)|blank\.(?:gif|png)|spacer\.(?:gif|png)|placeholder|loading\.(?:gif|png|svg)|1x1\.(?:gif|png)|grey\.gif|pixel\.gif)/i;
function n(e, t) {
	let n = (e || "").trim();
	if (!n || /^javascript:/i.test(n) || n === "#") return "";
	try {
		let e = n.startsWith("//") ? `https:${n}` : n;
		return new URL(e, t || "https://localhost").href;
	} catch {
		return n;
	}
}
function r(e, r, i) {
	let a = [];
	for (let t of e) {
		let e = (t || "").trim();
		e && a.push(e);
	}
	if (r && r.trim()) {
		let e = r.split(",").map((e) => e.trim().split(/\s+/)[0]).filter(Boolean);
		for (let t = e.length - 1; t >= 0; t--) a.push(e[t]);
	}
	for (let e of a) {
		if (t.test(e)) continue;
		let r = n(e, i);
		if (r) return r;
	}
	return "";
}
// extensions/web-sentinel/src/offscreen/offscreen.ts
function i(e) {
	return e ? (e.textContent || "").replace(/\s+/g, " ").trim() : "";
}
function a(t, a, o) {
	let s = (o.selector || "").trim(), c = s ? t.querySelector(s) : t.body;
	if (!c) return "";
	switch (o.extractType) {
		case "price": return e(i(c));
		case "href": return n((c.tagName === "A" ? c : c.querySelector("a[href]"))?.getAttribute("href") || c.getAttribute("href") || "", a);
		case "src": {
			let e = (c.tagName === "IMG" ? c : c.querySelector("img")) || c;
			return r([
				e.getAttribute("data-lazy-img"),
				e.getAttribute("data-src"),
				e.getAttribute("data-original"),
				e.getAttribute("data-ks-lazyload"),
				e.getAttribute("data-img"),
				e.getAttribute("src")
			], e.getAttribute("srcset") || e.getAttribute("data-srcset"), a);
		}
		case "attr": return o.attrName ? (c.getAttribute(o.attrName) || "").trim() : i(c);
		case "html": return (c.innerHTML || "").trim().slice(0, 600);
		default: return i(c).slice(0, 600);
	}
}
function o(e) {
	let t = e.body ? e.body.cloneNode(!0) : null;
	if (!t) return "";
	for (let e of Array.from(t.querySelectorAll("script, style, noscript, svg, iframe, nav, header, footer, [aria-hidden=\"true\"]"))) e.remove();
	let n = t.querySelector("main, article, [role=\"main\"], .detail, .content, #content, #detail, .product-intro, .p-parameter") || t, r = [], a = /* @__PURE__ */ new Set(), o = (e) => {
		let t = e.replace(/\s+/g, " ").trim();
		!t || t.length < 2 || a.has(t) || (a.add(t), r.push(t));
	};
	for (let e of Array.from(n.querySelectorAll("tr")).slice(0, 60)) {
		let t = Array.from(e.querySelectorAll("th, td")).map((e) => i(e)).filter(Boolean);
		t.length >= 2 && t.length <= 6 && o(t.join("："));
	}
	for (let e of Array.from(n.querySelectorAll("dl")).slice(0, 30)) {
		let t = Array.from(e.querySelectorAll("dt")), n = Array.from(e.querySelectorAll("dd"));
		for (let e = 0; e < Math.min(t.length, n.length); e++) {
			let r = i(t[e]), a = i(n[e]);
			r && a && o(`${r}：${a}`);
		}
	}
	let s = (n.textContent || "").split(/\r?\n/).map((e) => e.replace(/\s+/g, " ").trim()).filter((e) => e.length >= 3);
	for (let e of s) {
		if (r.join("\n").length >= 2200) break;
		o(e);
	}
	return r.join("\n").slice(0, 2400);
}
chrome.runtime.onMessage.addListener((e, t, n) => {
	if (!e || typeof e != "object") return !1;
	if (e.type === "OFFSCREEN_PARSE_SCRAPE_FIELDS") {
		try {
			let t = new DOMParser().parseFromString(e.html || "", "text/html"), r = {};
			for (let n of e.fields || []) {
				let i = (n.name || "").trim() || n.selector || "详情字段";
				r[i] = a(t, e.baseUrl || "", n);
			}
			if (e.autoExtractBody || !e.fields || e.fields.length === 0) {
				let e = o(t);
				e && (r.详情正文 = e);
			}
			n({
				ok: !0,
				title: (t.title || "").trim(),
				values: r
			});
		} catch (e) {
			n({
				ok: !1,
				error: e instanceof Error ? e.message : String(e)
			});
		}
		return !1;
	}
	if (e.type !== "OFFSCREEN_PARSE_HTML") return !1;
	try {
		let t = new DOMParser().parseFromString(e.html || "", "text/html"), r = (t.title || "").trim(), a = e.captureMode === "list" ? (e.itemSelector || e.selector || "").trim() : (e.selector || "").trim();
		if (!a) return n({
			ok: !0,
			title: r,
			text: "",
			items: [],
			fields: {},
			matchedCount: 0
		}), !1;
		let o = Array.from(t.querySelectorAll(a)), s = {};
		if (e.captureMode === "list") {
			let t = [];
			for (let n of o.slice(0, 100)) if (e.fields && e.fields.length > 0) {
				let r = [];
				for (let t of e.fields) {
					let e = t.selector.trim() ? n.querySelector(t.selector.trim()) : n, a = t.attr ? (e?.getAttribute(t.attr) || "").trim() : i(e);
					a && (r.push(`${t.name}: ${a}`), s[t.name] || (s[t.name] = a));
				}
				let a = r.join(" | ") || i(n);
				a && t.push(a.slice(0, 260));
			} else {
				let e = i(n);
				e && t.push(e.slice(0, 260));
			}
			return n({
				ok: !0,
				title: r,
				text: t.join("\n"),
				items: t,
				fields: s,
				matchedCount: o.length
			}), !1;
		}
		let c = o[0];
		if (c && e.fields && e.fields.length > 0) for (let t of e.fields) {
			let e = t.selector.trim() ? c.querySelector(t.selector.trim()) : c, n = t.attr ? (e?.getAttribute(t.attr) || "").trim() : i(e);
			n && (s[t.name] = n);
		}
		let l = c ? (c.textContent || "").split(/\r?\n/).map((e) => e.replace(/\s+/g, " ").trim()).filter(Boolean) : [], u = l.length > 1 ? l.join("\n") : i(c);
		n({
			ok: !0,
			title: r,
			text: u,
			items: l.length > 0 ? l : u ? [u] : [],
			fields: s,
			matchedCount: o.length
		});
	} catch (e) {
		n({
			ok: !1,
			error: e instanceof Error ? e.message : String(e)
		});
	}
	return !1;
});
