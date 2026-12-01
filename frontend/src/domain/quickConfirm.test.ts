import { describe, expect, it } from 'vitest'
import { detectQuickConfirm } from './quickConfirm'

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

  it('detects generic Chinese confirmation prompts and classifies deploy/commit/continue intents', () => {
    expect(detectQuickConfirm('改动已完成，是否需要我现在帮你发布部署？')?.kind).toBe('deploy')
    expect(detectQuickConfirm('如果方案没问题，确认后我再开始实施。')?.kind).toBe('execute')
    expect(detectQuickConfirm('待你确认无误后，我立即提交代码。')?.kind).toBe('commit')
    expect(detectQuickConfirm('如果没问题，回复「确认」即可继续。')?.kind).toBe('confirm')
    expect(detectQuickConfirm('如需清理这些过期分支，直接确认即可。')?.tone).toBe('caution')
  })

  it('detects English confirmation prompts', () => {
    const result = detectQuickConfirm('All tests pass. Let me know if you would like me to commit and push these changes.')
    expect(result?.kind).toBe('commit_push')
    expect(result?.buttonLabel).toBe('确认提交并推送')
  })

  it('does not trigger on completed summaries, code blocks, or open multi-choice questions', () => {
    expect(detectQuickConfirm('全部代码已完成提交并推送至 origin/master。')).toBeNull()
    expect(detectQuickConfirm('常规本地 DDL 无需用户再次确认。')).toBeNull()
    expect(detectQuickConfirm('```md\n> 如需提交并推送，直接确认即可。\n```\n这是文档示例。')).toBeNull()
    expect(detectQuickConfirm('你更倾向哪种方案？请选择 A 还是 B。')).toBeNull()
  })
})
