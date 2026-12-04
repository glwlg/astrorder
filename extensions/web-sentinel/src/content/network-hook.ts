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
  const isBeforeUnloadBypassActive = (): boolean => {
    const until = Number(w[BYPASS_UNTIL_KEY] || 0)
    return until > 0 && Date.now() < until
  }

  try {
    const origWinAdd = window.addEventListener.bind(window)
    const origWinRemove = window.removeEventListener.bind(window)
    const beforeUnloadMap = new WeakMap<
      EventListenerOrEventListenerObject,
      EventListener
    >()

    window.addEventListener = function (
      type: string,
      listener: EventListenerOrEventListenerObject | null,
      options?: boolean | AddEventListenerOptions,
    ) {
      if (type === 'beforeunload' && listener) {
        let wrapped = beforeUnloadMap.get(listener)
        if (!wrapped) {
          wrapped = function (this: unknown, event: Event) {
            if (isBeforeUnloadBypassActive()) return undefined
            if (typeof listener === 'function') {
              return listener.call(this, event)
            }
            if (typeof listener.handleEvent === 'function') {
              return listener.handleEvent(event)
            }
            return undefined
          }
          beforeUnloadMap.set(listener, wrapped)
        }
        return origWinAdd(type, wrapped, options)
      }
      return origWinAdd(type, listener as EventListenerOrEventListenerObject, options)
    } as typeof window.addEventListener

    window.removeEventListener = function (
      type: string,
      listener: EventListenerOrEventListenerObject | null,
      options?: boolean | EventListenerOptions,
    ) {
      if (type === 'beforeunload' && listener) {
        const wrapped = beforeUnloadMap.get(listener)
        if (wrapped) {
          return origWinRemove(type, wrapped, options)
        }
      }
      return origWinRemove(type, listener as EventListenerOrEventListenerObject, options)
    } as typeof window.removeEventListener
  } catch {
    // Never break host page window listeners
  }

  const MAX_BODY_CHARS = 512 * 1024
  const MAX_REQ_BODY_CHARS = 32 * 1024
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
      const method =
        init?.method ||
        (typeof input === 'object' && input && 'method' in input ? input.method : 'GET') ||
        'GET'
      const reqHeaders = extractHeadersFromInit(
        init?.headers || (typeof input === 'object' && input && 'headers' in input ? input.headers : undefined),
      )
      const reqBody = stringifyReqBody(init?.body)

      const response = await origFetch.apply(this, [input, init])
      try {
        let finalUrl = response.url || reqUrl
        if (finalUrl && !/^https?:\/\//i.test(finalUrl)) {
          try {
            finalUrl = new URL(finalUrl, window.location.href).href
          } catch {
            // keep raw
          }
        }
        const status = response.status
        const contentType = response.headers.get('content-type')
        if (status === 401 || status === 403) {
          emit(finalUrl, method, status, '', reqHeaders, reqBody)
        } else if (looksJson(contentType)) {
          const clone = response.clone()
          void (async () => {
            try {
              const text = await clone.text()
              if (looksJson(contentType, text)) {
                emit(finalUrl, method, status, text, reqHeaders, reqBody)
              }
            } catch {
              // Ignore body read failures
            }
          })()
        }
      } catch {
        // Never break host page fetch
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
    try {
      const meta = metaMap.get(this)
      if (meta) {
        meta.body = stringifyReqBody(body)
      }
    } catch {
      // ignore
    }
    this.addEventListener(
      'loadend',
      function () {
        try {
          const meta = metaMap.get(this)
          if (!meta) return
          const finalUrl = this.responseURL || meta.url
          const status = this.status
          const safeHeaders = sanitizeHeaders(meta.headers)
          if (status === 401 || status === 403) {
            emit(finalUrl, meta.method, status, '', safeHeaders, meta.body)
            return
          }
          if (this.responseType !== '' && this.responseType !== 'text' && this.responseType !== 'json') {
            return
          }
          const ct = this.getResponseHeader('content-type')
          const rawText =
            this.responseType === 'json'
              ? JSON.stringify(this.response ?? null)
              : typeof this.responseText === 'string'
                ? this.responseText
                : ''
          if (rawText && looksJson(ct, rawText)) {
            emit(finalUrl, meta.method, status, rawText, safeHeaders, meta.body)
          }
        } catch {
          // Never break host XHR
        }
      },
      { once: true },
    )
    return origSend.call(this, body)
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
