/**
 * Runs in the page MAIN world at document_start to:
 * 1. Passively mirror JSON responses (plus request method/headers/body) from fetch()
 *    and XMLHttpRequest to the isolated content script for monitoring & API protocol recording.
 * 2. Execute page-origin API replay fetch requests on demand (reusing live cookies & origin)
 *    for 50-100x faster pagination scraping without DOM rendering.
 * Strictly non-invasive: never blocks, delays, or alters host page network requests.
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
  //    Otherwise host-page calls such as window.addEventListener('unload', ...)
  //    pass through our extension's stack frame and cause Chrome/Edge to attribute
  //    "Permissions policy violation: unload is not allowed in this document."
  //    to our extension's error log. Because this script runs at document_start
  //    before any host script, a single early capture listener calling
  //    stopImmediatePropagation() suppresses all subsequent host beforeunload
  //    handlers during the bypass window without touching native globals.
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
    'content-length',
    'user-agent',
    'connection',
    'accept-encoding',
  ])

  function sanitizeHeaders(raw: Record<string, string>): Record<string, string> {
    const out: Record<string, string> = {}
    for (const [k, v] of Object.entries(raw)) {
      const lk = k.toLowerCase().trim()
      if (!lk || FORBIDDEN_HEADERS.has(lk) || lk.startsWith('sec-') || lk.startsWith('proxy-')) continue
      if (typeof v === 'string' && v.length < 2048) {
        out[k] = v
      }
    }
    return out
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
    if (typeof body === 'string') return body.slice(0, MAX_REQ_BODY_CHARS)
    if (body instanceof URLSearchParams) return body.toString().slice(0, MAX_REQ_BODY_CHARS)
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
    const payload = {
      __astrorderSentinelNetActivity: 1,
      phase,
      method: (method || 'GET').toUpperCase(),
      url: url || '',
      status,
      ok,
      snippet: snippet ? snippet.slice(0, MAX_ACTIVITY_SNIPPET_CHARS) : '',
      ...(reqId ? { reqId } : {}),
    }
    try {
      window.postMessage(payload, '*')
    } catch {
      // Ignore postMessage failures in sandboxed frames
    }
    try {
      if (window.top && window.top !== window && window.top.location?.origin === window.location.origin) {
        window.top.postMessage(payload, '*')
      }
    } catch {
      // Cross-origin top frame: ignore safely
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
    try {
      window.postMessage(
        {
          __astrorderSentinelNet: 1,
          url,
          method: (method || 'GET').toUpperCase(),
          requestHeaders: requestHeaders || {},
          requestBody: requestBody || '',
          status,
          bodyText,
        },
        '*',
      )
    } catch {
      // Ignore postMessage failures in sandboxed frames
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
        const shouldEmitJson = !(status === 401 || status === 403) && looksJson(contentType)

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
          const rawText = readableType
            ? this.responseType === 'json'
              ? JSON.stringify(this.response ?? null)
              : typeof this.responseText === 'string'
                ? this.responseText
                : ''
            : ''
          snippet = rawText
          if (meta) {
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

  // 3. On-demand API Replay Executor (runs inside MAIN world with authentic cookies & origin)
  window.addEventListener('message', (event: MessageEvent) => {
    if (event.source !== window) return
    const req = event.data as {
      __astrorderSentinelReplayReq?: number
      reqId?: string
      url?: string
      method?: string
      headers?: Record<string, string>
      body?: string
    } | null
    if (!req || req.__astrorderSentinelReplayReq !== 1 || !req.reqId || !req.url) return

    const reqId = req.reqId
    void (async () => {
      try {
        const upperMethod = String(req.method || 'GET').toUpperCase()
        const safeMethod = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].includes(upperMethod) ? upperMethod : 'GET'
        const init: RequestInit = {
          method: safeMethod,
          credentials: 'include',
          headers: sanitizeHeaders(req.headers || {}),
        }
        if (safeMethod !== 'GET' && req.body !== undefined) {
          init.body = req.body
        }
        const resp = await origFetch.call(window, req.url!, init)
        const text = await resp.text()
        window.postMessage(
          {
            __astrorderSentinelReplayRes: 1,
            reqId,
            ok: resp.ok,
            status: resp.status,
            text: text.slice(0, MAX_BODY_CHARS),
          },
          '*',
        )
      } catch (err) {
        window.postMessage(
          {
            __astrorderSentinelReplayRes: 1,
            reqId,
            ok: false,
            status: 0,
            text: '',
            error: err instanceof Error ? err.message : String(err),
          },
          '*',
        )
      }
    })()
  })
})()

export {}
