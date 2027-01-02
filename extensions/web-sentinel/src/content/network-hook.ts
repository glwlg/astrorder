/**
 * Runs in the page MAIN world at document_start to:
 * 1. Passively mirror sanitized JSON responses (strictly stripping auth/session/token headers
 *    and credentials) from fetch() and XMLHttpRequest to the isolated content script over a
 *    private MessageChannel port when capture is explicitly enabled for this tab.
 * 2. Execute page-origin API replay fetch requests on demand (only over the private bridge port,
 *    reusing live cookies & origin) for fast pagination scraping without DOM rendering.
 * Strictly non-invasive: never blocks, delays, or alters host page network requests, and never
 * broadcasts sensitive headers or full API bodies to window.postMessage('*').
 */
;(() => {
  const FLAG = '__ASTRORDER_WEB_SENTINEL_NET_HOOKED__'
  const BYPASS_UNTIL_KEY = '__ASTRORDER_SENTINEL_BYPASS_BEFOREUNLOAD_UNTIL__'
  const w = window as unknown as Record<string, unknown>
  if (w[FLAG]) return
  w[FLAG] = true

  // 0. Scoped beforeunload bypass: ONLY active during the brief window set by
  //    Web Sentinel right before an automated background tab reload. Normal user
  //    navigation / closing tabs with unsaved changes remains 100% protected.
  //    IMPORTANT: Do NOT monkey-patch window.addEventListener / removeEventListener!
  const isBeforeUnloadBypassActive = (): boolean => {
    const until = Number(w[BYPASS_UNTIL_KEY] || 0)
    return until > 0 && Date.now() < until
  }

  try {
    window.addEventListener(
      'beforeunload',
      (event: BeforeUnloadEvent) => {
        if (!isBeforeUnloadBypassActive()) return
        event.stopImmediatePropagation()
      },
      { capture: true },
    )
  } catch {
    // Never break host page window listeners
  }

  const MAX_BODY_CHARS = 512 * 1024
  const MAX_EARLY_BODY_CHARS = 64 * 1024
  const MAX_EARLY_BUFFER = 12
  const MAX_REQ_BODY_CHARS = 32 * 1024
  const MAX_ACTIVITY_SNIPPET_CHARS = 600
  const MUTATION_METHODS = new Set(['POST', 'PUT', 'PATCH', 'DELETE'])
  const FRAME_ACTIVITY_PREFIX = Math.random().toString(36).slice(2, 6)
  let activitySeq = 0

  const FORBIDDEN_HEADERS = new Set([
    'host',
    'origin',
    'referer',
    'cookie',
    'set-cookie',
    'authorization',
    'proxy-authorization',
    'www-authenticate',
    'content-length',
    'user-agent',
    'connection',
    'accept-encoding',
  ])

  const SENSITIVE_HEADER_RE =
    /^(?:authorization|proxy-authorization|www-authenticate|cookie|set-cookie|x-.*(?:token|key|secret|auth|session|cookie|sig|sign|pass|cred).*|.*(?:api[-_]?key|auth[-_]?token|access[-_]?token|refresh[-_]?token|csrf[-_]?token|xsrf[-_]?token|session[-_]?id|session[-_]?token|private[-_]?token|bearer|secret|password|credential).*)$/i

  const SENSITIVE_HEADER_VALUE_RE =
    /^(?:bearer|basic|digest|token)\s+\S+|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}/i

  const SENSITIVE_QUERY_KEYS = new Set([
    'token',
    'access_token',
    'refresh_token',
    'id_token',
    'auth_token',
    'api_key',
    'apikey',
    'secret',
    'client_secret',
    'password',
    'passwd',
    'pwd',
    'auth',
    'authorization',
    'session_id',
    'sessionid',
    'session_token',
    'ticket',
    'signature',
    'sig',
  ])

  const SENSITIVE_JSON_FIELD_RE =
    /("(?:password|passwd|pwd|secret|client_secret|api_key|apiKey|apikey|access_token|accessToken|refresh_token|refreshToken|id_token|idToken|auth_token|authToken|session_token|sessionToken|private_key|privateKey|csrf_token|csrfToken|xsrf_token|xsrfToken|authorization|cookie|credential)"\s*:\s*)"([^"\\]*(?:\\.[^"\\]*)*)"/gi

  const SENSITIVE_FORM_FIELD_RE =
    /(^|[&\n])(password|passwd|pwd|secret|client_secret|api_key|apikey|access_token|refresh_token|id_token|auth_token|session_token|csrf_token|xsrf_token|authorization|cookie|token)=([^&\n]*)/gi

  const BEARER_INLINE_RE = /\b(Bearer\s+)[A-Za-z0-9._~+/=-]{8,}/gi
  const JWT_INLINE_RE = /\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b/g

  // Private MessageChannel bridge established by the isolated content script (content.ts).
  // When connected, all network events & API replays flow solely over bridgePort (never visible
  // to host-page window.addEventListener('message') listeners).
  let bridgePort: MessagePort | null = null
  let bodyCaptureEnabled = false

  type SanitizedNetEvent = {
    __astrorderSentinelNet: 1
    url: string
    method: string
    requestHeaders: Record<string, string>
    requestBody: string
    status: number
    bodyText: string
  }
  const earlyNetBuffer: SanitizedNetEvent[] = []

  function getSafeTargetOrigin(): string | null {
    try {
      const origin = window.location?.origin
      if (!origin || origin === 'null') return null
      return origin
    } catch {
      return null
    }
  }

  function sanitizeHeaders(raw: Record<string, string>): Record<string, string> {
    const out: Record<string, string> = {}
    for (const [k, v] of Object.entries(raw)) {
      const lk = k.toLowerCase().trim()
      if (
        !lk ||
        FORBIDDEN_HEADERS.has(lk) ||
        lk.startsWith('sec-') ||
        lk.startsWith('proxy-') ||
        SENSITIVE_HEADER_RE.test(lk)
      ) {
        continue
      }
      if (typeof v === 'string' && v.length < 2048) {
        if (SENSITIVE_HEADER_VALUE_RE.test(v.trim())) {
          continue
        }
        out[k] = v
      }
    }
    return out
  }

  function sanitizeUrl(rawUrl: string): string {
    if (!rawUrl) return ''
    try {
      const parsed = new URL(rawUrl, window.location.href)
      if (parsed.username || parsed.password) {
        parsed.username = ''
        parsed.password = ''
      }
      let changed = false
      for (const key of Array.from(parsed.searchParams.keys())) {
        if (SENSITIVE_QUERY_KEYS.has(key.toLowerCase())) {
          parsed.searchParams.set(key, '[REDACTED]')
          changed = true
        }
      }
      if (changed || parsed.username || parsed.password) {
        return parsed.href
      }
      return parsed.href
    } catch {
      return rawUrl
    }
  }

  function sanitizeTextPayload(raw: string): string {
    if (!raw) return ''
    return raw
      .replace(SENSITIVE_JSON_FIELD_RE, '$1"[REDACTED]"')
      .replace(SENSITIVE_FORM_FIELD_RE, '$1$2=[REDACTED]')
      .replace(BEARER_INLINE_RE, '$1[REDACTED]')
      .replace(JWT_INLINE_RE, '[REDACTED_JWT]')
  }

  function extractHeadersFromInit(headers?: HeadersInit): Record<string, string> {
    const raw: Record<string, string> = {}
    if (!headers) return raw
    try {
      if (headers instanceof Headers) {
        headers.forEach((v, k) => {
          raw[k] = v
        })
      } else if (Array.isArray(headers)) {
        for (const [k, v] of headers) {
          if (k) raw[String(k)] = String(v)
        }
      } else if (typeof headers === 'object') {
        for (const [k, v] of Object.entries(headers)) {
          if (k && v !== undefined) raw[k] = String(v)
        }
      }
    } catch {
      // ignore
    }
    return sanitizeHeaders(raw)
  }

  function stringifyReqBody(body: unknown): string {
    if (!body) return ''
    if (typeof body === 'string') return sanitizeTextPayload(body.slice(0, MAX_REQ_BODY_CHARS))
    if (body instanceof URLSearchParams) return sanitizeTextPayload(body.toString().slice(0, MAX_REQ_BODY_CHARS))
    return ''
  }

  function emitActivity(
    phase: 'start' | 'end',
    method: string,
    url: string,
    status = 0,
    ok = false,
    snippet = '',
    reqId = '',
  ) {
    const safeSnippet = snippet ? sanitizeTextPayload(snippet.slice(0, MAX_ACTIVITY_SNIPPET_CHARS)) : ''
    const payload = {
      __astrorderSentinelNetActivity: 1,
      phase,
      method: (method || 'GET').toUpperCase(),
      url: sanitizeUrl(url || ''),
      status,
      ok,
      snippet: safeSnippet,
      ...(reqId ? { reqId } : {}),
    }
    if (bridgePort) {
      try {
        bridgePort.postMessage(payload)
      } catch {
        // Ignore closed port errors
      }
      return
    }
    const targetOrigin = getSafeTargetOrigin()
    if (!targetOrigin) return
    try {
      window.postMessage(payload, targetOrigin)
    } catch {
      // Ignore postMessage failures in sandboxed frames
    }
  }

  function resolveAbsoluteUrl(rawUrl: string): string {
    if (!rawUrl) return ''
    if (/^https?:\/\//i.test(rawUrl)) return rawUrl
    try {
      return new URL(rawUrl, window.location.href).href
    } catch {
      return rawUrl
    }
  }

  function emit(
    url: string,
    method: string,
    status: number,
    bodyText: string,
    requestHeaders?: Record<string, string>,
    requestBody?: string,
  ) {
    if (!url) return
    if (bodyText.length > MAX_BODY_CHARS) return

    const sanitizedEvent: SanitizedNetEvent = {
      __astrorderSentinelNet: 1,
      url: sanitizeUrl(url),
      method: (method || 'GET').toUpperCase(),
      requestHeaders: sanitizeHeaders(requestHeaders || {}),
      requestBody: sanitizeTextPayload(requestBody || ''),
      status,
      bodyText: sanitizeTextPayload(bodyText),
    }

    // Never broadcast full response bodies or request metadata to MAIN-world window.postMessage('*').
    // Deliver strictly over the private MessageChannel port only when capture is enabled.
    if (bridgePort) {
      if (!bodyCaptureEnabled) return
      try {
        bridgePort.postMessage(sanitizedEvent)
      } catch {
        // Ignore closed port errors
      }
      return
    }

    // Before isolated content script connects at document_idle, retain only a small bounded
    // sanitized ring buffer in closure memory (zero window.postMessage exposure).
    if (sanitizedEvent.bodyText.length <= MAX_EARLY_BODY_CHARS) {
      earlyNetBuffer.push(sanitizedEvent)
      if (earlyNetBuffer.length > MAX_EARLY_BUFFER) {
        earlyNetBuffer.shift()
      }
    }
  }

  function looksJson(contentType: string | null, bodySnippet?: string): boolean {
    const ct = (contentType || '').toLowerCase()
    if (ct.includes('json') || ct.includes('javascript')) return true
    const trimmed = (bodySnippet || '').trim()
    return trimmed.startsWith('{') || trimmed.startsWith('[')
  }

  // 1. Wrap window.fetch
  const origFetch = window.fetch
  if (typeof origFetch === 'function') {
    window.fetch = async function (input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
      const reqUrl =
        typeof input === 'string'
          ? input
          : input instanceof URL
            ? input.href
            : input?.url || ''
      const method = (
        init?.method ||
        (typeof input === 'object' && input && 'method' in input ? input.method : 'GET') ||
        'GET'
      ).toUpperCase()
      const resolvedReqUrl = resolveAbsoluteUrl(reqUrl)
      const reqHeaders = extractHeadersFromInit(
        init?.headers || (typeof input === 'object' && input && 'headers' in input ? input.headers : undefined),
      )
      const reqBody = stringifyReqBody(init?.body)
      const reqId = `f_${FRAME_ACTIVITY_PREFIX}_${++activitySeq}`
      emitActivity('start', method, resolvedReqUrl, 0, false, '', reqId)

      let response: Response
      try {
        response = await origFetch.apply(this, [input, init])
      } catch (err) {
        emitActivity(
          'end',
          method,
          resolvedReqUrl,
          0,
          false,
          err instanceof Error ? err.message : '',
          reqId,
        )
        throw err
      }

      let endEmitted = false
      const emitEndOnce = (finalUrl: string, status: number, ok: boolean, snippet: string) => {
        if (endEmitted) return
        endEmitted = true
        emitActivity('end', method, finalUrl, status, ok, snippet, reqId)
      }

      try {
        const finalUrl = resolveAbsoluteUrl(response.url || reqUrl)
        const status = response.status
        const respOk = typeof response.ok === 'boolean' ? response.ok : status >= 200 && status < 400
        const contentType = response.headers?.get?.('content-type') ?? null
        const ctLower = (contentType || '').toLowerCase()
        const isMutation = MUTATION_METHODS.has(method)
        const shouldReadForActivity =
          (isMutation || !respOk) &&
          !ctLower.includes('event-stream') &&
          !ctLower.includes('octet-stream')
        const shouldCaptureBody = !bridgePort || bodyCaptureEnabled
        const shouldEmitJson = shouldCaptureBody && !(status === 401 || status === 403) && looksJson(contentType)

        if (status === 401 || status === 403) {
          emit(finalUrl, method, status, '', reqHeaders, reqBody)
        }

        if (shouldReadForActivity || shouldEmitJson) {
          let clone: Response | null = null
          try {
            clone = typeof response.clone === 'function' ? response.clone() : null
          } catch {
            clone = null
          }
          if (clone) {
            if (!shouldReadForActivity) {
              emitEndOnce(finalUrl, status, respOk, '')
            }
            void (async () => {
              let text = ''
              try {
                text = await clone.text()
                if (shouldEmitJson && looksJson(contentType, text)) {
                  emit(finalUrl, method, status, text, reqHeaders, reqBody)
                }
              } catch {
                // Ignore body read failures
              } finally {
                emitEndOnce(finalUrl, status, respOk, text)
              }
            })()
          } else {
            emitEndOnce(finalUrl, status, respOk, '')
          }
        } else {
          emitEndOnce(finalUrl, status, respOk, '')
        }
      } catch {
        emitEndOnce(resolvedReqUrl, response.status || 0, Boolean(response.ok), '')
      }
      return response
    }
  }

  // 2. Wrap XMLHttpRequest
  const origOpen = XMLHttpRequest.prototype.open
  const origSetHeader = XMLHttpRequest.prototype.setRequestHeader
  const origSend = XMLHttpRequest.prototype.send
  const metaMap = new WeakMap<
    XMLHttpRequest,
    { url: string; method: string; headers: Record<string, string>; body: string }
  >()

  XMLHttpRequest.prototype.open = function (
    method: string,
    url: string | URL,
    asyncFlag?: boolean,
    username?: string | null,
    password?: string | null,
  ) {
    try {
      const resolvedUrl = new URL(String(url), window.location.href).href
      metaMap.set(this, { url: resolvedUrl, method: String(method || 'GET').toUpperCase(), headers: {}, body: '' })
    } catch {
      metaMap.set(this, { url: String(url), method: String(method || 'GET').toUpperCase(), headers: {}, body: '' })
    }
    return origOpen.call(this, method, url, asyncFlag ?? true, username ?? null, password ?? null)
  }

  XMLHttpRequest.prototype.setRequestHeader = function (name: string, value: string) {
    try {
      const meta = metaMap.get(this)
      if (meta && name) {
        meta.headers[name] = value
      }
    } catch {
      // ignore
    }
    return origSetHeader.call(this, name, value)
  }

  XMLHttpRequest.prototype.send = function (body?: Document | XMLHttpRequestBodyInit | null) {
    const reqId = `x_${FRAME_ACTIVITY_PREFIX}_${++activitySeq}`
    let startMethod = 'GET'
    let startUrl = ''
    try {
      const meta = metaMap.get(this)
      if (meta) {
        meta.body = stringifyReqBody(body)
        startMethod = meta.method
        startUrl = meta.url
      }
    } catch {
      // ignore
    }
    let endEmitted = false
    const emitXhrEndOnce = (method: string, finalUrl: string, status: number, ok: boolean, snippet: string) => {
      if (endEmitted) return
      endEmitted = true
      emitActivity('end', method, finalUrl, status, ok, snippet, reqId)
    }
    emitActivity('start', startMethod, startUrl, 0, false, '', reqId)
    this.addEventListener(
      'loadend',
      function () {
        let finalMethod = startMethod
        let finalUrl = startUrl
        let status = 0
        let ok = false
        let snippet = ''
        try {
          const meta = metaMap.get(this)
          finalMethod = meta?.method || startMethod
          finalUrl = this.responseURL || meta?.url || startUrl
          status = this.status
          ok = status >= 200 && status < 400
          const safeHeaders = meta ? sanitizeHeaders(meta.headers) : {}
          const readableType =
            this.responseType === '' || this.responseType === 'text' || this.responseType === 'json'
          const shouldCaptureBody = !bridgePort || bodyCaptureEnabled
          const isMutationOrErr = MUTATION_METHODS.has(finalMethod) || !ok
          const rawText =
            readableType && (shouldCaptureBody || isMutationOrErr)
              ? this.responseType === 'json'
                ? JSON.stringify(this.response ?? null)
                : typeof this.responseText === 'string'
                  ? this.responseText
                  : ''
              : ''
          snippet = isMutationOrErr ? rawText : ''
          if (meta && shouldCaptureBody) {
            if (status === 401 || status === 403) {
              emit(finalUrl, meta.method, status, '', safeHeaders, meta.body)
            } else if (readableType) {
              const ct = this.getResponseHeader('content-type')
              if (rawText && looksJson(ct, rawText)) {
                emit(finalUrl, meta.method, status, rawText, safeHeaders, meta.body)
              }
            }
          }
        } catch {
          // Never break host XHR
        } finally {
          emitXhrEndOnce(finalMethod, finalUrl, status, ok, snippet)
        }
      },
      { once: true },
    )
    try {
      return origSend.call(this, body)
    } catch (err) {
      emitXhrEndOnce(startMethod, startUrl, 0, false, err instanceof Error ? err.message : '')
      throw err
    }
  }

  // 2.5. Non-invasive SPA history hook: notify isolated content script on pushState/replaceState
  //      so auto-click and watch rules re-match immediately when an SPA navigates without reload.
  function emitRouteChange() {
    const payload = { __astrorderSentinelRouteChange: 1 }
    if (bridgePort) {
      try {
        bridgePort.postMessage(payload)
      } catch {
        // Ignore closed port errors
      }
      return
    }
    const targetOrigin = getSafeTargetOrigin()
    if (!targetOrigin) return
    try {
      window.postMessage(payload, targetOrigin)
    } catch {
      // Ignore postMessage failures in sandboxed frames
    }
  }

  try {
    const origPushState = window.history?.pushState
    if (typeof origPushState === 'function') {
      window.history.pushState = function (...args: Parameters<History['pushState']>) {
        const ret = origPushState.apply(this, args)
        emitRouteChange()
        return ret
      }
    }
    const origReplaceState = window.history?.replaceState
    if (typeof origReplaceState === 'function') {
      window.history.replaceState = function (...args: Parameters<History['replaceState']>) {
        const ret = origReplaceState.apply(this, args)
        emitRouteChange()
        return ret
      }
    }
  } catch {
    // Never break host page history APIs
  }

  // 3. Private MessageChannel bridge handshake & On-demand API Replay Executor
  function handlePrivatePortMessage(event: MessageEvent) {
    const msg = event.data as {
      __astrorderSentinelBridgeConfig?: number
      captureBodies?: boolean
      __astrorderSentinelReplayReq?: number
      reqId?: string
      url?: string
      method?: string
      headers?: Record<string, string>
      body?: string
    } | null
    if (!msg || typeof msg !== 'object') return

    if (msg.__astrorderSentinelBridgeConfig === 1) {
      bodyCaptureEnabled = Boolean(msg.captureBodies)
      if (bodyCaptureEnabled && bridgePort && earlyNetBuffer.length > 0) {
        const pending = earlyNetBuffer.splice(0, earlyNetBuffer.length)
        for (const ev of pending) {
          try {
            bridgePort.postMessage(ev)
          } catch {
            break
          }
        }
      } else if (!bodyCaptureEnabled) {
        earlyNetBuffer.length = 0
      }
      return
    }

    if (msg.__astrorderSentinelReplayReq !== 1 || !msg.reqId || !msg.url) return
    const reqId = msg.reqId
    const replyPort = bridgePort
    if (!replyPort) return

    void (async () => {
      try {
        const upperMethod = String(msg.method || 'GET').toUpperCase()
        const safeMethod = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].includes(upperMethod) ? upperMethod : 'GET'
        const init: RequestInit = {
          method: safeMethod,
          credentials: 'include',
          headers: sanitizeHeaders(msg.headers || {}),
        }
        if (safeMethod !== 'GET' && msg.body !== undefined) {
          init.body = msg.body
        }
        const resp = await origFetch.call(window, msg.url!, init)
        const text = await resp.text()
        replyPort.postMessage({
          __astrorderSentinelReplayRes: 1,
          reqId,
          ok: resp.ok,
          status: resp.status,
          text: sanitizeTextPayload(text.slice(0, MAX_BODY_CHARS)),
        })
      } catch (err) {
        replyPort.postMessage({
          __astrorderSentinelReplayRes: 1,
          reqId,
          ok: false,
          status: 0,
          text: '',
          error: err instanceof Error ? err.message : String(err),
        })
      }
    })()
  }

  window.addEventListener('message', (event: MessageEvent) => {
    if (event.source !== window) return
    const targetOrigin = getSafeTargetOrigin()
    if (!targetOrigin || event.origin !== targetOrigin) return
    const data = event.data as { __astrorderSentinelBridgeInit?: number; captureBodies?: boolean } | null
    if (!data || data.__astrorderSentinelBridgeInit !== 1) return
    const port = event.ports?.[0]
    if (!port) return

    if (bridgePort && bridgePort !== port) {
      try {
        bridgePort.close()
      } catch {
        // ignore
      }
    }
    bridgePort = port
    bodyCaptureEnabled = Boolean(data.captureBodies)
    bridgePort.onmessage = handlePrivatePortMessage
    try {
      bridgePort.start()
    } catch {
      // ignore
    }

    if (bodyCaptureEnabled && earlyNetBuffer.length > 0) {
      const pending = earlyNetBuffer.splice(0, earlyNetBuffer.length)
      for (const ev of pending) {
        try {
          bridgePort.postMessage(ev)
        } catch {
          break
        }
      }
    }
  })
})()

export {}
