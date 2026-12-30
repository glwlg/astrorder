import { useEffect, useRef, useState } from 'react'
import { createEmptyAutoClickRule } from '../shared/presets'
import type {
  AutoClickRule,
  AutoClickRuleState,
  PickedElementResult,
  PickPurpose,
} from '../shared/types'
import { CrosshairIcon, PlayIcon, PlusIcon } from './icons'

interface AutoClickPanelProps {
  rules: AutoClickRule[]
  states: Record<string, AutoClickRuleState>
  pickedElement: PickedElementResult | null
  onClearPicked: () => void
  onStartPicker: (opts: { listMode?: boolean; purpose: PickPurpose }) => void
  onSaveRule: (rule: AutoClickRule) => Promise<void>
  onToggleRule: (rule: AutoClickRule) => Promise<void>
  onDeleteRule: (ruleId: string) => Promise<void>
  onFlash: (kind: 'info' | 'ok' | 'err', text: string) => void
}

function fmtShortTime(ts?: number): string {
  if (!ts) return '尚未触发'
  const d = new Date(ts)
  if (Number.isNaN(d.getTime())) return '尚未触发'
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

function suggestSitePattern(pageUrl: string): string {
  try {
    const u = new URL(pageUrl)
    return `${u.origin}/*`
  } catch {
    return pageUrl ? pageUrl.split('#')[0] : ''
  }
}

const QUICK_AUTO_CLICK_TEMPLATES: Array<{
  id: string
  label: string
  build: (urlPattern: string) => AutoClickRule
}> = [
  {
    id: 'dismiss-notice',
    label: '关闭「我知道了」弹框',
    build: (urlPattern) =>
      createEmptyAutoClickRule({
        name: '自动关闭「我知道了」弹框',
        urlPattern,
        clickText: '我知道了',
        onlyInOverlay: true,
        delayMs: 300,
        cooldownSec: 3,
      }),
  },
  {
    id: 'keep-alive',
    label: '超时确认自动续期',
    build: (urlPattern) =>
      createEmptyAutoClickRule({
        name: '会话超时自动点继续',
        urlPattern,
        triggerText: '/超时|过期|重新登录|保持登录/i',
        clickText: '继续',
        onlyInOverlay: true,
        delayMs: 300,
        cooldownSec: 5,
      }),
  },
  {
    id: 'confirm-ok',
    label: '自动点弹框「确定」',
    build: (urlPattern) =>
      createEmptyAutoClickRule({
        name: '自动确认提示弹框',
        urlPattern,
        clickText: '确定',
        onlyInOverlay: true,
        delayMs: 300,
        cooldownSec: 3,
      }),
  },
]

export function AutoClickPanel({
  rules,
  states,
  pickedElement,
  onClearPicked,
  onStartPicker,
  onSaveRule,
  onToggleRule,
  onDeleteRule,
  onFlash,
}: AutoClickPanelProps) {
  const [editing, setEditing] = useState<AutoClickRule | null>(null)
  const [saving, setSaving] = useState(false)
  const [testingId, setTestingId] = useState<string | null>(null)
  const [inspectHint, setInspectHint] = useState<{ key: string; ok: boolean; text: string } | null>(null)
  const inspectSeqRef = useRef(0)

  const queryActiveHttpTab = async (): Promise<chrome.tabs.Tab | null> => {
    const cur = await chrome.tabs.query({ active: true, currentWindow: true })
    const tab = cur[0] || (await chrome.tabs.query({ active: true, lastFocusedWindow: true }))[0]
    if (!tab?.id || !tab.url || !/^https?:\/\//i.test(tab.url)) return null
    return tab
  }

  const ensureContentScript = async (tabId: number) => {
    try {
      const ping = (await chrome.tabs.sendMessage(tabId, { type: 'SENTINEL_PING' }, { frameId: 0 })) as
        | { ok?: boolean; version?: number }
        | undefined
      if (!ping?.ok || (ping.version || 0) < 16) {
        await chrome.scripting.executeScript({
          target: { tabId, allFrames: true },
          files: ['content/content.js'],
        })
      }
    } catch {
      await chrome.scripting.executeScript({
        target: { tabId, allFrames: true },
        files: ['content/content.js'],
      })
    }
  }

  const inspectSelector = async (key: string, selector: string, label: string, clear = false) => {
    const seq = ++inspectSeqRef.current
    const tab = await queryActiveHttpTab()
    if (clear || !selector.trim()) {
      setInspectHint(null)
      if (tab?.id) {
        void chrome.tabs.sendMessage(tab.id, { type: 'SENTINEL_INSPECT_SELECTOR', clear: true }).catch(() => {})
      }
      return
    }
    if (!tab?.id) {
      if (seq === inspectSeqRef.current) {
        setInspectHint({ key, ok: false, text: '请先切到左侧普通网页（http/https）' })
      }
      return
    }
    try {
      await ensureContentScript(tab.id)
      const res = (await chrome.tabs.sendMessage(tab.id, {
        type: 'SENTINEL_INSPECT_SELECTOR',
        mode: 'single',
        selector,
        label,
        scrollIntoView: true,
      })) as { ok?: boolean; matchedCount?: number; samples?: string[]; error?: string } | undefined
      if (seq !== inspectSeqRef.current) return
      if (!res) {
        setInspectHint({ key, ok: false, text: '未收到页面响应，请刷新左侧网页后重试' })
      } else if (!res.ok || res.error) {
        setInspectHint({ key, ok: false, text: `选择器无效：${res.error || '请检查语法'}` })
      } else if (!res.matchedCount) {
        setInspectHint({ key, ok: false, text: '当前页命中 0 项（若弹框尚未弹出属正常）' })
      } else {
        const sample = res.samples?.[0] ? ` · ${res.samples[0].slice(0, 18)}` : ''
        setInspectHint({ key, ok: true, text: `已高亮命中 ${res.matchedCount} 项${sample}` })
      }
    } catch {
      if (seq === inspectSeqRef.current) {
        setInspectHint({ key, ok: false, text: '无法高亮当前页，请刷新网页后重试' })
      }
    }
  }

  useEffect(() => {
    return () => {
      void inspectSelector('', '', '', true)
    }
  }, [])

  // Consume visual picker results intended for Auto-Click rules
  useEffect(() => {
    if (!pickedElement) return
    if (pickedElement.purpose !== 'auto_click_trigger' && pickedElement.purpose !== 'auto_click_target') {
      return
    }
    const picked = pickedElement
    onClearPicked()

    const defaultPattern = suggestSitePattern(picked.pageUrl)
    const shortSample = (picked.sampleText || picked.suggestedName || '').trim().slice(0, 16)

    setEditing((prev) => {
      const base =
        prev ||
        createEmptyAutoClickRule({
          name:
            picked.purpose === 'auto_click_target'
              ? `自动点击「${shortSample || '弹框按钮'}」`
              : `弹框触发「${shortSample || '特定元素'}」`,
          urlPattern: defaultPattern,
          onlyInOverlay: true,
        })

      if (picked.purpose === 'auto_click_trigger') {
        return {
          ...base,
          urlPattern: base.urlPattern || defaultPattern,
          triggerSelector: picked.selector,
        }
      }
      return {
        ...base,
        urlPattern: base.urlPattern || defaultPattern,
        clickSelector: picked.selector,
        name:
          base.name === '新弹框自动点击规则' && shortSample
            ? `自动点击「${shortSample}」`
            : base.name,
      }
    })
  }, [pickedElement, onClearPicked])

  const openNewBlank = async () => {
    const tab = await queryActiveHttpTab()
    setInspectHint(null)
    setEditing(
      createEmptyAutoClickRule({
        urlPattern: tab?.url ? suggestSitePattern(tab.url) : '',
      }),
    )
  }

  const openTemplate = async (tplId: string) => {
    const tpl = QUICK_AUTO_CLICK_TEMPLATES.find((t) => t.id === tplId)
    if (!tpl) return
    const tab = await queryActiveHttpTab()
    setInspectHint(null)
    setEditing(tpl.build(tab?.url ? suggestSitePattern(tab.url) : ''))
  }

  const handleTestRule = async (rule: AutoClickRule) => {
    if (!rule.clickSelector.trim() && !rule.clickText.trim()) {
      onFlash('err', '请先填写「点击目标选择器」或「按钮文字」')
      return
    }
    setTestingId(rule.id)
    try {
      const tab = await queryActiveHttpTab()
      if (!tab?.id) {
        onFlash('err', '请先切到要测试的普通网页（http/https）')
        return
      }
      await ensureContentScript(tab.id)
      const resp = (await chrome.tabs.sendMessage(tab.id, {
        type: 'SENTINEL_TEST_AUTO_CLICK',
        rule,
      })) as { ok?: boolean; detail?: string } | undefined
      if (resp?.ok) {
        onFlash('ok', `测试成功：${resp.detail || '已自动点击目标元素'}`)
      } else {
        onFlash('info', resp?.detail || '当前页面未命中匹配的可见弹框或按钮')
      }
    } catch (err) {
      onFlash('err', `测试点击失败：${err instanceof Error ? err.message : String(err)}`)
    } finally {
      setTestingId(null)
    }
  }

  const handleSave = async () => {
    if (!editing) return
    if (!editing.clickSelector.trim() && !editing.clickText.trim()) {
      onFlash('err', '请至少填写「目标按钮选择器」或「按按钮文字匹配」其中一项')
      return
    }
    setSaving(true)
    try {
      const cleaned: AutoClickRule = {
        ...editing,
        name: editing.name.trim() || '弹框自动点击规则',
        urlPattern: editing.urlPattern.trim(),
        triggerSelector: editing.triggerSelector.trim(),
        triggerText: editing.triggerText.trim(),
        clickSelector: editing.clickSelector.trim(),
        clickText: editing.clickText.trim(),
        delayMs: Math.max(0, Math.min(10_000, Number(editing.delayMs) || 0)),
        cooldownSec: Math.max(1, Math.min(3600, Number(editing.cooldownSec) || 3)),
      }
      await onSaveRule(cleaned)
      void inspectSelector('', '', '', true)
      setEditing(null)
    } finally {
      setSaving(false)
    }
  }

  return (
    <section aria-label="弹框自动点击">
      <div className="sp-section-head" style={{ marginTop: 6 }}>
        <div className="sp-section-label">
          <span>弹框自动点击</span>
          <span className="sp-count-box">{rules.length}</span>
        </div>
        <div className="sp-row" style={{ gap: 6 }}>
          <button
            type="button"
            className="sp-flat-act is-primary"
            title="在当前网页直接点选弹框内的按钮并自动生成规则"
            onClick={() => onStartPicker({ listMode: false, purpose: 'auto_click_target' })}
          >
            <CrosshairIcon size={11} /> 点选弹框按钮
          </button>
          <span className="sp-vsep" />
          <button
            type="button"
            className="sp-flat-act"
            onClick={() => void openNewBlank()}
          >
            <PlusIcon size={11} /> 新建
          </button>
        </div>
      </div>

      {editing ? (
        <div className="sp-card" style={{ gap: 10 }}>
          <div className="sp-row-between">
            <strong className="sp-section-title">配置弹框自动点击规则</strong>
            <button
              type="button"
              className="sp-flat-act"
              onClick={() => {
                void inspectSelector('', '', '', true)
                setEditing(null)
              }}
            >
              取消
            </button>
          </div>

          <div className="sp-field">
            <label className="sp-label">规则名称</label>
            <input
              className="sp-input"
              value={editing.name}
              onChange={(e) => setEditing({ ...editing, name: e.target.value })}
              placeholder="例如：自动关闭公告弹框"
            />
          </div>

          <div className="sp-field">
            <label className="sp-label">生效网址模式（支持 * 通配，留空则对所有网页生效）</label>
            <input
              className="sp-input sp-mono"
              value={editing.urlPattern}
              onChange={(e) => setEditing({ ...editing, urlPattern: e.target.value })}
              placeholder="https://example.com/*"
            />
          </div>

          {/* Trigger Condition Box */}
          <div className="sp-action-box" style={{ gap: 6 }}>
            <strong style={{ fontSize: 12 }}>触发条件：当页面出现该特定元素 / 弹框时（选填）</strong>
            <div className="sp-row" style={{ gap: 4 }}>
              <input
                className="sp-input sp-mono"
                style={{ flex: 1 }}
                value={editing.triggerSelector}
                onFocus={() => void inspectSelector('ac_trigger', editing.triggerSelector, '弹框触发元素')}
                onBlur={() => void inspectSelector('ac_trigger', '', '', true)}
                onChange={(e) => setEditing({ ...editing, triggerSelector: e.target.value })}
                placeholder="弹框或特征元素 CSS 选择器（可选，点右侧点选）"
              />
              <button
                type="button"
                className="sp-btn accent sm"
                onClick={() => onStartPicker({ listMode: false, purpose: 'auto_click_trigger' })}
              >
                <CrosshairIcon size={11} /> 点选
              </button>
            </div>
            {inspectHint?.key === 'ac_trigger' && (
              <span className="sp-muted" style={{ color: inspectHint.ok ? 'var(--ok)' : 'var(--warn)' }}>
                {inspectHint.text}
              </span>
            )}
            <input
              className="sp-input"
              value={editing.triggerText}
              onChange={(e) => setEditing({ ...editing, triggerText: e.target.value })}
              placeholder="弹框需包含的关键词或 /正则/i（可选，如 系统公告）"
            />
            <label className="sp-check">
              <input
                type="checkbox"
                checked={editing.onlyInOverlay}
                onChange={(e) => setEditing({ ...editing, onlyInOverlay: e.target.checked })}
              />
              <span>仅在可见弹框 / 遮罩层内匹配（防止误点正文普通按钮）</span>
            </label>
          </div>

          {/* Click Target Box */}
          <div className="sp-action-box" style={{ gap: 6 }}>
            <strong style={{ fontSize: 12 }}>自动点击目标（至少填一项）</strong>
            <div className="sp-row" style={{ gap: 4 }}>
              <input
                className="sp-input sp-mono"
                style={{ flex: 1 }}
                value={editing.clickSelector}
                onFocus={() => void inspectSelector('ac_target', editing.clickSelector, '弹框目标按钮')}
                onBlur={() => void inspectSelector('ac_target', '', '', true)}
                onChange={(e) => setEditing({ ...editing, clickSelector: e.target.value })}
                placeholder="要点击的按钮 CSS 选择器（点右侧点选）"
              />
              <button
                type="button"
                className="sp-btn accent sm"
                onClick={() => onStartPicker({ listMode: false, purpose: 'auto_click_target' })}
              >
                <CrosshairIcon size={11} /> 点选
              </button>
            </div>
            {inspectHint?.key === 'ac_target' && (
              <span className="sp-muted" style={{ color: inspectHint.ok ? 'var(--ok)' : 'var(--warn)' }}>
                {inspectHint.text}
              </span>
            )}
            <input
              className="sp-input"
              value={editing.clickText}
              onChange={(e) => setEditing({ ...editing, clickText: e.target.value })}
              placeholder="按按钮文字匹配（如 我知道了 / 确定 / 关闭，或 /确定|关闭/i）"
            />
          </div>

          {/* Timing & Guardrails */}
          <div className="sp-field-grid">
            <div className="sp-field">
              <label className="sp-label">出现后延迟 (ms)</label>
              <input
                type="number"
                min={0}
                max={10000}
                className="sp-input sp-mono"
                value={editing.delayMs}
                onChange={(e) => setEditing({ ...editing, delayMs: Math.max(0, Number(e.target.value) || 0) })}
              />
            </div>
            <div className="sp-field">
              <label className="sp-label">冷却间隔 (秒)</label>
              <input
                type="number"
                min={1}
                max={3600}
                className="sp-input sp-mono"
                value={editing.cooldownSec}
                onChange={(e) => setEditing({ ...editing, cooldownSec: Math.max(1, Number(e.target.value) || 3) })}
              />
            </div>
          </div>

          <label className="sp-check">
            <input
              type="checkbox"
              checked={editing.showToast !== false}
              onChange={(e) => setEditing({ ...editing, showToast: e.target.checked })}
            />
            <span>自动点击后在网页右下角显示轻提示</span>
          </label>

          <div className="sp-row-between" style={{ marginTop: 2 }}>
            <button
              type="button"
              className="sp-btn sm"
              disabled={testingId === editing.id}
              onClick={() => void handleTestRule(editing)}
            >
              <PlayIcon size={10} /> {testingId === editing.id ? '尝试中…' : '试点一次'}
            </button>
            <div className="sp-row" style={{ gap: 6 }}>
              <button
                type="button"
                className="sp-btn ghost sm"
                onClick={() => {
                  void inspectSelector('', '', '', true)
                  setEditing(null)
                }}
              >
                取消
              </button>
              <button
                type="button"
                className="sp-btn accent sm"
                disabled={saving}
                onClick={() => void handleSave()}
              >
                {saving ? '保存中…' : '保存规则'}
              </button>
            </div>
          </div>
        </div>
      ) : rules.length === 0 ? (
        <div className="sp-card" style={{ gap: 8 }}>
          <p className="sp-muted" style={{ margin: 0 }}>
            当网页弹出公告、确认框或超时提示等特定弹框时，哨兵可自动帮你点击关闭或确认（浏览与采集时均自动生效）。
          </p>
          <div className="sp-row" style={{ gap: 6, flexWrap: 'wrap' }}>
            {QUICK_AUTO_CLICK_TEMPLATES.map((tpl) => (
              <button
                key={tpl.id}
                type="button"
                className="sp-btn sm"
                onClick={() => void openTemplate(tpl.id)}
              >
                {tpl.label}
              </button>
            ))}
          </div>
        </div>
      ) : (
        rules.map((rule) => {
          const st = states[rule.id]
          const targetDesc = rule.clickText
            ? `点击「${rule.clickText}」`
            : `点击 ${rule.clickSelector.slice(0, 26)}`
          const triggerDesc = rule.triggerText
            ? `含「${rule.triggerText}」`
            : rule.triggerSelector
              ? `元素 ${rule.triggerSelector.slice(0, 22)}`
              : rule.onlyInOverlay
                ? '任意可见弹框'
                : '匹配即点'
          return (
            <article key={rule.id} className="sp-rule-card">
              <div className="sp-rule-head">
                <div className="sp-rule-title-wrap">
                  <span className={`sp-diode ${rule.enabled ? 'green' : ''}`} aria-hidden="true" />
                  <span className="sp-rule-name" title={rule.name}>
                    {rule.name}
                  </span>
                </div>
                <label className="sp-toggle" title={rule.enabled ? '规则已开启（点击暂停）' : '规则已暂停（点击开启）'}>
                  <input
                    type="checkbox"
                    checked={rule.enabled}
                    onChange={() => void onToggleRule(rule)}
                  />
                  <span className="sp-toggle-track" />
                </label>
              </div>

              <div className="sp-rule-strip">
                <span className="sp-rule-strip-left">
                  <strong>{triggerDesc}</strong> → {targetDesc}
                </span>
                <span className="sp-rule-strip-right">
                  {rule.onlyInOverlay ? '仅弹框内' : '全页'}
                </span>
              </div>

              <div className="sp-rule-reading" title={rule.urlPattern || '全部网页'}>
                <span className="sp-rule-reading-left">
                  {rule.urlPattern || '全部网页'} · {fmtShortTime(st?.lastClickedAt)}
                </span>
                <span className="sp-rule-reading-right ok">已点 {st?.clickCount || 0} 次</span>
              </div>

              <div className="sp-rule-foot">
                <button
                  type="button"
                  className="sp-flat-act is-primary"
                  disabled={testingId === rule.id}
                  onClick={() => void handleTestRule(rule)}
                >
                  <PlayIcon size={10} />
                  {testingId === rule.id ? '尝试中…' : '试点一次'}
                </button>
                <div className="sp-row" style={{ gap: 8 }}>
                  <button
                    type="button"
                    className="sp-flat-act"
                    onClick={() => {
                      setInspectHint(null)
                      setEditing(rule)
                    }}
                  >
                    编辑
                  </button>
                  <button
                    type="button"
                    className="sp-flat-act is-danger"
                    onClick={() => void onDeleteRule(rule.id)}
                  >
                    删除
                  </button>
                </div>
              </div>
            </article>
          )
        })
      )}
    </section>
  )
}
