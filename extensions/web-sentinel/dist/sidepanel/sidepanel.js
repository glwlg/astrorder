// \0rolldown/runtime.js
var e = (e, t) => () => (t || (e((t = { exports: {} }).exports, t, t.exports), e = null), t.exports), t = /* @__PURE__ */ e(((e) => {
	var t = Symbol.for("react.transitional.element"), n = Symbol.for("react.portal"), r = Symbol.for("react.fragment"), i = Symbol.for("react.strict_mode"), a = Symbol.for("react.profiler"), o = Symbol.for("react.consumer"), s = Symbol.for("react.context"), c = Symbol.for("react.forward_ref"), l = Symbol.for("react.suspense"), u = Symbol.for("react.memo"), d = Symbol.for("react.lazy"), f = Symbol.for("react.activity"), p = Symbol.for("react.view_transition"), m = Symbol.iterator;
	function h(e) {
		return typeof e != "object" || !e ? null : (e = m && e[m] || e["@@iterator"], typeof e == "function" ? e : null);
	}
	var g = {
		isMounted: function() {
			return !1;
		},
		enqueueForceUpdate: function() {},
		enqueueReplaceState: function() {},
		enqueueSetState: function() {}
	}, _ = Object.assign, v = {};
	function y(e, t, n) {
		this.props = e, this.context = t, this.refs = v, this.updater = n || g;
	}
	y.prototype.isReactComponent = {}, y.prototype.setState = function(e, t) {
		if (typeof e != "object" && typeof e != "function" && e != null) throw Error("takes an object of state variables to update or a function which returns an object of state variables.");
		this.updater.enqueueSetState(this, e, t, "setState");
	}, y.prototype.forceUpdate = function(e) {
		this.updater.enqueueForceUpdate(this, e, "forceUpdate");
	};
	function b() {}
	b.prototype = y.prototype;
	function x(e, t, n) {
		this.props = e, this.context = t, this.refs = v, this.updater = n || g;
	}
	var S = x.prototype = new b();
	S.constructor = x, _(S, y.prototype), S.isPureReactComponent = !0;
	var ee = Array.isArray;
	function te() {}
	var C = {
		H: null,
		A: null,
		T: null,
		S: null
	}, ne = Object.prototype.hasOwnProperty;
	function w(e, n, r) {
		var i = r.ref;
		return {
			$$typeof: t,
			type: e,
			key: n,
			ref: i === void 0 ? null : i,
			props: r
		};
	}
	function re(e, t) {
		return w(e.type, t, e.props);
	}
	function ie(e) {
		return typeof e == "object" && !!e && e.$$typeof === t;
	}
	function T(e) {
		var t = {
			"=": "=0",
			":": "=2"
		};
		return "$" + e.replace(/[=:]/g, function(e) {
			return t[e];
		});
	}
	var E = /\/+/g;
	function ae(e, t) {
		return typeof e == "object" && e && e.key != null ? T("" + e.key) : t.toString(36);
	}
	function D(e) {
		switch (e.status) {
			case "fulfilled": return e.value;
			case "rejected": throw e.reason;
			default: switch (typeof e.status == "string" ? e.then(te, te) : (e.status = "pending", e.then(function(t) {
				e.status === "pending" && (e.status = "fulfilled", e.value = t);
			}, function(t) {
				e.status === "pending" && (e.status = "rejected", e.reason = t);
			})), e.status) {
				case "fulfilled": return e.value;
				case "rejected": throw e.reason;
			}
		}
		throw e;
	}
	function O(e, r, i, a, o) {
		var s = typeof e;
		(s === "undefined" || s === "boolean") && (e = null);
		var c = !1;
		if (e === null) c = !0;
		else switch (s) {
			case "bigint":
			case "string":
			case "number":
				c = !0;
				break;
			case "object": switch (e.$$typeof) {
				case t:
				case n:
					c = !0;
					break;
				case d: return c = e._init, O(c(e._payload), r, i, a, o);
			}
		}
		if (c) return o = o(e), c = a === "" ? "." + ae(e, 0) : a, ee(o) ? (i = "", c != null && (i = c.replace(E, "$&/") + "/"), O(o, r, i, "", function(e) {
			return e;
		})) : o != null && (ie(o) && (o = re(o, i + (o.key == null || e && e.key === o.key ? "" : ("" + o.key).replace(E, "$&/") + "/") + c)), r.push(o)), 1;
		c = 0;
		var l = a === "" ? "." : a + ":";
		if (ee(e)) for (var u = 0; u < e.length; u++) a = e[u], s = l + ae(a, u), c += O(a, r, i, s, o);
		else if (u = h(e), typeof u == "function") for (e = u.call(e), u = 0; !(a = e.next()).done;) a = a.value, s = l + ae(a, u++), c += O(a, r, i, s, o);
		else if (s === "object") {
			if (typeof e.then == "function") return O(D(e), r, i, a, o);
			throw r = String(e), Error("Objects are not valid as a React child (found: " + (r === "[object Object]" ? "object with keys {" + Object.keys(e).join(", ") + "}" : r) + "). If you meant to render a collection of children, use an array instead.");
		}
		return c;
	}
	function k(e, t, n) {
		if (e == null) return e;
		var r = [], i = 0;
		return O(e, r, "", "", function(e) {
			return t.call(n, e, i++);
		}), r;
	}
	function A(e) {
		if (e._status === -1) {
			var t = (0, e._result)();
			t.then(function(n) {
				(e._status === 0 || e._status === -1) && (e._status = 1, e._result = n, t.status === void 0 && (t.status = "fulfilled", t.value = n));
			}, function(n) {
				(e._status === 0 || e._status === -1) && (e._status = 2, e._result = n, t.status === void 0 && (t.status = "rejected", t.reason = n));
			}), e._status === -1 && (e._status = 0, e._result = t);
		}
		if (e._status === 1) return e._result.default;
		throw e._result;
	}
	var oe = typeof reportError == "function" ? reportError : function(e) {
		if (typeof window == "object" && typeof window.ErrorEvent == "function") {
			var t = new window.ErrorEvent("error", {
				bubbles: !0,
				cancelable: !0,
				message: typeof e == "object" && e && typeof e.message == "string" ? String(e.message) : String(e),
				error: e
			});
			if (!window.dispatchEvent(t)) return;
		} else if (typeof process == "object" && typeof process.emit == "function") {
			process.emit("uncaughtException", e);
			return;
		}
		console.error(e);
	};
	function j(e) {
		var t = C.T, n = {};
		n.types = t === null ? null : t.types, C.T = n;
		try {
			var r = e(), i = C.S;
			i !== null && i(n, r), typeof r == "object" && r && typeof r.then == "function" && r.then(te, oe);
		} catch (e) {
			oe(e);
		} finally {
			t !== null && n.types !== null && (t.types = n.types), C.T = t;
		}
	}
	function M(e) {
		var t = C.T;
		if (t !== null) {
			var n = t.types;
			n === null ? t.types = [e] : n.indexOf(e) === -1 && n.push(e);
		} else j(M.bind(null, e));
	}
	var se = {
		map: k,
		forEach: function(e, t, n) {
			k(e, function() {
				t.apply(this, arguments);
			}, n);
		},
		count: function(e) {
			var t = 0;
			return k(e, function() {
				t++;
			}), t;
		},
		toArray: function(e) {
			return k(e, function(e) {
				return e;
			}) || [];
		},
		only: function(e) {
			if (!ie(e)) throw Error("React.Children.only expected to receive a single React element child.");
			return e;
		}
	};
	e.Activity = f, e.Children = se, e.Component = y, e.Fragment = r, e.Profiler = a, e.PureComponent = x, e.StrictMode = i, e.Suspense = l, e.ViewTransition = p, e.__CLIENT_INTERNALS_DO_NOT_USE_OR_WARN_USERS_THEY_CANNOT_UPGRADE = C, e.__COMPILER_RUNTIME = {
		__proto__: null,
		c: function(e) {
			return C.H.useMemoCache(e);
		}
	}, e.addTransitionType = M, e.cache = function(e) {
		return function() {
			return e.apply(null, arguments);
		};
	}, e.cacheSignal = function() {
		return null;
	}, e.cloneElement = function(e, t, n) {
		if (e == null) throw Error("The argument must be a React element, but you passed " + e + ".");
		var r = _({}, e.props), i = e.key;
		if (t != null) for (a in t.key !== void 0 && (i = "" + t.key), t) !ne.call(t, a) || a === "key" || a === "__self" || a === "__source" || a === "ref" && t.ref === void 0 || (r[a] = t[a]);
		var a = arguments.length - 2;
		if (a === 1) r.children = n;
		else if (1 < a) {
			for (var o = Array(a), s = 0; s < a; s++) o[s] = arguments[s + 2];
			r.children = o;
		}
		return w(e.type, i, r);
	}, e.createContext = function(e) {
		return e = {
			$$typeof: s,
			_currentValue: e,
			_currentValue2: e,
			_threadCount: 0,
			Provider: null,
			Consumer: null
		}, e.Provider = e, e.Consumer = {
			$$typeof: o,
			_context: e
		}, e;
	}, e.createElement = function(e, t, n) {
		var r, i = {}, a = null;
		if (t != null) for (r in t.key !== void 0 && (a = "" + t.key), t) ne.call(t, r) && r !== "key" && r !== "__self" && r !== "__source" && (i[r] = t[r]);
		var o = arguments.length - 2;
		if (o === 1) i.children = n;
		else if (1 < o) {
			for (var s = Array(o), c = 0; c < o; c++) s[c] = arguments[c + 2];
			i.children = s;
		}
		if (e && e.defaultProps) for (r in o = e.defaultProps, o) i[r] === void 0 && (i[r] = o[r]);
		return w(e, a, i);
	}, e.createRef = function() {
		return { current: null };
	}, e.forwardRef = function(e) {
		return {
			$$typeof: c,
			render: e
		};
	}, e.isValidElement = ie, e.lazy = function(e) {
		return {
			$$typeof: d,
			_payload: {
				_status: -1,
				_result: e
			},
			_init: A
		};
	}, e.memo = function(e, t) {
		return {
			$$typeof: u,
			type: e,
			compare: t === void 0 ? null : t
		};
	}, e.startTransition = j, e.unstable_useCacheRefresh = function() {
		return C.H.useCacheRefresh();
	}, e.use = function(e) {
		return C.H.use(e);
	}, e.useActionState = function(e, t, n) {
		return C.H.useActionState(e, t, n);
	}, e.useCallback = function(e, t) {
		return C.H.useCallback(e, t);
	}, e.useContext = function(e) {
		return C.H.useContext(e);
	}, e.useDebugValue = function() {}, e.useDeferredValue = function(e, t) {
		return C.H.useDeferredValue(e, t);
	}, e.useEffect = function(e, t) {
		return C.H.useEffect(e, t);
	}, e.useEffectEvent = function(e) {
		return C.H.useEffectEvent(e);
	}, e.useId = function() {
		return C.H.useId();
	}, e.useImperativeHandle = function(e, t, n) {
		return C.H.useImperativeHandle(e, t, n);
	}, e.useInsertionEffect = function(e, t) {
		return C.H.useInsertionEffect(e, t);
	}, e.useLayoutEffect = function(e, t) {
		return C.H.useLayoutEffect(e, t);
	}, e.useMemo = function(e, t) {
		return C.H.useMemo(e, t);
	}, e.useOptimistic = function(e, t) {
		return C.H.useOptimistic(e, t);
	}, e.useReducer = function(e, t, n) {
		return C.H.useReducer(e, t, n);
	}, e.useRef = function(e) {
		return C.H.useRef(e);
	}, e.useState = function(e) {
		return C.H.useState(e);
	}, e.useSyncExternalStore = function(e, t, n) {
		return C.H.useSyncExternalStore(e, t, n);
	}, e.useTransition = function() {
		return C.H.useTransition();
	}, e.version = "19.3.1";
})), n = /* @__PURE__ */ e(((e, n) => {
	n.exports = t();
})), r = /* @__PURE__ */ e(((e) => {
	function t(e, t) {
		var n = e.length;
		for (e.push(t); 0 < n;) {
			var r = n - 1 >>> 1, a = e[r];
			if (0 < i(a, t)) e[r] = t, e[n] = a, n = r;
			else break;
		}
	}
	function n(e) {
		return e.length === 0 ? null : e[0];
	}
	function r(e) {
		if (e.length === 0) return null;
		var t = e[0], n = e.pop();
		if (n !== t) {
			e[0] = n;
			for (var r = 0, a = e.length, o = a >>> 1; r < o;) {
				var s = 2 * (r + 1) - 1, c = e[s], l = s + 1, u = e[l];
				if (0 > i(c, n)) l < a && 0 > i(u, c) ? (e[r] = u, e[l] = n, r = l) : (e[r] = c, e[s] = n, r = s);
				else if (l < a && 0 > i(u, n)) e[r] = u, e[l] = n, r = l;
				else break;
			}
		}
		return t;
	}
	function i(e, t) {
		var n = e.sortIndex - t.sortIndex;
		return n === 0 ? e.id - t.id : n;
	}
	if (e.unstable_now = void 0, typeof performance == "object" && typeof performance.now == "function") {
		var a = performance;
		e.unstable_now = function() {
			return a.now();
		};
	} else {
		var o = Date, s = o.now();
		e.unstable_now = function() {
			return o.now() - s;
		};
	}
	var c = [], l = [], u = 1, d = null, f = 3, p = !1, m = !1, h = !1, g = !1, _ = typeof setTimeout == "function" ? setTimeout : null, v = typeof clearTimeout == "function" ? clearTimeout : null, y = typeof setImmediate < "u" ? setImmediate : null;
	function b(e) {
		for (var i = n(l); i !== null;) {
			if (i.callback === null) r(l);
			else if (i.startTime <= e) r(l), i.sortIndex = i.expirationTime, t(c, i);
			else break;
			i = n(l);
		}
	}
	function x(e) {
		if (h = !1, b(e), !m) {
			if (n(c) !== null) m = !0, S || (S = !0, re());
			else {
				var t = n(l);
				t !== null && E(x, t.startTime - e);
			}
		}
	}
	var S = !1, ee = -1, te = 5, C = -1;
	function ne() {
		return g ? !0 : !(e.unstable_now() - C < te);
	}
	function w() {
		if (g = !1, S) {
			var t = e.unstable_now();
			C = t;
			var i = !0;
			try {
				e: {
					m = !1, h && (h = !1, v(ee), ee = -1), p = !0;
					var a = f;
					try {
						t: {
							for (b(t), d = n(c); d !== null && !(d.expirationTime > t && ne());) {
								var o = d.callback;
								if (typeof o == "function") {
									d.callback = null, f = d.priorityLevel;
									var s = o(d.expirationTime <= t);
									if (t = e.unstable_now(), typeof s == "function") {
										d.callback = s, b(t), i = !0;
										break t;
									}
									d === n(c) && r(c), b(t);
								} else r(c);
								d = n(c);
							}
							if (d !== null) i = !0;
							else {
								var u = n(l);
								u !== null && E(x, u.startTime - t), i = !1;
							}
						}
						break e;
					} finally {
						d = null, f = a, p = !1;
					}
					i = void 0;
				}
			} finally {
				i ? re() : S = !1;
			}
		}
	}
	var re;
	if (typeof y == "function") re = function() {
		y(w);
	};
	else if (typeof MessageChannel < "u") {
		var ie = new MessageChannel(), T = ie.port2;
		ie.port1.onmessage = w, re = function() {
			T.postMessage(null);
		};
	} else re = function() {
		_(w, 0);
	};
	function E(t, n) {
		ee = _(function() {
			t(e.unstable_now());
		}, n);
	}
	e.unstable_IdlePriority = 5, e.unstable_ImmediatePriority = 1, e.unstable_LowPriority = 4, e.unstable_NormalPriority = 3, e.unstable_Profiling = null, e.unstable_UserBlockingPriority = 2, e.unstable_cancelCallback = function(e) {
		e.callback = null;
	}, e.unstable_forceFrameRate = function(e) {
		0 > e || 125 < e ? console.error("forceFrameRate takes a positive int between 0 and 125, forcing frame rates higher than 125 fps is not supported") : te = 0 < e ? Math.floor(1e3 / e) : 5;
	}, e.unstable_getCurrentPriorityLevel = function() {
		return f;
	}, e.unstable_next = function(e) {
		switch (f) {
			case 1:
			case 2:
			case 3:
				var t = 3;
				break;
			default: t = f;
		}
		var n = f;
		f = t;
		try {
			return e();
		} finally {
			f = n;
		}
	}, e.unstable_requestPaint = function() {
		g = !0;
	}, e.unstable_runWithPriority = function(e, t) {
		switch (e) {
			case 1:
			case 2:
			case 3:
			case 4:
			case 5: break;
			default: e = 3;
		}
		var n = f;
		f = e;
		try {
			return t();
		} finally {
			f = n;
		}
	}, e.unstable_scheduleCallback = function(r, i, a) {
		var o = e.unstable_now();
		switch (typeof a == "object" && a ? (a = a.delay, a = typeof a == "number" && 0 < a ? o + a : o) : a = o, r) {
			case 1:
				var s = -1;
				break;
			case 2:
				s = 250;
				break;
			case 5:
				s = 0x3fffffff;
				break;
			case 4:
				s = 1e4;
				break;
			default: s = 5e3;
		}
		return s = a + s, r = {
			id: u++,
			callback: i,
			priorityLevel: r,
			startTime: a,
			expirationTime: s,
			sortIndex: -1
		}, a > o ? (r.sortIndex = a, t(l, r), n(c) === null && r === n(l) && (h ? (v(ee), ee = -1) : h = !0, E(x, a - o))) : (r.sortIndex = s, t(c, r), m || p || (m = !0, S || (S = !0, re()))), r;
	}, e.unstable_shouldYield = ne, e.unstable_wrapCallback = function(e) {
		var t = f;
		return function() {
			var n = f;
			f = t;
			try {
				return e.apply(this, arguments);
			} finally {
				f = n;
			}
		};
	};
})), i = /* @__PURE__ */ e(((e, t) => {
	t.exports = r();
})), a = /* @__PURE__ */ e(((e) => {
	var t = n();
	function r(e) {
		var t = "https://react.dev/errors/" + e;
		if (1 < arguments.length) {
			t += "?args[]=" + encodeURIComponent(arguments[1]);
			for (var n = 2; n < arguments.length; n++) t += "&args[]=" + encodeURIComponent(arguments[n]);
		}
		return "Minified React error #" + e + "; visit " + t + " for the full message or use the non-minified dev environment for full errors and additional helpful warnings.";
	}
	function i() {}
	var a = {
		d: {
			f: i,
			r: function() {
				throw Error(r(522));
			},
			D: i,
			C: i,
			L: i,
			m: i,
			X: i,
			S: i,
			M: i
		},
		p: 0,
		findDOMNode: null
	}, o = Symbol.for("react.portal"), s = Symbol.for("react.recoverable"), c = Symbol.for("react.optimistic_key");
	function l(e, t, n) {
		var r = 3 < arguments.length && arguments[3] !== void 0 ? arguments[3] : null;
		return {
			$$typeof: o,
			key: r == null ? null : r === c ? c : "" + r,
			children: e,
			containerInfo: t,
			implementation: n
		};
	}
	var u = t.__CLIENT_INTERNALS_DO_NOT_USE_OR_WARN_USERS_THEY_CANNOT_UPGRADE;
	function d(e, t) {
		if (e === "font") return "";
		if (typeof t == "string") return t === "use-credentials" ? t : "";
	}
	e.__DOM_INTERNALS_DO_NOT_USE_OR_WARN_USERS_THEY_CANNOT_UPGRADE = a, e.browser = function(e) {
		return {
			$$typeof: s,
			_reason: e
		};
	}, e.createPortal = function(e, t) {
		var n = 2 < arguments.length && arguments[2] !== void 0 ? arguments[2] : null;
		if (!t || t.nodeType !== 1 && t.nodeType !== 9 && t.nodeType !== 11) throw Error(r(299));
		return l(e, t, null, n);
	}, e.flushSync = function(e) {
		var t = u.T, n = a.p;
		try {
			if (u.T = null, a.p = 2, e) return e();
		} finally {
			u.T = t, a.p = n, a.d.f();
		}
	}, e.preconnect = function(e, t) {
		typeof e == "string" && (t ? (t = t.crossOrigin, t = typeof t == "string" ? t === "use-credentials" ? t : "" : void 0) : t = null, a.d.C(e, t));
	}, e.prefetchDNS = function(e) {
		typeof e == "string" && a.d.D(e);
	}, e.preinit = function(e, t) {
		if (typeof e == "string" && t && typeof t.as == "string") {
			var n = t.as, r = d(n, t.crossOrigin), i = typeof t.integrity == "string" ? t.integrity : void 0, o = typeof t.fetchPriority == "string" ? t.fetchPriority : void 0;
			n === "style" ? a.d.S(e, typeof t.precedence == "string" ? t.precedence : void 0, {
				crossOrigin: r,
				integrity: i,
				fetchPriority: o
			}) : n === "script" && a.d.X(e, {
				crossOrigin: r,
				integrity: i,
				fetchPriority: o,
				nonce: typeof t.nonce == "string" ? t.nonce : void 0
			});
		}
	}, e.preinitModule = function(e, t) {
		if (typeof e == "string") {
			if (typeof t == "object" && t) {
				if (t.as == null || t.as === "script") {
					var n = d(t.as, t.crossOrigin);
					a.d.M(e, {
						crossOrigin: n,
						integrity: typeof t.integrity == "string" ? t.integrity : void 0,
						nonce: typeof t.nonce == "string" ? t.nonce : void 0,
						fetchPriority: typeof t.fetchPriority == "string" ? t.fetchPriority : void 0
					});
				}
			} else t ?? a.d.M(e);
		}
	}, e.preload = function(e, t) {
		if (typeof e == "string" && typeof t == "object" && t && typeof t.as == "string") {
			var n = t.as, r = d(n, t.crossOrigin);
			a.d.L(e, n, {
				crossOrigin: r,
				integrity: typeof t.integrity == "string" ? t.integrity : void 0,
				nonce: typeof t.nonce == "string" ? t.nonce : void 0,
				type: typeof t.type == "string" ? t.type : void 0,
				fetchPriority: typeof t.fetchPriority == "string" ? t.fetchPriority : void 0,
				referrerPolicy: typeof t.referrerPolicy == "string" ? t.referrerPolicy : void 0,
				imageSrcSet: typeof t.imageSrcSet == "string" ? t.imageSrcSet : void 0,
				imageSizes: typeof t.imageSizes == "string" ? t.imageSizes : void 0,
				media: typeof t.media == "string" ? t.media : void 0
			});
		}
	}, e.preloadModule = function(e, t) {
		if (typeof e == "string") {
			if (t) {
				var n = d(t.as, t.crossOrigin);
				a.d.m(e, {
					as: typeof t.as == "string" && t.as !== "script" ? t.as : void 0,
					crossOrigin: n,
					integrity: typeof t.integrity == "string" ? t.integrity : void 0,
					nonce: typeof t.nonce == "string" ? t.nonce : void 0,
					fetchPriority: typeof t.fetchPriority == "string" ? t.fetchPriority : void 0
				});
			} else a.d.m(e);
		}
	}, e.requestFormReset = function(e) {
		a.d.r(e);
	}, e.unstable_batchedUpdates = function(e, t) {
		return e(t);
	}, e.useFormState = function(e, t, n) {
		return u.H.useFormState(e, t, n);
	}, e.useFormStatus = function() {
		return u.H.useHostTransitionStatus();
	}, e.version = "19.3.1";
})), o = /* @__PURE__ */ e(((e, t) => {
	function n() {
		if (typeof __REACT_DEVTOOLS_GLOBAL_HOOK__ < "u" && typeof __REACT_DEVTOOLS_GLOBAL_HOOK__.checkDCE == "function") try {
			__REACT_DEVTOOLS_GLOBAL_HOOK__.checkDCE(n);
		} catch (e) {
			console.error(e);
		}
	}
	n(), t.exports = a();
})), s = /* @__PURE__ */ e(((e) => {
	var t = i(), r = n(), a = o();
	function s(e) {
		var t = "https://react.dev/errors/" + e;
		if (1 < arguments.length) {
			t += "?args[]=" + encodeURIComponent(arguments[1]);
			for (var n = 2; n < arguments.length; n++) t += "&args[]=" + encodeURIComponent(arguments[n]);
		}
		return "Minified React error #" + e + "; visit " + t + " for the full message or use the non-minified dev environment for full errors and additional helpful warnings.";
	}
	function c(e) {
		return !(!e || e.nodeType !== 1 && e.nodeType !== 9 && e.nodeType !== 11);
	}
	function l(e) {
		for (var t = e, n = t; n && !n.alternate;) t = n, t.flags & 4098 && (e = t.return), n = t.return;
		for (; t.return;) t = t.return;
		return t.tag === 3 ? e : null;
	}
	function u(e) {
		if (e.tag === 13) {
			var t = e.memoizedState;
			if (t === null && (e = e.alternate, e !== null && (t = e.memoizedState)), t !== null) return t.dehydrated;
		}
		return null;
	}
	function d(e) {
		if (e.tag === 31) {
			var t = e.memoizedState;
			if (t === null && (e = e.alternate, e !== null && (t = e.memoizedState)), t !== null) return t.dehydrated;
		}
		return null;
	}
	function f(e) {
		if (l(e) !== e) throw Error(s(188));
	}
	function p(e) {
		var t = e.alternate;
		if (!t) {
			if (t = l(e), t === null) throw Error(s(188));
			return t === e ? e : null;
		}
		for (var n = e, r = t;;) {
			var i = n.return;
			if (i === null) break;
			var a = i.alternate;
			if (a === null) {
				if (r = i.return, r !== null) {
					n = r;
					continue;
				}
				break;
			}
			if (i.child === a.child) {
				for (a = i.child; a;) {
					if (a === n) return f(i), e;
					if (a === r) return f(i), t;
					a = a.sibling;
				}
				throw Error(s(188));
			}
			if (n.return !== r.return) n = i, r = a;
			else {
				for (var o = !1, c = i.child; c;) {
					if (c === n) {
						o = !0, n = i, r = a;
						break;
					}
					if (c === r) {
						o = !0, r = i, n = a;
						break;
					}
					c = c.sibling;
				}
				if (!o) {
					for (c = a.child; c;) {
						if (c === n) {
							o = !0, n = a, r = i;
							break;
						}
						if (c === r) {
							o = !0, r = a, n = i;
							break;
						}
						c = c.sibling;
					}
					if (!o) throw Error(s(189));
				}
			}
			if (n.alternate !== r) throw Error(s(190));
		}
		if (n.tag !== 3) throw Error(s(188));
		return n.stateNode.current === n ? e : t;
	}
	function m(e) {
		var t = e.tag;
		if (t === 5 || t === 26 || t === 27 || t === 6) return e;
		for (e = e.child; e !== null;) {
			if (t = m(e), t !== null) return t;
			e = e.sibling;
		}
		return null;
	}
	function h(e, t, n, r, i, a) {
		for (; e !== null;) {
			if ((e.tag === 5 || e.tag === 27 || e.tag === 6) && n(e, r, i, a) || (e.tag !== 22 || e.memoizedState === null) && (t || e.tag !== 5 && e.tag !== 27) && h(e.child, t, n, r, i, a)) return !0;
			e = e.sibling;
		}
		return !1;
	}
	function g(e) {
		for (e = e.return; e !== null;) {
			if (e.tag === 3 || e.tag === 5 || e.tag === 27) return e;
			e = e.return;
		}
		return null;
	}
	function _(e) {
		var t = !1;
		for (e = e.return; e !== null && (e.tag === 4 && (t = !0), e.tag !== 3 && e.tag !== 5 && e.tag !== 27);) e = e.return;
		return t;
	}
	function v(e) {
		var t = [null, null], n = g(e);
		return n === null || y(t, e, n.child, { foundSelf: !1 }), t;
	}
	function y(e, t, n, r) {
		for (; n !== null;) {
			if (n === t) r.foundSelf = !0;
			else if (n.tag === 5 || n.tag === 27 || n.tag === 6) {
				if (r.foundSelf) return e[1] = n, !0;
				e[0] = n;
			} else if ((n.tag !== 22 || n.memoizedState === null) && y(e, t, n.child, r)) return !0;
			n = n.sibling;
		}
		return !1;
	}
	function b(e) {
		switch (e.tag) {
			case 5:
			case 27:
			case 6: return e.stateNode;
			case 3: return e.stateNode.containerInfo;
			default: throw Error(s(559));
		}
	}
	var x = null, S = null;
	function ee(e, t, n) {
		return e === n || e === t && (x = e, !0);
	}
	function te(e, t, n) {
		return e === n ? (S = e, !1) : e === t && (S !== null && (x = e), !0);
	}
	function C(e) {
		if (e === null) return null;
		do
			e = e === null ? null : e.return;
		while (e && e.tag !== 5 && e.tag !== 27 && e.tag !== 3);
		return e || null;
	}
	function ne(e, t, n) {
		for (var r = 0, i = e; i; i = n(i)) r++;
		i = 0;
		for (var a = t; a; a = n(a)) i++;
		for (; 0 < r - i;) e = n(e), r--;
		for (; 0 < i - r;) t = n(t), i--;
		for (; r--;) {
			if (e === t || t !== null && e === t.alternate) return e;
			e = n(e), t = n(t);
		}
		return null;
	}
	var w = Object.assign, re = Symbol.for("react.element"), ie = Symbol.for("react.transitional.element"), T = Symbol.for("react.portal"), E = Symbol.for("react.fragment"), ae = Symbol.for("react.strict_mode"), D = Symbol.for("react.profiler"), O = Symbol.for("react.consumer"), k = Symbol.for("react.context"), A = Symbol.for("react.forward_ref"), oe = Symbol.for("react.suspense"), j = Symbol.for("react.suspense_list"), M = Symbol.for("react.memo"), se = Symbol.for("react.lazy"), ce = Symbol.for("react.activity"), le = Symbol.for("react.legacy_hidden"), ue = Symbol.for("react.memo_cache_sentinel"), N = Symbol.for("react.view_transition"), de = Symbol.for("react.recoverable"), P = Symbol.iterator;
	function fe(e) {
		return typeof e != "object" || !e ? null : (e = P && e[P] || e["@@iterator"], typeof e == "function" ? e : null);
	}
	var pe = Symbol.for("react.client.reference");
	function me(e) {
		if (e == null) return null;
		if (typeof e == "function") return e.$$typeof === pe ? null : e.displayName || e.name || null;
		if (typeof e == "string") return e;
		switch (e) {
			case E: return "Fragment";
			case D: return "Profiler";
			case ae: return "StrictMode";
			case oe: return "Suspense";
			case j: return "SuspenseList";
			case ce: return "Activity";
			case N: return "ViewTransition";
		}
		if (typeof e == "object") switch (e.$$typeof) {
			case T: return "Portal";
			case k: return e.displayName || "Context";
			case O: return (e._context.displayName || "Context") + ".Consumer";
			case A:
				var t = e.render;
				return e = e.displayName, e ||= (e = t.displayName || t.name || "", e === "" ? "ForwardRef" : "ForwardRef(" + e + ")");
			case M: return t = e.displayName || null, t === null ? me(e.type) || "Memo" : t;
			case se:
				t = e._payload, e = e._init;
				try {
					return me(e(t));
				} catch {}
		}
		return null;
	}
	var F = Array.isArray, I = r.__CLIENT_INTERNALS_DO_NOT_USE_OR_WARN_USERS_THEY_CANNOT_UPGRADE, L = a.__DOM_INTERNALS_DO_NOT_USE_OR_WARN_USERS_THEY_CANNOT_UPGRADE, he = {
		pending: !1,
		data: null,
		method: null,
		action: null
	}, ge = [], _e = -1;
	function ve(e) {
		return { current: e };
	}
	function ye(e) {
		0 > _e || (e.current = ge[_e], ge[_e] = null, _e--);
	}
	function R(e, t) {
		_e++, ge[_e] = e.current, e.current = t;
	}
	var be = ve(null), xe = ve(null), Se = ve(null), Ce = ve(null);
	function we(e, t) {
		switch (R(Se, t), R(xe, e), R(be, null), t.nodeType) {
			case 9:
			case 11:
				e = (e = t.documentElement) && (e = e.namespaceURI) ? up(e) : 0;
				break;
			default: if (e = t.tagName, t = t.namespaceURI) t = up(t), e = dp(t, e);
			else switch (e) {
				case "svg":
					e = 1;
					break;
				case "math":
					e = 2;
					break;
				default: e = 0;
			}
		}
		ye(be), R(be, e);
	}
	function Te() {
		ye(be), ye(xe), ye(Se);
	}
	function Ee(e) {
		var t = e.memoizedState;
		t !== null && (sh._currentValue = t.memoizedState, R(Ce, e)), t = be.current;
		var n = dp(t, e.type);
		t !== n && (R(xe, e), R(be, n));
	}
	function De(e) {
		xe.current === e && (ye(be), ye(xe)), Ce.current === e && (ye(Ce), sh._currentValue = he);
	}
	var Oe, ke;
	function Ae(e) {
		if (Oe === void 0) try {
			throw Error();
		} catch (e) {
			var t = e.stack.trim().match(/\n( *(at )?)/);
			Oe = t && t[1] || "", ke = -1 < e.stack.indexOf("\n    at") ? " (<anonymous>)" : -1 < e.stack.indexOf("@") ? "@unknown:0:0" : "";
		}
		return "\n" + Oe + e + ke;
	}
	var je = !1;
	function Me(e, t) {
		if (!e || je) return "";
		je = !0;
		var n = Error.prepareStackTrace;
		Error.prepareStackTrace = void 0;
		try {
			var r = { DetermineComponentFrameRoot: function() {
				try {
					if (t) {
						var n = function() {
							throw Error();
						};
						if (Object.defineProperty(n.prototype, "props", { set: function() {
							throw Error();
						} }), typeof Reflect == "object" && Reflect.construct) {
							try {
								Reflect.construct(n, []);
							} catch (e) {
								var r = e;
							}
							Reflect.construct(e, [], n);
						} else {
							try {
								n.call();
							} catch (e) {
								r = e;
							}
							n = !1;
							try {
								var i = Object.getOwnPropertyDescriptor(e.prototype, "props");
								Object.defineProperty(e.prototype, "props", {
									configurable: !0,
									set: function() {
										throw Error();
									}
								}), n = !0, new e();
							} finally {
								n && (i === void 0 ? delete e.prototype.props : Object.defineProperty(e.prototype, "props", i));
							}
						}
					} else {
						try {
							throw Error();
						} catch (e) {
							r = e;
						}
						(n = e()) && typeof n.catch == "function" && n.catch(function() {});
					}
				} catch (e) {
					if (e && r && typeof e.stack == "string") return [e.stack, r.stack];
				}
				return [null, null];
			} };
			r.DetermineComponentFrameRoot.displayName = "DetermineComponentFrameRoot";
			var i = Object.getOwnPropertyDescriptor(r.DetermineComponentFrameRoot, "name");
			i && i.configurable && Object.defineProperty(r.DetermineComponentFrameRoot, "name", { value: "DetermineComponentFrameRoot" });
			var a = r.DetermineComponentFrameRoot(), o = a[0], s = a[1];
			if (o && s) {
				var c = o.split("\n"), l = s.split("\n");
				for (i = r = 0; r < c.length && !c[r].includes("DetermineComponentFrameRoot");) r++;
				for (; i < l.length && !l[i].includes("DetermineComponentFrameRoot");) i++;
				if (r === c.length || i === l.length) for (r = c.length - 1, i = l.length - 1; 1 <= r && 0 <= i && c[r] !== l[i];) i--;
				for (; 1 <= r && 0 <= i; r--, i--) if (c[r] !== l[i]) {
					if (r !== 1 || i !== 1) do
						if (r--, i--, 0 > i || c[r] !== l[i]) {
							var u = "\n" + c[r].replace(" at new ", " at ");
							return e.displayName && u.includes("<anonymous>") && (u = u.replace("<anonymous>", e.displayName)), u;
						}
					while (1 <= r && 0 <= i);
					break;
				}
			}
		} finally {
			je = !1, Error.prepareStackTrace = n;
		}
		return (n = e ? e.displayName || e.name : "") ? Ae(n) : "";
	}
	function Ne(e, t) {
		switch (e.tag) {
			case 26:
			case 27:
			case 5: return Ae(e.type);
			case 16: return Ae("Lazy");
			case 13: return e.child !== t && t !== null ? Ae("Suspense Fallback") : Ae("Suspense");
			case 19: return Ae("SuspenseList");
			case 0:
			case 15: return Me(e.type, !1);
			case 11: return Me(e.type.render, !1);
			case 1: return Me(e.type, !0);
			case 31: return Ae("Activity");
			case 30: return Ae("ViewTransition");
			default: return "";
		}
	}
	function Pe(e) {
		try {
			var t = "", n = null;
			do
				t += Ne(e, n), n = e, e = e.return;
			while (e);
			return t;
		} catch (e) {
			return "\nError generating stack: " + e.message + "\n" + e.stack;
		}
	}
	var Fe = Object.prototype.hasOwnProperty, Ie = t.unstable_scheduleCallback, Le = t.unstable_cancelCallback, Re = t.unstable_shouldYield, ze = t.unstable_requestPaint, Be = t.unstable_now, Ve = t.unstable_getCurrentPriorityLevel, He = t.unstable_ImmediatePriority, Ue = t.unstable_UserBlockingPriority, We = t.unstable_NormalPriority, z = t.unstable_LowPriority, Ge = t.unstable_IdlePriority, Ke = t.log, qe = t.unstable_setDisableYieldValue, Je = null, Ye = null;
	function Xe(e) {
		if (typeof Ke == "function" && qe(e), Ye && typeof Ye.setStrictMode == "function") try {
			Ye.setStrictMode(Je, e);
		} catch {}
	}
	var Ze = Math.clz32 ? Math.clz32 : et, Qe = Math.log, $e = Math.LN2;
	function et(e) {
		return e >>>= 0, e === 0 ? 32 : 31 - (Qe(e) / $e | 0) | 0;
	}
	var tt = 256, nt = 262144, rt = 4194304;
	function it(e) {
		var t = e & 42;
		if (t !== 0) return t;
		switch (e & -e) {
			case 1: return 1;
			case 2: return 2;
			case 4: return 4;
			case 8: return 8;
			case 16: return 16;
			case 32: return 32;
			case 64: return 64;
			case 128: return 128;
			case 256:
			case 512:
			case 1024:
			case 2048:
			case 4096:
			case 8192:
			case 16384:
			case 32768:
			case 65536:
			case 131072: return e & -e;
			case 262144:
			case 524288:
			case 1048576:
			case 2097152: return e & 3932160;
			case 4194304:
			case 8388608:
			case 16777216:
			case 33554432: return e & 62914560;
			case 67108864: return 67108864;
			case 0x8000000: return 0x8000000;
			case 268435456: return 268435456;
			case 536870912: return 536870912;
			case 0x40000000: return 0;
			default: return e;
		}
	}
	function at(e, t, n) {
		var r = e.pendingLanes;
		if (r === 0) return 0;
		var i = 0, a = e.suspendedLanes, o = e.pingedLanes;
		e = e.warmLanes;
		var s = r & 0x7ffffff;
		return s === 0 ? (s = r & ~a, s === 0 ? o === 0 ? n || (n = r & ~e, n !== 0 && (i = it(n))) : i = it(o) : i = it(s)) : (r = s & ~a, r === 0 ? (o &= s, o === 0 ? n || (n = s & ~e, n !== 0 && (i = it(n))) : i = it(o)) : i = it(r)), i === 0 ? 0 : t !== 0 && t !== i && (t & a) === 0 && (a = i & -i, n = t & -t, a >= n || a === 32 && n & 4194048) ? t : i;
	}
	function ot(e, t) {
		return (e.pendingLanes & ~(e.suspendedLanes & ~e.pingedLanes) & t) === 0;
	}
	function st(e, t) {
		t & 8 && (t |= t & 32);
		var n = e.entangledLanes;
		if (n !== 0) for (e = e.entanglements, n &= t; 0 < n;) {
			var r = 31 - Ze(n), i = 1 << r;
			t |= e[r], n &= ~i;
		}
		return t;
	}
	function ct(e, t) {
		switch (e) {
			case 1:
			case 2:
			case 4:
			case 8:
			case 64: return t + 250;
			case 16:
			case 32:
			case 128:
			case 256:
			case 512:
			case 1024:
			case 2048:
			case 4096:
			case 8192:
			case 16384:
			case 32768:
			case 65536:
			case 131072:
			case 262144:
			case 524288:
			case 1048576:
			case 2097152: return t + 5e3;
			default: return -1;
		}
	}
	function lt() {
		var e = rt;
		return rt <<= 1, !(rt & 62914560) && (rt = 4194304), e;
	}
	function ut(e) {
		for (var t = [], n = 0; 31 > n; n++) t.push(e);
		return t;
	}
	function B(e, t) {
		e.pendingLanes |= t, t !== 268435456 && (e.suspendedLanes = 0, e.pingedLanes = 0, e.warmLanes = 0);
	}
	function dt(e, t, n, r, i, a) {
		var o = e.pendingLanes;
		e.pendingLanes = n, e.suspendedLanes = 0, e.pingedLanes = 0, e.warmLanes = 0, e.expiredLanes &= n, e.entangledLanes &= n, e.errorRecoveryDisabledLanes &= n, e.shellSuspendCounter = 0;
		var s = e.entanglements, c = e.expirationTimes, l = e.hiddenUpdates;
		for (n = o & ~n; 0 < n;) {
			var u = 31 - Ze(n), d = 1 << u;
			s[u] = 0, c[u] = -1;
			var f = l[u];
			if (f !== null) for (l[u] = null, u = 0; u < f.length; u++) {
				var p = f[u];
				p !== null && (p.lane &= -536870913);
			}
			n &= ~d;
		}
		r !== 0 && ft(e, r, 0), a !== 0 && i === 0 && e.tag !== 0 && (e.suspendedLanes |= a & ~(o & ~t));
	}
	function ft(e, t, n) {
		e.pendingLanes |= t, e.suspendedLanes &= ~t;
		var r = 31 - Ze(t);
		e.entangledLanes |= t, e.entanglements[r] = e.entanglements[r] | 0x40000000 | n & 261930;
	}
	function pt(e, t) {
		var n = e.entangledLanes |= t;
		for (e = e.entanglements; n;) {
			var r = 31 - Ze(n), i = 1 << r;
			i & t | e[r] & t && (e[r] |= t), n &= ~i;
		}
	}
	function mt(e, t) {
		var n = t & -t;
		return n = n & 42 ? 1 : ht(n), (n & (e.suspendedLanes | t)) === 0 ? n : 0;
	}
	function ht(e) {
		switch (e) {
			case 2:
				e = 1;
				break;
			case 8:
				e = 4;
				break;
			case 32:
				e = 16;
				break;
			case 256:
			case 512:
			case 1024:
			case 2048:
			case 4096:
			case 8192:
			case 16384:
			case 32768:
			case 65536:
			case 131072:
			case 262144:
			case 524288:
			case 1048576:
			case 2097152:
			case 4194304:
			case 8388608:
			case 16777216:
			case 33554432:
				e = 128;
				break;
			case 268435456:
				e = 0x8000000;
				break;
			default: e = 0;
		}
		return e;
	}
	function gt(e) {
		return e &= -e, 2 < e ? 8 < e ? e & 0x7ffffff ? 32 : 268435456 : 8 : 2;
	}
	function _t() {
		var e = L.p;
		return e === 0 ? (e = window.event, e === void 0 ? 32 : Ch(e.type)) : e;
	}
	function vt(e, t) {
		var n = L.p;
		try {
			return L.p = e, t();
		} finally {
			L.p = n;
		}
	}
	var yt = Math.random().toString(36).slice(2), bt = "__reactFiber$" + yt, xt = "__reactProps$" + yt, St = "__reactContainer$" + yt, Ct = "__reactEvents$" + yt, wt = "__reactListeners$" + yt, Tt = "__reactHandles$" + yt, Et = "__reactResources$" + yt, Dt = "__reactMarker$" + yt, Ot = "__reactLoad$" + yt;
	function kt(e) {
		delete e[bt], delete e[xt], delete e[wt], delete e[Tt];
	}
	function At(e) {
		var t;
		if (t = e[bt]) return t;
		for (var n = e.parentNode; n;) {
			if (t = n[St] || n[bt]) {
				if (n = t.alternate, t.child !== null || n !== null && n.child !== null) for (e = fm(e); e !== null;) {
					if (n = e[bt]) return n;
					e = fm(e);
				}
				return t;
			}
			e = n, n = e.parentNode;
		}
		return null;
	}
	function jt(e) {
		if (e = e[bt] || e[St]) {
			var t = e.tag;
			if (t === 5 || t === 6 || t === 13 || t === 31 || t === 26 || t === 27 || t === 3) return e;
		}
		return null;
	}
	function Mt(e) {
		var t = e.tag;
		if (t === 5 || t === 26 || t === 27 || t === 6) return e.stateNode;
		throw Error(s(33));
	}
	function Nt(e) {
		var t = e[Et];
		return t ||= e[Et] = {
			hoistableStyles: /* @__PURE__ */ new Map(),
			hoistableScripts: /* @__PURE__ */ new Map()
		};
	}
	function V(e) {
		e[Dt] = !0;
	}
	function Pt(e) {
		e[Ot] = void 0;
	}
	var Ft = /* @__PURE__ */ new Set(), It = {};
	function Lt(e, t) {
		Rt(e, t), Rt(e + "Capture", t);
	}
	function Rt(e, t) {
		for (It[e] = t, e = 0; e < t.length; e++) Ft.add(t[e]);
	}
	var zt = RegExp("^[:A-Z_a-z\\u00C0-\\u00D6\\u00D8-\\u00F6\\u00F8-\\u02FF\\u0370-\\u037D\\u037F-\\u1FFF\\u200C-\\u200D\\u2070-\\u218F\\u2C00-\\u2FEF\\u3001-\\uD7FF\\uF900-\\uFDCF\\uFDF0-\\uFFFD][:A-Z_a-z\\u00C0-\\u00D6\\u00D8-\\u00F6\\u00F8-\\u02FF\\u0370-\\u037D\\u037F-\\u1FFF\\u200C-\\u200D\\u2070-\\u218F\\u2C00-\\u2FEF\\u3001-\\uD7FF\\uF900-\\uFDCF\\uFDF0-\\uFFFD\\-.0-9\\u00B7\\u0300-\\u036F\\u203F-\\u2040]*$"), Bt = {}, Vt = {};
	function Ht(e) {
		return Fe.call(Vt, e) ? !0 : Fe.call(Bt, e) ? !1 : zt.test(e) ? Vt[e] = !0 : (Bt[e] = !0, !1);
	}
	var H = !1;
	function Ut() {
		var e = H;
		return H = !1, e;
	}
	function Wt(e, t, n) {
		if (Ht(t)) {
			if (n === null) e.removeAttribute(t);
			else {
				switch (typeof n) {
					case "undefined":
					case "function":
					case "symbol":
						e.removeAttribute(t);
						return;
					case "boolean":
						var r = t.toLowerCase().slice(0, 5);
						if (r !== "data-" && r !== "aria-") {
							e.removeAttribute(t);
							return;
						}
				}
				e.setAttribute(t, n);
			}
		}
	}
	function Gt(e, t, n) {
		if (n === null) e.removeAttribute(t);
		else {
			switch (typeof n) {
				case "undefined":
				case "function":
				case "symbol":
				case "boolean":
					e.removeAttribute(t);
					return;
			}
			e.setAttribute(t, n);
		}
	}
	function Kt(e, t, n, r) {
		if (r === null) e.removeAttribute(n);
		else {
			switch (typeof r) {
				case "undefined":
				case "function":
				case "symbol":
				case "boolean":
					e.removeAttribute(n);
					return;
			}
			e.setAttributeNS(t, n, r);
		}
	}
	function qt(e) {
		switch (typeof e) {
			case "bigint":
			case "boolean":
			case "number":
			case "string":
			case "undefined":
			case "object": return e;
			default: return "";
		}
	}
	function Jt(e) {
		var t = e.type;
		return (e = e.nodeName) && e.toLowerCase() === "input" && (t === "checkbox" || t === "radio");
	}
	function Yt(e, t, n) {
		var r = Object.getOwnPropertyDescriptor(e.constructor.prototype, t);
		if (!e.hasOwnProperty(t) && r !== void 0 && typeof r.get == "function" && typeof r.set == "function") {
			var i = r.get, a = r.set;
			return Object.defineProperty(e, t, {
				configurable: !0,
				get: function() {
					return i.call(this);
				},
				set: function(e) {
					n = "" + e, a.call(this, e);
				}
			}), Object.defineProperty(e, t, { enumerable: r.enumerable }), {
				getValue: function() {
					return n;
				},
				setValue: function(e) {
					n = "" + e;
				},
				stopTracking: function() {
					e._valueTracker = null, delete e[t];
				}
			};
		}
	}
	function Xt(e) {
		if (!e._valueTracker) {
			var t = Jt(e) ? "checked" : "value";
			e._valueTracker = Yt(e, t, "" + e[t]);
		}
	}
	function Zt(e) {
		if (!e) return !1;
		var t = e._valueTracker;
		if (!t) return !0;
		var n = t.getValue(), r = "";
		return e && (r = Jt(e) ? e.checked ? "true" : "false" : e.value), e = r, e !== n && (t.setValue(e), !0);
	}
	var Qt = /[\n"\\]/g;
	function $t(e) {
		return e.replace(Qt, function(e) {
			return "\\" + e.charCodeAt(0).toString(16) + " ";
		});
	}
	function en(e, t, n, r, i, a, o, s) {
		e.name = "", o != null && typeof o != "function" && typeof o != "symbol" && typeof o != "boolean" ? e.type = o : e.removeAttribute("type"), t == null ? o !== "submit" && o !== "reset" || e.removeAttribute("value") : o === "number" ? (t === 0 && e.value === "" || e.value != t) && (e.value = "" + qt(t)) : e.value !== "" + qt(t) && (e.value = "" + qt(t)), t == null ? n == null ? r != null && e.removeAttribute("value") : nn(e, qt(n)) : o === "number" && e.value == t ? nn(e, qt(e.value)) : nn(e, qt(t)), i == null && a != null && (e.defaultChecked = !!a), i != null && (e.checked = i && typeof i != "function" && typeof i != "symbol"), s != null && typeof s != "function" && typeof s != "symbol" && typeof s != "boolean" ? e.name = "" + qt(s) : e.removeAttribute("name");
	}
	function tn(e, t, n, r, i, a, o, s) {
		if (a != null && typeof a != "function" && typeof a != "symbol" && typeof a != "boolean" && (e.type = a), t != null || n != null) {
			if (!(a !== "submit" && a !== "reset" || t != null)) {
				Xt(e);
				return;
			}
			n = n == null ? "" : "" + qt(n), t = t == null ? n : "" + qt(t), s || t === e.value || (e.value = t), e.defaultValue = t;
		}
		r ??= i, r = typeof r != "function" && typeof r != "symbol" && !!r, e.checked = s ? e.checked : !!r, e.defaultChecked = !!r, o != null && typeof o != "function" && typeof o != "symbol" && typeof o != "boolean" && (e.name = o), Xt(e);
	}
	function nn(e, t) {
		e.defaultValue !== "" + t && (e.defaultValue = "" + t);
	}
	function rn(e, t, n, r) {
		if (e = e.options, t) {
			t = {};
			for (var i = 0; i < n.length; i++) t["$" + n[i]] = !0;
			for (n = 0; n < e.length; n++) i = t.hasOwnProperty("$" + e[n].value), e[n].selected !== i && (e[n].selected = i), i && r && (e[n].defaultSelected = !0);
		} else {
			for (n = "" + qt(n), t = null, i = 0; i < e.length; i++) {
				if (e[i].value === n) {
					e[i].selected = !0, r && (e[i].defaultSelected = !0);
					return;
				}
				t !== null || e[i].disabled || (t = e[i]);
			}
			t !== null && (t.selected = !0);
		}
	}
	function an(e, t, n) {
		t != null && (t = "" + qt(t), t !== e.value && (e.value = t), n == null) ? e.defaultValue !== t && (e.defaultValue = t) : e.defaultValue = n == null ? "" : "" + qt(n);
	}
	function on(e, t, n, r) {
		if (t == null) {
			if (r != null) {
				if (n != null) throw Error(s(92));
				if (F(r)) {
					if (1 < r.length) throw Error(s(93));
					r = r[0];
				}
				n = r;
			}
			n ??= "", t = n;
		}
		n = qt(t), e.defaultValue = n, r = e.textContent, r === n && r !== "" && r !== null && (e.value = r), Xt(e);
	}
	function sn(e, t) {
		if (t) {
			var n = e.firstChild;
			if (n && n === e.lastChild && n.nodeType === 3) {
				n.nodeValue = t;
				return;
			}
		}
		e.textContent = t;
	}
	var cn = new Set("animationIterationCount aspectRatio borderImageOutset borderImageSlice borderImageWidth boxFlex boxFlexGroup boxOrdinalGroup columnCount columns flex flexGrow flexPositive flexShrink flexNegative flexOrder gridArea gridRow gridRowEnd gridRowSpan gridRowStart gridColumn gridColumnEnd gridColumnSpan gridColumnStart fontWeight lineClamp lineHeight opacity order orphans scale tabSize widows zIndex zoom fillOpacity floodOpacity stopOpacity strokeDasharray strokeDashoffset strokeMiterlimit strokeOpacity strokeWidth MozAnimationIterationCount MozBoxFlex MozBoxFlexGroup MozLineClamp msAnimationIterationCount msFlex msZoom msFlexGrow msFlexNegative msFlexOrder msFlexPositive msFlexShrink msGridColumn msGridColumnSpan msGridRow msGridRowSpan WebkitAnimationIterationCount WebkitBoxFlex WebKitBoxFlexGroup WebkitBoxOrdinalGroup WebkitColumnCount WebkitColumns WebkitFlex WebkitFlexGrow WebkitFlexPositive WebkitFlexShrink WebkitLineClamp".split(" "));
	function ln(e, t, n) {
		var r = t.indexOf("--") === 0;
		n == null || typeof n == "boolean" || n === "" ? r ? e.setProperty(t, "") : t === "float" ? e.cssFloat = "" : e[t] = "" : r ? e.setProperty(t, n) : typeof n != "number" || n === 0 || cn.has(t) ? t === "float" ? e.cssFloat = n : e[t] = ("" + n).trim() : e[t] = n + "px";
	}
	function un(e, t, n) {
		if (t != null && typeof t != "object") throw Error(s(62));
		if (e = e.style, n != null) {
			for (var r in n) !n.hasOwnProperty(r) || t != null && t.hasOwnProperty(r) || (r.indexOf("--") === 0 ? e.setProperty(r, "") : r === "float" ? e.cssFloat = "" : e[r] = "", H = !0);
			for (var i in t) r = t[i], t.hasOwnProperty(i) && n[i] !== r && (ln(e, i, r), H = !0);
		} else for (var a in t) t.hasOwnProperty(a) && ln(e, a, t[a]);
	}
	function dn(e) {
		if (e.indexOf("-") === -1) return !1;
		switch (e) {
			case "annotation-xml":
			case "color-profile":
			case "font-face":
			case "font-face-src":
			case "font-face-uri":
			case "font-face-format":
			case "font-face-name":
			case "missing-glyph": return !1;
			default: return !0;
		}
	}
	var fn = /* @__PURE__ */ new Map([
		["acceptCharset", "accept-charset"],
		["htmlFor", "for"],
		["httpEquiv", "http-equiv"],
		["crossOrigin", "crossorigin"],
		["accentHeight", "accent-height"],
		["alignmentBaseline", "alignment-baseline"],
		["arabicForm", "arabic-form"],
		["baselineShift", "baseline-shift"],
		["capHeight", "cap-height"],
		["clipPath", "clip-path"],
		["clipRule", "clip-rule"],
		["colorInterpolation", "color-interpolation"],
		["colorInterpolationFilters", "color-interpolation-filters"],
		["colorProfile", "color-profile"],
		["colorRendering", "color-rendering"],
		["dominantBaseline", "dominant-baseline"],
		["enableBackground", "enable-background"],
		["fillOpacity", "fill-opacity"],
		["fillRule", "fill-rule"],
		["floodColor", "flood-color"],
		["floodOpacity", "flood-opacity"],
		["fontFamily", "font-family"],
		["fontSize", "font-size"],
		["fontSizeAdjust", "font-size-adjust"],
		["fontStretch", "font-stretch"],
		["fontStyle", "font-style"],
		["fontVariant", "font-variant"],
		["fontWeight", "font-weight"],
		["glyphName", "glyph-name"],
		["glyphOrientationHorizontal", "glyph-orientation-horizontal"],
		["glyphOrientationVertical", "glyph-orientation-vertical"],
		["horizAdvX", "horiz-adv-x"],
		["horizOriginX", "horiz-origin-x"],
		["imageRendering", "image-rendering"],
		["letterSpacing", "letter-spacing"],
		["lightingColor", "lighting-color"],
		["markerEnd", "marker-end"],
		["markerMid", "marker-mid"],
		["markerStart", "marker-start"],
		["maskType", "mask-type"],
		["overlinePosition", "overline-position"],
		["overlineThickness", "overline-thickness"],
		["paintOrder", "paint-order"],
		["panose-1", "panose-1"],
		["pointerEvents", "pointer-events"],
		["renderingIntent", "rendering-intent"],
		["shapeRendering", "shape-rendering"],
		["stopColor", "stop-color"],
		["stopOpacity", "stop-opacity"],
		["strikethroughPosition", "strikethrough-position"],
		["strikethroughThickness", "strikethrough-thickness"],
		["strokeDasharray", "stroke-dasharray"],
		["strokeDashoffset", "stroke-dashoffset"],
		["strokeLinecap", "stroke-linecap"],
		["strokeLinejoin", "stroke-linejoin"],
		["strokeMiterlimit", "stroke-miterlimit"],
		["strokeOpacity", "stroke-opacity"],
		["strokeWidth", "stroke-width"],
		["textAnchor", "text-anchor"],
		["textDecoration", "text-decoration"],
		["textRendering", "text-rendering"],
		["transformOrigin", "transform-origin"],
		["underlinePosition", "underline-position"],
		["underlineThickness", "underline-thickness"],
		["unicodeBidi", "unicode-bidi"],
		["unicodeRange", "unicode-range"],
		["unitsPerEm", "units-per-em"],
		["vAlphabetic", "v-alphabetic"],
		["vHanging", "v-hanging"],
		["vIdeographic", "v-ideographic"],
		["vMathematical", "v-mathematical"],
		["vectorEffect", "vector-effect"],
		["vertAdvY", "vert-adv-y"],
		["vertOriginX", "vert-origin-x"],
		["vertOriginY", "vert-origin-y"],
		["wordSpacing", "word-spacing"],
		["writingMode", "writing-mode"],
		["xmlnsXlink", "xmlns:xlink"],
		["xHeight", "x-height"]
	]), pn = /^[\u0000-\u001F ]*j[\r\n\t]*a[\r\n\t]*v[\r\n\t]*a[\r\n\t]*s[\r\n\t]*c[\r\n\t]*r[\r\n\t]*i[\r\n\t]*p[\r\n\t]*t[\r\n\t]*:/i;
	function mn(e) {
		return pn.test("" + e) ? "javascript:throw new Error('React has blocked a javascript: URL as a security precaution.')" : e;
	}
	function hn() {}
	var gn = null;
	function _n(e) {
		return e = e.target || e.srcElement || window, e.correspondingUseElement && (e = e.correspondingUseElement), e.nodeType === 3 ? e.parentNode : e;
	}
	var vn = null, yn = null;
	function bn(e) {
		var t = jt(e);
		if (t && (e = t.stateNode)) {
			var n = e[xt] || null;
			switch (e = t.stateNode, t.type) {
				case "input":
					if (en(e, n.value, n.defaultValue, n.defaultValue, n.checked, n.defaultChecked, n.type, n.name), t = n.name, n.type === "radio" && t != null) {
						for (n = e; n.parentNode;) n = n.parentNode;
						for (n = n.querySelectorAll("input[name=\"" + $t("" + t) + "\"][type=\"radio\"]"), t = 0; t < n.length; t++) {
							var r = n[t];
							if (r !== e && r.form === e.form) {
								var i = r[xt] || null;
								if (!i) throw Error(s(90));
								en(r, i.value, i.defaultValue, i.defaultValue, i.checked, i.defaultChecked, i.type, i.name);
							}
						}
						for (t = 0; t < n.length; t++) r = n[t], r.form === e.form && Zt(r);
					}
					break;
				case "textarea":
					an(e, n.value, n.defaultValue);
					break;
				case "select": t = n.value, t != null && rn(e, !!n.multiple, t, !1);
			}
		}
	}
	var xn = !1;
	function Sn(e, t, n) {
		if (xn) return e(t, n);
		xn = !0;
		try {
			return e(t);
		} finally {
			if (xn = !1, (vn !== null || yn !== null) && (zd(), vn && (t = vn, e = yn, yn = vn = null, bn(t), e))) for (t = 0; t < e.length; t++) bn(e[t]);
		}
	}
	function Cn(e, t) {
		var n = e.stateNode;
		if (n === null) return null;
		var r = n[xt] || null;
		if (r === null) return null;
		switch (n = r[t], t) {
			case "onClick":
			case "onClickCapture":
			case "onDoubleClick":
			case "onDoubleClickCapture":
			case "onMouseDown":
			case "onMouseDownCapture":
			case "onMouseMove":
			case "onMouseMoveCapture":
			case "onMouseUp":
			case "onMouseUpCapture":
			case "onMouseEnter":
				(r = !r.disabled) || (e = e.type, r = e !== "button" && e !== "input" && e !== "select" && e !== "textarea"), e = !r;
				break;
			default: e = !1;
		}
		if (e) return null;
		if (n && typeof n != "function") throw Error(s(231, t, typeof n));
		return n;
	}
	var wn = typeof window < "u" && window.document !== void 0 && window.document.createElement !== void 0, Tn = !1;
	if (wn) try {
		var En = {};
		Object.defineProperty(En, "passive", { get: function() {
			Tn = !0;
		} }), window.addEventListener("test", En, En), window.removeEventListener("test", En, En);
	} catch {
		Tn = !1;
	}
	var Dn = null, On = null, kn = null;
	function An() {
		if (kn) return kn;
		var e, t = On, n = t.length, r, i = "value" in Dn ? Dn.value : Dn.textContent, a = i.length;
		for (e = 0; e < n && t[e] === i[e]; e++);
		var o = n - e;
		for (r = 1; r <= o && t[n - r] === i[a - r]; r++);
		return kn = i.slice(e, 1 < r ? 1 - r : void 0);
	}
	function jn(e) {
		var t = e.keyCode;
		return "charCode" in e ? (e = e.charCode, e === 0 && t === 13 && (e = 13)) : e = t, e === 10 && (e = 13), 32 <= e || e === 13 ? e : 0;
	}
	function Mn() {
		return !0;
	}
	function Nn() {
		return !1;
	}
	function Pn(e) {
		function t(t, n, r, i, a) {
			for (var o in this._reactName = t, this._targetInst = r, this.type = n, this.nativeEvent = i, this.target = a, this.currentTarget = null, e) e.hasOwnProperty(o) && (t = e[o], this[o] = t ? t(i) : i[o]);
			return this.isDefaultPrevented = (i.defaultPrevented == null ? !1 === i.returnValue : i.defaultPrevented) ? Mn : Nn, this.isPropagationStopped = Nn, this;
		}
		return w(t.prototype, {
			preventDefault: function() {
				this.defaultPrevented = !0;
				var e = this.nativeEvent;
				e && (e.preventDefault ? e.preventDefault() : typeof e.returnValue != "unknown" && (e.returnValue = !1), this.isDefaultPrevented = Mn);
			},
			stopPropagation: function() {
				var e = this.nativeEvent;
				e && (e.stopPropagation ? e.stopPropagation() : typeof e.cancelBubble != "unknown" && (e.cancelBubble = !0), this.isPropagationStopped = Mn);
			},
			persist: function() {},
			isPersistent: Mn
		}), t;
	}
	var Fn = {
		eventPhase: 0,
		bubbles: 0,
		cancelable: 0,
		timeStamp: function(e) {
			return e.timeStamp || Date.now();
		},
		defaultPrevented: 0,
		isTrusted: 0
	}, In = Pn(Fn), Ln = w({}, Fn, {
		view: 0,
		detail: 0
	}), Rn = Pn(Ln), zn, Bn, Vn, Hn = w({}, Ln, {
		screenX: 0,
		screenY: 0,
		clientX: 0,
		clientY: 0,
		pageX: 0,
		pageY: 0,
		ctrlKey: 0,
		shiftKey: 0,
		altKey: 0,
		metaKey: 0,
		getModifierState: $n,
		button: 0,
		buttons: 0,
		relatedTarget: function(e) {
			return e.relatedTarget === void 0 ? e.fromElement === e.srcElement ? e.toElement : e.fromElement : e.relatedTarget;
		},
		movementX: function(e) {
			return "movementX" in e ? e.movementX : (e !== Vn && (Vn && e.type === "mousemove" ? (zn = e.screenX - Vn.screenX, Bn = e.screenY - Vn.screenY) : Bn = zn = 0, Vn = e), zn);
		},
		movementY: function(e) {
			return "movementY" in e ? e.movementY : Bn;
		}
	}), Un = Pn(Hn), Wn = Pn(w({}, Hn, { dataTransfer: 0 })), Gn = Pn(w({}, Ln, { relatedTarget: 0 })), Kn = Pn(w({}, Fn, {
		animationName: 0,
		elapsedTime: 0,
		pseudoElement: 0
	})), qn = Pn(w({}, Fn, { clipboardData: function(e) {
		return "clipboardData" in e ? e.clipboardData : window.clipboardData;
	} })), Jn = Pn(w({}, Fn, { data: 0 })), Yn = {
		Esc: "Escape",
		Spacebar: " ",
		Left: "ArrowLeft",
		Up: "ArrowUp",
		Right: "ArrowRight",
		Down: "ArrowDown",
		Del: "Delete",
		Win: "OS",
		Menu: "ContextMenu",
		Apps: "ContextMenu",
		Scroll: "ScrollLock",
		MozPrintableKey: "Unidentified"
	}, Xn = {
		8: "Backspace",
		9: "Tab",
		12: "Clear",
		13: "Enter",
		16: "Shift",
		17: "Control",
		18: "Alt",
		19: "Pause",
		20: "CapsLock",
		27: "Escape",
		32: " ",
		33: "PageUp",
		34: "PageDown",
		35: "End",
		36: "Home",
		37: "ArrowLeft",
		38: "ArrowUp",
		39: "ArrowRight",
		40: "ArrowDown",
		45: "Insert",
		46: "Delete",
		112: "F1",
		113: "F2",
		114: "F3",
		115: "F4",
		116: "F5",
		117: "F6",
		118: "F7",
		119: "F8",
		120: "F9",
		121: "F10",
		122: "F11",
		123: "F12",
		144: "NumLock",
		145: "ScrollLock",
		224: "Meta"
	}, Zn = {
		Alt: "altKey",
		Control: "ctrlKey",
		Meta: "metaKey",
		Shift: "shiftKey"
	};
	function Qn(e) {
		var t = this.nativeEvent;
		return t.getModifierState ? t.getModifierState(e) : (e = Zn[e]) ? !!t[e] : !1;
	}
	function $n() {
		return Qn;
	}
	var er = Pn(w({}, Ln, {
		key: function(e) {
			if (e.key) {
				var t = Yn[e.key] || e.key;
				if (t !== "Unidentified") return t;
			}
			return e.type === "keypress" ? (e = jn(e), e === 13 ? "Enter" : String.fromCharCode(e)) : e.type === "keydown" || e.type === "keyup" ? Xn[e.keyCode] || "Unidentified" : "";
		},
		code: 0,
		location: 0,
		ctrlKey: 0,
		shiftKey: 0,
		altKey: 0,
		metaKey: 0,
		repeat: 0,
		locale: 0,
		getModifierState: $n,
		charCode: function(e) {
			return e.type === "keypress" ? jn(e) : 0;
		},
		keyCode: function(e) {
			return e.type === "keydown" || e.type === "keyup" ? e.keyCode : 0;
		},
		which: function(e) {
			return e.type === "keypress" ? jn(e) : e.type === "keydown" || e.type === "keyup" ? e.keyCode : 0;
		}
	})), tr = Pn(w({}, Hn, {
		pointerId: 0,
		width: 0,
		height: 0,
		pressure: 0,
		tangentialPressure: 0,
		tiltX: 0,
		tiltY: 0,
		twist: 0,
		pointerType: 0,
		isPrimary: 0
	})), nr = Pn(w({}, Fn, { submitter: 0 })), rr = Pn(w({}, Ln, {
		touches: 0,
		targetTouches: 0,
		changedTouches: 0,
		altKey: 0,
		metaKey: 0,
		ctrlKey: 0,
		shiftKey: 0,
		getModifierState: $n
	})), ir = Pn(w({}, Fn, {
		propertyName: 0,
		elapsedTime: 0,
		pseudoElement: 0
	})), ar = Pn(w({}, Hn, {
		deltaX: function(e) {
			return "deltaX" in e ? e.deltaX : "wheelDeltaX" in e ? -e.wheelDeltaX : 0;
		},
		deltaY: function(e) {
			return "deltaY" in e ? e.deltaY : "wheelDeltaY" in e ? -e.wheelDeltaY : "wheelDelta" in e ? -e.wheelDelta : 0;
		},
		deltaZ: 0,
		deltaMode: 0
	})), or = Pn(w({}, Fn, {
		newState: 0,
		oldState: 0,
		source: 0
	})), sr = [
		9,
		13,
		27,
		32
	], cr = wn && "CompositionEvent" in window, lr = null;
	wn && "documentMode" in document && (lr = document.documentMode);
	var ur = wn && "TextEvent" in window && !lr, dr = wn && (!cr || lr && 8 < lr && 11 >= lr), fr = " ", pr = !1;
	function mr(e, t) {
		switch (e) {
			case "keyup": return sr.indexOf(t.keyCode) !== -1;
			case "keydown": return t.keyCode !== 229;
			case "keypress":
			case "mousedown":
			case "focusout": return !0;
			default: return !1;
		}
	}
	function hr(e) {
		return e = e.detail, typeof e == "object" && "data" in e ? e.data : null;
	}
	var gr = !1;
	function _r(e, t) {
		switch (e) {
			case "compositionend": return hr(t);
			case "keypress": return t.which === 32 ? (pr = !0, fr) : null;
			case "textInput": return e = t.data, e === fr && pr ? null : e;
			default: return null;
		}
	}
	function vr(e, t) {
		if (gr) return e === "compositionend" || !cr && mr(e, t) ? (e = An(), kn = On = Dn = null, gr = !1, e) : null;
		switch (e) {
			case "paste": return null;
			case "keypress":
				if (!(t.ctrlKey || t.altKey || t.metaKey) || t.ctrlKey && t.altKey) {
					if (t.char && 1 < t.char.length) return t.char;
					if (t.which) return String.fromCharCode(t.which);
				}
				return null;
			case "compositionend": return dr && t.locale !== "ko" ? null : t.data;
			default: return null;
		}
	}
	var yr = {
		color: !0,
		date: !0,
		datetime: !0,
		"datetime-local": !0,
		email: !0,
		month: !0,
		number: !0,
		password: !0,
		range: !0,
		search: !0,
		tel: !0,
		text: !0,
		time: !0,
		url: !0,
		week: !0
	};
	function br(e) {
		var t = e && e.nodeName && e.nodeName.toLowerCase();
		return t === "input" ? !!yr[e.type] : t === "textarea";
	}
	function xr(e, t, n, r) {
		vn ? yn ? yn.push(r) : yn = [r] : vn = r, t = Jf(t, "onChange"), 0 < t.length && (n = new In("onChange", "change", null, n, r), e.push({
			event: n,
			listeners: t
		}));
	}
	var Sr = null, Cr = null;
	function wr(e) {
		Vf(e, 0);
	}
	function Tr(e) {
		if (Zt(Mt(e))) return e;
	}
	function Er(e, t) {
		if (e === "change") return t;
	}
	var Dr = !1;
	if (wn) {
		var Or;
		if (wn) {
			var kr = "oninput" in document;
			if (!kr) {
				var Ar = document.createElement("div");
				Ar.setAttribute("oninput", "return;"), kr = typeof Ar.oninput == "function";
			}
			Or = kr;
		} else Or = !1;
		Dr = Or && (!document.documentMode || 9 < document.documentMode);
	}
	function jr() {
		Sr && (Sr.detachEvent("onpropertychange", Mr), Cr = Sr = null);
	}
	function Mr(e) {
		if (e.propertyName === "value" && Tr(Cr)) {
			var t = [];
			xr(t, Cr, e, _n(e)), Sn(wr, t);
		}
	}
	function Nr(e, t, n) {
		e === "focusin" ? (jr(), Sr = t, Cr = n, Sr.attachEvent("onpropertychange", Mr)) : e === "focusout" && jr();
	}
	function Pr(e) {
		if (e === "selectionchange" || e === "keyup" || e === "keydown") return Tr(Cr);
	}
	function Fr(e, t) {
		if (e === "click") return Tr(t);
	}
	function Ir(e, t) {
		if (e === "input" || e === "change") return Tr(t);
	}
	function Lr(e, t) {
		return e === t && (e !== 0 || 1 / e == 1 / t) || e !== e && t !== t;
	}
	var Rr = typeof Object.is == "function" ? Object.is : Lr;
	function zr(e, t) {
		if (Rr(e, t)) return !0;
		if (typeof e != "object" || !e || typeof t != "object" || !t) return !1;
		var n = Object.keys(e), r = Object.keys(t);
		if (n.length !== r.length) return !1;
		for (r = 0; r < n.length; r++) {
			var i = n[r];
			if (!Fe.call(t, i) || !Rr(e[i], t[i])) return !1;
		}
		return !0;
	}
	function Br(e) {
		if (e ||= typeof document < "u" ? document : void 0, e === void 0) return null;
		try {
			return e.activeElement || e.body;
		} catch {
			return e.body;
		}
	}
	function Vr(e) {
		for (; e && e.firstChild;) e = e.firstChild;
		return e;
	}
	function Hr(e, t) {
		var n = Vr(e);
		e = 0;
		for (var r; n;) {
			if (n.nodeType === 3) {
				if (r = e + n.textContent.length, e <= t && r >= t) return {
					node: n,
					offset: t - e
				};
				e = r;
			}
			e: {
				for (; n;) {
					if (n.nextSibling) {
						n = n.nextSibling;
						break e;
					}
					n = n.parentNode;
				}
				n = void 0;
			}
			n = Vr(n);
		}
	}
	function Ur(e, t) {
		return e && t ? e === t ? !0 : e && e.nodeType === 3 ? !1 : t && t.nodeType === 3 ? Ur(e, t.parentNode) : "contains" in e ? e.contains(t) : e.compareDocumentPosition ? !!(e.compareDocumentPosition(t) & 16) : !1 : !1;
	}
	function Wr(e) {
		e = e != null && e.ownerDocument != null && e.ownerDocument.defaultView != null ? e.ownerDocument.defaultView : window;
		for (var t = Br(e.document); t instanceof e.HTMLIFrameElement;) {
			try {
				var n = typeof t.contentWindow.location.href == "string";
			} catch {
				n = !1;
			}
			if (n) e = t.contentWindow;
			else break;
			t = Br(e.document);
		}
		return t;
	}
	function Gr(e) {
		var t = e && e.nodeName && e.nodeName.toLowerCase();
		return t && (t === "input" && (e.type === "text" || e.type === "search" || e.type === "tel" || e.type === "url" || e.type === "password") || t === "textarea" || e.contentEditable === "true");
	}
	var Kr = wn && "documentMode" in document && 11 >= document.documentMode, qr = null, Jr = null, Yr = null, Xr = !1;
	function Zr(e, t, n) {
		var r = n.window === n ? n.document : n.nodeType === 9 ? n : n.ownerDocument;
		Xr || qr == null || qr !== Br(r) || (r = qr, "selectionStart" in r && Gr(r) ? r = {
			start: r.selectionStart,
			end: r.selectionEnd
		} : (r = (r.ownerDocument && r.ownerDocument.defaultView || window).getSelection(), r = {
			anchorNode: r.anchorNode,
			anchorOffset: r.anchorOffset,
			focusNode: r.focusNode,
			focusOffset: r.focusOffset
		}), Yr && zr(Yr, r) || (Yr = r, r = Jf(Jr, "onSelect"), 0 < r.length && (t = new In("onSelect", "select", null, t, n), e.push({
			event: t,
			listeners: r
		}), t.target = qr)));
	}
	function Qr(e, t) {
		var n = {};
		return n[e.toLowerCase()] = t.toLowerCase(), n["Webkit" + e] = "webkit" + t, n["Moz" + e] = "moz" + t, n;
	}
	var $r = {
		animationend: Qr("Animation", "AnimationEnd"),
		animationiteration: Qr("Animation", "AnimationIteration"),
		animationstart: Qr("Animation", "AnimationStart"),
		transitionrun: Qr("Transition", "TransitionRun"),
		transitionstart: Qr("Transition", "TransitionStart"),
		transitioncancel: Qr("Transition", "TransitionCancel"),
		transitionend: Qr("Transition", "TransitionEnd")
	}, ei = {}, ti = {};
	wn && (ti = document.createElement("div").style, "AnimationEvent" in window || (delete $r.animationend.animation, delete $r.animationiteration.animation, delete $r.animationstart.animation), "TransitionEvent" in window || delete $r.transitionend.transition);
	function ni(e) {
		if (ei[e]) return ei[e];
		if (!$r[e]) return e;
		var t = $r[e], n;
		for (n in t) if (t.hasOwnProperty(n) && n in ti) return ei[e] = t[n];
		return e;
	}
	var ri = ni("animationend"), ii = ni("animationiteration"), ai = ni("animationstart"), oi = ni("transitionrun"), si = ni("transitionstart"), ci = ni("transitioncancel"), li = ni("transitionend"), ui = /* @__PURE__ */ new Map(), di = "abort auxClick beforeToggle cancel canPlay canPlayThrough click close contextMenu copy cut drag dragEnd dragEnter dragExit dragLeave dragOver dragStart drop durationChange emptied encrypted ended error fullscreenChange fullscreenError gotPointerCapture input invalid keyDown keyPress keyUp load loadedData loadedMetadata loadStart lostPointerCapture mouseDown mouseMove mouseOut mouseOver mouseUp paste pause play playing pointerCancel pointerDown pointerMove pointerOut pointerOver pointerUp progress rateChange reset resize seeked seeking stalled submit suspend timeUpdate touchCancel touchEnd touchStart volumeChange scroll toggle touchMove waiting wheel".split(" ");
	di.push("scrollEnd");
	function fi(e, t) {
		ui.set(e, t), Lt(t, [e]);
	}
	var pi = 0;
	function mi(e, t) {
		if (e.name != null && e.name !== "auto") return e.name;
		if (t.autoName !== null) return t.autoName;
		e = bd.identifierPrefix;
		var n = pi++;
		return e = "_" + e + "t_" + n.toString(32) + "_", t.autoName = e;
	}
	function hi(e) {
		if (e == null || typeof e == "string") return e;
		var t = null, n = Od;
		if (n !== null) for (var r = 0; r < n.length; r++) {
			var i = e[n[r]];
			if (i != null) {
				if (i === "none") return "none";
				t = t == null ? i : t + (" " + i);
			}
		}
		return t ?? e.default;
	}
	function gi(e, t) {
		return e = hi(e), t = hi(t), t == null ? e === "auto" ? null : e : t === "auto" ? null : t;
	}
	var _i = typeof reportError == "function" ? reportError : function(e) {
		if (typeof window == "object" && typeof window.ErrorEvent == "function") {
			var t = new window.ErrorEvent("error", {
				bubbles: !0,
				cancelable: !0,
				message: typeof e == "object" && e && typeof e.message == "string" ? String(e.message) : String(e),
				error: e
			});
			if (!window.dispatchEvent(t)) return;
		} else if (typeof process == "object" && typeof process.emit == "function") {
			process.emit("uncaughtException", e);
			return;
		}
		console.error(e);
	}, vi = [], yi = 0, bi = 0;
	function xi() {
		for (var e = yi, t = bi = yi = 0; t < e;) {
			var n = vi[t];
			vi[t++] = null;
			var r = vi[t];
			vi[t++] = null;
			var i = vi[t];
			vi[t++] = null;
			var a = vi[t];
			if (vi[t++] = null, r !== null && i !== null) {
				var o = r.pending;
				o === null ? i.next = i : (i.next = o.next, o.next = i), r.pending = i;
			}
			a !== 0 && Ti(n, i, a);
		}
	}
	function Si(e, t, n, r) {
		vi[yi++] = e, vi[yi++] = t, vi[yi++] = n, vi[yi++] = r, bi |= r, e.lanes |= r, e = e.alternate, e !== null && (e.lanes |= r);
	}
	function Ci(e, t, n, r) {
		return Si(e, t, n, r), Ei(e);
	}
	function wi(e, t) {
		return Si(e, null, null, t), Ei(e);
	}
	function Ti(e, t, n) {
		e.lanes |= n;
		var r = e.alternate;
		r !== null && (r.lanes |= n);
		for (var i = !1, a = e.return; a !== null;) a.childLanes |= n, r = a.alternate, r !== null && (r.childLanes |= n), a.tag === 22 && (e = a.stateNode, e === null || e._visibility & 1 || (i = !0)), e = a, a = a.return;
		return e.tag === 3 ? (a = e.stateNode, i && t !== null && (i = 31 - Ze(n), e = a.hiddenUpdates, r = e[i], r === null ? e[i] = [t] : r.push(t), t.lane = n | 536870912), a) : null;
	}
	function Ei(e) {
		if (50 < kd) throw kd = 0, Ad = null, Error(s(185));
		for (var t = e.return; t !== null;) e = t, t = e.return;
		return e.tag === 3 ? e.stateNode : null;
	}
	var Di = {};
	function Oi(e, t, n, r) {
		this.tag = e, this.key = n, this.sibling = this.child = this.return = this.stateNode = this.type = this.elementType = null, this.index = 0, this.refCleanup = this.ref = null, this.pendingProps = t, this.dependencies = this.memoizedState = this.updateQueue = this.memoizedProps = null, this.mode = r, this.subtreeFlags = this.flags = 0, this.deletions = null, this.childLanes = this.lanes = 0, this.alternate = null;
	}
	function ki(e, t, n, r) {
		return new Oi(e, t, n, r);
	}
	function Ai(e) {
		return e = e.prototype, !(!e || !e.isReactComponent);
	}
	function ji(e, t) {
		var n = e.alternate;
		return n === null ? (n = ki(e.tag, t, e.key, e.mode), n.elementType = e.elementType, n.type = e.type, n.stateNode = e.stateNode, n.alternate = e, e.alternate = n) : (n.pendingProps = t, n.type = e.type, n.flags = 0, n.subtreeFlags = 0, n.deletions = null), n.flags = e.flags & 0x47f00000, n.childLanes = e.childLanes, n.lanes = e.lanes, n.child = e.child, n.memoizedProps = e.memoizedProps, n.memoizedState = e.memoizedState, n.updateQueue = e.updateQueue, t = e.dependencies, n.dependencies = t === null ? null : {
			lanes: t.lanes,
			firstContext: t.firstContext
		}, n.sibling = e.sibling, n.index = e.index, n.ref = e.ref, n.refCleanup = e.refCleanup, n;
	}
	function Mi(e, t) {
		e.flags &= 0x47f00002;
		var n = e.alternate;
		return n === null ? (e.childLanes = 0, e.lanes = t, e.child = null, e.subtreeFlags = 0, e.memoizedProps = null, e.memoizedState = null, e.updateQueue = null, e.dependencies = null, e.stateNode = null) : (e.childLanes = n.childLanes, e.lanes = n.lanes, e.child = n.child, e.subtreeFlags = 0, e.deletions = null, e.memoizedProps = n.memoizedProps, e.memoizedState = n.memoizedState, e.updateQueue = n.updateQueue, e.type = n.type, t = n.dependencies, e.dependencies = t === null ? null : {
			lanes: t.lanes,
			firstContext: t.firstContext
		}), e;
	}
	function Ni(e, t, n, r, i, a) {
		var o = 0;
		if (r = e, typeof r == "function") Ai(r) && (o = 1);
		else if (typeof r == "string") o = qm(e, n, be.current) ? 26 : e === "html" || e === "head" || e === "body" ? 27 : 5;
		else e: switch (r) {
			case ce: return e = ki(31, n, t, i), e.elementType = ce, e.lanes = a, e;
			case E: return Pi(n.children, i, a, t);
			case ae:
				o = 8, i |= 24;
				break;
			case D: return e = ki(12, n, t, i | 2), e.elementType = D, e.lanes = a, e;
			case oe: return e = ki(13, n, t, i), e.elementType = oe, e.lanes = a, e;
			case j: return e = ki(19, n, t, i), e.elementType = j, e.lanes = a, e;
			case le:
			case N: return e = i | 32, e = ki(30, n, t, e), e.elementType = N, e.lanes = a, e.stateNode = {
				autoName: null,
				paired: null,
				clones: null,
				ref: null
			}, e;
			default:
				if (typeof r == "object" && r) switch (r.$$typeof) {
					case k:
						o = 10;
						break e;
					case O:
						o = 9;
						break e;
					case A:
						o = 11;
						break e;
					case M:
						o = 14;
						break e;
					case se:
						o = 16, r = null;
						break e;
				}
				o = 29, n = Error(s(130, e === null ? "null" : typeof e, "")), r = null;
		}
		return t = ki(o, n, t, i), t.elementType = e, t.type = r, t.lanes = a, t;
	}
	function Pi(e, t, n, r) {
		return e = ki(7, e, r, t), e.lanes = n, e;
	}
	function Fi(e, t, n) {
		return e = ki(6, e, null, t), e.lanes = n, e;
	}
	function Ii(e) {
		var t = ki(18, null, null, 0);
		return t.stateNode = e, t;
	}
	function Li(e, t, n) {
		return t = ki(4, e.children === null ? [] : e.children, e.key, t), t.lanes = n, t.stateNode = {
			containerInfo: e.containerInfo,
			pendingChildren: null,
			implementation: e.implementation
		}, t;
	}
	var Ri = /* @__PURE__ */ new WeakMap();
	function zi(e, t) {
		if (typeof e == "object" && e) {
			var n = Ri.get(e);
			return n === void 0 ? (t = {
				value: e,
				source: t,
				stack: Pe(t)
			}, Ri.set(e, t), t) : n;
		}
		return {
			value: e,
			source: t,
			stack: Pe(t)
		};
	}
	var Bi = [], Vi = 0, Hi = null, Ui = 0, Wi = [], Gi = 0, Ki = null, qi = 1, Ji = "";
	function Yi(e, t) {
		Bi[Vi++] = Ui, Bi[Vi++] = Hi, Hi = e, Ui = t;
	}
	function Xi(e, t, n) {
		Wi[Gi++] = qi, Wi[Gi++] = Ji, Wi[Gi++] = Ki, Ki = e;
		var r = qi;
		e = Ji;
		var i = 32 - Ze(r) - 1;
		r &= ~(1 << i), n += 1;
		var a = 32 - Ze(t) + i;
		if (30 < a) {
			var o = i - i % 5;
			a = (r & (1 << o) - 1).toString(32), r >>= o, i -= o, qi = 1 << 32 - Ze(t) + i | n << i | r, Ji = a + e;
		} else qi = 1 << a | n << i | r, Ji = e;
	}
	function Zi(e) {
		e.return !== null && (Yi(e, 1), Xi(e, 1, 0));
	}
	function Qi(e) {
		for (; e === Hi;) Hi = Bi[--Vi], Bi[Vi] = null, Ui = Bi[--Vi], Bi[Vi] = null;
		for (; e === Ki;) Ki = Wi[--Gi], Wi[Gi] = null, Ji = Wi[--Gi], Wi[Gi] = null, qi = Wi[--Gi], Wi[Gi] = null;
	}
	function $i(e, t) {
		Wi[Gi++] = qi, Wi[Gi++] = Ji, Wi[Gi++] = Ki, qi = t.id, Ji = t.overflow, Ki = e;
	}
	var ea = null, ta = null, U = !1, na = null, ra = !1, ia = Error(s(519));
	function aa(e) {
		throw da(zi(Error(s(418, 1 < arguments.length && arguments[1] !== void 0 && arguments[1] ? "text" : "HTML", "")), e)), ia;
	}
	function oa(e) {
		var t = e.stateNode, n = e.type, r = e.memoizedProps;
		switch (t[bt] = e, t[xt] = r, n) {
			case "dialog":
				Q("cancel", t), Q("close", t);
				break;
			case "iframe":
			case "object":
			case "embed":
				Q("load", t);
				break;
			case "video":
			case "audio":
				for (n = 0; n < zf.length; n++) Q(zf[n], t);
				break;
			case "source":
				Q("error", t);
				break;
			case "img":
			case "image":
			case "link":
				Q("error", t), Q("load", t);
				break;
			case "details":
				Q("toggle", t);
				break;
			case "input":
				Q("invalid", t), tn(t, r.value, r.defaultValue, r.checked, r.defaultChecked, r.type, r.name, !0);
				break;
			case "select":
				Q("invalid", t);
				break;
			case "textarea": Q("invalid", t), on(t, r.value, r.defaultValue, r.children);
		}
		n = r.children, typeof n != "string" && typeof n != "number" && typeof n != "bigint" || t.textContent === "" + n || !0 === r.suppressHydrationWarning || ep(t.textContent, n) ? (r.popover != null && (Q("beforetoggle", t), Q("toggle", t)), r.onScroll != null && Q("scroll", t), r.onScrollEnd != null && Q("scrollend", t), r.onClick != null && (t.onclick = hn), t = !0) : t = !1, t || aa(e, !0);
	}
	function sa(e) {
		for (ea = e.return; ea;) switch (ea.tag) {
			case 5:
			case 31:
			case 13:
				ra = !1;
				return;
			case 27:
			case 3:
				ra = !0;
				return;
			default: ea = ea.return;
		}
	}
	function ca(e) {
		if (e !== ea) return !1;
		if (!U) return sa(e), U = !0, !1;
		var t = e.tag, n;
		if ((n = t !== 3 && t !== 27) && ((n = t === 5) && (n = e.type, n = n === "form" || n === "button" || pp(e.type, e.memoizedProps)), n = !n), n && ta && aa(e), sa(e), t === 13) {
			if (e = e.memoizedState, e = e === null ? null : e.dehydrated, !e) throw Error(s(317));
			ta = dm(e);
		} else if (t === 31) {
			if (e = e.memoizedState, e = e === null ? null : e.dehydrated, !e) throw Error(s(317));
			ta = dm(e);
		} else t === 27 ? (t = ta, Sp(e.type) ? (e = um, um = null, ta = e) : ta = t) : ta = ea ? lm(e.stateNode.nextSibling) : null;
		return !0;
	}
	function la() {
		ta = ea = null, U = !1;
	}
	function ua() {
		var e = na;
		return e !== null && (fd === null ? fd = e : fd.push.apply(fd, e), na = null), e;
	}
	function da(e) {
		na === null ? na = [e] : na.push(e);
	}
	var fa = ve(null), pa = null, ma = null;
	function ha(e, t, n) {
		R(fa, t._currentValue), t._currentValue = n;
	}
	function ga(e) {
		e._currentValue = fa.current, ye(fa);
	}
	function _a(e, t, n) {
		for (; e !== null;) {
			var r = e.alternate;
			if ((e.childLanes & t) === t ? r !== null && (r.childLanes & t) !== t && (r.childLanes |= t) : (e.childLanes |= t, r !== null && (r.childLanes |= t)), e === n) break;
			e = e.return;
		}
	}
	function va(e, t, n, r) {
		var i = e.child;
		for (i !== null && (i.return = e); i !== null;) {
			var a = i.dependencies;
			if (a !== null) {
				var o = i.child;
				a = a.firstContext;
				e: for (; a !== null;) {
					var c = a;
					a = i;
					for (var l = 0; l < t.length; l++) if (c.context === t[l]) {
						a.lanes |= n, c = a.alternate, c !== null && (c.lanes |= n), _a(a.return, n, e), r || (o = null);
						break e;
					}
					a = c.next;
				}
			} else if (i.tag === 18) {
				if (o = i.return, o === null) throw Error(s(341));
				o.lanes |= n, a = o.alternate, a !== null && (a.lanes |= n), _a(o, n, e), o = null;
			} else i.tag === 13 && i.memoizedState !== null && i.memoizedState.dehydrated === null ? (i.lanes |= n, o = i.alternate, o !== null && (o.lanes |= n), _a(i.return, n, e), o = i.child, o = o === null ? null : o.sibling) : o = i.child;
			if (o !== null) o.return = i;
			else for (o = i; o !== null;) {
				if (o === e) {
					o = null;
					break;
				}
				if (i = o.sibling, i !== null) {
					i.return = o.return, o = i;
					break;
				}
				o = o.return;
			}
			i = o;
		}
	}
	function ya(e, t, n, r) {
		e = null;
		for (var i = t, a = !1; i !== null;) {
			if (!a) {
				if (i.flags & 524288) a = !0;
				else if (i.flags & 262144) break;
			}
			if (i.tag === 10) {
				var o = i.alternate;
				if (o === null) throw Error(s(387));
				if (o = o.memoizedProps, o !== null) {
					var c = i.type;
					Rr(i.pendingProps.value, o.value) || (e === null ? e = [c] : e.push(c));
				}
			} else if (i === Ce.current) {
				if (o = i.alternate, o === null) throw Error(s(387));
				o.memoizedState.memoizedState !== i.memoizedState.memoizedState && (e === null ? e = [sh] : e.push(sh));
			}
			i = i.return;
		}
		return e !== null && va(t, e, n, r), t.flags |= 262144, e !== null;
	}
	function ba(e) {
		for (e = e.firstContext; e !== null;) {
			if (!Rr(e.context._currentValue, e.memoizedValue)) return !0;
			e = e.next;
		}
		return !1;
	}
	function xa(e) {
		pa = e, ma = null, e = e.dependencies, e !== null && (e.firstContext = null);
	}
	function Sa(e) {
		return wa(pa, e);
	}
	function Ca(e, t) {
		return pa === null && xa(e), wa(e, t);
	}
	function wa(e, t) {
		var n = t._currentValue;
		if (t = {
			context: t,
			memoizedValue: n,
			next: null
		}, ma === null) {
			if (e === null) throw Error(s(308));
			ma = t, e.dependencies = {
				lanes: 0,
				firstContext: t
			}, e.flags |= 524288;
		} else ma = ma.next = t;
		return n;
	}
	var Ta = typeof AbortController < "u" ? AbortController : function() {
		var e = [], t = this.signal = {
			aborted: !1,
			addEventListener: function(t, n) {
				e.push(n);
			}
		};
		this.abort = function() {
			t.aborted = !0, e.forEach(function(e) {
				return e();
			});
		};
	}, Ea = t.unstable_scheduleCallback, Da = t.unstable_NormalPriority, Oa = {
		$$typeof: k,
		Consumer: null,
		Provider: null,
		_currentValue: null,
		_currentValue2: null,
		_threadCount: 0
	};
	function ka() {
		return {
			controller: new Ta(),
			data: /* @__PURE__ */ new Map(),
			refCount: 0
		};
	}
	function Aa(e) {
		e.refCount--, e.refCount === 0 && Ea(Da, function() {
			e.controller.abort();
		});
	}
	function ja(e, t) {
		if (e.pendingLanes & 4194048) {
			var n = e.transitionTypes;
			for (n === null && (n = e.transitionTypes = []), e = 0; e < t.length; e++) {
				var r = t[e];
				n.indexOf(r) === -1 && n.push(r);
			}
		}
	}
	var Ma = null;
	function Na(e) {
		var t = e.transitionTypes;
		return e.transitionTypes = null, t;
	}
	var Pa = null, Fa = 0, Ia = 0, La = null;
	function Ra(e, t) {
		if (Pa === null) {
			var n = Pa = [];
			Fa = 0, Ia = Pf(), La = {
				status: "pending",
				value: void 0,
				then: function(e) {
					n.push(e);
				}
			};
		}
		return Fa++, t.then(za, za), t;
	}
	function za() {
		if (--Fa === 0 && (Ma = null, Pa !== null)) {
			La !== null && (La.status = "fulfilled");
			var e = Pa;
			Pa = null, Ia = 0, La = null;
			for (var t = 0; t < e.length; t++) (0, e[t])();
		}
	}
	function Ba(e, t) {
		var n = [], r = {
			status: "pending",
			value: null,
			reason: null,
			then: function(e) {
				n.push(e);
			}
		};
		return e.then(function() {
			r.status = "fulfilled", r.value = t;
			for (var e = 0; e < n.length; e++) (0, n[e])(t);
		}, function(e) {
			for (r.status = "rejected", r.reason = e, e = 0; e < n.length; e++) (0, n[e])(void 0);
		}), r;
	}
	var Va = I.S;
	I.S = function(e, t) {
		if (hd = Be(), typeof t == "object" && t && typeof t.then == "function" && Ra(e, t), Ma !== null) for (var n = bf; n !== null;) ja(n, Ma), n = n.next;
		if (n = e.types, n !== null) {
			for (var r = bf; r !== null;) ja(r, n), r = r.next;
			if (Ia !== 0) {
				r = Ma, r === null && (r = Ma = []);
				for (var i = 0; i < n.length; i++) {
					var a = n[i];
					r.indexOf(a) === -1 && r.push(a);
				}
			}
		}
		Va !== null && Va(e, t);
	};
	var Ha = ve(null);
	function Ua() {
		var e = Ha.current;
		return e === null ? $u.pooledCache : e;
	}
	function Wa(e, t) {
		t === null ? R(Ha, Ha.current) : R(Ha, t.pool);
	}
	function Ga() {
		var e = Ua();
		return e === null ? null : {
			parent: Oa._currentValue,
			pool: e
		};
	}
	var Ka = Error(s(460)), qa = Error(s(474)), Ja = Error(s(542)), Ya = { then: function() {} };
	function Xa(e) {
		return e = e.status, e === "fulfilled" || e === "rejected";
	}
	function Za(e, t, n) {
		switch (n = e[n], n === void 0 ? e.push(t) : n !== t && (t.then(hn, hn), t = n), t.status) {
			case "fulfilled": return t.value;
			case "rejected": throw e = t.reason, to(e), e === void 0 && !("reason" in t) ? Error(s(600)) : e;
			default:
				if (typeof t.status == "string") t.then(hn, hn);
				else {
					if (e = $u, e !== null && 100 < e.shellSuspendCounter) throw Error(s(482));
					e = t, e.status = "pending", e.then(function(e) {
						if (t.status === "pending") {
							var n = t;
							n.status = "fulfilled", n.value = e;
						}
					}, function(e) {
						if (t.status === "pending") {
							var n = t;
							n.status = "rejected", n.reason = e;
						}
					});
				}
				switch (t.status) {
					case "fulfilled": return t.value;
					case "rejected": throw e = t.reason, to(e), e;
				}
				throw $a = t, Ka;
		}
	}
	function Qa(e) {
		try {
			return (0, e._init)(e._payload);
		} catch (e) {
			throw typeof e == "object" && e && typeof e.then == "function" ? ($a = e, Ka) : e;
		}
	}
	var $a = null;
	function eo() {
		if ($a === null) throw Error(s(459));
		var e = $a;
		return $a = null, e;
	}
	function to(e) {
		if (e === Ka || e === Ja) throw Error(s(483));
	}
	var no = null, ro = 0;
	function io(e) {
		var t = ro;
		return ro += 1, no === null && (no = []), Za(no, e, t);
	}
	function ao(e, t) {
		t = t.props.ref, e.ref = t === void 0 ? null : t;
	}
	function oo(e, t) {
		throw t.$$typeof === re ? Error(s(525)) : (e = Object.prototype.toString.call(t), Error(s(31, e === "[object Object]" ? "object with keys {" + Object.keys(t).join(", ") + "}" : e)));
	}
	function so(e) {
		function t(t, n) {
			if (e) {
				var r = t.deletions;
				r === null ? (t.deletions = [n], t.flags |= 16) : r.push(n);
			}
		}
		function n(n, r) {
			if (!e) return null;
			for (; r !== null;) t(n, r), r = r.sibling;
			return null;
		}
		function r(e) {
			for (var t = /* @__PURE__ */ new Map(); e !== null;) e.key === null ? t.set(e.index, e) : t.set(e.key, e), e = e.sibling;
			return t;
		}
		function i(e, t) {
			return e = ji(e, t), e.index = 0, e.sibling = null, e;
		}
		function a(t, n, r) {
			return t.index = r, e ? (r = t.alternate, r === null ? (t.flags |= 0x8000002, n) : (r = r.index, r < n ? (t.flags |= 2, n) : r)) : (t.flags |= 1048576, n);
		}
		function o(t) {
			return e && t.alternate === null && (t.flags |= 0x8000002), t;
		}
		function c(e, t, n, r) {
			return t === null || t.tag !== 6 ? (t = Fi(n, e.mode, r), t.return = e, t) : (t = i(t, n), t.return = e, t);
		}
		function l(e, t, n, r) {
			var a = n.type;
			return a === E ? (e = d(e, t, n.props.children, r, n.key), ao(e, n), e) : t !== null && (t.elementType === a || typeof a == "object" && a && a.$$typeof === se && Qa(a) === t.type) ? (t = i(t, n.props), ao(t, n), t.return = e, t) : (t = Ni(n.type, n.key, n.props, null, e.mode, r), ao(t, n), t.return = e, t);
		}
		function u(e, t, n, r) {
			return t === null || t.tag !== 4 || t.stateNode.containerInfo !== n.containerInfo || t.stateNode.implementation !== n.implementation ? (t = Li(n, e.mode, r), t.return = e, t) : (t = i(t, n.children || []), t.return = e, t);
		}
		function d(e, t, n, r, a) {
			return t === null || t.tag !== 7 ? (t = Pi(n, e.mode, r, a), t.return = e, t) : (t = i(t, n), t.return = e, t);
		}
		function f(e, t, n) {
			if (typeof t == "string" && t !== "" || typeof t == "number" || typeof t == "bigint") return t = Fi("" + t, e.mode, n), t.return = e, t;
			if (typeof t == "object" && t) {
				switch (t.$$typeof) {
					case ie: return n = Ni(t.type, t.key, t.props, null, e.mode, n), ao(n, t), n.return = e, n;
					case T: return t = Li(t, e.mode, n), t.return = e, t;
					case se: return t = Qa(t), f(e, t, n);
				}
				if (F(t) || fe(t)) return t = Pi(t, e.mode, n, null), t.return = e, t;
				if (typeof t.then == "function") return f(e, io(t), n);
				if (t.$$typeof === k) return f(e, Ca(e, t), n);
				oo(e, t);
			}
			return null;
		}
		function p(e, t, n, r) {
			var i = t === null ? null : t.key;
			if (typeof n == "string" && n !== "" || typeof n == "number" || typeof n == "bigint") return i === null ? c(e, t, "" + n, r) : null;
			if (typeof n == "object" && n) {
				switch (n.$$typeof) {
					case ie: return n.key === i ? l(e, t, n, r) : null;
					case T: return n.key === i ? u(e, t, n, r) : null;
					case se: return n = Qa(n), p(e, t, n, r);
				}
				if (F(n) || fe(n)) return i === null ? d(e, t, n, r, null) : null;
				if (typeof n.then == "function") return p(e, t, io(n), r);
				if (n.$$typeof === k) return p(e, t, Ca(e, n), r);
				oo(e, n);
			}
			return null;
		}
		function m(e, t, n, r, i) {
			if (typeof r == "string" && r !== "" || typeof r == "number" || typeof r == "bigint") return e = e.get(n) || null, c(t, e, "" + r, i);
			if (typeof r == "object" && r) {
				switch (r.$$typeof) {
					case ie: return e = e.get(r.key === null ? n : r.key) || null, l(t, e, r, i);
					case T: return e = e.get(r.key === null ? n : r.key) || null, u(t, e, r, i);
					case se: return r = Qa(r), m(e, t, n, r, i);
				}
				if (F(r) || fe(r)) return e = e.get(n) || null, d(t, e, r, i, null);
				if (typeof r.then == "function") return m(e, t, n, io(r), i);
				if (r.$$typeof === k) return m(e, t, n, Ca(t, r), i);
				oo(t, r);
			}
			return null;
		}
		function h(i, o, s, c) {
			for (var l = null, u = null, d = o, h = o = 0, g = null; d !== null && h < s.length; h++) {
				d.index > h ? (g = d, d = null) : g = d.sibling;
				var _ = p(i, d, s[h], c);
				if (_ === null) {
					d === null && (d = g);
					break;
				}
				e && d && _.alternate === null && t(i, d), o = a(_, o, h), u === null ? l = _ : u.sibling = _, u = _, d = g;
			}
			if (h === s.length) return n(i, d), U && Yi(i, h), l;
			if (d === null) {
				for (; h < s.length; h++) d = f(i, s[h], c), d !== null && (o = a(d, o, h), u === null ? l = d : u.sibling = d, u = d);
				return U && Yi(i, h), l;
			}
			for (d = r(d); h < s.length; h++) g = m(d, i, h, s[h], c), g !== null && (e && (_ = g.alternate, _ !== null && d.delete(_.key === null ? h : _.key)), o = a(g, o, h), u === null ? l = g : u.sibling = g, u = g);
			return e && d.forEach(function(e) {
				return t(i, e);
			}), U && Yi(i, h), l;
		}
		function g(i, o, c, l) {
			if (c == null) throw Error(s(151));
			for (var u = null, d = null, h = o, g = o = 0, _ = null, v = c.next(); h !== null && !v.done; g++, v = c.next()) {
				h.index > g ? (_ = h, h = null) : _ = h.sibling;
				var y = p(i, h, v.value, l);
				if (y === null) {
					h === null && (h = _);
					break;
				}
				e && h && y.alternate === null && t(i, h), o = a(y, o, g), d === null ? u = y : d.sibling = y, d = y, h = _;
			}
			if (v.done) return n(i, h), U && Yi(i, g), u;
			if (h === null) {
				for (; !v.done; g++, v = c.next()) v = f(i, v.value, l), v !== null && (o = a(v, o, g), d === null ? u = v : d.sibling = v, d = v);
				return U && Yi(i, g), u;
			}
			for (h = r(h); !v.done; g++, v = c.next()) v = m(h, i, g, v.value, l), v !== null && (e && (_ = v.alternate, _ !== null && h.delete(_.key === null ? g : _.key)), o = a(v, o, g), d === null ? u = v : d.sibling = v, d = v);
			return e && h.forEach(function(e) {
				return t(i, e);
			}), U && Yi(i, g), u;
		}
		function _(e, r, a, c) {
			if (typeof a == "object" && a && a.type === E && a.key === null && a.props.ref === void 0 && (a = a.props.children), typeof a == "object" && a) {
				switch (a.$$typeof) {
					case ie:
						e: {
							for (var l = a.key; r !== null;) {
								if (r.key === l) {
									if (l = a.type, l === E) {
										if (r.tag === 7) {
											n(e, r.sibling), c = i(r, a.props.children), ao(c, a), c.return = e, e = c;
											break e;
										}
									} else if (r.elementType === l || typeof l == "object" && l && l.$$typeof === se && Qa(l) === r.type) {
										n(e, r.sibling), c = i(r, a.props), ao(c, a), c.return = e, e = c;
										break e;
									}
									n(e, r);
									break;
								}
								t(e, r), r = r.sibling;
							}
							a.type === E ? (c = Pi(a.props.children, e.mode, c, a.key), ao(c, a), c.return = e, e = c) : (c = Ni(a.type, a.key, a.props, null, e.mode, c), ao(c, a), c.return = e, e = c);
						}
						return o(e);
					case T:
						e: {
							for (l = a.key; r !== null;) {
								if (r.key === l) {
									if (r.tag === 4 && r.stateNode.containerInfo === a.containerInfo && r.stateNode.implementation === a.implementation) {
										n(e, r.sibling), c = i(r, a.children || []), c.return = e, e = c;
										break e;
									}
									n(e, r);
									break;
								}
								t(e, r), r = r.sibling;
							}
							c = Li(a, e.mode, c), c.return = e, e = c;
						}
						return o(e);
					case se: return a = Qa(a), _(e, r, a, c);
				}
				if (F(a)) return h(e, r, a, c);
				if (fe(a)) {
					if (l = fe(a), typeof l != "function") throw Error(s(150));
					return a = l.call(a), g(e, r, a, c);
				}
				if (typeof a.then == "function") return _(e, r, io(a), c);
				if (a.$$typeof === k) return _(e, r, Ca(e, a), c);
				oo(e, a);
			}
			return typeof a == "string" && a !== "" || typeof a == "number" || typeof a == "bigint" ? (a = "" + a, r !== null && r.tag === 6 ? (n(e, r.sibling), c = i(r, a), c.return = e, e = c) : (n(e, r), c = Fi(a, e.mode, c), c.return = e, e = c), o(e)) : n(e, r);
		}
		return function(e, t, n, r) {
			try {
				ro = 0;
				var i = _(e, t, n, r);
				return no = null, i;
			} catch (t) {
				if (t === Ka || t === Ja) throw t;
				var a = ki(29, t, null, e.mode);
				return a.lanes = r, a.return = e, a;
			}
		};
	}
	var co = so(!0), lo = so(!1), uo = !1;
	function fo(e) {
		e.updateQueue = {
			baseState: e.memoizedState,
			firstBaseUpdate: null,
			lastBaseUpdate: null,
			shared: {
				pending: null,
				lanes: 0,
				hiddenCallbacks: null
			},
			callbacks: null
		};
	}
	function po(e, t) {
		e = e.updateQueue, t.updateQueue === e && (t.updateQueue = {
			baseState: e.baseState,
			firstBaseUpdate: e.firstBaseUpdate,
			lastBaseUpdate: e.lastBaseUpdate,
			shared: e.shared,
			callbacks: null
		});
	}
	function mo(e) {
		return {
			lane: e,
			tag: 0,
			payload: null,
			callback: null,
			next: null
		};
	}
	function ho(e, t, n) {
		var r = e.updateQueue;
		if (r === null) return null;
		if (r = r.shared, q & 2) {
			var i = r.pending;
			return i === null ? t.next = t : (t.next = i.next, i.next = t), r.pending = t, t = Ei(e), Ti(e, null, n), t;
		}
		return Si(e, r, t, n), Ei(e);
	}
	function go(e, t, n) {
		if (t = t.updateQueue, t !== null && (t = t.shared, n & 4194048)) {
			var r = t.lanes;
			r &= e.pendingLanes, n |= r, t.lanes = n, pt(e, n);
		}
	}
	function _o(e, t) {
		var n = e.updateQueue, r = e.alternate;
		if (r !== null && (r = r.updateQueue, n === r)) {
			var i = null, a = null;
			if (n = n.firstBaseUpdate, n !== null) {
				do {
					var o = {
						lane: n.lane,
						tag: n.tag,
						payload: n.payload,
						callback: null,
						next: null
					};
					a === null ? i = a = o : a = a.next = o, n = n.next;
				} while (n !== null);
				a === null ? i = a = t : a = a.next = t;
			} else i = a = t;
			n = {
				baseState: r.baseState,
				firstBaseUpdate: i,
				lastBaseUpdate: a,
				shared: r.shared,
				callbacks: r.callbacks
			}, e.updateQueue = n;
		} else e = n.lastBaseUpdate, e === null ? n.firstBaseUpdate = t : e.next = t, n.lastBaseUpdate = t;
	}
	var vo = !1;
	function yo() {
		if (vo) {
			var e = La;
			if (e !== null) throw e;
		}
	}
	function bo(e, t, n, r) {
		vo = !1;
		var i = e.updateQueue;
		uo = !1;
		var a = i.firstBaseUpdate, o = i.lastBaseUpdate, s = i.shared.pending;
		if (s !== null) {
			i.shared.pending = null;
			var c = s, l = c.next;
			c.next = null, o === null ? a = l : o.next = l, o = c;
			var u = e.alternate;
			u !== null && (u = u.updateQueue, s = u.lastBaseUpdate, s !== o && (s === null ? u.firstBaseUpdate = l : s.next = l, u.lastBaseUpdate = c));
		}
		if (a !== null) {
			var d = i.baseState;
			o = 0, u = l = c = null, s = a;
			do {
				var f = s.lane & -536870913, p = f !== s.lane;
				if (p ? (Y & f) === f : (r & f) === f) {
					f !== 0 && f === Ia && (vo = !0), u !== null && (u = u.next = {
						lane: 0,
						tag: s.tag,
						payload: s.payload,
						callback: null,
						next: null
					});
					e: {
						var m = e, h = s;
						f = t;
						var g = n;
						switch (h.tag) {
							case 1:
								if (m = h.payload, typeof m == "function") {
									d = m.call(g, d, f);
									break e;
								}
								d = m;
								break e;
							case 3: m.flags = m.flags & -65537 | 128;
							case 0:
								if (m = h.payload, f = typeof m == "function" ? m.call(g, d, f) : m, f == null) break e;
								d = w({}, d, f);
								break e;
							case 2: uo = !0;
						}
					}
					f = s.callback, f !== null && (e.flags |= 64, p && (e.flags |= 8192), p = i.callbacks, p === null ? i.callbacks = [f] : p.push(f));
				} else p = {
					lane: f,
					tag: s.tag,
					payload: s.payload,
					callback: s.callback,
					next: null
				}, u === null ? (l = u = p, c = d) : u = u.next = p, o |= f;
				if (s = s.next, s === null) {
					if (s = i.shared.pending, s === null) break;
					p = s, s = p.next, p.next = null, i.lastBaseUpdate = p, i.shared.pending = null;
				}
			} while (1);
			u === null && (c = d), i.baseState = c, i.firstBaseUpdate = l, i.lastBaseUpdate = u, a === null && (i.shared.lanes = 0), od |= o, e.lanes = o, e.memoizedState = d;
		}
	}
	function xo(e, t) {
		if (typeof e != "function") throw Error(s(191, e));
		e.call(t);
	}
	function So(e, t) {
		var n = e.callbacks;
		if (n !== null) for (e.callbacks = null, e = 0; e < n.length; e++) xo(n[e], t);
	}
	var Co = ve(null), wo = ve(0);
	function To(e, t) {
		e = id, R(wo, e), R(Co, t), id = e | t.baseLanes;
	}
	function Eo() {
		R(wo, id), R(Co, Co.current);
	}
	function Do() {
		id = wo.current, ye(Co), ye(wo);
	}
	var Oo = ve(null), ko = null;
	function Ao(e) {
		var t = e.alternate;
		R(Fo, Fo.current & 1), R(Oo, e), ko === null && (t === null || Co.current !== null || t.memoizedState !== null) && (ko = e);
	}
	function jo(e) {
		R(Fo, Fo.current), R(Oo, e), ko === null && (ko = e);
	}
	function Mo(e) {
		e.tag === 22 ? (R(Fo, Fo.current), R(Oo, e), ko === null && (ko = e)) : No();
	}
	function No() {
		R(Fo, Fo.current), R(Oo, Oo.current);
	}
	function Po(e) {
		ye(Oo), ko === e && (ko = null), ye(Fo);
	}
	var Fo = ve(0);
	function Io(e, t) {
		R(Oo, Oo.current), R(Fo, t);
	}
	function Lo(e) {
		ye(Fo), ye(Oo), ko === e && (ko = null);
	}
	function Ro(e) {
		for (var t = e; t !== null;) {
			if (t.tag === 13) {
				var n = t.memoizedState;
				if (n !== null && (n = n.dehydrated, n === null || om(n) || sm(n))) return t;
			} else if (t.tag === 19 && t.memoizedProps.revealOrder !== "independent") {
				if (t.flags & 128) return t;
			} else if (t.child !== null) {
				t.child.return = t, t = t.child;
				continue;
			}
			if (t === e) break;
			for (; t.sibling === null;) {
				if (t.return === null || t.return === e) return null;
				t = t.return;
			}
			t.sibling.return = t.return, t = t.sibling;
		}
		return null;
	}
	var zo = 0, W = null, G = null, Bo = null, Vo = !1, Ho = !1, Uo = !1, Wo = 0, Go = 0, Ko = null, qo = 0;
	function Jo() {
		throw Error(s(321));
	}
	function Yo(e, t) {
		if (t === null) return !1;
		for (var n = 0; n < t.length && n < e.length; n++) if (!Rr(e[n], t[n])) return !1;
		return !0;
	}
	function Xo(e, t, n, r, i, a) {
		return zo = a, W = t, t.memoizedState = null, t.updateQueue = null, t.lanes = 0, I.H = e === null || e.memoizedState === null ? pc : mc, Uo = !1, a = n(r, i), Uo = !1, Ho && (a = Qo(t, n, r, i)), Zo(e), a;
	}
	function Zo(e) {
		I.H = fc;
		var t = G !== null && G.next !== null;
		if (zo = 0, Bo = G = W = null, Vo = !1, Go = 0, Ko = null, t) throw Error(s(300));
		e === null || jc || (e = e.dependencies, e !== null && ba(e) && (jc = !0));
	}
	function Qo(e, t, n, r) {
		W = e;
		var i = 0;
		do {
			if (Ho && (Ko = null), Go = 0, Ho = !1, 25 <= i) throw Error(s(301));
			if (i += 1, Bo = G = null, e.updateQueue != null) {
				var a = e.updateQueue;
				a.lastEffect = null, a.events = null, a.stores = null, a.memoCache != null && (a.memoCache.index = 0);
			}
			I.H = hc, a = t(n, r);
		} while (Ho);
		return a;
	}
	function $o() {
		var e = I.H, t = e.useState()[0];
		return t = typeof t.then == "function" ? os(t) : t, e = e.useState()[0], (G === null ? null : G.memoizedState) !== e && (W.flags |= 1024), t;
	}
	function es() {
		var e = Wo !== 0;
		return Wo = 0, e;
	}
	function ts(e, t, n) {
		t.updateQueue = e.updateQueue, t.flags &= -2053, e.lanes &= ~n;
	}
	function ns(e) {
		if (Vo) {
			for (e = e.memoizedState; e !== null;) {
				var t = e.queue;
				t !== null && (t.pending = null), e = e.next;
			}
			Vo = !1;
		}
		zo = 0, Bo = G = W = null, Ho = !1, Go = Wo = 0, Ko = null;
	}
	function rs() {
		var e = {
			memoizedState: null,
			baseState: null,
			baseQueue: null,
			queue: null,
			next: null
		};
		return Bo === null ? W.memoizedState = Bo = e : Bo = Bo.next = e, Bo;
	}
	function is() {
		if (G === null) {
			var e = W.alternate;
			e = e === null ? null : e.memoizedState;
		} else e = G.next;
		var t = Bo === null ? W.memoizedState : Bo.next;
		if (t !== null) Bo = t, G = e;
		else {
			if (e === null) throw W.alternate === null ? Error(s(467)) : Error(s(310));
			G = e, e = {
				memoizedState: G.memoizedState,
				baseState: G.baseState,
				baseQueue: G.baseQueue,
				queue: G.queue,
				next: null
			}, Bo === null ? W.memoizedState = Bo = e : Bo = Bo.next = e;
		}
		return Bo;
	}
	function as() {
		return {
			lastEffect: null,
			events: null,
			stores: null,
			memoCache: null
		};
	}
	function os(e) {
		var t = Go;
		return Go += 1, Ko === null && (Ko = []), e = Za(Ko, e, t), t = W, (Bo === null ? t.memoizedState : Bo.next) === null && (t = t.alternate, I.H = t === null || t.memoizedState === null ? pc : mc), e;
	}
	function ss(e) {
		if (typeof e == "object" && e) {
			if (typeof e.then == "function") return os(e);
			if (e.$$typeof === de) return;
			if (e.$$typeof === k) return Sa(e);
		}
		throw Error(s(438, String(e)));
	}
	function cs(e) {
		var t = null, n = W.updateQueue;
		if (n !== null && (t = n.memoCache), t == null) {
			var r = W.alternate;
			r !== null && (r = r.updateQueue, r !== null && (r = r.memoCache, r != null && (t = {
				data: r.data.map(function(e) {
					return e.slice();
				}),
				index: 0
			})));
		}
		if (t ??= {
			data: [],
			index: 0
		}, n === null && (n = as(), W.updateQueue = n), n.memoCache = t, n = t.data[t.index], n === void 0) for (n = t.data[t.index] = Array(e), r = 0; r < e; r++) n[r] = ue;
		return t.index++, n;
	}
	function ls(e, t) {
		return typeof t == "function" ? t(e) : t;
	}
	function us(e) {
		return ds(is(), G, e);
	}
	function ds(e, t, n) {
		var r = e.queue;
		if (r === null) throw Error(s(311));
		r.lastRenderedReducer = n;
		var i = e.baseQueue, a = r.pending;
		if (a !== null) {
			if (i !== null) {
				var o = i.next;
				i.next = a.next, a.next = o;
			}
			t.baseQueue = i = a, r.pending = null;
		}
		if (a = e.baseState, i === null) e.memoizedState = a;
		else {
			t = i.next;
			var c = o = null, l = null, u = t, d = !1;
			do {
				var f = u.lane & -536870913;
				if (f === u.lane ? (zo & f) === f : (Y & f) === f) {
					var p = u.revertLane;
					if (p === 0) l !== null && (l = l.next = {
						lane: 0,
						revertLane: 0,
						gesture: null,
						action: u.action,
						hasEagerState: u.hasEagerState,
						eagerState: u.eagerState,
						next: null
					}), f === Ia && (d = !0);
					else if ((zo & p) === p) {
						u = u.next, p === Ia && (d = !0);
						continue;
					} else f = {
						lane: 0,
						revertLane: u.revertLane,
						gesture: null,
						action: u.action,
						hasEagerState: u.hasEagerState,
						eagerState: u.eagerState,
						next: null
					}, l === null ? (c = l = f, o = a) : l = l.next = f, W.lanes |= p, od |= p;
					f = u.action, Uo && n(a, f), a = u.hasEagerState ? u.eagerState : n(a, f);
				} else p = {
					lane: f,
					revertLane: u.revertLane,
					gesture: u.gesture,
					action: u.action,
					hasEagerState: u.hasEagerState,
					eagerState: u.eagerState,
					next: null
				}, l === null ? (c = l = p, o = a) : l = l.next = p, W.lanes |= f, od |= f;
				u = u.next;
			} while (u !== null && u !== t);
			if (l === null ? o = a : l.next = c, !Rr(a, e.memoizedState) && (jc = !0, d && (n = La, n !== null))) throw n;
			e.memoizedState = a, e.baseState = o, e.baseQueue = l, r.lastRenderedState = a;
		}
		return i === null && (r.lanes = 0), [e.memoizedState, r.dispatch];
	}
	function fs(e) {
		var t = is(), n = t.queue;
		if (n === null) throw Error(s(311));
		n.lastRenderedReducer = e;
		var r = n.dispatch, i = n.pending, a = t.memoizedState;
		if (i !== null) {
			n.pending = null;
			var o = i = i.next;
			do
				a = e(a, o.action), o = o.next;
			while (o !== i);
			Rr(a, t.memoizedState) || (jc = !0), t.memoizedState = a, t.baseQueue === null && (t.baseState = a), n.lastRenderedState = a;
		}
		return [a, r];
	}
	function ps(e, t, n) {
		var r = W, i = is(), a = U;
		if (a) {
			if (n === void 0) throw Error(s(407));
			n = n();
		} else n = t();
		var o = !Rr((G || i).memoizedState, n);
		if (o && (i.memoizedState = n, jc = !0), i = i.queue, Rs(gs.bind(null, r, i, e), [e]), e = i.getSnapshot !== t || o || Bo !== null && !!(Bo.memoizedState.tag & 1), Ns(e ? 9 : 8, { destroy: void 0 }, hs.bind(null, r, i, n, t), null), e) {
			if (r.flags |= 2048, $u === null) throw Error(s(349));
			a || zo & 127 || ms(r, t, n);
		}
		return n;
	}
	function ms(e, t, n) {
		e.flags |= 16384, e = {
			getSnapshot: t,
			value: n
		}, t = W.updateQueue, t === null ? (t = as(), W.updateQueue = t, t.stores = [e]) : (n = t.stores, n === null ? t.stores = [e] : n.push(e));
	}
	function hs(e, t, n, r) {
		t.value = n, t.getSnapshot = r, _s(t) && vs(e);
	}
	function gs(e, t, n) {
		return n(function() {
			_s(t) && vs(e);
		});
	}
	function _s(e) {
		var t = e.getSnapshot;
		e = e.value;
		try {
			var n = t();
			return !Rr(e, n);
		} catch {
			return !0;
		}
	}
	function vs(e) {
		var t = wi(e, 2);
		t !== null && Pd(t, e, 2);
	}
	function ys(e) {
		var t = rs();
		if (typeof e == "function") {
			var n = e;
			if (e = n(), Uo) {
				Xe(!0);
				try {
					n();
				} finally {
					Xe(!1);
				}
			}
		}
		return t.memoizedState = t.baseState = e, t.queue = {
			pending: null,
			lanes: 0,
			dispatch: null,
			lastRenderedReducer: ls,
			lastRenderedState: e
		}, t;
	}
	function bs(e, t, n, r) {
		return e.baseState = n, ds(e, G, typeof r == "function" ? r : ls);
	}
	function xs(e, t, n, r, i) {
		if (lc(e)) throw Error(s(485));
		if (e = t.action, e !== null) {
			var a = {
				payload: i,
				action: e,
				next: null,
				isTransition: !0,
				status: "pending",
				value: null,
				reason: null,
				listeners: [],
				then: function(e) {
					a.listeners.push(e);
				}
			};
			I.T === null ? a.isTransition = !1 : n(!0), r(a), n = t.pending, n === null ? (a.next = t.pending = a, Ss(t, a)) : (a.next = n.next, t.pending = n.next = a);
		}
	}
	function Ss(e, t) {
		var n = t.action, r = t.payload, i = e.state;
		if (t.isTransition) {
			var a = I.T, o = {};
			o.types = a === null ? null : a.types, I.T = o;
			try {
				var s = n(i, r), c = I.S;
				c !== null && c(o, s), Cs(e, t, s);
			} catch (n) {
				Ts(e, t, n);
			} finally {
				a !== null && o.types !== null && (a.types = o.types), I.T = a;
			}
		} else try {
			a = n(i, r), Cs(e, t, a);
		} catch (n) {
			Ts(e, t, n);
		}
	}
	function Cs(e, t, n) {
		typeof n == "object" && n && typeof n.then == "function" ? n.then(function(n) {
			ws(e, t, n);
		}, function(n) {
			return Ts(e, t, n);
		}) : ws(e, t, n);
	}
	function ws(e, t, n) {
		t.status = "fulfilled", t.value = n, Es(t), e.state = n, t = e.pending, t !== null && (n = t.next, n === t ? e.pending = null : (n = n.next, t.next = n, Ss(e, n)));
	}
	function Ts(e, t, n) {
		var r = e.pending;
		if (e.pending = null, r !== null) {
			r = r.next;
			do
				t.status = "rejected", t.reason = n, Es(t), t = t.next;
			while (t !== r);
		}
		e.action = null;
	}
	function Es(e) {
		e = e.listeners;
		for (var t = 0; t < e.length; t++) (0, e[t])();
	}
	function Ds(e, t) {
		return t;
	}
	function Os(e, t) {
		if (U) {
			var n = $u.formState;
			if (n !== null) {
				e: {
					var r = W;
					if (U) {
						if (ta) {
							t: {
								for (var i = ta, a = ra; i.nodeType !== 8;) if (!a || (i = lm(i.nextSibling), i === null)) {
									i = null;
									break t;
								}
								a = i.data, i = a === "F!" || a === "F" ? i : null;
							}
							if (i) {
								ta = lm(i.nextSibling), r = i.data === "F!";
								break e;
							}
						}
						aa(r);
					}
					r = !1;
				}
				r && (t = n[0]);
			}
		}
		return n = rs(), n.memoizedState = n.baseState = t, r = {
			pending: null,
			lanes: 0,
			dispatch: null,
			lastRenderedReducer: Ds,
			lastRenderedState: t
		}, n.queue = r, n = oc.bind(null, W, r), r.dispatch = n, r = ys(!1), a = cc.bind(null, W, !1, r.queue), r = rs(), i = {
			state: t,
			dispatch: null,
			action: e,
			pending: null
		}, r.queue = i, n = xs.bind(null, W, i, a, n), i.dispatch = n, r.memoizedState = e, [
			t,
			n,
			!1
		];
	}
	function ks(e) {
		return As(is(), G, e);
	}
	function As(e, t, n) {
		if (t = ds(e, t, Ds)[0], e = us(ls)[0], typeof t == "object" && t && typeof t.then == "function") try {
			var r = os(t);
		} catch (e) {
			throw e === Ka ? Ja : e;
		}
		else r = t;
		t = is();
		var i = t.queue, a = i.dispatch;
		return n !== t.memoizedState && (W.flags |= 2048, Ns(9, { destroy: void 0 }, js.bind(null, i, n), null)), [
			r,
			a,
			e
		];
	}
	function js(e, t) {
		e.action = t;
	}
	function Ms(e) {
		var t = is(), n = G;
		if (n !== null) return As(t, n, e);
		is(), t = t.memoizedState, n = is();
		var r = n.queue.dispatch;
		return n.memoizedState = e, [
			t,
			r,
			!1
		];
	}
	function Ns(e, t, n, r) {
		return e = {
			tag: e,
			create: n,
			deps: r,
			inst: t,
			next: null
		}, t = W.updateQueue, t === null && (t = as(), W.updateQueue = t), n = t.lastEffect, n === null ? t.lastEffect = e.next = e : (r = n.next, n.next = e, e.next = r, t.lastEffect = e), e;
	}
	function Ps() {
		return is().memoizedState;
	}
	function Fs(e, t, n, r) {
		var i = rs();
		W.flags |= e, i.memoizedState = Ns(1 | t, { destroy: void 0 }, n, r === void 0 ? null : r);
	}
	function Is(e, t, n, r) {
		var i = is();
		r = r === void 0 ? null : r;
		var a = i.memoizedState.inst;
		G !== null && r !== null && Yo(r, G.memoizedState.deps) ? i.memoizedState = Ns(t, a, n, r) : (W.flags |= e, i.memoizedState = Ns(1 | t, a, n, r));
	}
	function Ls(e, t) {
		Fs(8390656, 8, e, t);
	}
	function Rs(e, t) {
		Is(2048, 8, e, t);
	}
	function zs(e) {
		W.flags |= 4;
		var t = W.updateQueue;
		if (t === null) t = as(), W.updateQueue = t, t.events = [e];
		else {
			var n = t.events;
			n === null ? t.events = [e] : n.push(e);
		}
	}
	function Bs(e) {
		var t = is().memoizedState;
		return zs({
			ref: t,
			nextImpl: e
		}), function() {
			if (q & 2) throw Error(s(440));
			return t.impl.apply(void 0, arguments);
		};
	}
	function Vs(e, t) {
		return Is(4, 2, e, t);
	}
	function Hs(e, t) {
		return Is(4, 4, e, t);
	}
	function Us(e, t) {
		if (typeof t == "function") {
			e = e();
			var n = t(e);
			return function() {
				typeof n == "function" ? n() : t(null);
			};
		}
		if (t != null) return e = e(), t.current = e, function() {
			t.current = null;
		};
	}
	function Ws(e, t, n) {
		n = n == null ? null : n.concat([e]), Is(4, 4, Us.bind(null, t, e), n);
	}
	function Gs() {}
	function Ks(e, t) {
		var n = is();
		t = t === void 0 ? null : t;
		var r = n.memoizedState;
		return t !== null && Yo(t, r[1]) ? r[0] : (n.memoizedState = [e, t], e);
	}
	function qs(e, t) {
		var n = is();
		t = t === void 0 ? null : t;
		var r = n.memoizedState;
		if (t !== null && Yo(t, r[1])) return r[0];
		if (r = e(), Uo) {
			Xe(!0);
			try {
				e();
			} finally {
				Xe(!1);
			}
		}
		return n.memoizedState = [r, t], r;
	}
	function Js(e, t, n) {
		return n === void 0 || zo & 0x40000000 && !(Y & 261930) ? e.memoizedState = t : (e.memoizedState = n, e = Md(), W.lanes |= e, od |= e, n);
	}
	function Ys(e, t, n, r) {
		return Rr(n, t) ? n : Co.current === null ? !(zo & 106) || zo & 0x40000000 && !(Y & 261930) ? (jc = !0, e.memoizedState = n) : (e = Md(), W.lanes |= e, od |= e, t) : (e = Js(e, n, r), Rr(e, t) || (jc = !0), e);
	}
	function Xs(e, t, n, r, i) {
		var a = L.p;
		L.p = a !== 0 && 8 > a ? a : 8;
		var o = I.T, s = {};
		s.types = o === null ? null : o.types, I.T = s, cc(e, !1, t, n);
		try {
			var c = i(), l = I.S;
			l !== null && l(s, c), typeof c == "object" && c && typeof c.then == "function" ? sc(e, t, Ba(c, r), jd(e)) : sc(e, t, r, jd(e));
		} catch (n) {
			sc(e, t, {
				then: function() {},
				status: "rejected",
				reason: n
			}, jd());
		} finally {
			L.p = a, o !== null && s.types !== null && (o.types = s.types), I.T = o;
		}
	}
	function Zs() {}
	function Qs(e, t, n, r) {
		if (e.tag !== 5) throw Error(s(476));
		Xs(e, $s(e).queue, t, he, n === null ? Zs : function() {
			return ec(e), n(r);
		});
	}
	function $s(e) {
		var t = e.memoizedState;
		if (t !== null) return t;
		t = {
			memoizedState: he,
			baseState: he,
			baseQueue: null,
			queue: {
				pending: null,
				lanes: 0,
				dispatch: null,
				lastRenderedReducer: ls,
				lastRenderedState: he
			},
			next: null
		};
		var n = {};
		return t.next = {
			memoizedState: n,
			baseState: n,
			baseQueue: null,
			queue: {
				pending: null,
				lanes: 0,
				dispatch: null,
				lastRenderedReducer: ls,
				lastRenderedState: n
			},
			next: null
		}, e.memoizedState = t, e = e.alternate, e !== null && (e.memoizedState = t), t;
	}
	function ec(e) {
		var t = $s(e);
		t.next === null && (t = e.alternate.memoizedState), sc(e, t.next.queue, {}, jd());
	}
	function tc() {
		return Sa(sh);
	}
	function nc() {
		return is().memoizedState;
	}
	function rc() {
		return is().memoizedState;
	}
	function ic(e) {
		for (var t = e.return; t !== null;) {
			switch (t.tag) {
				case 24:
				case 3:
					var n = jd();
					e = mo(n);
					var r = ho(t, e, n);
					r !== null && (Pd(r, t, n), go(r, t, n)), t = { cache: ka() }, e.payload = t;
					return;
			}
			t = t.return;
		}
	}
	function ac(e, t, n) {
		var r = jd();
		n = {
			lane: r,
			revertLane: 0,
			gesture: null,
			action: n,
			hasEagerState: !1,
			eagerState: null,
			next: null
		}, lc(e) ? uc(t, n) : (n = Ci(e, t, n, r), n !== null && (Pd(n, e, r), dc(n, t, r)));
	}
	function oc(e, t, n) {
		sc(e, t, n, jd());
	}
	function sc(e, t, n, r) {
		var i = {
			lane: r,
			revertLane: 0,
			gesture: null,
			action: n,
			hasEagerState: !1,
			eagerState: null,
			next: null
		};
		if (lc(e)) uc(t, i);
		else {
			var a = e.alternate;
			if (e.lanes === 0 && (a === null || a.lanes === 0) && (a = t.lastRenderedReducer, a !== null)) try {
				var o = t.lastRenderedState, s = a(o, n);
				if (i.hasEagerState = !0, i.eagerState = s, Rr(s, o)) return Si(e, t, i, 0), $u === null && xi(), !1;
			} catch {}
			if (n = Ci(e, t, i, r), n !== null) return Pd(n, e, r), dc(n, t, r), !0;
		}
		return !1;
	}
	function cc(e, t, n, r) {
		if (r = {
			lane: 2,
			revertLane: Pf(),
			gesture: null,
			action: r,
			hasEagerState: !1,
			eagerState: null,
			next: null
		}, lc(e)) {
			if (t) throw Error(s(479));
		} else t = Ci(e, n, r, 2), t !== null && Pd(t, e, 2);
	}
	function lc(e) {
		var t = e.alternate;
		return e === W || t !== null && t === W;
	}
	function uc(e, t) {
		Ho = Vo = !0;
		var n = e.pending;
		n === null ? t.next = t : (t.next = n.next, n.next = t), e.pending = t;
	}
	function dc(e, t, n) {
		if (n & 4194048) {
			var r = t.lanes;
			r &= e.pendingLanes, n |= r, t.lanes = n, pt(e, n);
		}
	}
	var fc = {
		readContext: Sa,
		use: ss,
		useCallback: Jo,
		useContext: Jo,
		useEffect: Jo,
		useImperativeHandle: Jo,
		useLayoutEffect: Jo,
		useInsertionEffect: Jo,
		useMemo: Jo,
		useReducer: Jo,
		useRef: Jo,
		useState: Jo,
		useDebugValue: Jo,
		useDeferredValue: Jo,
		useTransition: Jo,
		useSyncExternalStore: Jo,
		useId: Jo,
		useHostTransitionStatus: Jo,
		useFormState: Jo,
		useActionState: Jo,
		useOptimistic: Jo,
		useMemoCache: Jo,
		useCacheRefresh: Jo,
		useEffectEvent: Jo
	}, pc = {
		readContext: Sa,
		use: ss,
		useCallback: function(e, t) {
			return rs().memoizedState = [e, t === void 0 ? null : t], e;
		},
		useContext: Sa,
		useEffect: Ls,
		useImperativeHandle: function(e, t, n) {
			n = n == null ? null : n.concat([e]), Fs(4194308, 4, Us.bind(null, t, e), n);
		},
		useLayoutEffect: function(e, t) {
			return Fs(4194308, 4, e, t);
		},
		useInsertionEffect: function(e, t) {
			Fs(4, 2, e, t);
		},
		useMemo: function(e, t) {
			var n = rs();
			t = t === void 0 ? null : t;
			var r = e();
			if (Uo) {
				Xe(!0);
				try {
					e();
				} finally {
					Xe(!1);
				}
			}
			return n.memoizedState = [r, t], r;
		},
		useReducer: function(e, t, n) {
			var r = rs();
			if (n !== void 0) {
				var i = n(t);
				if (Uo) {
					Xe(!0);
					try {
						n(t);
					} finally {
						Xe(!1);
					}
				}
			} else i = t;
			return r.memoizedState = r.baseState = i, e = {
				pending: null,
				lanes: 0,
				dispatch: null,
				lastRenderedReducer: e,
				lastRenderedState: i
			}, r.queue = e, e = e.dispatch = ac.bind(null, W, e), [r.memoizedState, e];
		},
		useRef: function(e) {
			var t = rs();
			return e = { current: e }, t.memoizedState = e;
		},
		useState: function(e) {
			e = ys(e);
			var t = e.queue, n = oc.bind(null, W, t);
			return t.dispatch = n, [e.memoizedState, n];
		},
		useDebugValue: Gs,
		useDeferredValue: function(e, t) {
			return Js(rs(), e, t);
		},
		useTransition: function() {
			var e = ys(!1);
			return e = Xs.bind(null, W, e.queue, !0, !1), rs().memoizedState = e, [!1, e];
		},
		useSyncExternalStore: function(e, t, n) {
			var r = W, i = rs();
			if (U) {
				if (n === void 0) throw Error(s(407));
				n = n();
			} else {
				if (n = t(), $u === null) throw Error(s(349));
				Y & 127 || ms(r, t, n);
			}
			i.memoizedState = n;
			var a = {
				value: n,
				getSnapshot: t
			};
			return i.queue = a, Ls(gs.bind(null, r, a, e), [e]), r.flags |= 2048, Ns(9, { destroy: void 0 }, hs.bind(null, r, a, n, t), null), n;
		},
		useId: function() {
			var e = rs(), t = $u.identifierPrefix;
			if (U) {
				var n = Ji, r = qi;
				n = (r & ~(1 << 32 - Ze(r) - 1)).toString(32) + n, t = "_" + t + "R_" + n, n = Wo++, 0 < n && (t += "H" + n.toString(32)), t += "_";
			} else n = qo++, t = "_" + t + "r_" + n.toString(32) + "_";
			return e.memoizedState = t;
		},
		useHostTransitionStatus: tc,
		useFormState: Os,
		useActionState: Os,
		useOptimistic: function(e) {
			var t = rs();
			t.memoizedState = t.baseState = e;
			var n = {
				pending: null,
				lanes: 0,
				dispatch: null,
				lastRenderedReducer: null,
				lastRenderedState: null
			};
			return t.queue = n, t = cc.bind(null, W, !0, n), n.dispatch = t, [e, t];
		},
		useMemoCache: cs,
		useCacheRefresh: function() {
			return rs().memoizedState = ic.bind(null, W);
		},
		useEffectEvent: function(e) {
			var t = rs(), n = { impl: e };
			return t.memoizedState = n, function() {
				if (q & 2) throw Error(s(440));
				return n.impl.apply(void 0, arguments);
			};
		}
	}, mc = {
		readContext: Sa,
		use: ss,
		useCallback: Ks,
		useContext: Sa,
		useEffect: Rs,
		useImperativeHandle: Ws,
		useInsertionEffect: Vs,
		useLayoutEffect: Hs,
		useMemo: qs,
		useReducer: us,
		useRef: Ps,
		useState: function() {
			return us(ls);
		},
		useDebugValue: Gs,
		useDeferredValue: function(e, t) {
			return Ys(is(), G.memoizedState, e, t);
		},
		useTransition: function() {
			var e = us(ls)[0], t = is().memoizedState;
			return [typeof e == "boolean" ? e : os(e), t];
		},
		useSyncExternalStore: ps,
		useId: nc,
		useHostTransitionStatus: tc,
		useFormState: ks,
		useActionState: ks,
		useOptimistic: function(e, t) {
			return bs(is(), G, e, t);
		},
		useMemoCache: cs,
		useCacheRefresh: rc,
		useEffectEvent: Bs
	}, hc = {
		readContext: Sa,
		use: ss,
		useCallback: Ks,
		useContext: Sa,
		useEffect: Rs,
		useImperativeHandle: Ws,
		useInsertionEffect: Vs,
		useLayoutEffect: Hs,
		useMemo: qs,
		useReducer: fs,
		useRef: Ps,
		useState: function() {
			return fs(ls);
		},
		useDebugValue: Gs,
		useDeferredValue: function(e, t) {
			var n = is();
			return G === null ? Js(n, e, t) : Ys(n, G.memoizedState, e, t);
		},
		useTransition: function() {
			var e = fs(ls)[0], t = is().memoizedState;
			return [typeof e == "boolean" ? e : os(e), t];
		},
		useSyncExternalStore: ps,
		useId: nc,
		useHostTransitionStatus: tc,
		useFormState: Ms,
		useActionState: Ms,
		useOptimistic: function(e, t) {
			var n = is();
			return G === null ? (n.baseState = e, [e, n.queue.dispatch]) : bs(n, G, e, t);
		},
		useMemoCache: cs,
		useCacheRefresh: rc,
		useEffectEvent: Bs
	};
	function gc(e, t, n, r) {
		t = e.memoizedState, n = n(r, t), n = n == null ? t : w({}, t, n), e.memoizedState = n, e.lanes === 0 && (e.updateQueue.baseState = n);
	}
	var _c = {
		enqueueSetState: function(e, t, n) {
			e = e._reactInternals;
			var r = jd(), i = mo(r);
			i.payload = t, n != null && (i.callback = n), t = ho(e, i, r), t !== null && (Pd(t, e, r), go(t, e, r));
		},
		enqueueReplaceState: function(e, t, n) {
			e = e._reactInternals;
			var r = jd(), i = mo(r);
			i.tag = 1, i.payload = t, n != null && (i.callback = n), t = ho(e, i, r), t !== null && (Pd(t, e, r), go(t, e, r));
		},
		enqueueForceUpdate: function(e, t) {
			e = e._reactInternals;
			var n = jd(), r = mo(n);
			r.tag = 2, t != null && (r.callback = t), t = ho(e, r, n), t !== null && (Pd(t, e, n), go(t, e, n));
		}
	};
	function vc(e, t, n, r, i, a, o) {
		return e = e.stateNode, typeof e.shouldComponentUpdate == "function" ? e.shouldComponentUpdate(r, a, o) : t.prototype && t.prototype.isPureReactComponent ? !zr(n, r) || !zr(i, a) : !0;
	}
	function yc(e, t, n, r) {
		e = t.state, typeof t.componentWillReceiveProps == "function" && t.componentWillReceiveProps(n, r), typeof t.UNSAFE_componentWillReceiveProps == "function" && t.UNSAFE_componentWillReceiveProps(n, r), t.state !== e && _c.enqueueReplaceState(t, t.state, null);
	}
	function bc(e, t) {
		var n = t;
		if ("ref" in t) for (var r in n = {}, t) r !== "ref" && (n[r] = t[r]);
		if (e = e.defaultProps) for (var i in n === t && (n = w({}, n)), e) n[i] === void 0 && (n[i] = e[i]);
		return n;
	}
	function xc(e) {
		_i(e);
	}
	function Sc(e) {
		console.error(e);
	}
	function Cc(e) {
		_i(e);
	}
	function wc(e, t) {
		try {
			(0, e.onUncaughtError)(t.value, { componentStack: t.stack });
		} catch (e) {
			setTimeout(function() {
				throw e;
			});
		}
	}
	function Tc(e, t, n) {
		try {
			(0, e.onCaughtError)(n.value, {
				componentStack: n.stack,
				errorBoundary: t.tag === 1 ? t.stateNode : null
			});
		} catch (e) {
			setTimeout(function() {
				throw e;
			});
		}
	}
	function Ec(e, t, n) {
		return n = mo(n), n.tag = 3, n.payload = { element: null }, n.callback = function() {
			wc(e, t);
		}, n;
	}
	function Dc(e) {
		return e = mo(e), e.tag = 3, e;
	}
	function Oc(e, t, n, r) {
		var i = n.type.getDerivedStateFromError;
		if (typeof i == "function") {
			var a = r.value;
			e.payload = function() {
				return i(a);
			}, e.callback = function() {
				Tc(t, n, r);
			};
		}
		var o = n.stateNode;
		o !== null && typeof o.componentDidCatch == "function" && (e.callback = function() {
			Tc(t, n, r), typeof i != "function" && (vd === null ? vd = /* @__PURE__ */ new Set([this]) : vd.add(this));
			var e = r.stack;
			this.componentDidCatch(r.value, { componentStack: e === null ? "" : e });
		});
	}
	function kc(e, t, n, r, i) {
		if (n.flags |= 32768, typeof r == "object" && r && typeof r.then == "function") {
			if (t = n.alternate, t !== null && ya(t, n, i, !0), n = Oo.current, n !== null) {
				switch (n.tag) {
					case 31:
					case 13:
					case 19: return ko === null ? Kd() : n.alternate === null && ad === 0 && (ad = 3), n.flags &= -257, n.flags |= 65536, n.lanes = i, r === Ya ? n.flags |= 16384 : (t = n.updateQueue, t === null ? n.updateQueue = /* @__PURE__ */ new Set([r]) : t.add(r), mf(e, r, i)), !1;
					case 22: return n.flags |= 65536, r === Ya ? n.flags |= 16384 : (t = n.updateQueue, t === null ? (t = {
						transitions: null,
						markerInstances: null,
						retryQueue: /* @__PURE__ */ new Set([r])
					}, n.updateQueue = t) : (n = t.retryQueue, n === null ? t.retryQueue = /* @__PURE__ */ new Set([r]) : n.add(r)), mf(e, r, i)), !1;
				}
				throw Error(s(435, n.tag));
			}
			return mf(e, r, i), Kd(), !1;
		}
		if (U) return t = Oo.current, t === null ? (r !== ia && (t = Error(s(423), { cause: r }), da(zi(t, n))), e = e.current.alternate, e.flags |= 65536, i &= -i, e.lanes |= i, r = zi(r, n), i = Ec(e.stateNode, r, i), _o(e, i), ad !== 4 && (ad = 2)) : (!(t.flags & 65536) && (t.flags |= 256), t.flags |= 65536, t.lanes = i, r !== ia && (e = Error(s(422), { cause: r }), da(zi(e, n)))), !1;
		var a = Error(s(520), { cause: r });
		if (a = zi(a, n), dd === null ? dd = [a] : dd.push(a), ad !== 4 && (ad = 2), t === null) return !0;
		r = zi(r, n), n = t;
		do {
			switch (n.tag) {
				case 3: return n.flags |= 65536, e = i & -i, n.lanes |= e, e = Ec(n.stateNode, r, e), _o(n, e), !1;
				case 1:
					if (t = n.type, a = n.stateNode, !(n.flags & 128) && (typeof t.getDerivedStateFromError == "function" || a !== null && typeof a.componentDidCatch == "function" && (vd === null || !vd.has(a)))) return n.flags |= 65536, i &= -i, n.lanes |= i, i = Dc(i), Oc(i, e, n, r), _o(n, i), !1;
					break;
				case 22: if (n.memoizedState !== null) return n.flags |= 65536, !1;
			}
			n = n.return;
		} while (n !== null);
		return !1;
	}
	var Ac = Error(s(461)), jc = !1;
	function Mc(e, t, n, r) {
		t.child = e === null ? lo(t, null, n, r) : co(t, e.child, n, r);
	}
	function Nc(e, t, n, r, i) {
		n = n.render;
		var a = t.ref;
		if ("ref" in r) {
			var o = {};
			for (var s in r) s !== "ref" && (o[s] = r[s]);
		} else o = r;
		return xa(t), r = Xo(e, t, n, o, a, i), s = es(), e !== null && !jc ? (ts(e, t, i), sl(e, t, i)) : (U && s && Zi(t), t.flags |= 1, Mc(e, t, r, i), t.child);
	}
	function Pc(e, t, n, r, i) {
		if (e === null) {
			var a = n.type;
			return typeof a == "function" && !Ai(a) && a.defaultProps === void 0 && n.compare === null ? (t.tag = 15, t.type = a, Fc(e, t, a, r, i)) : (e = Ni(n.type, null, r, t, t.mode, i), e.ref = t.ref, e.return = t, t.child = e);
		}
		if (a = e.child, !cl(e, i)) {
			var o = a.memoizedProps;
			if (n = n.compare, n = n === null ? zr : n, n(o, r) && e.ref === t.ref) return sl(e, t, i);
		}
		return t.flags |= 1, e = ji(a, r), e.ref = t.ref, e.return = t, t.child = e;
	}
	function Fc(e, t, n, r, i) {
		if (e !== null) {
			var a = e.memoizedProps;
			if (zr(a, r) && e.ref === t.ref) {
				if (jc = !1, t.pendingProps = r = a, cl(e, i)) e.flags & 131072 && (jc = !0);
				else return t.lanes = e.lanes, sl(e, t, i);
			}
		}
		return Uc(e, t, n, r, i);
	}
	function Ic(e, t, n, r) {
		var i = r.children, a = e === null ? null : e.memoizedState;
		if (e === null && t.stateNode === null && (t.stateNode = {
			_visibility: 1,
			_pendingMarkers: null,
			_retryCache: null,
			_transitions: null
		}), r.mode === "hidden") {
			if (t.flags & 128) {
				if (a = a === null ? n : a.baseLanes | n, e !== null) {
					for (r = t.child = e.child, i = 0; r !== null;) i = i | r.lanes | r.childLanes, r = r.sibling;
					r = i & ~a;
				} else r = 0, t.child = null;
				return Rc(e, t, a, n, r);
			}
			if (n & 536870912) t.memoizedState = {
				baseLanes: 0,
				cachePool: null
			}, e !== null && Wa(t, a === null ? null : a.cachePool), a === null ? Eo() : To(t, a), Mo(t);
			else return r = t.lanes = 536870912, Rc(e, t, a === null ? n : a.baseLanes | n, n, r);
		} else a === null ? (e !== null && Wa(t, null), Eo(), No()) : (Wa(t, a.cachePool), To(t, a), No(), t.memoizedState = null);
		return Mc(e, t, i, n), t.child;
	}
	function Lc(e, t) {
		return e !== null && e.tag === 22 || t.stateNode !== null || (t.stateNode = {
			_visibility: 1,
			_pendingMarkers: null,
			_retryCache: null,
			_transitions: null
		}), t.sibling;
	}
	function Rc(e, t, n, r, i) {
		var a = Ua();
		return a = a === null ? null : {
			parent: Oa._currentValue,
			pool: a
		}, t.memoizedState = {
			baseLanes: n,
			cachePool: a
		}, e !== null && Wa(t, null), Eo(), Mo(t), e !== null && ya(e, t, r, !0), t.childLanes = i, null;
	}
	function zc(e, t) {
		return t = Qc({
			mode: t.mode,
			children: t.children
		}, e.mode), t.ref = e.ref, e.child = t, t.return = e, t;
	}
	function Bc(e, t, n) {
		return co(t, e.child, null, n), e = zc(t, t.pendingProps), e.flags |= 2, Po(t), t.memoizedState = null, e;
	}
	function Vc(e, t, n) {
		var r = t.pendingProps, i = !!(t.flags & 128);
		if (t.flags &= -129, e === null) {
			if (U) {
				if (r.mode === "hidden") return e = zc(t, r), t.lanes = 536870912, e.memoizedState = {
					baseLanes: 0,
					cachePool: null
				}, Lc(null, e);
				if (jo(t), (e = ta) ? (e = am(e, ra), e = e !== null && e.data === "&" ? e : null, e !== null && (t.memoizedState = {
					dehydrated: e,
					treeContext: Ki === null ? null : {
						id: qi,
						overflow: Ji
					},
					retryLane: 536870912,
					hydrationErrors: null
				}, n = Ii(e), n.return = t, t.child = n, ea = t, ta = null)) : e = null, e === null) throw aa(t);
				return t.lanes = 536870912, null;
			}
			return zc(t, r);
		}
		var a = e.memoizedState;
		if (a !== null) {
			var o = a.dehydrated;
			if (jo(t), i) {
				if (t.flags & 256) t.flags &= -257, t = Bc(e, t, n);
				else if (t.memoizedState !== null) t.child = e.child, t.flags |= 128, t = null;
				else throw Error(s(558));
			} else if (jc || ya(e, t, n, !1), i = (n & e.childLanes) !== 0, jc || i) {
				if (Co.current === null) {
					if (r = $u, r !== null && (o = mt(r, n), o !== 0 && o !== a.retryLane)) throw a.retryLane = o, wi(e, o), Pd(r, e, o), Ac;
					Kd();
				}
				t = Bc(e, t, n);
			} else e = a.treeContext, ta = lm(o.nextSibling), ea = t, U = !0, na = null, ra = !1, e !== null && $i(t, e), t = zc(t, r), t.flags |= 0x8001000;
			return t;
		}
		return e = ji(e.child, {
			mode: r.mode,
			children: r.children
		}), e.ref = t.ref, t.child = e, e.return = t, e;
	}
	function Hc(e, t) {
		var n = t.ref;
		if (n === null) e !== null && e.ref !== null && (t.flags |= 4194816);
		else {
			if (typeof n != "function" && typeof n != "object") throw Error(s(284));
			(e === null || e.ref !== n) && (t.flags |= 4194816);
		}
	}
	function Uc(e, t, n, r, i) {
		return xa(t), n = Xo(e, t, n, r, void 0, i), r = es(), e !== null && !jc ? (ts(e, t, i), sl(e, t, i)) : (U && r && Zi(t), t.flags |= 1, Mc(e, t, n, i), t.child);
	}
	function Wc(e, t, n, r, i, a) {
		return xa(t), t.updateQueue = null, n = Qo(t, r, n, i), Zo(e), r = es(), e !== null && !jc ? (ts(e, t, a), sl(e, t, a)) : (U && r && Zi(t), t.flags |= 1, Mc(e, t, n, a), t.child);
	}
	function Gc(e, t, n, r, i) {
		if (xa(t), t.stateNode === null) {
			var a = Di, o = n.contextType;
			typeof o == "object" && o && (a = Sa(o)), a = new n(r, a), t.memoizedState = a.state !== null && a.state !== void 0 ? a.state : null, a.updater = _c, t.stateNode = a, a._reactInternals = t, a = t.stateNode, a.props = r, a.state = t.memoizedState, a.refs = {}, fo(t), o = n.contextType, a.context = typeof o == "object" && o ? Sa(o) : Di, a.state = t.memoizedState, o = n.getDerivedStateFromProps, typeof o == "function" && (gc(t, n, o, r), a.state = t.memoizedState), typeof n.getDerivedStateFromProps == "function" || typeof a.getSnapshotBeforeUpdate == "function" || typeof a.UNSAFE_componentWillMount != "function" && typeof a.componentWillMount != "function" || (o = a.state, typeof a.componentWillMount == "function" && a.componentWillMount(), typeof a.UNSAFE_componentWillMount == "function" && a.UNSAFE_componentWillMount(), o !== a.state && _c.enqueueReplaceState(a, a.state, null), bo(t, r, a, i), yo(), a.state = t.memoizedState), typeof a.componentDidMount == "function" && (t.flags |= 4194308), r = !0;
		} else if (e === null) {
			a = t.stateNode;
			var s = t.memoizedProps, c = bc(n, s);
			a.props = c;
			var l = a.context, u = n.contextType;
			o = Di, typeof u == "object" && u && (o = Sa(u));
			var d = n.getDerivedStateFromProps;
			u = typeof d == "function" || typeof a.getSnapshotBeforeUpdate == "function", s = t.pendingProps !== s, u || typeof a.UNSAFE_componentWillReceiveProps != "function" && typeof a.componentWillReceiveProps != "function" || (s || l !== o) && yc(t, a, r, o), uo = !1;
			var f = t.memoizedState;
			a.state = f, bo(t, r, a, i), yo(), l = t.memoizedState, s || f !== l || uo ? (typeof d == "function" && (gc(t, n, d, r), l = t.memoizedState), (c = uo || vc(t, n, c, r, f, l, o)) ? (u || typeof a.UNSAFE_componentWillMount != "function" && typeof a.componentWillMount != "function" || (typeof a.componentWillMount == "function" && a.componentWillMount(), typeof a.UNSAFE_componentWillMount == "function" && a.UNSAFE_componentWillMount()), typeof a.componentDidMount == "function" && (t.flags |= 4194308)) : (typeof a.componentDidMount == "function" && (t.flags |= 4194308), t.memoizedProps = r, t.memoizedState = l), a.props = r, a.state = l, a.context = o, r = c) : (typeof a.componentDidMount == "function" && (t.flags |= 4194308), r = !1);
		} else {
			a = t.stateNode, po(e, t), o = t.memoizedProps, u = bc(n, o), a.props = u, d = t.pendingProps, f = a.context, l = n.contextType, c = Di, typeof l == "object" && l && (c = Sa(l)), s = n.getDerivedStateFromProps, (l = typeof s == "function" || typeof a.getSnapshotBeforeUpdate == "function") || typeof a.UNSAFE_componentWillReceiveProps != "function" && typeof a.componentWillReceiveProps != "function" || (o !== d || f !== c) && yc(t, a, r, c), uo = !1, f = t.memoizedState, a.state = f, bo(t, r, a, i), yo();
			var p = t.memoizedState;
			o !== d || f !== p || uo || e !== null && e.dependencies !== null && ba(e.dependencies) ? (typeof s == "function" && (gc(t, n, s, r), p = t.memoizedState), (u = uo || vc(t, n, u, r, f, p, c) || e !== null && e.dependencies !== null && ba(e.dependencies)) ? (l || typeof a.UNSAFE_componentWillUpdate != "function" && typeof a.componentWillUpdate != "function" || (typeof a.componentWillUpdate == "function" && a.componentWillUpdate(r, p, c), typeof a.UNSAFE_componentWillUpdate == "function" && a.UNSAFE_componentWillUpdate(r, p, c)), typeof a.componentDidUpdate == "function" && (t.flags |= 4), typeof a.getSnapshotBeforeUpdate == "function" && (t.flags |= 1024)) : (typeof a.componentDidUpdate != "function" || o === e.memoizedProps && f === e.memoizedState || (t.flags |= 4), typeof a.getSnapshotBeforeUpdate != "function" || o === e.memoizedProps && f === e.memoizedState || (t.flags |= 1024), t.memoizedProps = r, t.memoizedState = p), a.props = r, a.state = p, a.context = c, r = u) : (typeof a.componentDidUpdate != "function" || o === e.memoizedProps && f === e.memoizedState || (t.flags |= 4), typeof a.getSnapshotBeforeUpdate != "function" || o === e.memoizedProps && f === e.memoizedState || (t.flags |= 1024), r = !1);
		}
		return a = r, Hc(e, t), r = !!(t.flags & 128), a || r ? (a = t.stateNode, n = r && typeof n.getDerivedStateFromError != "function" ? null : a.render(), t.flags |= 1, e !== null && r ? (t.child = co(t, e.child, null, i), t.child = co(t, null, n, i)) : Mc(e, t, n, i), t.memoizedState = a.state, e = t.child) : e = sl(e, t, i), e;
	}
	function Kc(e, t, n, r) {
		return la(), t.flags |= 256, Mc(e, t, n, r), t.child;
	}
	var qc = {
		dehydrated: null,
		treeContext: null,
		retryLane: 0,
		hydrationErrors: null
	};
	function Jc(e) {
		return {
			baseLanes: e,
			cachePool: Ga()
		};
	}
	function Yc(e, t, n) {
		return e = e === null ? 0 : e.childLanes & ~n, t && (e |= ld), e;
	}
	function Xc(e, t, n) {
		var r = t.pendingProps, i = !1, a = !!(t.flags & 128), o;
		if ((o = a) || (o = e !== null && e.memoizedState === null ? !1 : !!(Fo.current & 2)), o && (i = !0, t.flags &= -129), o = !!(t.flags & 32), t.flags &= -33, e === null) {
			if (U) {
				if (i ? Ao(t) : No(), (e = ta) ? (e = am(e, ra), e = e !== null && e.data !== "&" ? e : null, e !== null && (t.memoizedState = {
					dehydrated: e,
					treeContext: Ki === null ? null : {
						id: qi,
						overflow: Ji
					},
					retryLane: 536870912,
					hydrationErrors: null
				}, n = Ii(e), n.return = t, t.child = n, ea = t, ta = null)) : e = null, e === null) throw aa(t);
				return t.lanes = sm(e) ? 32 : 536870912, null;
			}
			return a = r.children, r = r.fallback, i ? (No(), i = t.mode, a = Qc({
				mode: "hidden",
				children: a
			}, i), r = Pi(r, i, n, null), a.return = t, r.return = t, a.sibling = r, t.child = a, r = t.child, r.memoizedState = Jc(n), r.childLanes = Yc(e, o, n), t.memoizedState = qc, Lc(null, r)) : (Ao(t), Zc(t, a));
		}
		var s = e.memoizedState;
		if (s !== null) {
			var c = s.dehydrated;
			if (c !== null) return el(e, t, a, o, r, c, s, n);
		}
		return i ? (No(), i = r.fallback, a = t.mode, s = e.child, c = s.sibling, r = ji(s, {
			mode: "hidden",
			children: r.children
		}), r.subtreeFlags = s.subtreeFlags & 0x47f00000, c === null ? (i = Pi(i, a, n, null), i.flags |= 2) : i = ji(c, i), i.return = t, r.return = t, r.sibling = i, t.child = r, Lc(null, r), r = t.child, i = e.child.memoizedState, i === null ? i = Jc(n) : (a = i.cachePool, a === null ? a = Ga() : (s = Oa._currentValue, a = a.parent === s ? a : {
			parent: s,
			pool: s
		}), i = {
			baseLanes: i.baseLanes | n,
			cachePool: a
		}), r.memoizedState = i, r.childLanes = Yc(e, o, n), t.memoizedState = qc, Lc(e.child, r)) : (Ao(t), n = e.child, e = n.sibling, n = ji(n, {
			mode: "visible",
			children: r.children
		}), n.return = t, n.sibling = null, e !== null && (o = t.deletions, o === null ? (t.deletions = [e], t.flags |= 16) : o.push(e)), t.child = n, t.memoizedState = null, n);
	}
	function Zc(e, t) {
		return t = Qc({
			mode: "visible",
			children: t
		}, e.mode), t.return = e, e.child = t;
	}
	function Qc(e, t) {
		return e = ki(22, e, null, t), e.lanes = 0, e;
	}
	function $c(e, t, n) {
		return co(t, e.child, null, n), e = Zc(t, t.pendingProps.children), e.flags |= 2, t.memoizedState = null, e;
	}
	function el(e, t, n, r, i, a, o, c) {
		if (n) return t.flags & 256 ? (Ao(t), t.flags &= -257, $c(e, t, c)) : t.memoizedState === null ? (No(), a = i.fallback, o = t.mode, i = Qc({
			mode: "visible",
			children: i.children
		}, o), a = Pi(a, o, c, null), a.flags |= 2, i.return = t, a.return = t, i.sibling = a, t.child = i, co(t, e.child, null, c), i = t.child, i.memoizedState = Jc(c), i.childLanes = Yc(e, r, c), t.memoizedState = qc, Lc(null, i)) : (No(), t.child = e.child, t.flags |= 128, null);
		if (Ao(t), sm(a)) {
			if (r = a.nextSibling && a.nextSibling.dataset) var l = r.dgst;
			return r = l, r !== "" && (i = Error(s(419)), i.stack = "", i.digest = r, da({
				value: i,
				source: null,
				stack: null
			})), $c(e, t, c);
		}
		if (jc || ya(e, t, c, !1), r = (c & e.childLanes) !== 0, jc || r) {
			if (Co.current !== null) return $c(e, t, c);
			if (r = $u, r !== null && (i = mt(r, c), i !== 0 && i !== o.retryLane)) throw o.retryLane = i, wi(e, i), Pd(r, e, i), Ac;
			return om(a) || Kd(), $c(e, t, c);
		}
		return om(a) ? (t.flags |= 192, t.child = e.child, null) : (e = o.treeContext, ta = lm(a.nextSibling), ea = t, U = !0, na = null, ra = !1, e !== null && $i(t, e), t = Zc(t, i.children), t.flags |= 0x8001000, t);
	}
	function tl(e, t, n) {
		e.lanes |= t;
		var r = e.alternate;
		r !== null && (r.lanes |= t), _a(e.return, t, n);
	}
	function nl(e) {
		for (var t = null; e !== null;) {
			var n = e.alternate;
			n !== null && Ro(n) === null && (t = e), e = e.sibling;
		}
		return t;
	}
	function rl(e, t, n, r, i, a) {
		var o = e.memoizedState;
		o === null ? e.memoizedState = {
			isBackwards: t,
			rendering: null,
			renderingStartTime: 0,
			last: r,
			tail: n,
			tailMode: i,
			treeForkCount: a
		} : (o.isBackwards = t, o.rendering = null, o.renderingStartTime = 0, o.last = r, o.tail = n, o.tailMode = i, o.treeForkCount = a);
	}
	function il(e) {
		var t = e.child;
		for (e.child = null; t !== null;) {
			var n = t.sibling;
			t.sibling = e.child, e.child = t, t = n;
		}
	}
	function al(e, t, n) {
		var r = t.pendingProps, i = r.revealOrder, a = r.tail;
		r = r.children;
		var o = Fo.current;
		if (t.flags & 128) return Io(t, o), null;
		var s = !!(o & 2);
		if (s ? (o = o & 1 | 2, t.flags |= 128) : o &= 1, Io(t, o), i === "backwards" && e !== null ? (il(e), Mc(e, t, r, n), il(e)) : Mc(e, t, r, n), r = U ? Ui : 0, !s && e !== null && e.flags & 128) e: for (e = t.child; e !== null;) {
			if (e.tag === 13) e.memoizedState !== null && tl(e, n, t);
			else if (e.tag === 19) tl(e, n, t);
			else if (e.child !== null) {
				e.child.return = e, e = e.child;
				continue;
			}
			if (e === t) break;
			for (; e.sibling === null;) {
				if (e.return === null || e.return === t) break e;
				e = e.return;
			}
			e.sibling.return = e.return, e = e.sibling;
		}
		switch (i) {
			case "backwards":
				n = nl(t.child), n === null ? (i = t.child, t.child = null) : (i = n.sibling, n.sibling = null, il(t)), rl(t, !0, i, null, a, r);
				break;
			case "unstable_legacy-backwards":
				for (n = null, i = t.child, t.child = null; i !== null;) {
					if (e = i.alternate, e !== null && Ro(e) === null) {
						t.child = i;
						break;
					}
					e = i.sibling, i.sibling = n, n = i, i = e;
				}
				rl(t, !0, n, null, a, r);
				break;
			case "together":
				rl(t, !1, null, null, void 0, r);
				break;
			case "independent":
				t.memoizedState = null;
				break;
			default: n = nl(t.child), n === null ? (i = t.child, t.child = null) : (i = n.sibling, n.sibling = null), rl(t, !1, i, n, a, r);
		}
		return t.child;
	}
	function ol(e, t, n) {
		var r = t.pendingProps;
		return ha(t, t.type, r.value), Mc(e, t, r.children, n), t.child;
	}
	function sl(e, t, n) {
		if (e !== null && (t.dependencies = e.dependencies), od |= t.lanes, (n & t.childLanes) === 0) {
			if (e !== null) {
				if (ya(e, t, n, !1), (n & t.childLanes) === 0) return null;
			} else return null;
		}
		if (e !== null && t.child !== e.child) throw Error(s(153));
		if (t.child !== null) {
			for (e = t.child, n = ji(e, e.pendingProps), t.child = n, n.return = t; e.sibling !== null;) e = e.sibling, n = n.sibling = ji(e, e.pendingProps), n.return = t;
			n.sibling = null;
		}
		return t.child;
	}
	function cl(e, t) {
		return (e.lanes & t) !== 0 || (e = e.dependencies, !!(e !== null && ba(e)));
	}
	function ll(e, t, n) {
		switch (t.tag) {
			case 3:
				we(t, t.stateNode.containerInfo), ha(t, Oa, e.memoizedState.cache), la();
				break;
			case 27:
			case 5:
				Ee(t);
				break;
			case 4:
				we(t, t.stateNode.containerInfo);
				break;
			case 10:
				ha(t, t.type, t.memoizedProps.value);
				break;
			case 31:
				if (t.memoizedState !== null) return t.flags |= 128, jo(t), null;
				break;
			case 13:
				var r = t.memoizedState;
				if (r !== null) {
					if (r.dehydrated !== null) return Ao(t), t.flags |= 128, null;
					r = ya(e, t, n, !1);
					var i = t.child.childLanes;
					return r || (n & i) !== 0 ? Xc(e, t, n) : (Ao(t), e = sl(e, t, n), e === null ? null : e.sibling);
				}
				Ao(t);
				break;
			case 19:
				if (t.flags & 128) return al(e, t, n);
				if (i = !!(e.flags & 128), r = (n & t.childLanes) !== 0, r ||= (ya(e, t, n, !1), (n & t.childLanes) !== 0), i) {
					if (r) return al(e, t, n);
					t.flags |= 128;
				}
				if (i = t.memoizedState, i !== null && (i.rendering = null, i.tail = null, i.lastEffect = null), Io(t, Fo.current), r) break;
				return null;
			case 22: return t.lanes = 0, Ic(e, t, n, t.pendingProps);
			case 24: ha(t, Oa, e.memoizedState.cache);
		}
		return sl(e, t, n);
	}
	function ul(e, t, n) {
		if (e !== null) {
			if (e.memoizedProps !== t.pendingProps) jc = !0;
			else {
				if (!cl(e, n) && !(t.flags & 128)) return jc = !1, ll(e, t, n);
				jc = !!(e.flags & 131072);
			}
		} else jc = !1, U && t.flags & 1048576 && Xi(t, Ui, t.index);
		switch (t.lanes = 0, t.tag) {
			case 16:
				e: {
					var r = t.pendingProps;
					if (e = Qa(t.elementType), t.type = e, typeof e == "function") Ai(e) ? (r = bc(e, r), t.tag = 1, t = Gc(null, t, e, r, n)) : (t.tag = 0, t = Uc(null, t, e, r, n));
					else {
						if (e != null) {
							var i = e.$$typeof;
							if (i === A) {
								t.tag = 11, t = Nc(null, t, e, r, n);
								break e;
							}
							if (i === M) {
								t.tag = 14, t = Pc(null, t, e, r, n);
								break e;
							}
							if (i === k) {
								t.tag = 10, t.type = e, t = ol(null, t, n);
								break e;
							}
						}
						throw t = me(e) || e, Error(s(306, t, ""));
					}
				}
				return t;
			case 0: return Uc(e, t, t.type, t.pendingProps, n);
			case 1: return r = t.type, i = bc(r, t.pendingProps), Gc(e, t, r, i, n);
			case 3:
				e: {
					if (we(t, t.stateNode.containerInfo), e === null) throw Error(s(387));
					r = t.pendingProps;
					var a = t.memoizedState;
					i = a.element, po(e, t), bo(t, r, null, n);
					var o = t.memoizedState;
					if (r = o.cache, ha(t, Oa, r), r !== a.cache && va(t, [Oa], n, !0), yo(), r = o.element, a.isDehydrated) {
						if (a = {
							element: r,
							isDehydrated: !1,
							cache: o.cache
						}, t.updateQueue.baseState = a, t.memoizedState = a, t.flags & 256) {
							t = Kc(e, t, r, n);
							break e;
						}
						if (r !== i) {
							i = zi(Error(s(424)), t), da(i), t = Kc(e, t, r, n);
							break e;
						}
						for (e = t.stateNode.containerInfo, e = e.nodeType === 9 ? e.body : e.nodeName === "HTML" ? e.ownerDocument.body : e, ta = lm(e.firstChild), ea = t, U = !0, na = null, ra = !0, n = lo(t, null, r, n), t.child = n; n;) n.flags = n.flags & -3 | 0x8001000, n = n.sibling;
					} else {
						if (la(), r === i) {
							t = sl(e, t, n);
							break e;
						}
						Mc(e, t, r, n);
					}
					t = t.child;
				}
				return t;
			case 26: return Hc(e, t), e === null ? (n = Nm(t.type, null, t.pendingProps, null)) ? t.memoizedState = n : U || (t.stateNode = fp(t.type, t.pendingProps, Se.current, t)) : t.memoizedState = Nm(t.type, e.memoizedProps, t.pendingProps, e.memoizedState), null;
			case 27: return Ee(t), e === null && U && (r = t.stateNode = hm(t.type, t.pendingProps, Se.current), ea = t, ra = !0, i = ta, Sp(t.type) ? (um = i, ta = lm(r.firstChild)) : ta = i), Mc(e, t, t.pendingProps.children, n), Hc(e, t), e === null && (t.flags |= 4194304), t.child;
			case 5: return e === null && U && ((i = r = ta) && (r = rm(r, t.type, t.pendingProps, ra), r === null ? i = !1 : (t.stateNode = r, ea = t, ta = lm(r.firstChild), ra = !1, i = !0)), i || aa(t)), Ee(t), i = t.type, a = t.pendingProps, o = e === null ? null : e.memoizedProps, r = a.children, pp(i, a) ? r = null : o !== null && pp(i, o) && (t.flags |= 32), t.memoizedState !== null && (i = Xo(e, t, $o, null, null, n), sh._currentValue = i), Hc(e, t), Mc(e, t, r, n), t.child;
			case 6: return e === null && U && ((e = n = ta) && (n = im(n, t.pendingProps, ra), n === null ? e = !1 : (t.stateNode = n, ea = t, ta = null, e = !0)), e || aa(t)), null;
			case 13: return Xc(e, t, n);
			case 4: return we(t, t.stateNode.containerInfo), r = t.pendingProps, e === null ? t.child = co(t, null, r, n) : Mc(e, t, r, n), t.child;
			case 11: return Nc(e, t, t.type, t.pendingProps, n);
			case 7: return r = t.pendingProps, Hc(e, t), Mc(e, t, r, n), t.child;
			case 8:
			case 12: return Mc(e, t, t.pendingProps.children, n), t.child;
			case 10: return ol(e, t, n);
			case 9: return i = t.type._context, r = t.pendingProps.children, xa(t), i = Sa(i), r = r(i), t.flags |= 1, Mc(e, t, r, n), t.child;
			case 14: return Pc(e, t, t.type, t.pendingProps, n);
			case 15: return Fc(e, t, t.type, t.pendingProps, n);
			case 19: return al(e, t, n);
			case 31: return Vc(e, t, n);
			case 22: return Ic(e, t, n, t.pendingProps);
			case 24: return xa(t), r = Sa(Oa), e === null ? (i = Ua(), i === null && (i = $u, a = ka(), i.pooledCache = a, a.refCount++, a !== null && (i.pooledCacheLanes |= n), i = a), t.memoizedState = {
				parent: r,
				cache: i
			}, fo(t), ha(t, Oa, i)) : ((e.lanes & n) !== 0 && (po(e, t), bo(t, null, null, n), yo()), i = e.memoizedState, a = t.memoizedState, i.parent === r ? (r = a.cache, ha(t, Oa, r), r !== i.cache && va(t, [Oa], n, !0)) : (i = {
				parent: r,
				cache: r
			}, t.memoizedState = i, t.lanes === 0 && (t.memoizedState = t.updateQueue.baseState = i), ha(t, Oa, r))), Mc(e, t, t.pendingProps.children, n), t.child;
			case 30: return t.stateNode === null && (t.stateNode = {
				autoName: null,
				paired: null,
				clones: null,
				ref: null
			}), r = t.pendingProps, r.name != null && r.name !== "auto" ? t.flags |= e === null ? 18882560 : 18874368 : U && Zi(t), e !== null && e.memoizedProps.name !== r.name ? t.flags |= 4194816 : Hc(e, t), Mc(e, t, r.children, n), t.child;
			case 29: throw t.pendingProps;
		}
		throw Error(s(156, t.tag));
	}
	function dl(e) {
		e.flags |= 4;
	}
	function fl(e, t, n, r, i) {
		var a;
		if ((a = !!(e.mode & 32)) && (a = n === null ? Jm(t, r) : Jm(t, r) && (r.src !== n.src || r.srcSet !== n.srcSet)), a) {
			if (e.flags |= 16777216, (i & 335544128) === i) {
				if (e.stateNode.complete) e.flags |= 8192;
				else if (Ud()) e.flags |= 8192;
				else throw $a = Ya, qa;
			}
		} else e.flags &= -16777217;
	}
	function pl(e, t) {
		if (t.type !== "stylesheet" || t.state.loading & 4) e.flags &= -16777217;
		else if (e.flags |= 16777216, !Ym(t)) {
			if (Ud()) e.flags |= 8192;
			else throw $a = Ya, qa;
		}
	}
	function ml(e, t) {
		t !== null && (e.flags |= 4), e.flags & 16384 && (t = e.tag === 22 ? 536870912 : lt(), e.lanes |= t, ud |= t);
	}
	function hl(e, t) {
		if (!U) switch (e.tailMode) {
			case "visible": break;
			case "collapsed":
				for (var n = e.tail, r = null; n !== null;) n.alternate !== null && (r = n), n = n.sibling;
				r === null ? t || e.tail === null ? e.tail = null : e.tail.sibling = null : r.sibling = null;
				break;
			default:
				for (t = e.tail, n = null; t !== null;) t.alternate !== null && (n = t), t = t.sibling;
				n === null ? e.tail = null : n.sibling = null;
		}
	}
	function gl(e) {
		var t = e.alternate !== null && e.alternate.child === e.child, n = 0, r = 0;
		if (t) for (var i = e.child; i !== null;) n |= i.lanes | i.childLanes, r |= i.subtreeFlags & 0x47f00000, r |= i.flags & 0x47f00000, i.return = e, i = i.sibling;
		else for (i = e.child; i !== null;) n |= i.lanes | i.childLanes, r |= i.subtreeFlags, r |= i.flags, i.return = e, i = i.sibling;
		return e.subtreeFlags |= r, e.childLanes = n, t;
	}
	function _l(e, t, n) {
		var r = t.pendingProps;
		switch (Qi(t), t.tag) {
			case 16:
			case 15:
			case 0:
			case 11:
			case 7:
			case 8:
			case 12:
			case 9:
			case 14:
			case 1: return gl(t), null;
			case 3: return n = t.stateNode, r = null, e !== null && (r = e.memoizedState.cache), t.memoizedState.cache !== r && (t.flags |= 2048), ga(Oa), Te(), n.pendingContext && (n.context = n.pendingContext, n.pendingContext = null), (e === null || e.child === null) && (ca(t) ? dl(t) : e === null || e.memoizedState.isDehydrated && !(t.flags & 256) || (t.flags |= 1024, ua())), gl(t), null;
			case 26:
				var i = t.type, a = t.memoizedState;
				return e === null ? (dl(t), a === null ? (gl(t), fl(t, i, null, r, n)) : (gl(t), pl(t, a))) : a ? a === e.memoizedState ? (gl(t), t.flags &= -16777217) : (dl(t), gl(t), pl(t, a)) : (e = e.memoizedProps, e !== r && dl(t), gl(t), fl(t, i, e, r, n)), null;
			case 27:
				if (De(t), n = Se.current, i = t.type, e !== null && t.stateNode != null) e.memoizedProps !== r && dl(t);
				else {
					if (!r) {
						if (t.stateNode === null) throw Error(s(166));
						return gl(t), t.subtreeFlags &= -33554433, null;
					}
					e = be.current, ca(t) ? oa(t, e) : (e = hm(i, r, n), t.stateNode = e, dl(t));
				}
				return gl(t), t.subtreeFlags &= -33554433, null;
			case 5:
				if (De(t), i = t.type, e !== null && t.stateNode != null) e.memoizedProps !== r && dl(t);
				else {
					if (!r) {
						if (t.stateNode === null) throw Error(s(166));
						return gl(t), t.subtreeFlags &= -33554433, null;
					}
					if (a = be.current, ca(t)) oa(t, a);
					else {
						var o = lp(Se.current);
						switch (a) {
							case 1:
								a = o.createElementNS("http://www.w3.org/2000/svg", i);
								break;
							case 2:
								a = o.createElementNS("http://www.w3.org/1998/Math/MathML", i);
								break;
							default: switch (i) {
								case "svg":
									a = o.createElementNS("http://www.w3.org/2000/svg", i);
									break;
								case "math":
									a = o.createElementNS("http://www.w3.org/1998/Math/MathML", i);
									break;
								case "script":
									a = o.createElement("div"), a.innerHTML = "<script><\/script>", a = a.removeChild(a.firstChild);
									break;
								case "select":
									a = typeof r.is == "string" ? o.createElement("select", { is: r.is }) : o.createElement("select"), r.multiple ? a.multiple = !0 : r.size && (a.size = r.size);
									break;
								default: a = typeof r.is == "string" ? o.createElement(i, { is: r.is }) : o.createElement(i);
							}
						}
						a[bt] = t, a[xt] = r;
						e: for (o = t.child; o !== null;) {
							if (o.tag === 5 || o.tag === 6) a.appendChild(o.stateNode);
							else if (o.tag !== 4 && o.tag !== 27 && o.child !== null) {
								o.child.return = o, o = o.child;
								continue;
							}
							if (o === t) break;
							for (; o.sibling === null;) {
								if (o.return === null || o.return === t) break e;
								o = o.return;
							}
							o.sibling.return = o.return, o = o.sibling;
						}
						switch (t.stateNode = a, np(a, i, r), i) {
							case "button":
							case "input":
							case "select":
							case "textarea":
								r = !!r.autoFocus;
								break;
							case "img":
								r = !0;
								break;
							default: r = !1;
						}
						r && dl(t);
					}
				}
				return gl(t), t.subtreeFlags &= -33554433, fl(t, t.type, e === null ? null : e.memoizedProps, t.pendingProps, n), null;
			case 6:
				if (e && t.stateNode != null) e.memoizedProps !== r && dl(t);
				else {
					if (typeof r != "string" && t.stateNode === null) throw Error(s(166));
					if (e = Se.current, ca(t)) {
						if (e = t.stateNode, n = t.memoizedProps, r = null, i = ea, i !== null) switch (i.tag) {
							case 27:
							case 5: r = i.memoizedProps;
						}
						e[bt] = t, e = !!(e.nodeValue === n || r !== null && !0 === r.suppressHydrationWarning || ep(e.nodeValue, n)), e || aa(t, !0);
					} else e = lp(e).createTextNode(r), e[bt] = t, t.stateNode = e;
				}
				return gl(t), null;
			case 31:
				if (n = t.memoizedState, e === null || e.memoizedState !== null) {
					if (r = ca(t), n !== null) {
						if (e === null) {
							if (!r) throw Error(s(318));
							if (e = t.memoizedState, e = e === null ? null : e.dehydrated, !e) throw Error(s(557));
							e[bt] = t;
						} else la(), !(t.flags & 128) && (t.memoizedState = null), t.flags |= 4;
						gl(t), e = !1;
					} else n = ua(), e !== null && e.memoizedState !== null && (e.memoizedState.hydrationErrors = n), e = !0;
					if (!e) return t.flags & 256 ? (Po(t), t) : (Po(t), null);
					if (t.flags & 128) throw Error(s(558));
				}
				return gl(t), null;
			case 13:
				if (r = t.memoizedState, e === null || e.memoizedState !== null && e.memoizedState.dehydrated !== null) {
					if (i = ca(t), r !== null && r.dehydrated !== null) {
						if (e === null) {
							if (!i) throw Error(s(318));
							if (i = t.memoizedState, i = i === null ? null : i.dehydrated, !i) throw Error(s(317));
							i[bt] = t;
						} else la(), !(t.flags & 128) && (t.memoizedState = null), t.flags |= 4;
						gl(t), i = !1;
					} else i = ua(), e !== null && e.memoizedState !== null && (e.memoizedState.hydrationErrors = i), i = !0;
					if (!i) return t.flags & 256 ? (Po(t), t) : (Po(t), null);
				}
				return Po(t), t.flags & 128 ? (t.lanes = n, t) : (n = r !== null, e = e !== null && e.memoizedState !== null, n && (r = t.child, i = null, r.alternate !== null && r.alternate.memoizedState !== null && r.alternate.memoizedState.cachePool !== null && (i = r.alternate.memoizedState.cachePool.pool), a = null, r.memoizedState !== null && r.memoizedState.cachePool !== null && (a = r.memoizedState.cachePool.pool), a !== i && (r.flags |= 2048)), n !== e && n && (t.child.flags |= 8192), ml(t, t.updateQueue), gl(t), null);
			case 4: return Te(), e === null && Wf(t.stateNode.containerInfo), t.flags |= 67108864, gl(t), null;
			case 10: return ga(t.type), gl(t), null;
			case 19:
				if (Lo(t), r = t.memoizedState, r === null) return gl(t), null;
				if (i = !!(t.flags & 128), a = r.rendering, a === null) {
					if (i) hl(r, !1);
					else {
						if (ad !== 0 || e !== null && e.flags & 128) for (e = t.child; e !== null;) {
							if (a = Ro(e), a !== null) {
								for (t.flags |= 128, hl(r, !1), e = a.updateQueue, t.updateQueue = e, ml(t, e), t.subtreeFlags = 0, e = n, n = t.child; n !== null;) Mi(n, e), n = n.sibling;
								return Io(t, Fo.current & 1 | 2), U && Yi(t, r.treeForkCount), t.child;
							}
							e = e.sibling;
						}
						r.tail !== null && Be() > gd && (t.flags |= 128, i = !0, hl(r, !1), t.lanes = 4194304);
					}
				} else {
					if (!i) {
						if (e = Ro(a), e !== null) {
							if (t.flags |= 128, i = !0, e = e.updateQueue, t.updateQueue = e, ml(t, e), hl(r, !0), r.tail === null && r.tailMode !== "collapsed" && r.tailMode !== "visible" && !a.alternate && !U) return gl(t), null;
						} else 2 * Be() - r.renderingStartTime > gd && n !== 536870912 && (t.flags |= 128, i = !0, hl(r, !1), t.lanes = 4194304);
					}
					r.isBackwards ? (a.sibling = t.child, t.child = a) : (e = r.last, e === null ? t.child = a : e.sibling = a, r.last = a);
				}
				if (r.tail !== null) {
					e = r.tail;
					e: {
						for (n = e; n !== null;) {
							if (n.alternate !== null) {
								n = !1;
								break e;
							}
							n = n.sibling;
						}
						n = !0;
					}
					return r.rendering = e, r.tail = e.sibling, r.renderingStartTime = Be(), e.sibling = null, a = Fo.current, a = i ? a & 1 | 2 : a & 1, r.tailMode === "visible" || r.tailMode === "collapsed" || !n || U ? Io(t, a) : (n = a, R(Oo, t), R(Fo, n), ko === null && (ko = t)), U && Yi(t, r.treeForkCount), e;
				}
				return gl(t), null;
			case 22:
			case 23: return Po(t), Do(), r = t.memoizedState !== null, e === null ? r && (t.flags |= 8192) : e.memoizedState !== null !== r && (t.flags |= 8192), r ? n & 536870912 && !(t.flags & 128) && (gl(t), t.subtreeFlags & 6 && (t.flags |= 8192)) : gl(t), n = t.updateQueue, n !== null && ml(t, n.retryQueue), n = null, e !== null && e.memoizedState !== null && e.memoizedState.cachePool !== null && (n = e.memoizedState.cachePool.pool), r = null, t.memoizedState !== null && t.memoizedState.cachePool !== null && (r = t.memoizedState.cachePool.pool), r !== n && (t.flags |= 2048), e !== null && ye(Ha), null;
			case 24: return n = null, e !== null && (n = e.memoizedState.cache), t.memoizedState.cache !== n && (t.flags |= 2048), ga(Oa), gl(t), null;
			case 25: return null;
			case 30: return t.flags |= 33554432, gl(t), null;
		}
		throw Error(s(156, t.tag));
	}
	function vl(e, t) {
		switch (Qi(t), t.tag) {
			case 1: return e = t.flags, e & 65536 ? (t.flags = e & -65537 | 128, t) : null;
			case 3: return ga(Oa), Te(), e = t.flags, e & 65536 && !(e & 128) ? (t.flags = e & -65537 | 128, t) : null;
			case 26:
			case 27:
			case 5: return De(t), null;
			case 31:
				if (t.memoizedState !== null) {
					if (Po(t), t.alternate === null) throw Error(s(340));
					la();
				}
				return e = t.flags, e & 65536 ? (t.flags = e & -65537 | 128, t) : null;
			case 13:
				if (Po(t), e = t.memoizedState, e !== null && e.dehydrated !== null) {
					if (t.alternate === null) throw Error(s(340));
					la();
				}
				return e = t.flags, e & 65536 ? (t.flags = e & -65537 | 128, t) : null;
			case 19: return Lo(t), e = t.flags, e & 65536 ? (t.flags = e & -65537 | 128, e = t.memoizedState, e !== null && (e.rendering = null, e.tail = null), t.flags |= 4, t) : null;
			case 4: return Te(), null;
			case 10: return ga(t.type), null;
			case 22:
			case 23: return Po(t), Do(), e !== null && ye(Ha), e = t.flags, e & 65536 ? (t.flags = e & -65537 | 128, t) : null;
			case 24: return ga(Oa), null;
			default: return null;
		}
	}
	function yl(e, t) {
		switch (Qi(t), t.tag) {
			case 3:
				ga(Oa), Te();
				break;
			case 26:
			case 27:
			case 5:
				De(t);
				break;
			case 4:
				Te();
				break;
			case 31:
				t.memoizedState !== null && Po(t);
				break;
			case 13:
				Po(t);
				break;
			case 19:
				Lo(t);
				break;
			case 10:
				ga(t.type);
				break;
			case 22:
			case 23:
				Po(t), Do(), e !== null && ye(Ha);
				break;
			case 24: ga(Oa);
		}
	}
	function bl(e, t) {
		try {
			var n = t.updateQueue, r = n === null ? null : n.lastEffect;
			if (r !== null) {
				var i = r.next;
				n = i;
				do {
					if ((n.tag & e) === e) {
						r = void 0;
						var a = n.create, o = n.inst;
						r = a(), o.destroy = r;
					}
					n = n.next;
				} while (n !== i);
			}
		} catch (e) {
			Z(t, t.return, e);
		}
	}
	function xl(e, t, n) {
		try {
			var r = t.updateQueue, i = r === null ? null : r.lastEffect;
			if (i !== null) {
				var a = i.next;
				r = a;
				do {
					if ((r.tag & e) === e) {
						var o = r.inst, s = o.destroy;
						if (s !== void 0) {
							o.destroy = void 0, i = t;
							var c = n, l = s;
							try {
								l();
							} catch (e) {
								Z(i, c, e);
							}
						}
					}
					r = r.next;
				} while (r !== a);
			}
		} catch (e) {
			Z(t, t.return, e);
		}
	}
	function Sl(e) {
		var t = e.updateQueue;
		if (t !== null) {
			var n = e.stateNode;
			try {
				So(t, n);
			} catch (t) {
				Z(e, e.return, t);
			}
		}
	}
	function Cl(e, t, n) {
		n.props = bc(e.type, e.memoizedProps), n.state = e.memoizedState;
		try {
			n.componentWillUnmount();
		} catch (n) {
			Z(e, t, n);
		}
	}
	function wl(e, t) {
		try {
			var n = e.ref;
			if (n !== null) {
				switch (e.tag) {
					case 26:
					case 27:
					case 5:
						var r = e.stateNode;
						break;
					case 30:
						var i = e.stateNode, a = mi(e.memoizedProps, i);
						(i.ref === null || i.ref.name !== a) && (i.ref = Pp(a)), r = i.ref;
						break;
					case 7:
						if (e.stateNode === null) {
							var o = new Fp(e);
							h(e.child, !1, Qp, o, void 0, void 0), e.stateNode = o;
						}
						r = e.stateNode;
						break;
					default: r = e.stateNode;
				}
				typeof n == "function" ? e.refCleanup = n(r) : n.current = r;
			}
		} catch (n) {
			Z(e, t, n);
		}
	}
	function Tl(e, t) {
		var n = e.ref, r = e.refCleanup;
		if (n !== null) {
			if (typeof r == "function") try {
				r();
			} catch (n) {
				Z(e, t, n);
			} finally {
				e.refCleanup = null, e = e.alternate, e != null && (e.refCleanup = null);
			}
			else if (typeof n == "function") try {
				n(null);
			} catch (n) {
				Z(e, t, n);
			}
			else n.current = null;
		}
	}
	function El(e, t) {
		if ((e.tag === 5 || e.tag === 27 || e.tag === 6) && e.alternate === null && t !== null) for (var n = 0; n < t.length; n++) em(e.stateNode, t[n]);
	}
	function Dl(e) {
		for (var t = e.return; t !== null && (Al(t) && em(e.stateNode, t.stateNode), !kl(t));) t = t.return;
	}
	function Ol(e) {
		for (var t = e.return; t !== null && (Al(t) && tm(e.stateNode, t.stateNode), !kl(t));) t = t.return;
	}
	function kl(e) {
		return e.tag === 5 || e.tag === 3 || e.tag === 27;
	}
	function Al(e) {
		return e && e.tag === 7 && e.stateNode !== null;
	}
	function jl(e) {
		var t = e.type, n = e.memoizedProps, r = e.stateNode;
		try {
			switch (t) {
				case "button":
				case "input":
				case "select":
				case "textarea":
					n.autoFocus && r.focus();
					break;
				case "img": n.src ? r.src = n.src : n.srcSet && (r.srcset = n.srcSet);
			}
		} catch (t) {
			Z(e, e.return, t);
		}
	}
	function Ml(e, t, n) {
		try {
			var r = e.stateNode;
			ip(r, e.type, n, t), r[xt] = t;
		} catch (t) {
			Z(e, e.return, t);
		}
	}
	function Nl(e) {
		return e.tag === 5 || e.tag === 3 || e.tag === 26 || e.tag === 27 && Sp(e.type) || e.tag === 4;
	}
	function Pl(e) {
		e: for (;;) {
			for (; e.sibling === null;) {
				if (e.return === null || Nl(e.return)) return null;
				e = e.return;
			}
			for (e.sibling.return = e.return, e = e.sibling; e.tag !== 5 && e.tag !== 6 && e.tag !== 18;) {
				if (e.tag === 27 && Sp(e.type) || e.flags & 2 || e.child === null || e.tag === 4) continue e;
				e.child.return = e, e = e.child;
			}
			if (!(e.flags & 2)) return e.stateNode;
		}
	}
	function Fl(e, t, n, r) {
		var i = e.tag;
		if (i === 5 || i === 6) i = e.stateNode, t ? (n.nodeType === 9 ? n.body : n.nodeName === "HTML" ? n.ownerDocument.body : n).insertBefore(i, t) : (t = n.nodeType === 9 ? n.body : n.nodeName === "HTML" ? n.ownerDocument.body : n, t.appendChild(i), n = n._reactRootContainer, n != null || t.onclick !== null || (t.onclick = hn)), El(e, r), H = !0;
		else if (i !== 4 && (i === 27 && (El(e, r), r = null, Sp(e.type) && (n = e.stateNode, t = null)), e = e.child, e !== null)) for (Fl(e, t, n, r), e = e.sibling; e !== null;) Fl(e, t, n, r), e = e.sibling;
	}
	function Il(e, t, n, r) {
		var i = e.tag;
		if (i === 5 || i === 6) i = e.stateNode, t ? n.insertBefore(i, t) : n.appendChild(i), El(e, r), H = !0;
		else if (i !== 4 && (i === 27 && (El(e, r), r = null, Sp(e.type) && (n = e.stateNode)), e = e.child, e !== null)) for (Il(e, t, n, r), e = e.sibling; e !== null;) Il(e, t, n, r), e = e.sibling;
	}
	function Ll(e) {
		var t = e.stateNode, n = e.memoizedProps;
		try {
			for (var r = e.type, i = t.attributes; i.length;) t.removeAttributeNode(i[0]);
			np(t, r, n), t[bt] = e, t[xt] = n;
		} catch (t) {
			Z(e, e.return, t);
		}
	}
	var Rl = !1, zl = null;
	function Bl(e) {
		(e.tag === 30 || e.subtreeFlags & 33554432) && (Rl = !0);
	}
	var Vl = null;
	function Hl() {
		var e = Vl;
		return Vl = null, e;
	}
	var Ul = 0;
	function Wl(e, t, n, r, i) {
		return Ul = 0, Gl(e.child, t, n, r, i);
	}
	function Gl(e, t, n, r, i) {
		for (var a = !1; e !== null;) {
			if (e.tag === 5) {
				var o = e.stateNode;
				if (r !== null) {
					var s = Op(o);
					r.push(s), s.view && (a = !0);
				} else a || Op(o).view && (a = !0);
				Rl = !0, Tp(o, Ul === 0 ? t : t + "_" + Ul, n), Ul++;
			} else e.tag === 22 && e.memoizedState !== null || e.tag === 30 && i || Gl(e.child, t, n, r, i) && (a = !0);
			e = e.sibling;
		}
		return a;
	}
	function Kl(e, t) {
		for (; e !== null;) e.tag === 5 ? Ep(e.stateNode, e.memoizedProps) : e.tag === 22 && e.memoizedState !== null || e.tag === 30 && t || Kl(e.child, t), e = e.sibling;
	}
	function ql(e) {
		if (e.subtreeFlags & 18874368) for (e = e.child; e !== null;) {
			if ((e.tag !== 22 || e.memoizedState === null) && (ql(e), e.tag === 30 && e.flags & 18874368 && e.stateNode.paired)) {
				var t = e.memoizedProps;
				if (t.name == null || t.name === "auto") throw Error(s(544));
				var n = t.name;
				t = gi(t.default, t.share), t !== "none" && (Wl(e, n, t, null, !1) || Kl(e.child, !1));
			}
			e = e.sibling;
		}
	}
	function Jl(e, t) {
		if (e.tag === 30) {
			var n = e.stateNode, r = e.memoizedProps, i = mi(r, n), a = gi(r.default, n.paired ? r.share : r.enter);
			a === "none" ? ql(e) : Wl(e, i, a, null, !1) ? (ql(e), n.paired || t || Nd(e, r.onEnter)) : Kl(e.child, !1);
		} else if (e.subtreeFlags & 33554432) for (e = e.child; e !== null;) Jl(e, t), e = e.sibling;
		else ql(e);
	}
	function Yl(e) {
		if (zl !== null && zl.size !== 0) {
			var t = zl;
			if (e.subtreeFlags & 18874368) for (e = e.child; e !== null;) {
				if (e.tag !== 22 || e.memoizedState === null) {
					if (e.tag === 30 && e.flags & 18874368) {
						var n = e.memoizedProps, r = n.name;
						if (r != null && r !== "auto") {
							var i = t.get(r);
							if (i !== void 0) {
								var a = gi(n.default, n.share);
								if (a !== "none" && (Wl(e, r, a, null, !1) ? (a = e.stateNode, i.paired = a, a.paired = i, Nd(e, n.onShare)) : Kl(e.child, !1)), t.delete(r), t.size === 0) break;
							}
						}
					}
					Yl(e);
				}
				e = e.sibling;
			}
		}
	}
	function Xl(e) {
		if (e.tag === 30) {
			var t = e.memoizedProps, n = mi(t, e.stateNode), r = zl === null ? void 0 : zl.get(n), i = gi(t.default, r === void 0 ? t.exit : t.share);
			i !== "none" && (Wl(e, n, i, null, !1) ? r === void 0 ? Nd(e, t.onExit) : (i = e.stateNode, r.paired = i, i.paired = r, zl.delete(n), Nd(e, t.onShare)) : Kl(e.child, !1)), zl !== null && Yl(e);
		} else if (e.subtreeFlags & 33554432) for (e = e.child; e !== null;) Xl(e), e = e.sibling;
		else zl !== null && Yl(e);
	}
	function Zl(e) {
		for (e = e.child; e !== null;) {
			if (e.tag === 30) {
				var t = e.memoizedProps, n = mi(t, e.stateNode);
				t = gi(t.default, t.update), e.flags &= -5, t !== "none" && Wl(e, n, t, e.memoizedState = [], !1);
			} else e.subtreeFlags & 33554432 && Zl(e);
			e = e.sibling;
		}
	}
	function Ql(e) {
		if (e.subtreeFlags & 18874368) for (e = e.child; e !== null;) {
			if (e.tag !== 22 || e.memoizedState === null) {
				if (e.tag === 30 && e.flags & 18874368) {
					var t = e.stateNode;
					t.paired !== null && (t.paired = null, Kl(e.child, !1));
				}
				Ql(e);
			}
			e = e.sibling;
		}
	}
	function $l(e) {
		if (e.tag === 30) e.stateNode.paired = null, Kl(e.child, !1), Ql(e);
		else if (e.subtreeFlags & 33554432) for (e = e.child; e !== null;) $l(e), e = e.sibling;
		else Ql(e);
	}
	function eu(e) {
		for (e = e.child; e !== null;) e.tag === 30 ? Kl(e.child, !1) : e.subtreeFlags & 33554432 && eu(e), e = e.sibling;
	}
	function tu(e, t, n, r, i, a, o) {
		for (var s = !1; t !== null;) {
			if (t.tag === 5) {
				var c = t.stateNode;
				if (a !== null && Ul < a.length) {
					var l = a[Ul], u = Op(c);
					(l.view || u.view) && (s = !0);
					var d;
					if (d = !(e.flags & 4)) {
						if (u.clip) d = !0;
						else {
							d = l.rect;
							var f = u.rect;
							d = d.y !== f.y || d.x !== f.x || d.height !== f.height || d.width !== f.width;
						}
					}
					d && (e.flags |= 4), u.abs ? u = !l.abs : (l = l.rect, u = u.rect, u = l.height !== u.height || l.width !== u.width), u && (e.flags |= 32);
				} else e.flags |= 32;
				e.flags & 4 && Tp(c, Ul === 0 ? n : n + "_" + Ul, i), s && e.flags & 4 || (Vl === null && (Vl = []), Vl.push(c, Ul === 0 ? r : r + "_" + Ul, t.memoizedProps)), Ul++;
			} else (t.tag !== 22 || t.memoizedState === null) && (t.tag === 30 && o ? e.flags |= t.flags & 32 : tu(e, t.child, n, r, i, a, o) && (s = !0));
			t = t.sibling;
		}
		return s;
	}
	function nu(e, t) {
		for (e = e.child; e !== null;) {
			if (e.tag === 30) {
				var n = e.memoizedProps, r = e.stateNode, i = mi(n, r), a = gi(n.default, n.update);
				if (t) {
					r = r.clones;
					var o = r === null ? null : r.map(kp);
				} else o = e.memoizedState, e.memoizedState = null;
				r = e;
				var s = e.child;
				Ul = 0, i = tu(r, s, i, i, a, o, !1), e.flags & 4 && i && (t || Nd(e, n.onUpdate));
			} else e.subtreeFlags & 33554432 && nu(e, t);
			e = e.sibling;
		}
	}
	var ru = !1, K = !1, iu = !1, au = !1, ou = typeof WeakSet == "function" ? WeakSet : Set, su = null, cu = !1, lu = !1, uu = !1, du = !1;
	function fu(e, t, n) {
		if (e = e.containerInfo, sp = gh, e = Wr(e), Gr(e)) {
			if ("selectionStart" in e) var r = {
				start: e.selectionStart,
				end: e.selectionEnd
			};
			else e: {
				r = (r = e.ownerDocument) && r.defaultView || window;
				var i = r.getSelection && r.getSelection();
				if (i && i.rangeCount !== 0) {
					r = i.anchorNode;
					var a = i.anchorOffset, o = i.focusNode;
					i = i.focusOffset;
					try {
						r.nodeType, o.nodeType;
					} catch {
						r = null;
						break e;
					}
					var s = 0, c = -1, l = -1, u = 0, d = 0, f = e, p = null;
					t: for (;;) {
						for (var m; f !== r || a !== 0 && f.nodeType !== 3 || (c = s + a), f !== o || i !== 0 && f.nodeType !== 3 || (l = s + i), f.nodeType === 3 && (s += f.nodeValue.length), (m = f.firstChild) !== null;) p = f, f = m;
						for (;;) {
							if (f === e) break t;
							if (p === r && ++u === a && (c = s), p === o && ++d === i && (l = s), (m = f.nextSibling) !== null) break;
							f = p, p = f.parentNode;
						}
						f = m;
					}
					r = c === -1 || l === -1 ? null : {
						start: c,
						end: l
					};
				} else r = null;
			}
			r ||= {
				start: 0,
				end: 0
			};
		} else r = null;
		for (cp = {
			focusedElem: e,
			selectionRange: r
		}, gh = !1, n = (n & 335544064) === n, su = t, t = n ? 9270 : 1024; su !== null;) {
			if (e = su, n && (r = e.deletions, r !== null)) for (a = 0; a < r.length; a++) n && Xl(r[a]);
			if (e.alternate === null && e.flags & 2) n && Bl(e), pu(n);
			else {
				if (e.tag === 22) {
					if (r = e.alternate, e.memoizedState !== null) {
						r !== null && r.memoizedState === null && n && Xl(r), pu(n);
						continue;
					}
					if (r !== null && r.memoizedState !== null) {
						n && Bl(e), pu(n);
						continue;
					}
				}
				r = e.child, (e.subtreeFlags & t) !== 0 && r !== null ? (r.return = e, su = r) : (n && Zl(e), pu(n));
			}
		}
		zl = null;
	}
	function pu(e) {
		for (; su !== null;) {
			var t = su, n = e, r = t.alternate, i = t.flags;
			switch (t.tag) {
				case 0:
				case 11:
				case 15: break;
				case 1:
					if (i & 1024 && r !== null) {
						n = void 0, i = r.memoizedProps, r = r.memoizedState;
						var a = t.stateNode;
						try {
							var o = bc(t.type, i);
							n = a.getSnapshotBeforeUpdate(o, r), a.__reactInternalSnapshotBeforeUpdate = n;
						} catch (e) {
							Z(t, t.return, e);
						}
					}
					break;
				case 3:
					if (i & 1024) {
						if (r = t.stateNode.containerInfo, n = r.nodeType, n === 9) nm(r);
						else if (n === 1) switch (r.nodeName) {
							case "HEAD":
							case "HTML":
							case "BODY":
								nm(r);
								break;
							default: r.textContent = "";
						}
					}
					break;
				case 5:
				case 26:
				case 27:
				case 6:
				case 4:
				case 17: break;
				case 30:
					n && r !== null && (n = mi(r.memoizedProps, r.stateNode), i = t.memoizedProps, i = gi(i.default, i.update), i !== "none" && Wl(r, n, i, r.memoizedState = [], !0));
					break;
				default: if (i & 1024) throw Error(s(163));
			}
			if (r = t.sibling, r !== null) {
				r.return = t.return, su = r;
				break;
			}
			su = t.return;
		}
	}
	function mu(e, t, n) {
		var r = n.flags;
		switch (n.tag) {
			case 0:
			case 11:
			case 15:
				Pu(e, n), r & 4 && bl(5, n);
				break;
			case 1:
				if (Pu(e, n), r & 4) {
					if (e = n.stateNode, t === null) try {
						e.componentDidMount();
					} catch (e) {
						Z(n, n.return, e);
					}
					else {
						var i = bc(n.type, t.memoizedProps);
						t = t.memoizedState;
						try {
							e.componentDidUpdate(i, t, e.__reactInternalSnapshotBeforeUpdate);
						} catch (e) {
							Z(n, n.return, e);
						}
					}
				}
				r & 64 && Sl(n), r & 512 && wl(n, n.return);
				break;
			case 3:
				if (Pu(e, n), r & 64 && (e = n.updateQueue, e !== null)) {
					if (t = null, n.child !== null) switch (n.child.tag) {
						case 27:
						case 5:
						case 1: t = n.child.stateNode;
					}
					try {
						So(e, t);
					} catch (e) {
						Z(n, n.return, e);
					}
				}
				break;
			case 27: t === null && r & 4 && Ll(n);
			case 26:
			case 5:
				Pu(e, n), t === null && r & 4 && jl(n), r & 512 && wl(n, n.return);
				break;
			case 12:
				Pu(e, n);
				break;
			case 31:
				Pu(e, n), r & 4 && Cu(e, n);
				break;
			case 13:
				Pu(e, n), r & 4 && wu(e, n), r & 64 && (e = n.memoizedState, e !== null && (e = e.dehydrated, e !== null && (n = _f.bind(null, n), cm(e, n))));
				break;
			case 22:
				if (r = n.memoizedState !== null || ru, !r) {
					var a = t !== null && t.memoizedState !== null || K;
					t = ru, i = K, ru = r, (K = a) && !i ? (r = 2, n.subtreeFlags & 8772 && (r |= 1), Iu(e, n, r)) : Pu(e, n), ru = t, K = i;
				}
				break;
			case 30:
				Pu(e, n), r & 512 && wl(n, n.return);
				break;
			case 7: r & 512 && wl(n, n.return);
			default: Pu(e, n);
		}
	}
	function hu(e, t) {
		for (e = e.child; e !== null;) gu(e, t), e = e.sibling;
	}
	function gu(e, t) {
		switch (e.tag) {
			case 5:
			case 26:
				try {
					var n = e.stateNode;
					if (t) {
						var r = n.style;
						typeof r.setProperty == "function" ? r.setProperty("display", "none", "important") : r.display = "none";
					} else {
						var i = e.stateNode, a = e.memoizedProps.style, o = a != null && a.hasOwnProperty("display") ? a.display : null;
						i.style.display = o == null || typeof o == "boolean" ? "" : ("" + o).trim();
					}
				} catch (t) {
					Z(e, e.return, t);
				}
				_u(e, t);
				break;
			case 6:
				try {
					e.stateNode.nodeValue = t ? "" : e.memoizedProps, H = !0;
				} catch (t) {
					Z(e, e.return, t);
				}
				break;
			case 18:
				try {
					var s = e.stateNode;
					t ? wp(s, !0) : wp(e.stateNode, !1);
				} catch (t) {
					Z(e, e.return, t);
				}
				break;
			case 22:
			case 23:
				e.memoizedState === null && hu(e, t);
				break;
			default: hu(e, t);
		}
	}
	function _u(e, t) {
		if (e.subtreeFlags & 67108864) for (e = e.child; e !== null;) {
			e: {
				var n = e, r = t;
				switch (n.tag) {
					case 4:
						gu(n, r);
						break e;
					case 22:
						n.memoizedState === null && _u(n, r);
						break e;
					default: _u(n, r);
				}
			}
			e = e.sibling;
		}
	}
	function vu(e) {
		var t = e.alternate;
		t !== null && (e.alternate = null, vu(t)), e.child = null, e.deletions = null, e.sibling = null, e.tag === 5 && (t = e.stateNode, t !== null && kt(t)), e.stateNode = null, e.return = null, e.dependencies = null, e.memoizedProps = null, e.memoizedState = null, e.pendingProps = null, e.stateNode = null, e.updateQueue = null;
	}
	var yu = null, bu = !1;
	function xu(e, t, n) {
		for (n = n.child; n !== null;) Su(e, t, n), n = n.sibling;
	}
	function Su(e, t, n) {
		if (Ye && typeof Ye.onCommitFiberUnmount == "function") try {
			Ye.onCommitFiberUnmount(Je, n);
		} catch {}
		switch (n.tag) {
			case 26:
				K || Tl(n, t), xu(e, t, n), n.memoizedState ? n.memoizedState.count-- : n.stateNode && !K && (n = n.stateNode, n.parentNode.removeChild(n));
				break;
			case 27:
				K || Tl(n, t), Ol(n);
				var r = yu, i = bu;
				Sp(n.type) && (yu = n.stateNode, bu = !1), xu(e, t, n), gm(n.stateNode, n.type, n.memoizedProps), yu = r, bu = i;
				break;
			case 5: K || Tl(n, t), Ol(n);
			case 6:
				if (n.tag === 6 && Ol(n), r = yu, i = bu, yu = null, xu(e, t, n), yu = r, bu = i, yu !== null) {
					if (bu) try {
						(yu.nodeType === 9 ? yu.body : yu.nodeName === "HTML" ? yu.ownerDocument.body : yu).removeChild(n.stateNode), H = !0;
					} catch (e) {
						Z(n, t, e);
					}
					else try {
						yu.removeChild(n.stateNode), H = !0;
					} catch (e) {
						Z(n, t, e);
					}
				}
				break;
			case 18:
				yu !== null && (bu ? (e = yu, Cp(e.nodeType === 9 ? e.body : e.nodeName === "HTML" ? e.ownerDocument.body : e, n.stateNode), Hh(e)) : Cp(yu, n.stateNode));
				break;
			case 4:
				r = yu, i = bu, yu = n.stateNode.containerInfo, bu = !0, xu(e, t, n), yu = r, bu = i;
				break;
			case 0:
			case 11:
			case 14:
			case 15:
				xl(2, n, t), K || xl(4, n, t), xu(e, t, n);
				break;
			case 1:
				K || (Tl(n, t), r = n.stateNode, typeof r.componentWillUnmount == "function" && Cl(n, t, r)), xu(e, t, n);
				break;
			case 21:
				xu(e, t, n);
				break;
			case 22:
				K = (r = K) || n.memoizedState !== null, xu(e, t, n), K = r;
				break;
			case 30:
				Tl(n, t), xu(e, t, n);
				break;
			case 7:
				K || Tl(n, t), xu(e, t, n);
				break;
			default: xu(e, t, n);
		}
	}
	function Cu(e, t) {
		if (t.memoizedState === null && (e = t.alternate, e !== null && (e = e.memoizedState, e !== null))) {
			e = e.dehydrated;
			try {
				Hh(e);
			} catch (e) {
				Z(t, t.return, e);
			}
		}
	}
	function wu(e, t) {
		if (t.memoizedState === null && (e = t.alternate, e !== null && (e = e.memoizedState, e !== null && (e = e.dehydrated, e !== null)))) try {
			Hh(e);
		} catch (e) {
			Z(t, t.return, e);
		}
	}
	function Tu(e) {
		switch (e.tag) {
			case 31:
			case 13:
			case 19:
				var t = e.stateNode;
				return t === null && (t = e.stateNode = new ou()), t;
			case 22: return e = e.stateNode, t = e._retryCache, t === null && (t = e._retryCache = new ou()), t;
			default: throw Error(s(435, e.tag));
		}
	}
	function Eu(e, t) {
		var n = Tu(e);
		t.forEach(function(t) {
			if (!n.has(t)) {
				n.add(t);
				var r = vf.bind(null, e, t);
				t.then(r, r);
			}
		});
	}
	function Du(e, t, n) {
		var r = t.deletions;
		if (r !== null) for (var i = 0; i < r.length; i++) {
			var a = r[i], o = e, c = t, l = c;
			e: for (; l !== null;) {
				switch (l.tag) {
					case 27:
						if (Sp(l.type)) {
							yu = l.stateNode, bu = !1;
							break e;
						}
						break;
					case 5:
						yu = l.stateNode, bu = !1;
						break e;
					case 3:
					case 4:
						yu = l.stateNode.containerInfo, bu = !0;
						break e;
				}
				l = l.return;
			}
			if (yu === null) throw Error(s(160));
			Su(o, c, a), yu = null, bu = !1, o = a.alternate, o !== null && (o.return = null), a.return = null;
		}
		if (t.subtreeFlags & 13886) for (t = t.child; t !== null;) ku(t, e, n), t = t.sibling;
	}
	var Ou = null;
	function ku(e, t, n) {
		var r = e.alternate, i = e.flags;
		switch (e.tag) {
			case 0:
			case 11:
			case 14:
			case 15:
				if (i & 4 && (r = e.updateQueue, r = r === null ? null : r.events, r !== null)) for (var a = 0; a < r.length; a++) {
					var o = r[a];
					o.ref.impl = o.nextImpl;
				}
				Du(t, e, n), Au(e), i & 4 && (xl(3, e, e.return), bl(3, e), xl(5, e, e.return));
				break;
			case 1:
				Du(t, e, n), Au(e), i & 512 && (K || r === null || Tl(r, r.return)), i & 64 && ru && (e = e.updateQueue, e !== null && (t = e.callbacks, t !== null && (n = e.shared.hiddenCallbacks, e.shared.hiddenCallbacks = n === null ? t : n.concat(t))));
				break;
			case 26:
				if (a = Ou, Du(t, e, n), Au(e), i & 512 && (K || r === null || Tl(r, r.return)), i & 4) {
					if (i = r === null ? null : r.memoizedState, n = e.memoizedState, r === null) {
						if (n === null) {
							if (e.stateNode === null) {
								if (ru) e.stateNode = fp(e.type, e.memoizedProps, t.containerInfo, e);
								else {
									e: {
										t = e.type, n = e.memoizedProps, i = a.ownerDocument || a;
										t: switch (t) {
											case "title":
												r = i.getElementsByTagName("title")[0], (!r || r[Dt] || r[bt] || r.namespaceURI === "http://www.w3.org/2000/svg" || r.hasAttribute("itemprop")) && (r = i.createElement(t), i.head.insertBefore(r, i.querySelector("head > title"))), np(r, t, n), r[bt] = e, V(r), t = r;
												break e;
											case "link":
												if (a = Gm("link", "href", i).get(t + (n.href || ""))) {
													for (o = 0; o < a.length; o++) if (r = a[o], r.getAttribute("href") === (n.href == null || n.href === "" ? null : n.href) && r.getAttribute("rel") === (n.rel == null ? null : n.rel) && r.getAttribute("title") === (n.title == null ? null : n.title) && r.getAttribute("crossorigin") === (n.crossOrigin == null ? null : n.crossOrigin)) {
														a.splice(o, 1);
														break t;
													}
												}
												r = i.createElement(t), np(r, t, n), i.head.appendChild(r);
												break;
											case "meta":
												if (a = Gm("meta", "content", i).get(t + (n.content || ""))) {
													for (o = 0; o < a.length; o++) if (r = a[o], r.getAttribute("content") === (n.content == null ? null : "" + n.content) && r.getAttribute("name") === (n.name == null ? null : n.name) && r.getAttribute("property") === (n.property == null ? null : n.property) && r.getAttribute("http-equiv") === (n.httpEquiv == null ? null : n.httpEquiv) && r.getAttribute("charset") === (n.charSet == null ? null : n.charSet)) {
														a.splice(o, 1);
														break t;
													}
												}
												r = i.createElement(t), np(r, t, n), i.head.appendChild(r);
												break;
											default: throw Error(s(468, t));
										}
										r[bt] = e, V(r), t = r;
									}
									e.stateNode = t;
								}
							} else ru || Km(a, e.type, e.stateNode);
						} else e.stateNode = Bm(a, n, e.memoizedProps);
					} else i === n ? n === null && e.stateNode !== null && Ml(e, e.memoizedProps, r.memoizedProps) : (i === null ? (t = r.stateNode, t === null || K || t.parentNode.removeChild(t)) : i.count--, n === null ? ru || Km(a, e.type, e.stateNode) : Bm(a, n, e.memoizedProps));
				}
				break;
			case 27:
				Du(t, e, n), Au(e), i & 512 && (K || r === null || Tl(r, r.return)), r !== null && i & 4 && Ml(e, e.memoizedProps, r.memoizedProps);
				break;
			case 5:
				if (a = iu, iu = !1, Du(t, e, n), iu = a, Au(e), i & 512 && (K || r === null || Tl(r, r.return)), e.flags & 32) {
					t = e.stateNode;
					try {
						sn(t, ""), H = !0;
					} catch (t) {
						Z(e, e.return, t);
					}
				}
				i & 4 && e.stateNode != null && (t = e.memoizedProps, Ml(e, t, r === null ? t : r.memoizedProps)), i & 1024 && (au = !0);
				break;
			case 6:
				if (Du(t, e, n), Au(e), i & 4) {
					if (e.stateNode === null) throw Error(s(162));
					t = e.memoizedProps, n = e.stateNode;
					try {
						n.nodeValue = t, H = !0;
					} catch (t) {
						Z(e, e.return, t);
					}
				}
				break;
			case 3:
				if (H = !1, Wm = null, a = Ou, Ou = bm(t.containerInfo), Du(t, e, n), Ou = a, Au(e), i & 4 && r !== null && r.memoizedState.isDehydrated) try {
					Hh(t.containerInfo);
				} catch (t) {
					Z(e, e.return, t);
				}
				au && (au = !1, ju(e)), H = !1;
				break;
			case 4:
				i = iu, iu = ru, r = Ut(), a = Ou, Ou = bm(e.stateNode.containerInfo), Du(t, e, n), Au(e), Ou = a, H && lu && (uu = !0), H = r, iu = i;
				break;
			case 12:
				Du(t, e, n), Au(e);
				break;
			case 31:
				Du(t, e, n), Au(e), i & 4 && (t = e.updateQueue, t !== null && (e.updateQueue = null, Eu(e, t)));
				break;
			case 13:
				Du(t, e, n), Au(e), e.child.flags & 8192 && e.memoizedState !== null != (r !== null && r.memoizedState !== null) && (md = Be()), i & 4 && (t = e.updateQueue, t !== null && (e.updateQueue = null, Eu(e, t)));
				break;
			case 22:
				a = e.memoizedState !== null, o = r !== null && r.memoizedState !== null;
				var c = ru, l = K, u = iu;
				ru = c || a, iu = u || a, K = l || o, Du(t, e, n), K = l, iu = u, ru = c, Au(e), i & 8192 && (t = e.stateNode, t._visibility = a ? t._visibility & -2 : t._visibility | 1, !a || r === null || o || ru || K || (t = o || K, n = ru, r = K, ru = a || ru, K = t, Fu(e, 2), ru = n, K = r), !a && iu || hu(e, a)), i & 4 && (t = e.updateQueue, t !== null && (n = t.retryQueue, n !== null && (t.retryQueue = null, Eu(e, n))));
				break;
			case 19:
				Du(t, e, n), Au(e), i & 4 && (t = e.updateQueue, t !== null && (e.updateQueue = null, Eu(e, t)));
				break;
			case 30:
				i & 512 && (K || r === null || Tl(r, r.return)), i = Ut(), a = lu, o = (n & 335544064) === n, c = e.memoizedProps, lu = o && gi(c.default, c.update) !== "none", Du(t, e, n), Au(e), o && r !== null && H && (e.flags |= 4), lu = a, H = i;
				break;
			case 21: break;
			case 7: i & 512 && (K || r === null || Tl(r, r.return)), r && r.stateNode !== null && (r.stateNode._fragmentFiber = e);
			default: Du(t, e, n), Au(e);
		}
	}
	function Au(e) {
		var t = e.flags;
		if (t & 2) {
			try {
				for (var n, r = e.return; r !== null;) {
					if (Nl(r)) {
						n = r;
						break;
					}
					r = r.return;
				}
				r = null;
				for (var i = e.return; i !== null;) {
					if (Al(i)) {
						var a = i.stateNode;
						r === null ? r = [a] : r.push(a);
					}
					if (kl(i)) break;
					i = i.return;
				}
				var o = r;
				if (n == null) throw Error(s(160));
				switch (n.tag) {
					case 27:
						var c = n.stateNode;
						Il(e, Pl(e), c, o);
						break;
					case 5:
						var l = n.stateNode;
						n.flags & 32 && (sn(l, ""), n.flags &= -33), Il(e, Pl(e), l, o);
						break;
					case 3:
					case 4:
						var u = n.stateNode.containerInfo;
						Fl(e, Pl(e), u, o);
						break;
					default: throw Error(s(161));
				}
			} catch (t) {
				Z(e, e.return, t);
			}
			e.flags &= -3;
		}
		t & 4096 && (e.flags &= -4097);
	}
	function ju(e) {
		if (e.subtreeFlags & 1024) for (e = e.child; e !== null;) {
			var t = e;
			ju(t), t.tag === 5 && t.flags & 1024 && (t = t.stateNode, gh = !0, t.reset(), gh = !1), e = e.sibling;
		}
	}
	function Mu(e, t) {
		if (t.subtreeFlags & 9270) for (t = t.child; t !== null;) Nu(t, e), t = t.sibling;
		else nu(t, !1);
	}
	function Nu(e, t) {
		var n = e.alternate;
		if (n === null) Jl(e, !1);
		else switch (e.tag) {
			case 3:
				if (du = cu = !1, Hl(), Mu(t, e), !cu && !uu) {
					if (e = Vl, e !== null) for (var r = 0; r < e.length; r += 3) {
						n = e[r];
						var i = e[r + 1];
						Ep(n, e[r + 2]), n = n.ownerDocument.documentElement, n !== null && n.animate({
							opacity: [0, 0],
							pointerEvents: ["none", "none"]
						}, {
							duration: 0,
							fill: "forwards",
							pseudoElement: "::view-transition-group(" + i + ")"
						});
					}
					e = t.containerInfo, e = e.nodeType === 9 ? e.documentElement : e.ownerDocument.documentElement, e !== null && e.style.viewTransitionName === "" && (e.style.viewTransitionName = "none", e.animate({
						opacity: [0, 0],
						pointerEvents: ["none", "none"]
					}, {
						duration: 0,
						fill: "forwards",
						pseudoElement: "::view-transition-group(root)"
					}), e.animate({
						width: [0, 0],
						height: [0, 0]
					}, {
						duration: 0,
						fill: "forwards",
						pseudoElement: "::view-transition"
					})), du = !0;
				}
				Vl = null;
				break;
			case 5:
				Mu(t, e);
				break;
			case 4:
				r = cu, cu = !1, Mu(t, e), cu && (uu = !0), cu = r;
				break;
			case 22:
				e.memoizedState === null && (n.memoizedState === null ? Mu(t, e) : Jl(e, !1));
				break;
			case 30:
				r = cu, i = Hl(), cu = !1, Mu(t, e), cu && (e.flags |= 4);
				var a = e.memoizedProps, o = e.stateNode;
				t = mi(a, o), o = mi(n.memoizedProps, o);
				var s = gi(a.default, a.update);
				s === "none" ? t = !1 : (a = n.memoizedState, n.memoizedState = null, n = e.child, Ul = 0, t = tu(e, n, t, o, s, a, !0), Ul !== (a === null ? 0 : a.length) && (e.flags |= 32)), e.flags & 4 && t ? (Nd(e, e.memoizedProps.onUpdate), Vl = i) : i !== null && (i.push.apply(i, Vl), Vl = i), cu = e.flags & 32 ? !0 : r;
				break;
			default: Mu(t, e);
		}
	}
	function Pu(e, t) {
		if (t.subtreeFlags & 8772) for (t = t.child; t !== null;) mu(e, t.alternate, t), t = t.sibling;
	}
	function Fu(e, t) {
		for (e = e.child; e !== null;) {
			var n = e, r = t;
			switch (n.tag) {
				case 0:
				case 11:
				case 14:
				case 15:
					xl(4, n, n.return), Fu(n, r);
					break;
				case 1:
					Tl(n, n.return);
					var i = n.stateNode;
					typeof i.componentWillUnmount == "function" && Cl(n, n.return, i), Fu(n, r);
					break;
				case 27: r & 2 && gm(n.stateNode, n.type, n.memoizedProps);
				case 5:
					Tl(n, n.return), n.tag !== 5 && n.tag !== 27 || Ol(n), Fu(n, r);
					break;
				case 6:
					Ol(n);
					break;
				case 26:
					Tl(n, n.return), i = n.stateNode, n.memoizedState !== null || i === null || K || i.parentNode.removeChild(i), Fu(n, r);
					break;
				case 22:
					n.memoizedState === null && Fu(n, r);
					break;
				case 30:
					Tl(n, n.return), Fu(n, r);
					break;
				case 7: Tl(n, n.return);
				default: Fu(n, r);
			}
			e = e.sibling;
		}
	}
	function Iu(e, t, n) {
		for (n = t.subtreeFlags & 8772 ? n : n & -2, t = t.child; t !== null;) {
			var r = t.alternate, i = e, a = t, o = a.flags, s = !!(n & 1);
			switch (a.tag) {
				case 0:
				case 11:
				case 15:
					Iu(i, a, n), bl(4, a);
					break;
				case 1:
					if (Iu(i, a, n), r = a, i = r.stateNode, typeof i.componentDidMount == "function") try {
						i.componentDidMount();
					} catch (e) {
						Z(r, r.return, e);
					}
					if (r = a, i = r.updateQueue, i !== null) {
						var c = r.stateNode;
						try {
							var l = i.shared.hiddenCallbacks;
							if (l !== null) for (i.shared.hiddenCallbacks = null, i = 0; i < l.length; i++) xo(l[i], c);
						} catch (e) {
							Z(r, r.return, e);
						}
					}
					s && o & 64 && Sl(a), wl(a, a.return);
					break;
				case 27: n & 2 && Ll(a);
				case 5:
					a.tag !== 5 && a.tag !== 27 || Dl(a), Iu(i, a, n), s && r === null && o & 4 && jl(a), wl(a, a.return);
					break;
				case 6:
					Dl(a);
					break;
				case 26:
					c = a.stateNode, a.memoizedState !== null || c === null || ru || Km(bm(c.ownerDocument), a.type, c), Iu(i, a, n), s && r === null && o & 4 && jl(a), wl(a, a.return);
					break;
				case 12:
					Iu(i, a, n);
					break;
				case 31:
					Iu(i, a, n), s && o & 4 && Cu(i, a);
					break;
				case 13:
					Iu(i, a, n), s && o & 4 && wu(i, a);
					break;
				case 22:
					a.memoizedState === null && Iu(i, a, n), wl(a, a.return);
					break;
				case 30:
					Iu(i, a, n), wl(a, a.return);
					break;
				case 7: wl(a, a.return);
				default: Iu(i, a, n);
			}
			t = t.sibling;
		}
	}
	function Lu(e, t) {
		var n = null;
		e !== null && e.memoizedState !== null && e.memoizedState.cachePool !== null && (n = e.memoizedState.cachePool.pool), e = null, t.memoizedState !== null && t.memoizedState.cachePool !== null && (e = t.memoizedState.cachePool.pool), e !== n && (e != null && e.refCount++, n != null && Aa(n));
	}
	function Ru(e, t) {
		e = null, t.alternate !== null && (e = t.alternate.memoizedState.cache), t = t.memoizedState.cache, t !== e && (t.refCount++, e != null && Aa(e));
	}
	function zu(e, t, n, r) {
		var i = (n & 335544064) === n;
		if (t.subtreeFlags & (i ? 10262 : 10256)) for (t = t.child; t !== null;) Bu(e, t, n, r), t = t.sibling;
		else i && eu(t);
	}
	function Bu(e, t, n, r) {
		var i = (n & 335544064) === n;
		i && t.alternate === null && t.return !== null && t.return.alternate !== null && $l(t);
		var a = t.flags;
		switch (t.tag) {
			case 0:
			case 11:
			case 15:
				zu(e, t, n, r), a & 2048 && bl(9, t);
				break;
			case 1:
				zu(e, t, n, r);
				break;
			case 3:
				zu(e, t, n, r), i && du && (e = e.containerInfo, e = e.nodeType === 9 ? e.body : e.nodeName === "HTML" ? e.ownerDocument.body : e, e.style.viewTransitionName === "root" && (e.style.viewTransitionName = ""), e = e.ownerDocument.documentElement, e !== null && e.style.viewTransitionName === "none" && (e.style.viewTransitionName = "")), a & 2048 && (a = null, t.alternate !== null && (a = t.alternate.memoizedState.cache), t = t.memoizedState.cache, t !== a && (t.refCount++, a != null && Aa(a)));
				break;
			case 12:
				if (a & 2048) {
					zu(e, t, n, r), a = t.stateNode;
					try {
						var o = t.memoizedProps, s = o.id, c = o.onPostCommit;
						typeof c == "function" && c(s, t.alternate === null ? "mount" : "update", a.passiveEffectDuration, -0);
					} catch (e) {
						Z(t, t.return, e);
					}
				} else zu(e, t, n, r);
				break;
			case 31:
			case 13:
				zu(e, t, n, r);
				break;
			case 23: break;
			case 22:
				o = t.stateNode, s = t.alternate, t.memoizedState === null ? (i && s !== null && s.memoizedState !== null && $l(t), o._visibility & 2 ? zu(e, t, n, r) : (o._visibility |= 2, Vu(e, t, n, r, !!(t.subtreeFlags & 10256) || !1))) : (i && s !== null && s.memoizedState === null && $l(s), o._visibility & 2 ? zu(e, t, n, r) : Hu(e, t)), a & 2048 && Lu(s, t);
				break;
			case 24:
				zu(e, t, n, r), a & 2048 && Ru(t.alternate, t);
				break;
			case 30:
				i && (a = t.alternate, a !== null && (Kl(a.child, !0), Kl(t.child, !0))), zu(e, t, n, r);
				break;
			default: zu(e, t, n, r);
		}
	}
	function Vu(e, t, n, r, i) {
		for (i &&= !!(t.subtreeFlags & 10256) || !1, t = t.child; t !== null;) {
			var a = e, o = t, s = n, c = r, l = o.flags;
			switch (o.tag) {
				case 0:
				case 11:
				case 15:
					Vu(a, o, s, c, i), bl(8, o);
					break;
				case 23: break;
				case 22:
					var u = o.stateNode;
					o.memoizedState === null ? (u._visibility |= 2, Vu(a, o, s, c, i)) : u._visibility & 2 ? Vu(a, o, s, c, i) : Hu(a, o), i && l & 2048 && Lu(o.alternate, o);
					break;
				case 24:
					Vu(a, o, s, c, i), i && l & 2048 && Ru(o.alternate, o);
					break;
				default: Vu(a, o, s, c, i);
			}
			t = t.sibling;
		}
	}
	function Hu(e, t) {
		if (t.subtreeFlags & 10256) for (t = t.child; t !== null;) {
			var n = e, r = t, i = r.flags;
			switch (r.tag) {
				case 22:
					Hu(n, r), i & 2048 && Lu(r.alternate, r);
					break;
				case 24:
					Hu(n, r), i & 2048 && Ru(r.alternate, r);
					break;
				default: Hu(n, r);
			}
			t = t.sibling;
		}
	}
	var Uu = 8192;
	function Wu(e, t, n) {
		if (e.subtreeFlags & Uu) for (e = e.child; e !== null;) Gu(e, t, n), e = e.sibling;
	}
	function Gu(e, t, n) {
		switch (e.tag) {
			case 26:
				Wu(e, t, n), e.flags & Uu && (e.memoizedState === null ? (e = e.stateNode, (t & 335544128) === t && Zm(n, e)) : Qm(n, Ou, e.memoizedState, e.memoizedProps));
				break;
			case 5:
				Wu(e, t, n), e.flags & Uu && (e = e.stateNode, (t & 335544128) === t && Zm(n, e));
				break;
			case 3:
			case 4:
				var r = Ou;
				Ou = bm(e.stateNode.containerInfo), Wu(e, t, n), Ou = r;
				break;
			case 22:
				e.memoizedState === null && (r = e.alternate, r !== null && r.memoizedState !== null ? (r = Uu, Uu = 16777216, Wu(e, t, n), Uu = r) : Wu(e, t, n));
				break;
			case 30:
				if ((e.flags & Uu) !== 0 && (r = e.memoizedProps.name, r != null && r !== "auto")) {
					var i = e.stateNode;
					i.paired = null, zl === null && (zl = /* @__PURE__ */ new Map()), zl.set(r, i);
				}
				Wu(e, t, n);
				break;
			default: Wu(e, t, n);
		}
	}
	function Ku(e) {
		var t = e.alternate;
		if (t !== null && (e = t.child, e !== null)) {
			t.child = null;
			do
				t = e.sibling, e.sibling = null, e = t;
			while (e !== null);
		}
	}
	function qu(e) {
		var t = e.deletions;
		if (e.flags & 16) {
			if (t !== null) for (var n = 0; n < t.length; n++) {
				var r = t[n];
				su = r, Xu(r, e);
			}
			Ku(e);
		}
		if (e.subtreeFlags & 10256) for (e = e.child; e !== null;) Ju(e), e = e.sibling;
	}
	function Ju(e) {
		switch (e.tag) {
			case 0:
			case 11:
			case 15:
				qu(e), e.flags & 2048 && xl(9, e, e.return);
				break;
			case 3:
			case 12:
				qu(e);
				break;
			case 22:
				var t = e.stateNode;
				e.memoizedState !== null && t._visibility & 2 && (e.return === null || e.return.tag !== 13) ? (t._visibility &= -3, Yu(e)) : qu(e);
				break;
			default: qu(e);
		}
	}
	function Yu(e) {
		var t = e.deletions;
		if (e.flags & 16) {
			if (t !== null) for (var n = 0; n < t.length; n++) {
				var r = t[n];
				su = r, Xu(r, e);
			}
			Ku(e);
		}
		for (e = e.child; e !== null;) {
			switch (t = e, t.tag) {
				case 0:
				case 11:
				case 15:
					xl(8, t, t.return), Yu(t);
					break;
				case 22:
					n = t.stateNode, n._visibility & 2 && (n._visibility &= -3, Yu(t));
					break;
				default: Yu(t);
			}
			e = e.sibling;
		}
	}
	function Xu(e, t) {
		for (; su !== null;) {
			var n = su;
			switch (n.tag) {
				case 0:
				case 11:
				case 15:
					xl(8, n, t);
					break;
				case 23:
				case 22:
					if (n.memoizedState !== null && n.memoizedState.cachePool !== null) {
						var r = n.memoizedState.cachePool.pool;
						r != null && r.refCount++;
					}
					break;
				case 24: Aa(n.memoizedState.cache);
			}
			if (r = n.child, r !== null) r.return = n, su = r;
			else for (n = e; su !== null;) {
				r = su;
				var i = r.sibling, a = r.return;
				if (vu(r), r === n) {
					su = null;
					break;
				}
				if (i !== null) {
					i.return = a, su = i;
					break;
				}
				su = a;
			}
		}
	}
	var Zu = {
		getCacheForType: function(e) {
			var t = Sa(Oa), n = t.data.get(e);
			return n === void 0 && (n = e(), t.data.set(e, n)), n;
		},
		cacheSignal: function() {
			return Sa(Oa).controller.signal;
		}
	}, Qu = typeof WeakMap == "function" ? WeakMap : Map, q = 0, $u = null, J = null, Y = 0, X = 0, ed = null, td = !1, nd = !1, rd = !1, id = 0, ad = 0, od = 0, sd = 0, cd = 0, ld = 0, ud = 0, dd = null, fd = null, pd = !1, md = 0, hd = 0, gd = 1e400, _d = null, vd = null, yd = 0, bd = null, xd = null, Sd = 0, Cd = 0, wd = null, Td = null, Ed = null, Dd = null, Od = null, kd = 0, Ad = null;
	function jd() {
		return q & 2 && Y !== 0 ? Y & -Y : I.T === null ? _t() : Pf();
	}
	function Md() {
		if (ld === 0) {
			if (!(Y & 536870912) || U) {
				var e = nt;
				nt <<= 1, !(nt & 3932160) && (nt = 262144), ld = e;
			} else ld = 536870912;
		}
		return e = Oo.current, e !== null && (e.flags |= 32), ld;
	}
	function Nd(e, t) {
		if (t != null) {
			var n = e.stateNode, r = n.ref;
			r === null && (r = n.ref = Pp(mi(e.memoizedProps, n))), Dd === null && (Dd = []), Dd.push(t.bind(null, r));
		}
	}
	function Pd(e, t, n) {
		(e === $u && (X === 2 || X === 9) || e.cancelPendingCommit !== null) && (Vd(e, 0), Rd(e, Y, ld, !1)), B(e, n), q & 2 && e === $u || (e === $u && (!(q & 2) && (sd |= n), ad === 4 && Rd(e, Y, ld, !1)), Ef(e));
	}
	function Fd(e, t, n) {
		if (q & 6) throw Error(s(327));
		var r = !n && !(t & 127) && (t & e.expiredLanes) === 0 || ot(e, t), i = r ? Yd(e, t) : qd(e, t, !0), a = r;
		do {
			if (i === 0) {
				nd && !r && Rd(e, t, 0, !1);
				break;
			}
			if (n = e.current.alternate, a && !Ld(n)) i = qd(e, t, !1), a = !1;
			else {
				if (i === 2) {
					if (a = t, e.errorRecoveryDisabledLanes & a) var o = 0;
					else o = e.pendingLanes & -536870913, o = o === 0 ? o & 536870912 ? 536870912 : 0 : o;
					if (o !== 0) {
						t = o;
						e: {
							var c = e;
							i = dd;
							var l = c.current.memoizedState.isDehydrated;
							if (l && (Vd(c, o).flags |= 256), o = qd(c, o, !1), o !== 2 && o !== 6) {
								if (rd && !l) {
									c.errorRecoveryDisabledLanes |= a, sd |= a, i = 4;
									break e;
								}
								a = fd, fd = i, a !== null && (fd === null ? fd = a : fd.push.apply(fd, a));
							}
							i = o;
						}
						if (a = !1, i !== 2) continue;
					}
				}
				if (i === 1) {
					Vd(e, 0), Rd(e, t, 0, !0);
					break;
				}
				e: {
					switch (r = e, a = i) {
						case 0:
						case 1: throw Error(s(345));
						case 4: if ((t & 4194048) !== t && (t & 62914560) !== t) break;
						case 6:
							Rd(r, t, ld, !td);
							break e;
						case 2:
							fd = null;
							break;
						case 3:
						case 5: break;
						default: throw Error(s(329));
					}
					if ((t & 62914560) === t && (i = md + 300 - Be(), 10 < i)) {
						if (Rd(r, t, ld, !td), at(r, 0, !0) !== 0) break e;
						Sd = t, r.timeoutHandle = gp(Id.bind(null, r, n, fd, _d, pd, t, ld, sd, ud, td, a, "Throttled", -0, 0), i);
						break e;
					}
					Id(r, n, fd, _d, pd, t, ld, sd, ud, td, a, null, -0, 0);
				}
				break;
			}
		} while (1);
		Ef(e);
	}
	function Id(e, t, n, r, i, a, o, s, c, l, u, d, f, p) {
		e.timeoutHandle = -1;
		var m = t.subtreeFlags, h = (a & 335544064) === a;
		d = null, (h || m & 8192 || (m & 16785408) == 16785408) && (d = {
			stylesheets: null,
			count: 0,
			imgCount: 0,
			imgBytes: 0,
			suspenseyImages: [],
			waitingForImages: !0,
			waitingForViewTransition: !1,
			unsuspend: hn
		}, zl = null, Gu(t, a, d), h && (m = d, h = e.containerInfo, h = (h.nodeType === 9 ? h : h.ownerDocument).__reactViewTransition, h != null && (m.count++, m.waitingForViewTransition = !0, m = nh.bind(m), h.finished.then(m, m))), m = (a & 62914560) === a ? md - Be() : (a & 4194048) === a ? hd - Be() : 0, m = eh(d, m), m !== null) ? (Sd = a, e.cancelPendingCommit = m(nf.bind(null, e, t, a, n, r, i, o, s, c, l, u, d, null, f, p)), Rd(e, a, o, !l)) : nf(e, t, a, n, r, i, o, s, c, l, u, d);
	}
	function Ld(e) {
		for (var t = e;;) {
			var n = t.tag;
			if ((n === 0 || n === 11 || n === 15) && t.flags & 16384 && (n = t.updateQueue, n !== null && (n = n.stores, n !== null))) for (var r = 0; r < n.length; r++) {
				var i = n[r], a = i.getSnapshot;
				i = i.value;
				try {
					if (!Rr(a(), i)) return !1;
				} catch {
					return !1;
				}
			}
			if (n = t.child, t.subtreeFlags & 16384 && n !== null) n.return = t, t = n;
			else {
				if (t === e) break;
				for (; t.sibling === null;) {
					if (t.return === null || t.return === e) return !0;
					t = t.return;
				}
				t.sibling.return = t.return, t = t.sibling;
			}
		}
		return !0;
	}
	function Rd(e, t, n, r) {
		t = st(e, t), t &= ~cd, t &= ~sd, e.suspendedLanes |= t, e.pingedLanes &= ~t, r && (e.warmLanes |= t), r = e.expirationTimes;
		for (var i = t; 0 < i;) {
			var a = 31 - Ze(i), o = 1 << a;
			r[a] = -1, i &= ~o;
		}
		n !== 0 && ft(e, n, t);
	}
	function zd() {
		return q & 6 ? !0 : (Df(0, !1), !1);
	}
	function Bd() {
		if (J !== null) {
			if (X === 0) var e = J.return;
			else e = J, ma = pa = null, ns(e), no = null, ro = 0, e = J;
			for (; e !== null;) yl(e.alternate, e), e = e.return;
			J = null;
		}
	}
	function Vd(e, t) {
		var n = e.timeoutHandle;
		return n !== -1 && (e.timeoutHandle = -1, _p(n)), n = e.cancelPendingCommit, n !== null && (e.cancelPendingCommit = null, n()), Sd = 0, Bd(), $u = e, J = n = ji(e.current, null), Y = t, X = 0, ed = null, td = !1, nd = ot(e, t), rd = !1, ud = ld = cd = sd = od = ad = 0, fd = dd = null, pd = !1, id = st(e, t), xi(), n;
	}
	function Hd(e, t) {
		W = null, I.H = fc, t === Ka || t === Ja ? (t = eo(), X = 3) : t === qa ? (t = eo(), X = 4) : X = t === Ac ? 8 : typeof t == "object" && t && typeof t.then == "function" ? 6 : 1, ed = t, J === null && (ad = 1, wc(e, zi(t, e.current)));
	}
	function Ud() {
		var e = Oo.current;
		return e === null ? !0 : (Y & 4194048) === Y ? ko === null : (Y & 62914560) === Y || Y & 536870912 ? e === ko : !1;
	}
	function Wd() {
		var e = I.H;
		return I.H = fc, e === null ? fc : e;
	}
	function Gd() {
		var e = I.A;
		return I.A = Zu, e;
	}
	function Kd() {
		ad = 4, td || (Y & 4194048) !== Y && Oo.current !== null || (nd = !0), !(od & 0x7ffffff) && !(sd & 0x7ffffff) || $u === null || Rd($u, Y, ld, !1);
	}
	function qd(e, t, n) {
		var r = q;
		q |= 2;
		var i = Wd(), a = Gd();
		($u !== e || Y !== t) && (_d = null, Vd(e, t)), t = !1;
		var o = ad;
		e: do
			try {
				if (X !== 0 && J !== null) {
					var s = J, c = ed;
					switch (X) {
						case 8:
							Bd(), o = 6;
							break e;
						case 3:
						case 2:
						case 9:
						case 6:
							Oo.current === null && (t = !0);
							var l = X;
							if (X = 0, ed = null, $d(e, s, c, l), n && nd) {
								o = 0;
								break e;
							}
							break;
						default: l = X, X = 0, ed = null, $d(e, s, c, l);
					}
				}
				Jd(), o = ad;
				break;
			} catch (t) {
				Hd(e, t);
			}
		while (1);
		return t && e.shellSuspendCounter++, ma = pa = null, q = r, I.H = i, I.A = a, J === null && ($u = null, Y = 0, xi()), o;
	}
	function Jd() {
		for (; J !== null;) Zd(J);
	}
	function Yd(e, t) {
		var n = q;
		q |= 2;
		var r = Wd(), i = Gd();
		$u !== e || Y !== t ? (_d = null, gd = Be() + 500, Vd(e, t)) : nd = ot(e, t);
		e: do
			try {
				if (X !== 0 && J !== null) {
					t = J;
					var a = ed;
					t: switch (X) {
						case 1:
							X = 0, ed = null, $d(e, t, a, 1);
							break;
						case 2:
						case 9:
							if (Xa(a)) {
								X = 0, ed = null, Qd(t);
								break;
							}
							t = function() {
								X !== 2 && X !== 9 || $u !== e || (X = 7), Ef(e);
							}, a.then(t, t);
							break e;
						case 3:
							X = 7;
							break e;
						case 4:
							X = 5;
							break e;
						case 7:
							Xa(a) ? (X = 0, ed = null, Qd(t)) : (X = 0, ed = null, $d(e, t, a, 7));
							break;
						case 5:
							var o = null;
							switch (J.tag) {
								case 26: o = J.memoizedState;
								case 5:
								case 27:
									var c = J;
									if (o ? Ym(o) : c.stateNode.complete) {
										X = 0, ed = null;
										var l = c.sibling;
										if (l !== null) J = l;
										else {
											var u = c.return;
											u === null ? J = null : (J = u, ef(u));
										}
										break t;
									}
							}
							X = 0, ed = null, $d(e, t, a, 5);
							break;
						case 6:
							X = 0, ed = null, $d(e, t, a, 6);
							break;
						case 8:
							Bd(), ad = 6;
							break e;
						default: throw Error(s(462));
					}
				}
				Xd();
				break;
			} catch (t) {
				Hd(e, t);
			}
		while (1);
		return ma = pa = null, I.H = r, I.A = i, q = n, J === null ? ($u = null, Y = 0, xi(), ad) : 0;
	}
	function Xd() {
		for (; J !== null && !Re();) Zd(J);
	}
	function Zd(e) {
		var t = ul(e.alternate, e, id);
		e.memoizedProps = e.pendingProps, t === null ? ef(e) : J = t;
	}
	function Qd(e) {
		var t = e, n = t.alternate;
		switch (t.tag) {
			case 15:
			case 0:
				t = Wc(n, t, t.pendingProps, t.type, void 0, Y);
				break;
			case 11:
				t = Wc(n, t, t.pendingProps, t.type.render, t.ref, Y);
				break;
			case 5:
				ns(t);
				var r = t;
				r === ea && (U ? (sa(r), r.tag === 5 && r.stateNode != null && (ta = r.stateNode)) : (sa(r), U = !0));
			default: yl(n, t), t = J = Mi(t, id), t = ul(n, t, id);
		}
		e.memoizedProps = e.pendingProps, t === null ? ef(e) : J = t;
	}
	function $d(e, t, n, r) {
		ma = pa = null, ns(t), no = null, ro = 0;
		var i = t.return;
		try {
			if (kc(e, i, t, n, Y)) {
				ad = 1, wc(e, zi(n, e.current)), J = null;
				return;
			}
		} catch (t) {
			if (i !== null) throw J = i, t;
			ad = 1, wc(e, zi(n, e.current)), J = null;
			return;
		}
		t.flags & 32768 ? (U || r === 1 ? e = !0 : nd || Y & 536870912 ? e = !1 : (td = e = !0, (r === 2 || r === 9 || r === 3 || r === 6) && (r = Oo.current, r !== null && r.tag === 13 && (r.flags |= 16384))), tf(t, e)) : ef(t);
	}
	function ef(e) {
		var t = e;
		do {
			if (t.flags & 32768) {
				tf(t, td);
				return;
			}
			e = t.return;
			var n = _l(t.alternate, t, id);
			if (n !== null) {
				J = n;
				return;
			}
			if (t = t.sibling, t !== null) {
				J = t;
				return;
			}
			J = t = e;
		} while (t !== null);
		ad === 0 && (ad = 5);
	}
	function tf(e, t) {
		do {
			var n = vl(e.alternate, e);
			if (n !== null) {
				n.flags &= 32767, J = n;
				return;
			}
			if (n = e.return, n !== null && (n.flags |= 32768, n.subtreeFlags = 0, n.deletions = null), !t && (e = e.sibling, e !== null)) {
				J = e;
				return;
			}
			J = e = n;
		} while (e !== null);
		ad = 6, J = null;
	}
	function nf(e, t, n, r, i, a, o, c, l, u, d, f) {
		e.cancelPendingCommit = null;
		do
			df();
		while (yd !== 0);
		if (q & 6) throw Error(s(327));
		if (t !== null) {
			if (t === e.current) throw Error(s(177));
			e === $u && (J = $u = null, Y = 0), xd = t, bd = e, Sd = n, wd = i, Td = r, rf(e, t, n, o, c, l, f);
		}
	}
	function rf(e, t, n, r, i, a, o) {
		var s = t.lanes | t.childLanes;
		if (Cd = s, s |= bi, dt(e, n, s, r, i, a), Dd = null, (n & 335544064) === n ? (Od = Na(e), r = 10262) : (Od = null, r = 10256), (t.subtreeFlags & r) !== 0 || (t.flags & r) !== 0 ? (e.callbackNode = null, e.callbackPriority = 0, yf(We, function() {
			return ff(), null;
		})) : (e.callbackNode = null, e.callbackPriority = 0), Rl = !1, r = !!(t.flags & 13878), t.subtreeFlags & 13878 || r) {
			r = I.T, I.T = null, i = L.p, L.p = 2, a = q, q |= 4;
			try {
				fu(e, t, n);
			} finally {
				q = a, L.p = i, I.T = r;
			}
		}
		yd = 1, Rl ? Ed = Mp(o, e.containerInfo, Od, sf, cf, of, lf, ff, af, null, null) : (sf(), cf(), lf());
	}
	function af(e) {
		yd !== 0 && (0, bd.onRecoverableError)(e, { componentStack: null });
	}
	function of() {
		yd === 3 && (yd = 0, Nu(xd, bd), yd = 4);
	}
	function sf() {
		if (yd === 1) {
			yd = 0;
			var e = bd, t = xd, n = Sd, r = !!(t.flags & 13878);
			if (t.subtreeFlags & 13878 || r) {
				r = I.T, I.T = null;
				var i = L.p;
				L.p = 2;
				var a = q;
				q |= 4;
				try {
					lu = uu = !1, ku(t, e, n), n = cp;
					var o = Wr(e.containerInfo), s = n.focusedElem, c = n.selectionRange;
					if (o !== s && s && s.ownerDocument && Ur(s.ownerDocument.documentElement, s)) {
						if (c !== null && Gr(s)) {
							var l = c.start, u = c.end;
							if (u === void 0 && (u = l), "selectionStart" in s) s.selectionStart = l, s.selectionEnd = Math.min(u, s.value.length);
							else {
								var d = s.ownerDocument || document, f = d && d.defaultView || window;
								if (f.getSelection) {
									var p = f.getSelection(), m = s.textContent.length, h = Math.min(c.start, m), g = c.end === void 0 ? h : Math.min(c.end, m);
									!p.extend && h > g && (o = g, g = h, h = o);
									var _ = Hr(s, h), v = Hr(s, g);
									if (_ && v && (p.rangeCount !== 1 || p.anchorNode !== _.node || p.anchorOffset !== _.offset || p.focusNode !== v.node || p.focusOffset !== v.offset)) {
										var y = d.createRange();
										y.setStart(_.node, _.offset), p.removeAllRanges(), h > g ? (p.addRange(y), p.extend(v.node, v.offset)) : (y.setEnd(v.node, v.offset), p.addRange(y));
									}
								}
							}
						}
						for (d = [], p = s; p = p.parentNode;) p.nodeType === 1 && d.push({
							element: p,
							left: p.scrollLeft,
							top: p.scrollTop
						});
						for (typeof s.focus == "function" && s.focus(), s = 0; s < d.length; s++) {
							var b = d[s];
							b.element.scrollLeft = b.left, b.element.scrollTop = b.top;
						}
					}
					gh = !!sp, cp = sp = null;
				} finally {
					q = a, L.p = i, I.T = r;
				}
			}
			e.current = t, yd = 2;
		}
	}
	function cf() {
		if (yd === 2) {
			yd = 0;
			var e = bd, t = xd, n = !!(t.flags & 8772);
			if (t.subtreeFlags & 8772 || n) {
				n = I.T, I.T = null;
				var r = L.p;
				L.p = 2;
				var i = q;
				q |= 4;
				try {
					mu(e, t.alternate, t);
				} finally {
					q = i, L.p = r, I.T = n;
				}
			}
			yd = 3;
		}
	}
	function lf() {
		if (yd === 4 || yd === 3) {
			yd = 0;
			var e = Ed;
			Ed = null, ze();
			var t = bd, n = xd, r = Sd, i = Td, a = (r & 335544064) === r ? 10262 : 10256;
			if ((n.subtreeFlags & a) !== 0 || (n.flags & a) !== 0 ? yd = 5 : (yd = 0, xd = bd = null, uf(t, t.pendingLanes)), a = t.pendingLanes, a === 0 && (vd = null), gt(r), n = n.stateNode, Ye && typeof Ye.onCommitFiberRoot == "function") try {
				Ye.onCommitFiberRoot(Je, n, void 0, (n.current.flags & 128) == 128);
			} catch {}
			if (i !== null) {
				n = I.T, a = L.p, L.p = 2, I.T = null;
				try {
					for (var o = t.onRecoverableError, s = 0; s < i.length; s++) {
						var c = i[s];
						o(c.value, { componentStack: c.stack });
					}
				} finally {
					I.T = n, L.p = a;
				}
			}
			if (i = Dd, o = Od, Od = null, i !== null && (Dd = null, o === null && (o = []), e !== null)) for (c = 0; c < i.length; c++) n = (0, i[c])(o), n !== void 0 && e.finished.finally(n);
			Sd & 3 && df(), Ef(t), a = t.pendingLanes, r & 261930 && a & 42 ? t === Ad ? kd++ : (kd = 0, Ad = t) : (kd = 0, Ad = null), Df(0, !1);
		}
	}
	function uf(e, t) {
		(e.pooledCacheLanes &= t) === 0 && (t = e.pooledCache, t != null && (e.pooledCache = null, Aa(t)));
	}
	function df() {
		return Ed !== null && (Ed.skipTransition(), Ed = null), sf(), cf(), lf(), ff();
	}
	function ff() {
		if (yd !== 5) return !1;
		var e = bd, t = Cd;
		Cd = 0;
		var n = gt(Sd), r = I.T, i = L.p;
		try {
			L.p = 32 > n ? 32 : n, I.T = null, n = wd, wd = null;
			var a = bd, o = Sd;
			if (yd = 0, xd = bd = null, Sd = 0, q & 6) throw Error(s(331));
			var c = q;
			if (q |= 4, Ju(a.current), Bu(a, a.current, o, n), q = c, Df(0, !1), Ye && typeof Ye.onPostCommitFiberRoot == "function") try {
				Ye.onPostCommitFiberRoot(Je, a);
			} catch {}
			return !0;
		} finally {
			L.p = i, I.T = r, uf(e, t);
		}
	}
	function pf(e, t, n) {
		t = zi(n, t), t = Ec(e.stateNode, t, 2), e = ho(e, t, 2), e !== null && (B(e, 2), Ef(e));
	}
	function Z(e, t, n) {
		if (e.tag === 3) pf(e, e, n);
		else for (; t !== null;) {
			if (t.tag === 3) {
				pf(t, e, n);
				break;
			}
			if (t.tag === 1) {
				var r = t.stateNode;
				if (typeof t.type.getDerivedStateFromError == "function" || typeof r.componentDidCatch == "function" && (vd === null || !vd.has(r))) {
					e = zi(n, e), n = Dc(2), r = ho(t, n, 2), r !== null && (Oc(n, r, t, e), B(r, 2), Ef(r));
					break;
				}
			}
			t = t.return;
		}
	}
	function mf(e, t, n) {
		var r = e.pingCache;
		if (r === null) {
			r = e.pingCache = new Qu();
			var i = /* @__PURE__ */ new Set();
			r.set(t, i);
		} else i = r.get(t), i === void 0 && (i = /* @__PURE__ */ new Set(), r.set(t, i));
		i.has(n) || (rd = !0, i.add(n), e = hf.bind(null, e, t, n), t.then(e, e));
	}
	function hf(e, t, n) {
		var r = e.pingCache;
		r !== null && r.delete(t), e.pingedLanes |= e.suspendedLanes & n, e.warmLanes &= ~n, $u === e && (Y & n) === n && (ad === 4 || ad === 3 && (Y & 62914560) === Y && 300 > Be() - md ? q & 2 ? cd |= n : Vd(e, 0) : cd |= n, ud === Y && (ud = 0)), Ef(e);
	}
	function gf(e, t) {
		t === 0 && (t = lt()), e = wi(e, t), e !== null && (B(e, t), Ef(e));
	}
	function _f(e) {
		var t = e.memoizedState, n = 0;
		t !== null && (n = t.retryLane), gf(e, n);
	}
	function vf(e, t) {
		var n = 0;
		switch (e.tag) {
			case 31:
			case 13:
				var r = e.stateNode, i = e.memoizedState;
				i !== null && (n = i.retryLane);
				break;
			case 19:
				r = e.stateNode;
				break;
			case 22:
				r = e.stateNode._retryCache;
				break;
			default: throw Error(s(314));
		}
		r !== null && r.delete(t), gf(e, n);
	}
	function yf(e, t) {
		return Ie(e, t);
	}
	var bf = null, xf = null, Sf = !1, Cf = !1, wf = !1, Tf = 0;
	function Ef(e) {
		e !== xf && e.next === null && (xf === null ? bf = xf = e : xf = xf.next = e), Cf = !0, Sf || (Sf = !0, Nf());
	}
	function Df(e, t) {
		if (!wf && Cf) {
			wf = !0;
			do
				for (var n = !1, r = bf; r !== null;) {
					if (!t) {
						if (e !== 0) {
							var i = r.pendingLanes;
							if (i === 0) var a = 0;
							else {
								var o = r.suspendedLanes, s = r.pingedLanes;
								a = (1 << 31 - Ze(42 | e) + 1) - 1, a &= i & ~(o & ~s), a = a & 0xc000095 ? a & 0xc000095 | 1 : a ? a | 2 : 0;
							}
							a !== 0 && (n = !0, Mf(r, a));
						} else a = Y, a = at(r, r === $u ? a : 0, r.cancelPendingCommit !== null || r.timeoutHandle !== -1), !(a & 3) || ot(r, a) || (n = !0, Mf(r, a));
					}
					r = r.next;
				}
			while (n);
			wf = !1;
		}
	}
	function Of() {
		kf();
	}
	function kf() {
		Cf = Sf = !1;
		var e = 0;
		Tf !== 0 && hp() && (e = Tf);
		for (var t = Be(), n = null, r = bf; r !== null;) {
			var i = r.next, a = Af(r, t);
			a === 0 ? (r.next = null, n === null ? bf = i : n.next = i, i === null && (xf = n)) : (n = r, (e !== 0 || a & 3) && (Cf = !0)), r = i;
		}
		yd !== 0 && yd !== 5 || Df(e, !1), Tf !== 0 && (Tf = 0);
	}
	function Af(e, t) {
		for (var n = e.suspendedLanes, r = e.pingedLanes, i = e.expirationTimes, a = e.pendingLanes & -62914561; 0 < a;) {
			var o = 31 - Ze(a), s = 1 << o, c = i[o];
			c === -1 ? ((s & n) === 0 || (s & r) !== 0) && (i[o] = ct(s, t)) : c <= t && (e.expiredLanes |= s), a &= ~s;
		}
		if (t = $u, n = Y, n = at(e, e === t ? n : 0, e.cancelPendingCommit !== null || e.timeoutHandle !== -1), r = e.callbackNode, n === 0 || e === t && (X === 2 || X === 9) || e.cancelPendingCommit !== null) return r !== null && r !== null && Le(r), e.callbackNode = null, e.callbackPriority = 0;
		if (!(n & 3) || ot(e, n)) {
			if (t = n & -n, t === e.callbackPriority) return t;
			switch (r !== null && Le(r), gt(n)) {
				case 2:
				case 8:
					n = Ue;
					break;
				case 32:
					n = We;
					break;
				case 268435456:
					n = Ge;
					break;
				default: n = We;
			}
			return r = jf.bind(null, e), n = Ie(n, r), e.callbackPriority = t, e.callbackNode = n, t;
		}
		return r !== null && r !== null && Le(r), e.callbackPriority = 2, e.callbackNode = null, 2;
	}
	function jf(e, t) {
		if (yd !== 0 && yd !== 5) return e.callbackNode = null, e.callbackPriority = 0, null;
		var n = e.callbackNode;
		if (df() && e.callbackNode !== n) return null;
		var r = Y;
		return r = at(e, e === $u ? r : 0, e.cancelPendingCommit !== null || e.timeoutHandle !== -1), r === 0 ? null : (Fd(e, r, t), Af(e, Be()), e.callbackNode != null && e.callbackNode === n ? jf.bind(null, e) : null);
	}
	function Mf(e, t) {
		if (df()) return null;
		Fd(e, t, !0);
	}
	function Nf() {
		bp(function() {
			q & 6 ? Ie(He, Of) : kf();
		});
	}
	function Pf() {
		if (Tf === 0) {
			var e = Ia;
			e === 0 && (e = tt, tt <<= 1, !(tt & 261888) && (tt = 256)), Tf = e;
		}
		return Tf;
	}
	function Ff(e) {
		return e == null || typeof e == "symbol" || typeof e == "boolean" ? null : typeof e == "function" ? e : mn(e);
	}
	function If(e, t, n, r, i) {
		if (t === "submit" && n && n.stateNode === i) {
			var a = Ff((i[xt] || null).action), o = r.submitter;
			o && (t = (t = o[xt] || null) ? Ff(t.formAction) : o.getAttribute("formAction"), t !== null && (a = t, o = null));
			var s = new In("action", "action", null, r, i);
			e.push({
				event: s,
				listeners: [{
					instance: null,
					listener: function() {
						if (r.defaultPrevented) {
							if (Tf !== 0) {
								var e = new FormData(i, o);
								Qs(n, {
									pending: !0,
									data: e,
									method: i.method,
									action: a
								}, null, e);
							}
						} else typeof a == "function" && (s.preventDefault(), e = new FormData(i, o), Qs(n, {
							pending: !0,
							data: e,
							method: i.method,
							action: a
						}, a, e));
					},
					currentTarget: i
				}]
			});
		}
	}
	for (var Lf = 0; Lf < di.length; Lf++) {
		var Rf = di[Lf];
		fi(Rf.toLowerCase(), "on" + (Rf[0].toUpperCase() + Rf.slice(1)));
	}
	fi(ri, "onAnimationEnd"), fi(ii, "onAnimationIteration"), fi(ai, "onAnimationStart"), fi("dblclick", "onDoubleClick"), fi("focusin", "onFocus"), fi("focusout", "onBlur"), fi(oi, "onTransitionRun"), fi(si, "onTransitionStart"), fi(ci, "onTransitionCancel"), fi(li, "onTransitionEnd"), Rt("onMouseEnter", ["mouseout", "mouseover"]), Rt("onMouseLeave", ["mouseout", "mouseover"]), Rt("onPointerEnter", ["pointerout", "pointerover"]), Rt("onPointerLeave", ["pointerout", "pointerover"]), Lt("onChange", "change click focusin focusout input keydown keyup selectionchange".split(" ")), Lt("onSelect", "focusout contextmenu dragend focusin keydown keyup mousedown mouseup selectionchange".split(" ")), Lt("onBeforeInput", [
		"compositionend",
		"keypress",
		"textInput",
		"paste"
	]), Lt("onCompositionEnd", "compositionend focusout keydown keypress keyup mousedown".split(" ")), Lt("onCompositionStart", "compositionstart focusout keydown keypress keyup mousedown".split(" ")), Lt("onCompositionUpdate", "compositionupdate focusout keydown keypress keyup mousedown".split(" "));
	var zf = "abort canplay canplaythrough durationchange emptied encrypted ended error loadeddata loadedmetadata loadstart pause play playing progress ratechange resize seeked seeking stalled suspend timeupdate volumechange waiting".split(" "), Bf = new Set("beforetoggle cancel close invalid load scroll scrollend toggle".split(" ").concat(zf));
	function Vf(e, t) {
		t = !!(t & 4);
		for (var n = 0; n < e.length; n++) {
			var r = e[n], i = r.event;
			r = r.listeners;
			e: {
				var a = void 0;
				if (t) for (var o = r.length - 1; 0 <= o; o--) {
					var s = r[o], c = s.instance, l = s.currentTarget;
					if (s = s.listener, c !== a && i.isPropagationStopped()) break e;
					a = s, i.currentTarget = l;
					try {
						a(i);
					} catch (e) {
						_i(e);
					}
					i.currentTarget = null, a = c;
				}
				else for (o = 0; o < r.length; o++) {
					if (s = r[o], c = s.instance, l = s.currentTarget, s = s.listener, c !== a && i.isPropagationStopped()) break e;
					a = s, i.currentTarget = l;
					try {
						a(i);
					} catch (e) {
						_i(e);
					}
					i.currentTarget = null, a = c;
				}
			}
		}
	}
	function Q(e, t) {
		var n = t[Ct];
		n === void 0 && (n = t[Ct] = /* @__PURE__ */ new Set());
		var r = e + "__bubble";
		n.has(r) || (Gf(t, e, 2, !1), n.add(r));
	}
	function Hf(e, t, n) {
		var r = 0;
		t && (r |= 4), Gf(n, e, r, t);
	}
	var Uf = "_reactListening" + Math.random().toString(36).slice(2);
	function Wf(e) {
		if (!e[Uf]) {
			e[Uf] = !0, Ft.forEach(function(t) {
				t !== "selectionchange" && (Bf.has(t) || Hf(t, !1, e), Hf(t, !0, e));
			});
			var t = e.nodeType === 9 ? e : e.ownerDocument;
			t === null || t[Uf] || (t[Uf] = !0, Hf("selectionchange", !1, t));
		}
	}
	function Gf(e, t, n, r) {
		switch (Ch(t)) {
			case 2:
				var i = _h;
				break;
			case 8:
				i = vh;
				break;
			default: i = yh;
		}
		n = i.bind(null, t, n, e), i = void 0, !Tn || t !== "touchstart" && t !== "touchmove" && t !== "wheel" || (i = !0), r ? i === void 0 ? e.addEventListener(t, n, !0) : e.addEventListener(t, n, {
			capture: !0,
			passive: i
		}) : i === void 0 ? e.addEventListener(t, n, !1) : e.addEventListener(t, n, { passive: i });
	}
	function Kf(e, t, n, r, i) {
		var a = r;
		if (!(t & 1) && !(t & 2) && r !== null) e: for (;;) {
			if (r === null) return;
			var o = r.tag;
			if (o === 3 || o === 4) {
				var s = r.stateNode.containerInfo;
				if (s === i) break;
				if (o === 4) for (o = r.return; o !== null;) {
					var c = o.tag;
					if ((c === 3 || c === 4) && o.stateNode.containerInfo === i) return;
					o = o.return;
				}
				for (; s !== null;) {
					if (o = At(s), o === null) return;
					if (c = o.tag, c === 5 || c === 6 || c === 26 || c === 27) {
						r = a = o;
						continue e;
					}
					s = s.parentNode;
				}
			}
			r = r.return;
		}
		Sn(function() {
			var r = a, i = _n(n), o = [];
			e: {
				var s = ui.get(e);
				if (s !== void 0) {
					var c = In, u = e;
					switch (e) {
						case "keypress": if (jn(n) === 0) break e;
						case "keydown":
						case "keyup":
							c = er;
							break;
						case "focusin":
							u = "focus", c = Gn;
							break;
						case "focusout":
							u = "blur", c = Gn;
							break;
						case "beforeblur":
						case "afterblur":
							c = Gn;
							break;
						case "click": if (n.button === 2) break e;
						case "auxclick":
						case "dblclick":
						case "mousedown":
						case "mousemove":
						case "mouseup":
						case "mouseout":
						case "mouseover":
						case "contextmenu":
							c = Un;
							break;
						case "drag":
						case "dragend":
						case "dragenter":
						case "dragexit":
						case "dragleave":
						case "dragover":
						case "dragstart":
						case "drop":
							c = Wn;
							break;
						case "touchcancel":
						case "touchend":
						case "touchmove":
						case "touchstart":
							c = rr;
							break;
						case ri:
						case ii:
						case ai:
							c = Kn;
							break;
						case li:
							c = ir;
							break;
						case "scroll":
						case "scrollend":
							c = Rn;
							break;
						case "wheel":
							c = ar;
							break;
						case "copy":
						case "cut":
						case "paste":
							c = qn;
							break;
						case "gotpointercapture":
						case "lostpointercapture":
						case "pointercancel":
						case "pointerdown":
						case "pointermove":
						case "pointerout":
						case "pointerover":
						case "pointerup":
							c = tr;
							break;
						case "submit":
							c = nr;
							break;
						case "toggle":
						case "beforetoggle": c = or;
					}
					var d = !!(t & 4), f = !d && (e === "scroll" || e === "scrollend"), p = d ? s === null ? null : s + "Capture" : s;
					d = [];
					for (var m = r, h; m !== null;) {
						var g = m;
						if (h = g.stateNode, g = g.tag, g !== 5 && g !== 26 && g !== 27 || h === null || p === null || (g = Cn(m, p), g != null && d.push(qf(m, g, h))), f) break;
						m = m.return;
					}
					0 < d.length && (s = new c(s, u, null, n, i), o.push({
						event: s,
						listeners: d
					}));
				}
			}
			if (!(t & 7)) {
				e: {
					if (c = e === "mouseover" || e === "pointerover", s = e === "mouseout" || e === "pointerout", c && n !== gn && (u = n.relatedTarget || n.fromElement) && (At(u) || u[St])) break e;
					(s || c) && (u = i.window === i ? i : (c = i.ownerDocument) ? c.defaultView || c.parentWindow : window, s ? (c = n.relatedTarget || n.toElement, s = r, c = c ? At(c) : null, c !== null && (f = l(c), d = c.tag, c !== f || d !== 5 && d !== 27 && d !== 6) && (c = null)) : (s = null, c = r), s !== c && (d = Un, g = "onMouseLeave", p = "onMouseEnter", m = "mouse", (e === "pointerout" || e === "pointerover") && (d = tr, g = "onPointerLeave", p = "onPointerEnter", m = "pointer"), f = s == null ? u : Mt(s), h = c == null ? u : Mt(c), u = new d(g, m + "leave", s, n, i), u.target = f, u.relatedTarget = h, g = null, At(i) === r && (d = new d(p, m + "enter", c, n, i), d.target = h, d.relatedTarget = f, g = d), f = g, d = s && c ? ne(s, c, Yf) : null, s !== null && Xf(o, u, s, d, !1), c !== null && f !== null && Xf(o, f, c, d, !0)));
				}
				e: {
					if (s = r ? Mt(r) : window, c = s.nodeName && s.nodeName.toLowerCase(), c === "select" || c === "input" && s.type === "file") var _ = Er;
					else if (br(s)) {
						if (Dr) _ = Ir;
						else {
							_ = Pr;
							var v = Nr;
						}
					} else c = s.nodeName, !c || c.toLowerCase() !== "input" || s.type !== "checkbox" && s.type !== "radio" ? r && dn(r.elementType) && (_ = Er) : _ = Fr;
					if (_ &&= _(e, r)) {
						xr(o, _, n, i);
						break e;
					}
					v && v(e, s, r);
				}
				switch (v = r ? Mt(r) : window, e) {
					case "focusin":
						(br(v) || v.contentEditable === "true") && (qr = v, Jr = r, Yr = null);
						break;
					case "focusout":
						Yr = Jr = qr = null;
						break;
					case "mousedown":
						Xr = !0;
						break;
					case "contextmenu":
					case "mouseup":
					case "dragend":
						Xr = !1, Zr(o, n, i);
						break;
					case "selectionchange": if (Kr) break;
					case "keydown":
					case "keyup": Zr(o, n, i);
				}
				var y;
				if (cr) e: {
					switch (e) {
						case "compositionstart":
							var b = "onCompositionStart";
							break e;
						case "compositionend":
							b = "onCompositionEnd";
							break e;
						case "compositionupdate":
							b = "onCompositionUpdate";
							break e;
					}
					b = void 0;
				}
				else gr ? mr(e, n) && (b = "onCompositionEnd") : e === "keydown" && n.keyCode === 229 && (b = "onCompositionStart");
				b && (dr && n.locale !== "ko" && (gr || b !== "onCompositionStart" ? b === "onCompositionEnd" && gr && (y = An()) : (Dn = i, On = "value" in Dn ? Dn.value : Dn.textContent, gr = !0)), v = Jf(r, b), 0 < v.length && (b = new Jn(b, e, null, n, i), o.push({
					event: b,
					listeners: v
				}), y ? b.data = y : (y = hr(n), y !== null && (b.data = y)))), (y = ur ? _r(e, n) : vr(e, n)) && (b = Jf(r, "onBeforeInput"), 0 < b.length && (v = new Jn("onBeforeInput", "beforeinput", null, n, i), o.push({
					event: v,
					listeners: b
				}), v.data = y)), If(o, e, r, n, i);
			}
			Vf(o, t);
		});
	}
	function qf(e, t, n) {
		return {
			instance: e,
			listener: t,
			currentTarget: n
		};
	}
	function Jf(e, t) {
		for (var n = t + "Capture", r = []; e !== null;) {
			var i = e, a = i.stateNode;
			if (i = i.tag, i !== 5 && i !== 26 && i !== 27 || a === null || (i = Cn(e, n), i != null && r.unshift(qf(e, i, a)), i = Cn(e, t), i != null && r.push(qf(e, i, a))), e.tag === 3) return r;
			e = e.return;
		}
		return [];
	}
	function Yf(e) {
		if (e === null) return null;
		do
			e = e.return;
		while (e && e.tag !== 5 && e.tag !== 27);
		return e || null;
	}
	function Xf(e, t, n, r, i) {
		for (var a = t._reactName, o = []; n !== null && n !== r;) {
			var s = n, c = s.alternate, l = s.stateNode;
			if (s = s.tag, c !== null && c === r) break;
			s !== 5 && s !== 26 && s !== 27 || l === null || (c = l, i ? (l = Cn(n, a), l != null && o.unshift(qf(n, l, c))) : i || (l = Cn(n, a), l != null && o.push(qf(n, l, c)))), n = n.return;
		}
		o.length !== 0 && e.push({
			event: t,
			listeners: o
		});
	}
	var Zf = /\r\n?/g, Qf = /\u0000|\uFFFD/g;
	function $f(e) {
		return (typeof e == "string" ? e : "" + e).replace(Zf, "\n").replace(Qf, "");
	}
	function ep(e, t) {
		return t = $f(t), $f(e) === t;
	}
	function $(e, t, n, r, i, a) {
		switch (n) {
			case "children":
				if (typeof r == "string") t === "body" || t === "textarea" && r === "" || sn(e, r);
				else if (typeof r == "number" || typeof r == "bigint") t !== "body" && sn(e, "" + r);
				else return;
				break;
			case "className":
				Gt(e, "class", r);
				break;
			case "tabIndex":
				Gt(e, "tabindex", r);
				break;
			case "dir":
			case "role":
			case "viewBox":
			case "width":
			case "height":
				Gt(e, n, r);
				break;
			case "style":
				un(e, r, a);
				return;
			case "data": if (t !== "object") {
				Gt(e, "data", r);
				break;
			}
			case "src":
			case "href":
				if (r === "" && (t !== "a" || n !== "href") || r == null || typeof r == "function" || typeof r == "symbol" || typeof r == "boolean") {
					e.removeAttribute(n);
					break;
				}
				r = mn(r), e.setAttribute(n, r);
				break;
			case "action":
			case "formAction":
				if (typeof r == "function") {
					e.setAttribute(n, "javascript:throw new Error('A React form was unexpectedly submitted. If you called form.submit() manually, consider using form.requestSubmit() instead. If you\\'re trying to use event.stopPropagation() in a submit event handler, consider also calling event.preventDefault().')");
					break;
				}
				if (typeof a == "function" && (n === "formAction" ? (t !== "input" && $(e, t, "name", i.name, i, null), $(e, t, "formEncType", i.formEncType, i, null), $(e, t, "formMethod", i.formMethod, i, null), $(e, t, "formTarget", i.formTarget, i, null)) : ($(e, t, "encType", i.encType, i, null), $(e, t, "method", i.method, i, null), $(e, t, "target", i.target, i, null))), r == null || typeof r == "symbol" || typeof r == "boolean") {
					e.removeAttribute(n);
					break;
				}
				r = mn(r), e.setAttribute(n, r);
				break;
			case "onClick":
				r != null && (e.onclick = hn);
				return;
			case "onScroll":
				r != null && Q("scroll", e);
				return;
			case "onScrollEnd":
				r != null && Q("scrollend", e);
				return;
			case "dangerouslySetInnerHTML":
				if (r != null) {
					if (typeof r != "object" || !("__html" in r)) throw Error(s(61));
					if (n = r.__html, n != null) {
						if (i.children != null) throw Error(s(60));
						a?.__html !== n && (e.innerHTML = n);
					}
				}
				break;
			case "multiple":
				e.multiple = r && typeof r != "function" && typeof r != "symbol";
				break;
			case "muted":
				e.muted = r && typeof r != "function" && typeof r != "symbol";
				break;
			case "suppressContentEditableWarning":
			case "suppressHydrationWarning":
			case "defaultValue":
			case "defaultChecked":
			case "innerHTML":
			case "ref":
			case "autoFocus": break;
			case "xlinkHref":
				if (r == null || typeof r == "function" || typeof r == "boolean" || typeof r == "symbol") {
					e.removeAttribute("xlink:href");
					break;
				}
				n = mn(r), e.setAttributeNS("http://www.w3.org/1999/xlink", "xlink:href", n);
				break;
			case "contentEditable":
			case "spellCheck":
			case "draggable":
			case "value":
			case "autoReverse":
			case "externalResourcesRequired":
			case "focusable":
			case "preserveAlpha":
				r != null && typeof r != "function" && typeof r != "symbol" ? e.setAttribute(n, r) : e.removeAttribute(n);
				break;
			case "inert":
			case "allowFullScreen":
			case "async":
			case "autoPlay":
			case "controls":
			case "credentialless":
			case "default":
			case "defer":
			case "disabled":
			case "disablePictureInPicture":
			case "disableRemotePlayback":
			case "formNoValidate":
			case "hidden":
			case "loop":
			case "noModule":
			case "noValidate":
			case "open":
			case "playsInline":
			case "readOnly":
			case "required":
			case "reversed":
			case "scoped":
			case "seamless":
			case "itemScope":
				r && typeof r != "function" && typeof r != "symbol" ? e.setAttribute(n, "") : e.removeAttribute(n);
				break;
			case "capture":
			case "download":
				!0 === r ? e.setAttribute(n, "") : !1 !== r && r != null && typeof r != "function" && typeof r != "symbol" ? e.setAttribute(n, r) : e.removeAttribute(n);
				break;
			case "cols":
			case "rows":
			case "size":
			case "span":
				r != null && typeof r != "function" && typeof r != "symbol" && !isNaN(r) && 1 <= r ? e.setAttribute(n, r) : e.removeAttribute(n);
				break;
			case "rowSpan":
			case "start":
				r == null || typeof r == "function" || typeof r == "symbol" || isNaN(r) ? e.removeAttribute(n) : e.setAttribute(n, r);
				break;
			case "popover":
				Q("beforetoggle", e), Q("toggle", e), Wt(e, "popover", r);
				break;
			case "xlinkActuate":
				Kt(e, "http://www.w3.org/1999/xlink", "xlink:actuate", r);
				break;
			case "xlinkArcrole":
				Kt(e, "http://www.w3.org/1999/xlink", "xlink:arcrole", r);
				break;
			case "xlinkRole":
				Kt(e, "http://www.w3.org/1999/xlink", "xlink:role", r);
				break;
			case "xlinkShow":
				Kt(e, "http://www.w3.org/1999/xlink", "xlink:show", r);
				break;
			case "xlinkTitle":
				Kt(e, "http://www.w3.org/1999/xlink", "xlink:title", r);
				break;
			case "xlinkType":
				Kt(e, "http://www.w3.org/1999/xlink", "xlink:type", r);
				break;
			case "xmlBase":
				Kt(e, "http://www.w3.org/XML/1998/namespace", "xml:base", r);
				break;
			case "xmlLang":
				Kt(e, "http://www.w3.org/XML/1998/namespace", "xml:lang", r);
				break;
			case "xmlSpace":
				Kt(e, "http://www.w3.org/XML/1998/namespace", "xml:space", r);
				break;
			case "is":
				Wt(e, "is", r);
				break;
			case "innerText":
			case "textContent": return;
			default: if (!(2 < n.length) || n[0] !== "o" && n[0] !== "O" || n[1] !== "n" && n[1] !== "N") n = fn.get(n) || n, Wt(e, n, r);
			else return;
		}
		H = !0;
	}
	function tp(e, t, n, r, i, a) {
		switch (n) {
			case "style":
				un(e, r, a);
				return;
			case "dangerouslySetInnerHTML":
				if (r != null) {
					if (typeof r != "object" || !("__html" in r)) throw Error(s(61));
					if (n = r.__html, n != null) {
						if (i.children != null) throw Error(s(60));
						a?.__html !== n && (e.innerHTML = n);
					}
				}
				break;
			case "children":
				if (typeof r == "string") sn(e, r);
				else if (typeof r == "number" || typeof r == "bigint") sn(e, "" + r);
				else return;
				break;
			case "onScroll":
				r != null && Q("scroll", e);
				return;
			case "onScrollEnd":
				r != null && Q("scrollend", e);
				return;
			case "onClick":
				r != null && (e.onclick = hn);
				return;
			case "suppressContentEditableWarning":
			case "suppressHydrationWarning":
			case "innerHTML":
			case "ref":
			case "innerText":
			case "textContent": return;
			default:
				if (!It.hasOwnProperty(n)) e: {
					if (n[0] === "o" && n[1] === "n" && (i = n.endsWith("Capture"), a = n.slice(2, i ? n.length - 7 : void 0), t = e[xt] || null, t = t == null ? null : t[n], typeof t == "function" && e.removeEventListener(a, t, i), typeof r == "function")) {
						typeof t != "function" && t !== null && (n in e ? e[n] = null : e.hasAttribute(n) && e.removeAttribute(n)), e.addEventListener(a, r, i);
						break e;
					}
					H = !0, n in e ? e[n] = r : !0 === r ? e.setAttribute(n, "") : Wt(e, n, r);
				}
				return;
		}
		H = !0;
	}
	function np(e, t, n) {
		switch (t) {
			case "div":
			case "span":
			case "svg":
			case "path":
			case "a":
			case "g":
			case "p":
			case "li": break;
			case "img":
				Q("error", e), Q("load", e);
				var r = !1, i = !1, a;
				for (a in n) if (n.hasOwnProperty(a)) {
					var o = n[a];
					if (o != null) switch (a) {
						case "src":
							r = !0;
							break;
						case "srcSet":
							i = !0;
							break;
						case "children":
						case "dangerouslySetInnerHTML": throw Error(s(137, t));
						default: $(e, t, a, o, n, null);
					}
				}
				i && $(e, t, "srcSet", n.srcSet, n, null), r && $(e, t, "src", n.src, n, null);
				return;
			case "input":
				Q("invalid", e);
				var c = a = o = i = null, l = null, u = null;
				for (r in n) if (n.hasOwnProperty(r)) {
					var d = n[r];
					if (d != null) switch (r) {
						case "name":
							i = d;
							break;
						case "type":
							o = d;
							break;
						case "checked":
							l = d;
							break;
						case "defaultChecked":
							u = d;
							break;
						case "value":
							a = d;
							break;
						case "defaultValue":
							c = d;
							break;
						case "children":
						case "dangerouslySetInnerHTML":
							if (d != null) throw Error(s(137, t));
							break;
						default: $(e, t, r, d, n, null);
					}
				}
				tn(e, a, c, l, u, o, i, !1);
				return;
			case "select":
				for (i in Q("invalid", e), r = o = a = null, n) if (n.hasOwnProperty(i) && (c = n[i], c != null)) switch (i) {
					case "value":
						a = c;
						break;
					case "defaultValue":
						o = c;
						break;
					case "multiple": r = c;
					default: $(e, t, i, c, n, null);
				}
				t = a, n = o, e.multiple = !!r, t == null ? n != null && rn(e, !!r, n, !0) : rn(e, !!r, t, !1);
				return;
			case "textarea":
				for (o in Q("invalid", e), a = i = r = null, n) if (n.hasOwnProperty(o) && (c = n[o], c != null)) switch (o) {
					case "value":
						r = c;
						break;
					case "defaultValue":
						i = c;
						break;
					case "children":
						a = c;
						break;
					case "dangerouslySetInnerHTML":
						if (c != null) throw Error(s(91));
						break;
					default: $(e, t, o, c, n, null);
				}
				on(e, r, i, a);
				return;
			case "option":
				for (l in n) n.hasOwnProperty(l) && (r = n[l], r != null) && (l === "selected" ? e.selected = r && typeof r != "function" && typeof r != "symbol" : $(e, t, l, r, n, null));
				return;
			case "dialog":
				Q("beforetoggle", e), Q("toggle", e), Q("cancel", e), Q("close", e);
				break;
			case "iframe":
			case "object":
				Q("load", e);
				break;
			case "video":
			case "audio":
				for (r = 0; r < zf.length; r++) Q(zf[r], e);
				break;
			case "image":
				Q("error", e), Q("load", e);
				break;
			case "details":
				Q("toggle", e);
				break;
			case "embed":
			case "source":
			case "link": Q("error", e), Q("load", e);
			case "area":
			case "base":
			case "br":
			case "col":
			case "hr":
			case "keygen":
			case "meta":
			case "param":
			case "track":
			case "wbr":
			case "menuitem":
				for (u in n) if (n.hasOwnProperty(u) && (r = n[u], r != null)) switch (u) {
					case "children":
					case "dangerouslySetInnerHTML": throw Error(s(137, t));
					default: $(e, t, u, r, n, null);
				}
				return;
			default: if (dn(t)) {
				for (d in n) n.hasOwnProperty(d) && (r = n[d], r !== void 0 && tp(e, t, d, r, n, void 0));
				return;
			}
		}
		for (c in n) n.hasOwnProperty(c) && (r = n[c], r != null && $(e, t, c, r, n, null));
	}
	var rp = {};
	function ip(e, t, n, r) {
		switch (t) {
			case "div":
			case "span":
			case "svg":
			case "path":
			case "a":
			case "g":
			case "p":
			case "li": break;
			case "input":
				var i = null, a = null, o = null, c = null, l = null, u = null, d = null;
				for (m in n) {
					var f = n[m];
					if (n.hasOwnProperty(m) && f != null) switch (m) {
						case "checked":
						case "value": break;
						case "defaultValue": l = f;
						default: r.hasOwnProperty(m) || $(e, t, m, null, r, f);
					}
				}
				for (var p in r) {
					var m = r[p];
					if (f = n[p], r.hasOwnProperty(p) && (m != null || f != null)) switch (p) {
						case "type":
							m !== f && (H = !0), a = m;
							break;
						case "name":
							m !== f && (H = !0), i = m;
							break;
						case "checked":
							m !== f && (H = !0), u = m;
							break;
						case "defaultChecked":
							m !== f && (H = !0), d = m;
							break;
						case "value":
							m !== f && (H = !0), o = m;
							break;
						case "defaultValue":
							m !== f && (H = !0), c = m;
							break;
						case "children":
						case "dangerouslySetInnerHTML":
							if (m != null) throw Error(s(137, t));
							break;
						default: m !== f && $(e, t, p, m, r, f);
					}
				}
				en(e, o, c, l, u, d, a, i);
				return;
			case "select":
				for (a in m = o = c = p = null, n) if (l = n[a], n.hasOwnProperty(a) && l != null) switch (a) {
					case "value": break;
					case "multiple": m = l;
					default: r.hasOwnProperty(a) || $(e, t, a, null, r, l);
				}
				for (i in r) if (a = r[i], l = n[i], r.hasOwnProperty(i) && (a != null || l != null)) switch (i) {
					case "value":
						a !== l && (H = !0), p = a;
						break;
					case "defaultValue":
						a !== l && (H = !0), c = a;
						break;
					case "multiple": a !== l && (H = !0), o = a;
					default: a !== l && $(e, t, i, a, r, l);
				}
				t = c, n = o, r = m, p == null ? !!r != !!n && (t == null ? rn(e, !!n, n ? [] : "", !1) : rn(e, !!n, t, !0)) : rn(e, !!n, p, !1);
				return;
			case "textarea":
				for (c in m = p = null, n) if (i = n[c], n.hasOwnProperty(c) && i != null && !r.hasOwnProperty(c)) switch (c) {
					case "value":
					case "children": break;
					default: $(e, t, c, null, r, i);
				}
				for (o in r) if (i = r[o], a = n[o], r.hasOwnProperty(o) && (i != null || a != null)) switch (o) {
					case "value":
						i !== a && (H = !0), p = i;
						break;
					case "defaultValue":
						i !== a && (H = !0), m = i;
						break;
					case "children": break;
					case "dangerouslySetInnerHTML":
						if (i != null) throw Error(s(91));
						break;
					default: i !== a && $(e, t, o, i, r, a);
				}
				an(e, p, m);
				return;
			case "option":
				for (var h in n) p = n[h], n.hasOwnProperty(h) && p != null && !r.hasOwnProperty(h) && (h === "selected" ? e.selected = !1 : $(e, t, h, null, r, p));
				for (l in r) p = r[l], m = n[l], r.hasOwnProperty(l) && p !== m && (p != null || m != null) && (l === "selected" ? (p !== m && (H = !0), e.selected = p && typeof p != "function" && typeof p != "symbol") : $(e, t, l, p, r, m));
				return;
			case "img":
			case "link":
			case "area":
			case "base":
			case "br":
			case "col":
			case "embed":
			case "hr":
			case "keygen":
			case "meta":
			case "param":
			case "source":
			case "track":
			case "wbr":
			case "menuitem":
				for (var g in n) p = n[g], n.hasOwnProperty(g) && p != null && !r.hasOwnProperty(g) && $(e, t, g, null, r, p);
				for (u in r) if (p = r[u], m = n[u], r.hasOwnProperty(u) && p !== m && (p != null || m != null)) switch (u) {
					case "children":
					case "dangerouslySetInnerHTML":
						if (p != null) throw Error(s(137, t));
						break;
					default: $(e, t, u, p, r, m);
				}
				return;
			default: if (dn(t)) {
				for (var _ in n) p = n[_], n.hasOwnProperty(_) && p !== void 0 && !r.hasOwnProperty(_) && tp(e, t, _, void 0, r, p);
				for (d in r) p = r[d], m = n[d], !r.hasOwnProperty(d) || p === m || p === void 0 && m === void 0 || tp(e, t, d, p, r, m);
				return;
			}
		}
		for (var v in n) p = n[v], n.hasOwnProperty(v) && p != null && !r.hasOwnProperty(v) && $(e, t, v, null, r, p);
		for (f in r) p = r[f], m = n[f], !r.hasOwnProperty(f) || p === m || p == null && m == null || $(e, t, f, p, r, m);
	}
	function ap(e) {
		switch (e) {
			case "css":
			case "script":
			case "font":
			case "img":
			case "image":
			case "input":
			case "link": return !0;
			default: return !1;
		}
	}
	function op() {
		if (typeof performance.getEntriesByType == "function") {
			for (var e = 0, t = 0, n = performance.getEntriesByType("resource"), r = 0; r < n.length; r++) {
				var i = n[r], a = i.transferSize, o = i.initiatorType, s = i.duration;
				if (a && s && ap(o)) {
					for (o = 0, s = i.responseEnd, r += 1; r < n.length; r++) {
						var c = n[r], l = c.startTime;
						if (l > s) break;
						var u = c.transferSize, d = c.initiatorType;
						u && ap(d) && (c = c.responseEnd, o += u * (c < s ? 1 : (s - l) / (c - l)));
					}
					if (--r, t += 8 * (a + o) / (i.duration / 1e3), e++, 10 < e) break;
				}
			}
			if (0 < e) return t / e / 1e6;
		}
		return navigator.connection && (e = navigator.connection.downlink, typeof e == "number") ? e : 5;
	}
	var sp = null, cp = null;
	function lp(e) {
		return e.nodeType === 9 ? e : e.ownerDocument;
	}
	function up(e) {
		switch (e) {
			case "http://www.w3.org/2000/svg": return 1;
			case "http://www.w3.org/1998/Math/MathML": return 2;
			default: return 0;
		}
	}
	function dp(e, t) {
		if (e === 0) switch (t) {
			case "svg": return 1;
			case "math": return 2;
			default: return 0;
		}
		return e === 1 && t === "foreignObject" ? 0 : e;
	}
	function fp(e, t, n, r) {
		return n = lp(n).createElement(e), n[bt] = r, n[xt] = t, np(n, e, t), V(n), n;
	}
	function pp(e, t) {
		return e === "textarea" || e === "noscript" || typeof t.children == "string" || typeof t.children == "number" || typeof t.children == "bigint" || typeof t.dangerouslySetInnerHTML == "object" && t.dangerouslySetInnerHTML !== null && t.dangerouslySetInnerHTML.__html != null;
	}
	var mp = null;
	function hp() {
		var e = window.event;
		return e && e.type === "popstate" ? e !== mp && (mp = e, !0) : (mp = null, !1);
	}
	var gp = typeof setTimeout == "function" ? setTimeout : void 0, _p = typeof clearTimeout == "function" ? clearTimeout : void 0, vp = typeof Promise == "function" ? Promise : void 0, yp = typeof requestAnimationFrame == "function" ? requestAnimationFrame : gp, bp = typeof queueMicrotask == "function" ? queueMicrotask : vp === void 0 ? gp : function(e) {
		return vp.resolve(null).then(e).catch(xp);
	};
	function xp(e) {
		setTimeout(function() {
			throw e;
		});
	}
	function Sp(e) {
		return e === "head";
	}
	function Cp(e, t) {
		var n = t, r = 0;
		do {
			var i = n.nextSibling;
			if (e.removeChild(n), i && i.nodeType === 8) {
				if (n = i.data, n === "/$" || n === "/&") {
					if (r === 0) {
						e.removeChild(i), Hh(t);
						return;
					}
					r--;
				} else if (n === "$" || n === "$?" || n === "$~" || n === "$!" || n === "&") r++;
				else if (n === "html") _m(e.ownerDocument.documentElement);
				else if (n === "head") {
					n = e.ownerDocument.head, _m(n);
					for (var a = n.firstChild; a;) {
						var o = a.nextSibling, s = a.nodeName;
						a[Dt] || s === "SCRIPT" || s === "STYLE" || s === "LINK" && a.rel.toLowerCase() === "stylesheet" || n.removeChild(a), a = o;
					}
				} else n === "body" && _m(e.ownerDocument.body);
			}
			n = i;
		} while (n);
		Hh(t);
	}
	function wp(e, t) {
		var n = e;
		e = 0;
		do {
			var r = n.nextSibling;
			if (n.nodeType === 1 ? t ? (n._stashedDisplay = n.style.display, n.style.display = "none") : (n.style.display = n._stashedDisplay || "", n.getAttribute("style") === "" && n.removeAttribute("style")) : n.nodeType === 3 && (t ? (n._stashedText = n.nodeValue, n.nodeValue = "") : n.nodeValue = n._stashedText || ""), r && r.nodeType === 8) {
				if (n = r.data, n === "/$") {
					if (e === 0) break;
					e--;
				} else n !== "$" && n !== "$?" && n !== "$~" && n !== "$!" || e++;
			}
			n = r;
		} while (n);
	}
	function Tp(e, t, n) {
		if (t = CSS.escape(t) === t ? t : "r-" + btoa(t).replace(/=/g, ""), e.style.viewTransitionName = t, n != null && (e.style.viewTransitionClass = n), n = getComputedStyle(e), n.display === "inline") {
			if (t = e.getClientRects(), t.length === 1) var r = 1;
			else for (var i = r = 0; i < t.length; i++) {
				var a = t[i];
				0 < a.width && 0 < a.height && r++;
			}
			r === 1 && (e = e.style, e.display = t.length === 1 ? "inline-block" : "block", e.marginTop = "-" + n.paddingTop, e.marginBottom = "-" + n.paddingBottom);
		}
	}
	function Ep(e, t) {
		e = e.style, t = t.style;
		var n = t == null ? null : t.hasOwnProperty("viewTransitionName") ? t.viewTransitionName : t.hasOwnProperty("view-transition-name") ? t["view-transition-name"] : null;
		e.viewTransitionName = n == null || typeof n == "boolean" ? "" : ("" + n).trim(), n = t == null ? null : t.hasOwnProperty("viewTransitionClass") ? t.viewTransitionClass : t.hasOwnProperty("view-transition-class") ? t["view-transition-class"] : null, e.viewTransitionClass = n == null || typeof n == "boolean" ? "" : ("" + n).trim(), e.display === "inline-block" && (t == null ? e.display = e.margin = "" : (n = t.display, e.display = n == null || typeof n == "boolean" ? "" : n, n = t.margin, n == null ? (n = t.hasOwnProperty("marginTop") ? t.marginTop : t["margin-top"], e.marginTop = n == null || typeof n == "boolean" ? "" : n, t = t.hasOwnProperty("marginBottom") ? t.marginBottom : t["margin-bottom"], e.marginBottom = t == null || typeof t == "boolean" ? "" : t) : e.margin = n));
	}
	function Dp(e, t, n) {
		return n = n.ownerDocument.defaultView, {
			rect: e,
			abs: t.position === "absolute" || t.position === "fixed",
			clip: t.clipPath !== "none" || t.overflow !== "visible" || t.filter !== "none" || t.mask !== "none" || t.mask !== "none" || t.borderRadius !== "0px",
			view: 0 <= e.bottom && 0 <= e.right && e.top <= n.innerHeight && e.left <= n.innerWidth
		};
	}
	function Op(e) {
		return Dp(e.getBoundingClientRect(), getComputedStyle(e), e);
	}
	function kp(e) {
		var t = e.getBoundingClientRect();
		t = new DOMRect(t.x + 2e4, t.y + 2e4, t.width, t.height);
		var n = getComputedStyle(e);
		return Dp(t, n, e);
	}
	function Ap(e) {
		return e.documentElement.clientHeight;
	}
	function jp(e) {
		this.addEventListener("load", e), this.addEventListener("error", e);
	}
	function Mp(e, t, n, r, i, a, o, s, c) {
		var l = t.nodeType === 9 ? t : t.ownerDocument;
		try {
			var u = l.startViewTransition({
				update: function() {
					var t = l.defaultView, n = t.navigation && t.navigation.transition, o = l.fonts.status;
					r();
					var s = [];
					if (o === "loaded" && (Ap(l), l.fonts.status === "loading" && s.push(l.fonts.ready)), o = s.length, e !== null) for (var c = e.suspenseyImages, u = 0, d = 0; d < c.length; d++) {
						var f = c[d];
						if (!f.complete) {
							var p = f.getBoundingClientRect();
							if (0 < p.bottom && 0 < p.right && p.top < t.innerHeight && p.left < t.innerWidth) {
								if (u += Xm(f), u > $m) {
									s.length = o;
									break;
								}
								f = new Promise(jp.bind(f)), s.push(f);
							}
						}
					}
					if (0 < s.length) return t = Promise.race([Promise.all(s), new Promise(function(e) {
						return setTimeout(e, 500);
					})]).then(i, i), (n ? Promise.allSettled([n.finished, t]) : t).then(a, a);
					if (i(), n) return n.finished.then(a, a);
					a();
				},
				types: n
			});
			l.__reactViewTransition = u;
			var d = [];
			return u.ready.then(function() {
				for (var e = l.documentElement.getAnimations({ subtree: !0 }), t = 0; t < e.length; t++) {
					var n = e[t], r = n.effect, i = r.pseudoElement;
					if (i != null && i.startsWith("::view-transition")) {
						d.push(n), n = r.getKeyframes();
						for (var a = i = void 0, s = !0, c = 0; c < n.length; c++) {
							var u = n[c], f = u.width;
							if (i === void 0) i = f;
							else if (i !== f) {
								s = !1;
								break;
							}
							if (f = u.height, a === void 0) a = f;
							else if (a !== f) {
								s = !1;
								break;
							}
							delete u.width, delete u.height, u.transform === "none" && delete u.transform;
						}
						s && i !== void 0 && a !== void 0 && (r.setKeyframes(n), s = getComputedStyle(r.target, r.pseudoElement), s.width !== i || s.height !== a) && (s = n[0], s.width = i, s.height = a, s = n[n.length - 1], s.width = i, s.height = a, r.setKeyframes(n));
					}
				}
				o();
			}, function(e) {
				l.__reactViewTransition === u && (l.__reactViewTransition = null);
				try {
					if (typeof e == "object" && e) switch (e.name) {
						case "InvalidStateError": (e.message === "View transition was skipped because document visibility state is hidden." || e.message === "Skipping view transition because document visibility state has become hidden." || e.message === "Skipping view transition because viewport size changed." || e.message === "Transition was aborted because of invalid state") && (e = null);
					}
					e !== null && c(e);
				} finally {
					r(), i(), o();
				}
			}), u.finished.finally(function() {
				for (var e = 0; e < d.length; e++) d[e].cancel();
				l.__reactViewTransition === u && (l.__reactViewTransition = null), s();
			}), u;
		} catch {
			return r(), i(), o(), null;
		}
	}
	function Np(e, t) {
		this._scope = document.documentElement, this._selector = "::view-transition-" + e + "(" + t + ")";
	}
	Np.prototype.animate = function(e, t) {
		return t = typeof t == "number" ? { duration: t } : w({}, t), t.pseudoElement = this._selector, this._scope.animate(e, t);
	}, Np.prototype.getAnimations = function() {
		for (var e = this._scope, t = this._selector, n = e.getAnimations({ subtree: !0 }), r = [], i = 0; i < n.length; i++) {
			var a = n[i].effect;
			a !== null && a.target === e && a.pseudoElement === t && r.push(n[i]);
		}
		return r;
	}, Np.prototype.getComputedStyle = function() {
		return getComputedStyle(this._scope, this._selector);
	};
	function Pp(e) {
		return {
			name: e,
			group: new Np("group", e),
			imagePair: new Np("image-pair", e),
			old: new Np("old", e),
			new: new Np("new", e)
		};
	}
	function Fp(e) {
		this._fragmentFiber = e, this._observers = this._eventListeners = null;
	}
	Fp.prototype.addEventListener = function(e, t, n) {
		var r = null, i = null;
		if (!(n != null && typeof n != "boolean" && (r = n.signal || null, r !== null && r.aborted))) {
			this._eventListeners === null && (this._eventListeners = []);
			var a = this._eventListeners;
			if (Bp(a, e, t, n) === -1) {
				var o = this, s = t;
				n != null && typeof n != "boolean" && !0 === n.once && (s = function(r) {
					o.removeEventListener(e, t, n), typeof t == "function" ? t.call(this, r) : t.handleEvent(r);
				}), r !== null && (i = o.removeEventListener.bind(o, e, t, n), r.addEventListener("abort", i, { once: !0 }), i = r.removeEventListener.bind(r, "abort", i)), r = Rp(n), a.push({
					type: e,
					listener: t,
					optionsOrUseCapture: n,
					attachedListener: s,
					cleanup: i
				}), h(this._fragmentFiber.child, !1, Ip, e, s, r);
			}
			this._eventListeners = a;
		}
	};
	function Ip(e, t, n, r) {
		return b(e).addEventListener(t, n, r), !1;
	}
	Fp.prototype.removeEventListener = function(e, t, n) {
		var r = this._eventListeners;
		if (r !== null && (t = Bp(r, e, t, n), t !== -1)) {
			var i = r[t];
			n = i.attachedListener;
			var a = i.cleanup;
			i = Rp(i.optionsOrUseCapture), h(this._fragmentFiber.child, !1, Lp, e, n, i), r.splice(t, 1), a !== null && a();
		}
	};
	function Lp(e, t, n, r) {
		return b(e).removeEventListener(t, n, r), !1;
	}
	function Rp(e) {
		return e != null && typeof e != "boolean" && (!0 === e.once || e.signal instanceof AbortSignal) ? {
			capture: e.capture,
			passive: e.passive
		} : e;
	}
	function zp(e) {
		return e == null ? "c=0" : typeof e == "boolean" ? "c=" + (e ? "1" : "0") : "c=" + (e.capture ? "1" : "0");
	}
	function Bp(e, t, n, r) {
		if (e.length === 0) return -1;
		r = zp(r);
		for (var i = 0; i < e.length; i++) {
			var a = e[i];
			if (a.type === t && a.listener === n && zp(a.optionsOrUseCapture) === r) return i;
		}
		return -1;
	}
	Fp.prototype.dispatchEvent = function(e) {
		var t = g(this._fragmentFiber);
		if (t === null) return !0;
		t = b(t);
		var n = this._eventListeners;
		if (n !== null && 0 < n.length || !e.bubbles) {
			var r = t.nodeType === 9 ? t.createComment("") : document.createTextNode("");
			if (n) for (var i = 0; i < n.length; i++) {
				var a = n[i];
				r.addEventListener(a.type, a.attachedListener, Rp(a.optionsOrUseCapture));
			}
			if (t.appendChild(r), e = r.dispatchEvent(e), n) for (i = 0; i < n.length; i++) a = n[i], r.removeEventListener(a.type, a.attachedListener, Rp(a.optionsOrUseCapture));
			return t.removeChild(r), e;
		}
		return t.dispatchEvent(e);
	}, Fp.prototype.focus = function(e) {
		h(this._fragmentFiber.child, !0, Vp, e, void 0, void 0);
	};
	function Vp(e, t) {
		return e.tag !== 6 && (e = b(e), pm(e, t));
	}
	Fp.prototype.focusLast = function(e) {
		var t = [];
		h(this._fragmentFiber.child, !0, Hp, t, void 0, void 0);
		for (var n = t.length - 1; 0 <= n && !Vp(t[n], e); n--);
	};
	function Hp(e, t) {
		return t.push(e), !1;
	}
	Fp.prototype.blur = function() {
		var e = g(this._fragmentFiber);
		e !== null && (e = b(e), e = lp(e).activeElement, e !== null && h(this._fragmentFiber.child, !1, Up, e, void 0, void 0));
	};
	function Up(e, t) {
		return e.tag !== 6 && (e = b(e), e === t || e.contains(t) ? (t.blur(), !0) : !1);
	}
	Fp.prototype.observeUsing = function(e) {
		this._observers === null && (this._observers = /* @__PURE__ */ new Set()), this._observers.add(e), h(this._fragmentFiber.child, !1, Wp, e, void 0, void 0);
	};
	function Wp(e, t) {
		return e.tag === 6 || (e = b(e), t.observe(e)), !1;
	}
	Fp.prototype.unobserveUsing = function(e) {
		var t = this._observers;
		if (t !== null && t.has(e)) {
			t.delete(e), h(this._fragmentFiber.child, !1, Gp, e, void 0, void 0);
			for (var n = t = 0; n < Kp.length; n++) {
				var r = Kp[n];
				r.fragmentInstance === this && r.observer === e ? e.unobserve(r.instance) : Kp[t++] = r;
			}
			Kp.length = t;
		}
	};
	function Gp(e, t) {
		return e.tag === 6 || (e = b(e), t.unobserve(e)), !1;
	}
	var Kp = [], qp = !1;
	function Jp(e, t, n) {
		Kp.push({
			fragmentInstance: e,
			observer: t,
			instance: n
		}), qp || (qp = !0, mm(function() {
			qp = !1;
			var e = Kp;
			Kp = [];
			for (var t = 0; t < e.length; t++) {
				var n = e[t];
				n.observer.unobserve(n.instance);
			}
		}));
	}
	Fp.prototype.getClientRects = function() {
		var e = [];
		return h(this._fragmentFiber.child, !1, Yp, e, void 0, void 0), e;
	};
	function Yp(e, t) {
		if (e.tag === 6) {
			e = e.stateNode;
			var n = e.ownerDocument.createRange();
			n.selectNodeContents(e), t.push.apply(t, n.getClientRects());
		} else e = b(e), t.push.apply(t, e.getClientRects());
		return !1;
	}
	Fp.prototype.getRootNode = function(e) {
		var t = g(this._fragmentFiber);
		return t === null ? this : b(t).getRootNode(e);
	}, Fp.prototype.compareDocumentPosition = function(e) {
		var t = g(this._fragmentFiber);
		if (t === null) return Node.DOCUMENT_POSITION_DISCONNECTED;
		var n = [];
		h(this._fragmentFiber.child, !1, Hp, n, void 0, void 0);
		var r = b(t);
		if (n.length === 0) {
			if (n = r, _(this._fragmentFiber)) {
				e: {
					for (t = this._fragmentFiber.return; t !== null;) {
						if (t.tag === 4) {
							t = t.stateNode.containerInfo;
							break e;
						}
						if (t.tag === 3 || t.tag === 5 || t.tag === 27) break;
						t = t.return;
					}
					t = null;
				}
				t != null && (n = t);
			}
			t = this._fragmentFiber;
			var i = r = n.compareDocumentPosition(e);
			return n === e ? i = Node.DOCUMENT_POSITION_CONTAINS : r & Node.DOCUMENT_POSITION_CONTAINED_BY && (n = v(t)[1], n === null ? i = Node.DOCUMENT_POSITION_PRECEDING : (e = b(n).compareDocumentPosition(e), i = e === 0 || e & Node.DOCUMENT_POSITION_FOLLOWING ? Node.DOCUMENT_POSITION_FOLLOWING : Node.DOCUMENT_POSITION_PRECEDING)), i |= Node.DOCUMENT_POSITION_IMPLEMENTATION_SPECIFIC;
		}
		t = b(n[0]), i = b(n[n.length - 1]);
		var a = _(this._fragmentFiber) ? t.parentElement : r;
		if (a == null) return Node.DOCUMENT_POSITION_DISCONNECTED;
		r = a.compareDocumentPosition(t) & Node.DOCUMENT_POSITION_CONTAINED_BY, a = a.compareDocumentPosition(i) & Node.DOCUMENT_POSITION_CONTAINED_BY;
		var o = t.compareDocumentPosition(e), s = i.compareDocumentPosition(e), c = o & Node.DOCUMENT_POSITION_CONTAINED_BY || s & Node.DOCUMENT_POSITION_CONTAINED_BY;
		return s = r && a && o & Node.DOCUMENT_POSITION_FOLLOWING && s & Node.DOCUMENT_POSITION_PRECEDING, t = r && t === e || a && i === e || c || s ? Node.DOCUMENT_POSITION_CONTAINED_BY : !r && t === e || !a && i === e ? Node.DOCUMENT_POSITION_IMPLEMENTATION_SPECIFIC : o, t & Node.DOCUMENT_POSITION_DISCONNECTED || t & Node.DOCUMENT_POSITION_IMPLEMENTATION_SPECIFIC || Xp(t, this._fragmentFiber, n[0], n[n.length - 1], e) ? t : Node.DOCUMENT_POSITION_IMPLEMENTATION_SPECIFIC;
	};
	function Xp(e, t, n, r, i) {
		var a = At(i);
		if (e & Node.DOCUMENT_POSITION_CONTAINED_BY) {
			if (n = !!a) e: {
				for (; a !== null;) {
					if (a.tag === 7 && (a === t || a.alternate === t)) {
						n = !0;
						break e;
					}
					a = a.return;
				}
				n = !1;
			}
			return n;
		}
		if (e & Node.DOCUMENT_POSITION_CONTAINS) {
			if (a === null) return a = i.ownerDocument, i === a || i === a.documentElement || i === a.body;
			e: {
				for (a = t, t = g(t); a !== null;) {
					if (!(a.tag !== 5 && a.tag !== 3 && a.tag !== 27 || a !== t && a.alternate !== t)) {
						a = !0;
						break e;
					}
					a = a.return;
				}
				a = !1;
			}
			return a;
		}
		return e & Node.DOCUMENT_POSITION_PRECEDING ? ((t = !!a) && !(t = a === n) && (t = ne(n, a, C), t === null ? t = !1 : (h(t, !0, ee, a, n), a = x, x = null, t = a !== null)), t) : e & Node.DOCUMENT_POSITION_FOLLOWING ? ((t = !!a) && !(t = a === r) && (t = ne(r, a, C), t === null ? t = !1 : (h(t, !0, te, a, r), a = x, S = x = null, t = a !== null)), t) : !1;
	}
	function Zp(e, t) {
		var n = e.ownerDocument.createRange();
		n.selectNodeContents(e), e = n.getBoundingClientRect(), window.scrollTo(window.scrollX + e.left, t ? window.scrollY + e.top : window.scrollY + e.bottom - window.innerHeight);
	}
	Fp.prototype.scrollIntoView = function(e) {
		if (typeof e == "object") throw Error(s(566));
		var t = [];
		h(this._fragmentFiber.child, !1, Hp, t, void 0, void 0);
		var n = !1 !== e;
		if (t.length === 0) {
			var r = v(this._fragmentFiber);
			if (r = n ? r[1] || r[0] || g(this._fragmentFiber) : r[0] || r[1], r === null) return;
			if (r.tag === 6) {
				e = b(r), Zp(e, n);
				return;
			}
			if (r = b(r), r.nodeType !== 9) {
				if (r.nodeType === 11) {
					n = "host" in r ? r.host : null, n !== null && n.scrollIntoView(e);
					return;
				}
				r.scrollIntoView(e);
			}
		}
		for (r = n ? t.length - 1 : 0; r !== (n ? -1 : t.length);) {
			var i = t[r];
			i.tag === 6 ? (i = b(i), Zp(i, n)) : b(i).scrollIntoView(e), r += n ? -1 : 1;
		}
	};
	function Qp(e, t) {
		return e = b(e), $p(e, t), !1;
	}
	function $p(e, t) {
		e.reactFragments ??= /* @__PURE__ */ new Set(), e.reactFragments.add(t);
	}
	function em(e, t) {
		var n = t._eventListeners;
		if (n !== null) for (var r = 0; r < n.length; r++) {
			var i = n[r];
			e.addEventListener(i.type, i.attachedListener, Rp(i.optionsOrUseCapture));
		}
		e.nodeType !== 3 && (n = t._observers, n !== null && n.forEach(function(n) {
			for (var r = 0, i = 0; i < Kp.length; i++) {
				var a = Kp[i];
				(a.fragmentInstance !== t || a.observer !== n || a.instance !== e) && (Kp[r++] = a);
			}
			Kp.length = r, n.observe(e);
		}), $p(e, t));
	}
	function tm(e, t) {
		var n = t._eventListeners;
		if (n !== null) for (var r = 0; r < n.length; r++) {
			var i = n[r];
			e.removeEventListener(i.type, i.attachedListener, Rp(i.optionsOrUseCapture));
		}
		e.nodeType !== 3 && (n = t._observers, n !== null && n.forEach(function(n) {
			typeof n.rootMargin == "string" ? Jp(t, n, e) : n.unobserve(e);
		}), e.reactFragments != null && e.reactFragments.delete(t));
	}
	function nm(e) {
		var t = e.firstChild;
		for (t && t.nodeType === 10 && (t = t.nextSibling); t;) {
			var n = t;
			switch (t = t.nextSibling, n.nodeName) {
				case "HTML":
				case "HEAD":
				case "BODY":
					nm(n), kt(n);
					continue;
				case "SCRIPT":
				case "STYLE": continue;
				case "LINK": if (n.rel.toLowerCase() === "stylesheet") continue;
			}
			e.removeChild(n);
		}
	}
	function rm(e, t, n, r) {
		for (; e.nodeType === 1;) {
			var i = n;
			if (e.nodeName.toLowerCase() !== t.toLowerCase()) {
				if (!r && (e.nodeName !== "INPUT" || e.type !== "hidden")) break;
			} else if (!r) {
				if (t === "input" && e.type === "hidden") {
					var a = i.name == null ? null : "" + i.name;
					if (i.type === "hidden" && e.getAttribute("name") === a) return e;
				} else return e;
			} else if (!e[Dt]) switch (t) {
				case "meta":
					if (!e.hasAttribute("itemprop")) break;
					return e;
				case "link":
					if (a = e.getAttribute("rel"), a === "stylesheet" && e.hasAttribute("data-precedence") || a !== i.rel || e.getAttribute("href") !== (i.href == null || i.href === "" ? null : i.href) || e.getAttribute("crossorigin") !== (i.crossOrigin == null ? null : i.crossOrigin) || e.getAttribute("title") !== (i.title == null ? null : i.title)) break;
					return e;
				case "style":
					if (e.hasAttribute("data-precedence")) break;
					return e;
				case "script":
					if (a = e.getAttribute("src"), (a !== (i.src == null ? null : i.src) || e.getAttribute("type") !== (i.type == null ? null : i.type) || e.getAttribute("crossorigin") !== (i.crossOrigin == null ? null : i.crossOrigin)) && a && e.hasAttribute("async") && !e.hasAttribute("itemprop")) break;
					return e;
				default: return e;
			}
			if (e = lm(e.nextSibling), e === null) break;
		}
		return null;
	}
	function im(e, t, n) {
		if (t === "") return null;
		for (; e.nodeType !== 3;) if ((e.nodeType !== 1 || e.nodeName !== "INPUT" || e.type !== "hidden") && !n || (e = lm(e.nextSibling), e === null)) return null;
		return e;
	}
	function am(e, t) {
		for (; e.nodeType !== 8;) if ((e.nodeType !== 1 || e.nodeName !== "INPUT" || e.type !== "hidden") && !t || (e = lm(e.nextSibling), e === null)) return null;
		return e;
	}
	function om(e) {
		return e.data === "$?" || e.data === "$~";
	}
	function sm(e) {
		return e.data === "$!" || e.data === "$?" && e.ownerDocument.readyState !== "loading";
	}
	function cm(e, t) {
		var n = e.ownerDocument;
		if (e.data === "$~") e._reactRetry = t;
		else if (e.data !== "$?" || n.readyState !== "loading") t();
		else {
			var r = function() {
				t(), n.removeEventListener("DOMContentLoaded", r);
			};
			n.addEventListener("DOMContentLoaded", r), e._reactRetry = r;
		}
	}
	function lm(e) {
		for (; e != null; e = e.nextSibling) {
			var t = e.nodeType;
			if (t === 1 || t === 3) break;
			if (t === 8) {
				if (t = e.data, t === "$" || t === "$!" || t === "$?" || t === "$~" || t === "&" || t === "F!" || t === "F") break;
				if (t === "/$" || t === "/&") return null;
			}
		}
		return e;
	}
	var um = null;
	function dm(e) {
		e = e.nextSibling;
		for (var t = 0; e;) {
			if (e.nodeType === 8) {
				var n = e.data;
				if (n === "/$" || n === "/&") {
					if (t === 0) return lm(e.nextSibling);
					t--;
				} else n !== "$" && n !== "$!" && n !== "$?" && n !== "$~" && n !== "&" || t++;
			}
			e = e.nextSibling;
		}
		return null;
	}
	function fm(e) {
		e = e.previousSibling;
		for (var t = 0; e;) {
			if (e.nodeType === 8) {
				var n = e.data;
				if (n === "$" || n === "$!" || n === "$?" || n === "$~" || n === "&") {
					if (t === 0) return e;
					t--;
				} else n !== "/$" && n !== "/&" || t++;
			}
			e = e.previousSibling;
		}
		return null;
	}
	function pm(e, t) {
		function n() {
			r = !0;
		}
		if (e.ownerDocument.activeElement === e) return !0;
		var r = !1;
		try {
			e.ownerDocument.addEventListener("focus", n, !0), (e.focus || HTMLElement.prototype.focus).call(e, t);
		} finally {
			e.ownerDocument.removeEventListener("focus", n, !0);
		}
		return r;
	}
	function mm(e) {
		yp(function() {
			yp(function(t) {
				return e(t);
			});
		});
	}
	function hm(e, t, n) {
		switch (t = lp(n), e) {
			case "html":
				if (e = t.documentElement, !e) throw Error(s(452));
				return e;
			case "head":
				if (e = t.head, !e) throw Error(s(453));
				return e;
			case "body":
				if (e = t.body, !e) throw Error(s(454));
				return e;
			default: throw Error(s(451));
		}
	}
	function gm(e, t, n) {
		for (var r in n) {
			var i = n[r];
			n.hasOwnProperty(r) && i != null && $(e, t, r, null, rp, i);
		}
		n.dangerouslySetInnerHTML != null && (e.textContent = ""), e.onclick === hn && (e.onclick = null), kt(e);
	}
	function _m(e) {
		for (var t = e.attributes; t.length;) e.removeAttributeNode(t[0]);
		kt(e);
	}
	var vm = /* @__PURE__ */ new Map(), ym = /* @__PURE__ */ new Set();
	function bm(e) {
		if (typeof e.getRootNode == "function") {
			var t = e.getRootNode();
			if (t.nodeType === 9 || t.nodeType === 11) return t;
		}
		return e.nodeType === 9 ? e : e.ownerDocument;
	}
	var xm = L.d;
	L.d = {
		f: Sm,
		r: Cm,
		D: Em,
		C: Dm,
		L: Om,
		m: km,
		X: jm,
		S: Am,
		M: Mm
	};
	function Sm() {
		var e = xm.f(), t = zd();
		return e || t;
	}
	function Cm(e) {
		var t = jt(e);
		t !== null && t.tag === 5 && t.type === "form" ? ec(t) : xm.r(e);
	}
	var wm = typeof document > "u" ? null : document;
	function Tm(e, t, n) {
		var r = wm;
		if (r && typeof t == "string" && t) {
			var i = $t(t);
			i = "link[rel=\"" + e + "\"][href=\"" + i + "\"]", typeof n == "string" && (i += "[crossorigin=\"" + n + "\"]"), ym.has(i) || (ym.add(i), e = {
				rel: e,
				crossOrigin: n,
				href: t
			}, r.querySelector(i) === null && (t = r.createElement("link"), np(t, "link", e), V(t), r.head.appendChild(t)));
		}
	}
	function Em(e) {
		xm.D(e), Tm("dns-prefetch", e, null);
	}
	function Dm(e, t) {
		xm.C(e, t), Tm("preconnect", e, t);
	}
	function Om(e, t, n) {
		xm.L(e, t, n);
		var r = wm;
		if (r && e && t) {
			var i = "link[rel=\"preload\"][as=\"" + $t(t) + "\"]";
			t === "image" && n && n.imageSrcSet ? (i += "[imagesrcset=\"" + $t(n.imageSrcSet) + "\"]", typeof n.imageSizes == "string" && (i += "[imagesizes=\"" + $t(n.imageSizes) + "\"]")) : i += "[href=\"" + $t(e) + "\"]";
			var a = i;
			switch (t) {
				case "style":
					a = Pm(e);
					break;
				case "script": a = Rm(e);
			}
			if (!(vm.has(a) || (e = w({
				rel: "preload",
				href: t === "image" && n && n.imageSrcSet ? void 0 : e,
				as: t
			}, n), vm.set(a, e), r.querySelector(i) !== null || t === "style" && r.querySelector(Fm(a)) || t === "script" && r.querySelector(zm(a))))) {
				var o = r.createElement("link");
				np(o, "link", e), t === "style" && (o[Ot] = !0, o.onload = o.onerror = function() {
					Pt(o);
				}), V(o), r.head.appendChild(o);
			}
		}
	}
	function km(e, t) {
		xm.m(e, t);
		var n = wm;
		if (n && e) {
			var r = t && typeof t.as == "string" ? t.as : "script", i = "link[rel=\"modulepreload\"][as=\"" + $t(r) + "\"][href=\"" + $t(e) + "\"]", a = i;
			switch (r) {
				case "audioworklet":
				case "paintworklet":
				case "serviceworker":
				case "sharedworker":
				case "worker":
				case "script": a = Rm(e);
			}
			if (!vm.has(a) && (e = w({
				rel: "modulepreload",
				href: e
			}, t), vm.set(a, e), n.querySelector(i) === null)) {
				switch (r) {
					case "audioworklet":
					case "paintworklet":
					case "serviceworker":
					case "sharedworker":
					case "worker":
					case "script": if (n.querySelector(zm(a))) return;
				}
				r = n.createElement("link"), np(r, "link", e), V(r), n.head.appendChild(r);
			}
		}
	}
	function Am(e, t, n) {
		xm.S(e, t, n);
		var r = wm;
		if (r && e) {
			var i = Nt(r).hoistableStyles, a = Pm(e);
			t ||= "default";
			var o = i.get(a);
			if (!o) {
				var s = {
					loading: 0,
					preload: null
				};
				if (o = r.querySelector(Fm(a))) s.loading = 5;
				else {
					e = w({
						rel: "stylesheet",
						href: e,
						"data-precedence": t
					}, n), (n = vm.get(a)) && Hm(e, n);
					var c = o = r.createElement("link");
					V(c), np(c, "link", e), c._p = new Promise(function(e, t) {
						c.onload = e, c.onerror = t;
					}), c.addEventListener("load", function() {
						s.loading |= 1;
					}), c.addEventListener("error", function() {
						s.loading |= 2;
					}), s.loading |= 4, Vm(o, t, r);
				}
				o = {
					type: "stylesheet",
					instance: o,
					count: 1,
					state: s
				}, i.set(a, o);
			}
		}
	}
	function jm(e, t) {
		xm.X(e, t);
		var n = wm;
		if (n && e) {
			var r = Nt(n).hoistableScripts, i = Rm(e), a = r.get(i);
			a || (a = n.querySelector(zm(i)), a || (e = w({
				src: e,
				async: !0
			}, t), (t = vm.get(i)) && Um(e, t), a = n.createElement("script"), V(a), np(a, "link", e), n.head.appendChild(a)), a = {
				type: "script",
				instance: a,
				count: 1,
				state: null
			}, r.set(i, a));
		}
	}
	function Mm(e, t) {
		xm.M(e, t);
		var n = wm;
		if (n && e) {
			var r = Nt(n).hoistableScripts, i = Rm(e), a = r.get(i);
			a || (a = n.querySelector(zm(i)), a || (e = w({
				src: e,
				async: !0,
				type: "module"
			}, t), (t = vm.get(i)) && Um(e, t), a = n.createElement("script"), V(a), np(a, "link", e), n.head.appendChild(a)), a = {
				type: "script",
				instance: a,
				count: 1,
				state: null
			}, r.set(i, a));
		}
	}
	function Nm(e, t, n, r) {
		var i = (i = Se.current) ? bm(i) : null;
		if (!i) throw Error(s(446));
		switch (e) {
			case "meta":
			case "title": return null;
			case "style": return typeof n.precedence == "string" && typeof n.href == "string" ? (n = Pm(n.href), t = Nt(i).hoistableStyles, r = t.get(n), r || (r = {
				type: "style",
				instance: null,
				count: 0,
				state: null
			}, t.set(n, r)), r) : {
				type: "void",
				instance: null,
				count: 0,
				state: null
			};
			case "link":
				if (n.rel === "stylesheet" && typeof n.href == "string" && typeof n.precedence == "string") {
					e = Pm(n.href);
					var a = Nt(i).hoistableStyles, o = a.get(e);
					if (o || (i = i.ownerDocument || i, o = {
						type: "stylesheet",
						instance: null,
						count: 0,
						state: {
							loading: 0,
							preload: null
						}
					}, a.set(e, o), (a = i.querySelector(Fm(e))) ? a._p || (o.instance = a, o.state.loading = 5) : (a = vm.get(e), a || (a = {
						rel: "preload",
						as: "style",
						href: n.href,
						crossOrigin: n.crossOrigin,
						integrity: n.integrity,
						media: n.media,
						hrefLang: n.hrefLang,
						referrerPolicy: n.referrerPolicy
					}, vm.set(e, a)), Lm(i, e, a, o.state))), t && r === null) throw Error(s(528, ""));
					return o;
				}
				if (t && r !== null) throw Error(s(529, ""));
				return null;
			case "script": return t = n.async, n = n.src, typeof n == "string" && t && typeof t != "function" && typeof t != "symbol" ? (n = Rm(n), t = Nt(i).hoistableScripts, r = t.get(n), r || (r = {
				type: "script",
				instance: null,
				count: 0,
				state: null
			}, t.set(n, r)), r) : {
				type: "void",
				instance: null,
				count: 0,
				state: null
			};
			default: throw Error(s(444, e));
		}
	}
	function Pm(e) {
		return "href=\"" + $t(e) + "\"";
	}
	function Fm(e) {
		return "link[rel=\"stylesheet\"][" + e + "]";
	}
	function Im(e) {
		return w({}, e, {
			"data-precedence": e.precedence,
			precedence: null
		});
	}
	function Lm(e, t, n, r) {
		if (t = e.querySelector("link[rel=\"preload\"][as=\"style\"][" + t + "]")) {
			if (!0 !== t[Ot]) {
				r.loading = 1;
				return;
			}
		} else t = e.createElement("link"), t[Ot] = !0, t.onload = t.onerror = Pt.bind(null, t), np(t, "link", n), V(t), e.head.appendChild(t);
		r.preload = t, t.addEventListener("load", function() {
			return r.loading |= 1;
		}), t.addEventListener("error", function() {
			return r.loading |= 2;
		});
	}
	function Rm(e) {
		return "[src=\"" + $t(e) + "\"]";
	}
	function zm(e) {
		return "script[async]" + e;
	}
	function Bm(e, t, n) {
		if (t.count++, t.instance === null) switch (t.type) {
			case "style":
				var r = e.querySelector("style[data-href~=\"" + $t(n.href) + "\"]");
				if (r) return t.instance = r, V(r), r;
				var i = w({}, n, {
					"data-href": n.href,
					"data-precedence": n.precedence,
					href: null,
					precedence: null
				});
				return r = (e.ownerDocument || e).createElement("style"), V(r), np(r, "style", i), Vm(r, n.precedence, e), t.instance = r;
			case "stylesheet":
				i = Pm(n.href);
				var a = e.querySelector(Fm(i));
				if (a) return t.state.loading |= 4, t.instance = a, V(a), a;
				r = Im(n), (i = vm.get(i)) && Hm(r, i), a = (e.ownerDocument || e).createElement("link"), V(a);
				var o = a;
				return o._p = new Promise(function(e, t) {
					o.onload = e, o.onerror = t;
				}), np(a, "link", r), t.state.loading |= 4, Vm(a, n.precedence, e), t.instance = a;
			case "script": return a = Rm(n.src), (i = e.querySelector(zm(a))) ? (t.instance = i, V(i), i) : (r = n, (i = vm.get(a)) && (r = w({}, n), Um(r, i)), e = e.ownerDocument || e, i = e.createElement("script"), V(i), np(i, "link", r), e.head.appendChild(i), t.instance = i);
			case "void": return null;
			default: throw Error(s(443, t.type));
		}
		else t.type === "stylesheet" && !(t.state.loading & 4) && (r = t.instance, t.state.loading |= 4, Vm(r, n.precedence, e));
		return t.instance;
	}
	function Vm(e, t, n) {
		for (var r = n.querySelectorAll("link[rel=\"stylesheet\"][data-precedence],style[data-precedence]"), i = r.length ? r[r.length - 1] : null, a = i, o = 0; o < r.length; o++) {
			var s = r[o];
			if (s.dataset.precedence === t) a = s;
			else if (a !== i) break;
		}
		a ? a.parentNode.insertBefore(e, a.nextSibling) : (t = n.nodeType === 9 ? n.head : n, t.insertBefore(e, t.firstChild));
	}
	function Hm(e, t) {
		e.crossOrigin ??= t.crossOrigin, e.referrerPolicy ??= t.referrerPolicy, e.title ??= t.title;
	}
	function Um(e, t) {
		e.crossOrigin ??= t.crossOrigin, e.referrerPolicy ??= t.referrerPolicy, e.integrity ??= t.integrity;
	}
	var Wm = null;
	function Gm(e, t, n) {
		if (Wm === null) {
			var r = /* @__PURE__ */ new Map(), i = Wm = /* @__PURE__ */ new Map();
			i.set(n, r);
		} else i = Wm, r = i.get(n), r || (r = /* @__PURE__ */ new Map(), i.set(n, r));
		if (r.has(e)) return r;
		for (r.set(e, null), n = n.getElementsByTagName(e), i = 0; i < n.length; i++) {
			var a = n[i];
			if (!(a[Dt] || a[bt] || e === "link" && a.getAttribute("rel") === "stylesheet") && a.namespaceURI !== "http://www.w3.org/2000/svg") {
				var o = a.getAttribute(t) || "";
				o = e + o;
				var s = r.get(o);
				s ? s.push(a) : r.set(o, [a]);
			}
		}
		return r;
	}
	function Km(e, t, n) {
		e = e.ownerDocument || e, e.head.insertBefore(n, t === "title" ? e.querySelector("head > title") : null);
	}
	function qm(e, t, n) {
		if (n === 1 || t.itemProp != null) return !1;
		switch (e) {
			case "meta":
			case "title": return !0;
			case "style":
				if (typeof t.precedence != "string" || typeof t.href != "string" || t.href === "") break;
				return !0;
			case "link":
				if (typeof t.rel != "string" || typeof t.href != "string" || t.href === "" || t.onLoad || t.onError) break;
				return t.rel !== "stylesheet" || (e = t.disabled, typeof t.precedence == "string" && e == null);
			case "script": if (t.async && typeof t.async != "function" && typeof t.async != "symbol" && !t.onLoad && !t.onError && t.src && typeof t.src == "string") return !0;
		}
		return !1;
	}
	function Jm(e, t) {
		return e === "img" && t.src != null && t.src !== "" && t.onLoad == null && t.loading !== "lazy";
	}
	function Ym(e) {
		return !(e.type === "stylesheet" && !(e.state.loading & 3));
	}
	function Xm(e) {
		return (e.width || 100) * (e.height || 100) * (typeof devicePixelRatio == "number" ? devicePixelRatio : 1) * .25;
	}
	function Zm(e, t) {
		typeof t.decode == "function" && (e.imgCount++, t.complete || (e.imgBytes += Xm(t), e.suspenseyImages.push(t)), e = rh.bind(e), t.decode().then(e, e));
	}
	function Qm(e, t, n, r) {
		if (n.type === "stylesheet" && (typeof r.media != "string" || !1 !== matchMedia(r.media).matches) && !(n.state.loading & 4)) {
			if (n.instance === null) {
				var i = Pm(r.href), a = t.querySelector(Fm(i));
				if (a) {
					t = a._p, typeof t == "object" && t && typeof t.then == "function" && (e.count++, e = nh.bind(e), t.then(e, e)), n.state.loading |= 4, n.instance = a, V(a);
					return;
				}
				a = t.ownerDocument || t, r = Im(r), (i = vm.get(i)) && Hm(r, i), a = a.createElement("link"), V(a);
				var o = a;
				o._p = new Promise(function(e, t) {
					o.onload = e, o.onerror = t;
				}), np(a, "link", r), n.instance = a;
			}
			e.stylesheets === null && (e.stylesheets = /* @__PURE__ */ new Map()), e.stylesheets.set(n, t), (t = n.state.preload) && !(n.state.loading & 3) && (e.count++, n = nh.bind(e), t.addEventListener("load", n), t.addEventListener("error", n));
		}
	}
	var $m = 0;
	function eh(e, t) {
		return e.stylesheets && e.count === 0 && ah(e, e.stylesheets), 0 < e.count || 0 < e.imgCount ? function(n) {
			var r = setTimeout(function() {
				if (e.stylesheets && ah(e, e.stylesheets), e.unsuspend) {
					var t = e.unsuspend;
					e.unsuspend = null, t();
				}
			}, 6e4 + t);
			0 < e.imgBytes && $m === 0 && ($m = 62500 * op());
			var i = setTimeout(function() {
				if (e.waitingForImages = !1, e.count === 0 && (e.stylesheets && ah(e, e.stylesheets), e.unsuspend)) {
					var t = e.unsuspend;
					e.unsuspend = null, t();
				}
			}, (e.imgBytes > $m ? 50 : 800) + t);
			return e.unsuspend = n, function() {
				e.unsuspend = null, clearTimeout(r), clearTimeout(i);
			};
		} : null;
	}
	function th(e) {
		if (e.count === 0 && (e.imgCount === 0 || !e.waitingForImages)) {
			if (e.stylesheets) ah(e, e.stylesheets);
			else if (e.unsuspend) {
				var t = e.unsuspend;
				e.unsuspend = null, t();
			}
		}
	}
	function nh() {
		this.count--, th(this);
	}
	function rh() {
		this.imgCount--, th(this);
	}
	var ih = null;
	function ah(e, t) {
		e.stylesheets = null, e.unsuspend !== null && (e.count++, ih = /* @__PURE__ */ new Map(), t.forEach(oh, e), ih = null, nh.call(e));
	}
	function oh(e, t) {
		if (!(t.state.loading & 4)) {
			var n = ih.get(e);
			if (n) var r = n.get(null);
			else {
				n = /* @__PURE__ */ new Map(), ih.set(e, n);
				for (var i = e.querySelectorAll("link[data-precedence],style[data-precedence]"), a = 0; a < i.length; a++) {
					var o = i[a];
					(o.nodeName === "LINK" || o.getAttribute("media") !== "not all") && (n.set(o.dataset.precedence, o), r = o);
				}
				r && n.set(null, r);
			}
			i = t.instance, o = i.getAttribute("data-precedence"), a = n.get(o) || r, a === r && n.set(null, i), n.set(o, i), this.count++, r = nh.bind(this), i.addEventListener("load", r), i.addEventListener("error", r), a ? a.parentNode.insertBefore(i, a.nextSibling) : (e = e.nodeType === 9 ? e.head : e, e.insertBefore(i, e.firstChild)), t.state.loading |= 4;
		}
	}
	var sh = {
		$$typeof: k,
		Provider: null,
		Consumer: null,
		_currentValue: he,
		_currentValue2: he,
		_threadCount: 0
	};
	function ch(e, t, n, r, i, a, o, s, c) {
		this.tag = 1, this.containerInfo = e, this.pingCache = this.current = this.pendingChildren = null, this.timeoutHandle = -1, this.callbackNode = this.next = this.pendingContext = this.context = this.cancelPendingCommit = null, this.callbackPriority = 0, this.expirationTimes = ut(-1), this.entangledLanes = this.shellSuspendCounter = this.errorRecoveryDisabledLanes = this.expiredLanes = this.warmLanes = this.pingedLanes = this.suspendedLanes = this.pendingLanes = 0, this.entanglements = ut(0), this.hiddenUpdates = ut(null), this.identifierPrefix = r, this.onUncaughtError = i, this.onCaughtError = a, this.onRecoverableError = o, this.pooledCache = null, this.pooledCacheLanes = 0, this.formState = c, this.transitionTypes = null, this.incompleteTransitions = /* @__PURE__ */ new Map();
	}
	function lh(e, t, n, r, i, a, o, s, c, l, u, d) {
		return e = new ch(e, t, n, o, c, l, u, d, s), t = 1, !0 === a && (t |= 24), a = ki(3, null, null, t), e.current = a, a.stateNode = e, t = ka(), t.refCount++, e.pooledCache = t, t.refCount++, a.memoizedState = {
			element: r,
			isDehydrated: n,
			cache: t
		}, fo(a), e;
	}
	function uh(e) {
		return e ? e = Di : Di;
	}
	function dh(e, t, n, r, i, a) {
		i = uh(i), r.context === null ? r.context = i : r.pendingContext = i, r = mo(t), r.payload = { element: n }, a = a === void 0 ? null : a, a !== null && (r.callback = a), n = ho(e, r, t), n !== null && (Pd(n, e, t), go(n, e, t));
	}
	function fh(e, t) {
		if (e = e.memoizedState, e !== null && e.dehydrated !== null) {
			var n = e.retryLane;
			e.retryLane = n !== 0 && n < t ? n : t;
		}
	}
	function ph(e, t) {
		fh(e, t), (e = e.alternate) && fh(e, t);
	}
	function mh(e) {
		if (e.tag === 13 || e.tag === 31) {
			var t = wi(e, 67108864);
			t !== null && Pd(t, e, 67108864), ph(e, 67108864);
		}
	}
	function hh(e) {
		if (e.tag === 13 || e.tag === 31) {
			var t = jd();
			t = ht(t);
			var n = wi(e, t);
			n !== null && Pd(n, e, t), ph(e, t);
		}
	}
	var gh = !0;
	function _h(e, t, n, r) {
		var i = I.T;
		I.T = null;
		var a = L.p;
		try {
			L.p = 2, yh(e, t, n, r);
		} finally {
			L.p = a, I.T = i;
		}
	}
	function vh(e, t, n, r) {
		var i = I.T;
		I.T = null;
		var a = L.p;
		try {
			L.p = 8, yh(e, t, n, r);
		} finally {
			L.p = a, I.T = i;
		}
	}
	function yh(e, t, n, r) {
		if (gh) {
			var i = bh(r);
			if (i === null) Kf(e, t, r, xh, n), Mh(e, r);
			else if (Ph(i, e, t, n, r)) r.stopPropagation();
			else if (Mh(e, r), t & 4 && -1 < jh.indexOf(e)) {
				for (; i !== null;) {
					var a = jt(i);
					if (a !== null) switch (a.tag) {
						case 3:
							if (a = a.stateNode, a.current.memoizedState.isDehydrated) {
								var o = it(a.pendingLanes);
								if (o !== 0) {
									var s = a;
									for (s.pendingLanes |= 2, s.entangledLanes |= 2; o;) {
										var c = 1 << 31 - Ze(o);
										s.entanglements[1] |= c, o &= ~c;
									}
									Ef(a), !(q & 6) && (gd = Be() + 500, Df(0, !1));
								}
							}
							break;
						case 31:
						case 13: s = wi(a, 2), s !== null && Pd(s, a, 2), zd(), ph(a, 2);
					}
					if (a = bh(r), a === null && Kf(e, t, r, xh, n), a === i) break;
					i = a;
				}
				i !== null && r.stopPropagation();
			} else Kf(e, t, r, null, n);
		}
	}
	function bh(e) {
		return e = _n(e), Sh(e);
	}
	var xh = null;
	function Sh(e) {
		if (xh = null, e = At(e), e !== null) {
			var t = l(e);
			if (t === null) e = null;
			else {
				var n = t.tag;
				if (n === 13) {
					if (e = u(t), e !== null) return e;
					e = null;
				} else if (n === 31) {
					if (e = d(t), e !== null) return e;
					e = null;
				} else if (n === 3) {
					if (t.stateNode.current.memoizedState.isDehydrated) return t.tag === 3 ? t.stateNode.containerInfo : null;
					e = null;
				} else t !== e && (e = null);
			}
		}
		return xh = e, null;
	}
	function Ch(e) {
		switch (e) {
			case "beforetoggle":
			case "cancel":
			case "click":
			case "close":
			case "contextmenu":
			case "copy":
			case "cut":
			case "auxclick":
			case "dblclick":
			case "dragend":
			case "dragstart":
			case "drop":
			case "focusin":
			case "focusout":
			case "input":
			case "invalid":
			case "keydown":
			case "keypress":
			case "keyup":
			case "mousedown":
			case "mouseup":
			case "paste":
			case "pause":
			case "play":
			case "pointercancel":
			case "pointerdown":
			case "pointerup":
			case "ratechange":
			case "reset":
			case "seeked":
			case "submit":
			case "toggle":
			case "touchcancel":
			case "touchend":
			case "touchstart":
			case "volumechange":
			case "change":
			case "selectionchange":
			case "textInput":
			case "compositionstart":
			case "compositionend":
			case "compositionupdate":
			case "beforeblur":
			case "afterblur":
			case "beforeinput":
			case "blur":
			case "fullscreenchange":
			case "fullscreenerror":
			case "focus":
			case "hashchange":
			case "popstate":
			case "select":
			case "selectstart": return 2;
			case "drag":
			case "dragenter":
			case "dragexit":
			case "dragleave":
			case "dragover":
			case "mousemove":
			case "mouseout":
			case "mouseover":
			case "pointermove":
			case "pointerout":
			case "pointerover":
			case "resize":
			case "scroll":
			case "touchmove":
			case "wheel":
			case "mouseenter":
			case "mouseleave":
			case "pointerenter":
			case "pointerleave": return 8;
			case "message": switch (Ve()) {
				case He: return 2;
				case Ue: return 8;
				case We:
				case z: return 32;
				case Ge: return 268435456;
				default: return 32;
			}
			default: return 32;
		}
	}
	var wh = !1, Th = null, Eh = null, Dh = null, Oh = /* @__PURE__ */ new Map(), kh = /* @__PURE__ */ new Map(), Ah = [], jh = "mousedown mouseup touchcancel touchend touchstart auxclick dblclick pointercancel pointerdown pointerup dragend dragstart drop compositionend compositionstart keydown keypress keyup input textInput copy cut paste click change contextmenu reset".split(" ");
	function Mh(e, t) {
		switch (e) {
			case "focusin":
			case "focusout":
				Th = null;
				break;
			case "dragenter":
			case "dragleave":
				Eh = null;
				break;
			case "mouseover":
			case "mouseout":
				Dh = null;
				break;
			case "pointerover":
			case "pointerout":
				Oh.delete(t.pointerId);
				break;
			case "gotpointercapture":
			case "lostpointercapture": kh.delete(t.pointerId);
		}
	}
	function Nh(e, t, n, r, i, a) {
		return e === null || e.nativeEvent !== a ? (e = {
			blockedOn: t,
			domEventName: n,
			eventSystemFlags: r,
			nativeEvent: a,
			targetContainers: [i]
		}, t !== null && (t = jt(t), t !== null && mh(t)), e) : (e.eventSystemFlags |= r, t = e.targetContainers, i !== null && t.indexOf(i) === -1 && t.push(i), e);
	}
	function Ph(e, t, n, r, i) {
		switch (t) {
			case "focusin": return Th = Nh(Th, e, t, n, r, i), !0;
			case "dragenter": return Eh = Nh(Eh, e, t, n, r, i), !0;
			case "mouseover": return Dh = Nh(Dh, e, t, n, r, i), !0;
			case "pointerover":
				var a = i.pointerId;
				return Oh.set(a, Nh(Oh.get(a) || null, e, t, n, r, i)), !0;
			case "gotpointercapture": return a = i.pointerId, kh.set(a, Nh(kh.get(a) || null, e, t, n, r, i)), !0;
		}
		return !1;
	}
	function Fh(e) {
		var t = At(e.target);
		if (t !== null) {
			var n = l(t);
			if (n !== null) {
				if (t = n.tag, t === 13) {
					if (t = u(n), t !== null) {
						e.blockedOn = t, vt(e.priority, function() {
							hh(n);
						});
						return;
					}
				} else if (t === 31) {
					if (t = d(n), t !== null) {
						e.blockedOn = t, vt(e.priority, function() {
							hh(n);
						});
						return;
					}
				} else if (t === 3 && n.stateNode.current.memoizedState.isDehydrated) {
					e.blockedOn = n.tag === 3 ? n.stateNode.containerInfo : null;
					return;
				}
			}
		}
		e.blockedOn = null;
	}
	function Ih(e) {
		if (e.blockedOn !== null) return !1;
		for (var t = e.targetContainers; 0 < t.length;) {
			var n = bh(e.nativeEvent);
			if (n === null) {
				n = e.nativeEvent;
				var r = new n.constructor(n.type, n);
				gn = r, n.target.dispatchEvent(r), gn = null;
			} else return t = jt(n), t !== null && mh(t), e.blockedOn = n, !1;
			t.shift();
		}
		return !0;
	}
	function Lh(e, t, n) {
		Ih(e) && n.delete(t);
	}
	function Rh() {
		wh = !1, Th !== null && Ih(Th) && (Th = null), Eh !== null && Ih(Eh) && (Eh = null), Dh !== null && Ih(Dh) && (Dh = null), Oh.forEach(Lh), kh.forEach(Lh);
	}
	function zh(e, n) {
		e.blockedOn === n && (e.blockedOn = null, wh || (wh = !0, t.unstable_scheduleCallback(t.unstable_NormalPriority, Rh)));
	}
	var Bh = null;
	function Vh(e) {
		Bh !== e && (Bh = e, t.unstable_scheduleCallback(t.unstable_NormalPriority, function() {
			Bh === e && (Bh = null);
			for (var t = 0; t < e.length; t += 3) {
				var n = e[t], r = e[t + 1], i = e[t + 2];
				if (typeof r != "function") {
					if (Sh(r || n) === null) continue;
					break;
				}
				var a = jt(n);
				a !== null && (e.splice(t, 3), t -= 3, Qs(a, {
					pending: !0,
					data: i,
					method: n.method,
					action: r
				}, r, i));
			}
		}));
	}
	function Hh(e) {
		function t(t) {
			return zh(t, e);
		}
		Th !== null && zh(Th, e), Eh !== null && zh(Eh, e), Dh !== null && zh(Dh, e), Oh.forEach(t), kh.forEach(t);
		for (var n = 0; n < Ah.length; n++) {
			var r = Ah[n];
			r.blockedOn === e && (r.blockedOn = null);
		}
		for (; 0 < Ah.length && (n = Ah[0], n.blockedOn === null);) Fh(n), n.blockedOn === null && Ah.shift();
		if (n = (e.ownerDocument || e).$$reactFormReplay, n != null) for (r = 0; r < n.length; r += 3) {
			var i = n[r], a = n[r + 1], o = i[xt] || null;
			if (typeof a == "function") o || Vh(n);
			else if (o) {
				var s = null;
				if (a && a.hasAttribute("formAction")) {
					if (i = a, o = a[xt] || null) s = o.formAction;
					else if (Sh(i) !== null) continue;
				} else s = o.action;
				typeof s == "function" ? n[r + 1] = s : (n.splice(r, 3), r -= 3), Vh(n);
			}
		}
	}
	function Uh() {
		function e(e) {
			e.canIntercept && e.info === "react-transition" && e.intercept({
				handler: function() {
					return new Promise(function(e) {
						return i = e;
					});
				},
				focusReset: "manual",
				scroll: "manual"
			});
		}
		function t() {
			i !== null && (i(), i = null), r || setTimeout(n, 20);
		}
		function n() {
			if (!r && !navigation.transition) {
				var e = navigation.currentEntry;
				e && e.url != null && navigation.navigate(e.url, {
					state: e.getState(),
					info: "react-transition",
					history: "replace"
				});
			}
		}
		if (typeof navigation == "object") {
			var r = !1, i = null;
			return navigation.addEventListener("navigate", e), navigation.addEventListener("navigatesuccess", t), navigation.addEventListener("navigateerror", t), setTimeout(n, 100), function() {
				r = !0, navigation.removeEventListener("navigate", e), navigation.removeEventListener("navigatesuccess", t), navigation.removeEventListener("navigateerror", t), i !== null && (i(), i = null);
			};
		}
	}
	function Wh(e) {
		this._internalRoot = e;
	}
	Gh.prototype.render = Wh.prototype.render = function(e) {
		var t = this._internalRoot;
		if (t === null) throw Error(s(409));
		dh(t.current, jd(), e, t, null, null);
	}, Gh.prototype.unmount = Wh.prototype.unmount = function() {
		var e = this._internalRoot;
		if (e !== null) {
			this._internalRoot = null;
			var t = e.containerInfo;
			dh(e.current, 2, null, e, null, null), zd(), t[St] = null;
		}
	};
	function Gh(e) {
		this._internalRoot = e;
	}
	Gh.prototype.unstable_scheduleHydration = function(e) {
		if (e) {
			var t = _t();
			e = {
				blockedOn: null,
				target: e,
				priority: t
			};
			for (var n = 0; n < Ah.length && t !== 0 && t < Ah[n].priority; n++);
			Ah.splice(n, 0, e), n === 0 && Fh(e);
		}
	};
	var Kh = r.version;
	if (Kh !== "19.3.1") throw Error(s(527, Kh, "19.3.1"));
	L.findDOMNode = function(e) {
		var t = e._reactInternals;
		if (t === void 0) throw typeof e.render == "function" ? Error(s(188)) : (e = Object.keys(e).join(","), Error(s(268, e)));
		return e = p(t), e = e === null ? null : m(e), e = e === null ? null : e.stateNode;
	};
	var qh = {
		bundleType: 0,
		version: "19.3.1",
		rendererPackageName: "react-dom",
		currentDispatcherRef: I,
		reconcilerVersion: "19.3.1"
	};
	if (typeof __REACT_DEVTOOLS_GLOBAL_HOOK__ < "u") {
		var Jh = __REACT_DEVTOOLS_GLOBAL_HOOK__;
		if (!Jh.isDisabled && Jh.supportsFiber) try {
			Je = Jh.inject(qh), Ye = Jh;
		} catch {}
	}
	e.createRoot = function(e, t) {
		if (!c(e)) throw Error(s(299));
		var n = !1, r = "", i = xc, a = Sc, o = Cc;
		return t != null && (!0 === t.unstable_strictMode && (n = !0), t.identifierPrefix !== void 0 && (r = t.identifierPrefix), t.onUncaughtError !== void 0 && (i = t.onUncaughtError), t.onCaughtError !== void 0 && (a = t.onCaughtError), t.onRecoverableError !== void 0 && (o = t.onRecoverableError)), t = lh(e, 1, !1, null, null, n, r, null, i, a, o, Uh), e[St] = t.current, Wf(e), new Wh(t);
	};
})), c = /* @__PURE__ */ e(((e, t) => {
	function n() {
		if (typeof __REACT_DEVTOOLS_GLOBAL_HOOK__ < "u" && typeof __REACT_DEVTOOLS_GLOBAL_HOOK__.checkDCE == "function") try {
			__REACT_DEVTOOLS_GLOBAL_HOOK__.checkDCE(n);
		} catch (e) {
			console.error(e);
		}
	}
	n(), t.exports = s();
})), l = n(), u = c(), d = "login,signin,sso,cas/login,oauth,authorize,auth/login,passport";
function f(e, t) {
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
function p(e) {
	let t = (e || "").trim().match(/^(\d{1,2}):(\d{2})$/);
	if (!t) return null;
	let n = Number.parseInt(t[1], 10), r = Number.parseInt(t[2], 10);
	return n < 0 || n > 23 || r < 0 || r > 59 ? null : n * 60 + r;
}
function m(e, t) {
	if (t.workdaysOnly) {
		let t = e.getDay();
		if (t === 0 || t === 6) return "已开启「仅工作日巡检」，周末自动暂停";
	}
	if (!t.quietHoursEnabled) return null;
	let n = p(t.quietStart), r = p(t.quietEnd);
	if (n === null || r === null || n === r) return null;
	let i = e.getHours() * 60 + e.getMinutes();
	return (n < r ? i >= n && i < r : i >= n || i < r) ? `夜间免打扰时段（${t.quietStart}–${t.quietEnd}）暂停巡检` : null;
}
// extensions/web-sentinel/src/shared/client.ts
function h(e) {
	return (e || "").trim().replace(/\/+$/, "");
}
function g(e) {
	return {
		"Content-Type": "application/json",
		Authorization: `Bearer ${(e || "").trim()}`,
		"X-Web-Sentinel-Token": (e || "").trim()
	};
}
async function _(e) {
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
async function v(e) {
	let t = h(e.serverUrl);
	if (!t) throw Error("请先填写星序服务地址");
	if (!e.pairingToken.trim()) throw Error("请先填写配对 Token");
	return _(await fetch(`${t}/api/v1/web-sentinel/bridge/ping`, {
		method: "GET",
		headers: g(e.pairingToken)
	}));
}
async function y(e) {
	let t = h(e.serverUrl);
	if (!t || !e.pairingToken.trim()) throw Error("请先配置星序服务地址与配对 Token");
	return _(await fetch(`${t}/api/v1/web-sentinel/bridge/targets`, {
		method: "GET",
		headers: g(e.pairingToken)
	}));
}
async function b(e, t) {
	let n = h(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("未配置星序连接（请在「连接与设置」填入服务地址与配对 Token）");
	return _(await fetch(`${n}/api/v1/web-sentinel/bridge/events`, {
		method: "POST",
		headers: g(e.pairingToken),
		body: JSON.stringify(t)
	}));
}
async function x(e, t) {
	let n = h(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("请先在「设置」连接星序后再使用 AI 一句话配置");
	let r = await _(await fetch(`${n}/api/v1/web-sentinel/bridge/ai/plan`, {
		method: "POST",
		headers: g(e.pairingToken),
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
async function S(e, t) {
	let n = h(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("请先在「设置」连接星序后再使用 AI 清洗拆列");
	let r = await _(await fetch(`${n}/api/v1/web-sentinel/bridge/ai/clean`, {
		method: "POST",
		headers: g(e.pairingToken),
		body: JSON.stringify({
			columns: t.columns,
			rows: t.rows,
			instruction: t.goal || ""
		})
	}));
	return !r.summary && r.explanation && (r.summary = r.explanation), r;
}
async function ee(e, t) {
	let n = h(e.serverUrl);
	if (!n || !e.pairingToken.trim()) throw Error("请先在「设置」连接星序");
	return _(await fetch(`${n}/api/v1/web-sentinel/bridge/series/ingest`, {
		method: "POST",
		headers: g(e.pairingToken),
		body: JSON.stringify({
			source_rule: t.sourceRule || "",
			page_url: t.pageUrl,
			rows: t.rows
		})
	}));
}
// extensions/web-sentinel/src/shared/presets.ts
function te(e) {
	let t = (/* @__PURE__ */ new Date()).toISOString();
	return {
		id: `ac_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`,
		name: "新弹框自动点击规则",
		enabled: !0,
		urlPattern: "",
		triggerSelector: "",
		triggerText: "",
		clickSelector: "",
		clickText: "",
		onlyInOverlay: !0,
		delayMs: 300,
		cooldownSec: 3,
		showToast: !0,
		createdAt: t,
		updatedAt: t,
		...e
	};
}
function C() {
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
function ne(e) {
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
		authRedirectPatterns: d,
		actions: C(),
		createdAt: t,
		updatedAt: t,
		...e
	};
}
var w = [
	{
		id: "oa-approval-list",
		badge: "列表推荐",
		title: "列表新增条目监控",
		description: "监控目标列表每一行，出现新增条目时提取 Diff，写入待我决策、灵动岛或消息推送",
		build: (e) => {
			let t = C();
			return t.astrorderTodo.enabled = !0, t.astrorderDynamicIsland.enabled = !0, t.astrorderIM.enabled = !0, ne({
				name: "列表新增监控",
				urlPattern: e || "",
				targetUrl: e || "",
				captureMode: "list",
				conditionType: "list_added",
				scheduleEnabled: !0,
				scheduleIntervalMin: 5,
				patrolMode: "auto",
				actions: t
			});
		}
	},
	{
		id: "badge-counter-up",
		badge: "角标红点",
		title: "数字 / 角标增大监控",
		description: "圈选菜单栏未读数或数量角标，只要数字变大就立即告警",
		build: (e) => {
			let t = C();
			return t.astrorderTodo.enabled = !0, t.astrorderDynamicIsland.enabled = !0, ne({
				name: "数字角标变更提醒",
				urlPattern: e || "",
				targetUrl: e || "",
				captureMode: "dom",
				conditionType: "number_increased",
				scheduleEnabled: !0,
				scheduleIntervalMin: 3,
				patrolMode: "auto",
				actions: t
			});
		}
	},
	{
		id: "spa-xhr-json",
		badge: "SPA 接口",
		title: "XHR / Fetch 接口 JSON 监控",
		description: "绕过复杂前端渲染，直接旁路监听页面接口 JSON 字段（如 data.list 或 data.total）",
		build: (e) => {
			let t = C();
			return t.astrorderTodo.enabled = !0, t.astrorderDynamicIsland.enabled = !0, ne({
				name: "SPA 接口列表监听",
				urlPattern: e || "",
				targetUrl: e || "",
				captureMode: "xhr",
				xhrUrlPattern: "/api/*list*",
				xhrMethod: "ANY",
				xhrJsonPath: "data.list",
				xhrItemField: "title,owner",
				conditionType: "list_added",
				actions: t
			});
		}
	},
	{
		id: "keyword-alert",
		badge: "告警/监控",
		title: "页面异常关键词触发 Agent",
		description: "页面出现 ERROR / 失败 / 异常 / 紧急等关键词时自动唤醒 Agent 分析排查",
		build: (e) => {
			let t = C();
			return t.astrorderAgent.enabled = !0, t.astrorderDynamicIsland.enabled = !0, t.astrorderDynamicIsland.kind = "task_failed", ne({
				name: "页面异常关键词告警",
				urlPattern: e || "",
				targetUrl: e || "",
				captureMode: "dom",
				conditionType: "regex",
				conditionValue: "失败|异常|紧急|ERROR|CRITICAL",
				actions: t
			});
		}
	}
], re = "astrorder_web_sentinel_db", ie = 1, T = "scrape_results", E = "scrape_checkpoints", ae = null;
function D() {
	return typeof indexedDB > "u" ? Promise.reject(/* @__PURE__ */ Error("IndexedDB unavailable")) : ae ||= new Promise((e, t) => {
		let n = indexedDB.open(re, ie);
		n.onupgradeneeded = () => {
			let e = n.result;
			e.objectStoreNames.contains(T) || e.createObjectStore(T), e.objectStoreNames.contains(E) || e.createObjectStore(E);
		}, n.onsuccess = () => e(n.result), n.onerror = () => {
			ae = null, t(n.error || /* @__PURE__ */ Error("IndexedDB open failed"));
		};
	});
}
async function O(e, t) {
	let n = await D();
	return new Promise((r, i) => {
		let a = n.transaction(e, "readonly").objectStore(e).get(t);
		a.onsuccess = () => r(a.result ?? null), a.onerror = () => i(a.error);
	});
}
async function k(e, t, n) {
	let r = await D();
	return new Promise((i, a) => {
		let o = r.transaction(e, "readwrite");
		o.objectStore(e).put(n, t), o.oncomplete = () => i(), o.onerror = () => a(o.error);
	});
}
async function A(e, t) {
	let n = await D();
	return new Promise((r, i) => {
		let a = n.transaction(e, "readwrite");
		a.objectStore(e).delete(t), a.oncomplete = () => r(), a.onerror = () => i(a.error);
	});
}
async function oe(e) {
	try {
		e ? await k(T, "last", e) : await A(T, "last");
	} catch {}
}
async function j() {
	try {
		return await O(T, "last");
	} catch {
		return null;
	}
}
async function M(e) {
	try {
		e ? await k(E, "active", e) : await A(E, "active");
	} catch {}
}
async function se() {
	try {
		return await O(E, "active");
	} catch {
		return null;
	}
}
// extensions/web-sentinel/src/shared/storage.ts
var ce = "ws_settings_v1", le = "ws_rules_v1", ue = "ws_rule_states_v1", N = "ws_patrol_health_v1", de = "ws_event_logs_v1", P = "ws_cached_targets_v1", fe = "ws_scrape_tasks_v1", pe = "ws_scrape_progress_v1", me = "ws_scrape_last_result_v1", F = "ws_scrape_checkpoint_meta_v1", I = "ws_auto_click_rules_v1", L = "ws_auto_click_states_v1", he = "ws_config_sync_meta_v1", ge = {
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
async function _e() {
	let e = await chrome.storage.local.get(ce);
	return {
		...ge,
		...e[ce] || {}
	};
}
async function ve(e) {
	await chrome.storage.local.set({ [ce]: e });
}
async function ye() {
	let e = await chrome.storage.local.get(le);
	return Array.isArray(e[le]) ? e[le] : [];
}
async function R(e) {
	await chrome.storage.local.set({ [le]: e });
}
async function be(e) {
	let t = await ye(), n = t.findIndex((t) => t.id === e.id), r = {
		...e,
		updatedAt: (/* @__PURE__ */ new Date()).toISOString()
	};
	return n >= 0 ? t[n] = r : t.unshift(r), await R(t), t;
}
async function xe(e) {
	let t = (await ye()).filter((t) => t.id !== e);
	await R(t);
	let n = await Se();
	return n[e] && (delete n[e], await chrome.storage.local.set({ [ue]: n })), t;
}
Promise.resolve();
async function Se() {
	return (await chrome.storage.local.get(ue))[ue] || {};
}
Promise.resolve();
async function Ce() {
	return (await chrome.storage.local.get(N))[N] || {};
}
async function we() {
	let e = await chrome.storage.local.get(de);
	return Array.isArray(e[de]) ? e[de] : [];
}
async function Te() {
	await chrome.storage.local.set({ [de]: [] });
}
async function Ee() {
	return (await chrome.storage.local.get(P))[P] || null;
}
async function De(e) {
	await chrome.storage.local.set({ [P]: e });
}
async function Oe() {
	let e = await chrome.storage.local.get(fe);
	return Array.isArray(e[fe]) ? e[fe] : [];
}
async function ke(e) {
	await chrome.storage.local.set({ [fe]: e });
}
async function Ae(e) {
	let t = await Oe(), n = t.findIndex((t) => t.id === e.id), r = {
		...e,
		updatedAt: (/* @__PURE__ */ new Date()).toISOString()
	};
	return n >= 0 ? t[n] = r : t.unshift(r), await ke(t), t;
}
async function je(e) {
	let t = (await Oe()).filter((t) => t.id !== e);
	return await ke(t), t;
}
async function Me() {
	return (await chrome.storage.local.get(pe))[pe] || null;
}
async function Ne(e) {
	e === null ? await chrome.storage.local.remove(pe) : await chrome.storage.local.set({ [pe]: e });
}
async function Pe() {
	let e = await j();
	if (e) return e;
	let t = (await chrome.storage.local.get(me))[me];
	return !t || t.__idb ? null : t;
}
async function Fe(e) {
	if (await oe(e), e === null) await chrome.storage.local.remove(me);
	else {
		let t = {
			__idb: !0,
			id: e.id,
			rowCount: e.rows.length,
			updatedAt: Date.now()
		};
		await chrome.storage.local.set({ [me]: t });
	}
}
async function Ie() {
	return se();
}
async function Le(e) {
	await M(e), e ? await chrome.storage.local.set({ [F]: {
		taskId: e.taskId,
		taskName: e.taskName,
		currentPage: e.currentPage,
		rowCount: e.rows.length,
		updatedAt: e.updatedAt
	} }) : await chrome.storage.local.remove(F);
}
async function Re() {
	let e = await chrome.storage.local.get(I);
	return Array.isArray(e[I]) ? e[I] : [];
}
async function ze(e) {
	await chrome.storage.local.set({ [I]: e });
}
async function Be(e) {
	let t = await Re(), n = t.findIndex((t) => t.id === e.id), r = {
		...e,
		updatedAt: (/* @__PURE__ */ new Date()).toISOString()
	};
	return n >= 0 ? t[n] = r : t.unshift(r), await ze(t), t;
}
async function Ve(e) {
	let t = (await Re()).filter((t) => t.id !== e);
	await ze(t);
	let n = await He();
	return n[e] && (delete n[e], await chrome.storage.local.set({ [L]: n })), t;
}
Promise.resolve();
async function He() {
	return (await chrome.storage.local.get(L))[L] || {};
}
async function Ue() {
	let e = (await chrome.storage.local.get(he))[he];
	return !e || typeof e != "object" ? null : e;
}
// frontend/node_modules/react/cjs/react-jsx-runtime.production.js
var We = /* @__PURE__ */ e(((e) => {
	var t = Symbol.for("react.transitional.element"), n = Symbol.for("react.fragment");
	function r(e, n, r) {
		var i = null;
		if (r !== void 0 && (i = "" + r), n.key !== void 0 && (i = "" + n.key), "key" in n) for (var a in r = {}, n) a !== "key" && (r[a] = n[a]);
		else r = n;
		return n = r.ref, {
			$$typeof: t,
			type: e,
			key: i,
			ref: n === void 0 ? null : n,
			props: r
		};
	}
	e.Fragment = n, e.jsx = r, e.jsxs = r;
})), z = (/* @__PURE__ */ e(((e, t) => {
	t.exports = We();
})))();
function Ge({ size: e = 14, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.9",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [
			/* @__PURE__ */ (0, z.jsx)("circle", {
				cx: "12",
				cy: "12",
				r: "9"
			}),
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M12 3a9 9 0 0 1 9 9" }),
			/* @__PURE__ */ (0, z.jsx)("circle", {
				cx: "12",
				cy: "12",
				r: "2.6",
				fill: "currentColor",
				stroke: "none"
			})
		]
	});
}
function Ke({ size: e = 14, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.85",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [/* @__PURE__ */ (0, z.jsx)("circle", {
			cx: "12",
			cy: "12",
			r: "3"
		}), /* @__PURE__ */ (0, z.jsx)("path", { d: "M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z" })]
	});
}
function qe({ size: e = 13, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "2",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [
			/* @__PURE__ */ (0, z.jsx)("circle", {
				cx: "12",
				cy: "12",
				r: "8"
			}),
			/* @__PURE__ */ (0, z.jsx)("circle", {
				cx: "12",
				cy: "12",
				r: "2.2"
			}),
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M12 2v3M12 19v3M2 12h3M19 12h3" })
		]
	});
}
function Je({ size: e = 13, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.9",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M4.9 19.1C1 15.2 1 8.8 4.9 4.9" }),
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M7.8 16.2c-2.3-2.3-2.3-6.1 0-8.5" }),
			/* @__PURE__ */ (0, z.jsx)("circle", {
				cx: "12",
				cy: "12",
				r: "2"
			}),
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M16.2 7.8c2.3 2.3 2.3 6.1 0 8.5" }),
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M19.1 4.9C23 8.8 23 15.1 19.1 19" })
		]
	});
}
function Ye({ size: e = 13, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.9",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [/* @__PURE__ */ (0, z.jsx)("path", { d: "m12 3-1.9 5.1L5 10l5.1 1.9L12 17l1.9-5.1L19 10l-5.1-1.9L12 3Z" }), /* @__PURE__ */ (0, z.jsx)("path", { d: "M5 3v4M3 5h4M19 17v4M17 19h4" })]
	});
}
function Xe({ size: e = 12, className: t }) {
	return /* @__PURE__ */ (0, z.jsx)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "2.1",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: /* @__PURE__ */ (0, z.jsx)("polygon", { points: "6 4 20 12 6 20 6 4" })
	});
}
function Ze({ size: e = 12, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "2.1",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [/* @__PURE__ */ (0, z.jsx)("rect", {
			x: "6",
			y: "4",
			width: "4",
			height: "16",
			rx: "1"
		}), /* @__PURE__ */ (0, z.jsx)("rect", {
			x: "14",
			y: "4",
			width: "4",
			height: "16",
			rx: "1"
		})]
	});
}
function Qe({ size: e = 13, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.9",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [/* @__PURE__ */ (0, z.jsx)("path", { d: "M21 12a9 9 0 1 1-2.64-6.36" }), /* @__PURE__ */ (0, z.jsx)("path", { d: "M21 3v6h-6" })]
	});
}
function $e({ size: e = 13, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.9",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [/* @__PURE__ */ (0, z.jsx)("circle", {
			cx: "11",
			cy: "11",
			r: "7.5"
		}), /* @__PURE__ */ (0, z.jsx)("path", { d: "m20 20-3.8-3.8" })]
	});
}
function et({ size: e = 13, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.85",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M3 6h18" }),
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2" }),
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M19 6l-1 14a1 1 0 0 1-1 1H7a1 1 0 0 1-1-1L5 6" })
		]
	});
}
function tt({ size: e = 12, className: t }) {
	return /* @__PURE__ */ (0, z.jsx)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "2.3",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: /* @__PURE__ */ (0, z.jsx)("path", { d: "M5 12.5 10 17.5 19.5 7.5" })
	});
}
function nt({ size: e = 13, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.9",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M12 3v3" }),
			/* @__PURE__ */ (0, z.jsx)("rect", {
				x: "4",
				y: "6",
				width: "16",
				height: "12",
				rx: "3"
			}),
			/* @__PURE__ */ (0, z.jsx)("circle", {
				cx: "9.5",
				cy: "12",
				r: "1.2",
				fill: "currentColor",
				stroke: "none"
			}),
			/* @__PURE__ */ (0, z.jsx)("circle", {
				cx: "14.5",
				cy: "12",
				r: "1.2",
				fill: "currentColor",
				stroke: "none"
			}),
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M9 15.5h6" })
		]
	});
}
function rt({ size: e = 13, className: t }) {
	return /* @__PURE__ */ (0, z.jsx)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.95",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: /* @__PURE__ */ (0, z.jsx)("path", { d: "M13 2 4 14h7l-1 8 9-12h-7l1-8Z" })
	});
}
function it({ size: e = 13, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.9",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M8 6h13M8 12h13M8 18h13" }),
			/* @__PURE__ */ (0, z.jsx)("circle", {
				cx: "4",
				cy: "6",
				r: "1",
				fill: "currentColor",
				stroke: "none"
			}),
			/* @__PURE__ */ (0, z.jsx)("circle", {
				cx: "4",
				cy: "12",
				r: "1",
				fill: "currentColor",
				stroke: "none"
			}),
			/* @__PURE__ */ (0, z.jsx)("circle", {
				cx: "4",
				cy: "18",
				r: "1",
				fill: "currentColor",
				stroke: "none"
			})
		]
	});
}
function at({ size: e = 12, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.9",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M12 3v12" }),
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M7 10l5 5 5-5" }),
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M4 20h16" })
		]
	});
}
function ot({ size: e = 12, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.9",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [/* @__PURE__ */ (0, z.jsx)("rect", {
			x: "9",
			y: "9",
			width: "11",
			height: "11",
			rx: "2"
		}), /* @__PURE__ */ (0, z.jsx)("path", { d: "M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" })]
	});
}
function st({ size: e = 13, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.9",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [/* @__PURE__ */ (0, z.jsx)("path", { d: "m21 17-7.5-7.5-4 4L3 7" }), /* @__PURE__ */ (0, z.jsx)("path", { d: "M15 17h6v-6" })]
	});
}
function ct({ size: e = 12, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.9",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M14 3h7v7" }),
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M10 14L21 3" }),
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M20 14v5a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h5" })
		]
	});
}
function lt({ size: e = 13, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.9",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [/* @__PURE__ */ (0, z.jsx)("path", { d: "M19 12H5" }), /* @__PURE__ */ (0, z.jsx)("path", { d: "m11 6-6 6 6 6" })]
	});
}
function ut({ size: e = 12, className: t }) {
	return /* @__PURE__ */ (0, z.jsx)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "2.1",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: /* @__PURE__ */ (0, z.jsx)("path", { d: "M12 5v14M5 12h14" })
	});
}
function B({ size: e = 13, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "2",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [/* @__PURE__ */ (0, z.jsx)("circle", {
			cx: "12",
			cy: "12",
			r: "9"
		}), /* @__PURE__ */ (0, z.jsx)("path", { d: "M12 8v4.5M12 16h.01" })]
	});
}
function dt({ size: e = 13, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.9",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [/* @__PURE__ */ (0, z.jsx)("path", { d: "M22 2 11 13" }), /* @__PURE__ */ (0, z.jsx)("polygon", { points: "22 2 15 22 11 13 2 9 22 2" })]
	});
}
function ft({ size: e = 13, className: t }) {
	return /* @__PURE__ */ (0, z.jsxs)("svg", {
		width: e,
		height: e,
		viewBox: "0 0 24 24",
		fill: "none",
		stroke: "currentColor",
		strokeWidth: "1.85",
		strokeLinecap: "round",
		strokeLinejoin: "round",
		className: t,
		"aria-hidden": "true",
		children: [
			/* @__PURE__ */ (0, z.jsx)("rect", {
				x: "3",
				y: "3",
				width: "6",
				height: "5",
				rx: "1"
			}),
			/* @__PURE__ */ (0, z.jsx)("rect", {
				x: "15",
				y: "10",
				width: "6",
				height: "5",
				rx: "1"
			}),
			/* @__PURE__ */ (0, z.jsx)("rect", {
				x: "15",
				y: "17",
				width: "6",
				height: "4",
				rx: "1"
			}),
			/* @__PURE__ */ (0, z.jsx)("path", { d: "M6 8v11h9M6 12.5h9" })
		]
	});
}
// extensions/web-sentinel/src/sidepanel/AutoClickPanel.tsx
function pt(e) {
	if (!e) return "尚未触发";
	let t = new Date(e);
	if (Number.isNaN(t.getTime())) return "尚未触发";
	let n = (e) => String(e).padStart(2, "0");
	return `${n(t.getMonth() + 1)}-${n(t.getDate())} ${n(t.getHours())}:${n(t.getMinutes())}`;
}
function mt(e) {
	try {
		return `${new URL(e).origin}/*`;
	} catch {
		return e ? e.split("#")[0] : "";
	}
}
var ht = [
	{
		id: "dismiss-notice",
		label: "关闭「我知道了」弹框",
		build: (e) => te({
			name: "自动关闭「我知道了」弹框",
			urlPattern: e,
			clickText: "我知道了",
			onlyInOverlay: !0,
			delayMs: 300,
			cooldownSec: 3
		})
	},
	{
		id: "keep-alive",
		label: "超时确认自动续期",
		build: (e) => te({
			name: "会话超时自动点继续",
			urlPattern: e,
			triggerText: "/超时|过期|重新登录|保持登录/i",
			clickText: "继续",
			onlyInOverlay: !0,
			delayMs: 300,
			cooldownSec: 5
		})
	},
	{
		id: "confirm-ok",
		label: "自动点弹框「确定」",
		build: (e) => te({
			name: "自动确认提示弹框",
			urlPattern: e,
			clickText: "确定",
			onlyInOverlay: !0,
			delayMs: 300,
			cooldownSec: 3
		})
	}
];
function gt({ rules: e, states: t, pickedElement: n, onClearPicked: r, onStartPicker: i, onSaveRule: a, onToggleRule: o, onDeleteRule: s, onFlash: c }) {
	let [u, d] = (0, l.useState)(null), [f, p] = (0, l.useState)(!1), [m, h] = (0, l.useState)(null), [g, _] = (0, l.useState)(null), v = (0, l.useRef)(0), y = async () => {
		let e = (await chrome.tabs.query({
			active: !0,
			currentWindow: !0
		}))[0] || (await chrome.tabs.query({
			active: !0,
			lastFocusedWindow: !0
		}))[0];
		return !e?.id || !e.url || !/^https?:\/\//i.test(e.url) ? null : e;
	}, b = async (e) => {
		try {
			let t = await chrome.tabs.sendMessage(e, { type: "SENTINEL_PING" }, { frameId: 0 });
			(!t?.ok || (t.version || 0) < 16) && await chrome.scripting.executeScript({
				target: {
					tabId: e,
					allFrames: !0
				},
				files: ["content/content.js"]
			});
		} catch {
			await chrome.scripting.executeScript({
				target: {
					tabId: e,
					allFrames: !0
				},
				files: ["content/content.js"]
			});
		}
	}, x = async (e, t, n, r = !1) => {
		let i = ++v.current, a = await y();
		if (r || !t.trim()) _(null), a?.id && chrome.tabs.sendMessage(a.id, {
			type: "SENTINEL_INSPECT_SELECTOR",
			clear: !0
		}).catch(() => {});
		else if (!a?.id) i === v.current && _({
			key: e,
			ok: !1,
			text: "请先切到左侧普通网页（http/https）"
		});
		else try {
			await b(a.id);
			let r = await chrome.tabs.sendMessage(a.id, {
				type: "SENTINEL_INSPECT_SELECTOR",
				mode: "single",
				selector: t,
				label: n,
				scrollIntoView: !0
			});
			if (i !== v.current) return;
			if (!r) _({
				key: e,
				ok: !1,
				text: "未收到页面响应，请刷新左侧网页后重试"
			});
			else if (!r.ok || r.error) _({
				key: e,
				ok: !1,
				text: `选择器无效：${r.error || "请检查语法"}`
			});
			else if (!r.matchedCount) _({
				key: e,
				ok: !1,
				text: "当前页命中 0 项（若弹框尚未弹出属正常）"
			});
			else {
				let t = r.samples?.[0] ? ` · ${r.samples[0].slice(0, 18)}` : "";
				_({
					key: e,
					ok: !0,
					text: `已高亮命中 ${r.matchedCount} 项${t}`
				});
			}
		} catch {
			i === v.current && _({
				key: e,
				ok: !1,
				text: "无法高亮当前页，请刷新网页后重试"
			});
		}
	};
	(0, l.useEffect)(() => () => {
		x("", "", "", !0);
	}, []), (0, l.useEffect)(() => {
		if (!n || n.purpose !== "auto_click_trigger" && n.purpose !== "auto_click_target") return;
		let e = n;
		r();
		let t = mt(e.pageUrl), i = (e.sampleText || e.suggestedName || "").trim().slice(0, 16);
		d((n) => {
			let r = n || te({
				name: e.purpose === "auto_click_target" ? `自动点击「${i || "弹框按钮"}」` : `弹框触发「${i || "特定元素"}」`,
				urlPattern: t,
				onlyInOverlay: !0
			});
			return e.purpose === "auto_click_trigger" ? {
				...r,
				urlPattern: r.urlPattern || t,
				triggerSelector: e.selector
			} : {
				...r,
				urlPattern: r.urlPattern || t,
				clickSelector: e.selector,
				name: r.name === "新弹框自动点击规则" && i ? `自动点击「${i}」` : r.name
			};
		});
	}, [n, r]);
	let S = async () => {
		let e = await y();
		_(null), d(te({ urlPattern: e?.url ? mt(e.url) : "" }));
	}, ee = async (e) => {
		let t = ht.find((t) => t.id === e);
		if (!t) return;
		let n = await y();
		_(null), d(t.build(n?.url ? mt(n.url) : ""));
	}, C = async (e) => {
		if (!e.clickSelector.trim() && !e.clickText.trim()) c("err", "请先填写「点击目标选择器」或「按钮文字」");
		else {
			h(e.id);
			try {
				let t = await y();
				if (!t?.id) {
					c("err", "请先切到要测试的普通网页（http/https）");
					return;
				}
				await b(t.id);
				let n = await chrome.tabs.sendMessage(t.id, {
					type: "SENTINEL_TEST_AUTO_CLICK",
					rule: e
				});
				n?.ok ? c("ok", `测试成功：${n.detail || "已自动点击目标元素"}`) : c("info", n?.detail || "当前页面未命中匹配的可见弹框或按钮");
			} catch (e) {
				c("err", `测试点击失败：${e instanceof Error ? e.message : String(e)}`);
			} finally {
				h(null);
			}
		}
	}, ne = async () => {
		if (u) {
			if (!u.clickSelector.trim() && !u.clickText.trim()) c("err", "请至少填写「目标按钮选择器」或「按按钮文字匹配」其中一项");
			else {
				p(!0);
				try {
					await a({
						...u,
						name: u.name.trim() || "弹框自动点击规则",
						urlPattern: u.urlPattern.trim(),
						triggerSelector: u.triggerSelector.trim(),
						triggerText: u.triggerText.trim(),
						clickSelector: u.clickSelector.trim(),
						clickText: u.clickText.trim(),
						delayMs: Math.max(0, Math.min(1e4, Number(u.delayMs) || 0)),
						cooldownSec: Math.max(1, Math.min(3600, Number(u.cooldownSec) || 3))
					}), x("", "", "", !0), d(null);
				} finally {
					p(!1);
				}
			}
		}
	};
	return /* @__PURE__ */ (0, z.jsxs)("section", {
		"aria-label": "弹框自动点击",
		children: [/* @__PURE__ */ (0, z.jsxs)("div", {
			className: "sp-section-head",
			style: { marginTop: 6 },
			children: [/* @__PURE__ */ (0, z.jsxs)("div", {
				className: "sp-section-label",
				children: [/* @__PURE__ */ (0, z.jsx)("span", { children: "弹框自动点击" }), /* @__PURE__ */ (0, z.jsx)("span", {
					className: "sp-count-box",
					children: e.length
				})]
			}), /* @__PURE__ */ (0, z.jsxs)("div", {
				className: "sp-row",
				style: { gap: 6 },
				children: [
					/* @__PURE__ */ (0, z.jsxs)("button", {
						type: "button",
						className: "sp-flat-act is-primary",
						title: "在当前网页直接点选弹框内的按钮并自动生成规则",
						onClick: () => i({
							listMode: !1,
							purpose: "auto_click_target"
						}),
						children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 11 }), " 点选弹框按钮"]
					}),
					/* @__PURE__ */ (0, z.jsx)("span", { className: "sp-vsep" }),
					/* @__PURE__ */ (0, z.jsxs)("button", {
						type: "button",
						className: "sp-flat-act",
						onClick: () => void S(),
						children: [/* @__PURE__ */ (0, z.jsx)(ut, { size: 11 }), " 新建"]
					})
				]
			})]
		}), u ? /* @__PURE__ */ (0, z.jsxs)("div", {
			className: "sp-card",
			style: { gap: 10 },
			children: [
				/* @__PURE__ */ (0, z.jsxs)("div", {
					className: "sp-row-between",
					children: [/* @__PURE__ */ (0, z.jsx)("strong", {
						className: "sp-section-title",
						children: "配置弹框自动点击规则"
					}), /* @__PURE__ */ (0, z.jsx)("button", {
						type: "button",
						className: "sp-flat-act",
						onClick: () => {
							x("", "", "", !0), d(null);
						},
						children: "取消"
					})]
				}),
				/* @__PURE__ */ (0, z.jsxs)("div", {
					className: "sp-field",
					children: [/* @__PURE__ */ (0, z.jsx)("label", {
						className: "sp-label",
						children: "规则名称"
					}), /* @__PURE__ */ (0, z.jsx)("input", {
						className: "sp-input",
						value: u.name,
						onChange: (e) => d({
							...u,
							name: e.target.value
						}),
						placeholder: "例如：自动关闭公告弹框"
					})]
				}),
				/* @__PURE__ */ (0, z.jsxs)("div", {
					className: "sp-field",
					children: [/* @__PURE__ */ (0, z.jsx)("label", {
						className: "sp-label",
						children: "生效网址模式（支持 * 通配，留空则对所有网页生效）"
					}), /* @__PURE__ */ (0, z.jsx)("input", {
						className: "sp-input sp-mono",
						value: u.urlPattern,
						onChange: (e) => d({
							...u,
							urlPattern: e.target.value
						}),
						placeholder: "https://example.com/*"
					})]
				}),
				/* @__PURE__ */ (0, z.jsxs)("div", {
					className: "sp-action-box",
					style: { gap: 6 },
					children: [
						/* @__PURE__ */ (0, z.jsx)("strong", {
							style: { fontSize: 12 },
							children: "触发条件：当页面出现该特定元素 / 弹框时（选填）"
						}),
						/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-row",
							style: { gap: 4 },
							children: [/* @__PURE__ */ (0, z.jsx)("input", {
								className: "sp-input sp-mono",
								style: { flex: 1 },
								value: u.triggerSelector,
								onFocus: () => void x("ac_trigger", u.triggerSelector, "弹框触发元素"),
								onBlur: () => void x("ac_trigger", "", "", !0),
								onChange: (e) => d({
									...u,
									triggerSelector: e.target.value
								}),
								placeholder: "弹框或特征元素 CSS 选择器（可选，点右侧点选）"
							}), /* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-btn accent sm",
								onClick: () => i({
									listMode: !1,
									purpose: "auto_click_trigger"
								}),
								children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 11 }), " 点选"]
							})]
						}),
						g?.key === "ac_trigger" && /* @__PURE__ */ (0, z.jsx)("span", {
							className: "sp-muted",
							style: { color: g.ok ? "var(--ok)" : "var(--warn)" },
							children: g.text
						}),
						/* @__PURE__ */ (0, z.jsx)("input", {
							className: "sp-input",
							value: u.triggerText,
							onChange: (e) => d({
								...u,
								triggerText: e.target.value
							}),
							placeholder: "弹框需包含的关键词或 /正则/i（可选，如 系统公告）"
						}),
						/* @__PURE__ */ (0, z.jsxs)("label", {
							className: "sp-check",
							children: [/* @__PURE__ */ (0, z.jsx)("input", {
								type: "checkbox",
								checked: u.onlyInOverlay,
								onChange: (e) => d({
									...u,
									onlyInOverlay: e.target.checked
								})
							}), /* @__PURE__ */ (0, z.jsx)("span", { children: "仅在可见弹框 / 遮罩层内匹配（防止误点正文普通按钮）" })]
						})
					]
				}),
				/* @__PURE__ */ (0, z.jsxs)("div", {
					className: "sp-action-box",
					style: { gap: 6 },
					children: [
						/* @__PURE__ */ (0, z.jsx)("strong", {
							style: { fontSize: 12 },
							children: "自动点击目标（至少填一项）"
						}),
						/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-row",
							style: { gap: 4 },
							children: [/* @__PURE__ */ (0, z.jsx)("input", {
								className: "sp-input sp-mono",
								style: { flex: 1 },
								value: u.clickSelector,
								onFocus: () => void x("ac_target", u.clickSelector, "弹框目标按钮"),
								onBlur: () => void x("ac_target", "", "", !0),
								onChange: (e) => d({
									...u,
									clickSelector: e.target.value
								}),
								placeholder: "要点击的按钮 CSS 选择器（点右侧点选）"
							}), /* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-btn accent sm",
								onClick: () => i({
									listMode: !1,
									purpose: "auto_click_target"
								}),
								children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 11 }), " 点选"]
							})]
						}),
						g?.key === "ac_target" && /* @__PURE__ */ (0, z.jsx)("span", {
							className: "sp-muted",
							style: { color: g.ok ? "var(--ok)" : "var(--warn)" },
							children: g.text
						}),
						/* @__PURE__ */ (0, z.jsx)("input", {
							className: "sp-input",
							value: u.clickText,
							onChange: (e) => d({
								...u,
								clickText: e.target.value
							}),
							placeholder: "按按钮文字匹配（如 我知道了 / 确定 / 关闭，或 /确定|关闭/i）"
						})
					]
				}),
				/* @__PURE__ */ (0, z.jsxs)("div", {
					className: "sp-field-grid",
					children: [/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-field",
						children: [/* @__PURE__ */ (0, z.jsx)("label", {
							className: "sp-label",
							children: "出现后延迟 (ms)"
						}), /* @__PURE__ */ (0, z.jsx)("input", {
							type: "number",
							min: 0,
							max: 1e4,
							className: "sp-input sp-mono",
							value: u.delayMs,
							onChange: (e) => d({
								...u,
								delayMs: Math.max(0, Number(e.target.value) || 0)
							})
						})]
					}), /* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-field",
						children: [/* @__PURE__ */ (0, z.jsx)("label", {
							className: "sp-label",
							children: "冷却间隔 (秒)"
						}), /* @__PURE__ */ (0, z.jsx)("input", {
							type: "number",
							min: 1,
							max: 3600,
							className: "sp-input sp-mono",
							value: u.cooldownSec,
							onChange: (e) => d({
								...u,
								cooldownSec: Math.max(1, Number(e.target.value) || 3)
							})
						})]
					})]
				}),
				/* @__PURE__ */ (0, z.jsxs)("label", {
					className: "sp-check",
					children: [/* @__PURE__ */ (0, z.jsx)("input", {
						type: "checkbox",
						checked: u.showToast !== !1,
						onChange: (e) => d({
							...u,
							showToast: e.target.checked
						})
					}), /* @__PURE__ */ (0, z.jsx)("span", { children: "自动点击后在网页右下角显示轻提示" })]
				}),
				/* @__PURE__ */ (0, z.jsxs)("div", {
					className: "sp-row-between",
					style: { marginTop: 2 },
					children: [/* @__PURE__ */ (0, z.jsxs)("button", {
						type: "button",
						className: "sp-btn sm",
						disabled: m === u.id,
						onClick: () => void C(u),
						children: [
							/* @__PURE__ */ (0, z.jsx)(Xe, { size: 10 }),
							" ",
							m === u.id ? "尝试中…" : "试点一次"
						]
					}), /* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-row",
						style: { gap: 6 },
						children: [/* @__PURE__ */ (0, z.jsx)("button", {
							type: "button",
							className: "sp-btn ghost sm",
							onClick: () => {
								x("", "", "", !0), d(null);
							},
							children: "取消"
						}), /* @__PURE__ */ (0, z.jsx)("button", {
							type: "button",
							className: "sp-btn accent sm",
							disabled: f,
							onClick: () => void ne(),
							children: f ? "保存中…" : "保存规则"
						})]
					})]
				})
			]
		}) : e.length === 0 ? /* @__PURE__ */ (0, z.jsxs)("div", {
			className: "sp-card",
			style: { gap: 8 },
			children: [/* @__PURE__ */ (0, z.jsx)("p", {
				className: "sp-muted",
				style: { margin: 0 },
				children: "当网页弹出公告、确认框或超时提示等特定弹框时，哨兵可自动帮你点击关闭或确认（浏览与采集时均自动生效）。"
			}), /* @__PURE__ */ (0, z.jsx)("div", {
				className: "sp-row",
				style: {
					gap: 6,
					flexWrap: "wrap"
				},
				children: ht.map((e) => /* @__PURE__ */ (0, z.jsx)("button", {
					type: "button",
					className: "sp-btn sm",
					onClick: () => void ee(e.id),
					children: e.label
				}, e.id))
			})]
		}) : e.map((e) => {
			let n = t[e.id], r = e.clickText ? `点击「${e.clickText}」` : `点击 ${e.clickSelector.slice(0, 26)}`, i = e.triggerText ? `含「${e.triggerText}」` : e.triggerSelector ? `元素 ${e.triggerSelector.slice(0, 22)}` : e.onlyInOverlay ? "任意可见弹框" : "匹配即点";
			return /* @__PURE__ */ (0, z.jsxs)("article", {
				className: "sp-rule-card",
				children: [
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-rule-head",
						children: [/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-rule-title-wrap",
							children: [/* @__PURE__ */ (0, z.jsx)("span", {
								className: `sp-diode ${e.enabled ? "green" : ""}`,
								"aria-hidden": "true"
							}), /* @__PURE__ */ (0, z.jsx)("span", {
								className: "sp-rule-name",
								title: e.name,
								children: e.name
							})]
						}), /* @__PURE__ */ (0, z.jsxs)("label", {
							className: "sp-toggle",
							title: e.enabled ? "规则已开启（点击暂停）" : "规则已暂停（点击开启）",
							children: [/* @__PURE__ */ (0, z.jsx)("input", {
								type: "checkbox",
								checked: e.enabled,
								onChange: () => void o(e)
							}), /* @__PURE__ */ (0, z.jsx)("span", { className: "sp-toggle-track" })]
						})]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-rule-strip",
						children: [/* @__PURE__ */ (0, z.jsxs)("span", {
							className: "sp-rule-strip-left",
							children: [
								/* @__PURE__ */ (0, z.jsx)("strong", { children: i }),
								" → ",
								r
							]
						}), /* @__PURE__ */ (0, z.jsx)("span", {
							className: "sp-rule-strip-right",
							children: e.onlyInOverlay ? "仅弹框内" : "全页"
						})]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-rule-reading",
						title: e.urlPattern || "全部网页",
						children: [/* @__PURE__ */ (0, z.jsxs)("span", {
							className: "sp-rule-reading-left",
							children: [
								e.urlPattern || "全部网页",
								" · ",
								pt(n?.lastClickedAt)
							]
						}), /* @__PURE__ */ (0, z.jsxs)("span", {
							className: "sp-rule-reading-right ok",
							children: [
								"已点 ",
								n?.clickCount || 0,
								" 次"
							]
						})]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-rule-foot",
						children: [/* @__PURE__ */ (0, z.jsxs)("button", {
							type: "button",
							className: "sp-flat-act is-primary",
							disabled: m === e.id,
							onClick: () => void C(e),
							children: [/* @__PURE__ */ (0, z.jsx)(Xe, { size: 10 }), m === e.id ? "尝试中…" : "试点一次"]
						}), /* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-row",
							style: { gap: 8 },
							children: [/* @__PURE__ */ (0, z.jsx)("button", {
								type: "button",
								className: "sp-flat-act",
								onClick: () => {
									_(null), d(e);
								},
								children: "编辑"
							}), /* @__PURE__ */ (0, z.jsx)("button", {
								type: "button",
								className: "sp-flat-act is-danger",
								onClick: () => void s(e.id),
								children: "删除"
							})]
						})]
					})
				]
			}, e.id);
		})]
	});
}
// extensions/web-sentinel/src/shared/scrape.ts
function _t(e) {
	return {
		id: `fld_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 5)}`,
		name: "字段",
		selector: "",
		extractType: "text",
		attrName: "",
		...e
	};
}
function vt(e) {
	return {
		id: `prm_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 5)}`,
		key: "item_id",
		label: "查询入参",
		defaultValue: "",
		placeholder: "输入查询条件…",
		...e
	};
}
function yt(e) {
	return {
		id: `stp_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 5)}`,
		type: "click_text",
		label: "页面操作",
		selector: "",
		matchText: "",
		paramKey: "",
		staticValue: "",
		ms: 500,
		optional: !1,
		...e
	};
}
function bt(e, t) {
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
function xt(e) {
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
function St(e) {
	let t = (e.targetUrl || "").trim();
	if (/^https?:\/\//i.test(t)) return t;
	let n = (e.urlPattern || "").trim();
	return /^https?:\/\//i.test(n) && !n.includes("*") ? n : "";
}
function Ct(e, t = []) {
	let n = (/* @__PURE__ */ new Date()).toISOString(), r = (e.name || "采集方案").replace(/\s*\(副本(?:\s*\d+)?\)\s*$/, "").trim() || "采集方案", i = new Set(t.map((e) => e.trim())), a = `${r} (副本)`, o = 2;
	for (; i.has(a);) a = `${r} (副本 ${o++})`;
	let s = `${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 5)}`, c = JSON.parse(JSON.stringify(e));
	return {
		...c,
		id: `scrape_${s}`,
		name: a,
		fields: (c.fields || []).map((e, t) => ({
			...e,
			id: `fld_${s}_${t}`
		})),
		inputParams: (c.inputParams || []).map((e, t) => ({
			...e,
			id: `prm_${s}_${t}`
		})),
		preSteps: (c.preSteps || []).map((e, t) => ({
			...e,
			id: `stp_${s}_${t}`
		})),
		...c.detailEnrich ? { detailEnrich: {
			...c.detailEnrich,
			fields: (c.detailEnrich.fields || []).map((e, t) => ({
				...e,
				id: `dfld_${s}_${t}`
			})),
			drawerPreSteps: (c.detailEnrich.drawerPreSteps || []).map((e, t) => ({
				...e,
				id: `dstp_${s}_${t}`
			}))
		} } : {},
		createdAt: n,
		updatedAt: n
	};
}
function wt(e, t) {
	let n = St(e), r = bt(e, t), i = (e.inputParams || []).filter((e) => (e.key || "").trim()), a = [`请使用星序网页哨兵执行已保存的采集方案「${e.name}」（task_id: ${e.id}）完成今日数据采集与分析：`];
	if (n && a.push(`- 目标页面：${n}（执行时自动新建标签页并在采集完成后关闭）`), a.push("- 导出规则：每一组入参单独执行一次采集，导出为一份独立的 CSV 文件保存到今日目录（如 ./exports/<今日日期>/），不要把多组入参混在一个文件里。"), i.length > 0) {
		let t = i.map((e) => `${e.label || e.key} (${e.key})`), n = i.map((e) => r[e.key.trim()] || e.defaultValue || `<填写${e.label || e.key}>`), o = i.map((e, t) => t === i.length - 1 ? `<填写第2个${e.label || e.key}>` : n[t]);
		a.push(""), a.push("### 待采集入参清单（按需增删修改以下行，每行对应一个独立 CSV 文件）"), a.push(`| # | ${t.join(" | ")} |`), a.push(`| --- | ${i.map(() => "---").join(" | ")} |`), a.push(`| 1 | ${n.join(" | ")} |`), a.push(`| 2 | ${o.join(" | ")} |`);
		let s = {};
		for (let e of i) {
			let t = e.key.trim();
			s[t] = r[t] || e.defaultValue || `<${t}>`;
		}
		let c = JSON.stringify({
			task_id: e.id,
			open_new_tab: !0,
			output_dir: "./exports/<今日日期>",
			params: s
		});
		a.push(""), a.push("### 执行方式"), a.push("1. 按上表逐行串行调用以下命令（每行一组 `params`，自动产出一份对应 CSV 文件，返回结果中的 `csv_path` 即为该组入参导出的完整 CSV 路径）："), a.push("```bash"), a.push(`aoa ext call web-sentinel remote_scrape --json '${c}'`), a.push("```"), a.push("2. 若某组入参提示登录态过期或验证码拦截，请记录失败项并提醒我处理，其余已成功导出的文件正常保留。"), a.push("3. 全部采集完成后，依次读取每次返回的 `csv_path` 对应 CSV 文件，输出清晰的数据汇总表、核心指标变化与异常波动分析，并列出各导出文件路径。");
	} else {
		let t = JSON.stringify({
			task_id: e.id,
			open_new_tab: !0,
			output_dir: "./exports/<今日日期>"
		});
		a.push(""), a.push("### 执行方式"), a.push("1. 调用以下命令执行采集并导出 CSV 文件："), a.push("```bash"), a.push(`aoa ext call web-sentinel remote_scrape --json '${t}'`), a.push("```"), a.push("2. 读取导出的完整 CSV 文件，输出结构化汇总表、关键趋势分析与异常项提醒。");
	}
	return a.join("\n");
}
var Tt = [
	{
		id: "ecommerce-list",
		badge: "电商推荐",
		title: "电商商品列表自动翻页",
		description: "自动吸附多列商品卡片并识别标题/价格/销量/店铺/主图/链接，支持懒加载滚屏与防风控延迟",
		build: (e, t, n) => xt({
			name: t ? `${t.slice(0, 16)} 商品采集` : "电商商品列表采集",
			urlPattern: e ? e.split("#")[0] : "",
			targetUrl: e ? e.split("#")[0] : "",
			mode: "list",
			paginationMode: "click_next",
			maxPages: 5,
			maxItems: 200,
			waitMs: 2200,
			preScrollPage: !0,
			humanDelayJitter: !0,
			deliverFormat: "csv",
			sessionKey: n || "",
			promptTemplate: "【电商商品采集与比价分析】\n任务：{{task.name}}\n来源：{{page.title}}\n链接：{{page.url}}\n共采集 {{scrape.pages}} 页，合计 {{scrape.count}} 款商品：\n\n{{scrape.data}}\n\n请帮我做结构化商品分析：\n1. 价格分布（最低/最高/中位价）与主流价格带\n2. 综合价格、销量与店铺可信度，推荐性价比 Top 5 并附上链接\n3. 标出疑似引流低价款、异常标价或需要重点避坑的SKU。"
		})
	},
	{
		id: "table-pagination",
		badge: "OA / 后台",
		title: "后台表格自动翻页采集",
		description: "点选一行自动吸附整行并读取表头列，支持 AntD / ElementUI / 传统分页表格",
		build: (e, t, n) => xt({
			name: t ? `${t.slice(0, 18)} 采集` : "表格翻页采集",
			urlPattern: e ? e.split("#")[0] : "",
			targetUrl: e ? e.split("#")[0] : "",
			mode: "list",
			paginationMode: "click_next",
			maxPages: 10,
			maxItems: 500,
			waitMs: 1500,
			preScrollPage: !1,
			humanDelayJitter: !0,
			deliverFormat: "markdown",
			sessionKey: n || ""
		})
	},
	{
		id: "multi-tab-compare",
		badge: "多页对比",
		title: "已打开同类商品页批量对比",
		description: "在浏览器先打开多个候选商品详情页，点选要抓的字段后一键汇总所有同类标签页交给 Agent 横向对比",
		build: (e, t, n) => {
			let r = "";
			try {
				e && (r = `${new URL(e).origin}/*`);
			} catch {
				r = e || "";
			}
			return xt({
				name: t ? `${t.slice(0, 16)} 多页对比` : "多商品详情页对比采集",
				urlPattern: r,
				mode: "single",
				paginationMode: "all_matching_tabs",
				maxPages: 20,
				maxItems: 50,
				waitMs: 1e3,
				preScrollPage: !1,
				humanDelayJitter: !1,
				deliverFormat: "markdown",
				sessionKey: n || "",
				promptTemplate: "【多商品详情横向对比】\n共从已打开的 {{scrape.pages}} 个商品详情页提取 {{scrape.count}} 条数据：\n\n{{scrape.data}}\n\n请帮我制作清晰的横向对比表，分析核心参数差异、优缺点，并给出采购/选购建议。"
			});
		}
	},
	{
		id: "drawer-table",
		badge: "抽屉 / 入参",
		title: "条件入参 + 抽屉明细表格采集",
		description: "适用于 URL 无入参的业务后台（如 ERP / OA / 报表系统）：采集前自动选择筛选条件并查询，逐行点击「查看详情」抽屉并按明细行 1:N 展开表格导出 CSV",
		build: (e, t, n) => xt({
			name: t ? `${t.slice(0, 14)} 抽屉明细采集` : "抽屉明细表格采集",
			urlPattern: e ? e.split("#")[0] : "",
			targetUrl: e ? e.split("#")[0] : "",
			mode: "list",
			paginationMode: "click_next",
			maxPages: 5,
			maxItems: 5e3,
			waitMs: 1500,
			preScrollPage: !1,
			humanDelayJitter: !0,
			dedupeByRow: !1,
			deliverFormat: "csv",
			attachParamsToRows: !0,
			inputParams: [vt({
				key: "item_id",
				label: "筛选编号 / 关键词",
				defaultValue: "",
				placeholder: "每次采集前可直接填写新入参"
			})],
			preSteps: [],
			detailEnrich: {
				enabled: !0,
				mode: "click_row",
				linkColumn: "",
				clickTargetText: "查看详情",
				clickTargetSelector: "",
				closeModalSelector: "",
				autoExtractBody: !1,
				maxDetails: 30,
				delayMs: 800,
				fields: [],
				detailTable: {
					enabled: !0,
					tableSelector: "",
					expandRows: !0,
					columnPrefix: "",
					maxRows: 200,
					scrollToLoad: !0
				}
			},
			sessionKey: n || "",
			promptTemplate: "【业务后台 · 抽屉明细数据采集】\n任务：{{task.name}}\n来源：{{page.title}}\n链接：{{page.url}}\n共采集 {{scrape.pages}} 页，展开合并后合计 {{scrape.count}} 条明细记录：\n\n{{scrape.data}}\n\n请按维度汇总指标趋势、关键变化与核心异常点。"
		})
	}
];
function Et(e) {
	return String(e ?? "").replace(/\|/g, "\\|").replace(/\r?\n/g, " ").trim();
}
function Dt(e, t, n = 50) {
	if (e.length === 0 || t.length === 0) return "（无数据）";
	let r = e.slice(0, n), i = [
		`| # | ${t.map(Et).join(" | ")} |`,
		`| --- | ${t.map(() => "---").join(" | ")} |`,
		...r.map((e, n) => `| ${n + 1} | ${t.map((t) => Et(e[t] || "")).join(" | ")} |`)
	];
	return e.length > r.length && i.push(`\n> 仅内联展示前 ${r.length} 条，完整 ${e.length} 条记录已作为数据附件一并附上。`), i.join("\n");
}
function Ot(e) {
	let t = String(e ?? "");
	return /[",\r\n]/.test(t) ? `"${t.replace(/"/g, "\"\"")}"` : t;
}
function kt(e, t) {
	return t.length === 0 ? "" : "﻿" + [t.map(Ot).join(","), ...e.map((e) => t.map((t) => Ot(e[t] || "")).join(","))].join("\r\n");
}
function At(e) {
	return JSON.stringify(e, null, 2);
}
function jt(e) {
	return `${e}_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`;
}
function Mt(e) {
	return {
		id: jt("dsf"),
		name: "",
		selector: "",
		extractType: "text",
		attrName: "",
		...e
	};
}
function Nt(e) {
	return {
		id: jt("df"),
		name: "",
		selector: "",
		extractType: "text",
		attrName: "",
		...e
	};
}
function V(e) {
	return {
		type: "click",
		selector: "",
		optional: !1,
		...e
	};
}
function Pt(e) {
	return {
		id: jt("act"),
		label: "",
		kind: "dom_steps",
		style: "primary",
		high_risk: !1,
		supports_input: !1,
		requires_input: !1,
		input_selector: "",
		default_input: "",
		input_placeholder: "",
		steps: [],
		...e
	};
}
function Ft(e) {
	return {
		id: jt("sub"),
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
function It(e) {
	let t = Number(e);
	return !Number.isFinite(t) || t <= 0 ? 10 : Math.max(2, Math.min(180, Math.round(t)));
}
// extensions/web-sentinel/src/sidepanel/DrilldownProfilesEditor.tsx
var Lt = {
	tab: "后台标签页",
	fetch: "免标签 Fetch",
	click_row: "点击行展开"
};
function Rt({ headers: e, onChange: t }) {
	let [n, r] = (0, l.useState)(() => e && Object.keys(e).length > 0 ? JSON.stringify(e, null, 2) : "{\"Content-Type\": \"application/json\"}"), [i, a] = (0, l.useState)(!1);
	return /* @__PURE__ */ (0, z.jsxs)("div", {
		className: "sp-field",
		children: [
			/* @__PURE__ */ (0, z.jsxs)("label", {
				className: "sp-label",
				children: [
					"请求头 JSON（可选，支持 ",
					"{{user_input}}",
					"）"
				]
			}),
			/* @__PURE__ */ (0, z.jsx)("textarea", {
				className: "sp-textarea",
				style: { minHeight: 48 },
				value: n,
				onChange: (e) => {
					let n = e.target.value;
					if (r(n), !n.trim()) a(!1), t({});
					else try {
						let e = JSON.parse(n);
						if (e && typeof e == "object" && !Array.isArray(e)) {
							let n = {};
							for (let [t, r] of Object.entries(e)) t.trim() && r != null && (n[t.trim()] = String(r));
							a(!1), t(n);
						} else a(!0);
					} catch {
						a(!0);
					}
				}
			}),
			i && /* @__PURE__ */ (0, z.jsx)("div", {
				className: "sp-inspect-hint is-err",
				children: "请求头需为合法 JSON 对象"
			})
		]
	});
}
function zt({ profiles: e, pickNotice: t, onChange: n, onRequestPick: r, onTestDrilldown: i, inspect: a }) {
	let [o, s] = (0, l.useState)(null), [c, u] = (0, l.useState)({}), [d, f] = (0, l.useState)({}), [p, m] = (0, l.useState)({}), h = e.reduce((e, t) => e + (t.actions?.length || 0), 0), g = (e) => {
		S(e, (e) => {
			let t = e.detailUrlResolveSteps || [], n = {
				url: "",
				method: t.length === 0 ? "GET" : "POST",
				extractPath: "",
				...t.length === 0 ? {
					saveAs: "step1",
					parseQueryParams: !0
				} : {}
			};
			return {
				...e,
				detailUrlResolveSteps: [...t, n]
			};
		});
	}, _ = (e, t, n) => {
		S(e, (e) => {
			let r = (e.detailUrlResolveSteps || []).map((e, r) => r === t ? {
				...e,
				...n
			} : e);
			return {
				...e,
				detailUrlResolveSteps: r
			};
		});
	}, v = (e, t) => {
		S(e, (e) => {
			let n = (e.detailUrlResolveSteps || []).filter((e, n) => n !== t);
			return {
				...e,
				detailUrlResolveSteps: n.length > 0 ? n : void 0
			};
		});
	}, y = (e, t, n) => {
		S(e, (e) => {
			let r = [...e.detailUrlResolveSteps || []], i = t + n;
			if (i < 0 || i >= r.length) return e;
			let [a] = r.splice(t, 1);
			return r.splice(i, 0, a), {
				...e,
				detailUrlResolveSteps: r
			};
		});
	}, b = async (e) => {
		if (i && !o) {
			s(e);
			try {
				let t = await i(e);
				u((n) => ({
					...n,
					[e]: t
				}));
			} catch (t) {
				u((n) => ({
					...n,
					[e]: {
						ok: !1,
						error: t instanceof Error ? t.message : "测试下钻失败"
					}
				}));
			} finally {
				s(null);
			}
		}
	}, x = () => {
		let t = e.length + 1;
		n([...e, Ft({ name: `分型 ${t}` })]);
	}, S = (t, r) => {
		n(e.map((e) => e.id === t ? r(e) : e));
	}, ee = (t) => {
		n(e.filter((e) => e.id !== t));
	}, te = (e) => {
		S(e, (e) => ({
			...e,
			fields: [...e.fields, Nt()]
		}));
	}, C = (e, t, n) => {
		S(e, (e) => ({
			...e,
			fields: e.fields.map((e, r) => r === t ? {
				...e,
				...n
			} : e)
		}));
	}, ne = (e, t) => {
		S(e, (e) => ({
			...e,
			fields: e.fields.filter((e, n) => n !== t)
		}));
	}, w = (e, t) => {
		S(e, (e) => ({
			...e,
			fields: e.fields.map((e, n) => n === t ? {
				...e,
				subFields: [...e.subFields || [], Mt({ name: `子项${(e.subFields?.length || 0) + 1}` })]
			} : e)
		}));
	}, re = (e, t, n, r) => {
		S(e, (e) => ({
			...e,
			fields: e.fields.map((e, i) => i === t ? {
				...e,
				subFields: (e.subFields || []).map((e, t) => t === n ? {
					...e,
					...r
				} : e)
			} : e)
		}));
	}, ie = (e, t, n) => {
		S(e, (e) => ({
			...e,
			fields: e.fields.map((e, r) => r === t ? {
				...e,
				subFields: (e.subFields || []).filter((e, t) => t !== n)
			} : e)
		}));
	}, T = (e) => {
		S(e, (e) => ({
			...e,
			actions: [...e.actions, Pt({
				label: e.actions.length === 0 ? "同意" : `操作 ${e.actions.length + 1}`,
				style: e.actions.length === 0 ? "primary" : "default",
				steps: [V({
					type: "click",
					selector: ""
				})]
			})]
		}));
	}, E = (e, t, n) => {
		S(e, (e) => ({
			...e,
			actions: e.actions.map((e) => e.id === t ? n(e) : e)
		}));
	}, ae = (e, t) => {
		S(e, (e) => ({
			...e,
			actions: e.actions.filter((e) => e.id !== t)
		}));
	}, D = (e, t, n = "click") => {
		E(e, t, (e) => ({
			...e,
			steps: [...e.steps, V(n === "wait" ? {
				type: "wait",
				ms: 400,
				selector: void 0
			} : n === "fill" ? {
				type: "fill",
				selector: e.input_selector || "",
				value_from: "user_input"
			} : n === "select" ? {
				type: "select",
				selector: "",
				value_from: "static",
				optional: !0
			} : {
				type: "click",
				selector: ""
			})]
		}));
	}, O = (e, t, n, r) => {
		E(e, t, (e) => ({
			...e,
			steps: e.steps.map((e, t) => t === n ? {
				...e,
				...r
			} : e)
		}));
	}, k = (e, t, n) => {
		E(e, t, (e) => ({
			...e,
			steps: e.steps.filter((e, t) => t !== n)
		}));
	}, A = (e, t, n, r) => {
		E(e, t, (e) => {
			let t = [...e.steps], i = n + r;
			if (i < 0 || i >= t.length) return e;
			let [a] = t.splice(n, 1);
			return t.splice(i, 0, a), {
				...e,
				steps: t
			};
		});
	}, oe = (e, t, n, r = "single", i) => ({
		onMouseEnter: () => {
			t.trim() && a.onInspect({
				key: e,
				mode: r,
				rowSelector: i,
				selector: t,
				label: n
			}, "hover");
		},
		onMouseLeave: () => a.onLeave(e),
		onFocus: () => {
			t.trim() && a.onInspect({
				key: e,
				mode: r,
				rowSelector: i,
				selector: t,
				label: n
			}, "focus");
		},
		onBlur: () => a.onBlur(e)
	});
	return /* @__PURE__ */ (0, z.jsx)("section", {
		className: "sp-card sp-drilldown-section",
		"aria-label": "分型下钻与可执行动作",
		children: /* @__PURE__ */ (0, z.jsxs)("details", {
			className: "sp-drilldown-disclosure",
			open: e.length > 0,
			children: [/* @__PURE__ */ (0, z.jsxs)("summary", {
				className: "sp-drilldown-summary",
				children: [/* @__PURE__ */ (0, z.jsx)("span", {
					className: "sp-drilldown-summary-title",
					children: "分型下钻与可执行动作"
				}), /* @__PURE__ */ (0, z.jsx)("span", {
					className: "sp-count-box",
					children: e.length > 0 ? `${e.length} 分型 · ${h} 动作` : "可选"
				})]
			}), /* @__PURE__ */ (0, z.jsxs)("div", {
				className: "sp-drilldown-body",
				children: [
					/* @__PURE__ */ (0, z.jsx)("p", {
						className: "sp-muted",
						children: "为同一列表的不同条目类型配置下钻详情提取（支持按详情 URL、关键词或列表字段分流）以及详情页可执行动作。打开任意一条详情页后，可直接点选页面字段与操作按钮。"
					}),
					t && /* @__PURE__ */ (0, z.jsx)("div", {
						className: "sp-banner ok",
						children: t
					}),
					e.length === 0 ? /* @__PURE__ */ (0, z.jsxs)("button", {
						type: "button",
						className: "sp-btn sm full",
						onClick: x,
						children: [/* @__PURE__ */ (0, z.jsx)(ut, { size: 12 }), " 添加第一个分型下钻配置"]
					}) : /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [e.map((e, t) => /* @__PURE__ */ (0, z.jsxs)("details", {
						className: "sp-profile-card",
						open: !0,
						children: [/* @__PURE__ */ (0, z.jsxs)("summary", {
							className: "sp-profile-summary",
							children: [/* @__PURE__ */ (0, z.jsx)("span", {
								className: "sp-profile-summary-name",
								children: e.name.trim() || `分型 ${t + 1}`
							}), /* @__PURE__ */ (0, z.jsxs)("span", {
								className: "sp-profile-summary-meta",
								children: [
									Lt[e.detailMode],
									" · ",
									e.fields.length,
									"字段 ·",
									" ",
									e.actions.length,
									"动作"
								]
							})]
						}), /* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-profile-body",
							children: [
								/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-field-grid",
									children: [/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-field",
										children: [/* @__PURE__ */ (0, z.jsx)("label", {
											className: "sp-label",
											children: "分型名称"
										}), /* @__PURE__ */ (0, z.jsx)("input", {
											className: "sp-input",
											value: e.name,
											onChange: (t) => S(e.id, (e) => ({
												...e,
												name: t.target.value
											})),
											placeholder: "例如：变更单 / 客服工单 / 商品详情"
										})]
									}), /* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-field",
										children: [/* @__PURE__ */ (0, z.jsx)("label", {
											className: "sp-label",
											children: "详情下钻方式"
										}), /* @__PURE__ */ (0, z.jsxs)("select", {
											className: "sp-select",
											value: e.detailMode,
											onChange: (t) => S(e.id, (e) => ({
												...e,
												detailMode: t.target.value
											})),
											children: [
												/* @__PURE__ */ (0, z.jsx)("option", {
													value: "tab",
													children: "后台标签页（SPA 推荐）"
												}),
												/* @__PURE__ */ (0, z.jsx)("option", {
													value: "fetch",
													children: "免标签 Fetch（静态 HTML）"
												}),
												/* @__PURE__ */ (0, z.jsx)("option", {
													value: "click_row",
													children: "模拟点击列表行（弹窗/抽屉）"
												})
											]
										})]
									})]
								}),
								/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-drill-subbox",
									children: [
										/* @__PURE__ */ (0, z.jsx)("span", {
											className: "sp-drill-subhead",
											children: "路由匹配条件（全空为默认兜底分型，填多项需同时满足）"
										}),
										/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field-grid",
											children: [/* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-field",
												children: [/* @__PURE__ */ (0, z.jsx)("label", {
													className: "sp-label",
													children: "详情 URL 匹配"
												}), /* @__PURE__ */ (0, z.jsx)("input", {
													className: "sp-input sp-mono",
													value: e.matchUrlPattern,
													onChange: (t) => S(e.id, (e) => ({
														...e,
														matchUrlPattern: t.target.value
													})),
													placeholder: "如 */orders/* 或 /detail\\/view/"
												})]
											}), /* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-field",
												children: [/* @__PURE__ */ (0, z.jsx)("label", {
													className: "sp-label",
													children: "条目关键词匹配"
												}), /* @__PURE__ */ (0, z.jsx)("input", {
													className: "sp-input",
													value: e.matchKeyword,
													onChange: (t) => S(e.id, (e) => ({
														...e,
														matchKeyword: t.target.value
													})),
													placeholder: "如 变更|工单|订单"
												})]
											})]
										}),
										/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field-grid",
											children: [/* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-field",
												children: [/* @__PURE__ */ (0, z.jsx)("label", {
													className: "sp-label",
													children: "列表字段名（可选）"
												}), /* @__PURE__ */ (0, z.jsx)("input", {
													className: "sp-input sp-mono",
													value: e.matchField,
													onChange: (t) => S(e.id, (e) => ({
														...e,
														matchField: t.target.value
													})),
													placeholder: "如 category / type"
												})]
											}), /* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-field",
												children: [/* @__PURE__ */ (0, z.jsx)("label", {
													className: "sp-label",
													children: "字段值匹配"
												}), /* @__PURE__ */ (0, z.jsx)("input", {
													className: "sp-input sp-mono",
													value: e.matchFieldPattern,
													onChange: (t) => S(e.id, (e) => ({
														...e,
														matchFieldPattern: t.target.value
													})),
													placeholder: "如 high|pending"
												})]
											})]
										}),
										/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field-grid",
											children: [/* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-field",
												children: [/* @__PURE__ */ (0, z.jsx)("label", {
													className: "sp-label",
													children: "详情链接字段名（留空自动识别）"
												}), /* @__PURE__ */ (0, z.jsx)("input", {
													className: "sp-input sp-mono",
													value: e.linkField,
													onChange: (t) => S(e.id, (e) => ({
														...e,
														linkField: t.target.value
													})),
													placeholder: "如 detailUrl / itemLink"
												})]
											}), e.detailMode === "click_row" && /* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-field",
												children: [/* @__PURE__ */ (0, z.jsx)("label", {
													className: "sp-label",
													children: "行内点击元素选择器"
												}), /* @__PURE__ */ (0, z.jsx)("input", {
													className: "sp-input sp-mono",
													value: e.clickTargetSelector,
													onChange: (t) => S(e.id, (e) => ({
														...e,
														clickTargetSelector: t.target.value
													})),
													placeholder: "如 a.title 或 td:first-child"
												})]
											})]
										}),
										/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field",
											children: [/* @__PURE__ */ (0, z.jsx)("label", {
												className: "sp-label",
												children: "详情页 URL 模板（可选）"
											}), /* @__PURE__ */ (0, z.jsx)("input", {
												className: "sp-input sp-mono",
												value: e.detailUrlTemplate || "",
												onChange: (t) => S(e.id, (e) => ({
													...e,
													detailUrlTemplate: t.target.value
												})),
												placeholder: "如 https://app.example.com/detail?id={{id}}；留空则在来源列表页按标题自动点击下钻"
											})]
										}),
										/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field",
											style: {
												marginTop: 6,
												padding: 8,
												border: "1px solid var(--border)",
												borderRadius: 8,
												background: "var(--bg-subtle, rgba(0,0,0,0.02))"
											},
											children: [
												/* @__PURE__ */ (0, z.jsxs)("div", {
													className: "sp-row-between",
													style: {
														gap: 6,
														flexWrap: "wrap"
													},
													children: [/* @__PURE__ */ (0, z.jsxs)("span", {
														className: "sp-label",
														style: {
															margin: 0,
															fontWeight: 600
														},
														children: ["多步 API 跳转解析", e.detailUrlResolveSteps?.length ? ` · ${e.detailUrlResolveSteps.length} 步` : "（可选）"]
													}), /* @__PURE__ */ (0, z.jsxs)("div", {
														className: "sp-row",
														style: { gap: 4 },
														children: [/* @__PURE__ */ (0, z.jsx)("button", {
															type: "button",
															className: "sp-flat-act",
															onClick: () => f((t) => ({
																...t,
																[e.id]: !t[e.id]
															})),
															children: d[e.id] ? "可视化视图" : "JSON 视图"
														}), /* @__PURE__ */ (0, z.jsxs)("button", {
															type: "button",
															className: "sp-flat-act is-primary",
															onClick: () => {
																f((t) => ({
																	...t,
																	[e.id]: !1
																})), g(e.id);
															},
															children: [/* @__PURE__ */ (0, z.jsx)(ut, { size: 11 }), " 添加步骤"]
														})]
													})]
												}),
												!!e.detailUrlResolveSteps?.length && /* @__PURE__ */ (0, z.jsxs)("div", {
													style: {
														display: "flex",
														flexWrap: "wrap",
														alignItems: "center",
														gap: 4,
														marginTop: 6,
														fontSize: 11,
														color: "var(--muted)"
													},
													children: [
														/* @__PURE__ */ (0, z.jsx)("span", {
															className: "sp-badge",
															children: "{{id}}"
														}),
														(e.detailUrlResolveSteps || []).map((e, t) => /* @__PURE__ */ (0, z.jsxs)("span", {
															style: {
																display: "inline-flex",
																alignItems: "center",
																gap: 4
															},
															children: [/* @__PURE__ */ (0, z.jsx)("span", { children: "→" }), /* @__PURE__ */ (0, z.jsxs)("span", {
																className: "sp-badge",
																children: [
																	"#",
																	t + 1,
																	" ",
																	(e.method || (e.body ? "POST" : "GET")).toUpperCase(),
																	e.saveAs ? ` → ${e.saveAs}` : ""
																]
															})]
														}, t)),
														/* @__PURE__ */ (0, z.jsx)("span", { children: "→" }),
														/* @__PURE__ */ (0, z.jsx)("span", {
															className: "sp-badge",
															children: "目标详情 URL"
														})
													]
												}),
												d[e.id] ? /* @__PURE__ */ (0, z.jsxs)("div", {
													style: { marginTop: 6 },
													children: [/* @__PURE__ */ (0, z.jsx)("textarea", {
														className: "sp-input sp-mono",
														rows: 6,
														defaultValue: e.detailUrlResolveSteps?.length ? JSON.stringify(e.detailUrlResolveSteps, null, 2) : "",
														onBlur: (t) => {
															let n = t.target.value.trim();
															if (!n) m((t) => ({
																...t,
																[e.id]: ""
															})), S(e.id, (e) => ({
																...e,
																detailUrlResolveSteps: void 0
															}));
															else try {
																let t = JSON.parse(n);
																if (!Array.isArray(t)) {
																	m((t) => ({
																		...t,
																		[e.id]: "需为 JSON 数组"
																	}));
																	return;
																}
																m((t) => ({
																	...t,
																	[e.id]: ""
																})), S(e.id, (e) => ({
																	...e,
																	detailUrlResolveSteps: t
																}));
															} catch {
																m((t) => ({
																	...t,
																	[e.id]: "JSON 格式无效，未覆盖原配置"
																}));
															}
														},
														placeholder: "[{\"url\":\"https://api.example.com/item/{{id}}\",\"method\":\"GET\",\"extractPath\":\"data.jumpUrl\",\"saveAs\":\"jumpUrl\"}]"
													}, `${e.id}_${JSON.stringify(e.detailUrlResolveSteps || [])}`), p[e.id] && /* @__PURE__ */ (0, z.jsx)("div", {
														className: "sp-inspect-hint is-err",
														children: p[e.id]
													})]
												}) : (e.detailUrlResolveSteps || []).length === 0 ? /* @__PURE__ */ (0, z.jsx)("p", {
													className: "sp-muted",
													style: {
														margin: "6px 0 0",
														fontSize: 11
													},
													children: "适用于目标详情链接需先调接口换取一次性跳转地址 / 临时登录票据的站点，自动复用当前站点会话头与 Cookie。"
												}) : /* @__PURE__ */ (0, z.jsx)("div", {
													style: {
														display: "flex",
														flexDirection: "column",
														gap: 6,
														marginTop: 6
													},
													children: (e.detailUrlResolveSteps || []).map((t, n, r) => {
														let i = (t.method || (t.body ? "POST" : "GET")).toUpperCase(), a = n === r.length - 1, o = (t.saveAs || "").trim();
														return /* @__PURE__ */ (0, z.jsxs)("div", {
															className: "sp-scrape-field-row",
															style: {
																padding: 8,
																gap: 6
															},
															children: [
																/* @__PURE__ */ (0, z.jsxs)("div", {
																	className: "sp-row-between",
																	style: { gap: 6 },
																	children: [/* @__PURE__ */ (0, z.jsxs)("div", {
																		className: "sp-row",
																		style: {
																			gap: 6,
																			alignItems: "center"
																		},
																		children: [
																			/* @__PURE__ */ (0, z.jsxs)("span", {
																				className: "sp-badge",
																				children: ["步骤 ", n + 1]
																			}),
																			/* @__PURE__ */ (0, z.jsxs)("select", {
																				className: "sp-select",
																				style: {
																					width: 78,
																					padding: "2px 6px"
																				},
																				value: i,
																				onChange: (t) => _(e.id, n, { method: t.target.value }),
																				children: [/* @__PURE__ */ (0, z.jsx)("option", {
																					value: "GET",
																					children: "GET"
																				}), /* @__PURE__ */ (0, z.jsx)("option", {
																					value: "POST",
																					children: "POST"
																				})]
																			}),
																			a && /* @__PURE__ */ (0, z.jsx)("span", {
																				style: {
																					fontSize: 11,
																					color: "var(--muted)"
																				},
																				children: "输出最终详情 URL"
																			})
																		]
																	}), /* @__PURE__ */ (0, z.jsxs)("div", {
																		className: "sp-row",
																		style: { gap: 2 },
																		children: [
																			/* @__PURE__ */ (0, z.jsx)("button", {
																				type: "button",
																				className: "sp-icon-btn",
																				title: "上移",
																				disabled: n === 0,
																				onClick: () => y(e.id, n, -1),
																				children: "↑"
																			}),
																			/* @__PURE__ */ (0, z.jsx)("button", {
																				type: "button",
																				className: "sp-icon-btn",
																				title: "下移",
																				disabled: a,
																				onClick: () => y(e.id, n, 1),
																				children: "↓"
																			}),
																			/* @__PURE__ */ (0, z.jsx)("button", {
																				type: "button",
																				className: "sp-icon-btn",
																				title: "删除步骤",
																				onClick: () => v(e.id, n),
																				children: /* @__PURE__ */ (0, z.jsx)(et, { size: 12 })
																			})
																		]
																	})]
																}),
																/* @__PURE__ */ (0, z.jsxs)("div", {
																	className: "sp-field",
																	children: [/* @__PURE__ */ (0, z.jsxs)("label", {
																		className: "sp-label",
																		children: [
																			"请求 URL（支持 ",
																			"{{字段名}}",
																			" 或上一步变量）"
																		]
																	}), /* @__PURE__ */ (0, z.jsx)("input", {
																		className: "sp-input sp-mono",
																		value: t.url,
																		onChange: (t) => _(e.id, n, { url: t.target.value }),
																		placeholder: "如 https://api.example.com/item/get-url/{{id}}"
																	})]
																}),
																/* @__PURE__ */ (0, z.jsxs)("div", {
																	className: "sp-field-grid",
																	children: [/* @__PURE__ */ (0, z.jsxs)("div", {
																		className: "sp-field",
																		children: [/* @__PURE__ */ (0, z.jsx)("label", {
																			className: "sp-label",
																			children: "JSON 提取路径"
																		}), /* @__PURE__ */ (0, z.jsx)("input", {
																			className: "sp-input sp-mono",
																			value: t.extractPath,
																			onChange: (t) => _(e.id, n, { extractPath: t.target.value }),
																			placeholder: "如 data.content.url"
																		})]
																	}), /* @__PURE__ */ (0, z.jsxs)("div", {
																		className: "sp-field",
																		children: [/* @__PURE__ */ (0, z.jsx)("label", {
																			className: "sp-label",
																			children: "存为变量（最后一步可留空）"
																		}), /* @__PURE__ */ (0, z.jsx)("input", {
																			className: "sp-input sp-mono",
																			value: t.saveAs || "",
																			onChange: (t) => _(e.id, n, { saveAs: t.target.value || void 0 }),
																			placeholder: a ? "留空直接作为详情 URL" : "如 jumpUrl"
																		})]
																	})]
																}),
																o && /* @__PURE__ */ (0, z.jsxs)("label", {
																	className: "sp-check",
																	style: { fontSize: 11 },
																	children: [/* @__PURE__ */ (0, z.jsx)("input", {
																		type: "checkbox",
																		checked: t.parseQueryParams !== !1,
																		onChange: (t) => _(e.id, n, { parseQueryParams: t.target.checked })
																	}), /* @__PURE__ */ (0, z.jsxs)("span", { children: [
																		"自动拆分 URL 查询参数（下一步可用 ",
																		`{{${o}}}`,
																		t.parseQueryParams === !1 ? "" : ` 与 {{${o}.参数名}}`,
																		"）"
																	] })]
																}),
																i === "POST" && /* @__PURE__ */ (0, z.jsxs)("div", {
																	className: "sp-field",
																	children: [/* @__PURE__ */ (0, z.jsx)("label", {
																		className: "sp-label",
																		children: "POST 请求体模板（JSON，自动转义变量）"
																	}), /* @__PURE__ */ (0, z.jsx)("textarea", {
																		className: "sp-input sp-mono",
																		rows: 3,
																		value: t.body || "",
																		onChange: (t) => _(e.id, n, { body: t.target.value }),
																		placeholder: "{\"id\":\"{{id}}\",\"target\":\"{{jumpUrl.target}}\"}"
																	})]
																})
															]
														}, n);
													})
												})
											]
										})
									]
								}),
								/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-drill-subbox",
									children: [
										/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-row-between",
											style: {
												flexWrap: "wrap",
												gap: 4
											},
											children: [/* @__PURE__ */ (0, z.jsx)("span", {
												className: "sp-drill-subhead",
												children: "详情页字段提取"
											}), /* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-row",
												style: {
													gap: 4,
													flexWrap: "wrap"
												},
												children: [
													/* @__PURE__ */ (0, z.jsxs)("button", {
														type: "button",
														className: "sp-flat-act is-primary",
														onClick: () => r({
															purpose: "watch_detail_field",
															profileId: e.id
														}),
														children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 11 }), " 点选字段"]
													}),
													/* @__PURE__ */ (0, z.jsxs)("button", {
														type: "button",
														className: "sp-flat-act is-primary",
														title: "点选多行列表容器（如流转意见），再逐个点选行内人名与操作自动组合排版",
														onClick: () => r({
															purpose: "watch_detail_list_row",
															profileId: e.id
														}),
														children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 11 }), " 点选列表组合"]
													}),
													/* @__PURE__ */ (0, z.jsxs)("button", {
														type: "button",
														className: "sp-flat-act",
														onClick: () => te(e.id),
														children: [/* @__PURE__ */ (0, z.jsx)(ut, { size: 11 }), " 手动加"]
													})
												]
											})]
										}),
										/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-row",
											style: {
												gap: 12,
												flexWrap: "wrap"
											},
											children: [/* @__PURE__ */ (0, z.jsxs)("label", {
												className: "sp-check",
												children: [/* @__PURE__ */ (0, z.jsx)("input", {
													type: "checkbox",
													checked: e.autoExtractBody,
													onChange: (t) => S(e.id, (e) => ({
														...e,
														autoExtractBody: t.target.checked
													}))
												}), /* @__PURE__ */ (0, z.jsx)("span", { children: "自动提取详情正文与表单键值" })]
											}), /* @__PURE__ */ (0, z.jsxs)("label", {
												className: "sp-check",
												children: [/* @__PURE__ */ (0, z.jsx)("input", {
													type: "checkbox",
													checked: !!e.captureScreenshot,
													onChange: (t) => S(e.id, (e) => ({
														...e,
														captureScreenshot: t.target.checked
													}))
												}), /* @__PURE__ */ (0, z.jsx)("span", { children: "可见时附带截图" })]
											})]
										}),
										/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-row",
											style: {
												gap: 8,
												flexWrap: "wrap",
												alignItems: "center"
											},
											children: [/* @__PURE__ */ (0, z.jsxs)("label", {
												className: "sp-check",
												children: [/* @__PURE__ */ (0, z.jsx)("input", {
													type: "checkbox",
													checked: !!e.refreshPendingDetails,
													onChange: (t) => S(e.id, (e) => ({
														...e,
														refreshPendingDetails: t.target.checked,
														refreshIntervalMin: It(e.refreshIntervalMin)
													}))
												}), /* @__PURE__ */ (0, z.jsx)("span", { children: "定期重抓条目详情（追踪详情字段与进度变化）" })]
											}), e.refreshPendingDetails && /* @__PURE__ */ (0, z.jsxs)("span", {
												className: "sp-row",
												style: {
													gap: 4,
													fontSize: 12,
													alignItems: "center"
												},
												children: [
													/* @__PURE__ */ (0, z.jsx)("span", { children: "每" }),
													/* @__PURE__ */ (0, z.jsx)("input", {
														type: "number",
														min: 2,
														max: 180,
														className: "sp-input",
														style: {
															width: 58,
															padding: "2px 6px",
															textAlign: "center"
														},
														value: It(e.refreshIntervalMin),
														onChange: (t) => S(e.id, (e) => ({
															...e,
															refreshIntervalMin: It(Number(t.target.value))
														}))
													}),
													/* @__PURE__ */ (0, z.jsx)("span", { children: "分钟" })
												]
											})]
										}),
										e.fields.map((t, n) => {
											let i = `dp_${e.id}_f_${n}`, o = t.extractType === "list", s = t.id || `idx_${n}`;
											return /* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-scrape-field-row",
												children: [
													/* @__PURE__ */ (0, z.jsxs)("div", {
														className: "sp-row",
														style: { gap: 4 },
														children: [
															/* @__PURE__ */ (0, z.jsx)("input", {
																className: "sp-input",
																style: { flex: 1 },
																value: t.name,
																onChange: (t) => C(e.id, n, { name: t.target.value }),
																placeholder: o ? "字段名（如 处理记录）" : "字段名（如 金额/发起人）"
															}),
															/* @__PURE__ */ (0, z.jsxs)("select", {
																className: "sp-select",
																style: { width: 96 },
																value: t.extractType,
																onChange: (r) => {
																	let i = r.target.value;
																	C(e.id, n, {
																		extractType: i,
																		...i === "list" && !t.joiner ? {
																			joiner: " · ",
																			maxItems: 30
																		} : {}
																	});
																},
																children: [
																	/* @__PURE__ */ (0, z.jsx)("option", {
																		value: "text",
																		children: "文本"
																	}),
																	/* @__PURE__ */ (0, z.jsx)("option", {
																		value: "list",
																		children: "列表组合"
																	}),
																	/* @__PURE__ */ (0, z.jsx)("option", {
																		value: "price",
																		children: "金额"
																	}),
																	/* @__PURE__ */ (0, z.jsx)("option", {
																		value: "href",
																		children: "链接"
																	}),
																	/* @__PURE__ */ (0, z.jsx)("option", {
																		value: "src",
																		children: "图片"
																	}),
																	/* @__PURE__ */ (0, z.jsx)("option", {
																		value: "attr",
																		children: "属性"
																	}),
																	/* @__PURE__ */ (0, z.jsx)("option", {
																		value: "html",
																		children: "HTML"
																	})
																]
															}),
															/* @__PURE__ */ (0, z.jsx)("button", {
																type: "button",
																className: "sp-flat-act is-danger",
																"aria-label": "删除字段",
																onClick: () => ne(e.id, n),
																children: /* @__PURE__ */ (0, z.jsx)(et, { size: 12 })
															})
														]
													}),
													/* @__PURE__ */ (0, z.jsxs)("div", {
														className: "sp-row",
														style: { gap: 4 },
														children: [
															/* @__PURE__ */ (0, z.jsx)("input", {
																className: "sp-input sp-mono",
																style: { flex: 1 },
																value: t.selector,
																...oe(i, t.selector, t.name || `详情字段${n + 1}`, o ? "rows" : "single"),
																onChange: (r) => {
																	let s = r.target.value;
																	C(e.id, n, { selector: s }), s.trim() && a.onInspect({
																		key: i,
																		mode: o ? "rows" : "single",
																		selector: s,
																		label: t.name || `详情字段${n + 1}`
																	}, "focus");
																},
																placeholder: o ? "多行容器选择器（如 div.wf-req-sign-list-content）" : "详情页 CSS 选择器"
															}),
															o && /* @__PURE__ */ (0, z.jsxs)("button", {
																type: "button",
																className: "sp-flat-act",
																title: "在详情页重新点选多行列表容器",
																onClick: () => r({
																	purpose: "watch_detail_list_row",
																	profileId: e.id,
																	fieldId: s
																}),
																children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 11 }), " 选行容器"]
															}),
															t.extractType === "attr" && /* @__PURE__ */ (0, z.jsx)("input", {
																className: "sp-input sp-mono",
																style: { width: 92 },
																value: t.attrName || "",
																onChange: (t) => C(e.id, n, { attrName: t.target.value }),
																placeholder: "属性名"
															})
														]
													}),
													o && /* @__PURE__ */ (0, z.jsxs)("div", {
														style: {
															marginTop: 6,
															padding: "6px 8px",
															borderRadius: 6,
															background: "rgba(0,0,0,0.03)",
															border: "1px dashed rgba(0,0,0,0.12)",
															display: "flex",
															flexDirection: "column",
															gap: 6
														},
														children: [
															/* @__PURE__ */ (0, z.jsxs)("div", {
																className: "sp-row-between",
																style: {
																	gap: 6,
																	flexWrap: "wrap"
																},
																children: [/* @__PURE__ */ (0, z.jsx)("span", {
																	style: {
																		fontSize: 11.5,
																		fontWeight: 600,
																		opacity: .85
																	},
																	children: "行内子项（每行按顺序拼接）"
																}), /* @__PURE__ */ (0, z.jsxs)("div", {
																	className: "sp-row",
																	style: { gap: 4 },
																	children: [/* @__PURE__ */ (0, z.jsxs)("button", {
																		type: "button",
																		className: "sp-flat-act is-primary",
																		disabled: !t.selector.trim(),
																		title: t.selector.trim() ? "点击页面行内的人名、操作、时间等子元素，自动计算相对选择器" : "请先点选或填写上方的多行容器选择器",
																		onClick: () => r({
																			purpose: "watch_detail_list_subfield",
																			profileId: e.id,
																			fieldId: s,
																			rowSelector: t.selector.trim()
																		}),
																		children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 10 }), " 点选子项"]
																	}), /* @__PURE__ */ (0, z.jsxs)("button", {
																		type: "button",
																		className: "sp-flat-act",
																		onClick: () => w(e.id, n),
																		children: [/* @__PURE__ */ (0, z.jsx)(ut, { size: 10 }), " 手动加"]
																	})]
																})]
															}),
															/* @__PURE__ */ (0, z.jsxs)("div", {
																className: "sp-row",
																style: {
																	gap: 6,
																	fontSize: 11.5,
																	alignItems: "center"
																},
																children: [
																	/* @__PURE__ */ (0, z.jsx)("span", {
																		style: { opacity: .75 },
																		children: "拼接符"
																	}),
																	/* @__PURE__ */ (0, z.jsxs)("select", {
																		className: "sp-select",
																		style: {
																			width: 84,
																			padding: "2px 6px",
																			fontSize: 11.5
																		},
																		value: t.joiner ?? " · ",
																		onChange: (t) => C(e.id, n, { joiner: t.target.value }),
																		children: [
																			/* @__PURE__ */ (0, z.jsx)("option", {
																				value: " · ",
																				children: " · "
																			}),
																			/* @__PURE__ */ (0, z.jsx)("option", {
																				value: " | ",
																				children: " | "
																			}),
																			/* @__PURE__ */ (0, z.jsx)("option", {
																				value: " - ",
																				children: " - "
																			}),
																			/* @__PURE__ */ (0, z.jsx)("option", {
																				value: " ",
																				children: "空格"
																			})
																		]
																	}),
																	/* @__PURE__ */ (0, z.jsx)("span", {
																		style: {
																			opacity: .75,
																			marginLeft: 4
																		},
																		children: "最多"
																	}),
																	/* @__PURE__ */ (0, z.jsx)("input", {
																		type: "number",
																		min: 1,
																		max: 100,
																		className: "sp-input",
																		style: {
																			width: 52,
																			padding: "2px 6px",
																			fontSize: 11.5,
																			textAlign: "center"
																		},
																		value: t.maxItems || 30,
																		onChange: (t) => C(e.id, n, { maxItems: Math.max(1, Math.min(100, Number(t.target.value) || 30)) })
																	}),
																	/* @__PURE__ */ (0, z.jsx)("span", {
																		style: { opacity: .75 },
																		children: "行"
																	})
																]
															}),
															(t.subFields || []).length === 0 ? /* @__PURE__ */ (0, z.jsx)("div", {
																className: "sp-muted",
																style: {
																	fontSize: 11.5,
																	margin: 0
																},
																children: "未配置子项时将提取每行完整文本；点「点选子项」可只抓人名、操作、时间等组成整洁单行。"
															}) : (t.subFields || []).map((r, o) => {
																let s = `${i}_sf_${o}`;
																return /* @__PURE__ */ (0, z.jsxs)("div", {
																	style: {
																		display: "flex",
																		flexDirection: "column",
																		gap: 3
																	},
																	children: [/* @__PURE__ */ (0, z.jsxs)("div", {
																		className: "sp-row",
																		style: { gap: 4 },
																		children: [
																			/* @__PURE__ */ (0, z.jsx)("input", {
																				className: "sp-input",
																				style: {
																					width: 78,
																					fontSize: 11.5
																				},
																				value: r.name,
																				onChange: (t) => re(e.id, n, o, { name: t.target.value }),
																				placeholder: "如 人名"
																			}),
																			/* @__PURE__ */ (0, z.jsx)("input", {
																				className: "sp-input sp-mono",
																				style: {
																					flex: 1,
																					fontSize: 11.5
																				},
																				value: r.selector,
																				...oe(s, r.selector, `${t.name || "列表"} · ${r.name || `子项${o + 1}`}`, "column", t.selector),
																				onChange: (i) => {
																					let c = i.target.value;
																					re(e.id, n, o, { selector: c }), c.trim() && t.selector.trim() && a.onInspect({
																						key: s,
																						mode: "column",
																						rowSelector: t.selector.trim(),
																						selector: c,
																						label: `${t.name || "列表"} · ${r.name || `子项${o + 1}`}`
																					}, "focus");
																				},
																				placeholder: "行内相对 CSS 选择器"
																			}),
																			/* @__PURE__ */ (0, z.jsx)("button", {
																				type: "button",
																				className: "sp-flat-act is-danger",
																				"aria-label": "删除子项",
																				onClick: () => ie(e.id, n, o),
																				children: /* @__PURE__ */ (0, z.jsx)(et, { size: 11 })
																			})
																		]
																	}), a.inspectHint?.key === s && /* @__PURE__ */ (0, z.jsx)("div", {
																		className: `sp-inspect-hint ${a.inspectHint.ok ? "is-ok" : "is-err"}`,
																		children: a.inspectHint.text
																	})]
																}, r.id || o);
															})
														]
													}),
													a.inspectHint?.key === i && /* @__PURE__ */ (0, z.jsx)("div", {
														className: `sp-inspect-hint ${a.inspectHint.ok ? "is-ok" : "is-err"}`,
														children: a.inspectHint.text
													})
												]
											}, t.id || n);
										})
									]
								}),
								/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-drill-subbox",
									children: [/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-row-between",
										children: [/* @__PURE__ */ (0, z.jsxs)("span", {
											className: "sp-drill-subhead",
											children: [
												"可执行动作（",
												e.actions.length,
												"）"
											]
										}), /* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-row",
											style: { gap: 4 },
											children: [/* @__PURE__ */ (0, z.jsxs)("button", {
												type: "button",
												className: "sp-flat-act is-primary",
												onClick: () => r({
													purpose: "watch_action_button",
													profileId: e.id
												}),
												children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 11 }), " 点选按钮建动作"]
											}), /* @__PURE__ */ (0, z.jsxs)("button", {
												type: "button",
												className: "sp-flat-act",
												onClick: () => T(e.id),
												children: [/* @__PURE__ */ (0, z.jsx)(ut, { size: 11 }), " 手动添加"]
											})]
										})]
									}), e.actions.map((t) => {
										let n = `dp_${e.id}_a_${t.id}_inp`;
										return /* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-drill-action-card",
											children: [
												/* @__PURE__ */ (0, z.jsxs)("div", {
													className: "sp-row",
													style: { gap: 5 },
													children: [
														/* @__PURE__ */ (0, z.jsx)("input", {
															className: "sp-input",
															style: { flex: 1 },
															value: t.label,
															onChange: (n) => E(e.id, t.id, (e) => ({
																...e,
																label: n.target.value
															})),
															placeholder: "动作名称（如 同意 / 驳回）"
														}),
														/* @__PURE__ */ (0, z.jsxs)("select", {
															className: "sp-select",
															style: { width: 82 },
															value: t.style,
															onChange: (n) => E(e.id, t.id, (e) => ({
																...e,
																style: n.target.value
															})),
															children: [
																/* @__PURE__ */ (0, z.jsx)("option", {
																	value: "primary",
																	children: "主操作"
																}),
																/* @__PURE__ */ (0, z.jsx)("option", {
																	value: "default",
																	children: "普通"
																}),
																/* @__PURE__ */ (0, z.jsx)("option", {
																	value: "danger",
																	children: "警示"
																})
															]
														}),
														/* @__PURE__ */ (0, z.jsx)("button", {
															type: "button",
															className: "sp-flat-act is-danger",
															"aria-label": "删除动作",
															onClick: () => ae(e.id, t.id),
															children: /* @__PURE__ */ (0, z.jsx)(et, { size: 12 })
														})
													]
												}),
												/* @__PURE__ */ (0, z.jsxs)("div", {
													className: "sp-row-between",
													children: [/* @__PURE__ */ (0, z.jsxs)("select", {
														className: "sp-select",
														style: { width: "56%" },
														value: t.kind,
														onChange: (n) => {
															let r = n.target.value;
															E(e.id, t.id, (e) => ({
																...e,
																kind: r,
																...r === "api_replay" && !e.api_replay ? { api_replay: {
																	url: "",
																	method: "POST",
																	headers: { "Content-Type": "application/json" },
																	body_template: "{\"comment\": \"{{user_input}}\"}"
																} } : {}
															}));
														},
														children: [/* @__PURE__ */ (0, z.jsx)("option", {
															value: "dom_steps",
															children: "页面 DOM 步骤执行"
														}), /* @__PURE__ */ (0, z.jsx)("option", {
															value: "api_replay",
															children: "同源接口回放（fetch）"
														})]
													}), /* @__PURE__ */ (0, z.jsxs)("label", {
														className: "sp-check",
														children: [/* @__PURE__ */ (0, z.jsx)("input", {
															type: "checkbox",
															checked: t.high_risk,
															onChange: (n) => E(e.id, t.id, (e) => ({
																...e,
																high_risk: n.target.checked
															}))
														}), /* @__PURE__ */ (0, z.jsx)("span", { children: "高危标记" })]
													})]
												}),
												/* @__PURE__ */ (0, z.jsxs)("div", {
													className: "sp-row",
													style: { gap: 10 },
													children: [/* @__PURE__ */ (0, z.jsxs)("label", {
														className: "sp-check",
														children: [/* @__PURE__ */ (0, z.jsx)("input", {
															type: "checkbox",
															checked: t.supports_input,
															onChange: (n) => E(e.id, t.id, (e) => ({
																...e,
																supports_input: n.target.checked,
																requires_input: n.target.checked ? e.requires_input : !1
															}))
														}), /* @__PURE__ */ (0, z.jsx)("span", { children: "支持输入意见" })]
													}), t.supports_input && /* @__PURE__ */ (0, z.jsxs)("label", {
														className: "sp-check",
														children: [/* @__PURE__ */ (0, z.jsx)("input", {
															type: "checkbox",
															checked: t.requires_input,
															onChange: (n) => E(e.id, t.id, (e) => ({
																...e,
																requires_input: n.target.checked
															}))
														}), /* @__PURE__ */ (0, z.jsx)("span", { children: "必填" })]
													})]
												}),
												t.supports_input && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsxs)("div", {
													className: "sp-field-grid",
													children: [/* @__PURE__ */ (0, z.jsxs)("div", {
														className: "sp-field",
														children: [/* @__PURE__ */ (0, z.jsx)("label", {
															className: "sp-label",
															children: "默认输入内容"
														}), /* @__PURE__ */ (0, z.jsx)("input", {
															className: "sp-input",
															value: t.default_input,
															onChange: (n) => E(e.id, t.id, (e) => ({
																...e,
																default_input: n.target.value
															})),
															placeholder: "如 已确认"
														})]
													}), /* @__PURE__ */ (0, z.jsxs)("div", {
														className: "sp-field",
														children: [/* @__PURE__ */ (0, z.jsx)("label", {
															className: "sp-label",
															children: "输入框提示语"
														}), /* @__PURE__ */ (0, z.jsx)("input", {
															className: "sp-input",
															value: t.input_placeholder,
															onChange: (n) => E(e.id, t.id, (e) => ({
																...e,
																input_placeholder: n.target.value
															})),
															placeholder: "请输入备注或处理说明…"
														})]
													})]
												}), t.kind === "dom_steps" && /* @__PURE__ */ (0, z.jsxs)("div", {
													className: "sp-field",
													children: [
														/* @__PURE__ */ (0, z.jsxs)("div", {
															className: "sp-row-between",
															children: [/* @__PURE__ */ (0, z.jsx)("label", {
																className: "sp-label",
																children: "文本输入框 CSS 选择器"
															}), /* @__PURE__ */ (0, z.jsxs)("button", {
																type: "button",
																className: "sp-flat-act is-primary",
																onClick: () => r({
																	purpose: "watch_action_input",
																	profileId: e.id,
																	actionId: t.id
																}),
																children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 11 }), " 点选输入框"]
															})]
														}),
														/* @__PURE__ */ (0, z.jsx)("input", {
															className: "sp-input sp-mono",
															value: t.input_selector,
															...oe(n, t.input_selector, `${t.label || "动作"}输入框`),
															onChange: (n) => E(e.id, t.id, (e) => ({
																...e,
																input_selector: n.target.value
															})),
															placeholder: "textarea.comment-input"
														}),
														a.inspectHint?.key === n && /* @__PURE__ */ (0, z.jsx)("div", {
															className: `sp-inspect-hint ${a.inspectHint.ok ? "is-ok" : "is-err"}`,
															children: a.inspectHint.text
														})
													]
												})] }),
												t.kind === "dom_steps" ? /* @__PURE__ */ (0, z.jsxs)("div", {
													className: "sp-drill-steps-wrap",
													children: [/* @__PURE__ */ (0, z.jsxs)("div", {
														className: "sp-row",
														style: { gap: 4 },
														children: [
															/* @__PURE__ */ (0, z.jsxs)("button", {
																type: "button",
																className: "sp-btn sm",
																onClick: () => r({
																	purpose: "watch_action_button",
																	profileId: e.id,
																	actionId: t.id
																}),
																children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 11 }), " 主按钮"]
															}),
															/* @__PURE__ */ (0, z.jsxs)("button", {
																type: "button",
																className: "sp-btn sm",
																onClick: () => r({
																	purpose: "watch_action_input",
																	profileId: e.id,
																	actionId: t.id
																}),
																children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 11 }), " 输入框"]
															}),
															/* @__PURE__ */ (0, z.jsxs)("button", {
																type: "button",
																className: "sp-btn sm",
																onClick: () => r({
																	purpose: "watch_action_confirm",
																	profileId: e.id,
																	actionId: t.id
																}),
																children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 11 }), " 二次确认"]
															}),
															/* @__PURE__ */ (0, z.jsxs)("button", {
																type: "button",
																className: "sp-flat-act",
																style: { marginLeft: "auto" },
																onClick: () => D(e.id, t.id, "click"),
																children: [/* @__PURE__ */ (0, z.jsx)(ut, { size: 11 }), " 步骤"]
															})
														]
													}), t.steps.map((n, r) => {
														let i = `dp_${e.id}_a_${t.id}_s_${r}`;
														return /* @__PURE__ */ (0, z.jsxs)("div", {
															className: "sp-drill-step-row",
															children: [
																/* @__PURE__ */ (0, z.jsxs)("div", {
																	className: "sp-row",
																	style: { gap: 4 },
																	children: [
																		/* @__PURE__ */ (0, z.jsx)("span", {
																			className: "sp-count-box",
																			children: r + 1
																		}),
																		/* @__PURE__ */ (0, z.jsxs)("select", {
																			className: "sp-select",
																			style: { width: 88 },
																			value: n.type,
																			onChange: (i) => {
																				let a = i.target.value;
																				O(e.id, t.id, r, {
																					type: a,
																					...a === "wait" ? {
																						ms: n.ms || 400,
																						selector: void 0
																					} : a === "fill" ? {
																						selector: n.selector || t.input_selector || "",
																						value_from: n.value_from || "user_input"
																					} : a === "select" ? {
																						selector: n.selector || "",
																						value_from: n.value_from || "static",
																						optional: n.optional ?? !0
																					} : { selector: n.selector || "" }
																				});
																			},
																			children: [
																				/* @__PURE__ */ (0, z.jsx)("option", {
																					value: "fill",
																					children: "填写"
																				}),
																				/* @__PURE__ */ (0, z.jsx)("option", {
																					value: "select",
																					children: "选择下拉"
																				}),
																				/* @__PURE__ */ (0, z.jsx)("option", {
																					value: "click",
																					children: "点击"
																				}),
																				/* @__PURE__ */ (0, z.jsx)("option", {
																					value: "wait",
																					children: "等待"
																				})
																			]
																		}),
																		n.type === "wait" ? /* @__PURE__ */ (0, z.jsx)("input", {
																			type: "number",
																			min: 50,
																			max: 15e3,
																			className: "sp-input sp-mono",
																			style: { flex: 1 },
																			value: n.ms ?? 400,
																			onChange: (n) => O(e.id, t.id, r, { ms: Math.max(50, Number(n.target.value) || 400) }),
																			placeholder: "毫秒"
																		}) : /* @__PURE__ */ (0, z.jsx)("input", {
																			className: "sp-input sp-mono",
																			style: { flex: 1 },
																			value: n.selector || "",
																			...oe(i, n.selector || "", `步骤 ${r + 1}`),
																			onChange: (n) => O(e.id, t.id, r, { selector: n.target.value }),
																			placeholder: n.type === "fill" ? "输入框 CSS 选择器" : n.type === "select" ? "下拉框 CSS 选择器（兼容原生/AntD/Element）" : "按钮 CSS 选择器"
																		}),
																		/* @__PURE__ */ (0, z.jsx)("button", {
																			type: "button",
																			className: "sp-flat-act",
																			"aria-label": "上移步骤",
																			title: "上移",
																			disabled: r === 0,
																			onClick: () => A(e.id, t.id, r, -1),
																			children: "↑"
																		}),
																		/* @__PURE__ */ (0, z.jsx)("button", {
																			type: "button",
																			className: "sp-flat-act",
																			"aria-label": "下移步骤",
																			title: "下移",
																			disabled: r === t.steps.length - 1,
																			onClick: () => A(e.id, t.id, r, 1),
																			children: "↓"
																		}),
																		/* @__PURE__ */ (0, z.jsx)("button", {
																			type: "button",
																			className: "sp-flat-act is-danger",
																			"aria-label": "删除步骤",
																			onClick: () => k(e.id, t.id, r),
																			children: /* @__PURE__ */ (0, z.jsx)(et, { size: 11 })
																		})
																	]
																}),
																n.type !== "wait" && /* @__PURE__ */ (0, z.jsxs)("div", {
																	className: "sp-row-between",
																	style: { gap: 6 },
																	children: [/* @__PURE__ */ (0, z.jsxs)("label", {
																		className: "sp-check",
																		style: { fontSize: 12 },
																		children: [/* @__PURE__ */ (0, z.jsx)("input", {
																			type: "checkbox",
																			checked: !!n.optional,
																			onChange: (n) => O(e.id, t.id, r, { optional: n.target.checked })
																		}), /* @__PURE__ */ (0, z.jsx)("span", { children: n.type === "select" ? "可选（已有选中值或只读时自动跳过）" : "可选（弹窗确认等动态元素）" })]
																	}), (n.type === "fill" || n.type === "select") && /* @__PURE__ */ (0, z.jsxs)("select", {
																		className: "sp-select",
																		style: {
																			width: 108,
																			padding: "3px 6px",
																			fontSize: 12
																		},
																		value: n.value_from || (n.type === "select" ? "static" : "user_input"),
																		onChange: (n) => O(e.id, t.id, r, { value_from: n.target.value }),
																		children: [/* @__PURE__ */ (0, z.jsx)("option", {
																			value: "user_input",
																			children: "取用户输入"
																		}), /* @__PURE__ */ (0, z.jsx)("option", {
																			value: "static",
																			children: "固定选项/文本"
																		})]
																	})]
																}),
																(n.type === "fill" || n.type === "select") && (n.value_from || (n.type === "select" ? "static" : "user_input")) === "static" && /* @__PURE__ */ (0, z.jsx)("input", {
																	className: "sp-input",
																	value: n.static_value || "",
																	onChange: (n) => O(e.id, t.id, r, { static_value: n.target.value }),
																	placeholder: n.type === "select" ? "要选择的下拉选项显示文本（如 二级 / 三级）" : "固定填写的文本内容"
																}),
																a.inspectHint?.key === i && /* @__PURE__ */ (0, z.jsx)("div", {
																	className: `sp-inspect-hint ${a.inspectHint.ok ? "is-ok" : "is-err"}`,
																	children: a.inspectHint.text
																})
															]
														}, r);
													})]
												}) : /* @__PURE__ */ (0, z.jsxs)("div", {
													className: "sp-api-replay-box",
													children: [
														/* @__PURE__ */ (0, z.jsxs)("div", {
															className: "sp-row",
															style: { gap: 4 },
															children: [/* @__PURE__ */ (0, z.jsxs)("select", {
																className: "sp-select",
																style: { width: 90 },
																value: t.api_replay?.method || "POST",
																onChange: (n) => E(e.id, t.id, (e) => ({
																	...e,
																	api_replay: {
																		url: e.api_replay?.url || "",
																		headers: e.api_replay?.headers || {},
																		body_template: e.api_replay?.body_template || "",
																		method: n.target.value
																	}
																})),
																children: [
																	/* @__PURE__ */ (0, z.jsx)("option", {
																		value: "POST",
																		children: "POST"
																	}),
																	/* @__PURE__ */ (0, z.jsx)("option", {
																		value: "PUT",
																		children: "PUT"
																	}),
																	/* @__PURE__ */ (0, z.jsx)("option", {
																		value: "PATCH",
																		children: "PATCH"
																	}),
																	/* @__PURE__ */ (0, z.jsx)("option", {
																		value: "DELETE",
																		children: "DELETE"
																	}),
																	/* @__PURE__ */ (0, z.jsx)("option", {
																		value: "GET",
																		children: "GET"
																	})
																]
															}), /* @__PURE__ */ (0, z.jsx)("input", {
																className: "sp-input sp-mono",
																style: { flex: 1 },
																value: t.api_replay?.url || "",
																onChange: (n) => E(e.id, t.id, (e) => ({
																	...e,
																	api_replay: {
																		method: e.api_replay?.method || "POST",
																		headers: e.api_replay?.headers || {},
																		body_template: e.api_replay?.body_template || "",
																		url: n.target.value
																	}
																})),
																placeholder: "同源接口 URL（支持 {{user_input}}）"
															})]
														}),
														/* @__PURE__ */ (0, z.jsx)(Rt, {
															headers: t.api_replay?.headers,
															onChange: (n) => E(e.id, t.id, (e) => ({
																...e,
																api_replay: {
																	url: e.api_replay?.url || "",
																	method: e.api_replay?.method || "POST",
																	body_template: e.api_replay?.body_template || "",
																	headers: n
																}
															}))
														}),
														/* @__PURE__ */ (0, z.jsxs)("div", {
															className: "sp-field",
															children: [/* @__PURE__ */ (0, z.jsxs)("label", {
																className: "sp-label",
																children: [
																	"请求体模板（支持 ",
																	"{{user_input}} {{item_id}} {{item_title}}",
																	"）"
																]
															}), /* @__PURE__ */ (0, z.jsx)("textarea", {
																className: "sp-textarea",
																style: { minHeight: 54 },
																value: t.api_replay?.body_template || "",
																onChange: (n) => E(e.id, t.id, (e) => ({
																	...e,
																	api_replay: {
																		url: e.api_replay?.url || "",
																		method: e.api_replay?.method || "POST",
																		headers: e.api_replay?.headers || {},
																		body_template: n.target.value
																	}
																})),
																placeholder: "{\"action\": \"approve\", \"comment\": \"{{user_input}}\"}"
															})]
														})
													]
												})
											]
										}, t.id);
									})]
								}),
								c[e.id] && /* @__PURE__ */ (0, z.jsxs)("div", {
									className: `sp-banner ${c[e.id].ok ? "ok" : "err"}`,
									style: {
										display: "flex",
										flexDirection: "column",
										gap: 4,
										fontSize: 11.5
									},
									children: [
										/* @__PURE__ */ (0, z.jsxs)("div", {
											style: { fontWeight: 600 },
											children: [c[e.id].ok ? "下钻测试成功" : "下钻测试未完整提取", c[e.id].itemTitle ? ` · 条目：${c[e.id].itemTitle.slice(0, 48)}` : ""]
										}),
										c[e.id].detailUrl && /* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-mono",
											style: {
												wordBreak: "break-all",
												opacity: .9
											},
											children: ["详情地址：", c[e.id].detailUrl]
										}),
										c[e.id].detailFields && Object.keys(c[e.id].detailFields).length > 0 && /* @__PURE__ */ (0, z.jsx)("div", {
											style: {
												display: "flex",
												flexDirection: "column",
												gap: 2
											},
											children: Object.entries(c[e.id].detailFields).slice(0, 8).map(([e, t]) => /* @__PURE__ */ (0, z.jsxs)("div", {
												style: {
													wordBreak: "break-word",
													whiteSpace: "pre-wrap"
												},
												children: [
													/* @__PURE__ */ (0, z.jsxs)("strong", { children: [e, "："] }),
													t.slice(0, 360),
													t.length > 360 ? "…" : ""
												]
											}, e))
										}),
										c[e.id].formFields && c[e.id].formFields.length > 0 && /* @__PURE__ */ (0, z.jsxs)("div", {
											style: {
												display: "flex",
												flexDirection: "column",
												gap: 2
											},
											children: [/* @__PURE__ */ (0, z.jsx)("strong", { children: "自动识别到可交互下拉框：" }), c[e.id].formFields.map((e) => /* @__PURE__ */ (0, z.jsxs)("div", {
												style: { wordBreak: "break-word" },
												children: [
													/* @__PURE__ */ (0, z.jsxs)("span", { children: [
														e.label || e.key,
														e.required ? " *" : "",
														"："
													] }),
													/* @__PURE__ */ (0, z.jsxs)("span", { children: [
														"[",
														e.options.join(" / "),
														"]"
													] }),
													e.current_value ? `（当前：${e.current_value}）` : ""
												]
											}, e.key))]
										}),
										c[e.id].detailBody && /* @__PURE__ */ (0, z.jsxs)("div", {
											style: {
												opacity: .85,
												wordBreak: "break-word"
											},
											children: [
												/* @__PURE__ */ (0, z.jsx)("strong", { children: "详情正文：" }),
												c[e.id].detailBody.slice(0, 180),
												c[e.id].detailBody.length > 180 ? "…" : ""
											]
										}),
										c[e.id].error && /* @__PURE__ */ (0, z.jsxs)("div", { children: ["诊断：", c[e.id].error] })
									]
								}),
								/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-rule-foot",
									children: [/* @__PURE__ */ (0, z.jsxs)("span", {
										className: "sp-muted sp-mono",
										style: { fontSize: 11 },
										children: ["ID: ", e.id]
									}), /* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-row",
										style: { gap: 6 },
										children: [i && /* @__PURE__ */ (0, z.jsxs)("button", {
											type: "button",
											className: "sp-flat-act is-primary",
											disabled: o !== null,
											onClick: () => void b(e.id),
											children: [
												/* @__PURE__ */ (0, z.jsx)(Xe, { size: 10 }),
												" ",
												o === e.id ? "下钻测试中…" : "测试下钻"
											]
										}), /* @__PURE__ */ (0, z.jsxs)("button", {
											type: "button",
											className: "sp-flat-act is-danger",
											onClick: () => ee(e.id),
											children: [/* @__PURE__ */ (0, z.jsx)(et, { size: 11 }), " 删除此分型"]
										})]
									})]
								})
							]
						})]
					}, e.id)), /* @__PURE__ */ (0, z.jsxs)("button", {
						type: "button",
						className: "sp-btn sm full",
						onClick: x,
						children: [/* @__PURE__ */ (0, z.jsx)(ut, { size: 12 }), " 新增分型下钻配置"]
					})] })
				]
			})]
		})
	});
}
// extensions/web-sentinel/src/shared/api_replay.ts
var Bt = [
	"page",
	"pageno",
	"pagenum",
	"pageindex",
	"page_num",
	"page_no",
	"current",
	"currentpage",
	"pn",
	"p",
	"offset",
	"start",
	"from"
];
function Vt(e) {
	let t = (e.split(".").pop() || e).toLowerCase().replace(/[^a-z0-9_]/g, ""), n = Bt.indexOf(t);
	return n >= 0 ? n : t.includes("page") && !t.includes("size") && !t.includes("limit") && !t.includes("total") ? 50 : 999;
}
function Ht(e, t) {
	let n = (e.split(".").pop() || e).toLowerCase();
	return n === "offset" || n === "start" || n === "from" ? t && t > 0 ? t : 20 : 1;
}
function H(e) {
	for (let [t, n] of Object.entries(e)) {
		let e = t.toLowerCase();
		if (e.includes("size") || e.includes("limit") || e === "ps" || e === "per_page" || e === "rows") {
			let e = Number(n);
			if (Number.isFinite(e) && e >= 5 && e <= 200) return Math.round(e);
		}
	}
}
function Ut(e, t = "GET", n) {
	let r = null, i = (e, t, n, i) => {
		let a = Vt(t);
		if (a >= 999) return;
		let o = Number(n);
		!Number.isFinite(o) || o < 0 || o > 1e5 || (!r || a < r.rank) && (r = {
			location: e,
			name: t,
			currentValue: Math.round(o),
			step: Ht(t, i),
			rank: a
		});
	};
	try {
		let t = new URL(e, "https://placeholder.local"), n = {};
		t.searchParams.forEach((e, t) => {
			n[t] = e;
		});
		let r = H(n);
		for (let [e, t] of Object.entries(n)) i("query", e, t, r);
	} catch {}
	if (n && n.trim() && t.toUpperCase() !== "GET") {
		let e = n.trim();
		if (e.startsWith("{")) try {
			let t = JSON.parse(e), n = H(t), r = (e, t, a) => {
				if (!(a > 3)) for (let [o, s] of Object.entries(e)) {
					let e = t ? `${t}.${o}` : o;
					typeof s == "number" || typeof s == "string" && /^\d+$/.test(s.trim()) ? i("body_json", e, s, n) : s && typeof s == "object" && !Array.isArray(s) && r(s, e, a + 1);
				}
			};
			r(t, "", 0);
		} catch {}
		else if (e.includes("=")) {
			let t = new URLSearchParams(e), n = {};
			t.forEach((e, t) => {
				n[t] = e;
			});
			let r = H(n);
			for (let [e, t] of Object.entries(n)) i("body_form", e, t, r);
		}
	}
	let a = r;
	if (!a) return null;
	let { rank: o, ...s } = a;
	return s;
}
var Wt = [
	"title",
	"subject",
	"name",
	"taskname",
	"affairname",
	"processname",
	"summary",
	"content",
	"sendername",
	"applicant",
	"creator",
	"author",
	"status",
	"state",
	"price",
	"amount",
	"createdate",
	"createtime",
	"updatetime"
], Gt = /* @__PURE__ */ new Set([
	"code",
	"status",
	"statuscode",
	"ret",
	"errcode",
	"errno",
	"success",
	"ok",
	"msg",
	"message",
	"errmsg",
	"traceid",
	"requestid",
	"reqid",
	"timestamp",
	"servertime",
	"cost",
	"duration",
	"pagesize",
	"pagenum",
	"pageno",
	"page",
	"size",
	"limit"
]), Kt = /* @__PURE__ */ new Set([
	"_",
	"_t",
	"t",
	"ts",
	"timestamp",
	"time",
	"nonce",
	"rand",
	"random",
	"r",
	"requestid",
	"traceid",
	"callback",
	"page",
	"pageno",
	"pagenum",
	"pageindex",
	"pagesize",
	"limit",
	"offset",
	"cursor"
]);
function qt(e) {
	let t = (e.split(".").pop() || e).toLowerCase().replace(/[^a-z0-9]/g, ""), n = Wt.indexOf(t);
	if (n >= 0) return n;
	for (let e = 0; e < Wt.length; e++) if (t.includes(Wt[e])) return 30 + e;
	return t === "id" || t.endsWith("id") ? 200 : 100;
}
function Jt(e, t = 2) {
	let n = {}, r = (e, i, a) => {
		for (let [o, s] of Object.entries(e)) {
			if (s == null) continue;
			let e = i ? `${i}.${o}` : o;
			if (typeof s == "string" || typeof s == "number" || typeof s == "boolean") {
				let t = String(s).trim();
				t !== "" && (n[e] = t.slice(0, 120));
			} else a < t && typeof s == "object" && !Array.isArray(s) && r(s, e, a + 1);
		}
	};
	return r(e, "", 1), n;
}
function Yt(e, t = 8) {
	let n = [], r = [], i = (e, a, o) => {
		if (!(o > t || e == null)) {
			if (Array.isArray(e)) {
				let t = e.filter((e) => typeof e == "object" && !!e && !Array.isArray(e));
				if (t.length >= 1) {
					let e = t.slice(0, 6).map((e) => Jt(e, 2)), r = /* @__PURE__ */ new Map();
					for (let t of e) for (let [e, n] of Object.entries(t)) !r.has(e) && n && r.set(e, n);
					for (let e of t.slice(0, 3)) for (let t of Object.keys(e)) {
						let n = e[t];
						r.has(t) || typeof n == "object" && n || r.set(t, "");
					}
					if (r.size >= 1) {
						let i = Array.from(r.entries()).map(([e, t]) => ({
							key: e,
							sample: t,
							isPrimary: qt(e) < 50
						})).sort((e, t) => {
							let n = qt(e.key), r = qt(t.key);
							return n === r ? !!e.sample == !!t.sample ? e.key.localeCompare(t.key) : e.sample ? -1 : 1 : n - r;
						}).slice(0, 30);
						n.push({
							path: a || "$",
							count: t.length,
							fields: i,
							sampleItems: e
						});
					}
				}
			} else if (typeof e == "object") for (let [t, n] of Object.entries(e)) {
				let e = a ? `${a}.${t}` : t;
				if (n != null) {
					if (typeof n == "number" && Number.isFinite(n)) {
						let i = t.toLowerCase().replace(/[^a-z0-9]/g, "");
						(!Gt.has(i) || /total|count|num|unread|pending|todo/i.test(i)) && r.push({
							path: e,
							value: String(n),
							isNumeric: !0
						});
					} else if (typeof n == "string") {
						let i = n.trim(), a = t.toLowerCase().replace(/[^a-z0-9]/g, "");
						i && i.length <= 120 && !Gt.has(a) && r.push({
							path: e,
							value: i,
							isNumeric: /^-?\d+(?:\.\d+)?$/.test(i)
						});
					} else i(n, e, o + 1);
				}
			}
		}
	};
	return i(e, "", 0), n.sort((e, t) => {
		let n = (e.count >= 2 ? 100 : 10) + e.count * Math.min(e.fields.length, 10);
		return (t.count >= 2 ? 100 : 10) + t.count * Math.min(t.fields.length, 10) - n;
	}), r.sort((e, t) => {
		let n = +!e.isNumeric, r = +!t.isNumeric;
		return n === r ? +!/total|count|num|unread|pending|todo/i.test(e.path) - !/total|count|num|unread|pending|todo/i.test(t.path) : n - r;
	}), {
		arrayCandidates: n.slice(0, 8),
		scalarCandidates: r.slice(0, 14)
	};
}
function Xt(e) {
	let t = (e || "").trim();
	if (!t) return "";
	try {
		let e = new URL(t), n = e.pathname || "/", r = e.search.replace(/^\?/, "");
		if (!r) return n;
		let i = r.split("&").filter(Boolean), a = [], o = !1;
		for (let e of i) {
			let t = e.indexOf("=");
			if (t < 0) {
				a.push(e);
				continue;
			}
			let n = decodeURIComponent(e.slice(0, t)).toLowerCase().replace(/[^a-z0-9_]/g, "");
			Kt.has(n) ? o = !0 : a.length < 2 && e.length <= 64 ? a.push(e) : o = !0;
		}
		return a.length === 0 ? `${n}*` : o ? `${n}*${a.join("*")}*` : `${n}?${a.join("&")}`;
	} catch {
		return t;
	}
}
// extensions/web-sentinel/src/sidepanel/XhrPickerWindow.tsx
var Zt = "ws_picked_xhr_v1";
function Qt(e) {
	try {
		let t = new URL(e), n = t.pathname.split("/").filter(Boolean), r = n.length > 0 ? n[n.length - 1] : "/", i = n.length > 1 ? "/" + n.slice(0, -1).join("/") + "/" : "/";
		return {
			name: `${r}${t.search}`,
			dir: i
		};
	} catch {
		return {
			name: e,
			dir: ""
		};
	}
}
function $t(e) {
	try {
		return new URL(e).host;
	} catch {
		return "";
	}
}
function en(e) {
	return !e || e <= 0 ? "—" : e < 1024 ? `${e} B` : `${(e / 1024).toFixed(1)} KB`;
}
function tn(e) {
	let t = new Date(e), n = (e) => String(e).padStart(2, "0");
	return `${n(t.getHours())}:${n(t.getMinutes())}:${n(t.getSeconds())}`;
}
function nn(e) {
	if (e === null) return "null";
	if (e === void 0) return "undefined";
	if (typeof e == "string") return `"${e.length > 60 ? e.slice(0, 60) + "…" : e}"`;
	if (typeof e == "number" || typeof e == "boolean") return String(e);
	if (Array.isArray(e)) return `Array(${e.length})`;
	if (typeof e == "object") {
		let t = Object.entries(e);
		return t.length === 0 ? "{}" : `{${t.slice(0, 3).map(([e, t]) => t === null ? `${e}: null` : typeof t == "string" ? `${e}: "${t.length > 18 ? t.slice(0, 18) + "…" : t}"` : typeof t == "number" || typeof t == "boolean" ? `${e}: ${t}` : Array.isArray(t) ? `${e}: [..${t.length}]` : `${e}: {…}`).join(", ")}${t.length > 3 ? ", …" : ""}}`;
	}
	return String(e);
}
function rn(e) {
	return Array.isArray(e) && e.length > 0 && e.some((e) => typeof e == "object" && !!e && !Array.isArray(e));
}
function an(e, t = !0) {
	let n = /* @__PURE__ */ new Set(["$root"]), r = (e || "").replace(/^\$\.?/, "").trim();
	if (!r) return n;
	let i = r.split(".").filter(Boolean), a = "";
	for (let e of i) a = a ? `${a}.${e}` : e, n.add(a);
	return t && a && n.add(`${a}[0]`), n;
}
function on(e, t) {
	let n = /* @__PURE__ */ new Set(["$root"]), r = (e, i, a) => {
		if (!(a >= t || typeof e != "object" || !e)) {
			if (Array.isArray(e)) {
				let t = Math.min(e.length, 3);
				for (let o = 0; o < t; o++) {
					let t = `${i}[${o}]`;
					e[o] && typeof e[o] == "object" && (n.add(t), r(e[o], t, a + 1));
				}
			} else for (let [t, o] of Object.entries(e)) if (o && typeof o == "object") {
				let e = i ? `${i}.${t}` : t;
				n.add(e), r(o, e, a + 1);
			}
		}
	};
	return r(e, "", 0), n;
}
function sn({ label: e, value: t, nodeKeyPath: n, enclosingArrayPath: r, relFieldPath: i, depth: a, expanded: o, onToggleExpand: s, pickedPathKind: c, pickedJsonPath: u, pickedFields: d, onPickArray: f, onToggleArrayField: p, onPickScalar: m }) {
	let h = typeof t == "object" && !!t, g = Array.isArray(t), _ = o.has(n), v = n === "$root" ? "$" : n, y = h && g && rn(t), b = c === "array" && u === v, x = !h && c === "scalar" && u === v, S = !h && r !== null && i !== null && i !== "", ee = S && c === "array" && u === r && d.includes(i), te = (e) => e === null ? /* @__PURE__ */ (0, z.jsx)("span", {
		className: "jt-null",
		children: "null"
	}) : typeof e == "string" ? /* @__PURE__ */ (0, z.jsxs)("span", {
		className: "jt-str",
		children: [
			"\"",
			e,
			"\""
		]
	}) : typeof e == "number" ? /* @__PURE__ */ (0, z.jsx)("span", {
		className: "jt-num",
		children: String(e)
	}) : typeof e == "boolean" ? /* @__PURE__ */ (0, z.jsx)("span", {
		className: "jt-bool",
		children: String(e)
	}) : /* @__PURE__ */ (0, z.jsx)("span", {
		className: "jt-null",
		children: String(e)
	}), C = (0, l.useMemo)(() => {
		if (!h || !_) return null;
		if (g) {
			let e = t, l = e.slice(0, 50), h = y ? v : r;
			return /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [l.map((e, t) => /* @__PURE__ */ (0, z.jsx)(sn, {
				label: String(t),
				value: e,
				nodeKeyPath: `${n === "$root" ? "" : n}[${t}]`,
				enclosingArrayPath: h,
				relFieldPath: y ? "" : i,
				depth: a + 1,
				expanded: o,
				onToggleExpand: s,
				pickedPathKind: c,
				pickedJsonPath: u,
				pickedFields: d,
				onPickArray: f,
				onToggleArrayField: p,
				onPickScalar: m
			}, t)), e.length > 50 && /* @__PURE__ */ (0, z.jsx)("div", {
				className: "jt-row",
				style: { paddingLeft: (a + 1) * 16 + 18 },
				children: /* @__PURE__ */ (0, z.jsxs)("span", {
					className: "jt-summary",
					children: [
						"… 其余 ",
						e.length - 50,
						" 条已折叠（监控时会全量处理 ",
						e.length,
						" 条）"
					]
				})
			})] });
		}
		return Object.entries(t).map(([e, t]) => {
			let l = n === "$root" ? e : `${n}.${e}`, h = r === null ? null : i ? `${i}.${e}` : e;
			return /* @__PURE__ */ (0, z.jsx)(sn, {
				label: e,
				value: t,
				nodeKeyPath: l,
				enclosingArrayPath: r,
				relFieldPath: h,
				depth: a + 1,
				expanded: o,
				onToggleExpand: s,
				pickedPathKind: c,
				pickedJsonPath: u,
				pickedFields: d,
				onPickArray: f,
				onToggleArrayField: p,
				onPickScalar: m
			}, e);
		});
	}, [
		h,
		_,
		g,
		t,
		y,
		v,
		r,
		i,
		n,
		a,
		o,
		s,
		c,
		u,
		d,
		f,
		p,
		m
	]);
	return /* @__PURE__ */ (0, z.jsxs)("div", { children: [
		/* @__PURE__ */ (0, z.jsxs)("div", {
			className: `jt-row ${b || ee || x ? "is-picked" : ""}`,
			style: { paddingLeft: a * 16 + 6 },
			children: [
				h ? /* @__PURE__ */ (0, z.jsx)("button", {
					type: "button",
					className: "jt-toggle",
					onClick: () => s(n),
					title: _ ? "折叠" : "展开",
					children: _ ? "▼" : "▶"
				}) : /* @__PURE__ */ (0, z.jsx)("span", { className: "jt-spacer" }),
				/* @__PURE__ */ (0, z.jsxs)("div", {
					className: "jt-main",
					onClick: () => {
						h && s(n);
					},
					children: [
						e !== void 0 && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsx)("span", {
							className: "jt-key",
							children: e
						}), /* @__PURE__ */ (0, z.jsx)("span", {
							className: "jt-colon",
							children: ": "
						})] }),
						h ? /* @__PURE__ */ (0, z.jsxs)("span", {
							className: "jt-summary",
							children: [g ? `Array(${t.length}) ` : "", _ ? g ? "[" : "{" : nn(t)]
						}) : te(t),
						b && /* @__PURE__ */ (0, z.jsx)("span", {
							className: "jt-loop-tag",
							children: "循环数据源"
						})
					]
				}),
				/* @__PURE__ */ (0, z.jsxs)("div", {
					className: "jt-actions",
					children: [
						y && /* @__PURE__ */ (0, z.jsx)("button", {
							type: "button",
							className: `jt-act-btn ${b ? "is-active" : ""}`,
							onClick: () => f(v),
							children: b ? "✓ 已选监控数组" : "选此数组"
						}),
						S && /* @__PURE__ */ (0, z.jsx)("button", {
							type: "button",
							className: `jt-act-btn ${ee ? "is-active" : ""}`,
							onClick: () => p(r, i),
							children: ee ? "✓ 已选字段" : "+ 选此字段"
						}),
						!h && r === null && n !== "$root" && /* @__PURE__ */ (0, z.jsx)("button", {
							type: "button",
							className: `jt-act-btn ${x ? "is-active" : ""}`,
							onClick: () => m(v, typeof t == "number" || /^-?\d+(\.\d+)?$/.test(String(t))),
							children: x ? "✓ 已选监控值" : "监控此值"
						})
					]
				})
			]
		}),
		C,
		h && _ && /* @__PURE__ */ (0, z.jsx)("div", {
			className: "jt-row",
			style: { paddingLeft: a * 16 + 22 },
			children: /* @__PURE__ */ (0, z.jsx)("span", {
				className: "jt-summary",
				children: g ? "]" : "}"
			})
		})
	] });
}
function cn() {
	let e = (0, l.useMemo)(() => new URLSearchParams(window.location.search), []), t = Number(e.get("tabId") || 0), n = e.get("ruleId") || "", [r, i] = (0, l.useState)([]), [a, o] = (0, l.useState)({
		url: "",
		title: ""
	}), [s, c] = (0, l.useState)(!1), [u, d] = (0, l.useState)(!1), [p, m] = (0, l.useState)(null), [h, g] = (0, l.useState)(""), [_, v] = (0, l.useState)("all"), [y, b] = (0, l.useState)(""), [x, S] = (0, l.useState)("preview"), [ee, te] = (0, l.useState)(""), [C, ne] = (0, l.useState)(null), [w, re] = (0, l.useState)(!1), [ie, T] = (0, l.useState)(() => /* @__PURE__ */ new Set(["$root"])), [E, ae] = (0, l.useState)("array"), [D, O] = (0, l.useState)(""), [k, A] = (0, l.useState)([]), [oe, j] = (0, l.useState)(!1), M = (0, l.useRef)(null);
	(0, l.useEffect)(() => {
		document.title = "星序网页哨兵 · 接口抓包与字段选择器";
		let e = (e) => {
			(e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "f" && (e.preventDefault(), M.current?.focus(), M.current?.select());
		};
		return window.addEventListener("keydown", e), () => window.removeEventListener("keydown", e);
	}, []);
	let se = (0, l.useCallback)(async () => {
		if (t > 0) try {
			let e = await chrome.tabs.get(t);
			if (e?.id && e.url && /^https?:\/\//i.test(e.url)) return e.id;
		} catch {}
		return (await chrome.tabs.query({ active: !0 })).find((e) => e.id && e.url && /^https?:\/\//i.test(e.url))?.id || null;
	}, [t]), ce = async (e) => {
		try {
			let t = await chrome.tabs.sendMessage(e, { type: "SENTINEL_PING" }, { frameId: 0 });
			if (t?.ok && (t.version || 0) >= 6) return;
		} catch {}
		await chrome.scripting.executeScript({
			target: {
				tabId: e,
				allFrames: !0
			},
			files: ["content/content.js"]
		});
	}, le = (0, l.useCallback)(async (e) => {
		if (b(e.id), re(!0), e.arrayCandidates.length > 0) {
			let t = e.arrayCandidates[0];
			ae("array"), O(t.path);
			let n = t.fields.filter((e) => e.isPrimary).slice(0, 2).map((e) => e.key);
			A(n.length > 0 ? n : t.fields.slice(0, 1).map((e) => e.key)), j(!1), T(an(t.path, !0));
		} else if (e.scalarCandidates.length > 0) {
			let t = e.scalarCandidates[0];
			ae("scalar"), O(t.path), A([]), j(t.isNumeric), T(an(t.path, !1));
		} else ae("custom"), O(""), A([]), j(!1), T(/* @__PURE__ */ new Set(["$root"]));
		try {
			let t = await se();
			if (!t) return;
			let n = (await chrome.tabs.sendMessage(t, {
				type: "SENTINEL_GET_XHR_DETAIL",
				id: e.id
			}, { frameId: 0 }))?.bodyText || e.rawSnippet || "";
			te(n);
			try {
				let e = JSON.parse(n);
				ne(e);
			} catch {
				ne(null);
			}
		} catch {
			te(e.rawSnippet || ""), ne(null);
		} finally {
			re(!1);
		}
	}, [se]), ue = (0, l.useCallback)(async (e = !1) => {
		c(!0), m(null);
		try {
			let t = await se();
			if (!t) {
				m("未找到可抓包的网页标签页（请先打开目标业务网页）"), i([]);
				return;
			}
			await ce(t);
			let n = await chrome.tabs.sendMessage(t, { type: "SENTINEL_GET_CAPTURED_XHRS" }, { frameId: 0 }), r = n?.entries || [];
			if (i(r), o({
				url: n?.pageUrl || "",
				title: n?.pageTitle || ""
			}), r.length > 0 && (!e || !r.some((e) => e.id === y))) {
				let e = r.find((e) => e.arrayCandidates.length > 0) || r[0];
				le(e);
			} else r.length === 0 && (b(""), ne(null), te(""));
		} catch {
			m("无法读取页面抓包记录，请点击右上角「重载网页抓包」重新加载目标网页");
		} finally {
			c(!1);
		}
	}, [
		se,
		y,
		le
	]);
	(0, l.useEffect)(() => {
		ue(!1);
	}, []);
	let N = async () => {
		d(!0), m(null);
		try {
			let e = await se();
			if (!e) {
				m("未找到可刷新的目标网页");
				return;
			}
			(await chrome.runtime.sendMessage({
				type: "SENTINEL_SILENT_RELOAD_TAB",
				tabId: e
			}).catch(() => null))?.ok || await chrome.tabs.reload(e), await new Promise((e) => setTimeout(e, 3e3)), await ue(!1);
		} catch {
			m("重载目标页失败，请手动刷新目标网页后再点「刷新」");
		} finally {
			d(!1);
		}
	}, de = async () => {
		let e = await se();
		e && await chrome.tabs.sendMessage(e, { type: "SENTINEL_CLEAR_CAPTURED_XHRS" }, { frameId: 0 }).catch(() => {}), i([]), b(""), ne(null), te("");
	}, P = (0, l.useMemo)(() => r.find((e) => e.id === y) || null, [r, y]), fe = (0, l.useMemo)(() => {
		let e = h.trim().toLowerCase();
		return r.filter((t) => !(_ === "array" && t.arrayCandidates.length === 0 || _ === "POST" && t.method !== "POST" || _ === "GET" && t.method !== "GET" || e && !t.searchText.includes(e)));
	}, [
		r,
		_,
		h
	]), pe = (0, l.useMemo)(() => r.filter((e) => e.arrayCandidates.length > 0).length, [r]), me = (0, l.useMemo)(() => r.reduce((e, t) => e + (t.responseSize || 0), 0), [r]), F = (0, l.useMemo)(() => C ? Yt(C, 8) : null, [C]), I = (0, l.useMemo)(() => {
		if (E !== "array" || !D) return null;
		let e = (F?.arrayCandidates || P?.arrayCandidates || []).find((e) => e.path === D);
		if (e) return e;
		if (C) {
			let e = f(C, D);
			if (Array.isArray(e) && e.length > 0) {
				let t = Yt({ _items: e }, 4).arrayCandidates[0];
				if (t) return {
					...t,
					path: D
				};
			}
		}
		return null;
	}, [
		E,
		D,
		F,
		P,
		C
	]), L = (0, l.useMemo)(() => {
		if (E === "array" && I && I.sampleItems.length > 0) {
			let e = I.sampleItems[0];
			return (k.length > 0 ? k : I.fields.slice(0, 2).map((e) => e.key)).map((t) => e[t]).filter(Boolean).join(" · ");
		}
		if (E === "scalar" && D && C) {
			let e = f(C, D);
			if (e != null) return String(e);
		}
		return "";
	}, [
		E,
		I,
		k,
		D,
		C
	]), he = (0, l.useCallback)((e) => {
		T((t) => {
			let n = new Set(t);
			return n.has(e) ? n.delete(e) : n.add(e), n;
		});
	}, []), ge = (0, l.useCallback)((e) => {
		ae("array"), O(e), j(!1), T((t) => {
			let n = new Set(t);
			for (let t of an(e, !0)) n.add(t);
			return n;
		});
		let t = (F?.arrayCandidates || P?.arrayCandidates || []).find((t) => t.path === e);
		if (t) {
			let e = t.fields.filter((e) => e.isPrimary).slice(0, 2).map((e) => e.key);
			A(e.length > 0 ? e : t.fields.slice(0, 1).map((e) => e.key));
		} else A([]);
	}, [F, P]), _e = (0, l.useCallback)((e, t) => {
		ae("array"), j(!1), O((n) => n === e ? (A((e) => e.includes(t) ? e.filter((e) => e !== t) : [...e, t]), n) : (A([t]), e));
	}, []), ve = (0, l.useCallback)((e, t) => {
		ae("scalar"), O(e), A([]), j(t);
	}, []), ye = async () => {
		if (!P) return;
		let e = Xt(P.url), t = P.method === "POST" ? "POST" : P.method === "GET" ? "GET" : "ANY", r = {
			url: P.url,
			method: P.method,
			headers: P.requestHeaders || {},
			body: P.requestBody || "",
			capturedAt: P.capturedAt || Date.now()
		}, i = {
			ruleId: n || void 0,
			pageUrl: a.url,
			pageTitle: a.title,
			url: P.url,
			urlPattern: e,
			method: t,
			jsonPath: D.trim(),
			itemField: E === "array" ? k.join(",") : "",
			pathKind: E,
			isNumericScalar: oe,
			request: r,
			pickedAt: Date.now()
		};
		await chrome.storage.local.set({ [Zt]: i }), n && await chrome.runtime.sendMessage({
			type: "SENTINEL_SEED_RULE_XHR",
			ruleId: n,
			request: r
		}).catch(() => {}), chrome.runtime.sendMessage({
			type: "SENTINEL_XHR_PICKED",
			selection: i
		}).catch(() => {}), window.close();
	}, R = (0, l.useMemo)(() => {
		let e = P?.requestBody || "";
		if (!e) return "";
		try {
			return JSON.stringify(JSON.parse(e), null, 2);
		} catch {
			return e;
		}
	}, [P]), be = (0, l.useMemo)(() => {
		if (!C) return ee.slice(0, 24e3);
		try {
			return JSON.stringify(C, null, 2).slice(0, 32e3);
		} catch {
			return ee.slice(0, 24e3);
		}
	}, [C, ee]), xe = (0, l.useMemo)(() => $t(a.url), [a.url]);
	return /* @__PURE__ */ (0, z.jsxs)("div", {
		className: "xp-shell",
		children: [
			/* @__PURE__ */ (0, z.jsxs)("header", {
				className: "xp-topbar",
				children: [
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "xp-brand",
						children: [
							/* @__PURE__ */ (0, z.jsx)("span", {
								className: "xp-brand-icon",
								children: /* @__PURE__ */ (0, z.jsx)(Ge, { size: 13 })
							}),
							/* @__PURE__ */ (0, z.jsx)("strong", {
								className: "xp-brand-title",
								children: "接口抓包与字段选择器"
							}),
							(a.title || xe) && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsx)("span", { className: "sp-vsep" }), /* @__PURE__ */ (0, z.jsxs)("span", {
								className: "xp-page-pill",
								title: a.url,
								children: [/* @__PURE__ */ (0, z.jsx)("span", { className: "sp-diode green" }), /* @__PURE__ */ (0, z.jsxs)("span", { children: [
									a.title ? a.title.slice(0, 14) : "",
									a.title && xe ? " · " : "",
									xe
								] })]
							})] })
						]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "xp-toolbar-center",
						children: [/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "xp-search-wrap",
							children: [
								/* @__PURE__ */ (0, z.jsx)("span", {
									className: "xp-search-icon",
									children: /* @__PURE__ */ (0, z.jsx)($e, { size: 12 })
								}),
								/* @__PURE__ */ (0, z.jsx)("input", {
									ref: M,
									className: "sp-input xp-search",
									value: h,
									onChange: (e) => g(e.target.value),
									placeholder: "按接口名、字段或网页内容文字搜索…"
								}),
								/* @__PURE__ */ (0, z.jsx)("kbd", {
									className: "xp-kbd",
									children: "⌘F"
								})
							]
						}), /* @__PURE__ */ (0, z.jsx)("div", {
							className: "xp-filters",
							role: "group",
							"aria-label": "请求筛选",
							children: [
								[
									"all",
									`全部 ${r.length}`,
									""
								],
								[
									"array",
									`含数组 ${pe}`,
									""
								],
								[
									"POST",
									"POST",
									"is-post-lbl"
								],
								[
									"GET",
									"GET",
									"is-get-lbl"
								]
							].map(([e, t, n]) => /* @__PURE__ */ (0, z.jsx)("button", {
								type: "button",
								className: `xp-filter-btn ${n}${_ === e ? " is-active" : ""}`,
								onClick: () => v(e),
								children: t
							}, e))
						})]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "xp-toolbar-actions",
						children: [
							/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-btn sm",
								disabled: s || u,
								onClick: () => void ue(!0),
								children: [
									/* @__PURE__ */ (0, z.jsx)(Qe, { size: 12 }),
									" ",
									s ? "读取中…" : "刷新"
								]
							}),
							/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-btn orange-soft sm",
								disabled: s || u,
								onClick: () => void N(),
								children: [
									/* @__PURE__ */ (0, z.jsx)(Je, { size: 12 }),
									" ",
									u ? "重载抓包中…" : "重载网页抓包"
								]
							}),
							/* @__PURE__ */ (0, z.jsx)("button", {
								type: "button",
								className: "sp-btn sm",
								title: "清空当前抓包列表",
								"aria-label": "清空当前抓包列表",
								onClick: () => void de(),
								children: /* @__PURE__ */ (0, z.jsx)(et, { size: 12 })
							})
						]
					})
				]
			}),
			p && /* @__PURE__ */ (0, z.jsx)("div", {
				className: "sp-banner err",
				style: { margin: "8px 14px 0" },
				children: p
			}),
			/* @__PURE__ */ (0, z.jsxs)("div", {
				className: "xp-split",
				children: [/* @__PURE__ */ (0, z.jsxs)("aside", {
					className: "xp-list-pane",
					children: [
						/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "xp-list-head",
							children: [/* @__PURE__ */ (0, z.jsxs)("span", { children: [
								"接口名称 (",
								fe.length,
								")"
							] }), /* @__PURE__ */ (0, z.jsx)("span", { children: "结构 / 时间" })]
						}),
						/* @__PURE__ */ (0, z.jsx)("div", {
							className: "xp-list-scroll",
							children: fe.length === 0 ? /* @__PURE__ */ (0, z.jsx)("div", {
								className: "xp-empty",
								children: r.length === 0 ? /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsx)("p", {
									style: {
										margin: "0 0 6px",
										fontWeight: 600
									},
									children: "暂未抓到 JSON 接口"
								}), /* @__PURE__ */ (0, z.jsx)("p", {
									className: "sp-muted",
									children: "点击右上角「重载网页抓包」，或在原网页里点击翻页 / 切换标签触发接口后再点「刷新」。"
								})] }) : /* @__PURE__ */ (0, z.jsx)("p", {
									className: "sp-muted",
									children: "没有符合当前搜索或筛选条件的接口。"
								})
							}) : fe.map((e) => {
								let { name: t, dir: n } = Qt(e.url), r = e.arrayCandidates[0], i = e.id === y;
								return /* @__PURE__ */ (0, z.jsxs)("button", {
									type: "button",
									className: `xp-list-item ${i ? "is-selected" : ""}`,
									title: e.url,
									onClick: () => void le(e),
									children: [/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "xp-list-row1",
										children: [
											/* @__PURE__ */ (0, z.jsx)("span", {
												className: `xp-method ${e.method === "POST" ? "is-post" : "is-get"}`,
												children: e.method
											}),
											/* @__PURE__ */ (0, z.jsx)("span", {
												className: "xp-name",
												children: t
											}),
											/* @__PURE__ */ (0, z.jsx)("span", {
												className: "xp-time",
												children: tn(e.capturedAt)
											})
										]
									}), /* @__PURE__ */ (0, z.jsxs)("div", {
										className: "xp-list-row2",
										children: [/* @__PURE__ */ (0, z.jsx)("span", {
											className: "xp-dir",
											children: n
										}), /* @__PURE__ */ (0, z.jsxs)("span", {
											className: "xp-meta-right",
											children: [r ? /* @__PURE__ */ (0, z.jsxs)("span", {
												className: "xp-arr-badge",
												children: [r.count, " 条数组"]
											}) : e.scalarCandidates.length > 0 ? /* @__PURE__ */ (0, z.jsx)("span", {
												className: "xp-scalar-badge",
												children: "数值"
											}) : /* @__PURE__ */ (0, z.jsx)("span", { children: "JSON 对象" }), /* @__PURE__ */ (0, z.jsx)("span", { children: en(e.responseSize) })]
										})]
									})]
								}, e.id);
							})
						}),
						/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "xp-list-foot",
							children: [/* @__PURE__ */ (0, z.jsxs)("span", { children: ["抓取流量: ", en(me)] }), /* @__PURE__ */ (0, z.jsxs)("span", {
								style: {
									display: "inline-flex",
									alignItems: "center",
									gap: 5
								},
								children: [/* @__PURE__ */ (0, z.jsx)("span", { className: "sp-diode green" }), " 自动拦截 XHR/Fetch"]
							})]
						})
					]
				}), /* @__PURE__ */ (0, z.jsx)("section", {
					className: "xp-detail-pane",
					children: P ? /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "xp-detail-bar",
						children: [/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "xp-detail-tabs",
							role: "tablist",
							"aria-label": "响应检查面板",
							children: [
								/* @__PURE__ */ (0, z.jsxs)("button", {
									type: "button",
									role: "tab",
									"aria-selected": x === "preview",
									className: "xp-tab-btn",
									onClick: () => S("preview"),
									children: [/* @__PURE__ */ (0, z.jsx)(ft, { size: 12 }), " 预览 (JSON 树点选)"]
								}),
								/* @__PURE__ */ (0, z.jsxs)("button", {
									type: "button",
									role: "tab",
									"aria-selected": x === "fields",
									className: "xp-tab-btn",
									onClick: () => S("fields"),
									children: [/* @__PURE__ */ (0, z.jsx)("span", { children: "快捷勾选字段" }), I && /* @__PURE__ */ (0, z.jsx)("span", {
										className: "sp-count-box",
										children: I.fields.length
									})]
								}),
								/* @__PURE__ */ (0, z.jsx)("button", {
									type: "button",
									role: "tab",
									"aria-selected": x === "payload",
									className: "xp-tab-btn",
									onClick: () => S("payload"),
									children: "请求负载"
								}),
								/* @__PURE__ */ (0, z.jsx)("button", {
									type: "button",
									role: "tab",
									"aria-selected": x === "headers",
									className: "xp-tab-btn",
									onClick: () => S("headers"),
									children: "请求标头"
								}),
								/* @__PURE__ */ (0, z.jsx)("button", {
									type: "button",
									role: "tab",
									"aria-selected": x === "raw",
									className: "xp-tab-btn",
									onClick: () => S("raw"),
									children: "原始响应"
								})
							]
						}), /* @__PURE__ */ (0, z.jsxs)("div", {
							className: "xp-status-pill",
							children: [/* @__PURE__ */ (0, z.jsx)("span", { children: "状态码:" }), /* @__PURE__ */ (0, z.jsxs)("span", {
								className: `xp-status-code${P.status >= 400 ? " is-err" : ""}`,
								children: [
									P.status || 200,
									" ",
									P.status >= 200 && P.status < 300 ? "OK" : ""
								]
							})]
						})]
					}), /* @__PURE__ */ (0, z.jsxs)("div", {
						className: "xp-detail-body",
						children: [
							x === "preview" && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "xp-tree-bar",
								children: [/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "xp-tree-jumps",
									children: [
										/* @__PURE__ */ (0, z.jsx)("span", {
											className: "sp-muted",
											children: "候选数据区:"
										}),
										(F?.arrayCandidates || P.arrayCandidates).map((e) => {
											let t = E === "array" && D === e.path, n = e.path.split(".").pop() || e.path;
											return /* @__PURE__ */ (0, z.jsxs)("button", {
												type: "button",
												className: `xp-jump-chip ${t ? "is-active" : ""}`,
												title: e.path,
												onClick: () => ge(e.path),
												children: [t && /* @__PURE__ */ (0, z.jsx)("span", { className: "sp-diode orange" }), /* @__PURE__ */ (0, z.jsxs)("span", { children: [
													n,
													" (",
													e.count,
													"条)"
												] })]
											}, e.path);
										}),
										(F?.scalarCandidates || P.scalarCandidates).slice(0, 3).map((e) => {
											let t = E === "scalar" && D === e.path, n = e.path.split(".").pop() || e.path;
											return /* @__PURE__ */ (0, z.jsxs)("button", {
												type: "button",
												className: `xp-jump-chip ${t ? "is-active" : ""}`,
												title: e.path,
												onClick: () => ve(e.path, e.isNumeric),
												children: [t && /* @__PURE__ */ (0, z.jsx)("span", { className: "sp-diode orange" }), /* @__PURE__ */ (0, z.jsxs)("span", { children: [
													n,
													" = ",
													e.value.slice(0, 14)
												] })]
											}, e.path);
										})
									]
								}), /* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-row",
									style: {
										gap: 8,
										flexShrink: 0
									},
									children: [
										/* @__PURE__ */ (0, z.jsx)("button", {
											type: "button",
											className: "sp-flat-act",
											onClick: () => T(on(C, 4)),
											children: "展开 4 层"
										}),
										/* @__PURE__ */ (0, z.jsx)("span", { className: "sp-vsep" }),
										/* @__PURE__ */ (0, z.jsx)("button", {
											type: "button",
											className: "sp-flat-act",
											onClick: () => T(/* @__PURE__ */ new Set(["$root"])),
											children: "折叠全部"
										})
									]
								})]
							}), w ? /* @__PURE__ */ (0, z.jsx)("div", {
								className: "xp-empty",
								children: "正在加载完整 JSON 响应…"
							}) : C === null ? /* @__PURE__ */ (0, z.jsx)("pre", {
								className: "sp-xhr-raw",
								style: {
									maxHeight: "none",
									flex: 1
								},
								children: ee || "(空响应)"
							}) : /* @__PURE__ */ (0, z.jsx)("div", {
								className: "jt-container",
								children: /* @__PURE__ */ (0, z.jsx)(sn, {
									value: C,
									nodeKeyPath: "$root",
									enclosingArrayPath: rn(C) ? "$" : null,
									relFieldPath: rn(C) ? "" : null,
									depth: 0,
									expanded: ie,
									onToggleExpand: he,
									pickedPathKind: E,
									pickedJsonPath: D,
									pickedFields: k,
									onPickArray: ge,
									onToggleArrayField: _e,
									onPickScalar: ve
								})
							})] }),
							x === "fields" && /* @__PURE__ */ (0, z.jsx)("div", {
								style: {
									display: "flex",
									flexDirection: "column",
									gap: 10
								},
								children: I ? /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-row-between",
										children: [/* @__PURE__ */ (0, z.jsxs)("strong", {
											style: { fontSize: 13.5 },
											children: [
												"数组路径 ",
												/* @__PURE__ */ (0, z.jsx)("code", {
													className: "sp-mono",
													children: I.path
												}),
												"（共 ",
												I.count,
												" 条）— 勾选需要监控推送的字段"
											]
										}), k.length > 0 && /* @__PURE__ */ (0, z.jsx)("button", {
											type: "button",
											className: "sp-flat-act is-danger",
											onClick: () => A([]),
											children: "清空已选"
										})]
									}),
									/* @__PURE__ */ (0, z.jsx)("div", {
										className: "xp-field-grid",
										children: I.fields.map((e) => {
											let t = k.includes(e.key);
											return /* @__PURE__ */ (0, z.jsxs)("label", {
												className: `sp-xhr-field-chip ${t ? "is-checked" : ""}`,
												children: [/* @__PURE__ */ (0, z.jsx)("input", {
													type: "checkbox",
													checked: t,
													onChange: () => A((t) => t.includes(e.key) ? t.filter((t) => t !== e.key) : [...t, e.key])
												}), /* @__PURE__ */ (0, z.jsxs)("div", {
													style: {
														minWidth: 0,
														flex: 1
													},
													children: [/* @__PURE__ */ (0, z.jsxs)("div", {
														className: "sp-row",
														style: { gap: 5 },
														children: [/* @__PURE__ */ (0, z.jsx)("strong", {
															className: "sp-mono",
															children: e.key
														}), e.isPrimary && /* @__PURE__ */ (0, z.jsx)("span", {
															className: "sp-pill orange",
															children: "推荐"
														})]
													}), /* @__PURE__ */ (0, z.jsx)("div", {
														className: "sp-muted",
														style: {
															overflow: "hidden",
															textOverflow: "ellipsis",
															whiteSpace: "nowrap"
														},
														title: e.sample,
														children: e.sample || "(首条为空)"
													})]
												})]
											}, e.key);
										})
									}),
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-xhr-preview",
										children: [/* @__PURE__ */ (0, z.jsx)("strong", { children: "实时摘要预览（新增条目对比与推送格式）：" }), I.sampleItems.slice(0, 6).map((e, t) => {
											let n = (k.length > 0 ? k : I.fields.slice(0, 2).map((e) => e.key)).map((t) => e[t]).filter(Boolean).join(" · ");
											return /* @__PURE__ */ (0, z.jsxs)("div", { children: [
												t + 1,
												". ",
												n || "(所选字段为空)"
											] }, t);
										})]
									})
								] }) : /* @__PURE__ */ (0, z.jsxs)("div", {
									className: "xp-empty",
									children: [/* @__PURE__ */ (0, z.jsx)("p", {
										style: {
											margin: "0 0 6px",
											fontWeight: 600
										},
										children: "当前未选中数组路径"
									}), /* @__PURE__ */ (0, z.jsx)("p", {
										className: "sp-muted",
										children: "切回「预览 (JSON 树点选)」展开节点并点击「选此数组」或「监控此值」。"
									})]
								})
							}),
							x === "payload" && /* @__PURE__ */ (0, z.jsxs)("div", {
								style: {
									display: "flex",
									flexDirection: "column",
									gap: 8
								},
								children: [/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-action-box",
									children: [/* @__PURE__ */ (0, z.jsx)("strong", {
										style: { fontSize: 13 },
										children: "请求地址（含 Query 参数）"
									}), /* @__PURE__ */ (0, z.jsx)("div", {
										className: "sp-xhr-url",
										children: P.url
									})]
								}), /* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-action-box",
									children: [/* @__PURE__ */ (0, z.jsx)("strong", {
										style: { fontSize: 13 },
										children: "请求体（Request Body / GraphQL 负载）"
									}), /* @__PURE__ */ (0, z.jsx)("pre", {
										className: "sp-xhr-raw",
										style: { maxHeight: 420 },
										children: R || "(无请求体 — GET 请求或空 Body)"
									})]
								})]
							}),
							x === "headers" && /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-action-box",
								style: { gap: 6 },
								children: [
									/* @__PURE__ */ (0, z.jsx)("strong", {
										style: { fontSize: 13 },
										children: "常规信息"
									}),
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "xp-kv",
										children: [/* @__PURE__ */ (0, z.jsx)("span", { children: "请求 URL" }), /* @__PURE__ */ (0, z.jsx)("code", { children: P.url })]
									}),
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "xp-kv",
										children: [/* @__PURE__ */ (0, z.jsx)("span", { children: "请求方法" }), /* @__PURE__ */ (0, z.jsx)("code", { children: P.method })]
									}),
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "xp-kv",
										children: [/* @__PURE__ */ (0, z.jsx)("span", { children: "状态代码" }), /* @__PURE__ */ (0, z.jsx)("code", { children: P.status })]
									}),
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "xp-kv",
										children: [/* @__PURE__ */ (0, z.jsx)("span", { children: "智能匹配规则" }), /* @__PURE__ */ (0, z.jsx)("code", { children: Xt(P.url) })]
									}),
									/* @__PURE__ */ (0, z.jsx)("div", { className: "sp-divider" }),
									/* @__PURE__ */ (0, z.jsx)("strong", {
										style: { fontSize: 13 },
										children: "已录制的请求头（回放时自动携带）"
									}),
									Object.entries(P.requestHeaders || {}).length === 0 ? /* @__PURE__ */ (0, z.jsx)("span", {
										className: "sp-muted",
										children: "（使用浏览器默认 Cookie 与 Origin）"
									}) : Object.entries(P.requestHeaders || {}).map(([e, t]) => /* @__PURE__ */ (0, z.jsxs)("div", {
										className: "xp-kv",
										children: [/* @__PURE__ */ (0, z.jsx)("span", { children: e }), /* @__PURE__ */ (0, z.jsx)("code", { children: t })]
									}, e))
								]
							}),
							x === "raw" && /* @__PURE__ */ (0, z.jsx)("pre", {
								className: "sp-xhr-raw",
								style: {
									maxHeight: "none",
									flex: 1
								},
								children: be || "(空响应)"
							})
						]
					})] }) : /* @__PURE__ */ (0, z.jsxs)("div", {
						className: "xp-empty",
						children: [/* @__PURE__ */ (0, z.jsx)("p", {
							style: {
								margin: "0 0 6px",
								fontWeight: 600
							},
							children: "请在左侧点击任意一条接口"
						}), /* @__PURE__ */ (0, z.jsx)("p", {
							className: "sp-muted",
							children: "右侧将像 Chrome 控制台一样展开完整 JSON 预览树，直接点选数组与字段自动回填。"
						})]
					})
				})]
			}),
			/* @__PURE__ */ (0, z.jsxs)("footer", {
				className: "xp-footer",
				children: [/* @__PURE__ */ (0, z.jsxs)("div", {
					className: "xp-footer-summary",
					children: [
						/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "xp-footer-field",
							children: [/* @__PURE__ */ (0, z.jsx)("span", {
								className: "sp-muted",
								children: "JSON 路径"
							}), /* @__PURE__ */ (0, z.jsx)("input", {
								className: "sp-input xp-path-input",
								value: D,
								onChange: (e) => O(e.target.value),
								placeholder: "点击上方 JSON 树节点自动填入"
							})]
						}),
						E === "array" && /* @__PURE__ */ (0, z.jsx)("div", {
							className: "xp-chip-row",
							children: k.map((e) => /* @__PURE__ */ (0, z.jsxs)("span", {
								className: "sp-pill green",
								children: [/* @__PURE__ */ (0, z.jsx)("span", { children: e }), /* @__PURE__ */ (0, z.jsx)("button", {
									type: "button",
									className: "xp-chip-x",
									"aria-label": `移除字段 ${e}`,
									onClick: () => A((t) => t.filter((t) => t !== e)),
									children: "×"
								})]
							}, e))
						}),
						L && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsx)("span", { className: "sp-vsep" }), /* @__PURE__ */ (0, z.jsxs)("div", {
							className: "xp-live-preview",
							title: L,
							children: [/* @__PURE__ */ (0, z.jsx)("span", { children: "首条预览:" }), /* @__PURE__ */ (0, z.jsx)("strong", { children: L })]
						})] })
					]
				}), /* @__PURE__ */ (0, z.jsxs)("div", {
					className: "sp-row",
					style: { flexShrink: 0 },
					children: [/* @__PURE__ */ (0, z.jsx)("button", {
						type: "button",
						className: "sp-btn",
						onClick: () => window.close(),
						children: "取消"
					}), /* @__PURE__ */ (0, z.jsxs)("button", {
						type: "button",
						className: "sp-btn accent",
						disabled: !P,
						onClick: () => void ye(),
						children: [/* @__PURE__ */ (0, z.jsx)(tt, { size: 12 }), " 确认并回填到监控规则"]
					})]
				})]
			})
		]
	});
}
// extensions/web-sentinel/src/sidepanel/RuleEditor.tsx
function ln({ initialRule: e, autoOpenXhrPicker: t, targets: n, pickedElement: r, onClearPicked: i, onStartPicker: a, onSave: o, onCancel: s }) {
	let [c, u] = (0, l.useState)(e), [d, f] = (0, l.useState)((e.redactPatterns || []).join("\n")), [p, m] = (0, l.useState)(!1), [h, g] = (0, l.useState)(null), [_, v] = (0, l.useState)(!1), [y, b] = (0, l.useState)(null), [x, S] = (0, l.useState)(null), [ee, te] = (0, l.useState)(null), C = (0, l.useRef)(null), ne = (0, l.useRef)(null), w = (0, l.useRef)(null), re = (0, l.useRef)(0), ie = (0, l.useRef)(!1), T = (0, l.useRef)(0), E = (0, l.useRef)(null), ae = (0, l.useRef)(null), D = async () => {
		let e = (await chrome.tabs.query({
			active: !0,
			currentWindow: !0
		}))[0] || (await chrome.tabs.query({
			active: !0,
			lastFocusedWindow: !0
		}))[0];
		return !e?.id || !e.url || !/^https?:\/\//i.test(e.url) ? null : e;
	}, O = async (e, t = "focus") => {
		let n = ++T.current, r = await D();
		if (e.clear) {
			b(null), r?.id && chrome.tabs.sendMessage(r.id, {
				type: "SENTINEL_INSPECT_SELECTOR",
				clear: !0
			}).catch(() => {});
			return;
		}
		if (t === "hover" ? ae.current = e.key : E.current = e, !r?.id) {
			n === T.current && b({
				key: e.key,
				ok: !1,
				text: "请先切到左侧普通网页（http/https）"
			});
			return;
		}
		let i = async () => await chrome.tabs.sendMessage(r.id, {
			type: "SENTINEL_INSPECT_SELECTOR",
			mode: e.mode || "single",
			rowSelector: e.rowSelector || "",
			selector: e.selector || "",
			label: e.label || "",
			scrollIntoView: t === "focus"
		});
		try {
			try {
				let e = await chrome.tabs.sendMessage(r.id, { type: "SENTINEL_PING" }, { frameId: 0 });
				(!e?.ok || (e.version || 0) < 10) && await chrome.scripting.executeScript({
					target: {
						tabId: r.id,
						allFrames: !0
					},
					files: ["content/content.js"]
				});
			} catch {
				await chrome.scripting.executeScript({
					target: {
						tabId: r.id,
						allFrames: !0
					},
					files: ["content/content.js"]
				});
			}
			let t = await i();
			if (t ||= (await chrome.scripting.executeScript({
				target: {
					tabId: r.id,
					allFrames: !0
				},
				files: ["content/content.js"]
			}), await i()), n !== T.current) return;
			if (!t) {
				b({
					key: e.key,
					ok: !1,
					text: "未收到页面响应，请刷新左侧网页后重试"
				});
				return;
			}
			if (!t.ok || t.error) b({
				key: e.key,
				ok: !1,
				text: `选择器无效：${t.error || "请检查语法"}`
			});
			else if (!t.matchedCount) b({
				key: e.key,
				ok: !1,
				text: "当前页命中 0 项（页面已同步检查）"
			});
			else {
				let n = t.samples?.[0] ? ` · 示例：${t.samples[0]}` : "";
				b({
					key: e.key,
					ok: !0,
					text: `已高亮命中 ${t.matchedCount} 项${n}`
				});
			}
		} catch {
			n === T.current && b({
				key: e.key,
				ok: !1,
				text: "无法高亮当前页（请刷新左侧网页后重试）"
			});
		}
	}, k = (e) => {
		ae.current === e && (ae.current = null), E.current ? O(E.current, "focus") : O({
			key: e,
			clear: !0
		});
	}, A = (e) => {
		E.current?.key === e && (E.current = null), ae.current || O({
			key: e,
			clear: !0
		});
	};
	(0, l.useEffect)(() => () => {
		O({
			key: "",
			clear: !0
		});
	}, []), (0, l.useEffect)(() => {
		if (!r) return;
		let e = r.purpose;
		if (e === "watch_detail_field" || e === "watch_detail_list_row" || e === "watch_detail_list_subfield" || e === "watch_action_button" || e === "watch_action_input" || e === "watch_action_confirm") {
			let t = C.current;
			C.current = null;
			let n = "";
			u((i) => {
				let a = i.drilldownProfiles && i.drilldownProfiles.length > 0 ? [...i.drilldownProfiles] : [Ft({ name: "默认详情分型" })], o = t?.profileId ? a.findIndex((e) => e.id === t.profileId) : 0;
				o < 0 && (o = 0);
				let s = { ...a[o] };
				if (e === "watch_detail_field") {
					let e = s.fields.length + 1, t = (r.suggestedName || "").trim() || `详情字段${e}`, i = s.fields.some((e) => e.name === t) ? `${t}${e}` : t;
					s.fields = [...s.fields, Nt({
						name: i,
						selector: r.selector,
						extractType: r.suggestedExtractType || "text"
					})], n = `已添加分型「${s.name}」的详情字段「${i}」`;
				} else if (e === "watch_detail_list_row") {
					let e = (r.itemSelector || r.selector || "").trim(), i = t?.fieldId ? s.fields.findIndex((e, n) => (e.id || `idx_${n}`) === t.fieldId) : -1;
					if (i >= 0) {
						let t = s.fields[i];
						s.fields = s.fields.map((t, n) => n === i ? {
							...t,
							extractType: "list",
							selector: e,
							joiner: t.joiner || " · ",
							maxItems: t.maxItems || 30
						} : t), n = `已更新列表字段「${t.name || `字段${i + 1}`}」的行容器（命中 ${r.matchedCount} 行），请继续点选行内子项`;
					} else {
						let t = `列表组合${s.fields.length + 1}`;
						s.fields = [...s.fields, Nt({
							name: t,
							selector: e,
							extractType: "list",
							joiner: " · ",
							maxItems: 30,
							subFields: []
						})], n = `已新增列表组合字段「${t}」（命中 ${r.matchedCount} 行），请点「点选子项」勾选每行要拼接的人名/操作等`;
					}
				} else if (e === "watch_detail_list_subfield") {
					let e = t?.fieldId ? s.fields.findIndex((e, n) => (e.id || `idx_${n}`) === t.fieldId) : -1;
					if (e < 0 && (e = s.fields.findIndex((e) => e.extractType === "list")), e >= 0) {
						let t = s.fields[e], i = t.subFields || [], a = i.length + 1, o = (r.suggestedName || "").trim() || `子项${a}`, c = i.some((e) => e.name === o) ? `${o}${a}` : o, l = (r.relativeSelector || r.selector || "").trim(), u = r.suggestedExtractType === "href" ? "href" : "text";
						s.fields = s.fields.map((t, n) => n === e ? {
							...t,
							subFields: [...i, Mt({
								name: c,
								selector: l,
								extractType: u
							})]
						} : t), n = `已为「${t.name || "列表组合"}」添加行内子项「${c}」（命中 ${r.matchedCount} 项）`;
					}
				} else if (e === "watch_action_button") {
					let e = (r.suggestedName || "").trim() || "执行操作", i = t?.actionId ? s.actions.findIndex((e) => e.id === t.actionId) : -1;
					if (i >= 0) {
						let t = s.actions[i], a = [...t.steps], o = a.findIndex((e) => e.type === "click" && !e.optional);
						o >= 0 ? a[o] = {
							...a[o],
							selector: r.selector
						} : a.push(V({
							type: "click",
							selector: r.selector,
							optional: !1
						})), s.actions = s.actions.map((t, n) => n === i ? {
							...t,
							label: t.label.trim() ? t.label : e,
							steps: a
						} : t), n = `已更新动作「${t.label || e}」的主操作按钮选择器`;
					} else {
						let t = /驳回|拒绝|退回|删除|撤回|作废/.test(e), i = /驳回|拒绝|删除|打款|付款|转账|作废/.test(e), a = Pt({
							label: e,
							style: t ? "danger" : "primary",
							high_risk: i,
							steps: [V({
								type: "click",
								selector: r.selector,
								optional: !1
							})]
						});
						s.actions = [...s.actions, a], n = `已为分型「${s.name}」新建动作「${e}」`;
					}
				} else if (e === "watch_action_input") {
					let e = [...s.actions], i = t?.actionId ? e.findIndex((e) => e.id === t.actionId) : e.length - 1;
					i < 0 && (e.push(Pt({ label: "快捷操作" })), i = e.length - 1);
					let a = e[i], o = [...a.steps], c = o.findIndex((e) => e.type === "fill");
					c >= 0 ? o[c] = {
						...o[c],
						selector: r.selector,
						value_from: "user_input"
					} : o.unshift(V({
						type: "fill",
						selector: r.selector,
						value_from: "user_input",
						optional: !a.requires_input
					})), e[i] = {
						...a,
						supports_input: !0,
						input_selector: r.selector,
						input_placeholder: a.input_placeholder || r.inputPlaceholder || "",
						steps: o
					}, s.actions = e, n = r.isInputElement ? `已绑定输入框选择器到动作「${a.label || "操作"}」（已识别原生输入控件）` : `已填入选择器到动作「${a.label || "操作"}」（提示：所选节点非原生 input/textarea，请核对）`;
				} else if (e === "watch_action_confirm") {
					let e = [...s.actions], i = t?.actionId ? e.findIndex((e) => e.id === t.actionId) : e.length - 1;
					i < 0 && (e.push(Pt({ label: "确认操作" })), i = e.length - 1);
					let a = e[i], o = [...a.steps];
					o.length > 0 && o[o.length - 1].type !== "wait" && o.push(V({
						type: "wait",
						ms: 400,
						selector: void 0,
						optional: !1
					})), o.push(V({
						type: "click",
						selector: r.selector,
						optional: !0
					})), e[i] = {
						...a,
						steps: o
					}, s.actions = e, n = `已为动作「${a.label || "操作"}」追加二次确认按钮「${r.suggestedName || "确认"}」（可选弹窗步骤）`;
				}
				return a[o] = s, {
					...i,
					drilldownProfiles: a
				};
			}), n && S(n), i();
			return;
		}
		if (e && e !== "rule") return;
		u((e) => {
			let t = r.isListMode ? "list" : "dom", n = e.conditionType;
			return r.isListMode ? (e.conditionType === "any_change" || e.conditionType === "number_increased") && (n = "list_added") : r.isLikelyNumericCounter && (n = "number_increased"), {
				...e,
				urlPattern: e.urlPattern || r.pageUrl.split("#")[0],
				targetUrl: e.targetUrl || r.pageUrl,
				captureMode: t,
				selector: r.selector,
				itemSelector: r.itemSelector || r.selector,
				iframeUrlFilter: r.isIframe ? r.frameUrl : e.iframeUrlFilter,
				conditionType: n
			};
		});
		let t = r.isLikelyNumericCounter ? `识别为数字角标「${r.sampleText}」，已自动切换为「数字增大」条件` : r.isListMode ? `识别为列表（${r.matchedCount} 条）：${r.sampleItems.slice(0, 2).join(" / ")}` : `单元素预览：「${r.sampleText.slice(0, 80)}」`;
		g(t), i();
	}, [r, i]);
	let oe = async () => {
		v(!0);
		try {
			let e = await D();
			if (!e?.id) {
				g("未找到当前活动网页标签");
				return;
			}
			let t = await chrome.tabs.sendMessage(e.id, {
				type: "SENTINEL_EXTRACT_RULE",
				rule: c
			});
			if (!t?.ok || !t.snapshot) {
				g("当前页面未匹配到该选择器（请确认已切到目标页面或重新圈选）");
				return;
			}
			let n = t.snapshot;
			n.matchedCount === 0 ? g("当前页面匹配 0 项，请检查选择器或重新圈选") : n.items.length > 1 ? g(`匹配 ${n.matchedCount} 项（共 ${n.items.length} 行）：${n.items.slice(0, 2).join(" / ")}`) : g(`匹配 ${n.matchedCount} 项，内容：「${n.text.slice(0, 100)}」`);
		} catch {
			g("无法读取当前页面（请刷新目标页后重试）");
		} finally {
			v(!1);
		}
	}, j = (e, t) => {
		u((n) => ({
			...n,
			[e]: t
		}));
	}, M = (e) => {
		u((t) => ({
			...t,
			actions: e(t.actions)
		}));
	}, se = () => {
		j("fields", [...c.fields, {
			name: "",
			selector: "",
			attr: ""
		}]);
	}, ce = (e, t) => {
		let n = c.fields.map((n, r) => r === e ? {
			...n,
			...t
		} : n);
		j("fields", n);
	}, le = (e) => {
		j("fields", c.fields.filter((t, n) => n !== e));
	}, ue = async (e) => {
		e.preventDefault(), m(!0);
		try {
			let e = d.split("\n").map((e) => e.trim()).filter(Boolean), t = c.fields.filter((e) => e.name.trim()), n = (c.drilldownProfiles || []).map((e) => ({
				...e,
				name: e.name.trim() || "默认分型",
				detailUrlTemplate: (e.detailUrlTemplate || "").trim(),
				fields: (e.fields || []).filter((e) => e.name.trim() || e.selector.trim()),
				actions: (e.actions || []).filter((e) => e.label.trim() || e.steps.length > 0 || !!e.api_replay?.url?.trim())
			})), r = {
				...c,
				name: c.name.trim() || "未命名监控规则",
				redactPatterns: e,
				fields: t,
				drilldownProfiles: n
			};
			await o(r), ne.current && await chrome.runtime.sendMessage({
				type: "SENTINEL_SEED_RULE_XHR",
				ruleId: r.id,
				request: ne.current
			}).catch(() => {});
		} finally {
			m(!1);
		}
	}, N = (0, l.useCallback)((e) => {
		!e || !e.pickedAt || e.pickedAt <= re.current || e.ruleId && e.ruleId !== c.id || (re.current = e.pickedAt, u((t) => {
			let n = t.conditionType;
			return e.pathKind === "array" ? (t.conditionType === "any_change" || t.conditionType === "number_increased") && (n = "list_added") : e.pathKind === "scalar" && e.isNumericScalar && (t.conditionType === "any_change" || t.conditionType === "list_added") && (n = "number_increased"), {
				...t,
				captureMode: "xhr",
				urlPattern: t.urlPattern.trim() || (e.pageUrl ? e.pageUrl.split("#")[0] : ""),
				targetUrl: t.targetUrl.trim() || e.pageUrl || "",
				xhrUrlPattern: e.urlPattern,
				xhrMethod: e.method,
				xhrJsonPath: e.jsonPath,
				xhrItemField: e.itemField,
				conditionType: n
			};
		}), e.request?.url && (ne.current = e.request), te(`已回填 ${e.method} ${e.urlPattern.slice(0, 44)}${e.itemField ? ` · 字段：${e.itemField}` : ""}（已录制真实请求参数）`), chrome.storage.local.remove(Zt).catch(() => {}));
	}, [c.id]);
	(0, l.useEffect)(() => {
		let e = (e) => {
			e && typeof e == "object" && e.type === "SENTINEL_XHR_PICKED" && e.selection && N(e.selection);
		}, t = (e, t) => {
			t === "local" && e.ws_picked_xhr_v1?.newValue && N(e[Zt].newValue);
		};
		return chrome.runtime.onMessage.addListener(e), chrome.storage.onChanged.addListener(t), () => {
			chrome.runtime.onMessage.removeListener(e), chrome.storage.onChanged.removeListener(t);
		};
	}, [N]);
	let de = (0, l.useCallback)(async () => {
		let e = (await D())?.id || 0, t = chrome.runtime.getURL(`sidepanel/index.html?mode=xhr-picker&tabId=${encodeURIComponent(String(e))}&ruleId=${encodeURIComponent(c.id)}`);
		if (w.current !== null) try {
			await chrome.windows.update(w.current, { focused: !0 });
			return;
		} catch {
			w.current = null;
		}
		let n = await chrome.windows.create({
			url: t,
			type: "popup",
			width: 1160,
			height: 740,
			focused: !0
		});
		w.current = n?.id ?? null;
	}, [c.id]);
	return (0, l.useEffect)(() => {
		t && !ie.current && (ie.current = !0, de());
	}, [t, de]), /* @__PURE__ */ (0, z.jsxs)("form", {
		style: {
			display: "flex",
			flexDirection: "column",
			gap: 10
		},
		onSubmit: (e) => void ue(e),
		children: [
			/* @__PURE__ */ (0, z.jsxs)("div", {
				className: "sp-card",
				children: [
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-row-between",
						children: [/* @__PURE__ */ (0, z.jsx)("h2", {
							className: "sp-section-title",
							children: e.name ? "编辑规则" : "新建监控规则"
						}), /* @__PURE__ */ (0, z.jsxs)("button", {
							type: "button",
							className: "sp-btn ghost sm",
							onClick: s,
							children: [/* @__PURE__ */ (0, z.jsx)(lt, { size: 12 }), " 返回列表"]
						})]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-action-box",
						children: [
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row-between",
								children: [/* @__PURE__ */ (0, z.jsx)("strong", {
									style: { fontSize: 13 },
									children: "可视化圈选 / 接口抓包选取"
								}), /* @__PURE__ */ (0, z.jsx)("span", {
									className: "sp-mono",
									style: {
										fontSize: 11.5,
										color: "var(--faint)"
									},
									children: "DOM · LIST · XHR"
								})]
							}),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row",
								children: [/* @__PURE__ */ (0, z.jsxs)("button", {
									type: "button",
									className: "sp-btn accent sm",
									style: { flex: 1 },
									onClick: () => a(!1),
									children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 12 }), " 圈选单元素"]
								}), /* @__PURE__ */ (0, z.jsxs)("button", {
									type: "button",
									className: "sp-btn sm",
									style: { flex: 1 },
									onClick: () => a(!0),
									children: [/* @__PURE__ */ (0, z.jsx)(it, { size: 12 }), " 圈选条目列表"]
								})]
							}),
							/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-btn orange-soft sm full",
								onClick: () => void de(),
								children: [/* @__PURE__ */ (0, z.jsx)(Je, { size: 12 }), " 弹出宽屏接口抓包器（查看 JSON 树并点选字段）"]
							})
						]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-field",
						children: [/* @__PURE__ */ (0, z.jsx)("label", {
							className: "sp-label",
							children: "规则名称"
						}), /* @__PURE__ */ (0, z.jsx)("input", {
							className: "sp-input",
							value: c.name,
							onChange: (e) => j("name", e.target.value),
							placeholder: "例如：目标站点列表新增监控",
							required: !0
						})]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-field",
						children: [/* @__PURE__ */ (0, z.jsx)("label", {
							className: "sp-label",
							children: "生效页面 URL 匹配（支持 * 通配符、子串或 /正则/）"
						}), /* @__PURE__ */ (0, z.jsx)("input", {
							className: "sp-input sp-mono",
							value: c.urlPattern,
							onChange: (e) => j("urlPattern", e.target.value),
							placeholder: "例如：https://app.example.com/list*"
						})]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-field-grid",
						children: [/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-field",
							children: [/* @__PURE__ */ (0, z.jsx)("label", {
								className: "sp-label",
								children: "捕获模式"
							}), /* @__PURE__ */ (0, z.jsxs)("select", {
								className: "sp-select",
								value: c.captureMode,
								onChange: (e) => j("captureMode", e.target.value),
								children: [
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "dom",
										children: "DOM 单元素监控"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "list",
										children: "结构化列表（多行 Diff）"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "xhr",
										children: "XHR / Fetch 接口 JSON"
									})
								]
							})]
						}), /* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-field",
							children: [/* @__PURE__ */ (0, z.jsx)("label", {
								className: "sp-label",
								children: "触发条件"
							}), /* @__PURE__ */ (0, z.jsxs)("select", {
								className: "sp-select",
								value: c.conditionType,
								onChange: (e) => j("conditionType", e.target.value),
								children: [
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "list_added",
										children: "列表新增条目（列表监控推荐）"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "number_increased",
										children: "数字增大（红点角标推荐）"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "any_change",
										children: "任意内容变更"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "number_gt",
										children: "数值大于阈值"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "number_lt",
										children: "数值小于阈值"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "contains",
										children: "包含关键词"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "not_contains",
										children: "不包含关键词"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "regex",
										children: "命中正则表达式"
									})
								]
							})]
						})]
					}),
					[
						"number_gt",
						"number_lt",
						"contains",
						"not_contains",
						"regex"
					].includes(c.conditionType) && /* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-field",
						children: [/* @__PURE__ */ (0, z.jsx)("label", {
							className: "sp-label",
							children: "条件阈值 / 关键词 / 正则"
						}), /* @__PURE__ */ (0, z.jsx)("input", {
							className: "sp-input",
							value: c.conditionValue,
							onChange: (e) => j("conditionValue", e.target.value),
							placeholder: "例如：0 或 紧急|异常|提醒"
						})]
					}),
					c.captureMode === "xhr" ? /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [
						/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-action-box",
							style: { gap: 6 },
							children: [/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row-between",
								children: [/* @__PURE__ */ (0, z.jsxs)("strong", {
									style: {
										fontSize: 13,
										display: "inline-flex",
										alignItems: "center",
										gap: 5
									},
									children: [/* @__PURE__ */ (0, z.jsx)(Je, { size: 12 }), " 可视化接口与字段选择器"]
								}), /* @__PURE__ */ (0, z.jsx)("button", {
									type: "button",
									className: "sp-btn accent sm",
									onClick: () => void de(),
									children: "打开宽屏抓包窗口"
								})]
							}), ee ? /* @__PURE__ */ (0, z.jsx)("div", {
								className: "sp-inspect-hint is-ok",
								style: { marginTop: 0 },
								children: ee
							}) : /* @__PURE__ */ (0, z.jsx)("span", {
								className: "sp-muted",
								children: "点击右侧弹出独立宽屏窗口：左侧为接口流，右侧像 Chrome 控制台一样展开完整 JSON 预览树、负载和标头，直接点选数组与字段自动回填。"
							})]
						}),
						/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-field-grid",
							children: [/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "接口 URL 匹配"
								}), /* @__PURE__ */ (0, z.jsx)("input", {
									className: "sp-input sp-mono",
									value: c.xhrUrlPattern,
									onChange: (e) => j("xhrUrlPattern", e.target.value),
									placeholder: "/api/workflow/todo*"
								})]
							}), /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "请求方法"
								}), /* @__PURE__ */ (0, z.jsxs)("select", {
									className: "sp-select",
									value: c.xhrMethod,
									onChange: (e) => j("xhrMethod", e.target.value),
									children: [
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "ANY",
											children: "任意 (GET/POST)"
										}),
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "GET",
											children: "GET"
										}),
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "POST",
											children: "POST"
										})
									]
								})]
							})]
						}),
						/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-field-grid",
							children: [/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "JSON 提取路径"
								}), /* @__PURE__ */ (0, z.jsx)("input", {
									className: "sp-input sp-mono",
									value: c.xhrJsonPath,
									onChange: (e) => j("xhrJsonPath", e.target.value),
									placeholder: "例如：data.list 或 data.total"
								})]
							}), /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "数组条目摘要字段（逗号分隔）"
								}), /* @__PURE__ */ (0, z.jsx)("input", {
									className: "sp-input sp-mono",
									value: c.xhrItemField,
									onChange: (e) => j("xhrItemField", e.target.value),
									placeholder: "例如：title,applicant,amount"
								})]
							})]
						}),
						/* @__PURE__ */ (0, z.jsx)("p", {
							className: "sp-muted",
							style: { marginTop: 2 },
							children: "自动录制该接口真实请求头与 POST/GET 请求体；立即检测与后台巡检会直接回放真实接口，无需修改目标页 URL。"
						})
					] }) : /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [
						/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-field",
							children: [
								/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-row-between",
									children: [/* @__PURE__ */ (0, z.jsx)("label", {
										className: "sp-label",
										children: c.captureMode === "list" ? "列表行 CSS 选择器" : "目标元素 CSS 选择器"
									}), /* @__PURE__ */ (0, z.jsxs)("button", {
										type: "button",
										className: "sp-flat-act is-primary",
										disabled: _,
										onClick: () => void oe(),
										children: [
											/* @__PURE__ */ (0, z.jsx)($e, { size: 11 }),
											" ",
											_ ? "抓取中…" : "测试预览"
										]
									})]
								}),
								/* @__PURE__ */ (0, z.jsx)("input", {
									className: "sp-input sp-mono",
									value: c.captureMode === "list" ? c.itemSelector : c.selector,
									onMouseEnter: () => {
										let e = c.captureMode === "list" ? c.itemSelector : c.selector;
										e.trim() && O({
											key: "main",
											mode: c.captureMode === "list" ? "rows" : "single",
											selector: e,
											label: c.captureMode === "list" ? "监控列表行" : "监控元素"
										}, "hover");
									},
									onMouseLeave: () => k("main"),
									onFocus: () => void O({
										key: "main",
										mode: c.captureMode === "list" ? "rows" : "single",
										selector: c.captureMode === "list" ? c.itemSelector : c.selector,
										label: c.captureMode === "list" ? "监控列表行" : "监控元素"
									}, "focus"),
									onClick: () => void O({
										key: "main",
										mode: c.captureMode === "list" ? "rows" : "single",
										selector: c.captureMode === "list" ? c.itemSelector : c.selector,
										label: c.captureMode === "list" ? "监控列表行" : "监控元素"
									}, "focus"),
									onChange: (e) => {
										let t = e.target.value;
										c.captureMode === "list" ? j("itemSelector", t) : j("selector", t), O({
											key: "main",
											mode: c.captureMode === "list" ? "rows" : "single",
											selector: t,
											label: c.captureMode === "list" ? "监控列表行" : "监控元素"
										}, "focus");
									},
									onBlur: () => A("main"),
									placeholder: "悬停或点击此框在页面实时高亮验证"
								}),
								y?.key === "main" && /* @__PURE__ */ (0, z.jsx)("div", {
									className: `sp-inspect-hint ${y.ok ? "is-ok" : "is-err"}`,
									children: y.text
								}),
								h && /* @__PURE__ */ (0, z.jsx)("div", {
									className: "sp-banner ok",
									children: h
								})
							]
						}),
						c.iframeUrlFilter && /* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-field",
							children: [/* @__PURE__ */ (0, z.jsx)("label", {
								className: "sp-label",
								children: "iframe 子框架 URL 过滤（可选）"
							}), /* @__PURE__ */ (0, z.jsx)("input", {
								className: "sp-input sp-mono",
								value: c.iframeUrlFilter,
								onChange: (e) => j("iframeUrlFilter", e.target.value)
							})]
						}),
						/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-field",
							children: [/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row-between",
								children: [/* @__PURE__ */ (0, z.jsxs)("label", {
									className: "sp-label",
									children: [
										"结构化子字段提取（可选，供 ",
										"{{fields.xxx}}",
										" 模板）"
									]
								}), /* @__PURE__ */ (0, z.jsxs)("button", {
									type: "button",
									className: "sp-flat-act is-primary",
									onClick: se,
									children: [/* @__PURE__ */ (0, z.jsx)(ut, { size: 11 }), " 添加字段"]
								})]
							}), c.fields.map((e, t) => /* @__PURE__ */ (0, z.jsxs)("div", {
								style: {
									display: "flex",
									flexDirection: "column",
									gap: 3
								},
								children: [/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-row",
									style: { gap: 4 },
									children: [
										/* @__PURE__ */ (0, z.jsx)("input", {
											className: "sp-input",
											style: { width: "32%" },
											placeholder: "字段名",
											value: e.name,
											onChange: (e) => ce(t, { name: e.target.value })
										}),
										/* @__PURE__ */ (0, z.jsx)("input", {
											className: "sp-input sp-mono",
											style: { flex: 1 },
											placeholder: "子选择器",
											value: e.selector,
											onMouseEnter: () => {
												e.selector.trim() && O({
													key: `rf_${t}`,
													mode: c.captureMode === "list" ? "column" : "single",
													rowSelector: c.captureMode === "list" ? c.itemSelector : "",
													selector: e.selector,
													label: e.name || `字段${t + 1}`
												}, "hover");
											},
											onMouseLeave: () => k(`rf_${t}`),
											onFocus: () => void O({
												key: `rf_${t}`,
												mode: c.captureMode === "list" ? "column" : "single",
												rowSelector: c.captureMode === "list" ? c.itemSelector : "",
												selector: e.selector,
												label: e.name || `字段${t + 1}`
											}, "focus"),
											onClick: () => void O({
												key: `rf_${t}`,
												mode: c.captureMode === "list" ? "column" : "single",
												rowSelector: c.captureMode === "list" ? c.itemSelector : "",
												selector: e.selector,
												label: e.name || `字段${t + 1}`
											}, "focus"),
											onChange: (n) => {
												let r = n.target.value;
												ce(t, { selector: r }), O({
													key: `rf_${t}`,
													mode: c.captureMode === "list" ? "column" : "single",
													rowSelector: c.captureMode === "list" ? c.itemSelector : "",
													selector: r,
													label: e.name || `字段${t + 1}`
												}, "focus");
											},
											onBlur: () => A(`rf_${t}`)
										}),
										/* @__PURE__ */ (0, z.jsx)("button", {
											type: "button",
											className: "sp-btn danger sm",
											onClick: () => le(t),
											children: "删"
										})
									]
								}), y?.key === `rf_${t}` && /* @__PURE__ */ (0, z.jsx)("div", {
									className: `sp-inspect-hint ${y.ok ? "is-ok" : "is-err"}`,
									children: y.text
								})]
							}, t))]
						})
					] })
				]
			}),
			/* @__PURE__ */ (0, z.jsxs)("div", {
				className: "sp-card",
				children: [
					/* @__PURE__ */ (0, z.jsx)("h3", {
						className: "sp-section-title",
						children: "后台巡检 · 定时刷新防假死 & 防抖"
					}),
					/* @__PURE__ */ (0, z.jsxs)("label", {
						className: "sp-check",
						children: [/* @__PURE__ */ (0, z.jsx)("input", {
							type: "checkbox",
							checked: c.scheduleEnabled,
							onChange: (e) => j("scheduleEnabled", e.target.checked)
						}), /* @__PURE__ */ (0, z.jsx)("span", { children: "开启后台定时巡检（关闭目标网页也能自动检查）" })]
					}),
					c.scheduleEnabled && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-field",
						children: [/* @__PURE__ */ (0, z.jsx)("label", {
							className: "sp-label",
							children: "巡检完整目标 URL"
						}), /* @__PURE__ */ (0, z.jsx)("input", {
							className: "sp-input sp-mono",
							value: c.targetUrl,
							onChange: (e) => j("targetUrl", e.target.value),
							placeholder: "https://app.example.com/list"
						})]
					}), /* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-field-grid",
						children: [/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-field",
							children: [/* @__PURE__ */ (0, z.jsx)("label", {
								className: "sp-label",
								children: "巡检间隔（分钟）"
							}), /* @__PURE__ */ (0, z.jsx)("input", {
								type: "number",
								min: 1,
								max: 1440,
								className: "sp-input sp-mono",
								value: c.scheduleIntervalMin,
								onChange: (e) => j("scheduleIntervalMin", Math.max(1, Number(e.target.value) || 5))
							})]
						}), /* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-field",
							children: [/* @__PURE__ */ (0, z.jsx)("label", {
								className: "sp-label",
								children: "后台巡检方式"
							}), /* @__PURE__ */ (0, z.jsxs)("select", {
								className: "sp-select",
								value: c.patrolMode,
								onChange: (e) => j("patrolMode", e.target.value),
								children: [
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "auto",
										children: "自动（录制接口/活页优先 → 后台页）"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "background_tab",
										children: "后台静默标签页（SPA 推荐）"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "fetch",
										children: "免标签页 Fetch（纯接口/静态页）"
									})
								]
							})]
						})]
					})] }),
					/* @__PURE__ */ (0, z.jsx)("div", { className: "sp-divider" }),
					/* @__PURE__ */ (0, z.jsxs)("label", {
						className: "sp-check",
						children: [/* @__PURE__ */ (0, z.jsx)("input", {
							type: "checkbox",
							checked: !!c.autoRefreshEnabled,
							onChange: (e) => j("autoRefreshEnabled", e.target.checked)
						}), /* @__PURE__ */ (0, z.jsx)("span", { children: "开启定时刷新页面（防止长驻 / SPA 页面假死收不到变更）" })]
					}),
					c.autoRefreshEnabled && /* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-action-box",
						style: { gap: 6 },
						children: [/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-field-grid",
							children: [/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "自动刷新间隔（分钟）"
								}), /* @__PURE__ */ (0, z.jsx)("input", {
									type: "number",
									min: 1,
									max: 1440,
									className: "sp-input sp-mono",
									value: c.autoRefreshIntervalMin ?? 10,
									onChange: (e) => j("autoRefreshIntervalMin", Math.max(1, Number(e.target.value) || 10))
								})]
							}), /* @__PURE__ */ (0, z.jsx)("div", {
								className: "sp-field",
								style: { justifyContent: "flex-end" },
								children: /* @__PURE__ */ (0, z.jsxs)("label", {
									className: "sp-check",
									style: { marginTop: 14 },
									children: [/* @__PURE__ */ (0, z.jsx)("input", {
										type: "checkbox",
										checked: !!c.autoRefreshSkipActiveTab,
										onChange: (e) => j("autoRefreshSkipActiveTab", e.target.checked)
									}), /* @__PURE__ */ (0, z.jsx)("span", { children: "停留此页时跳过刷新" })]
								})
							})]
						}), /* @__PURE__ */ (0, z.jsx)("span", {
							className: "sp-muted",
							children: "到期静默重载匹配该规则的已打开标签页（自动跳过「重新加载站点？」未保存提示并防浏览器内存回收休眠；遵循免打扰时段）。"
						})]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-field-grid",
						children: [/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-field",
							children: [/* @__PURE__ */ (0, z.jsx)("label", {
								className: "sp-label",
								children: "防抖延迟 (ms)"
							}), /* @__PURE__ */ (0, z.jsx)("input", {
								type: "number",
								min: 300,
								className: "sp-input sp-mono",
								value: c.debounceMs,
								onChange: (e) => j("debounceMs", Math.max(300, Number(e.target.value) || 1500))
							})]
						}), /* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-field",
							children: [/* @__PURE__ */ (0, z.jsx)("label", {
								className: "sp-label",
								children: "冷却期 (秒)"
							}), /* @__PURE__ */ (0, z.jsx)("input", {
								type: "number",
								min: 0,
								className: "sp-input sp-mono",
								value: c.cooldownSec,
								onChange: (e) => j("cooldownSec", Math.max(0, Number(e.target.value) || 0))
							})]
						})]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-row",
						children: [
							/* @__PURE__ */ (0, z.jsxs)("label", {
								className: "sp-check",
								children: [/* @__PURE__ */ (0, z.jsx)("input", {
									type: "checkbox",
									checked: c.ignoreFirstSnapshot,
									onChange: (e) => j("ignoreFirstSnapshot", e.target.checked)
								}), /* @__PURE__ */ (0, z.jsx)("span", { children: "首次建基线不误报" })]
							}),
							/* @__PURE__ */ (0, z.jsxs)("label", {
								className: "sp-check",
								children: [/* @__PURE__ */ (0, z.jsx)("input", {
									type: "checkbox",
									checked: c.detectAuthExpiry,
									onChange: (e) => j("detectAuthExpiry", e.target.checked)
								}), /* @__PURE__ */ (0, z.jsx)("span", { children: "检测 SSO 过期" })]
							}),
							/* @__PURE__ */ (0, z.jsxs)("label", {
								className: "sp-check",
								children: [/* @__PURE__ */ (0, z.jsx)("input", {
									type: "checkbox",
									checked: c.respectQuietHours,
									onChange: (e) => j("respectQuietHours", e.target.checked)
								}), /* @__PURE__ */ (0, z.jsx)("span", { children: "遵守免打扰" })]
							})
						]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-field",
						children: [/* @__PURE__ */ (0, z.jsx)("label", {
							className: "sp-label",
							children: "敏感信息脱敏正则（每行一条，上报前替换为 [已脱敏]）"
						}), /* @__PURE__ */ (0, z.jsx)("textarea", {
							className: "sp-textarea",
							style: { minHeight: 46 },
							value: d,
							onChange: (e) => f(e.target.value),
							placeholder: "例如：\\b1[3-9]\\d{9}\\b"
						})]
					})
				]
			}),
			/* @__PURE__ */ (0, z.jsx)(zt, {
				profiles: c.drilldownProfiles || [],
				pickNotice: x,
				onChange: (e) => j("drilldownProfiles", e),
				onRequestPick: (e) => {
					C.current = e, S(null), a({
						listMode: e.purpose === "watch_detail_list_row",
						purpose: e.purpose,
						rowSelector: e.rowSelector
					});
				},
				onTestDrilldown: async (e) => await chrome.runtime.sendMessage({
					type: "SENTINEL_TEST_DRILLDOWN",
					rule: c,
					profileId: e
				}) || {
					ok: !1,
					error: "后台服务未返回测试结果，请重载扩展后重试"
				},
				inspect: {
					inspectHint: y,
					onInspect: (e, t) => void O(e, t),
					onLeave: k,
					onBlur: A
				}
			}),
			/* @__PURE__ */ (0, z.jsxs)("div", {
				className: "sp-card",
				children: [
					/* @__PURE__ */ (0, z.jsx)("h3", {
						className: "sp-section-title",
						children: "触发动作（多通道并行联动）"
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-action-box",
						children: [/* @__PURE__ */ (0, z.jsxs)("label", {
							className: "sp-check",
							children: [/* @__PURE__ */ (0, z.jsx)("input", {
								type: "checkbox",
								checked: c.actions.astrorderTodo.enabled,
								onChange: (e) => M((t) => ({
									...t,
									astrorderTodo: {
										...t.astrorderTodo,
										enabled: e.target.checked
									}
								}))
							}), /* @__PURE__ */ (0, z.jsx)("strong", { children: "写入星序「待我决策」个人待办" })]
						}), c.actions.astrorderTodo.enabled && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsx)("input", {
							className: "sp-input",
							value: c.actions.astrorderTodo.titleTemplate,
							onChange: (e) => M((t) => ({
								...t,
								astrorderTodo: {
									...t.astrorderTodo,
									titleTemplate: e.target.value
								}
							})),
							placeholder: "待办标题模板，如 [{{rule.name}}] {{diff.summary}}"
						}), /* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-row-between",
							children: [/* @__PURE__ */ (0, z.jsxs)("select", {
								className: "sp-select",
								style: { width: "48%" },
								value: c.actions.astrorderTodo.priority,
								onChange: (e) => M((t) => ({
									...t,
									astrorderTodo: {
										...t.astrorderTodo,
										priority: e.target.value
									}
								})),
								children: [
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "high",
										children: "高优先级（紧急）"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "medium",
										children: "中优先级"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "low",
										children: "低优先级"
									})
								]
							}), /* @__PURE__ */ (0, z.jsxs)("label", {
								className: "sp-check",
								children: [/* @__PURE__ */ (0, z.jsx)("input", {
									type: "checkbox",
									checked: c.actions.astrorderTodo.dueToday,
									onChange: (e) => M((t) => ({
										...t,
										astrorderTodo: {
											...t.astrorderTodo,
											dueToday: e.target.checked
										}
									}))
								}), /* @__PURE__ */ (0, z.jsx)("span", { children: "今日到期" })]
							})]
						})] })]
					}),
					/* @__PURE__ */ (0, z.jsx)("div", {
						className: "sp-action-box",
						children: /* @__PURE__ */ (0, z.jsxs)("label", {
							className: "sp-check",
							children: [/* @__PURE__ */ (0, z.jsx)("input", {
								type: "checkbox",
								checked: c.actions.astrorderDynamicIsland.enabled,
								onChange: (e) => M((t) => ({
									...t,
									astrorderDynamicIsland: {
										...t.astrorderDynamicIsland,
										enabled: e.target.checked
									}
								}))
							}), /* @__PURE__ */ (0, z.jsx)("strong", { children: "推送星序灵动岛实时提醒" })]
						})
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-action-box",
						children: [/* @__PURE__ */ (0, z.jsxs)("label", {
							className: "sp-check",
							children: [/* @__PURE__ */ (0, z.jsx)("input", {
								type: "checkbox",
								checked: c.actions.astrorderIM.enabled,
								onChange: (e) => M((t) => ({
									...t,
									astrorderIM: {
										...t.astrorderIM,
										enabled: e.target.checked
									}
								}))
							}), /* @__PURE__ */ (0, z.jsx)("strong", { children: "转发到微信 / 钉钉 / Telegram" })]
						}), c.actions.astrorderIM.enabled && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-row-between",
							children: [/* @__PURE__ */ (0, z.jsxs)("select", {
								className: "sp-select",
								style: { width: "58%" },
								value: c.actions.astrorderIM.channel,
								onChange: (e) => M((t) => ({
									...t,
									astrorderIM: {
										...t.astrorderIM,
										channel: e.target.value
									}
								})),
								children: [
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "",
										children: "默认在线通道"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "wechat",
										children: "微信（官方 iLink Bot）"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "dingtalk",
										children: "钉钉机器人"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "telegram",
										children: "Telegram Bot"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "all",
										children: "全部在线通道"
									})
								]
							}), /* @__PURE__ */ (0, z.jsxs)("label", {
								className: "sp-check",
								children: [/* @__PURE__ */ (0, z.jsx)("input", {
									type: "checkbox",
									checked: c.actions.astrorderIM.sendScreenshot,
									onChange: (e) => M((t) => ({
										...t,
										astrorderIM: {
											...t.astrorderIM,
											sendScreenshot: e.target.checked
										}
									}))
								}), /* @__PURE__ */ (0, z.jsx)("span", { children: "附带截图" })]
							})]
						}), /* @__PURE__ */ (0, z.jsx)("textarea", {
							className: "sp-textarea",
							style: { minHeight: 54 },
							value: c.actions.astrorderIM.messageTemplate,
							onChange: (e) => M((t) => ({
								...t,
								astrorderIM: {
									...t.astrorderIM,
									messageTemplate: e.target.value
								}
							}))
						})] })]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-action-box",
						children: [/* @__PURE__ */ (0, z.jsxs)("label", {
							className: "sp-check",
							children: [/* @__PURE__ */ (0, z.jsx)("input", {
								type: "checkbox",
								checked: c.actions.astrorderAgent.enabled,
								onChange: (e) => M((t) => ({
									...t,
									astrorderAgent: {
										...t.astrorderAgent,
										enabled: e.target.checked
									}
								}))
							}), /* @__PURE__ */ (0, z.jsx)("strong", { children: "自动触发星序 Agent / 专才 Bot 任务" })]
						}), c.actions.astrorderAgent.enabled && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "触发方式"
								}), /* @__PURE__ */ (0, z.jsxs)("select", {
									className: "sp-select",
									value: c.actions.astrorderAgent.mode,
									onChange: (e) => M((t) => ({
										...t,
										astrorderAgent: {
											...t.astrorderAgent,
											mode: e.target.value
										}
									})),
									children: [
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "existing",
											children: "发送到已有星序会话"
										}),
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "new_session",
											children: "在指定 Agent 新建会话执行"
										}),
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "bot",
											children: "派单给指定专才 Bot"
										})
									]
								})]
							}),
							c.actions.astrorderAgent.mode === "existing" && /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "目标会话"
								}), /* @__PURE__ */ (0, z.jsxs)("select", {
									className: "sp-select",
									value: c.actions.astrorderAgent.sessionKey,
									onChange: (e) => M((t) => ({
										...t,
										astrorderAgent: {
											...t.astrorderAgent,
											sessionKey: e.target.value
										}
									})),
									children: [/* @__PURE__ */ (0, z.jsx)("option", {
										value: "",
										children: "请选择星序会话（需先在「设置」同步）"
									}), (n?.sessions || []).map((e) => /* @__PURE__ */ (0, z.jsxs)("option", {
										value: e.key,
										children: [
											e.title,
											" (",
											e.agent_id,
											")"
										]
									}, e.key))]
								})]
							}),
							c.actions.astrorderAgent.mode === "new_session" && /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "目标 Agent"
								}), /* @__PURE__ */ (0, z.jsxs)("select", {
									className: "sp-select",
									value: c.actions.astrorderAgent.agentId,
									onChange: (e) => M((t) => ({
										...t,
										astrorderAgent: {
											...t.astrorderAgent,
											agentId: e.target.value
										}
									})),
									children: [/* @__PURE__ */ (0, z.jsx)("option", {
										value: "",
										children: "请选择 Agent"
									}), (n?.agents || []).map((e) => /* @__PURE__ */ (0, z.jsxs)("option", {
										value: e.id,
										children: [
											e.name,
											" (",
											e.kind || e.id,
											")"
										]
									}, e.id))]
								})]
							}),
							c.actions.astrorderAgent.mode === "bot" && /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "目标专才 Bot"
								}), /* @__PURE__ */ (0, z.jsxs)("select", {
									className: "sp-select",
									value: c.actions.astrorderAgent.bot,
									onChange: (e) => M((t) => ({
										...t,
										astrorderAgent: {
											...t.astrorderAgent,
											bot: e.target.value
										}
									})),
									children: [/* @__PURE__ */ (0, z.jsx)("option", {
										value: "",
										children: "请选择 Bot"
									}), (n?.bots || []).map((e) => /* @__PURE__ */ (0, z.jsx)("option", {
										value: e.slug || e.id,
										children: e.name
									}, e.id))]
								})]
							}),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsxs)("label", {
									className: "sp-label",
									children: [
										"Prompt 模板（支持 ",
										"{{rule.name}} {{page.url}} {{diff.summary}} {{diff.added}} {{fields.xxx}}",
										"）"
									]
								}), /* @__PURE__ */ (0, z.jsx)("textarea", {
									className: "sp-textarea",
									value: c.actions.astrorderAgent.promptTemplate,
									onChange: (e) => M((t) => ({
										...t,
										astrorderAgent: {
											...t.astrorderAgent,
											promptTemplate: e.target.value
										}
									}))
								})]
							}),
							/* @__PURE__ */ (0, z.jsxs)("label", {
								className: "sp-check",
								children: [/* @__PURE__ */ (0, z.jsx)("input", {
									type: "checkbox",
									checked: c.actions.astrorderAgent.attachScreenshot,
									onChange: (e) => M((t) => ({
										...t,
										astrorderAgent: {
											...t.astrorderAgent,
											attachScreenshot: e.target.checked
										}
									}))
								}), /* @__PURE__ */ (0, z.jsx)("span", { children: "同时将当前网页画面作为图片附件传给 Agent" })]
							})
						] })]
					}),
					/* @__PURE__ */ (0, z.jsx)("div", {
						className: "sp-action-box",
						children: /* @__PURE__ */ (0, z.jsxs)("label", {
							className: "sp-check",
							children: [/* @__PURE__ */ (0, z.jsx)("input", {
								type: "checkbox",
								checked: c.actions.browserNotification.enabled,
								onChange: (e) => M((t) => ({
									...t,
									browserNotification: { enabled: e.target.checked }
								}))
							}), /* @__PURE__ */ (0, z.jsx)("strong", { children: "浏览器原生系统通知（点击直达目标标签页）" })]
						})
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-action-box",
						children: [/* @__PURE__ */ (0, z.jsxs)("label", {
							className: "sp-check",
							children: [/* @__PURE__ */ (0, z.jsx)("input", {
								type: "checkbox",
								checked: c.actions.webhook.enabled,
								onChange: (e) => M((t) => ({
									...t,
									webhook: {
										...t.webhook,
										enabled: e.target.checked
									}
								}))
							}), /* @__PURE__ */ (0, z.jsx)("strong", { children: "自定义 HTTP Webhook（对接飞书/企微/自建服务）" })]
						}), c.actions.webhook.enabled && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsx)("input", {
							className: "sp-input sp-mono",
							value: c.actions.webhook.url,
							onChange: (e) => M((t) => ({
								...t,
								webhook: {
									...t.webhook,
									url: e.target.value
								}
							})),
							placeholder: "https://hooks.example.com/..."
						}), /* @__PURE__ */ (0, z.jsx)("textarea", {
							className: "sp-textarea",
							style: { minHeight: 54 },
							value: c.actions.webhook.bodyTemplate,
							onChange: (e) => M((t) => ({
								...t,
								webhook: {
									...t.webhook,
									bodyTemplate: e.target.value
								}
							}))
						})] })]
					})
				]
			}),
			/* @__PURE__ */ (0, z.jsxs)("div", {
				className: "sp-row",
				children: [/* @__PURE__ */ (0, z.jsx)("button", {
					type: "submit",
					className: "sp-btn accent",
					style: { flex: 1 },
					disabled: p,
					children: p ? "保存中…" : "保存监控规则"
				}), /* @__PURE__ */ (0, z.jsx)("button", {
					type: "button",
					className: "sp-btn",
					onClick: s,
					children: "取消"
				})]
			})
		]
	});
}
// extensions/web-sentinel/src/sidepanel/ScrapePanel.tsx
function un(e, t, n) {
	let r = new Blob([e], { type: n }), i = URL.createObjectURL(r), a = document.createElement("a");
	a.href = i, a.download = t, a.click(), URL.revokeObjectURL(i);
}
async function dn() {
	let e = (await chrome.tabs.query({
		active: !0,
		currentWindow: !0
	}))[0] || (await chrome.tabs.query({
		active: !0,
		lastFocusedWindow: !0
	}))[0];
	return !e?.id || !e.url || !/^https?:\/\//i.test(e.url) ? null : e;
}
async function fn(e) {
	try {
		let t = await chrome.tabs.sendMessage(e, { type: "SENTINEL_PING" }, { frameId: 0 });
		if (t?.ok && (t.version || 0) >= 15) return;
	} catch {}
	await chrome.scripting.executeScript({
		target: {
			tabId: e,
			allFrames: !0
		},
		files: ["content/content.js"]
	});
}
function pn({ settings: e, targets: t, defaultSessionKey: n, defaultBot: r, pickedElement: i, onClearPicked: a, onStartPicker: o, onFlash: s }) {
	let [c, u] = (0, l.useState)([]), [d, f] = (0, l.useState)(null), [p, m] = (0, l.useState)(null), [h, g] = (0, l.useState)(null), [_, v] = (0, l.useState)(null), [y, te] = (0, l.useState)(!1), [C, ne] = (0, l.useState)(""), [w, re] = (0, l.useState)(!1), [ie, T] = (0, l.useState)(!1), [E, ae] = (0, l.useState)(null), [D, O] = (0, l.useState)([]), [k, A] = (0, l.useState)(!1), [oe, j] = (0, l.useState)(!1), [M, se] = (0, l.useState)(!1), [ce, le] = (0, l.useState)({}), ue = (0, l.useRef)(null), [N, de] = (0, l.useState)(null), P = (0, l.useRef)(0), fe = (0, l.useRef)(null), pe = (0, l.useRef)(null), me = async () => {
		P.current += 1, de(null);
		let e = await dn();
		e?.id && chrome.tabs.sendMessage(e.id, {
			type: "SENTINEL_INSPECT_SELECTOR",
			clear: !0
		}).catch(() => {});
	}, F = async (e, t = "focus") => {
		t === "hover" ? pe.current = e.key : fe.current = e;
		let n = ++P.current, r = await dn();
		if (!r?.id) {
			n === P.current && de({
				key: e.key,
				ok: !1,
				matchedCount: 0,
				rowCount: 0,
				samples: [],
				error: "请先切到左侧普通网页（http/https）"
			});
			return;
		}
		let i = async () => await chrome.tabs.sendMessage(r.id, {
			type: "SENTINEL_INSPECT_SELECTOR",
			mode: e.mode,
			rowSelector: e.rowSelector || "",
			selector: e.selector,
			label: e.label || "",
			extractType: e.extractType || "text",
			scrollIntoView: t === "focus"
		});
		try {
			await fn(r.id);
			let t = await i();
			if (t ||= (await chrome.scripting.executeScript({
				target: {
					tabId: r.id,
					allFrames: !0
				},
				files: ["content/content.js"]
			}), await i()), n !== P.current) return;
			de(t ? {
				key: e.key,
				ok: !!t.ok,
				matchedCount: t.matchedCount || 0,
				rowCount: t.rowCount || 0,
				samples: t.samples || [],
				error: t.error
			} : {
				key: e.key,
				ok: !1,
				matchedCount: 0,
				rowCount: 0,
				samples: [],
				error: "未收到页面响应，请刷新左侧网页后重试"
			});
		} catch {
			n === P.current && de({
				key: e.key,
				ok: !1,
				matchedCount: 0,
				rowCount: 0,
				samples: [],
				error: "无法注入页面脚本，请刷新左侧网页后重试"
			});
		}
	}, I = (e) => {
		pe.current === e && (pe.current = null), fe.current ? F(fe.current, "focus") : me();
	}, L = (e) => {
		fe.current?.key === e && (fe.current = null), pe.current || me();
	};
	(0, l.useEffect)(() => () => {
		me();
	}, []);
	let he = (e) => {
		if (!N || N.key !== e) return null;
		if (!N.ok || N.error) return /* @__PURE__ */ (0, z.jsxs)("div", {
			className: "sp-inspect-hint is-err",
			children: ["⚠ 选择器无效：", N.error || "请检查语法"]
		});
		if (N.matchedCount === 0) return /* @__PURE__ */ (0, z.jsx)("div", {
			className: "sp-inspect-hint is-err",
			children: "⚠ 当前页命中 0 项（页面已同步检查，请重新点选或调整选择器）"
		});
		let t = N.rowCount > 0 && N.rowCount !== N.matchedCount ? `${N.matchedCount}/${N.rowCount}` : `${N.matchedCount}`, n = N.samples[0] ? ` · 示例：${N.samples[0]}` : "";
		return /* @__PURE__ */ (0, z.jsxs)("div", {
			className: "sp-inspect-hint is-ok",
			children: [
				"✓ 页面已高亮命中 ",
				t,
				" 项",
				n
			]
		});
	}, ge = () => r ? {
		agentMode: "bot",
		sessionKey: n,
		bot: r
	} : {
		agentMode: "existing",
		sessionKey: n,
		bot: ""
	};
	(0, l.useEffect)(() => {
		(async () => {
			let [e, t, n, r] = await Promise.all([
				Oe(),
				Me(),
				Pe(),
				Ie()
			]);
			u(e), m(t), g(n), v(r);
		})();
		let e = (e, t) => {
			t === "local" && (e.ws_scrape_tasks_v1 && u(e.ws_scrape_tasks_v1.newValue || []), e.ws_scrape_progress_v1 && m(e.ws_scrape_progress_v1.newValue || null), e.ws_scrape_last_result_v1 && Pe().then(g), e.ws_scrape_checkpoint_meta_v1 && Ie().then(v));
		};
		return chrome.storage.onChanged.addListener(e), () => chrome.storage.onChanged.removeListener(e);
	}, []), (0, l.useEffect)(() => {
		if (!i) return;
		let e = i.purpose;
		if (e !== "scrape_row" && e !== "scrape_field" && e !== "scrape_next" && e !== "scrape_detail_field" && e !== "scrape_detail_click" && e !== "scrape_detail_close" && e !== "scrape_detail_table" && e !== "scrape_detail_step" && e !== "scrape_pre_target") return;
		let t = ue.current;
		(e === "scrape_pre_target" || e === "scrape_detail_step") && (ue.current = null), f((n) => {
			let r = n || xt({
				name: `${i.pageTitle.slice(0, 18)} 采集`,
				urlPattern: i.pageUrl.split("#")[0],
				...ge()
			});
			if (e === "scrape_pre_target") {
				let e = r.preSteps || [], n = t?.scope === "pre" ? t.stepId : "", a = i.isInputElement ? "fill" : "click", o = (i.suggestedName || i.sampleText || "").slice(0, 18) || (i.isInputElement ? "填入条件" : "点击控件");
				return n && e.some((e) => e.id === n) ? {
					...r,
					preSteps: e.map((e) => e.id === n ? {
						...e,
						selector: i.selector,
						type: e.type === "wait" ? a : e.type,
						label: e.label && e.label !== "页面操作" ? e.label : o,
						matchText: e.type === "click_text" && !e.matchText && i.sampleText ? i.sampleText.slice(0, 24) : e.matchText
					} : e)
				} : {
					...r,
					preSteps: [...e, yt({
						type: a,
						label: o,
						selector: i.selector,
						ms: a === "fill" ? 250 : 600
					})]
				};
			}
			if (e === "scrape_row") {
				let e = r.fields.length === 0 && i.detectedFields && i.detectedFields.length > 0 ? i.detectedFields.map((e) => _t(e)) : r.fields;
				return {
					...r,
					mode: "list",
					urlPattern: r.urlPattern || i.pageUrl.split("#")[0],
					itemSelector: i.itemSelector || i.selector,
					fields: e
				};
			}
			if (e === "scrape_field") {
				let e = r.fields.length + 1, t = i.suggestedName || `字段${e}`, n = _t({
					name: r.fields.some((e) => e.name === t) ? `${t}${e}` : t,
					selector: r.mode === "list" ? i.relativeSelector ?? i.selector : i.selector,
					extractType: i.suggestedExtractType || "text"
				});
				return {
					...r,
					urlPattern: r.urlPattern || i.pageUrl.split("#")[0],
					fields: [...r.fields, n]
				};
			}
			if (e === "scrape_next") return {
				...r,
				paginationMode: "click_next",
				nextPageSelector: i.selector
			};
			if (e === "scrape_detail_field") {
				let e = r.fields.find((e) => e.extractType === "href")?.name || r.fields.find((e) => /链接|url|href/i.test(e.name))?.name || "", t = r.detailEnrich || {
					enabled: !0,
					linkColumn: e,
					mode: e ? "tab" : "click_row",
					autoExtractBody: !0,
					maxDetails: 20,
					delayMs: 650,
					fields: []
				}, n = (t.fields?.length || 0) + 1, a = i.suggestedName || `详情字段${n}`, o = _t({
					name: t.fields.some((e) => e.name === a) ? `${a}${n}` : a,
					selector: i.selector,
					extractType: i.suggestedExtractType || "text"
				});
				return {
					...r,
					detailEnrich: {
						...t,
						enabled: !0,
						fields: [...t.fields, o]
					}
				};
			}
			if (e === "scrape_detail_click") {
				let e = r.detailEnrich || {
					enabled: !0,
					linkColumn: "",
					mode: "click_row",
					autoExtractBody: !0,
					maxDetails: 20,
					delayMs: 700,
					fields: []
				}, t = (i.sampleText || "").trim(), n = t.length >= 2 && t.length <= 12 && !/\s/.test(t) ? t : e.clickTargetText || "";
				return {
					...r,
					detailEnrich: {
						...e,
						enabled: !0,
						mode: "click_row",
						clickTargetSelector: i.relativeSelector ?? i.selector,
						clickTargetText: n
					}
				};
			}
			if (e === "scrape_detail_close") {
				let e = r.detailEnrich || {
					enabled: !0,
					linkColumn: "",
					mode: "click_row",
					autoExtractBody: !1,
					maxDetails: 20,
					delayMs: 700,
					fields: []
				};
				return {
					...r,
					detailEnrich: {
						...e,
						enabled: !0,
						closeModalSelector: i.selector
					}
				};
			}
			if (e === "scrape_detail_table") {
				let e = r.detailEnrich || {
					enabled: !0,
					linkColumn: "",
					mode: "click_row",
					autoExtractBody: !1,
					maxDetails: 20,
					delayMs: 700,
					fields: []
				}, t = e.detailTable || {
					enabled: !0,
					tableSelector: "",
					expandRows: !0,
					columnPrefix: "",
					maxRows: 200,
					scrollToLoad: !0
				};
				return {
					...r,
					detailEnrich: {
						...e,
						enabled: !0,
						autoExtractBody: !1,
						detailTable: {
							...t,
							enabled: !0,
							tableSelector: i.selector
						}
					}
				};
			}
			if (e === "scrape_detail_step") {
				let e = r.detailEnrich || {
					enabled: !0,
					linkColumn: "",
					mode: "click_row",
					autoExtractBody: !1,
					maxDetails: 20,
					delayMs: 700,
					fields: []
				}, n = e.drawerPreSteps || [], a = t?.scope === "drawer" ? t.stepId : "", o = (i.sampleText || i.suggestedName || "抽屉内点击").slice(0, 18), s = a && n.some((e) => e.id === a) ? n.map((e) => e.id === a ? {
					...e,
					selector: i.selector,
					matchText: e.type === "click_text" && !e.matchText && i.sampleText ? i.sampleText.slice(0, 24) : e.matchText,
					label: e.label && e.label !== "页面操作" ? e.label : o
				} : e) : [...n, yt({
					type: "click",
					label: o,
					selector: i.selector,
					ms: 500
				})];
				return {
					...r,
					detailEnrich: {
						...e,
						enabled: !0,
						drawerPreSteps: s
					}
				};
			}
			return r;
		}), a();
	}, [
		i,
		n,
		r,
		a
	]);
	let _e = async () => {
		let e = await dn();
		if (!e?.id) return s("err", "请先切到需要分析的普通网页（http/https）"), null;
		await fn(e.id);
		let t = await chrome.tabs.sendMessage(e.id, { type: "SENTINEL_SNIFF_PAGE" });
		return !t?.ok || !t.sniff ? (s("err", t?.error || "嗅探当前页面失败，请刷新网页后重试"), null) : (ae(t.sniff), O(t.sniff.recordedApis || []), {
			tab: e,
			sniff: t.sniff
		});
	}, ve = async () => {
		re(!0);
		try {
			let e = await _e();
			if (!e) return;
			let { sniff: t } = e;
			s("ok", `嗅探完成：发现 ${t.candidates.length} 个数据区、${t.nextPageCandidates.length} 个翻页按钮、${t.recordedApis.length} 个 JSON 接口`);
		} catch (e) {
			s("err", `嗅探失败：${e instanceof Error ? e.message : String(e)}`);
		} finally {
			re(!1);
		}
	}, ye = async () => {
		let t = C.trim() || "抓取当前页面所有商品或表格列表数据，含标题、价格、链接并自动翻页";
		re(!0);
		try {
			let n = await _e();
			if (!n) return;
			let { tab: r, sniff: i } = n, a = await x(e, {
				goal: t,
				mode: "scrape",
				sniff: i
			}), o = a.detail_enrich, c = o?.enabled ? {
				enabled: !0,
				mode: o.mode || (o.link_column ? "tab" : "click_row"),
				linkColumn: o.link_column || "",
				clickTargetSelector: o.click_target_selector || "",
				clickTargetText: o.click_target_text || "",
				autoExtractBody: o.auto_extract_body !== !1 && !o.detail_table?.enabled,
				maxDetails: o.max_details || 20,
				delayMs: o.delay_ms || 650,
				...o.detail_table?.enabled ? { detailTable: {
					enabled: !0,
					tableSelector: o.detail_table.table_selector || "",
					expandRows: o.detail_table.expand_rows !== !1,
					columnPrefix: o.detail_table.column_prefix || "",
					maxRows: o.detail_table.max_rows || 200,
					scrollToLoad: !0
				} } : {},
				fields: (o.fields || []).map((e) => _t({
					name: e.name,
					selector: e.selector,
					extractType: e.extract_type || "text"
				}))
			} : void 0, l = xt({
				name: a.task_name || a.name || `${i.pageTitle.slice(0, 16)} 采集`,
				urlPattern: i.pageUrl.split("#")[0],
				targetUrl: i.pageUrl.split("#")[0],
				mode: a.mode === "single" ? "single" : "list",
				itemSelector: a.item_selector,
				fields: (a.fields || []).map((e) => _t({
					name: e.name,
					selector: e.selector,
					extractType: e.extract_type || "text"
				})),
				paginationMode: a.pagination_mode || "click_next",
				nextPageSelector: a.next_page_selector || "",
				maxPages: a.max_pages || 5,
				preScrollPage: a.pre_scroll_page ?? i.candidates[0]?.kind === "ecommerce_grid",
				deliverFormat: a.deliver_format || "markdown",
				detailEnrich: c,
				...ge()
			});
			a.prompt_template?.trim() && (l.promptTemplate = a.prompt_template), f(l), r.id !== void 0 && l.itemSelector && chrome.tabs.sendMessage(r.id, {
				type: "SENTINEL_PREVIEW_HIGHLIGHT",
				itemSelector: l.itemSelector,
				nextSelector: l.nextPageSelector,
				message: `✨ AI 已配好「${l.name}」并高亮预览，确认无误直接点开始采集！`
			}).catch(() => {}), s("ok", `${a.used_llm ? "✨ AI 副驾驶" : "⚡ 智能嗅探"}已配好：${a.explanation}`);
		} catch (e) {
			s("err", `AI 配置失败：${e instanceof Error ? e.message : String(e)}`);
		} finally {
			re(!1);
		}
	}, R = async () => {
		let t = C.trim() || "嗅探并采集当前网页的列表及详情数据，整理为结构化 Markdown 表格与 CSV 文件", n = r || "web-sentinel";
		T(!0);
		try {
			let r = await _e();
			if (!r) return;
			let { tab: i, sniff: a } = r, o = a.candidates.slice(0, 3).map((e, t) => `  ${t + 1}. ${e.label}（selector: \`${e.itemSelector}\`，命中 ${e.matchedCount} 条，含链接=${e.hasRealLinks ? "是" : "否"}，字段：${e.fields.map((e) => e.name).join("、")}）`).join("\n"), c = [
				"请协助我通过「网页哨兵」远程完成以下网页采集与整理任务：",
				`- **用户目标**：${t}`,
				`- **当前页面**：${a.pageTitle} (${a.pageUrl})`,
				`- **浏览器 Tab ID**：${i.id}`,
				o ? `- **页面嗅探候选区**：\n${o}` : "- **页面嗅探候选区**：尚未命中明显列表，请先调用 `sniff_tab` 查看详情",
				"",
				`请直接调用 \`astrorder-agent ext call web-sentinel remote_scrape\`（优先传 \`tab_id: ${i.id}\` 与我的目标）执行采集；如需抓详情请在 goal 中保留「详情/下钻」关键词；完成后整理为清晰 Markdown 表格并把完整数据文件保存到当前工作区。`
			].join("\n"), l = (await b(e, {
				rule_name: `哨兵专才派单 · ${a.pageTitle.slice(0, 20)}`,
				source: "bot_dispatch",
				page_url: a.pageUrl,
				page_title: a.pageTitle,
				raw_text: t,
				timestamp: (/* @__PURE__ */ new Date()).toISOString(),
				actions: { agent: {
					enabled: !0,
					mode: "bot",
					bot: n,
					session_title: `[哨兵采集] ${t.slice(0, 24)}`,
					prompt_template: c
				} }
			})).event?.actions?.find((e) => e.kind === "agent");
			l && l.status === "error" ? s("err", `派单失败：${l.error || "未知错误"}`) : s("ok", "🤖 已派单给「网页哨兵专才」Bot（任务会话已创建，可在星序 Bot 工作室查看记录）");
		} catch (e) {
			s("err", `派单给哨兵 Bot 失败：${e instanceof Error ? e.message : String(e)}`);
		} finally {
			T(!1);
		}
	}, be = async (e) => {
		if (!E) return;
		let t = E.candidates[e];
		if (!t) return;
		let n = E.nextPageCandidates[0], r = xt({
			name: `${E.pageTitle.slice(0, 16)} · ${t.kind === "ecommerce_grid" ? "商品采集" : "列表采集"}`,
			urlPattern: E.pageUrl.split("#")[0],
			targetUrl: E.pageUrl.split("#")[0],
			mode: "list",
			itemSelector: t.itemSelector,
			fields: t.fields.map((e) => _t({
				name: e.name,
				selector: e.selector,
				extractType: e.extractType
			})),
			paginationMode: n ? "click_next" : "scroll_load",
			nextPageSelector: n?.selector || "",
			preScrollPage: t.kind === "ecommerce_grid",
			...ge()
		});
		f(r);
		let i = await dn();
		i?.id && chrome.tabs.sendMessage(i.id, {
			type: "SENTINEL_PREVIEW_HIGHLIGHT",
			itemSelector: r.itemSelector,
			nextSelector: r.nextPageSelector
		}).catch(() => {});
	}, xe = async () => {
		let e = await dn();
		if (!e?.id) s("err", "请先切到目标网页");
		else try {
			await fn(e.id);
			let t = (await chrome.tabs.sendMessage(e.id, { type: "SENTINEL_GET_RECORDED_APIS" }))?.apis || [];
			O(t), s(t.length > 0 ? "ok" : "info", t.length > 0 ? `已捕获 ${t.length} 个列表 JSON 接口，点击任一接口即可 100× 直采` : "暂未录到列表 JSON 接口：请在左侧网页点击一次「下一页」或刷新列表后再点此刷新");
		} catch {
			s("err", "读取页面录制接口失败");
		}
	}, Se = (e) => {
		let t = e.arrayPaths[0], n = Ut(e.url, e.method, e.requestBody), r = (t?.sampleKeys || []).slice(0, 12).map((e) => ({
			name: e,
			jsonPath: e
		})), i = {
			enabled: !0,
			urlTemplate: e.url,
			method: e.method === "POST" ? "POST" : "GET",
			headers: e.requestHeaders || {},
			bodyTemplate: e.requestBody || "",
			pageParamLocation: n?.location || "query",
			pageParamName: n?.name || "page",
			startPage: n && n.currentValue <= 1 ? n.currentValue : 1,
			pageStep: n?.step || 1,
			arrayPath: t?.path || "$",
			fieldMap: r
		};
		f((e) => {
			let n = e || xt({
				name: `API 直采 · ${t?.path || "列表"}`,
				...ge()
			});
			return {
				...n,
				mode: "list",
				paginationMode: "api_replay",
				waitMs: 300,
				maxPages: Math.max(n.maxPages, 20),
				apiReplay: i
			};
		}), s("ok", `已绑定接口（数组路径：${i.arrayPath}，翻页参数：${i.pageParamName}）`);
	}, Ce = async (e) => {
		let t = Tt.find((t) => t.id === e);
		if (!t) return;
		let i = await dn(), a = i?.url || "", o = i?.title || "", s = t.build(a, o, n);
		r && !n && (s.agentMode = "bot", s.bot = r), f(s);
	}, we = async (e) => {
		let t = await dn(), n = t?.url || "", r = t?.title ? `${t.title.slice(0, 18)} 采集` : "网页结构化采集";
		f(xt({
			name: r,
			urlPattern: n.split("#")[0],
			targetUrl: n.split("#")[0],
			mode: e,
			paginationMode: e === "list" ? "click_next" : "none",
			...ge()
		}));
	}, Te = async (e) => {
		let t = (e.targetUrl || "").trim() || St(e), n = {
			...e,
			name: e.name.trim() || "未命名采集任务",
			targetUrl: t,
			urlPattern: e.urlPattern.trim() || t,
			fields: e.fields.filter((e) => e.name.trim())
		}, r = await Ae(n);
		return u(r), s("ok", `已保存采集方案「${n.name}」`), n;
	}, Ee = async (e) => {
		let t = Ct(e, c.map((e) => e.name)), n = await Ae(t);
		u(n), s("ok", `已复制采集方案「${t.name}」`);
	}, De = async (e) => {
		let t = wt(e, Be(e));
		try {
			await navigator.clipboard.writeText(t), s("ok", "已复制 Agent / 定时任务提示词（粘贴到星序定时任务后修改入参列表即可每天自动跑）");
		} catch {
			s("err", "复制失败，请检查浏览器剪贴板权限");
		}
	}, ke = async () => {
		let e = await dn();
		if (!e?.url) {
			s("err", "请先切到目标网页（http/https）");
			return;
		}
		let t = e.url.split("#")[0];
		f((e) => e && {
			...e,
			targetUrl: t,
			urlPattern: e.paginationMode === "all_matching_tabs" && e.urlPattern || t
		}), s("ok", `已绑定目标网页：${t}`);
	}, Re = (e, t) => {
		let n = ce[e.id];
		return n && Object.prototype.hasOwnProperty.call(n, t.key) ? n[t.key] : t.defaultValue ?? "";
	}, ze = (e, t, n) => {
		le((r) => ({
			...r,
			[e]: {
				...r[e] || {},
				[t]: n
			}
		}));
	}, Be = (e) => bt(e, ce[e.id]), Ve = async (e) => {
		if (!e.preSteps || e.preSteps.length === 0) {
			s("info", "尚未配置采集前置操作步骤");
			return;
		}
		let t = await dn();
		if (!t?.id) s("err", "请先切到左侧目标网页（http/https）");
		else {
			se(!0);
			try {
				let n = Be(e), r = await chrome.runtime.sendMessage({
					type: "SENTINEL_RUN_PRE_STEPS_ON_TAB",
					tabId: t.id,
					steps: e.preSteps,
					params: n
				});
				if (r?.ok) {
					let e = r.reloadedCount ? `（自动等待页面刷新 ${r.reloadedCount} 次）` : "";
					s("ok", `前置操作试跑成功（执行 ${r.executedCount || 0} 步${e}）：${(r.logs || []).slice(-2).join(" · ") || "已完成"}`);
				} else s("err", `前置操作失败：${r?.error || "未收到页面响应"}`);
			} catch (e) {
				s("err", `试跑失败：${e instanceof Error ? e.message : String(e)}`);
			} finally {
				se(!1);
			}
		}
	}, He = (e) => {
		let t = (e.inputParams || []).filter((e) => (e.key || "").trim());
		return t.length === 0 ? null : /* @__PURE__ */ (0, z.jsxs)("div", {
			className: "sp-runtime-params",
			children: [/* @__PURE__ */ (0, z.jsxs)("div", {
				className: "sp-row-between",
				children: [/* @__PURE__ */ (0, z.jsx)("span", {
					style: {
						fontSize: 11.5,
						fontWeight: 700,
						color: "var(--text)"
					},
					children: "本次运行入参"
				}), /* @__PURE__ */ (0, z.jsx)("span", {
					className: "sp-muted",
					style: { fontSize: 11 },
					children: "直接修改即可重跑"
				})]
			}), t.map((t) => {
				let n = Re(e, t), r = (t.options || []).map((e) => e.trim()).filter(Boolean);
				return /* @__PURE__ */ (0, z.jsxs)("div", {
					className: "sp-runtime-param-row",
					children: [/* @__PURE__ */ (0, z.jsx)("span", {
						className: "sp-runtime-param-label",
						title: `${t.label || t.key} ({{${t.key}}})`,
						children: t.label || t.key
					}), r.length > 0 ? /* @__PURE__ */ (0, z.jsxs)("select", {
						className: "sp-select",
						style: {
							minBlockSize: 28,
							padding: "3px 7px",
							fontSize: 12
						},
						value: n,
						onChange: (n) => ze(e.id, t.key, n.target.value),
						children: [
							!r.includes(n) && n && /* @__PURE__ */ (0, z.jsx)("option", {
								value: n,
								children: n
							}),
							!n && /* @__PURE__ */ (0, z.jsx)("option", {
								value: "",
								children: "（不指定）"
							}),
							r.map((e) => /* @__PURE__ */ (0, z.jsx)("option", {
								value: e,
								children: e
							}, e))
						]
					}) : /* @__PURE__ */ (0, z.jsx)("input", {
						className: "sp-input",
						style: {
							minBlockSize: 28,
							padding: "3px 7px",
							fontSize: 12
						},
						value: n,
						onChange: (n) => ze(e.id, t.key, n.target.value),
						placeholder: t.placeholder || `输入 ${t.label || t.key}…`
					})]
				}, t.id);
			})]
		});
	}, Ue = async (e, t) => {
		if (e.paginationMode === "api_replay") {
			if (!e.apiReplay?.urlTemplate?.trim()) {
				s("err", "请先选择已录制的 JSON 接口或填写接口 URL");
				return;
			}
		} else if (e.mode === "list" && !e.itemSelector.trim()) {
			s("err", "请先用「AI 一句话配好」或点击「📋 圈选行或商品卡」锁定目标");
			return;
		}
		if (e.mode === "single" && e.fields.length === 0) {
			s("err", "请至少点选一个要捕获的页面字段");
			return;
		}
		if (e.paginationMode === "click_next" && !e.nextPageSelector.trim()) {
			s("err", "已启用点击翻页，请先点选「下一页」按钮，或切换为「不翻页 / 滚动加载」");
			return;
		}
		let n = Be(e), r = await Te(e);
		d && d.id === r.id && f(r), await chrome.runtime.sendMessage({
			type: "SENTINEL_START_SCRAPE",
			task: r,
			autoDeliver: t,
			runtimeParams: n
		}), s("info", t ? "已启动自动采集，完成后自动投递给 Agent…" : "已启动自动采集…");
	}, We = async (e) => {
		let t = await chrome.runtime.sendMessage({
			type: "SENTINEL_RESUME_SCRAPE",
			autoDeliver: e
		});
		t?.ok ? s("ok", "已从断点恢复继续采集…") : s("err", t?.error || "断点续采失败");
	}, Ge = async () => {
		await chrome.runtime.sendMessage({ type: "SENTINEL_STOP_SCRAPE" }), s("info", "正在暂停采集并保存断点（已抓数据安全保留）…");
	}, Ke = async () => {
		if (!h || h.rows.length === 0) {
			s("err", "暂无采集结果可投递");
			return;
		}
		let e = d || c.find((e) => e.id === h.taskId) || xt({
			name: h.taskName,
			...ge()
		});
		te(!0);
		try {
			let t = await chrome.runtime.sendMessage({
				type: "SENTINEL_DELIVER_SCRAPE",
				task: e,
				result: h
			});
			t?.ok ? s("ok", `投递成功：${t.detail}`) : s("err", `投递失败：${t?.detail || "未知错误"}`);
		} finally {
			te(!1);
		}
	}, Je = async () => {
		if (h && h.rows.length !== 0) {
			A(!0);
			try {
				let t = await S(e, {
					columns: h.columns,
					rows: h.rows
				}), n = Array.from(/* @__PURE__ */ new Set([...h.columns, ...t.added_columns || []])), r = {
					...h,
					columns: n,
					rows: t.rows
				};
				await Fe(r), g(r), s("ok", `✨ ${t.summary || `AI 已自动拆分 ${t.added_columns?.length || 0} 列规范字段`}`);
			} catch (e) {
				s("err", `AI 清洗拆列失败：${e instanceof Error ? e.message : String(e)}`);
			} finally {
				A(!1);
			}
		}
	}, et = async () => {
		if (h && h.rows.length !== 0) {
			j(!0);
			try {
				let t = await ee(e, {
					sourceRule: h.taskName,
					pageUrl: h.pageUrl,
					rows: h.rows.slice(0, 300)
				}), n = t.alerts && t.alerts.length > 0 ? `，其中触发 ${t.alerts.length} 条史低/降价提醒！` : "（可在星序「网页哨兵 → 价格与趋势」查看走势图）";
				s("ok", `📈 已录入 ${t.ingested} 项价格/指标趋势${n}`);
			} catch (e) {
				s("err", `趋势追踪录入失败：${e instanceof Error ? e.message : String(e)}`);
			} finally {
				j(!1);
			}
		}
	}, ct = async () => {
		await Fe(null), g(null), p && p.status !== "running" && (await Ne(null), m(null)), s("info", "已删除最近采集数据");
	}, ft = async (e) => {
		if (!h) return;
		let t = h.rows.filter((t, n) => n !== e);
		if (t.length === 0) {
			await ct();
			return;
		}
		let n = {
			...h,
			rows: t
		};
		await Fe(n), g(n);
	}, pt = p?.status === "running", mt = (e, t) => {
		d && f({
			...d,
			fields: d.fields.map((n, r) => r === e ? {
				...n,
				...t
			} : n)
		});
	}, ht = (e) => {
		d && f({
			...d,
			fields: d.fields.filter((t, n) => n !== e)
		});
	}, gt = (e) => {
		if (!d) return;
		let t = d.apiReplay || {
			enabled: !0,
			urlTemplate: "",
			method: "GET",
			pageParamLocation: "query",
			pageParamName: "page",
			startPage: 1,
			pageStep: 1,
			arrayPath: "$",
			fieldMap: []
		};
		f({
			...d,
			apiReplay: {
				...t,
				...e
			}
		});
	}, Et = (e) => {
		if (!d) return;
		let t = d.fields.find((e) => e.extractType === "href")?.name || d.fields.find((e) => /链接|url|href/i.test(e.name))?.name || "", n = d.detailEnrich || {
			enabled: !1,
			linkColumn: t,
			mode: d.paginationMode === "api_replay" ? "api_replay" : t ? "tab" : "click_row",
			autoExtractBody: !0,
			maxDetails: 20,
			delayMs: 650,
			fields: []
		};
		f({
			...d,
			detailEnrich: {
				...n,
				...e
			}
		});
	}, Ot = (e) => {
		if (!d) return;
		let t = {
			...d.detailEnrich?.detailTable || {
				enabled: !1,
				tableSelector: "",
				expandRows: !0,
				tableColumnName: "明细表格",
				columnPrefix: "",
				maxRows: 200,
				scrollToLoad: !0
			},
			...e
		};
		Et({
			enabled: !0,
			detailTable: t,
			...e.enabled === !0 && (d.detailEnrich?.fields?.length || 0) === 0 ? { autoExtractBody: !1 } : {}
		});
	}, jt = (e) => {
		if (!d) return;
		let t = d.detailEnrich?.detailApiReplay || {
			enabled: !0,
			urlTemplate: "",
			method: "POST",
			headers: {},
			bodyTemplate: "",
			pageParamLocation: "query",
			pageParamName: "",
			startPage: 1,
			pageStep: 1,
			arrayPath: "",
			fieldMap: []
		};
		Et({
			enabled: !0,
			mode: "api_replay",
			detailApiReplay: {
				...t,
				...e
			}
		});
	}, Mt = (e) => {
		let t = e.arrayPaths[0];
		jt({
			enabled: !0,
			urlTemplate: e.url,
			method: e.method === "POST" ? "POST" : "GET",
			headers: e.requestHeaders || {},
			bodyTemplate: e.requestBody || "",
			pageParamLocation: "query",
			pageParamName: "",
			startPage: 1,
			pageStep: 1,
			arrayPath: t?.path || "",
			fieldMap: []
		}), t?.path && Ot({
			enabled: !0,
			expandRows: !0
		}), s("ok", `已选用详情接口（${e.method} · 数组路径：${t?.path || "单条对象"}），请将请求里的商品 ID 替换为 {{row.列名}}`);
	}, Nt = (e, t) => {
		if (!d) return;
		let n = d.inputParams || [];
		f({
			...d,
			inputParams: n.map((n, r) => r === e ? {
				...n,
				...t
			} : n)
		});
	}, V = (e) => {
		d && f({
			...d,
			inputParams: (d.inputParams || []).filter((t, n) => n !== e)
		});
	}, Pt = (e, t) => {
		if (!d) return;
		let n = d.preSteps || [];
		f({
			...d,
			preSteps: n.map((n, r) => r === e ? {
				...n,
				...t
			} : n)
		});
	}, Ft = (e) => {
		d && f({
			...d,
			preSteps: (d.preSteps || []).filter((t, n) => n !== e)
		});
	}, It = (e, t) => {
		if (!d) return;
		let n = [...d.preSteps || []], r = e + t;
		r < 0 || r >= n.length || ([n[e], n[r]] = [n[r], n[e]], f({
			...d,
			preSteps: n
		}));
	}, Lt = (e, t) => {
		if (!d) return;
		let n = d.detailEnrich?.drawerPreSteps || [];
		Et({ drawerPreSteps: n.map((n, r) => r === e ? {
			...n,
			...t
		} : n) });
	}, Rt = (e) => {
		if (!d) return;
		let t = d.detailEnrich?.drawerPreSteps || [];
		Et({ drawerPreSteps: t.filter((t, n) => n !== e) });
	};
	return /* @__PURE__ */ (0, z.jsxs)("div", {
		style: {
			display: "flex",
			flexDirection: "column",
			gap: 10
		},
		children: [
			p && (pt || p.status === "error" || p.status === "done" || p.status === "stopped") && /* @__PURE__ */ (0, z.jsxs)("div", {
				className: `sp-card ${pt ? "sp-scrape-running" : ""}`,
				children: [
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-row-between",
						children: [/* @__PURE__ */ (0, z.jsx)("strong", {
							className: "sp-section-title",
							children: pt ? /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsx)(Xe, { size: 12 }), " 正在自动采集…"] }) : p.status === "error" ? /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsx)(B, { size: 12 }), " 采集中断"] }) : /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsx)(tt, { size: 12 }), " 采集状态"] })
						}), pt ? /* @__PURE__ */ (0, z.jsxs)("button", {
							type: "button",
							className: "sp-btn danger sm",
							onClick: () => void Ge(),
							children: [/* @__PURE__ */ (0, z.jsx)(Ze, { size: 11 }), " 暂停并存断点"]
						}) : /* @__PURE__ */ (0, z.jsx)("button", {
							type: "button",
							className: "sp-btn ghost sm",
							onClick: async () => {
								await Ne(null), m(null);
							},
							children: "关闭"
						})]
					}),
					/* @__PURE__ */ (0, z.jsx)("div", {
						style: { fontSize: 13 },
						children: p.message
					}),
					pt && p.maxPages > 0 && /* @__PURE__ */ (0, z.jsx)("div", {
						className: "sp-progress-bar",
						children: /* @__PURE__ */ (0, z.jsx)("div", {
							className: "sp-progress-fill",
							style: { width: `${Math.min(100, Math.round(p.currentPage / p.maxPages * 100))}%` }
						})
					})
				]
			}),
			_ && !pt && /* @__PURE__ */ (0, z.jsxs)("div", {
				className: "sp-card sp-checkpoint-banner",
				children: [/* @__PURE__ */ (0, z.jsxs)("div", {
					className: "sp-row-between",
					children: [/* @__PURE__ */ (0, z.jsxs)("strong", {
						className: "sp-section-title",
						children: [
							/* @__PURE__ */ (0, z.jsx)(Ze, { size: 12 }),
							" 未完成断点：",
							_.taskName
						]
					}), /* @__PURE__ */ (0, z.jsxs)("span", {
						className: "sp-pill orange",
						children: [
							"第 ",
							_.currentPage,
							" 页 · ",
							_.rows.length,
							" 条"
						]
					})]
				}), /* @__PURE__ */ (0, z.jsxs)("div", {
					className: "sp-row",
					children: [
						/* @__PURE__ */ (0, z.jsxs)("button", {
							type: "button",
							className: "sp-btn accent sm",
							onClick: () => void We(!0),
							children: [
								/* @__PURE__ */ (0, z.jsx)(Xe, { size: 10 }),
								" 第 ",
								_.currentPage + 1,
								" 页续采并投递"
							]
						}),
						/* @__PURE__ */ (0, z.jsx)("button", {
							type: "button",
							className: "sp-btn sm",
							onClick: () => void We(!1),
							children: "仅续采"
						}),
						/* @__PURE__ */ (0, z.jsx)("button", {
							type: "button",
							className: "sp-btn ghost sm",
							onClick: async () => {
								await Le(null), v(null);
							},
							children: "丢弃"
						})
					]
				})]
			}),
			!d && /* @__PURE__ */ (0, z.jsxs)("div", {
				className: "sp-card sp-ai-card",
				children: [
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-row-between",
						children: [/* @__PURE__ */ (0, z.jsxs)("strong", {
							className: "sp-section-title",
							children: [/* @__PURE__ */ (0, z.jsx)(Ye, { size: 13 }), " AI 副驾驶 · 一句话采集"]
						}), /* @__PURE__ */ (0, z.jsx)("span", {
							className: "sp-pill violet",
							children: "AUTONOMOUS"
						})]
					}),
					/* @__PURE__ */ (0, z.jsx)("p", {
						className: "sp-muted",
						children: "「AI 极速填表」直连轻量模型秒级生成采集配置；「派给哨兵 Bot」会在星序 Bot 工作室创建可追溯的任务会话。"
					}),
					/* @__PURE__ */ (0, z.jsx)("textarea", {
						className: "sp-textarea",
						style: {
							minHeight: 58,
							fontFamily: "inherit",
							fontSize: 13
						},
						value: C,
						onChange: (e) => ne(e.target.value),
						onKeyDown: (e) => {
							e.key !== "Enter" || e.shiftKey || w || ie || (e.preventDefault(), ye());
						},
						placeholder: "例如：抓取前 5 页列表与每条详情，提取编号、标题、状态与更新时间…"
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-row",
						children: [
							/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-btn accent sm",
								style: { flex: 1 },
								disabled: w || ie,
								title: "直连星序轻量辅助模型秒级填好下方采集表单（不创建 Bot 会话）",
								onClick: () => void ye(),
								children: [
									/* @__PURE__ */ (0, z.jsx)(tt, { size: 11 }),
									" ",
									w ? "规划中…" : "AI 极速填表"
								]
							}),
							/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-btn violet sm",
								style: { flex: 1 },
								disabled: w || ie,
								title: "派生「网页哨兵专才」Bot 会话亲自远程采集整理，并在 Bot 工作室保留任务会话记录",
								onClick: () => void R(),
								children: [
									/* @__PURE__ */ (0, z.jsx)(nt, { size: 12 }),
									" ",
									ie ? "派单中…" : "派给哨兵 Bot"
								]
							}),
							/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-btn sm",
								disabled: w || ie,
								title: "仅嗅探当前页面的表格、商品卡与 JSON 接口",
								onClick: () => void ve(),
								children: [/* @__PURE__ */ (0, z.jsx)($e, { size: 12 }), " 嗅探"]
							})
						]
					}),
					E && (E.candidates.length > 0 || E.recordedApis.length > 0) && /* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-sniff-results",
						children: [E.candidates.map((e, t) => /* @__PURE__ */ (0, z.jsxs)("button", {
							type: "button",
							className: "sp-sniff-item",
							onClick: () => void be(t),
							children: [/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row-between",
								children: [/* @__PURE__ */ (0, z.jsx)("strong", { children: e.label }), /* @__PURE__ */ (0, z.jsx)("span", {
									className: "sp-pill green",
									children: "选用 →"
								})]
							}), /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-rule-meta",
								children: ["字段：", e.fields.map((e) => e.name).join(" · ")]
							})]
						}, `${e.itemSelector}-${t}`)), E.recordedApis.slice(0, 2).map((e) => /* @__PURE__ */ (0, z.jsxs)("button", {
							type: "button",
							className: "sp-sniff-item is-api",
							onClick: () => Se(e),
							children: [/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row-between",
								children: [/* @__PURE__ */ (0, z.jsxs)("strong", {
									style: {
										display: "inline-flex",
										alignItems: "center",
										gap: 4
									},
									children: [
										/* @__PURE__ */ (0, z.jsx)(rt, { size: 11 }),
										" 已录到 JSON 接口（",
										e.arrayPaths[0]?.count || 0,
										" 条/页）"
									]
								}), /* @__PURE__ */ (0, z.jsx)("span", {
									className: "sp-pill violet",
									children: "100× 直采 →"
								})]
							}), /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-rule-meta",
								children: [
									e.method,
									" ",
									e.url
								]
							})]
						}, e.id))]
					})
				]
			}),
			d ? /* @__PURE__ */ (0, z.jsx)(z.Fragment, { children: /* @__PURE__ */ (0, z.jsxs)("div", {
				className: "sp-card",
				children: [
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-row-between",
						children: [/* @__PURE__ */ (0, z.jsx)("strong", {
							className: "sp-section-title",
							children: "配置采集方案"
						}), /* @__PURE__ */ (0, z.jsxs)("button", {
							type: "button",
							className: "sp-btn ghost sm",
							onClick: () => f(null),
							children: [/* @__PURE__ */ (0, z.jsx)(lt, { size: 12 }), " 返回列表"]
						})]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-field",
						children: [/* @__PURE__ */ (0, z.jsx)("label", {
							className: "sp-label",
							children: "采集任务名称"
						}), /* @__PURE__ */ (0, z.jsx)("input", {
							className: "sp-input",
							value: d.name,
							onChange: (e) => f({
								...d,
								name: e.target.value
							}),
							placeholder: "例如：商品价格采集 / 工单台账采集"
						})]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-field",
						children: [/* @__PURE__ */ (0, z.jsx)("label", {
							className: "sp-label",
							children: "目标网页 URL（Agent 定时执行时自动新建标签页打开此地址）"
						}), /* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-row",
							children: [/* @__PURE__ */ (0, z.jsx)("input", {
								className: "sp-input",
								style: { flex: 1 },
								value: d.targetUrl ?? St(d),
								onChange: (e) => {
									let t = e.target.value;
									f({
										...d,
										targetUrl: t,
										...d.paginationMode === "all_matching_tabs" ? {} : { urlPattern: t }
									});
								},
								placeholder: "https://portal.example.com/main/list"
							}), /* @__PURE__ */ (0, z.jsx)("button", {
								type: "button",
								className: "sp-btn sm",
								title: "读取左侧当前活动标签页地址",
								onClick: () => void ke(),
								children: "读当前页"
							})]
						})]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-field",
						children: [/* @__PURE__ */ (0, z.jsx)("label", {
							className: "sp-label",
							children: "采集类型"
						}), /* @__PURE__ */ (0, z.jsxs)("select", {
							className: "sp-select",
							value: d.mode,
							onChange: (e) => f({
								...d,
								mode: e.target.value,
								paginationMode: e.target.value === "single" ? "none" : d.paginationMode
							}),
							children: [/* @__PURE__ */ (0, z.jsx)("option", {
								value: "list",
								children: "列表 / 表格多行采集（支持翻页 / API 直采）"
							}), /* @__PURE__ */ (0, z.jsx)("option", {
								value: "single",
								children: "单页多字段详情采集"
							})]
						})]
					}),
					/* @__PURE__ */ (0, z.jsxs)("details", {
						className: "sp-action-box",
						open: (d.inputParams?.length || 0) > 0 || (d.preSteps?.length || 0) > 0,
						children: [
							/* @__PURE__ */ (0, z.jsx)("summary", {
								style: {
									fontSize: 13,
									fontWeight: 700,
									cursor: "pointer"
								},
								children: "采集入参 & 前置筛选操作（URL 无入参也能自动选条件/填值查询）"
							}),
							/* @__PURE__ */ (0, z.jsxs)("p", {
								className: "sp-muted",
								style: { marginTop: 4 },
								children: [
									"定义每次运行可动态填写的入参（如账号、区域、筛选编号），在采集前自动操作页面筛选并点击查询，也可在 API 直采请求中以 ",
									/* @__PURE__ */ (0, z.jsx)("code", { children: "{{参数名}}" }),
									" 注入。"
								]
							}),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row-between",
								style: { marginTop: 6 },
								children: [/* @__PURE__ */ (0, z.jsxs)("strong", {
									style: { fontSize: 12.5 },
									children: [
										"运行入参（",
										d.inputParams?.length || 0,
										"）"
									]
								}), /* @__PURE__ */ (0, z.jsxs)("button", {
									type: "button",
									className: "sp-btn sm",
									onClick: () => {
										let e = (d.inputParams?.length || 0) + 1, t = [
											{
												key: "account",
												label: "账号/分组",
												placeholder: "如：示例账号A"
											},
											{
												key: "region",
												label: "区域/站点",
												placeholder: "如：区域A"
											},
											{
												key: "item_id",
												label: "条目编号",
												placeholder: "如：ITEM-1001"
											}
										][e - 1] || {
											key: `param_${e}`,
											label: `入参${e}`,
											placeholder: "输入查询值…"
										};
										f({
											...d,
											inputParams: [...d.inputParams || [], vt(t)]
										});
									},
									children: [/* @__PURE__ */ (0, z.jsx)(ut, { size: 11 }), " 添加入参"]
								})]
							}),
							(d.inputParams || []).map((e, t) => /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-step-card",
								children: [/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-row",
									style: { gap: 4 },
									children: [
										/* @__PURE__ */ (0, z.jsx)("input", {
											className: "sp-input",
											style: { width: "38%" },
											value: e.key,
											onChange: (e) => Nt(t, { key: e.target.value.replace(/\s+/g, "_") }),
											placeholder: "变量名 (如 item_id)"
										}),
										/* @__PURE__ */ (0, z.jsx)("input", {
											className: "sp-input",
											style: { flex: 1 },
											value: e.label,
											onChange: (e) => Nt(t, { label: e.target.value }),
											placeholder: "显示名称 (如 条目编号)"
										}),
										/* @__PURE__ */ (0, z.jsx)("button", {
											type: "button",
											className: "sp-btn danger sm",
											onClick: () => V(t),
											children: "删"
										})
									]
								}), /* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-row",
									style: { gap: 4 },
									children: [/* @__PURE__ */ (0, z.jsx)("input", {
										className: "sp-input",
										style: { width: "44%" },
										value: e.defaultValue,
										onChange: (e) => Nt(t, { defaultValue: e.target.value }),
										placeholder: "默认值 (如 ITEM-1001)"
									}), /* @__PURE__ */ (0, z.jsx)("input", {
										className: "sp-input",
										style: { flex: 1 },
										value: (e.options || []).join(","),
										onChange: (e) => {
											let n = e.target.value.split(/[,，]/).map((e) => e.trim()).filter(Boolean);
											Nt(t, { options: n.length > 0 ? n : void 0 });
										},
										placeholder: "可选预设(逗号分隔, 如 选项A,选项B,选项C)"
									})]
								})]
							}, e.id)),
							(d.inputParams?.length || 0) > 0 && /* @__PURE__ */ (0, z.jsxs)("label", {
								className: "sp-check",
								children: [/* @__PURE__ */ (0, z.jsx)("input", {
									type: "checkbox",
									checked: d.attachParamsToRows !== !1,
									onChange: (e) => f({
										...d,
										attachParamsToRows: e.target.checked
									})
								}), /* @__PURE__ */ (0, z.jsx)("span", { children: "将本次运行入参自动附带到采集结果列（区分不同入参组合）" })]
							}),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row-between",
								style: { marginTop: 8 },
								children: [/* @__PURE__ */ (0, z.jsxs)("strong", {
									style: { fontSize: 12.5 },
									children: [
										"采集前页面操作步骤（",
										d.preSteps?.length || 0,
										"）"
									]
								}), /* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-row",
									style: { gap: 4 },
									children: [(d.preSteps?.length || 0) > 0 && /* @__PURE__ */ (0, z.jsxs)("button", {
										type: "button",
										className: "sp-btn sm",
										disabled: M,
										onClick: () => void Ve(d),
										children: [
											/* @__PURE__ */ (0, z.jsx)(Xe, { size: 10 }),
											" ",
											M ? "试跑中…" : "试跑前置"
										]
									}), /* @__PURE__ */ (0, z.jsxs)("button", {
										type: "button",
										className: "sp-btn accent sm",
										onClick: () => f({
											...d,
											preSteps: [...d.preSteps || [], yt({
												type: "click_text",
												label: `步骤 ${(d.preSteps?.length || 0) + 1}`,
												matchText: "查询",
												ms: 800
											})]
										}),
										children: [/* @__PURE__ */ (0, z.jsx)(ut, { size: 11 }), " 添加步骤"]
									})]
								})]
							}),
							(d.preSteps || []).map((e, t) => {
								let n = `pre_step_${e.id}`, r = (d.inputParams || []).filter((e) => e.key.trim());
								return /* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-step-card",
									children: [
										/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-row",
											style: { gap: 4 },
											children: [
												/* @__PURE__ */ (0, z.jsxs)("select", {
													className: "sp-select",
													style: { width: "44%" },
													value: e.type,
													onChange: (e) => Pt(t, { type: e.target.value }),
													children: [
														/* @__PURE__ */ (0, z.jsx)("option", {
															value: "fill",
															children: "📝 填入输入框"
														}),
														/* @__PURE__ */ (0, z.jsx)("option", {
															value: "select",
															children: "▾ 选择下拉项"
														}),
														/* @__PURE__ */ (0, z.jsx)("option", {
															value: "click",
															children: "🖱️ 点击元素"
														}),
														/* @__PURE__ */ (0, z.jsx)("option", {
															value: "click_text",
															children: "🔤 按文字点击"
														}),
														/* @__PURE__ */ (0, z.jsx)("option", {
															value: "wait",
															children: "⏱️ 等待加载"
														})
													]
												}),
												/* @__PURE__ */ (0, z.jsx)("input", {
													className: "sp-input",
													style: { flex: 1 },
													value: e.label || "",
													onChange: (e) => Pt(t, { label: e.target.value }),
													placeholder: "步骤说明"
												}),
												/* @__PURE__ */ (0, z.jsx)("button", {
													type: "button",
													className: "sp-btn ghost sm",
													style: { padding: "2px 5px" },
													disabled: t === 0,
													title: "上移",
													onClick: () => It(t, -1),
													children: "↑"
												}),
												/* @__PURE__ */ (0, z.jsx)("button", {
													type: "button",
													className: "sp-btn ghost sm",
													style: { padding: "2px 5px" },
													disabled: t === (d.preSteps?.length || 1) - 1,
													title: "下移",
													onClick: () => It(t, 1),
													children: "↓"
												}),
												/* @__PURE__ */ (0, z.jsx)("button", {
													type: "button",
													className: "sp-btn danger sm",
													onClick: () => Ft(t),
													children: "删"
												})
											]
										}),
										e.type !== "wait" && /* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-row",
											style: { gap: 4 },
											children: [/* @__PURE__ */ (0, z.jsx)("input", {
												className: "sp-input",
												style: { flex: 1 },
												value: e.selector || "",
												onFocus: () => {
													e.selector?.trim() && F({
														key: n,
														mode: "single",
														selector: e.selector,
														label: e.label || "前置元素"
													}, "focus");
												},
												onBlur: () => L(n),
												onChange: (e) => Pt(t, { selector: e.target.value }),
												placeholder: e.type === "click_text" ? "限定区域选择器（可选，留空全页按文字查找）" : e.type === "select" ? "下拉触发元素选择器（可点右侧 🎯 点选）" : "目标元素 CSS 选择器（点右侧 🎯 点选）"
											}), /* @__PURE__ */ (0, z.jsxs)("button", {
												type: "button",
												className: "sp-btn accent sm",
												onClick: () => {
													ue.current = {
														scope: "pre",
														stepId: e.id
													}, o({
														listMode: !1,
														purpose: "scrape_pre_target"
													});
												},
												children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 11 }), " 点选"]
											})]
										}),
										he(n),
										(e.type === "fill" || e.type === "select" || e.type === "click_text") && /* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-row",
											style: { gap: 4 },
											children: [r.length > 0 && /* @__PURE__ */ (0, z.jsxs)("select", {
												className: "sp-select",
												style: { width: "42%" },
												value: e.paramKey || "",
												onChange: (e) => Pt(t, { paramKey: e.target.value }),
												children: [/* @__PURE__ */ (0, z.jsx)("option", {
													value: "",
													children: "固定值/模板"
												}), r.map((e) => /* @__PURE__ */ (0, z.jsxs)("option", {
													value: e.key,
													children: ["入参：", e.label || e.key]
												}, e.id))]
											}), !e.paramKey && /* @__PURE__ */ (0, z.jsx)("input", {
												className: "sp-input",
												style: { flex: 1 },
												value: e.type === "click_text" ? e.matchText || "" : e.staticValue || "",
												onChange: (n) => Pt(t, e.type === "click_text" ? { matchText: n.target.value } : { staticValue: n.target.value }),
												placeholder: e.type === "click_text" ? "点击的文字（如 选项A / 查询 / {{region}}）" : e.type === "select" ? "选项文字（如 示例账号A / {{account}}）" : "填入内容（如 ITEM-1001 / {{item_id}}）"
											})]
										}),
										/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-row-between",
											children: [/* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-row",
												style: { gap: 4 },
												children: [/* @__PURE__ */ (0, z.jsx)("span", {
													className: "sp-muted",
													style: { fontSize: 11 },
													children: e.type === "wait" ? "等待时长(ms)" : "执行后等待(ms)"
												}), /* @__PURE__ */ (0, z.jsx)("input", {
													type: "number",
													min: 100,
													max: 3e4,
													className: "sp-input",
													style: {
														width: 74,
														minBlockSize: 24,
														padding: "2px 6px",
														fontSize: 11.5
													},
													value: e.ms ?? (e.type === "wait" ? 1e3 : 600),
													onChange: (e) => Pt(t, { ms: Math.max(100, Number(e.target.value) || 500) })
												})]
											}), e.type !== "wait" && /* @__PURE__ */ (0, z.jsxs)("label", {
												className: "sp-check",
												style: { fontSize: 11.5 },
												children: [/* @__PURE__ */ (0, z.jsx)("input", {
													type: "checkbox",
													checked: !!e.optional,
													onChange: (e) => Pt(t, { optional: e.target.checked })
												}), /* @__PURE__ */ (0, z.jsx)("span", { children: "找不到/为空时跳过" })]
											})]
										})
									]
								}, e.id);
							})
						]
					}),
					d.mode === "list" && d.paginationMode !== "api_replay" && /* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-action-box",
						onMouseEnter: () => {
							d.itemSelector.trim() && F({
								key: "row",
								mode: "rows",
								selector: d.itemSelector,
								label: "列表行"
							}, "hover");
						},
						onMouseLeave: () => I("row"),
						children: [
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row-between",
								children: [/* @__PURE__ */ (0, z.jsx)("strong", {
									style: { fontSize: 13 },
									children: "第 1 步：圈选一行 / 商品卡片"
								}), /* @__PURE__ */ (0, z.jsxs)("button", {
									type: "button",
									className: "sp-btn sm",
									onClick: () => o({
										listMode: !0,
										purpose: "scrape_row"
									}),
									children: [/* @__PURE__ */ (0, z.jsx)(it, { size: 12 }), " 圈选行或卡片"]
								})]
							}),
							/* @__PURE__ */ (0, z.jsx)("input", {
								className: "sp-input",
								value: d.itemSelector,
								onFocus: () => void F({
									key: "row",
									mode: "rows",
									selector: d.itemSelector,
									label: "列表行"
								}, "focus"),
								onClick: () => void F({
									key: "row",
									mode: "rows",
									selector: d.itemSelector,
									label: "列表行"
								}, "focus"),
								onChange: (e) => {
									let t = e.target.value;
									f({
										...d,
										itemSelector: t
									}), F({
										key: "row",
										mode: "rows",
										selector: t,
										label: "列表行"
									}, "focus");
								},
								onBlur: () => L("row"),
								placeholder: "支持表格行与多列电商商品卡片，悬停或点击此框立即在页面高亮验证"
							}),
							he("row")
						]
					}),
					d.paginationMode !== "api_replay" && /* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-action-box",
						children: [/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-row-between",
							children: [/* @__PURE__ */ (0, z.jsxs)("strong", {
								style: { fontSize: 13 },
								children: [
									"第 ",
									d.mode === "list" ? "2" : "1",
									" 步：选取捕获字段（",
									d.fields.length,
									"）"
								]
							}), /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row",
								children: [/* @__PURE__ */ (0, z.jsxs)("button", {
									type: "button",
									className: "sp-btn accent sm",
									onClick: () => o({
										listMode: !1,
										purpose: "scrape_field",
										rowSelector: d.mode === "list" ? d.itemSelector : ""
									}),
									children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 12 }), " 点选页面字段"]
								}), /* @__PURE__ */ (0, z.jsxs)("button", {
									type: "button",
									className: "sp-btn sm ghost",
									onClick: () => f({
										...d,
										fields: [...d.fields, _t({ name: `字段${d.fields.length + 1}` })]
									}),
									children: [/* @__PURE__ */ (0, z.jsx)(ut, { size: 11 }), " 手填"]
								})]
							})]
						}), d.fields.length === 0 ? /* @__PURE__ */ (0, z.jsx)("p", {
							className: "sp-muted",
							children: d.mode === "list" ? "点击「🎯 点选页面字段」逐列点选（悬停可预览整列）；留空时将自动提取表格各列或整行文本。" : "点击「🎯 点选页面字段」在页面上逐个点选标题、金额、状态、链接等元素。"
						}) : d.fields.map((e, t) => {
							let n = `field_${e.id}`, r = {
								key: n,
								mode: d.mode === "list" ? "column" : "single",
								rowSelector: d.mode === "list" ? d.itemSelector : "",
								selector: e.selector,
								label: e.name || `字段${t + 1}`,
								extractType: e.extractType
							};
							return /* @__PURE__ */ (0, z.jsxs)("div", {
								className: `sp-scrape-field-row ${N?.key === n ? "is-inspecting" : ""}`,
								onMouseEnter: () => void F(r, "hover"),
								onMouseLeave: () => I(n),
								children: [
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-row",
										style: { gap: 4 },
										children: [
											/* @__PURE__ */ (0, z.jsx)("input", {
												className: "sp-input",
												style: { width: "36%" },
												value: e.name,
												onChange: (e) => mt(t, { name: e.target.value }),
												placeholder: "字段名"
											}),
											/* @__PURE__ */ (0, z.jsxs)("select", {
												className: "sp-select",
												style: { flex: 1 },
												value: e.extractType,
												onChange: (e) => mt(t, { extractType: e.target.value }),
												children: [
													/* @__PURE__ */ (0, z.jsx)("option", {
														value: "text",
														children: "文本内容"
													}),
													/* @__PURE__ */ (0, z.jsx)("option", {
														value: "price",
														children: "价格数字 (自动清洗 ¥/小数)"
													}),
													/* @__PURE__ */ (0, z.jsx)("option", {
														value: "href",
														children: "商品/详情链接 (href)"
													}),
													/* @__PURE__ */ (0, z.jsx)("option", {
														value: "src",
														children: "图片地址 (支持懒加载 src)"
													}),
													/* @__PURE__ */ (0, z.jsx)("option", {
														value: "attr",
														children: "自定义属性"
													}),
													/* @__PURE__ */ (0, z.jsx)("option", {
														value: "html",
														children: "HTML"
													})
												]
											}),
											/* @__PURE__ */ (0, z.jsx)("button", {
												type: "button",
												className: "sp-btn danger sm",
												onClick: () => ht(t),
												children: "删"
											})
										]
									}),
									/* @__PURE__ */ (0, z.jsx)("input", {
										className: "sp-input",
										value: e.selector,
										onFocus: () => void F(r, "focus"),
										onClick: () => void F(r, "focus"),
										onChange: (e) => {
											let n = e.target.value;
											mt(t, { selector: n }), F({
												...r,
												selector: n
											}, "focus");
										},
										onBlur: () => L(n),
										placeholder: d.mode === "list" ? "行内相对选择器（悬停或点击即可在网页亮起验证）" : "元素 CSS 选择器（悬停或点击亮起预览）"
									}),
									he(n),
									e.extractType === "attr" && /* @__PURE__ */ (0, z.jsx)("input", {
										className: "sp-input",
										value: e.attrName || "",
										onChange: (e) => mt(t, { attrName: e.target.value }),
										placeholder: "属性名，如 data-id"
									})
								]
							}, e.id);
						})]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-action-box",
						children: [
							/* @__PURE__ */ (0, z.jsx)("strong", {
								style: { fontSize: 13 },
								children: "翻页引擎 & 性能模式"
							}),
							/* @__PURE__ */ (0, z.jsxs)("select", {
								className: "sp-select",
								value: d.paginationMode,
								onChange: (e) => {
									let t = e.target.value;
									f({
										...d,
										paginationMode: t
									}), t === "api_replay" && xe();
								},
								children: [
									d.mode === "list" && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "click_next",
											children: "点击「下一页」按钮自动翻页（通用推荐）"
										}),
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "api_replay",
											children: "⚡ API 协议直采（零渲染，快 50~100 倍！）"
										}),
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "scroll_load",
											children: "自动向下滚动加载（瀑布流/无限滚动）"
										})
									] }),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "all_matching_tabs",
										children: "批量采集当前窗口已打开的同类标签页（多商品对比）"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "none",
										children: "不翻页（仅采集当前页）"
									})
								]
							}),
							d.paginationMode === "api_replay" && /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-api-replay-box",
								children: [
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-row-between",
										children: [/* @__PURE__ */ (0, z.jsx)("span", {
											className: "sp-muted",
											children: "在页面点一次翻页，即可录制并直接回放后台 JSON 接口"
										}), /* @__PURE__ */ (0, z.jsxs)("button", {
											type: "button",
											className: "sp-btn sm",
											onClick: () => void xe(),
											children: [/* @__PURE__ */ (0, z.jsx)(Qe, { size: 12 }), " 刷新接口列表"]
										})]
									}),
									D.length > 0 && /* @__PURE__ */ (0, z.jsx)("div", {
										className: "sp-sniff-results",
										children: D.slice(0, 5).map((e) => /* @__PURE__ */ (0, z.jsxs)("button", {
											type: "button",
											className: "sp-sniff-item is-api",
											onClick: () => Se(e),
											children: [/* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-row-between",
												children: [/* @__PURE__ */ (0, z.jsxs)("strong", { children: [
													e.method,
													" · ",
													e.arrayPaths[0]?.path || "$",
													" (",
													e.arrayPaths[0]?.count || 0,
													" 条)"
												] }), /* @__PURE__ */ (0, z.jsx)("span", {
													className: "sp-pill blue",
													children: "选用"
												})]
											}), /* @__PURE__ */ (0, z.jsx)("div", {
												className: "sp-rule-meta",
												children: e.url
											})]
										}, e.id))
									}),
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-field-grid",
										children: [/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field",
											children: [/* @__PURE__ */ (0, z.jsx)("label", {
												className: "sp-label",
												children: "请求方法"
											}), /* @__PURE__ */ (0, z.jsxs)("select", {
												className: "sp-select",
												value: d.apiReplay?.method || "GET",
												onChange: (e) => gt({ method: e.target.value === "POST" ? "POST" : "GET" }),
												children: [/* @__PURE__ */ (0, z.jsx)("option", {
													value: "GET",
													children: "GET"
												}), /* @__PURE__ */ (0, z.jsx)("option", {
													value: "POST",
													children: "POST (JSON / Form)"
												})]
											})]
										}), /* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field",
											children: [/* @__PURE__ */ (0, z.jsx)("label", {
												className: "sp-label",
												children: "翻页参数位置"
											}), /* @__PURE__ */ (0, z.jsxs)("select", {
												className: "sp-select",
												value: d.apiReplay?.pageParamLocation || "query",
												onChange: (e) => gt({ pageParamLocation: e.target.value }),
												children: [
													/* @__PURE__ */ (0, z.jsx)("option", {
														value: "query",
														children: "URL 查询参数"
													}),
													/* @__PURE__ */ (0, z.jsx)("option", {
														value: "body_json",
														children: "POST JSON Body"
													}),
													/* @__PURE__ */ (0, z.jsx)("option", {
														value: "body_form",
														children: "POST Form Body"
													}),
													/* @__PURE__ */ (0, z.jsxs)("option", {
														value: "path",
														children: ["模板手动 ", "{{page}}"]
													})
												]
											})]
										})]
									}),
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-field",
										children: [/* @__PURE__ */ (0, z.jsxs)("label", {
											className: "sp-label",
											children: [
												"接口 URL 模板（支持 ",
												"{{page}}",
												" 与 ",
												"{{入参名}}",
												"）"
											]
										}), /* @__PURE__ */ (0, z.jsx)("input", {
											className: "sp-input",
											value: d.apiReplay?.urlTemplate || "",
											onChange: (e) => gt({ urlTemplate: e.target.value }),
											placeholder: "https://example.com/api/list?page=1"
										})]
									}),
									(d.apiReplay?.method === "POST" || !!d.apiReplay?.bodyTemplate) && /* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-field",
										children: [
											/* @__PURE__ */ (0, z.jsxs)("label", {
												className: "sp-label",
												children: [
													"POST 请求体模板（支持 ",
													"{{入参名}}",
													" 注入筛选条件）"
												]
											}),
											/* @__PURE__ */ (0, z.jsx)("textarea", {
												className: "sp-textarea",
												style: {
													minHeight: 62,
													fontFamily: "var(--mono)",
													fontSize: 11.5
												},
												value: d.apiReplay?.bodyTemplate || "",
												onChange: (e) => gt({ bodyTemplate: e.target.value }),
												placeholder: "例如：{\"pageNo\": 1, \"itemIds\": [\"{{item_id}}\"]}"
											}),
											(d.inputParams?.length || 0) > 0 && /* @__PURE__ */ (0, z.jsx)("div", {
												className: "sp-chip-row",
												children: (d.inputParams || []).filter((e) => e.key.trim()).map((e) => /* @__PURE__ */ (0, z.jsxs)("button", {
													type: "button",
													className: "sp-var-chip",
													title: `点击插入 {{${e.key}}} 到请求体`,
													onClick: () => gt({ bodyTemplate: `${d.apiReplay?.bodyTemplate || ""}{{${e.key}}}` }),
													children: ["+ ", `{{${e.key}}}`]
												}, e.id))
											})
										]
									}),
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-field-grid",
										children: [/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field",
											children: [/* @__PURE__ */ (0, z.jsx)("label", {
												className: "sp-label",
												children: "翻页参数名（支持嵌套如 pager.page）"
											}), /* @__PURE__ */ (0, z.jsx)("input", {
												className: "sp-input",
												value: d.apiReplay?.pageParamName || "page",
												onChange: (e) => gt({ pageParamName: e.target.value })
											})]
										}), /* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field",
											children: [/* @__PURE__ */ (0, z.jsx)("label", {
												className: "sp-label",
												children: "数据数组路径 (arrayPath)"
											}), /* @__PURE__ */ (0, z.jsx)("input", {
												className: "sp-input",
												value: d.apiReplay?.arrayPath || "$",
												onChange: (e) => gt({ arrayPath: e.target.value })
											})]
										})]
									}),
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-field-grid",
										children: [/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field",
											children: [/* @__PURE__ */ (0, z.jsx)("label", {
												className: "sp-label",
												children: "起始页码 / offset"
											}), /* @__PURE__ */ (0, z.jsx)("input", {
												type: "number",
												className: "sp-input",
												value: d.apiReplay?.startPage ?? 1,
												onChange: (e) => gt({ startPage: Number(e.target.value) || 0 })
											})]
										}), /* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field",
											children: [/* @__PURE__ */ (0, z.jsx)("label", {
												className: "sp-label",
												children: "每页步长（页码填 1，offset 填每页条数）"
											}), /* @__PURE__ */ (0, z.jsx)("input", {
												type: "number",
												min: 1,
												className: "sp-input",
												value: d.apiReplay?.pageStep ?? 1,
												onChange: (e) => gt({ pageStep: Math.max(1, Number(e.target.value) || 1) })
											})]
										})]
									})
								]
							}),
							d.paginationMode === "all_matching_tabs" && /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "匹配标签页 URL（留空则自动匹配当前域名全部标签页）"
								}), /* @__PURE__ */ (0, z.jsx)("input", {
									className: "sp-input",
									value: d.urlPattern,
									onChange: (e) => f({
										...d,
										urlPattern: e.target.value
									}),
									placeholder: "例如：https://item.jd.com/*"
								})]
							}),
							d.paginationMode === "click_next" && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row",
								children: [/* @__PURE__ */ (0, z.jsx)("input", {
									className: "sp-input",
									style: { flex: 1 },
									value: d.nextPageSelector,
									onMouseEnter: () => {
										d.nextPageSelector.trim() && F({
											key: "next",
											mode: "single",
											selector: d.nextPageSelector,
											label: "下一页按钮"
										}, "hover");
									},
									onMouseLeave: () => I("next"),
									onFocus: () => void F({
										key: "next",
										mode: "single",
										selector: d.nextPageSelector,
										label: "下一页按钮"
									}, "focus"),
									onClick: () => void F({
										key: "next",
										mode: "single",
										selector: d.nextPageSelector,
										label: "下一页按钮"
									}, "focus"),
									onChange: (e) => {
										let t = e.target.value;
										f({
											...d,
											nextPageSelector: t
										}), F({
											key: "next",
											mode: "single",
											selector: t,
											label: "下一页按钮"
										}, "focus");
									},
									onBlur: () => L("next"),
									placeholder: "点击右侧按钮在网页上点选「下一页」"
								}), /* @__PURE__ */ (0, z.jsxs)("button", {
									type: "button",
									className: "sp-btn accent sm",
									onClick: () => o({
										listMode: !1,
										purpose: "scrape_next"
									}),
									children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 12 }), " 选下一页"]
								})]
							}), he("next")] }),
							d.paginationMode !== "none" && /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field-grid",
								children: [/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-field",
									children: [/* @__PURE__ */ (0, z.jsx)("label", {
										className: "sp-label",
										children: d.paginationMode === "all_matching_tabs" ? "最多采集标签页" : "最多翻页数"
									}), /* @__PURE__ */ (0, z.jsx)("input", {
										type: "number",
										min: 1,
										max: 500,
										className: "sp-input",
										value: d.maxPages,
										onChange: (e) => f({
											...d,
											maxPages: Math.max(1, Number(e.target.value) || 10)
										})
									})]
								}), /* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-field",
									children: [/* @__PURE__ */ (0, z.jsx)("label", {
										className: "sp-label",
										children: "请求/翻页间隔 (ms)"
									}), /* @__PURE__ */ (0, z.jsx)("input", {
										type: "number",
										min: 120,
										max: 15e3,
										className: "sp-input",
										value: d.waitMs,
										onChange: (e) => f({
											...d,
											waitMs: Math.max(120, Number(e.target.value) || 1e3)
										})
									})]
								})]
							}),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row-between",
								children: [/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-row",
									children: [/* @__PURE__ */ (0, z.jsx)("label", {
										className: "sp-label",
										children: "条数上限 (IndexedDB 支持万级)"
									}), /* @__PURE__ */ (0, z.jsx)("input", {
										type: "number",
										min: 1,
										max: 5e4,
										className: "sp-input",
										style: { width: 88 },
										value: d.maxItems,
										onChange: (e) => f({
											...d,
											maxItems: Math.max(1, Number(e.target.value) || 1e3)
										})
									})]
								}), /* @__PURE__ */ (0, z.jsxs)("label", {
									className: "sp-check",
									children: [/* @__PURE__ */ (0, z.jsx)("input", {
										type: "checkbox",
										checked: d.dedupeByRow,
										onChange: (e) => f({
											...d,
											dedupeByRow: e.target.checked
										})
									}), /* @__PURE__ */ (0, z.jsx)("span", { children: "跨页自动去重" })]
								})]
							}),
							d.paginationMode !== "api_replay" && /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row",
								children: [/* @__PURE__ */ (0, z.jsxs)("label", {
									className: "sp-check",
									children: [/* @__PURE__ */ (0, z.jsx)("input", {
										type: "checkbox",
										checked: !!d.preScrollPage,
										onChange: (e) => f({
											...d,
											preScrollPage: e.target.checked
										})
									}), /* @__PURE__ */ (0, z.jsx)("span", { children: "采集前慢速滚屏（加载电商底部商品与懒加载主图）" })]
								}), /* @__PURE__ */ (0, z.jsxs)("label", {
									className: "sp-check",
									children: [/* @__PURE__ */ (0, z.jsx)("input", {
										type: "checkbox",
										checked: d.humanDelayJitter !== !1,
										onChange: (e) => f({
											...d,
											humanDelayJitter: e.target.checked
										})
									}), /* @__PURE__ */ (0, z.jsx)("span", { children: "随机延迟防频控（遇到安全验证自动存断点暂停）" })]
								})]
							})
						]
					}),
					/* @__PURE__ */ (0, z.jsxs)("details", {
						className: "sp-action-box",
						open: !!d.detailEnrich?.enabled,
						children: [
							/* @__PURE__ */ (0, z.jsx)("summary", {
								style: {
									fontSize: 13,
									fontWeight: 700,
									cursor: "pointer"
								},
								children: "二级详情 / 抽屉表格自动钻取（支持点击弹抽屉抓明细表 & 详情接口直采）"
							}),
							/* @__PURE__ */ (0, z.jsxs)("label", {
								className: "sp-check",
								style: { marginTop: 6 },
								children: [/* @__PURE__ */ (0, z.jsx)("input", {
									type: "checkbox",
									checked: !!d.detailEnrich?.enabled,
									onChange: (e) => Et({ enabled: e.target.checked })
								}), /* @__PURE__ */ (0, z.jsx)("span", { children: "启用二级详情/抽屉自动下钻（支持提取抽屉内明细表格并按行 1:N 展开）" })]
							}),
							d.detailEnrich?.enabled && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [
								/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-field",
									children: [/* @__PURE__ */ (0, z.jsx)("label", {
										className: "sp-label",
										children: "下钻引擎"
									}), /* @__PURE__ */ (0, z.jsxs)("select", {
										className: "sp-select",
										value: d.detailEnrich.mode,
										onChange: (e) => {
											let t = e.target.value;
											Et({ mode: t }), t === "api_replay" && xe();
										},
										children: [
											/* @__PURE__ */ (0, z.jsx)("option", {
												value: "click_row",
												children: "🖱️ 模拟点击行/按钮弹抽屉下钻（适用于「查看详情」抽屉/弹窗/JS 跳转）"
											}),
											/* @__PURE__ */ (0, z.jsxs)("option", {
												value: "api_replay",
												children: [
													"⚡ 详情接口直采（用 ",
													"{{row.列}}",
													" 直接回放抽屉 JSON 接口，免点击超快）"
												]
											}),
											/* @__PURE__ */ (0, z.jsx)("option", {
												value: "tab",
												children: "静默后台标签页按链接下钻（电商/动态网页推荐）"
											}),
											/* @__PURE__ */ (0, z.jsx)("option", {
												value: "fetch",
												children: "高速后台 Fetch 按链接下钻（免开页，速度最快）"
											})
										]
									})]
								}),
								d.detailEnrich.mode === "click_row" && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-field",
										children: [/* @__PURE__ */ (0, z.jsx)("label", {
											className: "sp-label",
											children: "行内点击按钮文字（推荐，不怕动态混淆类名）"
										}), /* @__PURE__ */ (0, z.jsx)("input", {
											className: "sp-input",
											value: d.detailEnrich.clickTargetText || "",
											onChange: (e) => Et({ clickTargetText: e.target.value }),
											placeholder: "例如：查看详情（留空则使用下方选择器或默认首链接）"
										})]
									}),
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-field",
										children: [
											/* @__PURE__ */ (0, z.jsx)("label", {
												className: "sp-label",
												children: "行内点击选择器（可选，与上方文字二选一）"
											}),
											/* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-row",
												children: [/* @__PURE__ */ (0, z.jsx)("input", {
													className: "sp-input",
													style: { flex: 1 },
													value: d.detailEnrich.clickTargetSelector || "",
													onMouseEnter: () => {
														d.detailEnrich?.clickTargetSelector?.trim() && F({
															key: "detail_click",
															mode: "column",
															rowSelector: d.itemSelector,
															selector: d.detailEnrich.clickTargetSelector,
															label: "行内点击位置"
														}, "hover");
													},
													onMouseLeave: () => I("detail_click"),
													onFocus: () => {
														d.detailEnrich?.clickTargetSelector?.trim() && F({
															key: "detail_click",
															mode: "column",
															rowSelector: d.itemSelector,
															selector: d.detailEnrich.clickTargetSelector,
															label: "行内点击位置"
														}, "focus");
													},
													onChange: (e) => {
														let t = e.target.value;
														Et({ clickTargetSelector: t });
													},
													onBlur: () => L("detail_click"),
													placeholder: "留空按上方按钮文字匹配，或点右侧 🎯 点选"
												}), /* @__PURE__ */ (0, z.jsxs)("button", {
													type: "button",
													className: "sp-btn accent sm",
													onClick: () => o({
														listMode: !1,
														purpose: "scrape_detail_click",
														rowSelector: d.itemSelector
													}),
													children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 12 }), " 点选点击位"]
												})]
											}),
											he("detail_click")
										]
									}),
									d.paginationMode === "api_replay" && /* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-field",
										children: [/* @__PURE__ */ (0, z.jsx)("label", {
											className: "sp-label",
											children: "行定位匹配列名（API直采+点抽屉时用于匹配当前页 DOM 行）"
										}), /* @__PURE__ */ (0, z.jsx)("input", {
											className: "sp-input",
											value: d.detailEnrich.rowMatchColumn || "",
											onChange: (e) => Et({ rowMatchColumn: e.target.value }),
											placeholder: "如：条目编号 / 名称（多页 API 推荐改用「⚡ 详情接口直采」）"
										})]
									}),
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-field",
										children: [/* @__PURE__ */ (0, z.jsx)("label", {
											className: "sp-label",
											children: "抽屉关闭按钮选择器（留空自动识别右上角 × 图标或按 Esc）"
										}), /* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-row",
											children: [/* @__PURE__ */ (0, z.jsx)("input", {
												className: "sp-input",
												style: { flex: 1 },
												value: d.detailEnrich.closeModalSelector || "",
												onChange: (e) => Et({ closeModalSelector: e.target.value }),
												placeholder: "留空自动兼容自定义抽屉/AntD/ElementUI 右上角 ×"
											}), /* @__PURE__ */ (0, z.jsxs)("button", {
												type: "button",
												className: "sp-btn sm",
												onClick: () => o({
													listMode: !1,
													purpose: "scrape_detail_close"
												}),
												children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 11 }), " 点选关闭"]
											})]
										})]
									}),
									/* @__PURE__ */ (0, z.jsxs)("details", {
										className: "sp-step-card",
										open: (d.detailEnrich.drawerPreSteps?.length || 0) > 0,
										children: [
											/* @__PURE__ */ (0, z.jsxs)("summary", {
												style: {
													fontSize: 12,
													fontWeight: 600,
													cursor: "pointer"
												},
												children: [
													"抽屉打开后先切换标签/筛选（可选，",
													d.detailEnrich.drawerPreSteps?.length || 0,
													" 步）"
												]
											}),
											/* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-row-between",
												style: { marginTop: 4 },
												children: [/* @__PURE__ */ (0, z.jsx)("span", {
													className: "sp-muted",
													style: { fontSize: 11 },
													children: "如进抽屉后自动点击「SKU数据」或「按周」再提取表格"
												}), /* @__PURE__ */ (0, z.jsx)("button", {
													type: "button",
													className: "sp-btn sm",
													onClick: () => Et({ drawerPreSteps: [...d.detailEnrich?.drawerPreSteps || [], yt({
														type: "click_text",
														label: "切换抽屉标签",
														matchText: "",
														ms: 600
													})] }),
													children: "+ 添加"
												})]
											}),
											(d.detailEnrich.drawerPreSteps || []).map((e, t) => /* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-row",
												style: {
													gap: 4,
													marginTop: 4
												},
												children: [
													/* @__PURE__ */ (0, z.jsxs)("select", {
														className: "sp-select",
														style: { width: "34%" },
														value: e.type,
														onChange: (e) => Lt(t, { type: e.target.value }),
														children: [
															/* @__PURE__ */ (0, z.jsx)("option", {
																value: "click_text",
																children: "按文字点"
															}),
															/* @__PURE__ */ (0, z.jsx)("option", {
																value: "click",
																children: "按选择器"
															}),
															/* @__PURE__ */ (0, z.jsx)("option", {
																value: "wait",
																children: "等待"
															})
														]
													}),
													e.type === "click_text" ? /* @__PURE__ */ (0, z.jsx)("input", {
														className: "sp-input",
														style: { flex: 1 },
														value: e.matchText || "",
														onChange: (e) => Lt(t, { matchText: e.target.value }),
														placeholder: "标签文字 (如 SKU数据 / 按日)"
													}) : e.type === "click" ? /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsx)("input", {
														className: "sp-input",
														style: { flex: 1 },
														value: e.selector || "",
														onChange: (e) => Lt(t, { selector: e.target.value }),
														placeholder: "CSS 选择器"
													}), /* @__PURE__ */ (0, z.jsx)("button", {
														type: "button",
														className: "sp-btn sm",
														onClick: () => {
															ue.current = {
																scope: "drawer",
																stepId: e.id
															}, o({
																listMode: !1,
																purpose: "scrape_detail_step"
															});
														},
														children: /* @__PURE__ */ (0, z.jsx)(qe, { size: 10 })
													})] }) : /* @__PURE__ */ (0, z.jsx)("input", {
														type: "number",
														className: "sp-input",
														style: { flex: 1 },
														value: e.ms ?? 800,
														onChange: (e) => Lt(t, { ms: Number(e.target.value) || 800 })
													}),
													/* @__PURE__ */ (0, z.jsx)("button", {
														type: "button",
														className: "sp-btn danger sm",
														onClick: () => Rt(t),
														children: "删"
													})
												]
											}, e.id))
										]
									})
								] }),
								d.detailEnrich.mode === "api_replay" && /* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-api-replay-box",
									children: [
										/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-row-between",
											children: [/* @__PURE__ */ (0, z.jsx)("span", {
												className: "sp-muted",
												children: "先在页面点开一次「查看详情」抽屉，再点刷新选用抽屉接口"
											}), /* @__PURE__ */ (0, z.jsxs)("button", {
												type: "button",
												className: "sp-btn sm",
												onClick: () => void xe(),
												children: [/* @__PURE__ */ (0, z.jsx)(Qe, { size: 12 }), " 刷新接口"]
											})]
										}),
										D.length > 0 && /* @__PURE__ */ (0, z.jsx)("div", {
											className: "sp-sniff-results",
											children: D.slice(0, 5).map((e) => /* @__PURE__ */ (0, z.jsxs)("button", {
												type: "button",
												className: "sp-sniff-item is-api",
												onClick: () => Mt(e),
												children: [/* @__PURE__ */ (0, z.jsxs)("div", {
													className: "sp-row-between",
													children: [/* @__PURE__ */ (0, z.jsxs)("strong", { children: [
														e.method,
														" · ",
														e.arrayPaths[0]?.path || "$",
														" (",
														e.arrayPaths[0]?.count || 0,
														" 条)"
													] }), /* @__PURE__ */ (0, z.jsx)("span", {
														className: "sp-pill violet",
														children: "作为详情接口"
													})]
												}), /* @__PURE__ */ (0, z.jsx)("div", {
													className: "sp-rule-meta",
													children: e.url
												})]
											}, e.id))
										}),
										/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field-grid",
											children: [/* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-field",
												children: [/* @__PURE__ */ (0, z.jsx)("label", {
													className: "sp-label",
													children: "请求方法"
												}), /* @__PURE__ */ (0, z.jsxs)("select", {
													className: "sp-select",
													value: d.detailEnrich.detailApiReplay?.method || "POST",
													onChange: (e) => jt({ method: e.target.value === "POST" ? "POST" : "GET" }),
													children: [/* @__PURE__ */ (0, z.jsx)("option", {
														value: "POST",
														children: "POST"
													}), /* @__PURE__ */ (0, z.jsx)("option", {
														value: "GET",
														children: "GET"
													})]
												})]
											}), /* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-field",
												children: [/* @__PURE__ */ (0, z.jsx)("label", {
													className: "sp-label",
													children: "明细表格数组路径 (arrayPath)"
												}), /* @__PURE__ */ (0, z.jsx)("input", {
													className: "sp-input",
													value: d.detailEnrich.detailApiReplay?.arrayPath || "",
													onChange: (e) => jt({ arrayPath: e.target.value }),
													placeholder: "如 result.detailList（留空按单条对象合并）"
												})]
											})]
										}),
										/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field",
											children: [/* @__PURE__ */ (0, z.jsxs)("label", {
												className: "sp-label",
												children: [
													"详情接口 URL 模板（支持 ",
													"{{row.列名}}",
													" 与 ",
													"{{param.入参}}",
													"）"
												]
											}), /* @__PURE__ */ (0, z.jsx)("input", {
												className: "sp-input",
												value: d.detailEnrich.detailApiReplay?.urlTemplate || "",
												onChange: (e) => jt({ urlTemplate: e.target.value }),
												placeholder: "https://portal.example.com/api/.../detail"
											})]
										}),
										/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field",
											children: [
												/* @__PURE__ */ (0, z.jsx)("label", {
													className: "sp-label",
													children: "详情接口 POST Body 模板"
												}),
												/* @__PURE__ */ (0, z.jsx)("textarea", {
													className: "sp-textarea",
													style: {
														minHeight: 58,
														fontFamily: "var(--mono)",
														fontSize: 11.5
													},
													value: d.detailEnrich.detailApiReplay?.bodyTemplate || "",
													onChange: (e) => jt({ bodyTemplate: e.target.value }),
													placeholder: "例如：{\"id\": \"{{row.id}}\", \"region\": \"{{param.region}}\"}"
												}),
												/* @__PURE__ */ (0, z.jsx)("div", {
													className: "sp-chip-row",
													children: (d.paginationMode === "api_replay" ? (d.apiReplay?.fieldMap || []).slice(0, 6).map((e) => e.name) : d.fields.slice(0, 6).map((e) => e.name)).filter(Boolean).map((e) => /* @__PURE__ */ (0, z.jsxs)("button", {
														type: "button",
														className: "sp-var-chip",
														onClick: () => jt({ bodyTemplate: `${d.detailEnrich?.detailApiReplay?.bodyTemplate || ""}{{row.${e}}}` }),
														children: ["+ ", `{{row.${e}}}`]
													}, e))
												})
											]
										})
									]
								}),
								(d.detailEnrich.mode === "tab" || d.detailEnrich.mode === "fetch") && /* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-field",
									children: [/* @__PURE__ */ (0, z.jsx)("label", {
										className: "sp-label",
										children: "链接来源列名（列表字段中类型为 href 的列）"
									}), /* @__PURE__ */ (0, z.jsx)("input", {
										className: "sp-input",
										value: d.detailEnrich.linkColumn,
										onChange: (e) => Et({ linkColumn: e.target.value }),
										placeholder: "如：商品链接 / 详情链接"
									})]
								}),
								d.detailEnrich.mode !== "fetch" && /* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-subtable-box",
									children: [/* @__PURE__ */ (0, z.jsxs)("label", {
										className: "sp-check",
										children: [/* @__PURE__ */ (0, z.jsx)("input", {
											type: "checkbox",
											checked: !!d.detailEnrich.detailTable?.enabled,
											onChange: (e) => Ot({ enabled: e.target.checked })
										}), /* @__PURE__ */ (0, z.jsx)("span", {
											style: { fontWeight: 700 },
											children: "📊 提取抽屉/详情内的完整明细表格（如「流量明细」多行表格）"
										})]
									}), d.detailEnrich.detailTable?.enabled && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [
										d.detailEnrich.mode !== "api_replay" && /* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field",
											children: [/* @__PURE__ */ (0, z.jsx)("label", {
												className: "sp-label",
												children: "抽屉内表格选择器（留空自动识别主数据表，兼容表头/表体分离）"
											}), /* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-row",
												children: [/* @__PURE__ */ (0, z.jsx)("input", {
													className: "sp-input",
													style: { flex: 1 },
													value: d.detailEnrich.detailTable.tableSelector || "",
													onChange: (e) => Ot({ tableSelector: e.target.value }),
													placeholder: "留空自动识别抽屉内最大数据表，或点右侧 🎯 点选"
												}), /* @__PURE__ */ (0, z.jsxs)("button", {
													type: "button",
													className: "sp-btn accent sm",
													onClick: () => o({
														listMode: !1,
														purpose: "scrape_detail_table"
													}),
													children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 11 }), " 点选表格"]
												})]
											})]
										}),
										/* @__PURE__ */ (0, z.jsxs)("label", {
											className: "sp-check",
											children: [/* @__PURE__ */ (0, z.jsx)("input", {
												type: "checkbox",
												checked: d.detailEnrich.detailTable.expandRows !== !1,
												onChange: (e) => Ot({ expandRows: e.target.checked })
											}), /* @__PURE__ */ (0, z.jsx)("span", { children: "按明细行 1:N 展开合并（每行自动带商品主字段与入参，推荐导出 CSV/Excel）" })]
										}),
										/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-field-grid",
											children: [/* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-field",
												children: [/* @__PURE__ */ (0, z.jsx)("label", {
													className: "sp-label",
													children: "明细列前缀（可选，防重名）"
												}), /* @__PURE__ */ (0, z.jsx)("input", {
													className: "sp-input",
													value: d.detailEnrich.detailTable.columnPrefix || "",
													onChange: (e) => Ot({ columnPrefix: e.target.value }),
													placeholder: "留空自动防冲突（如 明细_）"
												})]
											}), /* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-field",
												children: [/* @__PURE__ */ (0, z.jsx)("label", {
													className: "sp-label",
													children: "每条最多提取明细行"
												}), /* @__PURE__ */ (0, z.jsx)("input", {
													type: "number",
													min: 1,
													max: 2e3,
													className: "sp-input",
													value: d.detailEnrich.detailTable.maxRows ?? 200,
													onChange: (e) => Ot({ maxRows: Math.max(1, Number(e.target.value) || 200) })
												})]
											})]
										}),
										d.detailEnrich.mode !== "api_replay" && /* @__PURE__ */ (0, z.jsxs)("label", {
											className: "sp-check",
											children: [/* @__PURE__ */ (0, z.jsx)("input", {
												type: "checkbox",
												checked: d.detailEnrich.detailTable.scrollToLoad !== !1,
												onChange: (e) => Ot({ scrollToLoad: e.target.checked })
											}), /* @__PURE__ */ (0, z.jsx)("span", { children: "自动滚动抽屉内长表格（加载虚拟滚动隐藏行）" })]
										})
									] })]
								}),
								d.detailEnrich.mode !== "api_replay" && /* @__PURE__ */ (0, z.jsxs)("label", {
									className: "sp-check",
									children: [/* @__PURE__ */ (0, z.jsx)("input", {
										type: "checkbox",
										checked: d.detailEnrich.autoExtractBody === !0,
										onChange: (e) => Et({ autoExtractBody: e.target.checked })
									}), /* @__PURE__ */ (0, z.jsx)("span", { children: "✨ 同时自动提取详情页表单参数与核心正文（生成「详情正文」列）" })]
								}),
								/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-field-grid",
									children: [/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-field",
										children: [/* @__PURE__ */ (0, z.jsx)("label", {
											className: "sp-label",
											children: "最多下钻详情条数"
										}), /* @__PURE__ */ (0, z.jsx)("input", {
											type: "number",
											min: 1,
											max: 200,
											className: "sp-input",
											value: d.detailEnrich.maxDetails,
											onChange: (e) => Et({ maxDetails: Math.max(1, Number(e.target.value) || 20) })
										})]
									}), /* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-field",
										children: [/* @__PURE__ */ (0, z.jsx)("label", {
											className: "sp-label",
											children: "每条详情间隔 (ms)"
										}), /* @__PURE__ */ (0, z.jsx)("input", {
											type: "number",
											min: 150,
											max: 8e3,
											className: "sp-input",
											value: d.detailEnrich.delayMs,
											onChange: (e) => Et({ delayMs: Math.max(150, Number(e.target.value) || 650) })
										})]
									})]
								}),
								/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-row-between",
									children: [/* @__PURE__ */ (0, z.jsxs)("strong", {
										style: { fontSize: 12.5 },
										children: [
											"自定义详情页字段（",
											d.detailEnrich.fields.length,
											"，可选）"
										]
									}), /* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-row",
										children: [/* @__PURE__ */ (0, z.jsxs)("button", {
											type: "button",
											className: "sp-btn accent sm",
											onClick: () => o({
												listMode: !1,
												purpose: "scrape_detail_field"
											}),
											children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 12 }), " 去详情页点选字段"]
										}), /* @__PURE__ */ (0, z.jsx)("button", {
											type: "button",
											className: "sp-btn sm ghost",
											onClick: () => Et({ fields: [...d.detailEnrich?.fields || [], _t({ name: `详情参数${(d.detailEnrich?.fields.length || 0) + 1}` })] }),
											children: "+ 手填"
										})]
									})]
								}),
								/* @__PURE__ */ (0, z.jsx)("p", {
									className: "sp-muted",
									children: "先在浏览器里打开任意一条详情页（或展开详情抽屉），再点「🎯 去详情页点选字段」单击锁定即可零代码配好；不配字段也能靠上方自动正文提取！"
								}),
								(d.detailEnrich.fields || []).map((e, t) => {
									let n = `detail_field_${e.id}`, r = {
										key: n,
										mode: "single",
										selector: e.selector,
										label: e.name || `详情字段${t + 1}`,
										extractType: e.extractType
									};
									return /* @__PURE__ */ (0, z.jsxs)("div", {
										className: `sp-scrape-field-row ${N?.key === n ? "is-inspecting" : ""}`,
										onMouseEnter: () => {
											e.selector.trim() && F(r, "hover");
										},
										onMouseLeave: () => I(n),
										children: [
											/* @__PURE__ */ (0, z.jsxs)("div", {
												className: "sp-row",
												style: { gap: 4 },
												children: [
													/* @__PURE__ */ (0, z.jsx)("input", {
														className: "sp-input",
														style: { width: "36%" },
														value: e.name,
														onChange: (e) => Et({ fields: d.detailEnrich.fields.map((n, r) => r === t ? {
															...n,
															name: e.target.value
														} : n) }),
														placeholder: "详情字段名"
													}),
													/* @__PURE__ */ (0, z.jsxs)("select", {
														className: "sp-select",
														style: { flex: 1 },
														value: e.extractType,
														onChange: (e) => Et({ fields: d.detailEnrich.fields.map((n, r) => r === t ? {
															...n,
															extractType: e.target.value
														} : n) }),
														children: [
															/* @__PURE__ */ (0, z.jsx)("option", {
																value: "text",
																children: "文本内容"
															}),
															/* @__PURE__ */ (0, z.jsx)("option", {
																value: "table",
																children: "子表格文本"
															}),
															/* @__PURE__ */ (0, z.jsx)("option", {
																value: "list",
																children: "多行列表"
															}),
															/* @__PURE__ */ (0, z.jsx)("option", {
																value: "price",
																children: "价格数字"
															}),
															/* @__PURE__ */ (0, z.jsx)("option", {
																value: "href",
																children: "链接 (href)"
															}),
															/* @__PURE__ */ (0, z.jsx)("option", {
																value: "src",
																children: "图片 (src)"
															}),
															/* @__PURE__ */ (0, z.jsx)("option", {
																value: "attr",
																children: "自定义属性"
															})
														]
													}),
													/* @__PURE__ */ (0, z.jsx)("button", {
														type: "button",
														className: "sp-btn danger sm",
														onClick: () => Et({ fields: d.detailEnrich.fields.filter((e, n) => n !== t) }),
														children: "删"
													})
												]
											}),
											/* @__PURE__ */ (0, z.jsx)("input", {
												className: "sp-input",
												value: e.selector,
												onFocus: () => void F(r, "focus"),
												onClick: () => void F(r, "focus"),
												onChange: (e) => {
													let n = e.target.value;
													Et({ fields: d.detailEnrich.fields.map((e, r) => r === t ? {
														...e,
														selector: n
													} : e) }), F({
														...r,
														selector: n
													}, "focus");
												},
												onBlur: () => L(n),
												placeholder: "详情页 CSS 选择器（悬停或点击即可在详情页亮起预览）"
											}),
											he(n)
										]
									}, e.id);
								})
							] })
						]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-action-box",
						children: [
							/* @__PURE__ */ (0, z.jsx)("strong", {
								style: { fontSize: 13 },
								children: "投递给星序 Agent / 内置「网页哨兵专才」Bot"
							}),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field-grid",
								children: [/* @__PURE__ */ (0, z.jsxs)("select", {
									className: "sp-select",
									value: d.agentMode,
									onChange: (e) => f({
										...d,
										agentMode: e.target.value
									}),
									children: [
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "bot",
											children: "派单给专才 Bot（推荐）"
										}),
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "existing",
											children: "发到已有会话"
										}),
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "new_session",
											children: "新建 Agent 会话"
										})
									]
								}), /* @__PURE__ */ (0, z.jsxs)("select", {
									className: "sp-select",
									value: d.deliverFormat,
									onChange: (e) => f({
										...d,
										deliverFormat: e.target.value
									}),
									children: [
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "markdown",
											children: "Markdown 表格 + JSON 附件"
										}),
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "csv",
											children: "Markdown 预览 + CSV 附件"
										}),
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "json",
											children: "JSON 数据 + JSON 附件"
										})
									]
								})]
							}),
							d.agentMode === "existing" && /* @__PURE__ */ (0, z.jsxs)("select", {
								className: "sp-select",
								value: d.sessionKey,
								onChange: (e) => f({
									...d,
									sessionKey: e.target.value
								}),
								children: [/* @__PURE__ */ (0, z.jsx)("option", {
									value: "",
									children: "选择目标星序会话"
								}), (t?.sessions || []).map((e) => /* @__PURE__ */ (0, z.jsxs)("option", {
									value: e.key,
									children: [
										e.title,
										" (",
										e.agent_id,
										")"
									]
								}, e.key))]
							}),
							d.agentMode === "new_session" && /* @__PURE__ */ (0, z.jsxs)("select", {
								className: "sp-select",
								value: d.agentId,
								onChange: (e) => f({
									...d,
									agentId: e.target.value
								}),
								children: [/* @__PURE__ */ (0, z.jsx)("option", {
									value: "",
									children: "选择目标 Agent"
								}), (t?.agents || []).map((e) => /* @__PURE__ */ (0, z.jsxs)("option", {
									value: e.id,
									children: [
										e.name,
										" (",
										e.kind || e.id,
										")"
									]
								}, e.id))]
							}),
							d.agentMode === "bot" && /* @__PURE__ */ (0, z.jsxs)("select", {
								className: "sp-select",
								value: d.bot,
								onChange: (e) => f({
									...d,
									bot: e.target.value
								}),
								children: [/* @__PURE__ */ (0, z.jsx)("option", {
									value: "",
									children: "选择目标专才 Bot"
								}), (t?.bots || []).map((e) => /* @__PURE__ */ (0, z.jsx)("option", {
									value: e.slug || e.id,
									children: e.name
								}, e.id))]
							}),
							/* @__PURE__ */ (0, z.jsx)("textarea", {
								className: "sp-textarea",
								style: { minHeight: 68 },
								value: d.promptTemplate,
								onChange: (e) => f({
									...d,
									promptTemplate: e.target.value
								}),
								placeholder: "发送给 Agent 的分析提示词，可用 {{scrape.count}} {{scrape.pages}} {{scrape.data}}"
							})
						]
					}),
					He(d),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						style: {
							display: "flex",
							flexDirection: "column",
							gap: 6
						},
						children: [
							/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-btn accent full",
								disabled: pt,
								onClick: () => void Ue(d, !0),
								children: [/* @__PURE__ */ (0, z.jsx)(dt, { size: 12 }), " 开始自动采集并投递给 Agent"]
							}),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row",
								children: [/* @__PURE__ */ (0, z.jsxs)("button", {
									type: "button",
									className: "sp-btn",
									style: { flex: 1 },
									disabled: pt,
									onClick: () => void Ue(d, !1),
									children: [/* @__PURE__ */ (0, z.jsx)(Xe, { size: 11 }), " 仅采集并预览"]
								}), /* @__PURE__ */ (0, z.jsx)("button", {
									type: "button",
									className: "sp-btn",
									onClick: () => void Te(d),
									children: "保存方案"
								})]
							}),
							/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-btn ghost full sm",
								onClick: async () => {
									let e = await Te(d);
									f(e), await De(e);
								},
								children: [/* @__PURE__ */ (0, z.jsx)(ot, { size: 11 }), " 保存并复制 Agent / 定时任务提示词"]
							})
						]
					})
				]
			}) }) : /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsxs)("div", {
				className: "sp-card",
				children: [
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-row-between",
						children: [/* @__PURE__ */ (0, z.jsx)("strong", {
							style: { fontSize: 14 },
							children: "场景模板与自定义采集"
						}), /* @__PURE__ */ (0, z.jsx)("span", {
							className: "sp-pill blue",
							children: "电商 · 表格 · API直采"
						})]
					}),
					/* @__PURE__ */ (0, z.jsx)("div", {
						className: "sp-preset-grid",
						style: { gridTemplateColumns: "1fr" },
						children: Tt.map((e) => /* @__PURE__ */ (0, z.jsxs)("button", {
							type: "button",
							className: "sp-preset-card",
							onClick: () => void Ce(e.id),
							children: [
								/* @__PURE__ */ (0, z.jsx)("span", {
									className: "sp-preset-tag",
									children: e.badge
								}),
								/* @__PURE__ */ (0, z.jsx)("span", {
									className: "sp-preset-title",
									children: e.title
								}),
								/* @__PURE__ */ (0, z.jsx)("span", {
									className: "sp-preset-desc",
									children: e.description
								})
							]
						}, e.id))
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-row",
						children: [/* @__PURE__ */ (0, z.jsx)("button", {
							type: "button",
							className: "sp-btn sm",
							style: { flex: 1 },
							onClick: () => void we("list"),
							children: "+ 自定义列表/API采集"
						}), /* @__PURE__ */ (0, z.jsx)("button", {
							type: "button",
							className: "sp-btn sm ghost",
							onClick: () => void we("single"),
							children: "+ 自定义单页采集"
						})]
					})
				]
			}), c.length > 0 && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsx)("div", {
				className: "sp-section-head",
				children: /* @__PURE__ */ (0, z.jsxs)("div", {
					className: "sp-section-label",
					children: [/* @__PURE__ */ (0, z.jsx)("span", { children: "已保存采集方案" }), /* @__PURE__ */ (0, z.jsx)("span", {
						className: "sp-count-box",
						children: c.length
					})]
				})
			}), c.map((e) => {
				let t = St(e);
				return /* @__PURE__ */ (0, z.jsxs)("article", {
					className: "sp-rule-card",
					children: [
						/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-rule-head",
							children: [/* @__PURE__ */ (0, z.jsx)("span", {
								className: "sp-rule-name",
								children: e.name
							}), /* @__PURE__ */ (0, z.jsx)("span", {
								className: "sp-pill violet",
								children: e.paginationMode === "api_replay" ? `API直采 ≤${e.maxPages}页` : e.paginationMode === "click_next" ? `翻页 ≤${e.maxPages}页` : e.paginationMode === "scroll_load" ? `滚动 ≤${e.maxPages}批` : "单页采集"
							})]
						}),
						/* @__PURE__ */ (0, z.jsx)("div", {
							className: "sp-rule-strip",
							children: /* @__PURE__ */ (0, z.jsxs)("span", {
								className: "sp-rule-strip-left",
								children: [
									"字段：",
									e.fields.length > 0 ? e.fields.map((e) => e.name).join(" · ") : e.apiReplay?.arrayPath || "自动识别列",
									e.detailEnrich?.enabled ? e.detailEnrich.detailTable?.enabled ? " · 抽屉明细表" : e.detailEnrich.mode === "api_replay" ? " · 详情API" : " · 详情钻取" : ""
								]
							})
						}),
						/* @__PURE__ */ (0, z.jsx)("div", {
							className: "sp-rule-meta",
							style: {
								fontSize: 11,
								color: t ? "var(--muted)" : "var(--amber)"
							},
							title: t || "未绑定目标网页 URL",
							children: t ? `页面：${t.replace(/^https?:\/\//i, "")}` : "⚠ 未绑定目标 URL（点「编辑」补充后，定时任务可自动新建标签页执行）"
						}),
						He(e),
						/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-rule-foot",
							children: [/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-flat-act is-primary",
								disabled: pt,
								onClick: () => void Ue(e, !0),
								children: [/* @__PURE__ */ (0, z.jsx)(Xe, { size: 10 }), " 采集并投递"]
							}), /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row",
								style: { gap: 6 },
								children: [
									/* @__PURE__ */ (0, z.jsx)("button", {
										type: "button",
										className: "sp-flat-act",
										disabled: pt,
										onClick: () => void Ue(e, !1),
										children: "仅采集"
									}),
									/* @__PURE__ */ (0, z.jsx)("button", {
										type: "button",
										className: "sp-flat-act",
										onClick: () => f(e),
										children: "编辑"
									}),
									/* @__PURE__ */ (0, z.jsx)("button", {
										type: "button",
										className: "sp-flat-act",
										title: "复制此采集方案为新副本",
										onClick: () => void Ee(e),
										children: "复制"
									}),
									/* @__PURE__ */ (0, z.jsx)("button", {
										type: "button",
										className: "sp-flat-act is-danger",
										onClick: async () => {
											u(await je(e.id)), s("info", "已删除采集方案");
										},
										children: "删"
									})
								]
							})]
						}),
						/* @__PURE__ */ (0, z.jsxs)("button", {
							type: "button",
							className: "sp-btn ghost full sm",
							style: {
								marginTop: 2,
								fontSize: 11.5
							},
							title: "复制带入参清单与 aoa 命令的提示词，直接粘贴到星序定时任务即可每天自动采集并分析",
							onClick: () => void De(e),
							children: [/* @__PURE__ */ (0, z.jsx)(ot, { size: 11 }), " 复制 Agent / 定时任务提示词"]
						})
					]
				}, e.id);
			})] })] }),
			h && h.rows.length > 0 && /* @__PURE__ */ (0, z.jsxs)("div", {
				className: "sp-card",
				children: [
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-row-between",
						children: [/* @__PURE__ */ (0, z.jsxs)("strong", {
							style: { fontSize: 13.5 },
							children: [
								"最近采集数据（",
								h.pagesScraped,
								" 页 · ",
								h.rows.length,
								" 条）"
							]
						}), /* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-row",
							children: [/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-btn accent sm",
								disabled: y,
								onClick: () => void Ke(),
								children: [
									/* @__PURE__ */ (0, z.jsx)(dt, { size: 11 }),
									" ",
									y ? "投递中…" : "投递给 Agent"
								]
							}), /* @__PURE__ */ (0, z.jsx)("button", {
								type: "button",
								className: "sp-btn danger sm",
								title: "删除全部最近采集数据",
								onClick: () => void ct(),
								children: "删除"
							})]
						})]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-row",
						children: [/* @__PURE__ */ (0, z.jsxs)("button", {
							type: "button",
							className: "sp-btn violet sm",
							disabled: k,
							onClick: () => void Je(),
							children: [
								/* @__PURE__ */ (0, z.jsx)(Ye, { size: 11 }),
								" ",
								k ? "清洗拆列中…" : "AI 清洗拆列"
							]
						}), /* @__PURE__ */ (0, z.jsxs)("button", {
							type: "button",
							className: "sp-btn sm",
							disabled: oe,
							onClick: () => void et(),
							children: [
								/* @__PURE__ */ (0, z.jsx)(st, { size: 11 }),
								" ",
								oe ? "录入中…" : "纳入价格趋势追踪"
							]
						})]
					}),
					/* @__PURE__ */ (0, z.jsx)("div", {
						className: "sp-table-wrap",
						children: /* @__PURE__ */ (0, z.jsxs)("table", {
							className: "sp-table",
							children: [/* @__PURE__ */ (0, z.jsx)("thead", { children: /* @__PURE__ */ (0, z.jsxs)("tr", { children: [
								/* @__PURE__ */ (0, z.jsx)("th", { children: "#" }),
								h.columns.slice(0, 8).map((e) => /* @__PURE__ */ (0, z.jsx)("th", { children: e }, e)),
								/* @__PURE__ */ (0, z.jsx)("th", { style: { width: 28 } })
							] }) }), /* @__PURE__ */ (0, z.jsx)("tbody", { children: h.rows.slice(0, 12).map((e, t) => /* @__PURE__ */ (0, z.jsxs)("tr", { children: [
								/* @__PURE__ */ (0, z.jsx)("td", { children: t + 1 }),
								h.columns.slice(0, 8).map((t) => {
									let n = e[t] || "", r = /^https?:\/\/.+\.(?:jpg|jpeg|png|webp|avif|gif)(?:\?.*)?$/i.test(n) || t === "主图" && /^https?:\/\//i.test(n);
									return /* @__PURE__ */ (0, z.jsx)("td", {
										title: n,
										children: r ? /* @__PURE__ */ (0, z.jsx)("img", {
											src: n,
											alt: "",
											style: {
												width: 28,
												height: 28,
												objectFit: "cover",
												borderRadius: 4,
												display: "block"
											}
										}) : n.slice(0, 48)
									}, t);
								}),
								/* @__PURE__ */ (0, z.jsx)("td", { children: /* @__PURE__ */ (0, z.jsx)("button", {
									type: "button",
									className: "sp-btn ghost sm",
									style: {
										padding: "1px 5px",
										color: "var(--danger)"
									},
									title: "删除此行",
									onClick: () => void ft(t),
									children: "×"
								}) })
							] }, t)) })]
						})
					}),
					h.rows.length > 12 && /* @__PURE__ */ (0, z.jsxs)("p", {
						className: "sp-muted",
						children: [
							"预览前 12 条（完整 ",
							h.rows.length,
							" 条存储在 IndexedDB，可直接投递或导出）"
						]
					}),
					/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-row",
						children: [
							/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-btn sm",
								onClick: () => {
									un(kt(h.rows, h.columns), `${h.taskName || "scrape"}.csv`, "text/csv;charset=utf-8"), s("ok", `已导出 CSV（${h.rows.length} 条）`);
								},
								children: [/* @__PURE__ */ (0, z.jsx)(at, { size: 11 }), " 导出 CSV"]
							}),
							/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-btn sm",
								onClick: () => {
									un(At(h.rows), `${h.taskName || "scrape"}.json`, "application/json"), s("ok", `已导出 JSON（${h.rows.length} 条）`);
								},
								children: [/* @__PURE__ */ (0, z.jsx)(at, { size: 11 }), " 导出 JSON"]
							}),
							/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-btn sm ghost",
								onClick: async () => {
									let e = Dt(h.rows, h.columns, 100);
									await navigator.clipboard.writeText(e), s("ok", "已复制 Markdown 表格");
								},
								children: [/* @__PURE__ */ (0, z.jsx)(ot, { size: 11 }), " 复制表格"]
							})
						]
					})
				]
			})
		]
	});
}
// extensions/web-sentinel/src/sidepanel/App.tsx
var mn = {
	list_added: "仅列表新增",
	number_increased: "仅数字增大",
	any_change: "任意变化",
	number_gt: "数值大于",
	number_lt: "数值小于",
	contains: "包含关键词",
	not_contains: "不含关键词",
	regex: "正则匹配"
};
function hn(e) {
	if (!e) return "尚未检测";
	let t = new Date(e);
	if (Number.isNaN(t.getTime())) return String(e);
	let n = (e) => String(e).padStart(2, "0");
	return `${n(t.getMonth() + 1)}-${n(t.getDate())} ${n(t.getHours())}:${n(t.getMinutes())}`;
}
function gn(e, t = Date.now()) {
	if (!e) return "尚未巡检";
	let n = Math.max(0, Math.floor((t - e) / 1e3));
	return n < 60 ? "刚刚" : n < 3600 ? `${Math.floor(n / 60)} 分钟前` : n < 86400 ? `${Math.floor(n / 3600)} 小时前` : hn(e);
}
function _n() {
	try {
		return chrome.runtime.getManifest().version || "2.3.2";
	} catch {
		return "2.3.2";
	}
}
function vn(e) {
	try {
		return new URL(e).host || e;
	} catch {
		return e || "127.0.0.1:30001";
	}
}
function yn() {
	let [e, t] = (0, l.useState)("rules"), [n, r] = (0, l.useState)(ge), [i, a] = (0, l.useState)([]), [o, s] = (0, l.useState)({}), [c, u] = (0, l.useState)([]), [d, f] = (0, l.useState)({}), [p, h] = (0, l.useState)({}), [g, _] = (0, l.useState)(!1), [b, S] = (0, l.useState)(() => Date.now()), [ee, te] = (0, l.useState)([]), [C, re] = (0, l.useState)(null), [ie, T] = (0, l.useState)(!1), [E, ae] = (0, l.useState)(null), [D, O] = (0, l.useState)(null), [k, A] = (0, l.useState)(!1), [oe, j] = (0, l.useState)(null), [M, se] = (0, l.useState)(null), [ce, le] = (0, l.useState)("rule"), [ue, N] = (0, l.useState)(null), [de, P] = (0, l.useState)(""), [fe, pe] = (0, l.useState)(!1), [me, F] = (0, l.useState)(""), [I, L] = (0, l.useState)(""), [he, Oe] = (0, l.useState)("agent"), [ke, Ae] = (0, l.useState)("existing"), [je, Me] = (0, l.useState)(""), [Ne, Pe] = (0, l.useState)(""), [Fe, Ie] = (0, l.useState)(""), [Le, ze] = (0, l.useState)(""), [We, Ze] = (0, l.useState)(!0), [Qe, $e] = (0, l.useState)(!1), [et, tt] = (0, l.useState)(""), [nt, rt] = (0, l.useState)(!1), [it, at] = (0, l.useState)(null), [ot, st] = (0, l.useState)(!1), lt = (0, l.useRef)(null), B = (0, l.useCallback)((e, t) => {
		ae({
			kind: e,
			text: t
		});
	}, []), ft = (0, l.useCallback)(async () => {
		let [e, t, n, i, o, c, l, d, p] = await Promise.all([
			_e(),
			ye(),
			Se(),
			Re(),
			He(),
			Ce(),
			we(),
			Ee(),
			Ue()
		]);
		if (r(e), tt((e.globalRedactPatterns || []).join("\n")), Me((t) => t || e.defaultClipSessionKey || ""), Pe((t) => t || e.defaultClipAgentId || ""), Ie((t) => t || e.defaultClipBot || ""), ze((t) => t || e.defaultClipIMChannel || ""), a(t), s(n), u(i), f(o), h(c), te(l), d && re(d), at(p), e.pairingToken.trim()) try {
			await v(e), T(!0);
			let t = await y(e);
			re(t), await De(t);
			let n = (t.bots || []).find((e) => e.slug === "web-sentinel" || e.id === "plugin-bot-web-sentinel");
			n && Ie((t) => t || e.defaultClipBot || n.slug || n.id), chrome.runtime.sendMessage({ type: "SENTINEL_PING_REMOTE_BRIDGE" }).catch(() => {});
		} catch {
			T(!1);
		}
	}, []);
	(0, l.useEffect)(() => {
		ft(), chrome.runtime.sendMessage({ type: "SENTINEL_CLEAR_BADGE" }).catch(() => {}), chrome.runtime.sendMessage({ type: "SENTINEL_GET_PATROL_HEALTH" }).then((e) => {
			e?.ok && e.health && h(e.health);
		}).catch(() => {});
		let e = window.setInterval(() => S(Date.now()), 3e4), n = (e, n) => {
			if (n === "local") {
				if (e.ws_settings_v1) {
					let t = {
						...ge,
						...e.ws_settings_v1.newValue || {}
					};
					r(t), tt((t.globalRedactPatterns || []).join("\n")), Me((e) => e || t.defaultClipSessionKey || ""), Pe((e) => e || t.defaultClipAgentId || ""), Ie((e) => e || t.defaultClipBot || ""), ze((e) => e || t.defaultClipIMChannel || "");
				}
				if (e.ws_config_sync_meta_v1 && at(e.ws_config_sync_meta_v1.newValue || null), e.ws_rules_v1 && a(e.ws_rules_v1.newValue || []), e.ws_rule_states_v1 && s(e.ws_rule_states_v1.newValue || {}), e.ws_auto_click_rules_v1 && u(e.ws_auto_click_rules_v1.newValue || []), e.ws_auto_click_states_v1 && f(e.ws_auto_click_states_v1.newValue || {}), e.ws_patrol_health_v1 && h(e.ws_patrol_health_v1.newValue || {}), e.ws_event_logs_v1 && te(e.ws_event_logs_v1.newValue || []), e.ws_last_pick_v1?.newValue) {
					let n = e.ws_last_pick_v1.newValue;
					if (se(null), j(n), n.purpose === "scrape_row" || n.purpose === "scrape_field" || n.purpose === "scrape_next" || n.purpose === "scrape_detail_field" || n.purpose === "scrape_detail_click" || n.purpose === "scrape_detail_close" || n.purpose === "scrape_detail_table" || n.purpose === "scrape_detail_step" || n.purpose === "scrape_pre_target") {
						t("scrape");
						let e = n.purpose === "scrape_row" ? `已锁定列表行（匹配 ${n.matchedCount} 行）` : n.purpose === "scrape_field" ? `已添加字段「${n.suggestedName || "字段"}」（匹配 ${n.matchedCount} 项）` : n.purpose === "scrape_detail_field" ? `已添加详情页下钻字段「${n.suggestedName || "详情字段"}」` : n.purpose === "scrape_detail_click" ? `已锁定行内点击位置${n.sampleText ? `「${n.sampleText.slice(0, 12)}」` : ""}` : n.purpose === "scrape_detail_close" ? "已锁定抽屉/弹窗关闭按钮" : n.purpose === "scrape_detail_table" ? "已锁定抽屉内数据表格容器" : n.purpose === "scrape_detail_step" ? `已锁定抽屉内操作元素「${n.suggestedName || "按钮"}」` : n.purpose === "scrape_pre_target" ? `已锁定前置筛选元素「${n.suggestedName || "控件"}」` : "已锁定「下一页」翻页按钮";
						B("ok", e);
					} else if (n.purpose === "watch_detail_field" || n.purpose === "watch_detail_list_row" || n.purpose === "watch_detail_list_subfield" || n.purpose === "watch_action_button" || n.purpose === "watch_action_input" || n.purpose === "watch_action_confirm") {
						t("rules");
						let e = n.purpose === "watch_detail_field" ? `已选取分型详情字段「${n.suggestedName || "详情字段"}」` : n.purpose === "watch_detail_list_row" ? `已锁定列表行容器（命中 ${n.matchedCount} 行），请继续点选行内子项` : n.purpose === "watch_detail_list_subfield" ? `已添加行内子项「${n.suggestedName || "子项"}」（命中 ${n.matchedCount} 项）` : n.purpose === "watch_action_button" ? `已选取页面操作按钮「${n.suggestedName || "操作"}」` : n.purpose === "watch_action_input" ? n.isInputElement ? `已选取意见输入框「${n.suggestedName || "输入框"}」` : "已选取输入区域（非原生 input/textarea，请核对选择器）" : `已选取二次确认按钮「${n.suggestedName || "确认"}」`;
						B("ok", e);
					} else n.purpose === "auto_click_trigger" || n.purpose === "auto_click_target" ? (t("rules"), O(null), B("ok", n.purpose === "auto_click_trigger" ? `已锁定弹框触发元素「${(n.sampleText || n.suggestedName || "元素").slice(0, 14)}」` : `已锁定弹框点击按钮「${(n.sampleText || n.suggestedName || "按钮").slice(0, 14)}」，请确认后保存`)) : (t("rules"), A(!1), O((e) => e || ne({
						name: `${n.pageTitle.slice(0, 20)} 监控`,
						urlPattern: n.pageUrl.split("#")[0],
						targetUrl: n.pageUrl,
						captureMode: n.isListMode ? "list" : "dom",
						selector: n.selector,
						itemSelector: n.itemSelector,
						conditionType: n.isLikelyNumericCounter ? "number_increased" : n.isListMode ? "list_added" : "any_change"
					})), B("ok", `已圈选目标（匹配 ${n.matchedCount} 项），请完善条件后保存`));
				}
			}
		};
		chrome.storage.onChanged.addListener(n);
		let i = (e) => {
			e?.type === "SENTINEL_PICKER_CLOSED" && se(null);
		};
		return chrome.runtime.onMessage.addListener(i), () => {
			window.clearInterval(e), chrome.storage.onChanged.removeListener(n), chrome.runtime.onMessage.removeListener(i);
		};
	}, [ft, B]), (0, l.useEffect)(() => {
		if (M === null) return;
		let e = (e) => {
			chrome.tabs.sendMessage(M, {
				type: "SENTINEL_PICKER_KEY",
				key: e
			}).catch(() => {}), e === "Escape" && se(null);
		}, t = (t) => {
			let n = t.target?.tagName?.toLowerCase();
			n !== "input" && n !== "textarea" && n !== "select" && (t.key === "ArrowUp" || t.key === "ArrowDown" || t.key === "Enter" || t.key === "Escape" || t.key === " " || t.key === "Backspace" || t.key.toLowerCase() === "l" || t.key.toLowerCase() === "r") && (t.preventDefault(), e(t.key));
		};
		return window.addEventListener("keydown", t, !0), () => window.removeEventListener("keydown", t, !0);
	}, [M]);
	let pt = async () => {
		let e = await chrome.tabs.query({
			active: !0,
			currentWindow: !0
		});
		if (e[0]) return e[0];
		let [t] = await chrome.tabs.query({
			active: !0,
			lastFocusedWindow: !0
		});
		return t;
	}, mt = async (e) => {
		let t = typeof e == "boolean" ? {
			listMode: e,
			purpose: "rule",
			rowSelector: ""
		} : {
			listMode: !!e.listMode,
			purpose: e.purpose || "rule",
			rowSelector: e.rowSelector || ""
		}, n = await pt();
		if (!n?.id || !n.url || !/^https?:\/\//i.test(n.url)) {
			B("err", "请先切到要操作的普通网页（http/https），再点击圈选");
			return;
		}
		let r = {
			type: "SENTINEL_START_PICKER",
			listMode: t.listMode,
			purpose: t.purpose,
			rowSelector: t.rowSelector
		}, i = t.purpose === "scrape_next" ? "请在左侧网页单击锁定「下一页」按钮，再点贴边绿条确认（双击直接确认）" : t.purpose === "scrape_field" ? "请在左侧网页单击锁定要捕获的字段，可点贴边绿条扩缩层级（双击直接确认）" : t.purpose === "scrape_detail_field" ? "请在已打开的详情页中单击锁定要下钻抓取的字段（双击直接确认）" : t.purpose === "scrape_detail_click" ? "请在列表页的任意一行里单击要模拟点击进入详情的位置（如「查看详情」按钮）" : t.purpose === "scrape_detail_close" ? "请在已打开的抽屉/弹窗中单击锁定右上角关闭按钮（×）" : t.purpose === "scrape_detail_table" ? "请在已打开的抽屉/详情页中单击目标表格任意单元格，系统会自动吸附整张表格" : t.purpose === "scrape_detail_step" ? "请在已打开的抽屉内单击要先切换的标签或按钮（如 明细 tab / 按周）" : t.purpose === "scrape_pre_target" ? "请在左侧网页单击要自动操作的筛选控件（下拉菜单、切换按钮、输入框或查询按钮）" : t.purpose === "scrape_row" ? "请在左侧网页单击锁定任意一行，可点贴边绿条扩缩层级（双击直接确认）" : t.purpose === "watch_detail_field" ? "请在已打开的详情页单击锁定要提取的字段（双击直接确认）" : t.purpose === "watch_detail_list_row" ? "请在详情页单击任意一条流转记录外框，系统会自动匹配所有同类行（可按 ↑/↓ 微调）" : t.purpose === "watch_detail_list_subfield" ? "请在刚才锁定的任意一行内单击人名、操作或时间等子元素，系统会同步匹配每一行" : t.purpose === "watch_action_button" ? "请在已打开的详情页单击锁定要执行的操作按钮（如 同意 / 驳回）" : t.purpose === "watch_action_input" ? "请在已打开的详情页单击锁定意见输入框或文本域（双击直接确认）" : t.purpose === "watch_action_confirm" ? "请在弹窗中单击锁定二次确认按钮（将作为可选确认步骤追加）" : t.purpose === "auto_click_trigger" ? "请在已弹出的弹框上单击锁定特征元素或弹框外框（双击直接确认）" : t.purpose === "auto_click_target" ? "请在已弹出的弹框中单击锁定要自动点击的按钮（双击直接确认）" : "在左侧网页单击锁定目标元素（移动鼠标不再跑偏），双击直接确认；键盘 ↑/↓/L/空格 已直通生效";
		try {
			try {
				let e = await chrome.tabs.sendMessage(n.id, { type: "SENTINEL_PING" }, { frameId: 0 });
				(!e?.ok || (e.version || 0) < 16) && await chrome.scripting.executeScript({
					target: {
						tabId: n.id,
						allFrames: !0
					},
					files: ["content/content.js"]
				});
			} catch {
				await chrome.scripting.executeScript({
					target: {
						tabId: n.id,
						allFrames: !0
					},
					files: ["content/content.js"]
				});
			}
			await chrome.tabs.sendMessage(n.id, r), se(n.id), le(t.purpose), B("info", i);
		} catch (e) {
			B("err", `无法在该页面启动圈选器：${e instanceof Error ? e.message : String(e)}`);
		}
	}, ht = async () => {
		let e = await pt(), t = e?.url && /^https?:\/\//i.test(e.url) ? e.url : "", r = ne({
			name: e?.title ? `${e.title.slice(0, 16)} 接口监听` : "SPA 接口 JSON 监听",
			urlPattern: t ? t.split("#")[0] : "",
			targetUrl: t,
			captureMode: "xhr",
			conditionType: "list_added",
			scheduleEnabled: !0,
			scheduleIntervalMin: 5
		});
		n.defaultClipSessionKey && (r.actions.astrorderAgent.sessionKey = n.defaultClipSessionKey), A(!0), O(r);
	}, _t = async (e) => {
		let t = w.find((t) => t.id === e);
		if (!t) return;
		let r = await pt(), i = r?.url && /^https?:\/\//i.test(r.url) ? r.url : "", a = t.build(i);
		n.defaultClipSessionKey && (a.actions.astrorderAgent.sessionKey = n.defaultClipSessionKey), A(!1), O(a);
	}, vt = async (e) => {
		let t = await be(e);
		a(t), O(null), A(!1), B("ok", `已保存规则「${e.name}」`);
	}, yt = async (e) => {
		let t = await be({
			...e,
			enabled: !e.enabled
		});
		a(t);
	}, bt = async (e) => {
		let t = await xe(e);
		a(t), B("info", "已删除监控规则");
	}, xt = async (e) => {
		let t = await Be(e);
		u(t), B("ok", `已保存弹框自动点击规则「${e.name}」`);
	}, St = async (e) => {
		let t = await Be({
			...e,
			enabled: !e.enabled
		});
		u(t);
	}, Ct = async (e) => {
		let t = await Ve(e);
		u(t), B("info", "已删除弹框自动点击规则");
	}, wt = async (e) => {
		N(e);
		try {
			let t = await chrome.runtime.sendMessage({
				type: "SENTINEL_RUN_RULE_NOW",
				ruleId: e
			});
			t?.ok ? B("ok", `检测结果：${t.summary || t.status}`) : B("err", t?.error || "检测失败");
		} finally {
			N(null);
		}
	}, Tt = async (e = !0) => {
		_(!0);
		try {
			let t = await chrome.runtime.sendMessage({
				type: "SENTINEL_RUN_PATROL_NOW",
				forceAll: !0,
				ignoreQuietHours: e
			});
			if (t?.health && h(t.health), t?.ok) {
				if (t.summary?.busy) B("info", "后台巡检正在进行中，请稍候片刻");
				else {
					let e = t.summary?.checkedRules ?? 0, n = t.summary?.errorRules ?? 0;
					e === 0 ? B("info", "当前没有已开启的定时巡检规则") : n > 0 ? B("err", `全量巡检完成：已检 ${e} 条，异常 ${n} 条（详见下方规则卡片）`) : B("ok", `全量巡检完成：已检测 ${e} 条定时规则，全部正常`);
				}
			} else B("err", t?.error || "手动触发巡检失败");
		} finally {
			_(!1), S(Date.now());
		}
	}, Et = () => {
		let e = new Blob([JSON.stringify(i, null, 2)], { type: "application/json" }), t = URL.createObjectURL(e), n = document.createElement("a");
		n.href = t, n.download = `astrorder-web-sentinel-rules-${(/* @__PURE__ */ new Date()).toISOString().slice(0, 10)}.json`, n.click(), URL.revokeObjectURL(t), B("ok", `已导出 ${i.length} 条监控规则`);
	}, Dt = async (e) => {
		if (e) try {
			let t = await e.text(), n = JSON.parse(t);
			if (!Array.isArray(n)) throw Error("JSON 必须是规则数组");
			let r = [...i];
			for (let e of n) {
				if (!e || typeof e != "object" || !e.name) continue;
				let t = ne({
					...e,
					id: e.id || void 0
				}), n = r.findIndex((e) => e.id === t.id);
				n >= 0 ? r[n] = t : r.unshift(t);
			}
			await R(r), a(r), B("ok", `已导入规则，当前共 ${r.length} 条`);
		} catch (e) {
			B("err", `导入失败：${e instanceof Error ? e.message : String(e)}`);
		}
	}, Ot = async () => {
		let e = await pt();
		if (!e?.id) B("err", "未找到当前活动标签页");
		else try {
			let t = await chrome.tabs.sendMessage(e.id, { type: "SENTINEL_GET_PAGE_CLIP" }), n = t?.selection || t?.bodyText?.slice(0, 1800) || e.title || "";
			F(n), B("ok", t?.selection ? "已读取网页选中文本" : "已提取当前网页正文摘录");
		} catch {
			F(e.title || e.url || ""), B("info", "该页面不支持正文提取，已填入页面标题与链接");
		}
	}, kt = async () => {
		$e(!0);
		try {
			let e = await chrome.runtime.sendMessage({
				type: "SENTINEL_QUICK_CLIP",
				payload: {
					destination: he,
					mode: ke,
					sessionKey: je,
					agentId: Ne,
					bot: Fe,
					imChannel: Le,
					text: me,
					note: I,
					includeScreenshot: We
				}
			});
			e?.ok ? (B("ok", `快捷投喂成功：${e.detail}`), L("")) : B("err", `投喂失败：${e?.detail || "未知错误"}`);
		} finally {
			$e(!1);
		}
	}, At = (e) => {
		if (!e) return "";
		switch (e.status) {
			case "pulled": return `，已从星序恢复 ${e.rulesCount} 条规则与 ${e.scrapeTasksCount} 个采集任务（v${e.revision}）`;
			case "pushed": return `，配置已上传星序（v${e.revision}）`;
			case "merged": return `，已合并双端配置并同步（v${e.revision}）`;
			case "up_to_date": return e.revision > 0 ? `，配置已是最新（v${e.revision}）` : "";
			default: return "";
		}
	}, jt = async (e) => {
		st(!0);
		try {
			let t = await chrome.runtime.sendMessage({
				type: "SENTINEL_SYNC_CONFIG",
				mode: e
			});
			if (!t?.ok || !t.outcome) {
				B("err", `同步配置失败：${t?.error || "未知错误"}`);
				return;
			}
			let n = t.outcome;
			n.status === "skipped" ? B("info", "请先填写星序服务地址与配对 Token") : n.status === "idle" ? B("info", e === "pull" ? "星序暂未保存过哨兵配置" : "当前为默认空配置，暂无需上传") : B("ok", `配置同步完成${At(n)}`);
		} catch (e) {
			B("err", `同步配置失败：${e instanceof Error ? e.message : String(e)}`);
		} finally {
			st(!1);
		}
	}, Mt = async () => {
		rt(!0);
		let e = {
			...n,
			globalRedactPatterns: et.split("\n").map((e) => e.trim()).filter(Boolean)
		};
		if (await ve(e), r(e), !e.pairingToken.trim()) T(!1), rt(!1), B("info", "设置已保存（未填配对 Token，可使用浏览器通知与 Webhook）");
		else try {
			await v(e);
			let t = await y(e);
			re(t), await De(t), T(!0);
			let n = "";
			try {
				let e = await chrome.runtime.sendMessage({
					type: "SENTINEL_SYNC_CONFIG",
					mode: "auto"
				});
				e?.ok && (n = At(e.outcome));
			} catch {}
			B("ok", `已连通星序！同步到 ${t.agents.length} 个 Agent、${t.sessions.length} 个会话、${t.bots.length} 个 Bot${n}`);
		} catch (e) {
			T(!1), B("err", `连接星序失败：${e instanceof Error ? e.message : String(e)}`);
		} finally {
			rt(!1);
		}
	}, Nt = async () => {
		let e = de.trim() || "监控当前页面的核心列表或待处理列表，有新增条目时立即提醒我";
		pe(!0);
		try {
			let t = await pt();
			if (!t?.id || !t.url || !/^https?:\/\//i.test(t.url)) {
				B("err", "请先切到要监控的普通网页（http/https）");
				return;
			}
			try {
				await chrome.tabs.sendMessage(t.id, { type: "SENTINEL_STOP_PICKER" });
			} catch {
				await chrome.scripting.executeScript({
					target: {
						tabId: t.id,
						allFrames: !0
					},
					files: ["content/content.js"]
				});
			}
			let r = await chrome.tabs.sendMessage(t.id, { type: "SENTINEL_SNIFF_PAGE" });
			if (!r?.ok || !r.sniff) {
				B("err", r?.error || "嗅探当前网页失败");
				return;
			}
			let i = await x(n, {
				goal: e,
				mode: "monitor",
				sniff: r.sniff
			}), a = C?.bots?.find((e) => e.slug === "web-sentinel" || e.id === "plugin-bot-web-sentinel"), o = ne({
				name: i.task_name || `${r.sniff.pageTitle.slice(0, 18)} 监控`,
				urlPattern: r.sniff.pageUrl.split("#")[0],
				targetUrl: r.sniff.pageUrl,
				captureMode: "list",
				selector: i.item_selector,
				itemSelector: i.item_selector,
				conditionType: i.condition_type || "list_added",
				scheduleEnabled: !0,
				scheduleIntervalMin: 5
			});
			a && (o.actions.astrorderAgent.mode = "bot", o.actions.astrorderAgent.bot = a.slug || a.id), A(!1), O(o), i.item_selector && chrome.tabs.sendMessage(t.id, {
				type: "SENTINEL_PREVIEW_HIGHLIGHT",
				itemSelector: i.item_selector,
				message: "AI 已锁定监控区域并高亮预览，确认后点击保存规则"
			}).catch(() => {}), B("ok", `${i.used_llm ? "AI 副驾驶" : "智能嗅探"}已配好监控：${i.explanation}`);
		} catch (e) {
			B("err", `AI 配置监控失败：${e instanceof Error ? e.message : String(e)}`);
		} finally {
			pe(!1);
		}
	}, V = (0, l.useMemo)(() => vn(n.serverUrl), [n.serverUrl]), Pt = (0, l.useMemo)(() => _n(), []), Ft = (0, l.useMemo)(() => m(new Date(b), n), [b, n]), It = (0, l.useMemo)(() => i.some((e) => e.enabled && (e.scheduleEnabled || e.autoRefreshEnabled)), [i]), Lt = (0, l.useMemo)(() => i.some((e) => e.enabled && (e.scheduleEnabled || e.autoRefreshEnabled) && e.respectQuietHours), [i]), Rt = !!(g || p.inProgressSince && b - p.inProgressSince < 9e4), zt = p.lastCompletedAt || p.lastTickAt, Bt = !!(It && !Rt && zt && b - zt > 18e4);
	return /* @__PURE__ */ (0, z.jsxs)("div", {
		className: "sp-shell",
		children: [
			/* @__PURE__ */ (0, z.jsxs)("header", {
				className: "sp-topbar",
				children: [/* @__PURE__ */ (0, z.jsxs)("div", {
					className: "sp-brand-bar",
					children: [/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-brand-left",
						children: [
							/* @__PURE__ */ (0, z.jsx)("span", {
								className: "sp-brand-mark",
								children: /* @__PURE__ */ (0, z.jsx)(Ge, { size: 13 })
							}),
							/* @__PURE__ */ (0, z.jsx)("span", {
								className: "sp-brand-title",
								children: "星序哨兵"
							}),
							/* @__PURE__ */ (0, z.jsxs)("span", {
								className: "sp-ver-tag",
								children: ["v", Pt]
							}),
							/* @__PURE__ */ (0, z.jsx)("span", { className: "sp-vsep" }),
							/* @__PURE__ */ (0, z.jsxs)("span", {
								className: `sp-conn-inline${ie ? " ok" : ""}`,
								children: [/* @__PURE__ */ (0, z.jsx)("span", {
									className: `sp-diode ${ie ? "green" : "amber"}`,
									"aria-hidden": "true"
								}), ie ? "已就绪" : "待配对"]
							})
						]
					}), /* @__PURE__ */ (0, z.jsx)("button", {
						type: "button",
						className: `sp-icon-btn${e === "settings" ? " is-active" : ""}`,
						title: "连接与偏好设置",
						"aria-label": "连接与偏好设置",
						onClick: () => t("settings"),
						children: /* @__PURE__ */ (0, z.jsx)(Ke, { size: 14 })
					})]
				}), /* @__PURE__ */ (0, z.jsx)("div", {
					className: "sp-nav-wrap",
					children: /* @__PURE__ */ (0, z.jsxs)("nav", {
						className: "sp-nav",
						role: "tablist",
						"aria-label": "扩展功能导航",
						children: [
							/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								role: "tab",
								"aria-selected": e === "rules",
								className: "sp-nav-btn",
								onClick: () => t("rules"),
								children: [/* @__PURE__ */ (0, z.jsx)("span", { children: "监控" }), i.length > 0 && /* @__PURE__ */ (0, z.jsx)("span", {
									className: "sp-badge",
									children: i.length
								})]
							}),
							/* @__PURE__ */ (0, z.jsx)("button", {
								type: "button",
								role: "tab",
								"aria-selected": e === "scrape",
								className: "sp-nav-btn",
								onClick: () => t("scrape"),
								children: /* @__PURE__ */ (0, z.jsx)("span", { children: "采集" })
							}),
							/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								role: "tab",
								"aria-selected": e === "logs",
								className: "sp-nav-btn",
								onClick: () => {
									t("logs"), chrome.runtime.sendMessage({ type: "SENTINEL_CLEAR_BADGE" }).catch(() => {});
								},
								children: [/* @__PURE__ */ (0, z.jsx)("span", { children: "记录" }), ee.length > 0 && /* @__PURE__ */ (0, z.jsx)("span", {
									className: "sp-badge",
									children: ee.length
								})]
							}),
							/* @__PURE__ */ (0, z.jsx)("button", {
								type: "button",
								role: "tab",
								"aria-selected": e === "clip",
								className: "sp-nav-btn",
								onClick: () => t("clip"),
								children: /* @__PURE__ */ (0, z.jsx)("span", { children: "投喂" })
							}),
							/* @__PURE__ */ (0, z.jsx)("button", {
								type: "button",
								role: "tab",
								"aria-selected": e === "settings",
								className: "sp-nav-btn",
								onClick: () => t("settings"),
								children: /* @__PURE__ */ (0, z.jsx)("span", { children: "设置" })
							})
						]
					})
				})]
			}),
			/* @__PURE__ */ (0, z.jsxs)("main", {
				className: "sp-body",
				children: [
					M !== null && /* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-card sp-checkpoint-banner",
						children: [
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row-between",
								children: [/* @__PURE__ */ (0, z.jsxs)("strong", {
									className: "sp-section-title",
									children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 13 }), " 正在圈选网页元素（键盘直通生效）"]
								}), /* @__PURE__ */ (0, z.jsx)("button", {
									type: "button",
									className: "sp-btn ghost sm",
									onClick: () => {
										chrome.tabs.sendMessage(M, {
											type: "SENTINEL_PICKER_KEY",
											key: "Escape"
										}).catch(() => {}), se(null);
									},
									children: "退出圈选"
								})]
							}),
							/* @__PURE__ */ (0, z.jsxs)("p", {
								className: "sp-muted",
								children: [
									"在网页中",
									/* @__PURE__ */ (0, z.jsx)("strong", { children: "单击锁定" }),
									"，",
									/* @__PURE__ */ (0, z.jsx)("strong", { children: "双击" }),
									"直接确认；也可用下方微调键："
								]
							}),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row",
								children: [
									/* @__PURE__ */ (0, z.jsx)("button", {
										type: "button",
										className: "sp-btn sm",
										onClick: () => void chrome.tabs.sendMessage(M, {
											type: "SENTINEL_PICKER_KEY",
											key: "ArrowUp"
										}).catch(() => {}),
										children: "↑ 扩大一级"
									}),
									/* @__PURE__ */ (0, z.jsx)("button", {
										type: "button",
										className: "sp-btn sm",
										onClick: () => void chrome.tabs.sendMessage(M, {
											type: "SENTINEL_PICKER_KEY",
											key: "ArrowDown"
										}).catch(() => {}),
										children: "↓ 缩小一级"
									}),
									ce === "rule" && /* @__PURE__ */ (0, z.jsx)("button", {
										type: "button",
										className: "sp-btn sm",
										onClick: () => void chrome.tabs.sendMessage(M, {
											type: "SENTINEL_PICKER_KEY",
											key: "l"
										}).catch(() => {}),
										children: "单/列表 (L)"
									}),
									/* @__PURE__ */ (0, z.jsx)("button", {
										type: "button",
										className: "sp-btn sm",
										onClick: () => void chrome.tabs.sendMessage(M, {
											type: "SENTINEL_PICKER_KEY",
											key: " "
										}).catch(() => {}),
										children: "锁定 (空格)"
									}),
									/* @__PURE__ */ (0, z.jsx)("button", {
										type: "button",
										className: "sp-btn accent sm",
										onClick: () => void chrome.tabs.sendMessage(M, {
											type: "SENTINEL_PICKER_KEY",
											key: "Enter"
										}).catch(() => {}),
										children: "确认选中"
									})
								]
							})
						]
					}),
					E && /* @__PURE__ */ (0, z.jsx)("div", {
						role: E.kind === "err" ? "alert" : "status",
						"aria-live": E.kind === "err" ? "assertive" : "polite",
						className: `sp-banner ${E.kind === "ok" ? "ok" : E.kind === "err" ? "err" : ""}`,
						children: E.text
					}),
					e === "rules" && (D ? /* @__PURE__ */ (0, z.jsx)(ln, {
						initialRule: D,
						autoOpenXhrPicker: k,
						targets: C,
						pickedElement: oe,
						onClearPicked: () => j(null),
						onStartPicker: (e) => void mt(e),
						onSave: vt,
						onCancel: () => {
							O(null), A(!1);
						}
					}) : /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [
						/* @__PURE__ */ (0, z.jsxs)("section", {
							className: "sp-card sp-ai-card",
							children: [/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-input-wrap",
								children: [/* @__PURE__ */ (0, z.jsx)("input", {
									className: "sp-input",
									style: { paddingRight: 44 },
									value: de,
									onChange: (e) => P(e.target.value),
									onKeyDown: (e) => {
										e.key === "Enter" && !fe && Nt();
									},
									placeholder: "说一句话，AI 帮配网页监控或变更提醒…"
								}), /* @__PURE__ */ (0, z.jsx)("span", {
									className: "sp-input-kbd",
									children: "↵ 回车"
								})]
							}), /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-dock-grid",
								children: [
									/* @__PURE__ */ (0, z.jsxs)("button", {
										type: "button",
										className: "sp-btn accent sm",
										onClick: () => void mt(!0),
										children: [/* @__PURE__ */ (0, z.jsx)(qe, { size: 12 }), " 圈选网页"]
									}),
									/* @__PURE__ */ (0, z.jsxs)("button", {
										type: "button",
										className: "sp-btn sm",
										onClick: () => void ht(),
										title: "弹出 1160×740 宽屏 DevTools 接口抓包器，查看完整 JSON 树并勾选字段",
										children: [/* @__PURE__ */ (0, z.jsx)(Je, { size: 12 }), " 宽屏抓包"]
									}),
									/* @__PURE__ */ (0, z.jsxs)("button", {
										type: "button",
										className: "sp-btn violet sm",
										disabled: fe,
										onClick: () => void Nt(),
										children: [
											/* @__PURE__ */ (0, z.jsx)(Ye, { size: 12 }),
											" ",
											fe ? "规划中…" : "AI 一键配"
										]
									})
								]
							})]
						}),
						Ft && Lt && /* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-quiet-bar",
							children: [/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-quiet-bar-top",
								children: [/* @__PURE__ */ (0, z.jsx)("span", {
									className: "sp-diode amber",
									"aria-hidden": "true"
								}), /* @__PURE__ */ (0, z.jsxs)("span", {
									className: "sp-quiet-bar-text",
									children: [
										/* @__PURE__ */ (0, z.jsx)("strong", { children: "定时巡检已暂停" }),
										" · ",
										Ft
									]
								})]
							}), /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-quiet-bar-actions",
								children: [/* @__PURE__ */ (0, z.jsx)("button", {
									type: "button",
									className: "sp-flat-act",
									onClick: () => t("settings"),
									children: "调整免打扰设置"
								}), /* @__PURE__ */ (0, z.jsx)("button", {
									type: "button",
									className: "sp-flat-act is-primary",
									disabled: Rt,
									onClick: () => void Tt(!0),
									children: Rt ? "巡检中…" : "忽略免打扰立即全检"
								})]
							})]
						}),
						It && /* @__PURE__ */ (0, z.jsxs)("div", {
							className: `sp-patrol-bar${Bt ? " is-stale" : ""}`,
							children: [/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-patrol-left",
								children: [/* @__PURE__ */ (0, z.jsx)("span", {
									className: `sp-diode ${Rt ? "orange" : Bt ? "danger" : "green"}`,
									"aria-hidden": "true"
								}), /* @__PURE__ */ (0, z.jsx)("span", {
									className: "sp-patrol-text",
									children: Rt ? "后台巡检执行中…" : Bt ? `巡检心跳停滞（上次 ${gn(zt, b)}）` : zt ? `后台巡检正常 · 心跳 ${gn(zt, b)}` : "后台巡检已就绪 · 等待首次心跳"
								})]
							}), /* @__PURE__ */ (0, z.jsx)("button", {
								type: "button",
								className: "sp-flat-act is-primary sp-patrol-btn",
								disabled: Rt,
								onClick: () => void Tt(!0),
								children: Rt ? "巡检中…" : Bt ? "恢复巡检" : "立即全检"
							})]
						}),
						/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-section-head",
							children: [/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-section-label",
								children: [/* @__PURE__ */ (0, z.jsx)("span", { children: "监控规则" }), /* @__PURE__ */ (0, z.jsx)("span", {
									className: "sp-count-box",
									children: i.length
								})]
							}), /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row",
								style: { gap: 6 },
								children: [
									/* @__PURE__ */ (0, z.jsxs)("button", {
										type: "button",
										className: "sp-flat-act is-primary",
										onClick: () => {
											A(!1), O(ne());
										},
										children: [/* @__PURE__ */ (0, z.jsx)(ut, { size: 11 }), " 新建"]
									}),
									/* @__PURE__ */ (0, z.jsx)("span", { className: "sp-vsep" }),
									/* @__PURE__ */ (0, z.jsx)("button", {
										type: "button",
										className: "sp-flat-act",
										onClick: Et,
										disabled: i.length === 0,
										children: "导出"
									}),
									/* @__PURE__ */ (0, z.jsx)("button", {
										type: "button",
										className: "sp-flat-act",
										onClick: () => lt.current?.click(),
										children: "导入"
									}),
									/* @__PURE__ */ (0, z.jsx)("input", {
										ref: lt,
										type: "file",
										accept: "application/json",
										style: { display: "none" },
										onChange: (e) => {
											Dt(e.target.files?.[0]), e.target.value = "";
										}
									})
								]
							})]
						}),
						i.length === 0 ? /* @__PURE__ */ (0, z.jsx)("div", {
							className: "sp-card",
							children: /* @__PURE__ */ (0, z.jsx)("p", {
								className: "sp-muted",
								style: {
									textAlign: "center",
									padding: "10px 4px"
								},
								children: "还没有监控规则。打开目标网页，点上方「圈选网页」「宽屏抓包」或选用下方场景模板即可 10 秒建好。"
							})
						}) : i.map((e) => {
							let t = o[e.id], n = t?.lastStatus === "auth_expired", r = t?.lastStatus === "error", i = t?.lastStatus === "skipped", a = !!(e.enabled && (e.scheduleEnabled || e.autoRefreshEnabled) && e.respectQuietHours && Ft), s = e.captureMode === "xhr" ? t?.lastXhrRequest ? `${t.lastXhrRequest.method} · 录制接口` : `${e.xhrMethod === "ANY" ? "XHR" : e.xhrMethod} · 接口 JSON` : e.captureMode === "list" ? "DOM Diff" : "DOM 元素", c = mn[e.conditionType] || e.conditionType, l = e.drilldownProfiles?.length || 0, u = l > 0 ? ` · ${l}分型` : "", d = e.scheduleEnabled ? ` · 每${e.scheduleIntervalMin}分巡检` : "", f = e.autoRefreshEnabled ? `${e.autoRefreshIntervalMin || 10}分刷新` : e.captureMode === "xhr" ? "接口监听" : "实时监听", p = e.enabled ? n || r || i || a ? "amber" : "green" : "";
							return /* @__PURE__ */ (0, z.jsxs)("article", {
								className: `sp-rule-card${n ? " auth-alert" : r || i ? " is-warn" : ""}`,
								children: [
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-rule-head",
										children: [/* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-rule-title-wrap",
											children: [/* @__PURE__ */ (0, z.jsx)("span", {
												className: `sp-diode ${p}`,
												"aria-hidden": "true"
											}), /* @__PURE__ */ (0, z.jsx)("span", {
												className: "sp-rule-name",
												title: e.name,
												children: e.name
											})]
										}), /* @__PURE__ */ (0, z.jsxs)("label", {
											className: "sp-toggle",
											title: e.enabled ? "规则已开启（点击暂停）" : "规则已暂停（点击开启）",
											children: [/* @__PURE__ */ (0, z.jsx)("input", {
												type: "checkbox",
												checked: e.enabled,
												onChange: () => void yt(e)
											}), /* @__PURE__ */ (0, z.jsx)("span", { className: "sp-toggle-track" })]
										})]
									}),
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-rule-strip",
										children: [/* @__PURE__ */ (0, z.jsxs)("span", {
											className: "sp-rule-strip-left",
											children: [
												/* @__PURE__ */ (0, z.jsx)("strong", { children: s }),
												" · ",
												c,
												u,
												d
											]
										}), /* @__PURE__ */ (0, z.jsx)("span", {
											className: `sp-rule-strip-right${e.autoRefreshEnabled ? " is-amber" : ""}`,
											children: f
										})]
									}),
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-rule-reading",
										title: t?.lastText || e.urlPattern,
										children: [/* @__PURE__ */ (0, z.jsxs)("span", {
											className: "sp-rule-reading-left",
											children: [
												t?.lastItems && t.lastItems.length > 0 ? /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [
													"当前 ",
													/* @__PURE__ */ (0, z.jsx)("strong", { children: t.lastItems.length }),
													" 项"
												] }) : t?.lastText ? /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: ["值 ", t.lastText.slice(0, 18)] }) : e.urlPattern || "任意页面",
												" · ",
												hn(t?.lastCheckedAt)
											]
										}), n ? /* @__PURE__ */ (0, z.jsx)("span", {
											className: "sp-rule-reading-right err",
											children: "登录态过期"
										}) : r ? /* @__PURE__ */ (0, z.jsx)("span", {
											className: "sp-rule-reading-right warn",
											children: "检测异常"
										}) : i ? /* @__PURE__ */ (0, z.jsx)("span", {
											className: "sp-rule-reading-right warn",
											children: "已跳过"
										}) : a ? /* @__PURE__ */ (0, z.jsx)("span", {
											className: "sp-rule-reading-right warn",
											children: "免打扰暂停"
										}) : /* @__PURE__ */ (0, z.jsxs)("span", {
											className: "sp-rule-reading-right ok",
											children: [
												"触发 ",
												t?.triggerCount || 0,
												" 次"
											]
										})]
									}),
									t?.lastError && /* @__PURE__ */ (0, z.jsx)("div", {
										className: `sp-rule-error${i ? " is-warn" : ""}`,
										children: t.lastError
									}),
									/* @__PURE__ */ (0, z.jsxs)("div", {
										className: "sp-rule-foot",
										children: [/* @__PURE__ */ (0, z.jsxs)("button", {
											type: "button",
											className: "sp-flat-act is-primary",
											disabled: ue === e.id,
											onClick: () => void wt(e.id),
											children: [/* @__PURE__ */ (0, z.jsx)(Xe, { size: 10 }), ue === e.id ? "检测中…" : "立即检测"]
										}), /* @__PURE__ */ (0, z.jsxs)("div", {
											className: "sp-row",
											style: { gap: 8 },
											children: [/* @__PURE__ */ (0, z.jsx)("button", {
												type: "button",
												className: "sp-flat-act",
												onClick: () => {
													A(!1), O(e);
												},
												children: "编辑"
											}), /* @__PURE__ */ (0, z.jsx)("button", {
												type: "button",
												className: "sp-flat-act is-danger",
												onClick: () => void bt(e.id),
												children: "删除"
											})]
										})]
									})
								]
							}, e.id);
						}),
						/* @__PURE__ */ (0, z.jsx)(gt, {
							rules: c,
							states: d,
							pickedElement: oe,
							onClearPicked: () => j(null),
							onStartPicker: (e) => void mt(e),
							onSaveRule: xt,
							onToggleRule: St,
							onDeleteRule: Ct,
							onFlash: B
						}),
						/* @__PURE__ */ (0, z.jsxs)("details", {
							className: "sp-preset-disclosure",
							open: i.length === 0,
							children: [/* @__PURE__ */ (0, z.jsxs)("summary", { children: [/* @__PURE__ */ (0, z.jsxs)("span", { children: [
								"场景快速模板（",
								w.length,
								"）"
							] }), /* @__PURE__ */ (0, z.jsx)("span", {
								style: {
									fontSize: 12,
									color: "var(--muted)"
								},
								children: "列表 · 价格 · 接口"
							})] }), /* @__PURE__ */ (0, z.jsx)("div", {
								className: "sp-preset-grid",
								children: w.map((e) => /* @__PURE__ */ (0, z.jsxs)("button", {
									type: "button",
									className: "sp-preset-card",
									onClick: () => void _t(e.id),
									children: [
										/* @__PURE__ */ (0, z.jsx)("span", {
											className: "sp-preset-tag",
											children: e.badge
										}),
										/* @__PURE__ */ (0, z.jsx)("span", {
											className: "sp-preset-title",
											children: e.title
										}),
										/* @__PURE__ */ (0, z.jsx)("span", {
											className: "sp-preset-desc",
											children: e.description
										})
									]
								}, e.id))
							})]
						})
					] })),
					e === "scrape" && /* @__PURE__ */ (0, z.jsx)(pn, {
						settings: n,
						targets: C,
						defaultSessionKey: n.defaultClipSessionKey,
						defaultBot: n.defaultClipBot || C?.bots?.find((e) => e.slug === "web-sentinel" || e.id === "plugin-bot-web-sentinel")?.slug || "",
						pickedElement: oe,
						onClearPicked: () => j(null),
						onStartPicker: (e) => void mt(e),
						onFlash: B
					}),
					e === "logs" && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-section-head",
						children: [/* @__PURE__ */ (0, z.jsxs)("div", {
							className: "sp-section-label",
							children: [/* @__PURE__ */ (0, z.jsx)("span", { children: "变更与触发日志" }), /* @__PURE__ */ (0, z.jsx)("span", {
								className: "sp-count-box",
								children: ee.length
							})]
						}), ee.length > 0 && /* @__PURE__ */ (0, z.jsx)("button", {
							type: "button",
							className: "sp-flat-act is-danger",
							onClick: async () => {
								await Te(), te([]), B("info", "已清空本地记录");
							},
							children: "清空记录"
						})]
					}), ee.length === 0 ? /* @__PURE__ */ (0, z.jsx)("div", {
						className: "sp-card",
						children: /* @__PURE__ */ (0, z.jsx)("p", {
							className: "sp-muted",
							style: {
								textAlign: "center",
								padding: "14px 4px"
							},
							children: "暂无捕获记录。当监控网页发生变化或执行快捷投喂时，会实时沉淀在这里。"
						})
					}) : ee.map((e) => /* @__PURE__ */ (0, z.jsxs)("article", {
						className: `sp-rule-card${e.authExpired ? " auth-alert" : ""}`,
						children: [
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row-between",
								children: [/* @__PURE__ */ (0, z.jsx)("strong", {
									style: { fontSize: 13.5 },
									children: e.ruleName
								}), /* @__PURE__ */ (0, z.jsx)("span", {
									className: "sp-muted sp-mono",
									children: hn(e.timestamp)
								})]
							}),
							/* @__PURE__ */ (0, z.jsx)("div", {
								style: { fontSize: 13.5 },
								children: e.summary
							}),
							e.diff?.added_items?.length || e.diff?.removed_items?.length ? /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-diff-box",
								children: [e.diff.added_items?.map((e, t) => /* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-diff-add",
									children: ["+ ", e]
								}, `a-${t}`)), e.diff.removed_items?.map((e, t) => /* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-diff-rem",
									children: ["- ", e]
								}, `r-${t}`))]
							}) : null,
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-rule-foot",
								children: [/* @__PURE__ */ (0, z.jsx)("div", {
									className: "sp-pills",
									children: e.results.map((e, t) => /* @__PURE__ */ (0, z.jsxs)("span", {
										className: `sp-pill ${e.ok ? "green" : "danger"}`,
										title: e.detail,
										children: [
											e.channel,
											": ",
											e.ok ? "成功" : e.detail
										]
									}, t))
								}), e.pageUrl && /* @__PURE__ */ (0, z.jsxs)("button", {
									type: "button",
									className: "sp-flat-act is-primary",
									onClick: () => void chrome.tabs.create({ url: e.pageUrl }),
									children: ["原网页 ", /* @__PURE__ */ (0, z.jsx)(ct, { size: 11 })]
								})]
							})
						]
					}, e.id))] }),
					e === "clip" && /* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-card",
						children: [
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row-between",
								children: [/* @__PURE__ */ (0, z.jsx)("strong", {
									className: "sp-section-title",
									children: "当前网页快捷投喂"
								}), /* @__PURE__ */ (0, z.jsx)("button", {
									type: "button",
									className: "sp-btn sm",
									onClick: () => void Ot(),
									children: "读取当前页/选区"
								})]
							}),
							/* @__PURE__ */ (0, z.jsx)("p", {
								className: "sp-muted",
								children: "将当前浏览的详情页、报错页或网页选区，连同可见画面截图一键送到星序 Agent、待我决策或微信/钉钉/Telegram。"
							}),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "附言 / 指令（可选）"
								}), /* @__PURE__ */ (0, z.jsx)("input", {
									className: "sp-input",
									value: I,
									onChange: (e) => L(e.target.value),
									placeholder: "例如：帮我总结当前页面的关键信息与异常点"
								})]
							}),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "投喂内容"
								}), /* @__PURE__ */ (0, z.jsx)("textarea", {
									className: "sp-textarea",
									style: { minHeight: 86 },
									value: me,
									onChange: (e) => F(e.target.value),
									placeholder: "点右上角「读取当前页/选区」，或直接粘贴文本"
								})]
							}),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "目标动作"
								}), /* @__PURE__ */ (0, z.jsxs)("select", {
									className: "sp-select",
									value: he,
									onChange: (e) => Oe(e.target.value),
									children: [
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "agent",
											children: "发给星序 Agent / 专才 Bot"
										}),
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "todo",
											children: "写入「待我决策」个人待办"
										}),
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "im",
											children: "转发到微信 / 钉钉 / Telegram"
										})
									]
								})]
							}),
							he === "agent" && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [
								/* @__PURE__ */ (0, z.jsxs)("select", {
									className: "sp-select",
									value: ke,
									onChange: (e) => Ae(e.target.value),
									children: [
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "existing",
											children: "发到已有会话"
										}),
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "new_session",
											children: "新建 Agent 会话"
										}),
										/* @__PURE__ */ (0, z.jsx)("option", {
											value: "bot",
											children: "派单给专才 Bot"
										})
									]
								}),
								ke === "existing" && /* @__PURE__ */ (0, z.jsxs)("select", {
									className: "sp-select",
									value: je,
									onChange: (e) => Me(e.target.value),
									children: [/* @__PURE__ */ (0, z.jsx)("option", {
										value: "",
										children: "选择星序会话"
									}), (C?.sessions || []).map((e) => /* @__PURE__ */ (0, z.jsxs)("option", {
										value: e.key,
										children: [
											e.title,
											" (",
											e.agent_id,
											")"
										]
									}, e.key))]
								}),
								ke === "new_session" && /* @__PURE__ */ (0, z.jsxs)("select", {
									className: "sp-select",
									value: Ne,
									onChange: (e) => Pe(e.target.value),
									children: [/* @__PURE__ */ (0, z.jsx)("option", {
										value: "",
										children: "选择 Agent"
									}), (C?.agents || []).map((e) => /* @__PURE__ */ (0, z.jsx)("option", {
										value: e.id,
										children: e.name
									}, e.id))]
								}),
								ke === "bot" && /* @__PURE__ */ (0, z.jsxs)("select", {
									className: "sp-select",
									value: Fe,
									onChange: (e) => Ie(e.target.value),
									children: [/* @__PURE__ */ (0, z.jsx)("option", {
										value: "",
										children: "选择 Bot"
									}), (C?.bots || []).map((e) => /* @__PURE__ */ (0, z.jsx)("option", {
										value: e.slug || e.id,
										children: e.name
									}, e.id))]
								})
							] }),
							he === "im" && /* @__PURE__ */ (0, z.jsxs)("select", {
								className: "sp-select",
								value: Le,
								onChange: (e) => ze(e.target.value),
								children: [
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "",
										children: "默认在线通道"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "wechat",
										children: "微信"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "dingtalk",
										children: "钉钉"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "telegram",
										children: "Telegram"
									}),
									/* @__PURE__ */ (0, z.jsx)("option", {
										value: "all",
										children: "全部在线通道"
									})
								]
							}),
							/* @__PURE__ */ (0, z.jsxs)("label", {
								className: "sp-check",
								children: [/* @__PURE__ */ (0, z.jsx)("input", {
									type: "checkbox",
									checked: We,
									onChange: (e) => Ze(e.target.checked)
								}), /* @__PURE__ */ (0, z.jsx)("span", { children: "附带当前可见网页截图" })]
							}),
							/* @__PURE__ */ (0, z.jsxs)("button", {
								type: "button",
								className: "sp-btn accent full",
								disabled: Qe,
								onClick: () => void kt(),
								children: [
									/* @__PURE__ */ (0, z.jsx)(dt, { size: 12 }),
									" ",
									Qe ? "正在发送…" : "立即投喂到星序"
								]
							})
						]
					}),
					e === "settings" && /* @__PURE__ */ (0, z.jsxs)(z.Fragment, { children: [/* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-card",
						children: [
							/* @__PURE__ */ (0, z.jsx)("h3", {
								className: "sp-section-title",
								children: "星序服务连接"
							}),
							/* @__PURE__ */ (0, z.jsx)("p", {
								className: "sp-muted",
								children: "请打开星序「网页哨兵」页面复制服务地址与配对 Token。"
							}),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "星序服务地址"
								}), /* @__PURE__ */ (0, z.jsx)("input", {
									className: "sp-input sp-mono",
									value: n.serverUrl,
									onChange: (e) => r((t) => ({
										...t,
										serverUrl: e.target.value
									})),
									placeholder: "http://127.0.0.1:30001"
								})]
							}),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "配对 Token（wsnt_...）"
								}), /* @__PURE__ */ (0, z.jsx)("input", {
									type: "password",
									className: "sp-input sp-mono",
									value: n.pairingToken,
									onChange: (e) => r((t) => ({
										...t,
										pairingToken: e.target.value
									})),
									placeholder: "粘贴星序「网页哨兵」生成的 Token"
								})]
							}),
							/* @__PURE__ */ (0, z.jsx)("button", {
								type: "button",
								className: "sp-btn accent full",
								disabled: nt,
								onClick: () => void Mt(),
								children: nt ? "连接并同步中…" : "保存设置并测试连接"
							}),
							C && /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-pills",
								children: [
									/* @__PURE__ */ (0, z.jsxs)("span", {
										className: "sp-pill green",
										children: ["Agent: ", C.agents.length]
									}),
									/* @__PURE__ */ (0, z.jsxs)("span", {
										className: "sp-pill blue",
										children: ["会话: ", C.sessions.length]
									}),
									/* @__PURE__ */ (0, z.jsxs)("span", {
										className: "sp-pill violet",
										children: ["Bot: ", C.bots.length]
									}),
									/* @__PURE__ */ (0, z.jsxs)("span", {
										className: "sp-pill",
										children: [
											"IM: ",
											C.im_channels.filter((e) => e.ready).length,
											" 在线"
										]
									})
								]
							}),
							/* @__PURE__ */ (0, z.jsx)("div", { className: "sp-divider" }),
							/* @__PURE__ */ (0, z.jsx)("div", {
								className: "sp-row-between",
								children: /* @__PURE__ */ (0, z.jsxs)("span", {
									className: "sp-muted",
									children: ["配置同步（不含连接配对与日志）：", it?.revision ? `v${it.revision} · ${hn(it.syncedAt)}` : "尚未同步"]
								})
							}),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-row",
								children: [/* @__PURE__ */ (0, z.jsx)("button", {
									type: "button",
									className: "sp-btn",
									disabled: ot || !n.pairingToken.trim(),
									onClick: () => void jt("auto"),
									children: ot ? "同步中…" : "立即同步"
								}), /* @__PURE__ */ (0, z.jsx)("button", {
									type: "button",
									className: "sp-btn",
									disabled: ot || !n.pairingToken.trim(),
									onClick: () => void jt("pull"),
									children: "从星序拉取覆盖"
								})]
							})
						]
					}), /* @__PURE__ */ (0, z.jsxs)("div", {
						className: "sp-card",
						children: [
							/* @__PURE__ */ (0, z.jsx)("h3", {
								className: "sp-section-title",
								children: "免打扰时段 & 全局脱敏"
							}),
							/* @__PURE__ */ (0, z.jsxs)("label", {
								className: "sp-check",
								children: [/* @__PURE__ */ (0, z.jsx)("input", {
									type: "checkbox",
									checked: n.quietHoursEnabled,
									onChange: (e) => r((t) => ({
										...t,
										quietHoursEnabled: e.target.checked
									}))
								}), /* @__PURE__ */ (0, z.jsx)("span", { children: "启用夜间免打扰（期间不推送通知）" })]
							}),
							n.quietHoursEnabled && /* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field-grid",
								children: [/* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-field",
									children: [/* @__PURE__ */ (0, z.jsx)("label", {
										className: "sp-label",
										children: "免打扰开始"
									}), /* @__PURE__ */ (0, z.jsx)("input", {
										type: "time",
										className: "sp-input sp-mono",
										value: n.quietStart,
										onChange: (e) => r((t) => ({
											...t,
											quietStart: e.target.value
										}))
									})]
								}), /* @__PURE__ */ (0, z.jsxs)("div", {
									className: "sp-field",
									children: [/* @__PURE__ */ (0, z.jsx)("label", {
										className: "sp-label",
										children: "免打扰结束"
									}), /* @__PURE__ */ (0, z.jsx)("input", {
										type: "time",
										className: "sp-input sp-mono",
										value: n.quietEnd,
										onChange: (e) => r((t) => ({
											...t,
											quietEnd: e.target.value
										}))
									})]
								})]
							}),
							/* @__PURE__ */ (0, z.jsxs)("label", {
								className: "sp-check",
								children: [/* @__PURE__ */ (0, z.jsx)("input", {
									type: "checkbox",
									checked: n.workdaysOnly,
									onChange: (e) => r((t) => ({
										...t,
										workdaysOnly: e.target.checked
									}))
								}), /* @__PURE__ */ (0, z.jsx)("span", { children: "仅工作日（周一至周五）巡检提醒" })]
							}),
							/* @__PURE__ */ (0, z.jsx)("div", { className: "sp-divider" }),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "右键菜单默认投喂会话"
								}), /* @__PURE__ */ (0, z.jsxs)("select", {
									className: "sp-select",
									value: n.defaultClipSessionKey,
									onChange: (e) => r((t) => ({
										...t,
										defaultClipSessionKey: e.target.value
									})),
									children: [/* @__PURE__ */ (0, z.jsx)("option", {
										value: "",
										children: "未指定（需先同步会话）"
									}), (C?.sessions || []).map((e) => /* @__PURE__ */ (0, z.jsxs)("option", {
										value: e.key,
										children: [
											e.title,
											" (",
											e.agent_id,
											")"
										]
									}, e.key))]
								})]
							}),
							/* @__PURE__ */ (0, z.jsxs)("div", {
								className: "sp-field",
								children: [/* @__PURE__ */ (0, z.jsx)("label", {
									className: "sp-label",
									children: "全局脱敏正则（每行一条）"
								}), /* @__PURE__ */ (0, z.jsx)("textarea", {
									className: "sp-textarea",
									value: et,
									onChange: (e) => tt(e.target.value)
								})]
							}),
							/* @__PURE__ */ (0, z.jsx)("button", {
								type: "button",
								className: "sp-btn full",
								onClick: () => void Mt(),
								children: "保存偏好设置"
							})
						]
					})] })
				]
			}),
			/* @__PURE__ */ (0, z.jsxs)("footer", {
				className: "sp-footer-bar",
				children: [/* @__PURE__ */ (0, z.jsxs)("span", {
					className: "sp-footer-left",
					children: [/* @__PURE__ */ (0, z.jsx)("span", { className: `sp-diode ${ie ? "green" : "amber"}` }), /* @__PURE__ */ (0, z.jsx)("span", { children: V })]
				}), /* @__PURE__ */ (0, z.jsx)("span", { children: "ASTRORDER ET66" })]
			})
		]
	});
}
// extensions/web-sentinel/src/sidepanel/main.tsx
var bn = new URLSearchParams(window.location.search).get("mode") === "xhr-picker", xn = document.getElementById("root");
xn && (0, u.createRoot)(xn).render(/* @__PURE__ */ (0, z.jsx)(l.StrictMode, { children: bn ? /* @__PURE__ */ (0, z.jsx)(cn, {}) : /* @__PURE__ */ (0, z.jsx)(yn, {}) }));
