import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type BotDocsResponse, type BotSummary } from '../../api/client'
import { useAstrorderStore } from '../../state/store'
import { botDeliverablesApi } from './botDeliverablesApi'
import { BotsPage } from './BotsPage'

const sampleBot: BotSummary = {
  id: 'bot_video1',
  slug: 'video-studio',
  name: '视频制作师',
  description: '负责 2K 宣传片脚本、配音、渲染、混音与封面交付',
  icon: 'video',
  workspace: '/home/luwei/workspace/video',
  connection_id: 'ssh-c5f75ce2e7c847daabe75ea7',
  default_agent_id: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7',
  office_mode: true,
  tags: ['视频制作'],
  created_at: '2026-11-26T04:00:00Z',
  updated_at: '2026-11-26T04:00:00Z',
  has_agents_md: true,
  agents_md_excerpt: '优先消费派单与 inbox 素材，必要时可回溯源项目。',
  skills: [
    {
      slug: 'promo-video-production',
      name: 'promo-video-production',
      description: 'End-to-end 2K keynote promo video production workflow.',
      path: '/home/luwei/workspace/video/.agents/skills/promo-video-production/SKILL.md',
    },
  ],
  session_count: 1,
  running_count: 0,
}

const sampleDocs: BotDocsResponse = {
  bot: sampleBot,
  agents_md_path: '/home/luwei/workspace/video/AGENTS.md',
  agents_md_exists: true,
  agents_md: '# 视频制作师\n\n## 角色定位\n优先消费 inbox 素材，交付 2K 视频并遵守安全边界。',
  skills: [
    {
      slug: 'promo-video-production',
      name: 'promo-video-production',
      description: 'End-to-end 2K keynote promo video production workflow.',
      path: '/home/luwei/workspace/video/.agents/skills/promo-video-production/SKILL.md',
      content: '---\nname: promo-video-production\ndescription: 2K promo video workflow.\n---\n\n# Pipeline',
    },
  ],
}

function renderBotsPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <MantineProvider>
        <MemoryRouter initialEntries={['/bots']}>
          <BotsPage />
        </MemoryRouter>
      </MantineProvider>
    </QueryClientProvider>,
  )
}

describe('BotsPage', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    vi.spyOn(botDeliverablesApi, 'listInbox').mockResolvedValue({
      bot_id: '',
      inbox_dir: '',
      batches: [],
      items: [],
    })
    vi.spyOn(api, 'listSecrets').mockResolvedValue({
      items: [],
    })
    vi.spyOn(api, 'getSessionModels').mockResolvedValue({
      items: [
        { provider: 'antigravity', model: 'gemini-4-neon-low', label: 'Gemini 4 Neon (Low)' },
        { provider: 'antigravity', model: 'gemini-4-neon-medium', label: 'Gemini 4 Neon (Medium)' },
        { provider: 'antigravity', model: 'gemini-4-neon-high', label: 'Gemini 4 Neon (High)' },
        { provider: 'antigravity', model: 'gemini-4-neon-xhigh', label: 'Gemini 4 Neon (XHigh)' },
        { provider: 'antigravity', model: 'claude-opus-5-5-high', label: 'Claude Opus 5.5 (High)' },
        { provider: 'antigravity', model: 'claude-opus-5-5-medium', label: 'Claude Opus 5.5 (Medium)' },
      ],
    })
    useAstrorderStore.setState({
      agents: {
        'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7': {
          id: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7',
          kind: 'antigravity-ssh',
          name: 'WSL · Antigravity',
          connection_id: 'ssh-c5f75ce2e7c847daabe75ea7',
          status: 'ready',
          capabilities: ['chat', 'stop'],
        } as any,
      },
      sessions: {
        'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7::s-promo': {
          id: 's-promo',
          agent_id: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7',
          title: '智能运维平台宣传片制作',
          workspace: '/home/luwei/workspace/video',
          connection_id: 'ssh-c5f75ce2e7c847daabe75ea7',
          status: 'idle',
          updated_at: '2026-11-26T04:00:00Z',
        } as any,
      },
      projects: {},
    })
  })

  afterEach(() => {
    cleanup()
  })

  it('shows human-readable env/agent names, dispatches via spotlight composer, and edits AGENTS.md & Skills', async () => {
    vi.spyOn(api, 'listBots').mockResolvedValue({ items: [sampleBot] })
    vi.spyOn(api, 'getBotDocs').mockResolvedValue(sampleDocs)
    const saveAgentsSpy = vi.spyOn(api, 'saveBotAgentsMd').mockResolvedValue({
      ok: true,
      path: sampleDocs.agents_md_path,
      content: '# Updated AGENTS',
    })
    const invokeSpy = vi.spyOn(api, 'invokeBot').mockResolvedValue({
      ok: true,
      bot: sampleBot,
      job_id: 'job-20261126-1',
      session: {
        key: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7::new-job-1',
        id: 'new-job-1',
        agent_id: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7',
        title: 'OpsCore 宣传片',
      },
    })

    renderBotsPage()

    expect(await screen.findByRole('heading', { level: 2, name: /视频制作师/ })).toBeInTheDocument()
    // Must render clean human-readable labels instead of raw connection UUIDs
    expect(screen.queryByText(/ssh-c5f75ce2e7c847daabe75ea7/)).not.toBeInTheDocument()
    expect(screen.getAllByText('WSL').length).toBeGreaterThan(0)
    expect(screen.getByText('智能运维平台宣传片制作')).toBeInTheDocument()

    // Expand inline title input inside spotlight composer and dispatch
    fireEvent.click(screen.getByRole('button', { name: '任务标题' }))
    fireEvent.change(screen.getByLabelText('任务标题'), { target: { value: 'OpsCore 宣传片' } })
    fireEvent.change(screen.getByLabelText('任务简报（Prompt）'), { target: { value: '制作 90 秒 2K 宣传片' } })
    fireEvent.click(screen.getByRole('button', { name: /派生会话执行/ }))

    await waitFor(() => {
      expect(invokeSpy).toHaveBeenCalledWith('bot_video1', {
        title: 'OpsCore 宣传片',
        prompt: '制作 90 秒 2K 宣传片',
        attach_paths: undefined,
      })
    })

    // Switch to AGENTS.md tab and save edits
    fireEvent.click(screen.getByRole('tab', { name: /人设 AGENTS\.md/ }))
    const editor = await screen.findByLabelText('AGENTS.md 内容编辑器')
    fireEvent.change(editor, { target: { value: '# Updated AGENTS' } })
    fireEvent.click(screen.getByRole('button', { name: /保存 AGENTS\.md/ }))

    await waitFor(() => {
      expect(saveAgentsSpy).toHaveBeenCalledWith('bot_video1', '# Updated AGENTS')
    })

    // Switch to Skills tab and see discovered promo-video-production skill
    fireEvent.click(screen.getByRole('tab', { name: /技能库 Skills/ }))
    expect(screen.getAllByRole('button', { name: /promo-video-production/ }).length).toBeGreaterThan(0)
  })

  it('supports creating a Bot with AI optimization', async () => {
    vi.spyOn(api, 'listBots').mockResolvedValue({ items: [] })
    const optimizeSpy = vi.spyOn(api, 'optimizeBotConfig').mockResolvedValue({
      ok: true,
      mode: 'llm',
      llm_configured: true,
      suggested_name: '视频制作师',
      suggested_slug: 'video-studio',
      suggested_description: '2K 宣传片 Bot',
      suggested_tags: ['视频制作'],
      agents_md: '# 视频制作师\n\nAI 优化后的工作规范',
    })
    const createSpy = vi.spyOn(api, 'createBot').mockResolvedValue({ bot: sampleBot })

    renderBotsPage()

    expect(await screen.findByText(/把你的专属工作区打造成可随时调用的 Bot/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /直接新建 Bot/ }))

    const workspaceInput = screen.getByLabelText(/专属工作区路径/) as HTMLInputElement
    expect(workspaceInput.placeholder).not.toContain('/home/luwei')
    expect(workspaceInput.placeholder).toContain('~/Documents/my-project')

    fireEvent.change(screen.getByLabelText('Bot 名称'), { target: { value: '视频制作师' } })
    fireEvent.change(screen.getByLabelText(/专属工作区路径/), { target: { value: '/home/luwei/workspace/video' } })
    fireEvent.change(screen.getByLabelText(/基础设定/), { target: { value: '专业宣传片制作' } })
    fireEvent.click(screen.getByRole('button', { name: /AI 智能优化为 AGENTS\.md/ }))

    await waitFor(() => {
      expect(optimizeSpy).toHaveBeenCalled()
    })
    expect((screen.getByLabelText('工作区角色宪章（AGENTS.md）') as HTMLTextAreaElement).value).toContain(
      'AI 优化后的工作规范',
    )

    fireEvent.click(screen.getByRole('button', { name: /保存并创建 Bot/ }))
    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          name: '视频制作师',
          slug: 'video-studio',
          workspace: '/home/luwei/workspace/video',
          default_approval_mode: 'full_access',
          write_agents_md: true,
        }),
      )
    })
  })

  it('distills an existing session into AGENTS.md by default without forcing SKILL.md, and supports optional Skill generation', async () => {
    vi.spyOn(api, 'listBots').mockResolvedValue({ items: [] })
    const distillSpy = vi.spyOn(api, 'distillSessionToBot').mockImplementation(async (payload) => ({
      ok: true,
      mode: 'llm',
      llm_configured: true,
      source_session_key: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7::s-promo',
      source_session_title: '智能运维平台宣传片制作',
      workspace: '/home/luwei/workspace/video',
      connection_id: 'ssh-c5f75ce2e7c847daabe75ea7',
      default_agent_id: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7',
      suggested_name: '视频制作师',
      suggested_slug: 'video-studio',
      suggested_description: '2K 宣传片全链路 Bot',
      suggested_tags: ['视频制作'],
      agents_md: '# 视频制作师\n\n## 技能调用指引\n- 优先调用 `promo-video-production` 完成 2K 宣传片制作',
      skill_generated: Boolean(payload.generate_skill),
      skill_slug: payload.generate_skill ? 'promo-video-production' : '',
      skill_name: payload.generate_skill ? 'promo-video-production' : '',
      skill_description: payload.generate_skill ? '2K keynote promo video production.' : '',
      skill_md: payload.generate_skill
        ? '---\nname: promo-video-production\ndescription: 2K keynote promo video production.\n---\n\n# Steps'
        : '',
      has_existing_agents_md: false,
      existing_skills: [
        {
          slug: 'promo-video-production',
          name: 'promo-video-production',
          description: '2K keynote promo video production.',
          path: '/home/luwei/workspace/video/.agents/skills/promo-video-production/SKILL.md',
        },
      ],
      used_skills: ['promo-video-production'],
      message_count: 12,
    }))
    const createSpy = vi.spyOn(api, 'createBot').mockResolvedValue({ bot: sampleBot })

    renderBotsPage()

    expect(await screen.findByText(/把你的专属工作区打造成可随时调用的 Bot/)).toBeInTheDocument()
    fireEvent.click(screen.getAllByRole('button', { name: /从已有会话孵化 Bot/ })[0])

    fireEvent.change(screen.getByLabelText('选择要提炼经验的源会话'), {
      target: { value: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7::s-promo' },
    })
    // Default mode: generates AGENTS.md only (does not show or force SKILL.md)
    expect(screen.queryByLabelText(/沉淀技能文件/)).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /^AI 总结为 AGENTS\.md$/ }))

    await waitFor(() => {
      expect(distillSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          session_key: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7::s-promo',
          generate_skill: false,
        }),
      )
    })
    expect(await screen.findByText(/本会话用到的 Skill/)).toBeInTheDocument()
    expect((screen.getByLabelText('工作区角色宪章（AGENTS.md）') as HTMLTextAreaElement).value).toContain(
      'promo-video-production',
    )

    fireEvent.click(screen.getByRole('button', { name: /保存并创建 Bot/ }))
    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          name: '视频制作师',
          slug: 'video-studio',
          source_session_key: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7::s-promo',
          default_approval_mode: 'full_access',
          write_agents_md: true,
          write_skill: false,
        }),
      )
    })
  })

  it('defaults permission mode to full_access and saves configured model, effort, and approval mode', async () => {
    vi.spyOn(api, 'listBots').mockResolvedValue({ items: [sampleBot] })
    vi.spyOn(api, 'getBotDocs').mockResolvedValue(sampleDocs)
    const updateSpy = vi.spyOn(api, 'updateBot').mockResolvedValue({
      bot: {
        ...sampleBot,
        default_provider: 'antigravity',
        default_model: 'gemini-4-neon-xhigh',
        default_effort: 'xhigh',
        default_approval_mode: 'auto',
      },
    })

    renderBotsPage()

    expect(await screen.findByText('完全访问')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('tab', { name: /配置与协作/ }))
    const settingsPanel = await screen.findByRole('tabpanel', { name: /配置与协作/ })
    const settingsScope = within(settingsPanel)
    const envSelect = settingsScope.getByLabelText('运行环境') as HTMLSelectElement
    expect(envSelect.value).toBe('ssh-c5f75ce2e7c847daabe75ea7')
    expect(envSelect.selectedOptions[0]?.textContent).toBe('WSL')

    const approvalSelect = settingsScope.getByLabelText('默认执行权限') as HTMLSelectElement
    expect(approvalSelect.value).toBe('full_access')

    const modelSelect = settingsScope.getByLabelText('默认模型') as HTMLSelectElement
    await waitFor(() => {
      expect(settingsScope.getByRole('option', { name: 'Gemini 4 Neon' })).toBeInTheDocument()
    })
    fireEvent.change(modelSelect, { target: { value: JSON.stringify(['antigravity', 'gemini-4-neon']) } })

    const effortSelect = settingsScope.getByLabelText('默认思考强度') as HTMLSelectElement
    fireEvent.change(effortSelect, { target: { value: 'xhigh' } })
    fireEvent.change(approvalSelect, { target: { value: 'auto' } })

    fireEvent.click(settingsScope.getByRole('button', { name: /保存配置/ }))

    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith(
        'bot_video1',
        expect.objectContaining({
          default_provider: 'antigravity',
          default_model: 'gemini-4-neon-xhigh',
          default_effort: 'xhigh',
          default_approval_mode: 'auto',
          default_notify_caller: true,
        }),
      )
    })
  })

  it('supports presets, inbox upload, per-dispatch overrides, handoff callback, and skill metadata', async () => {
    const publisherBot: BotSummary = {
      ...sampleBot,
      id: 'bot_pub1',
      slug: 'social-publisher',
      name: '自媒体发布',
      workspace: '/home/luwei/workspace/自媒体平台',
      presets: [
        {
          id: 'preset_1',
          label: '双平台发布',
          title: '抖音+小红书发布',
          prompt: '查重后按双平台规范上传视频、封面与正文标签并验收。',
        },
      ],
    }
    vi.spyOn(api, 'listBots').mockResolvedValue({ items: [sampleBot, publisherBot] })
    vi.spyOn(api, 'getBotDocs').mockResolvedValue({
      ...sampleDocs,
      skills: [
        {
          ...sampleDocs.skills[0],
          files: ['scripts/render.py', 'references/style.md'],
        },
      ],
      referenced_skills: ['astrorder-browser'],
    })
    const uploadSpy = vi.spyOn(botDeliverablesApi, 'uploadInboxMaterial').mockResolvedValue({
      ok: true,
      batch_id: 'drop-abcd',
      relative_path: 'inbox/drop-abcd/cover.png',
      abs_path: '/home/luwei/workspace/自媒体平台/inbox/drop-abcd/cover.png',
      name: 'cover.png',
      size: 4096,
      kind: 'image',
    })
    const invokeSpy = vi.spyOn(api, 'invokeBot').mockResolvedValue({
      ok: true,
      bot: publisherBot,
      job_id: 'job-handoff-1',
      staged_files: [
        {
          source_path: '/home/luwei/workspace/自媒体平台/inbox/drop-abcd/cover.png',
          target_path: '/home/luwei/workspace/自媒体平台/inbox/job-handoff-1/cover.png',
          name: 'cover.png',
          size: 4096,
        },
      ],
      session: {
        key: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7::pub-job-1',
        id: 'pub-job-1',
        agent_id: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7',
        title: '抖音+小红书发布',
      },
    })

    renderBotsPage()

    // Check Skills auxiliary files & referenced external skills on first Bot
    expect(await screen.findByRole('heading', { level: 2, name: /视频制作师/ })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('tab', { name: /技能库 Skills/ }))
    expect(await screen.findByText('scripts/render.py')).toBeInTheDocument()
    expect(screen.getByText('astrorder-browser')).toBeInTheDocument()

    // Switch back to Dispatch and click "接力" on the task row -> switches to publisherBot with handoff banner
    fireEvent.click(screen.getByRole('tab', { name: /总览与派单/ }))
    fireEvent.click(screen.getByRole('button', { name: '接力' }))
    expect(await screen.findByRole('heading', { level: 2, name: /自媒体发布/ })).toBeInTheDocument()
    expect(screen.getByText(/接力来源：/)).toBeInTheDocument()

    // Apply preset chip
    fireEvent.click(screen.getByRole('button', { name: '双平台发布' }))
    expect((screen.getByLabelText('任务简报（Prompt）') as HTMLTextAreaElement).value).toContain('双平台规范')

    // Upload a file into inbox via /inbox/upload
    const fileInput = screen.getByLabelText('上传素材文件') as HTMLInputElement
    const mockFile = new File(['png-bytes'], 'cover.png', { type: 'image/png' })
    fireEvent.change(fileInput, { target: { files: [mockFile] } })
    await waitFor(() => {
      expect(uploadSpy).toHaveBeenCalledWith('bot_pub1', mockFile, undefined)
    })
    expect(await screen.findByText('cover.png')).toBeInTheDocument()
    expect(screen.getByText('inbox/drop-abcd/cover.png')).toBeInTheDocument()

    // Set per-dispatch temporary override
    fireEvent.click(screen.getByRole('button', { name: '本次策略' }))
    fireEvent.change(screen.getByLabelText('本次权限'), { target: { value: 'manual' } })

    // Dispatch and assert handoff + upload + inbox path injection + override fields are sent
    fireEvent.click(screen.getByRole('button', { name: /派生会话执行/ }))
    await waitFor(() => {
      expect(invokeSpy).toHaveBeenCalledWith(
        'bot_pub1',
        expect.objectContaining({
          title: '抖音+小红书发布',
          prompt: expect.stringContaining('inbox/drop-abcd/cover.png'),
          attach_paths: ['/home/luwei/workspace/自媒体平台/inbox/drop-abcd/cover.png'],
          caller_session_key: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7::s-promo',
          caller_workspace: '/home/luwei/workspace/video',
          notify_caller: true,
          approval_mode: 'manual',
        }),
      )
    })
  })

  it('supports multiple concurrent peer-to-peer Tailcat shares for different recipients with individual revoke', async () => {
    vi.spyOn(api, 'listBots').mockResolvedValue({ items: [sampleBot] })
    vi.spyOn(api, 'getBotDocs').mockResolvedValue(sampleDocs)
    vi.spyOn(api, 'getBotShares').mockResolvedValue({
      shares: [],
      share: null,
      tailcat: { installed: true, path: 'C:\\Astrorder\\bin\\tailcat.exe', version: 'v0.6.0', source: 'managed' },
    })

    const aliceShare = {
      id: 'share-alice',
      bot_id: sampleBot.id,
      bot_slug: sampleBot.slug,
      bot_name: sampleBot.name,
      recipient: '张三',
      status: 'active',
      address: 'tcShareAlice1234567890ABCD',
      mcp_port: 7777,
      http_port: 80,
      security_mode: 'read_only' as const,
      allow_files: true,
      max_calls: 20,
      call_count: 0,
      started_at: '2026-11-30T08:00:00Z',
      expires_at: '2026-11-30T10:00:00Z',
      agent_prompt: '发给张三的专属提示词：tcShareAlice1234567890ABCD (claude mcp add video-studio -- tailcat tcShareAlice1234567890ABCD 7777)',
      mcp_claude_cmd: 'claude mcp add video-studio -- tailcat tcShareAlice1234567890ABCD 7777',
      mcp_codex_cmd: 'codex mcp add video-studio -- tailcat tcShareAlice1234567890ABCD 7777',
      http_forward_cmd: 'tailcat forward tcShareAlice1234567890ABCD 18080:80',
      jobs: [],
    }
    const bobShare = {
      ...aliceShare,
      id: 'share-bob',
      recipient: '李四',
      address: 'tcShareBob9876543210ZYXWVU',
      security_mode: 'approval' as const,
      allow_files: false,
      agent_prompt: '发给李四的专属提示词：tcShareBob9876543210ZYXWVU (claude mcp add video-studio -- tailcat tcShareBob9876543210ZYXWVU 7777)',
      mcp_claude_cmd: 'claude mcp add video-studio -- tailcat tcShareBob9876543210ZYXWVU 7777',
      mcp_codex_cmd: 'codex mcp add video-studio -- tailcat tcShareBob9876543210ZYXWVU 7777',
      http_forward_cmd: 'tailcat forward tcShareBob9876543210ZYXWVU 18080:80',
    }

    const startShareSpy = vi
      .spyOn(api, 'startBotShare')
      .mockResolvedValueOnce({ ok: true, share: aliceShare, shares: [aliceShare] })
      .mockResolvedValueOnce({ ok: true, share: bobShare, shares: [bobShare, aliceShare] })
    const stopOneSpy = vi.spyOn(api, 'stopBotShareItem').mockResolvedValue({
      ok: true,
      stopped: true,
      share_id: 'share-alice',
    })
    const writeTextSpy = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: writeTextSpy },
      configurable: true,
    })

    renderBotsPage()
    await screen.findByRole('heading', { level: 2, name: '视频制作师' })

    // 1. Open modal and create P2P share #1 for 张三
    fireEvent.click(screen.getByRole('button', { name: '临时分享' }))
    await screen.findByText('tailcat 已就绪')

    fireEvent.change(screen.getByLabelText(/分享给谁/), { target: { value: '张三' } })
    fireEvent.click(screen.getByRole('button', { name: /只读分析/ }))
    fireEvent.click(screen.getByLabelText(/允许对方 Agent 上传素材/))
    fireEvent.click(screen.getByRole('button', { name: /生成专属分享并复制提示词/ }))

    await waitFor(() => {
      expect(startShareSpy).toHaveBeenCalledWith(
        sampleBot.id,
        expect.objectContaining({
          recipient: '张三',
          ttl_minutes: 120,
          max_calls: 20,
          security_mode: 'read_only',
          allow_files: true,
        }),
      )
    })
    expect(await screen.findByText('tcShareAlice1234567890ABCD')).toBeInTheDocument()
    expect(writeTextSpy).toHaveBeenCalledWith(expect.stringContaining('tcShareAlice1234567890ABCD'))

    // 2. Click "分享给新的人" and create P2P share #2 for 李四 without closing 张三
    fireEvent.click(screen.getByRole('button', { name: /分享给新的人/ }))
    fireEvent.change(screen.getByLabelText(/分享给谁/), { target: { value: '李四' } })
    fireEvent.click(screen.getByRole('button', { name: /生成专属分享并复制提示词/ }))

    await waitFor(() => {
      expect(startShareSpy).toHaveBeenLastCalledWith(
        sampleBot.id,
        expect.objectContaining({
          recipient: '李四',
        }),
      )
    })
    expect(await screen.findByText('在线 2 路')).toBeInTheDocument()
    expect(screen.getByText('tcShareBob9876543210ZYXWVU')).toBeInTheDocument()
    expect(writeTextSpy).toHaveBeenLastCalledWith(expect.stringContaining('tcShareBob9876543210ZYXWVU'))
    expect((screen.getByLabelText('发给别人的分享提示词') as HTMLTextAreaElement).value).toContain('发给李四的专属提示词')

    // 3. Revoke ONLY 张三's share; 李四 remains active
    fireEvent.click(screen.getByRole('button', { name: '停止 张三 的分享' }))
    await waitFor(() => {
      expect(stopOneSpy).toHaveBeenCalledWith(sampleBot.id, 'share-alice')
    })
    expect(await screen.findByText('在线 1 路')).toBeInTheDocument()
    expect(screen.getByText('tcShareBob9876543210ZYXWVU')).toBeInTheDocument()
  })

  it('supports drag-and-drop zip material into Inbox dropzone and injects inbox/<batch-id> path on dispatch', async () => {
    vi.spyOn(api, 'listBots').mockResolvedValue({ items: [sampleBot] })
    vi.spyOn(api, 'getBotDocs').mockResolvedValue(sampleDocs)
    const uploadSpy = vi.spyOn(botDeliverablesApi, 'uploadInboxMaterial').mockResolvedValue({
      ok: true,
      batch_id: 'drop-20261130-a1b2',
      relative_path: 'inbox/drop-20261130-a1b2/four-way-mobile-ai-video-v2.zip',
      abs_path: '/home/luwei/workspace/video/inbox/drop-20261130-a1b2/four-way-mobile-ai-video-v2.zip',
      name: 'four-way-mobile-ai-video-v2.zip',
      size: 2_097_152,
      kind: 'archive',
    })
    const invokeSpy = vi.spyOn(api, 'invokeBot').mockResolvedValue({
      ok: true,
      bot: sampleBot,
      job_id: 'job-zip-1',
      session: {
        key: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7::zip-job-1',
        id: 'zip-job-1',
        agent_id: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7',
        title: '素材包剪辑',
      },
    })

    renderBotsPage()
    expect(await screen.findByRole('heading', { level: 2, name: /视频制作师/ })).toBeInTheDocument()

    // Drag and drop a .zip file directly onto the dispatch composer
    const promptTextarea = screen.getByLabelText('任务简报（Prompt）')
    const composer = promptTextarea.closest('.bot-composer') as HTMLElement
    const zipFile = new File(['PK-zip-bytes'], 'four-way-mobile-ai-video-v2.zip', {
      type: 'application/zip',
    })
    fireEvent.dragOver(composer, { dataTransfer: { files: [zipFile] } })
    expect(await screen.findByText(/松开即可投递素材到/)).toBeInTheDocument()

    fireEvent.drop(composer, { dataTransfer: { files: [zipFile] } })
    await waitFor(() => {
      expect(uploadSpy).toHaveBeenCalledWith('bot_video1', zipFile, undefined)
    })

    // Chip displays file name, exact inbox relative path, size, and remove button
    expect(await screen.findByText('four-way-mobile-ai-video-v2.zip')).toBeInTheDocument()
    expect(screen.getByText('inbox/drop-20261130-a1b2/four-way-mobile-ai-video-v2.zip')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '移除 four-way-mobile-ai-video-v2.zip' })).toBeInTheDocument()

    fireEvent.change(promptTextarea, { target: { value: '请解压素材包并制作 2K 宣传片' } })
    fireEvent.click(screen.getByRole('button', { name: /派生会话执行/ }))

    await waitFor(() => {
      expect(invokeSpy).toHaveBeenCalledWith(
        'bot_video1',
        expect.objectContaining({
          prompt: expect.stringContaining('inbox/drop-20261130-a1b2/four-way-mobile-ai-video-v2.zip'),
          attach_paths: ['/home/luwei/workspace/video/inbox/drop-20261130-a1b2/four-way-mobile-ai-video-v2.zip'],
        }),
      )
    })
  })

  it('opens job deliverables gallery and relays deliverable files one-click to another Bot', async () => {
    const publisherBot: BotSummary = {
      ...sampleBot,
      id: 'bot_pub2',
      slug: 'dual-publisher',
      name: '自媒体双平台发布专员',
      workspace: '/home/luwei/workspace/social-pub',
    }
    vi.spyOn(api, 'listBots').mockResolvedValue({ items: [sampleBot, publisherBot] })
    vi.spyOn(api, 'getBotDocs').mockResolvedValue(sampleDocs)
    const deliverablesSpy = vi.spyOn(botDeliverablesApi, 'listJobDeliverables').mockResolvedValue({
      job_id: 's-promo',
      output_dir: '/home/luwei/workspace/video/output/job-20261130-01',
      items: [
        {
          name: 'promo-2k.mp4',
          path: '/home/luwei/workspace/video/output/job-20261130-01/promo-2k.mp4',
          relative_path: 'output/job-20261130-01/promo-2k.mp4',
          size: 38_000_000,
          kind: 'video',
          mime: 'video/mp4',
          raw_url: '/api/v1/files/raw?connection_id=ssh-c5f75ce2e7c847daabe75ea7&path=%2Fhome%2Fluwei%2Fworkspace%2Fvideo%2Foutput%2Fjob-20261130-01%2Fpromo-2k.mp4',
        },
        {
          name: 'poster.jpg',
          path: '/home/luwei/workspace/video/output/job-20261130-01/poster.jpg',
          relative_path: 'output/job-20261130-01/poster.jpg',
          size: 256_000,
          kind: 'image',
          mime: 'image/jpeg',
          raw_url: '/api/v1/files/raw?connection_id=ssh-c5f75ce2e7c847daabe75ea7&path=%2Fhome%2Fluwei%2Fworkspace%2Fvideo%2Foutput%2Fjob-20261130-01%2Fposter.jpg',
        },
      ],
    })
    const invokeSpy = vi.spyOn(api, 'invokeBot').mockResolvedValue({
      ok: true,
      bot: publisherBot,
      job_id: 'job-relay-pub-1',
      session: {
        key: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7::pub-relay-1',
        id: 'pub-relay-1',
        agent_id: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7',
        title: '接力：智能运维平台宣传片制作',
      },
    })

    renderBotsPage()
    expect(await screen.findByRole('heading', { level: 2, name: /视频制作师/ })).toBeInTheDocument()

    // Expand deliverables drawer on completed job row
    fireEvent.click(screen.getByRole('button', { name: '查看产物' }))
    await waitFor(() => {
      expect(deliverablesSpy).toHaveBeenCalledWith('bot_video1', 's-promo', {
        sessionId: 's-promo',
        agentId: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7',
      })
    })
    expect(await screen.findByLabelText('视频预览 promo-2k.mp4')).toBeInTheDocument()
    expect(screen.getByAltText('poster.jpg')).toBeInTheDocument()

    // One-click relay to "自媒体双平台发布专员"
    fireEvent.click(screen.getByRole('button', { name: /接力给其他 Bot/ }))
    fireEvent.click(await screen.findByRole('menuitem', { name: /自媒体双平台发布专员/ }))

    // Switches to target Bot and preserves pre-filled prompt + staged deliverable attachments
    expect(await screen.findByRole('heading', { level: 2, name: /自媒体双平台发布专员/ })).toBeInTheDocument()
    expect(screen.getByText('promo-2k.mp4')).toBeInTheDocument()
    expect(screen.getByText('poster.jpg')).toBeInTheDocument()
    expect((screen.getByLabelText('任务简报（Prompt）') as HTMLTextAreaElement).value).toContain('promo-2k.mp4')

    // Dispatch relayed job and confirm deliverable paths + source Bot workspace are passed
    fireEvent.click(screen.getByRole('button', { name: /派生会话执行/ }))
    await waitFor(() => {
      expect(invokeSpy).toHaveBeenCalledWith(
        'bot_pub2',
        expect.objectContaining({
          attach_paths: [
            '/home/luwei/workspace/video/output/job-20261130-01/promo-2k.mp4',
            '/home/luwei/workspace/video/output/job-20261130-01/poster.jpg',
          ],
          caller_workspace: '/home/luwei/workspace/video',
          caller_connection_id: 'ssh-c5f75ce2e7c847daabe75ea7',
        }),
      )
    })
  })

  it('configures multiple Agents with independent defaults and switches Agent + native model catalog on manual dispatch', async () => {
    const codexAgentId = 'ssh-codex-ssh-c5f75ce2e7c847daabe75ea7'
    useAstrorderStore.setState((prev) => ({
      agents: {
        ...prev.agents,
        [codexAgentId]: {
          id: codexAgentId,
          kind: 'codex-ssh',
          name: 'WSL · Codex',
          connection_id: 'ssh-c5f75ce2e7c847daabe75ea7',
          status: 'ready',
          capabilities: ['chat', 'stop'],
        } as any,
      },
      sessions: {
        ...prev.sessions,
        [`${codexAgentId}::s-codex`]: {
          id: 's-codex',
          agent_id: codexAgentId,
          title: 'Codex 会话',
          workspace: '/home/luwei/workspace/video',
          connection_id: 'ssh-c5f75ce2e7c847daabe75ea7',
          status: 'idle',
          updated_at: '2026-11-26T04:01:00Z',
        } as any,
      },
    }))

    vi.spyOn(api, 'getSessionModels').mockImplementation(async (_sessionId, agentId) => {
      if (agentId === codexAgentId) {
        return {
          items: [
            { provider: 'openai', model: 'gpt-6.1-sol', label: 'GPT-6.1 Sol' },
            { provider: 'openai', model: 'gpt-6.1-mini', label: 'GPT-6.1 Mini' },
          ],
        }
      }
      return {
        items: [
          { provider: 'antigravity', model: 'gemini-4-neon-high', label: 'Gemini 4 Neon (High)' },
          { provider: 'antigravity', model: 'gemini-4-neon-xhigh', label: 'Gemini 4 Neon (XHigh)' },
        ],
      }
    })

    const multiAgentBot: BotSummary = {
      ...sampleBot,
      default_agent_id: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7',
      default_provider: 'antigravity',
      default_model: 'gemini-4-neon-xhigh',
      default_effort: 'xhigh',
      agent_configs: [
        {
          agent_id: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7',
          provider: 'antigravity',
          model: 'gemini-4-neon-xhigh',
          effort: 'xhigh',
          is_default: true,
        },
        {
          agent_id: codexAgentId,
          provider: 'openai',
          model: 'gpt-6.1-sol',
          effort: 'high',
          is_default: false,
        },
      ],
    }

    vi.spyOn(api, 'listBots').mockResolvedValue({ items: [multiAgentBot] })
    vi.spyOn(api, 'getBotDocs').mockResolvedValue(sampleDocs)
    const updateSpy = vi.spyOn(api, 'updateBot').mockResolvedValue({ bot: multiAgentBot })
    const invokeSpy = vi.spyOn(api, 'invokeBot').mockResolvedValue({
      ok: true,
      bot: multiAgentBot,
      job_id: 'job-codex-1',
      session: {
        key: `${codexAgentId}::codex-job-1`,
        id: 'codex-job-1',
        agent_id: codexAgentId,
        title: '用 Codex 写脚本',
      },
    })

    renderBotsPage()
    expect(await screen.findByRole('heading', { level: 2, name: /视频制作师/ })).toBeInTheDocument()

    // 1. Dispatch composer shows visible Agent switcher for multi-Agent Bot; default is Antigravity
    const agyRadio = screen.getByRole('radio', { name: /Antigravity/ }) as HTMLInputElement
    const codexRadio = screen.getByRole('radio', { name: /Codex/ }) as HTMLInputElement
    expect(agyRadio.checked).toBe(true)
    expect(codexRadio.checked).toBe(false)

    // Switch to Codex -> model dropdown loads Codex's own models (GPT-6.1 Sol / GPT-6.1 Mini)
    fireEvent.click(codexRadio)
    expect(codexRadio.checked).toBe(true)

    const dispatchModelSelect = screen.getByLabelText('本次模型') as HTMLSelectElement
    await waitFor(() => {
      expect(within(dispatchModelSelect).getByRole('option', { name: 'GPT-6.1 Mini' })).toBeInTheDocument()
    })
    expect(within(dispatchModelSelect).queryByRole('option', { name: 'Gemini 4 Neon' })).not.toBeInTheDocument()

    fireEvent.change(dispatchModelSelect, { target: { value: JSON.stringify(['openai', 'gpt-6.1-mini']) } })
    fireEvent.change(screen.getByLabelText('本次思考'), { target: { value: 'low' } })
    fireEvent.change(screen.getByLabelText('任务简报（Prompt）'), { target: { value: '使用 Codex 编写视频渲染脚本' } })
    fireEvent.click(screen.getByRole('button', { name: /派生会话执行/ }))

    await waitFor(() => {
      expect(invokeSpy).toHaveBeenCalledWith(
        'bot_video1',
        expect.objectContaining({
          agent_id: codexAgentId,
          provider: 'openai',
          model: 'gpt-6.1-mini',
          effort: 'low',
          prompt: '使用 Codex 编写视频渲染脚本',
        }),
      )
    })

    // 2. Open Settings tab, switch default Agent to Codex, and save -> syncs default_* and agent_configs
    fireEvent.click(screen.getByRole('tab', { name: /配置与协作/ }))
    const settingsPanel = await screen.findByRole('tabpanel', { name: /配置与协作/ })
    const settingsScope = within(settingsPanel)

    fireEvent.click(settingsScope.getByRole('button', { name: /设为默认.*Codex/ }))
    fireEvent.click(settingsScope.getByRole('button', { name: /保存配置/ }))

    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith(
        'bot_video1',
        expect.objectContaining({
          default_agent_id: codexAgentId,
          default_provider: 'openai',
          default_model: 'gpt-6.1-sol',
          default_effort: 'high',
          agent_configs: [
            expect.objectContaining({
              agent_id: 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7',
              is_default: false,
            }),
            expect.objectContaining({
              agent_id: codexAgentId,
              provider: 'openai',
              model: 'gpt-6.1-sol',
              effort: 'high',
              is_default: true,
            }),
          ],
        }),
      )
    })
  })

  it('displays default 30-day auto-archive policy, separates archived bot sessions, and saves custom policy', async () => {
    vi.spyOn(api, 'listBots').mockResolvedValue({ items: [sampleBot] })
    vi.spyOn(api, 'getBotDocs').mockResolvedValue(sampleDocs)
    const updateSpy = vi.spyOn(api, 'updateBot').mockResolvedValue({
      bot: { ...sampleBot, auto_archive_days: 60 },
    })

    const aid = 'ssh-antigravity-ssh-c5f75ce2e7c847daabe75ea7'
    useAstrorderStore.setState({
      sessions: {
        [`${aid}::live-job`]: {
          id: 'live-job',
          agent_id: aid,
          title: '近期活跃视频任务',
          workspace: '/home/luwei/workspace/video',
          connection_id: 'ssh-c5f75ce2e7c847daabe75ea7',
          status: 'idle',
          archived: false,
          updated_at: '2026-12-14T08:00:00Z',
        },
        [`${aid}::old-job`]: {
          id: 'old-job',
          agent_id: aid,
          title: '一个月前自动归档任务',
          workspace: '/home/luwei/workspace/video',
          connection_id: 'ssh-c5f75ce2e7c847daabe75ea7',
          status: 'idle',
          archived: true,
          archived_at: '2026-12-14T08:00:00Z',
          updated_at: '2026-10-10T08:00:00Z',
        },
      },
    })

    renderBotsPage()
    expect(await screen.findByRole('heading', { level: 2, name: /视频制作师/ })).toBeInTheDocument()

    // Inspector & session stream show default 30-day policy
    expect(screen.getAllByText(/空闲 30 天自动归档/).length).toBeGreaterThanOrEqual(2)

    // Active session is listed directly; archived session lives inside native <details> disclosure
    expect(screen.getByText('近期活跃视频任务')).toBeInTheDocument()
    const archivedSummary = screen.getByText('已归档会话')
    const disclosure = archivedSummary.closest('details')
    expect(disclosure).not.toBeNull()
    expect(disclosure?.open).toBe(false)
    expect(within(disclosure as HTMLElement).getByText('一个月前自动归档任务')).toBeInTheDocument()

    // Settings tab defaults to 30 days and persists user change on explicit save
    fireEvent.click(screen.getByRole('tab', { name: /配置与协作/ }))
    const settingsPanel = await screen.findByRole('tabpanel', { name: /配置与协作/ })
    const select = within(settingsPanel).getByLabelText('会话自动归档策略') as HTMLSelectElement
    expect(select.value).toBe('30')

    fireEvent.change(select, { target: { value: '60' } })
    fireEvent.click(within(settingsPanel).getByRole('button', { name: /保存配置/ }))

    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith(
        'bot_video1',
        expect.objectContaining({
          auto_archive_days: 60,
        }),
      )
    })
  })
})
