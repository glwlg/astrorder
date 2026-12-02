import { describe, expect, it } from 'vitest'
import {
  detectQuickConfirm,
  extractQuickConfirmExcerpt,
  extractQuickConfirmTail,
} from './quickConfirm'

describe('detectQuickConfirm', () => {
  it('detects the blockquote commit-and-push prompt even before a trailing Modern Web Guidance section', () => {
    const reply = [
      '• 后端单测与竞态检查（本地）：全部 658 passed。',
      '',
      '> 如需我现在把本次「自动派单告警级别配置」（以及/或之前已完成的表单复制功能）一并提交并推送，直接确认即可。',
      '',
      'Modern Web Guidance',
      '',
      '• forms: I grouped the P1-P4 auto-dispatch level checkboxes inside a nested fieldset.',
    ].join('\n')

    const result = detectQuickConfirm(reply)
    expect(result).not.toBeNull()
    expect(result?.kind).toBe('commit_push')
    expect(result?.buttonLabel).toBe('确认提交并推送')
    expect(result?.replyText).toBe('确认，请提交并推送。')
  })

  it('detects real-world concise Chinese commit/push and worktree confirmation questions', () => {
    // Exact screenshot case: "确认现在提交并推送吗？"
    const screenshotReply = [
      '> **协作说明**：当前工作区检测到另一会话正在并发修改 `continuousdelivery`。确认提交后，我会在干净临时 worktree 上仅应用本任务的 8 个文件改动，重跑构建后再推送。',
      '',
      '确认现在提交并推送吗？',
    ].join('\n')
    const r1 = detectQuickConfirm(screenshotReply)
    expect(r1?.kind).toBe('commit_push')
    expect(r1?.buttonLabel).toBe('确认提交并推送')
    expect(r1?.excerpt).toBe('确认现在提交并推送吗？')

    // Real earlier screenshot: "确认无误的话，回复「确认」我立即将 Wave 3 提交并推送到 origin/master。"
    const r2 = detectQuickConfirm('确认无误的话，回复「确认」我立即将 Wave 3 提交并推送到 origin/master。')
    expect(r2?.kind).toBe('commit_push')
    expect(r2?.buttonLabel).toBe('确认提交并推送')

    // Real earlier screenshot with parenthetical alternative:
    const r3 = detectQuickConfirm(
      '你先看看 #379 的 Pod 日志（方便确认具体卡在 Codex 还是上游网关），以及确认是否需要我按上面 3 点做代码修复？',
    )
    expect(r3?.kind).toBe('execute')
    expect(r3?.buttonLabel).toBe('确认执行')
  })

  it('detects broad Chinese confirmation phrasings and inherits pending action from previous sentence', () => {
    expect(detectQuickConfirm('改动已完成，是否需要我现在帮你发布部署？')?.kind).toBe('deploy')
    expect(detectQuickConfirm('如果方案没问题，确认后我再开始实施。')?.kind).toBe('execute')
    expect(detectQuickConfirm('确认后，我立即提交并推送到 origin/master。')?.kind).toBe('commit_push')
    expect(detectQuickConfirm('待你确认无误后，我立即提交代码。')?.kind).toBe('commit')
    expect(detectQuickConfirm('如果没问题，回复「确认」即可继续。')?.kind).toBe('confirm')
    expect(detectQuickConfirm('如需清理这些过期分支，直接确认即可。')?.tone).toBe('caution')
    expect(detectQuickConfirm('是否需要我现在把这 8 个文件提交并推送到 origin/master？')?.kind).toBe('commit_push')
    expect(detectQuickConfirm('可以现在提交并推送吗？')?.kind).toBe('commit_push')
    expect(detectQuickConfirm('现在提交并推送吗？')?.kind).toBe('commit_push')
    expect(detectQuickConfirm('没问题的话我直接提交并推送。')?.kind).toBe('commit_push')
    expect(detectQuickConfirm('这样改可以吗？')?.kind).toBe('execute')
    expect(detectQuickConfirm('按这个方案合入可以吗？')?.kind).toBe('merge')
    expect(detectQuickConfirm('是否继续？')?.kind).toBe('confirm')
    expect(detectQuickConfirm('继续吗？')?.kind).toBe('confirm')

    // Generic confirmation inherits pending action from immediately preceding future-tense sentence
    const inherited = detectQuickConfirm('我已准备好将本次 8 个文件提交并推送到 origin/master。\n\n确认可以吗？')
    expect(inherited?.kind).toBe('commit_push')
    expect(inherited?.buttonLabel).toBe('确认提交并推送')

    // Single-newline layout without trailing punctuation on the preceding line
    const singleNewline = detectQuickConfirm('以上 8 个文件均已通过检查\n现在提交并推送吗？')
    expect(singleNewline?.kind).toBe('commit_push')
    expect(singleNewline?.excerpt).toBe('现在提交并推送吗？')

    // Does NOT inherit already-completed past-tense action
    const completedBefore = detectQuickConfirm('已完成提交并推送至 origin/master。\n\n是否继续下一阶段？')
    expect(completedBefore?.kind).toBe('confirm')
    expect(completedBefore?.buttonLabel).toBe('确认继续')
  })

  it('detects English confirmation prompts', () => {
    const r1 = detectQuickConfirm('All tests pass. Let me know if you would like me to commit and push these changes.')
    expect(r1?.kind).toBe('commit_push')
    expect(r1?.buttonLabel).toBe('确认提交并推送')

    expect(detectQuickConfirm('Can I commit and push these changes now?')?.kind).toBe('commit_push')
    expect(detectQuickConfirm('Please confirm to deploy to production.')?.kind).toBe('deploy')
    expect(detectQuickConfirm('Shall I go ahead and apply these fixes?')?.kind).toBe('execute')
  })

  it('does not trigger on completed summaries, code blocks, passive docs, or open multi-choice questions', () => {
    expect(detectQuickConfirm('全部代码已完成提交并推送至 origin/master。')).toBeNull()
    expect(detectQuickConfirm('常规本地 DDL 无需用户再次确认。')).toBeNull()
    expect(detectQuickConfirm('```md\n> 如需提交并推送，直接确认即可。\n```\n这是文档示例。')).toBeNull()
    expect(detectQuickConfirm('你更倾向哪种方案？请选择 A 还是 B。')).toBeNull()
    expect(detectQuickConfirm('请问你要提交到 master 还是 dev 分支？')).toBeNull()
    expect(detectQuickConfirm('系统在用户确认后会自动触发定时同步任务。')).toBeNull()
  })

  it('strips trailing Modern Web Guidance / plugin appendices, horizontal rules, CRLF, and <details> before extracting the 200-char tail', () => {
    const confirmLine = '请回复 **确认** 后，我将把这批改动提交并推送到 `origin/master`。'
    const longGuidance =
      '- `forms`: Kept `autocorrect="off" autocapitalize="none" spellcheck="false"` strictly on the technical `node_id` field while leaving text defaults open (no Latin-only restriction) on the Chinese `display_name` inputs, wrapped the list filter in `<search>`, linked labels/help/errors via `for` / `aria-describedby` / `aria-invalid`, and validated on `blur` / `submit` while clearing errors on `input` to prevent premature mid-typing errors ("Validate on `blur` (if edited) to avoid premature warnings while typing, and reset error states on `input` as soon as the user fixes the value").'

    const variants = [
      `${confirmLine}\n\n---\n\n### Modern Web Guidance\n\n${longGuidance}`,
      `${confirmLine}\n\n---\n**Modern Web Guidance**\n${longGuidance}`,
      `${confirmLine}\n\n---\n\n### **Modern Web Guidance**\n\n${longGuidance}`,
      `${confirmLine}\r\n\r\n---\r\n\r\n**Modern Web Guidance**\r\n${longGuidance}`,
      `${confirmLine}\n**Modern Web Guidance**\n${longGuidance}`,
      `${confirmLine}\n\n---\n\n### Modern Web Guidance\n\n- \`forms\`: p1\n\n- \`dialog\`: p2\n\n- \`popover\`: p3\n\n- \`accessibility\`: p4\n\n- \`color\`: p5\n\n- \`performance\`: p6`,
      `${confirmLine}\n\n<details><summary>Plugin Execution</summary>\n\n${longGuidance}\n</details>`,
      `${confirmLine}\n\n*(Modern Web Guidance: Checked forms guide and kept native validation.)*`,
      `${confirmLine}\n\n### 插件执行摘要\n- rtk: saved 420 tokens`,
      `### Modern Web Guidance\n${longGuidance}\n\n${confirmLine}`,
    ]

    for (const raw of variants) {
      const tail = extractQuickConfirmTail(raw, 200)
      expect(tail).toContain('请回复 确认 后，我将把这批改动提交并推送到 origin/master。')
      expect(tail).not.toContain('Modern Web Guidance')
      expect(tail).not.toContain('aria-describedby')
      expect(tail).not.toMatch(/---\s*$/)
      expect(extractQuickConfirmExcerpt(raw)).toBe(
        '请回复 确认 后，我将把这批改动提交并推送到 origin/master。',
      )
      expect(detectQuickConfirm(raw)?.kind).toBe('commit_push')
    }

    // Never strip real confirmation sentences that merely start with "说明：".
    const proseWithNote = '改动已完成。\n\n说明：请确认是否立即提交并推送到 origin/master？'
    expect(extractQuickConfirmTail(proseWithNote, 200)).toContain('说明：请确认是否立即提交并推送到 origin/master？')
    expect(detectQuickConfirm(proseWithNote)?.kind).toBe('commit_push')
  })
})
