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
// extensions/web-sentinel/src/shared/drilldown.ts
function i(e, t = 2e3) {
	let n = (e || "").replace(/\r\n?/g, "\n").split("\n").map((e) => e.replace(/[ \t\f\v\u00a0]+/g, " ").trim()).filter((e, t, n) => e.length > 0 || t > 0 && n[t - 1].length > 0).join("\n").replace(/\n{3,}/g, "\n\n").trim();
	return t > 0 && n.length > t ? n.slice(0, t).trimEnd() : n;
}
function a(e, t = " · ", n = 30) {
	let r = t === "" ? " " : t, i = Math.max(1, Math.min(100, Number(n) || 30)), a = [];
	for (let t of e || []) {
		if (a.length >= i) break;
		let e = (t || []).map((e) => String(e ?? "").replace(/\s+/g, " ").trim()).filter(Boolean);
		e.length > 0 && a.push(e.join(r));
	}
	return a.join("\n").slice(0, 2e3).trimEnd();
}
// extensions/web-sentinel/src/offscreen/offscreen.ts
function o(e) {
	return e ? (e.textContent || "").replace(/\s+/g, " ").trim() : "";
}
var s = /* @__PURE__ */ new Set(/* @__PURE__ */ "ADDRESS.ARTICLE.ASIDE.BLOCKQUOTE.DD.DIV.DL.DT.FIELDSET.FIGCAPTION.FIGURE.FOOTER.FORM.H1.H2.H3.H4.H5.H6.HEADER.HR.LI.MAIN.NAV.OL.P.PRE.SECTION.TABLE.TR.UL".split("."));
function c(e) {
	if (!e) return "";
	let t = [], n = (e) => {
		if (e.nodeType === Node.TEXT_NODE) {
			t.push(e.textContent || "");
			return;
		}
		if (e.nodeType !== Node.ELEMENT_NODE) return;
		let r = e, i = r.tagName.toUpperCase();
		if (i === "SCRIPT" || i === "STYLE" || i === "NOSCRIPT" || i === "SVG") return;
		if (i === "BR") {
			t.push("\n");
			return;
		}
		let a = s.has(i);
		a && t.push("\n"), (i === "TD" || i === "TH") && t.push(" ");
		for (let e of Array.from(r.childNodes)) n(e);
		a && t.push("\n");
	};
	return n(e), i(t.join(""), 2e3);
}
function l(t, i, s) {
	let l = (s.selector || "").trim();
	if (s.extractType === "list") {
		if (!l) return "";
		let e = Math.max(1, Math.min(100, s.maxItems || 30)), r = Array.from(t.querySelectorAll(l)).slice(0, e);
		if (r.length === 0) return "";
		let c = Array.isArray(s.subFields) ? s.subFields : [];
		return c.length === 0 ? a(r.map((e) => [o(e)]), " ", e) : a(r.map((e) => c.map((t) => {
			let r = (t.selector || "").trim(), a = r ? e.querySelector(r) : e;
			return a ? t.extractType === "href" ? n((a.tagName === "A" ? a : a.querySelector("a[href]"))?.getAttribute("href") || a.getAttribute("href") || "", i) : t.extractType === "attr" && t.attrName ? (a.getAttribute(t.attrName) || "").trim() : o(a) : "";
		})), s.joiner || " · ", e);
	}
	let u = l ? t.querySelector(l) : t.body;
	if (!u) return "";
	switch (s.extractType) {
		case "price": return e(o(u));
		case "href": return n((u.tagName === "A" ? u : u.querySelector("a[href]"))?.getAttribute("href") || u.getAttribute("href") || "", i);
		case "src": {
			let e = (u.tagName === "IMG" ? u : u.querySelector("img")) || u;
			return r([
				e.getAttribute("data-lazy-img"),
				e.getAttribute("data-src"),
				e.getAttribute("data-original"),
				e.getAttribute("data-ks-lazyload"),
				e.getAttribute("data-img"),
				e.getAttribute("src")
			], e.getAttribute("srcset") || e.getAttribute("data-srcset"), i);
		}
		case "attr": return s.attrName ? (u.getAttribute(s.attrName) || "").trim() : o(u);
		case "html": return (u.innerHTML || "").trim().slice(0, 1e3);
		default: return c(u);
	}
}
function u(e) {
	let t = e.body ? e.body.cloneNode(!0) : null;
	if (!t) return "";
	for (let e of Array.from(t.querySelectorAll("script, style, noscript, svg, iframe, nav, header, footer, [aria-hidden=\"true\"]"))) e.remove();
	let n = t.querySelector("main, article, [role=\"main\"], .detail, .content, #content, #detail, .product-intro, .p-parameter") || t, r = [], i = /* @__PURE__ */ new Set(), a = (e) => {
		let t = e.replace(/\s+/g, " ").trim();
		!t || t.length < 2 || i.has(t) || (i.add(t), r.push(t));
	};
	for (let e of Array.from(n.querySelectorAll("tr")).slice(0, 60)) {
		let t = Array.from(e.querySelectorAll("th, td")).map((e) => o(e)).filter(Boolean);
		t.length >= 2 && t.length <= 6 && a(t.join("："));
	}
	for (let e of Array.from(n.querySelectorAll("dl")).slice(0, 30)) {
		let t = Array.from(e.querySelectorAll("dt")), n = Array.from(e.querySelectorAll("dd"));
		for (let e = 0; e < Math.min(t.length, n.length); e++) {
			let r = o(t[e]), i = o(n[e]);
			r && i && a(`${r}：${i}`);
		}
	}
	let s = (n.textContent || "").split(/\r?\n/).map((e) => e.replace(/\s+/g, " ").trim()).filter((e) => e.length >= 3);
	for (let e of s) {
		if (r.join("\n").length >= 2200) break;
		a(e);
	}
	return r.join("\n").slice(0, 2400);
}
chrome.runtime.onMessage.addListener((e, t, r) => {
	if (!e || typeof e != "object") return !1;
	if (e.type === "OFFSCREEN_PARSE_SCRAPE_FIELDS") {
		try {
			let t = new DOMParser().parseFromString(e.html || "", "text/html"), n = {};
			for (let r of e.fields || []) {
				let i = (r.name || "").trim() || r.selector || "详情字段";
				n[i] = l(t, e.baseUrl || "", r);
			}
			if (e.autoExtractBody || !e.fields || e.fields.length === 0) {
				let e = u(t);
				e && (n.详情正文 = e);
			}
			r({
				ok: !0,
				title: (t.title || "").trim(),
				values: n
			});
		} catch (e) {
			r({
				ok: !1,
				error: e instanceof Error ? e.message : String(e)
			});
		}
		return !1;
	}
	if (e.type !== "OFFSCREEN_PARSE_HTML") return !1;
	try {
		let t = new DOMParser().parseFromString(e.html || "", "text/html"), i = (t.title || "").trim(), a = e.captureMode === "list" ? (e.itemSelector || e.selector || "").trim() : (e.selector || "").trim();
		if (!a) return r({
			ok: !0,
			title: i,
			text: "",
			items: [],
			fields: {},
			matchedCount: 0
		}), !1;
		let s = Array.from(t.querySelectorAll(a)), c = {};
		if (e.captureMode === "list") {
			let t = [], a = [], l = (e.baseUrl || "").trim(), u = (e, t) => {
				for (let e of Object.values(t)) if (/^https?:\/\//i.test(e)) return e;
				let r = (e.tagName === "A" && e.getAttribute("href") ? e : Array.from(e.querySelectorAll("a[href]")).find((e) => {
					let t = (e.getAttribute("href") || "").trim();
					return t && !t.startsWith("#") && !/^javascript:/i.test(t);
				}))?.getAttribute("href") || "";
				return r ? l ? n(r, l) : /^https?:\/\//i.test(r) ? r : "" : "";
			};
			return s.slice(0, 100).forEach((r, i) => {
				let s = {}, d = "", f = "";
				if (e.fields && e.fields.length > 0) {
					let t = [];
					for (let i of e.fields) {
						let e = i.selector.trim() ? r.querySelector(i.selector.trim()) : r, a = i.attr ? (e?.getAttribute(i.attr) || "").trim() : o(e);
						i.attr === "href" && a && l && (a = n(a, l)), a && (s[i.name] = a, t.push(`${i.name}: ${a}`), c[i.name] || (c[i.name] = a), f ||= a);
					}
					d = t.join(" | ") || o(r);
				} else d = o(r);
				let p = d.slice(0, 260);
				if (p) {
					t.push(p);
					let e = u(r, s);
					a.push({
						text: p,
						title: (f || p).slice(0, 180),
						...e ? { detailUrl: e } : {},
						fields: s,
						rowIndex: i
					});
				}
			}), r({
				ok: !0,
				title: i,
				text: t.join("\n"),
				items: t,
				itemRecords: a,
				fields: c,
				matchedCount: s.length
			}), !1;
		}
		let l = s[0];
		if (l && e.fields && e.fields.length > 0) for (let t of e.fields) {
			let e = t.selector.trim() ? l.querySelector(t.selector.trim()) : l, n = t.attr ? (e?.getAttribute(t.attr) || "").trim() : o(e);
			n && (c[t.name] = n);
		}
		let u = l ? (l.textContent || "").split(/\r?\n/).map((e) => e.replace(/\s+/g, " ").trim()).filter(Boolean) : [], d = u.length > 1 ? u.join("\n") : o(l);
		r({
			ok: !0,
			title: i,
			text: d,
			items: u.length > 0 ? u : d ? [d] : [],
			fields: c,
			matchedCount: s.length
		});
	} catch (e) {
		r({
			ok: !1,
			error: e instanceof Error ? e.message : String(e)
		});
	}
	return !1;
});
