export const SENTINEL_HUD_HOST_IDS = new Set([
  'astrorder-web-sentinel-picker-host',
  'astrorder-web-sentinel-toast-host',
  'astrorder-web-sentinel-preview-host',
  'astrorder-web-sentinel-inspect-host',
])

export const NET_ACTIVITY_STALE_MS = 15_000
export const MAX_RECENT_MUTATIONS = 20

const MUTATION_METHODS = new Set(['POST', 'PUT', 'PATCH', 'DELETE'])

const ACTION_DIALOG_SELECTORS = [
  '.ant-modal-wrap:not([style*="display: none"]) .ant-modal-content',
  '.ant-modal-confirm',
  '.ant-drawer-open .ant-drawer-content',
  '.el-overlay:not([style*="display: none"]) .el-dialog',
  '.el-message-box__wrapper:not([style*="display: none"]) .el-message-box',
  '.el-dialog__wrapper:not([style*="display: none"]) .el-dialog',
  '.wea-dialog:not([style*="display: none"])',
  '[role="dialog"]',
  '[role="alertdialog"]',
  '[aria-modal="true"]',
  '.modal.show .modal-content',
]

const ERROR_ELEMENT_SELECTORS = [
  '.ant-message-error',
  '.ant-notification-notice-error',
  '.el-message--error',
  '.el-notification--error',
  '.ant-modal-confirm-error',
  '.ant-form-explain',
  '.wea-message-error',
]

const LOADING_ELEMENT_SELECTORS = [
  '.ant-btn-loading',
  '.ant-spin-spinning',
  '.el-loading-mask',
  '.wea-loading',
  '[aria-busy="true"]',
]

const EXPLICIT_SUCCESS_SELECTORS = [
  '.ant-message-success',
  '.el-message--success',
  '.ant-notification-notice-success',
  '.wea-message-success',
  '.ant-modal-confirm-success',
]

const GENERIC_TOAST_SELECTORS = [
  '.ant-message-notice',
  '.ant-notification-notice',
  '.el-message',
  '.el-notification',
  '.wea-message',
  '.toast',
  '[role="status"]',
]

const BLOCKING_ERROR_DIALOG_RE = /不能为空|必填|请填写|提交失败|操作失败|审批失败|无权限|异常|错误/
const SUCCESS_TOAST_TEXT_RE = /提交成功|审批成功|操作成功|办理成功|已提交/
const JSON_BUSINESS_ERROR_RE =
  /"(?:api_status|success)"\s*:\s*false\b|"status"\s*:\s*(?:"false"|false)\b/i

export interface NetActivityMessage {
  __astrorderSentinelNetActivity?: number
  phase?: 'start' | 'end' | string
  method?: string
  url?: string
  status?: number
  ok?: boolean
  snippet?: string
  reqId?: string
}

export interface MutationRecord {
  at: number
  method: string
  url: string
  status: number
  ok: boolean
  snippet: string
}

export interface NetActivityTracker {
  record: (msg: NetActivityMessage, nowMs?: number) => void
  getInFlightCount: (nowMs?: number) => number
  getMutationsSince: (sinceMs: number) => MutationRecord[]
  getRecentMutations: () => MutationRecord[]
  reset: () => void
}

export function createNetActivityTracker(): NetActivityTracker {
  const inFlightById = new Map<string, number>()
  const anonInFlightStarts: number[] = []
  let recentMutations: MutationRecord[] = []

  const pruneStale = (nowMs: number) => {
    for (const [id, startedAt] of inFlightById.entries()) {
      if (nowMs - startedAt > NET_ACTIVITY_STALE_MS || startedAt > nowMs + 5_000) {
        inFlightById.delete(id)
      }
    }
    while (
      anonInFlightStarts.length > 0 &&
      (nowMs - anonInFlightStarts[0] > NET_ACTIVITY_STALE_MS || anonInFlightStarts[0] > nowMs + 5_000)
    ) {
      anonInFlightStarts.shift()
    }
  }

  return {
    record(msg: NetActivityMessage, nowMs = Date.now()) {
      if (!msg || msg.__astrorderSentinelNetActivity !== 1) return
      pruneStale(nowMs)
      const phase = msg.phase
      const method = String(msg.method || 'GET').toUpperCase()
      const reqId = typeof msg.reqId === 'string' && msg.reqId ? msg.reqId : ''

      if (phase === 'start') {
        if (reqId) {
          inFlightById.set(reqId, nowMs)
        } else {
          anonInFlightStarts.push(nowMs)
        }
        return
      }

      if (phase === 'end') {
        if (reqId) {
          inFlightById.delete(reqId)
        } else if (anonInFlightStarts.length > 0) {
          anonInFlightStarts.shift()
        }
        if (MUTATION_METHODS.has(method)) {
          const status = Number(msg.status || 0)
          const ok = typeof msg.ok === 'boolean' ? msg.ok : status >= 200 && status < 400
          recentMutations.push({
            at: nowMs,
            method,
            url: String(msg.url || ''),
            status,
            ok,
            snippet: typeof msg.snippet === 'string' ? msg.snippet.slice(0, 600) : '',
          })
          if (recentMutations.length > MAX_RECENT_MUTATIONS) {
            recentMutations = recentMutations.slice(-MAX_RECENT_MUTATIONS)
          }
        }
      }
    },

    getInFlightCount(nowMs = Date.now()) {
      pruneStale(nowMs)
      return Math.max(0, inFlightById.size + anonInFlightStarts.length)
    },

    getMutationsSince(sinceMs: number) {
      return recentMutations.filter((m) => m.at >= sinceMs)
    },

    getRecentMutations() {
      return [...recentMutations]
    },

    reset() {
      inFlightById.clear()
      anonInFlightStarts.length = 0
      recentMutations = []
    },
  }
}

function isInsideSentinelHud(el: Element | null): boolean {
  let cur: Element | null = el
  while (cur) {
    if (cur.id && SENTINEL_HUD_HOST_IDS.has(cur.id)) return true
    cur = cur.parentElement
  }
  return false
}

function cleanNodeText(el: Element | null | undefined): string {
  if (!el) return ''
  const raw = (el as HTMLElement).innerText ?? el.textContent ?? ''
  return raw.replace(/\s+/g, ' ').trim()
}

function isCssShown(el: Element | null | undefined): boolean {
  if (!el || !el.isConnected || isInsideSentinelHud(el)) return false
  if (el.getAttribute('aria-hidden') === 'true') return false
  const view = el.ownerDocument?.defaultView || window
  let cur: Element | null = el
  let depth = 0
  while (cur && depth < 30) {
    if ((cur as HTMLElement).hidden) return false
    try {
      const cs = view.getComputedStyle(cur)
      if (cs.display === 'none' || cs.visibility === 'hidden' || cs.opacity === '0') {
        return false
      }
    } catch {
      // ignore computed style errors across detached/sandboxed frames
    }
    cur = cur.parentElement
    depth++
  }
  return true
}

/**
 * Determines whether a matched DOM element is actually visible and laid out
 * on screen (`offsetWidth > 0 || offsetHeight > 0 || getClientRects().length > 0`
 * and not hidden via CSS). Used to avoid clicking hidden duplicate toolbar buttons.
 */
export function isElementVisibleForAction(el: Element | null | undefined): boolean {
  if (!isCssShown(el)) return false
  const htmlEl = el as HTMLElement
  if (htmlEl.offsetWidth > 0 || htmlEl.offsetHeight > 0) return true
  try {
    const rects = el!.getClientRects()
    if (rects && rects.length > 0) {
      for (const r of Array.from(rects)) {
        if ((r.width ?? 0) > 0 || (r.height ?? 0) > 0) return true
      }
    }
  } catch {
    // ignore
  }
  return false
}

export function isElementDisabledForAction(el: Element | null | undefined): boolean {
  if (!el || !el.isConnected) return true
  const htmlEl = el as HTMLElement
  if ('disabled' in htmlEl && (htmlEl as HTMLButtonElement).disabled) return true
  if (el.getAttribute('aria-disabled') === 'true') return true
  const disabledClassRe =
    /(^|\s)(disabled|is-disabled|ant-pagination-disabled|el-pager-disabled|btn-disabled)(\s|$)/i
  if (disabledClassRe.test(typeof el.className === 'string' ? el.className : '')) return true
  const parent = el.parentElement
  if (parent) {
    if (parent.getAttribute('aria-disabled') === 'true') return true
    if (disabledClassRe.test(typeof parent.className === 'string' ? parent.className : '')) return true
  }
  try {
    const view = el.ownerDocument?.defaultView || window
    const cs = view.getComputedStyle(el)
    if (cs.display === 'none' || cs.visibility === 'hidden' || cs.pointerEvents === 'none') {
      return true
    }
  } catch {
    // ignore style lookup issues
  }
  return false
}

/**
 * Prefers the first VISIBLE matching element over hidden duplicate copies in DOM
 * (e.g. Weaver E-cology 9 dual toolbar renders). When `preferEnabled` is true,
 * prefers a visible & enabled element over a visible disabled one, while still
 * never choosing a hidden element over a visible one.
 */
export function pickPreferredElement(
  matches: Element[],
  options?: { preferEnabled?: boolean },
): Element | null {
  if (!matches || matches.length === 0) return null
  const visible = matches.filter((el) => isElementVisibleForAction(el))
  if (visible.length > 0) {
    if (options?.preferEnabled) {
      const visibleEnabled = visible.find((el) => !isElementDisabledForAction(el))
      if (visibleEnabled) return visibleEnabled
    }
    return visible[0]
  }
  return matches[0]
}

export function collectActionDocs(rootDoc: Document = document, extraEl?: Element | null): Document[] {
  const docs: Document[] = []
  const seen = new Set<Document>()
  const addDoc = (doc: Document | null | undefined, depth = 0) => {
    if (!doc || seen.has(doc) || depth > 2) return
    seen.add(doc)
    docs.push(doc)
    try {
      const iframes = Array.from(doc.querySelectorAll('iframe'))
      for (const frame of iframes) {
        try {
          if (frame.contentDocument) {
            addDoc(frame.contentDocument, depth + 1)
          }
        } catch {
          // Cross-origin iframe; ignore safely
        }
      }
    } catch {
      // ignore
    }
  }
  addDoc(rootDoc, 0)
  if (extraEl?.ownerDocument) {
    addDoc(extraEl.ownerDocument, 0)
  }
  return docs
}

export function findActionDialogs(docs: Document[]): Element[] {
  const found: Element[] = []
  const seen = new Set<Element>()
  for (const doc of docs) {
    for (const sel of ACTION_DIALOG_SELECTORS) {
      let matched: Element[] = []
      try {
        matched = Array.from(doc.querySelectorAll(sel))
      } catch {
        continue
      }
      for (const el of matched) {
        if (seen.has(el) || !isCssShown(el)) continue
        seen.add(el)
        found.push(el)
      }
    }
  }
  return found
}

export function detectBlockingError(docs: Document[], beforeDialogs: Set<Element>): string | null {
  for (const doc of docs) {
    for (const sel of ERROR_ELEMENT_SELECTORS) {
      let nodes: Element[] = []
      try {
        nodes = Array.from(doc.querySelectorAll(sel))
      } catch {
        continue
      }
      for (const el of nodes) {
        if (!isCssShown(el)) continue
        const txt = cleanNodeText(el)
        if (txt) return txt
      }
    }
  }

  const currentDialogs = findActionDialogs(docs)
  for (const dialog of currentDialogs) {
    if (beforeDialogs.has(dialog)) continue
    const txt = cleanNodeText(dialog)
    if (txt && BLOCKING_ERROR_DIALOG_RE.test(txt)) {
      return txt
    }
  }

  return null
}

function isConfirmButtonText(rawText: string): boolean {
  const compact = rawText.replace(/\s+/g, '')
  if (!compact || compact.length > 10) return false
  return /^(确定|确认|是的|是|ok|confirm|yes)$/i.test(compact) || /^(确定|确认)/.test(compact)
}

function isCancelButtonText(rawText: string): boolean {
  const compact = rawText.replace(/\s+/g, '')
  if (!compact || compact.length > 10) return false
  return /^(取消|否|暂不|cancel|no)$/i.test(compact)
}

export function detectUnexpectedConfirmDialog(
  docs: Document[],
  beforeDialogs: Set<Element>,
): string | null {
  const currentDialogs = findActionDialogs(docs)
  for (const dialog of currentDialogs) {
    if (beforeDialogs.has(dialog)) continue
    const buttons = Array.from(
      dialog.querySelectorAll(
        'button, [role="button"], input[type="button"], input[type="submit"], .ant-btn, .el-button, .wea-btn',
      ),
    ).filter((btn) => isCssShown(btn))

    let hasConfirm = false
    let hasCancel = false
    for (const btn of buttons) {
      const label =
        cleanNodeText(btn) ||
        String((btn as HTMLInputElement).value || btn.getAttribute('aria-label') || '').trim()
      if (!label) continue
      if (isConfirmButtonText(label)) hasConfirm = true
      if (isCancelButtonText(label)) hasCancel = true
    }

    if (hasConfirm && hasCancel) {
      const summary = cleanNodeText(dialog) || '二次确认弹窗'
      return summary
    }
  }
  return null
}

export function hasActiveLoadingUI(docs: Document[]): boolean {
  for (const doc of docs) {
    for (const sel of LOADING_ELEMENT_SELECTORS) {
      let nodes: Element[] = []
      try {
        nodes = Array.from(doc.querySelectorAll(sel))
      } catch {
        continue
      }
      for (const el of nodes) {
        if (isCssShown(el)) return true
      }
    }
  }
  return false
}

export function isMutationBusinessError(snippet: string): boolean {
  if (!snippet) return false
  return JSON_BUSINESS_ERROR_RE.test(snippet)
}

export function findFailedMutation(mutations: MutationRecord[]): MutationRecord | null {
  for (const m of mutations) {
    if (!m.ok || m.status >= 400 || isMutationBusinessError(m.snippet)) {
      return m
    }
  }
  return null
}

export function detectVisibleSuccessToast(docs: Document[]): string | null {
  for (const doc of docs) {
    for (const sel of EXPLICIT_SUCCESS_SELECTORS) {
      let nodes: Element[] = []
      try {
        nodes = Array.from(doc.querySelectorAll(sel))
      } catch {
        continue
      }
      for (const el of nodes) {
        if (!isCssShown(el)) continue
        const txt = cleanNodeText(el)
        return txt || '操作成功'
      }
    }

    for (const sel of GENERIC_TOAST_SELECTORS) {
      let nodes: Element[] = []
      try {
        nodes = Array.from(doc.querySelectorAll(sel))
      } catch {
        continue
      }
      for (const el of nodes) {
        if (!isCssShown(el)) continue
        const txt = cleanNodeText(el)
        if (txt && SUCCESS_TOAST_TEXT_RE.test(txt)) {
          return txt
        }
      }
    }
  }
  return null
}

export interface VerifyPostActionOptions {
  label: string
  actionStartedAt: number
  beforeUrl: string
  beforeDialogs: Set<Element>
  lastClickedEl: Element | null
  hadClickStep: boolean
  executedCount: number
  tracker: NetActivityTracker
  rootDoc?: Document
  getCurrentUrl?: () => string
  now?: () => number
  sleep?: (ms: number) => Promise<void>
  initialWaitMs?: number
  pollIntervalMs?: number
  maxWaitMs?: number
  mutationSettleMs?: number
  buttonStateSettleMs?: number
  noEffectMs?: number
}

export interface PostActionVerifyResult {
  ok: boolean
  detail?: string
  page_url: string
  error_code?: string
  status?: number
  response_snippet?: string
  error?: string
}

export async function verifyPostActionOutcome(
  opts: VerifyPostActionOptions,
): Promise<PostActionVerifyResult> {
  const label = opts.label || '页面操作'
  const rootDoc = opts.rootDoc ?? document
  const getCurrentUrl = opts.getCurrentUrl ?? (() => window.location.href)
  const now = opts.now ?? (() => Date.now())
  const sleep = opts.sleep ?? ((ms: number) => new Promise<void>((r) => setTimeout(r, ms)))

  const initialWaitMs = opts.initialWaitMs ?? 800
  const pollIntervalMs = opts.pollIntervalMs ?? 200
  const maxWaitMs = opts.maxWaitMs ?? 8_000
  const mutationSettleMs = opts.mutationSettleMs ?? 600
  const buttonStateSettleMs = opts.buttonStateSettleMs ?? 1_600
  const noEffectMs = opts.noEffectMs ?? 4_200

  const verifyStartedAt = now()
  if (initialWaitMs > 0) {
    await sleep(initialWaitMs)
  }

  let mutationSettledSince: number | null = null

  while (true) {
    const currentTime = now()
    const elapsed = currentTime - verifyStartedAt
    const currentUrl = getCurrentUrl()
    const docs = collectActionDocs(rootDoc, opts.lastClickedEl)

    // 1. Check blocking error toast / modal / form validation
    const blockingErr = detectBlockingError(docs, opts.beforeDialogs)
    if (blockingErr) {
      return {
        ok: false,
        error_code: 'action_validation_failed',
        page_url: currentUrl,
        error: `页面校验或提交失败：${blockingErr.slice(0, 140)}`,
      }
    }

    // 2. Check unexpected confirmation dialog (confirm + cancel buttons not clicked by any step)
    const confirmSummary = detectUnexpectedConfirmDialog(docs, opts.beforeDialogs)
    if (confirmSummary) {
      return {
        ok: false,
        error_code: 'confirm_dialog_required',
        page_url: currentUrl,
        error: `点击后页面弹出了二次确认弹窗（${confirmSummary.slice(0, 80)}），请在该动作中补配「确认弹窗按钮」步骤后重试`,
      }
    }

    // 3. Wait while network requests are still in flight OR loading UI is active (up to maxWaitMs)
    const inFlight = opts.tracker.getInFlightCount(currentTime)
    const loadingActive = hasActiveLoadingUI(docs)
    const mutations = opts.tracker.getMutationsSince(opts.actionStartedAt)

    if (inFlight > 0 || loadingActive) {
      mutationSettledSince = null
      if (elapsed >= maxWaitMs) {
        const failedMut = findFailedMutation(mutations)
        if (failedMut) {
          return {
            ok: false,
            error_code: 'action_submit_failed',
            status: failedMut.status,
            ...(failedMut.snippet ? { response_snippet: failedMut.snippet.slice(0, 400) } : {}),
            page_url: currentUrl,
            error: `提交接口返回异常（HTTP ${failedMut.status}），操作未生效`,
          }
        }
        return {
          ok: false,
          error_code: 'action_timeout',
          page_url: currentUrl,
          error: '点击后页面提交请求长时间未完成（>8s），请前往原页确认操作是否生效',
        }
      }
      await sleep(pollIntervalMs)
      continue
    }

    // 4. Check if any mutation completed with HTTP error or JSON business error
    const failedMut = findFailedMutation(mutations)
    if (failedMut) {
      return {
        ok: false,
        error_code: 'action_submit_failed',
        status: failedMut.status,
        ...(failedMut.snippet ? { response_snippet: failedMut.snippet.slice(0, 400) } : {}),
        page_url: currentUrl,
        error: `提交接口返回异常（HTTP ${failedMut.status}），操作未生效`,
      }
    }

    // 5. Check Genuine Success Signals (inFlight === 0 && !loadingActive)
    if (currentUrl !== opts.beforeUrl) {
      return {
        ok: true,
        detail: `已完成「${label}」（页面已跳转）`,
        page_url: currentUrl,
      }
    }

    const successToast = detectVisibleSuccessToast(docs)
    if (successToast) {
      return {
        ok: true,
        detail: `已完成「${label}」（页面提示：${successToast.slice(0, 40)}）`,
        page_url: currentUrl,
      }
    }

    const okMutations = mutations.filter((m) => m.ok && m.status >= 200 && m.status < 300)
    if (okMutations.length > 0) {
      if (mutationSettledSince === null) {
        mutationSettledSince = currentTime
      }
      if (currentTime - mutationSettledSince >= mutationSettleMs || elapsed >= maxWaitMs) {
        const lastOk = okMutations[okMutations.length - 1]
        return {
          ok: true,
          detail: `已完成「${label}」（已确认提交接口返回 HTTP ${lastOk.status}）`,
          page_url: currentUrl,
        }
      }
      await sleep(pollIntervalMs)
      continue
    }

    const clickedStateChanged = Boolean(
      opts.lastClickedEl &&
        (!opts.lastClickedEl.isConnected || isElementDisabledForAction(opts.lastClickedEl)),
    )
    if (clickedStateChanged && elapsed >= buttonStateSettleMs) {
      return {
        ok: true,
        detail: `已完成「${label}」（页面按钮状态已更新）`,
        page_url: currentUrl,
      }
    }

    if (!opts.hadClickStep) {
      return {
        ok: true,
        detail: `已完成「${label}」（共执行 ${opts.executedCount} 步）`,
        page_url: currentUrl,
      }
    }

    // 6. Check Silent No-Effect (elapsed >= 4200ms with no network/URL/modal/button change)
    if (elapsed >= noEffectMs && !clickedStateChanged) {
      return {
        ok: false,
        error_code: 'action_no_effect',
        page_url: currentUrl,
        error:
          '点击按钮后页面未触发提交请求或状态变化（可能需要先填写意见、选人，或该选择器指向了未绑定事件的按钮）',
      }
    }

    if (elapsed >= maxWaitMs) {
      if (clickedStateChanged) {
        return {
          ok: true,
          detail: `已完成「${label}」（页面按钮状态已更新）`,
          page_url: currentUrl,
        }
      }
      return {
        ok: false,
        error_code: 'action_no_effect',
        page_url: currentUrl,
        error:
          '点击按钮后页面未触发提交请求或状态变化（可能需要先填写意见、选人，或该选择器指向了未绑定事件的按钮）',
      }
    }

    await sleep(pollIntervalMs)
  }
}
