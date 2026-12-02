#!/usr/bin/env node
/**
 * Zero-backend Playwright documentation screenshot generator.
 * Serves the freshly built `frontend/dist/` + `plugins/official-dist/` over a
 * local ephemeral HTTP server with 100% synthetic mock API/WebSocket fixtures,
 * and captures crisp @2x retina screenshots into `docs/assets/`.
 *
 * Usage:
 *   node scripts/capture-doc-screenshots.mjs
 */
import { createServer } from 'node:http'
import { createRequire } from 'node:module'
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { mkdir, readFile } from 'node:fs/promises'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const frontendDir = path.join(root, 'frontend')
const distDir = path.join(frontendDir, 'dist')
const officialPluginsDistDir = path.join(root, 'plugins', 'official-dist')
const outputDir = path.join(root, 'docs', 'assets')

const frontendRequire = createRequire(path.join(frontendDir, 'package.json'))
const { chromium } = frontendRequire('@playwright/test')

const MIME_TYPES = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.webp': 'image/webp',
  '.svg': 'image/svg+xml',
  '.gif': 'image/gif',
  '.ico': 'image/x-icon',
  '.woff2': 'font/woff2',
  '.woff': 'font/woff',
  '.ttf': 'font/ttf',
}

/**
 * Parse sdk_esm.go so our local static server exposes the EXACT same 10 host
 * ESM shims (`/api/v1/ext/_sdk/*.js`) as `astrorder-app`.
 */
function buildSdkEsmShims() {
  const goSrc = readFileSync(
    path.join(root, 'app-server-go', 'internal', 'pluginhost', 'sdk_esm.go'),
    'utf8',
  )
  const shims = new Map()
  const entryRe =
    /"([^"]+\.js)":\s*\{\s*runtimeProp:\s*"([^"]+)",\s*label:\s*"([^"]+)",\s*exports:\s*\[\]string\{([\s\S]*?)\},?\s*\}/g
  for (const m of goSrc.matchAll(entryRe)) {
    const [, fileName, runtimeProp, label, rawExports] = m
    const exports = Array.from(rawExports.matchAll(/"([^"]+)"/g)).map((x) => x[1])
    const body = [
      `const M = globalThis.__ASTRORDER_PLUGIN_RUNTIME_V1__?.${runtimeProp};`,
      `if (!M) throw new Error("Astrorder host runtime not initialized (${label})");`,
      'export default M;',
      exports.length > 0 ? `export const {\n  ${exports.join(',\n  ')}\n} = M;` : '',
    ].join('\n')
    shims.set(fileName, body)
  }
  if (shims.size < 10) {
    throw new Error(`Expected >= 10 SDK shims from sdk_esm.go, parsed ${shims.size}`)
  }
  return shims
}

function loadOfficialExtensionViews() {
  const dirs = readdirSync(officialPluginsDistDir, { withFileTypes: true })
    .filter((d) => d.isDirectory() && !d.name.startsWith('.'))
    .map((d) => d.name)
    .sort()

  return dirs
    .map((dirName) => {
      const manifestPath = path.join(officialPluginsDistDir, dirName, 'plugin.json')
      if (!existsSync(manifestPath)) return null
      const manifest = JSON.parse(readFileSync(manifestPath, 'utf8'))
      return {
        id: manifest.id,
        name: manifest.name,
        version: manifest.version || '1.0.0',
        category: manifest.category || 'workspace',
        description: manifest.description || '',
        author: manifest.author || 'Astrorder',
        icon: manifest.icon || '',
        source: 'official',
        enabled: manifest.default_enabled !== false,
        default_enabled: manifest.default_enabled !== false,
        permissions: manifest.permissions || [],
        granted_permissions: manifest.permissions || [],
        pending_permissions: [],
        permissions_granted: true,
        runtime_state: 'ready',
        backend_type: manifest.backend?.type || 'none',
        frontend: manifest.frontend || { mode: 'esm', entry: 'ui/entry.js' },
        content_digest: 'docshot2026',
        signature_verified: true,
        depends_on: manifest.depends_on || [],
        settings: manifest.settings || { mode: 'none' },
        contributes: manifest.contributes || {},
        esm_base_url: `/api/v1/ext/${encodeURIComponent(manifest.id)}/_esm`,
        ui_base_url: `/api/v1/ext/${encodeURIComponent(manifest.id)}/_ui`,
        api_base_url: `/api/v1/ext/${encodeURIComponent(manifest.id)}`,
      }
    })
    .filter(Boolean)
}

const NOW = '2026-12-02T09:38:00+08:00'
const EARLIER = '2026-12-02T09:32:00+08:00'
const YESTERDAY = '2026-12-01T17:45:00+08:00'
const TOKEN = 'astrorder-docshot-token-2026'

const MOCK_AGENTS = [
  {
    id: 'local-agy',
    kind: 'antigravity',
    name: 'Antigravity',
    status: 'ready',
    capabilities: ['chat', 'stop', 'queue', 'attachments', 'approvals', 'events', 'history'],
    limitation: null,
  },
  {
    id: 'local-codex',
    kind: 'codex',
    name: 'Codex',
    status: 'ready',
    capabilities: ['chat', 'stop', 'queue', 'attachments', 'approvals', 'events', 'history'],
    limitation: null,
  },
  {
    id: 'local-hermes',
    kind: 'hermes',
    name: 'Hermes',
    status: 'ready',
    capabilities: ['chat', 'stop', 'queue', 'attachments', 'approvals', 'events', 'history'],
    limitation: null,
  },
  {
    id: 'local-grok',
    kind: 'grok',
    name: 'Grok',
    status: 'ready',
    capabilities: ['chat', 'stop', 'queue', 'attachments', 'events', 'history'],
    limitation: null,
  },
]

const MOCK_PROJECTS = [
  {
    id: 'proj-nebula',
    project_id: 'nebula-api',
    project_name: 'nebula-api',
    agent_id: 'local-agy',
    workspace: '/workspace/nebula-api',
    session_count: 3,
    updated_at: NOW,
  },
  {
    id: 'proj-orbital',
    project_id: 'orbital-web',
    project_name: 'orbital-web',
    agent_id: 'local-hermes',
    workspace: '/workspace/orbital-web',
    session_count: 2,
    updated_at: EARLIER,
  },
  {
    id: 'proj-pulse',
    project_id: 'pulse-engine',
    project_name: 'pulse-engine',
    agent_id: 'local-grok',
    workspace: '/workspace/pulse-engine',
    session_count: 1,
    updated_at: YESTERDAY,
  },
]

const MOCK_SESSIONS = [
  {
    id: 'sess-scheduler',
    agent_id: 'local-agy',
    title: '异步任务调度器重构',
    workspace: '/workspace/nebula-api',
    project_id: 'nebula-api',
    project_name: 'nebula-api',
    status: 'running',
    is_open: true,
    updated_at: NOW,
    last_user_at: EARLIER,
  },
  {
    id: 'sess-lease-test',
    agent_id: 'local-codex',
    title: '租约续期并发压测',
    workspace: '/workspace/nebula-api',
    project_id: 'nebula-api',
    project_name: 'nebula-api',
    status: 'running',
    is_open: true,
    updated_at: NOW,
    last_user_at: EARLIER,
  },
  {
    id: 'sess-ui-tokens',
    agent_id: 'local-hermes',
    title: '工作台皮肤插件化改造',
    workspace: '/workspace/orbital-web',
    project_id: 'orbital-web',
    project_name: 'orbital-web',
    status: 'running',
    is_open: true,
    updated_at: EARLIER,
    last_user_at: EARLIER,
  },
  {
    id: 'sess-perf-bench',
    agent_id: 'local-grok',
    title: '流式吞吐基准分析',
    workspace: '/workspace/pulse-engine',
    project_id: 'pulse-engine',
    project_name: 'pulse-engine',
    status: 'idle',
    is_open: true,
    updated_at: YESTERDAY,
    last_user_at: YESTERDAY,
  },
  {
    id: 'sess-q4-plan',
    agent_id: 'local-agy',
    title: 'Q4 产品路线图与评审汇报',
    workspace: '/workspace/Q4产品规划',
    project_id: 'q4-planning',
    project_name: 'Q4产品规划',
    status: 'idle',
    is_open: true,
    updated_at: EARLIER,
    last_user_at: EARLIER,
  },
]

const MOCK_TASKS = [
  {
    id: 'task-sub-audit',
    kind: 'subagent',
    title: '租约状态机审计',
    status: 'running',
    agent_id: 'local-agy',
    session_id: 'sess-scheduler',
    progress: { role: 'research', summary: '核对 CAS 续期边界与故障接管时序' },
    command: null,
    target_id: null,
    logs: [],
    created_at: EARLIER,
    updated_at: NOW,
  },
  {
    id: 'task-sub-bench',
    kind: 'subagent',
    title: '单测与并发回归',
    status: 'running',
    agent_id: 'local-agy',
    session_id: 'sess-scheduler',
    progress: { role: 'engineer', summary: '运行 go test -race ./scheduler/...' },
    command: null,
    target_id: null,
    logs: [],
    created_at: EARLIER,
    updated_at: NOW,
  },
]

const SCHEDULER_MESSAGES = [
  {
    id: 'm-1',
    agent_id: 'local-agy',
    session_id: 'sess-scheduler',
    role: 'user',
    kind: 'message',
    text: '把 `nebula-api` 的任务调度器改成基于时间轮 + 租约续期（Lease Renewal）的双层模型，确保节点异常退出后 5 秒内自动接管且零重复执行，并附上重构前后对比指标。',
    attachments: [],
    created_at: EARLIER,
    command_id: null,
    tool: null,
  },
  {
    id: 'm-2',
    agent_id: 'local-agy',
    session_id: 'sess-scheduler',
    role: 'assistant',
    kind: 'message',
    text: [
      '已完成 `LeaseScheduler` 核心状态机与分片时间轮改造，并补充了多节点抢占回归测试。',
      '',
      '> [!TIP]',
      '> 所有节点均通过单调递增 `fencing_token` 做写入围栏校验，即使旧主节点发生 GC STW 也不会覆盖新主节点的执行状态。',
      '',
      '### 核心租约续期实现（`scheduler/lease.go`）',
      '',
      '```go',
      'func (s *LeaseScheduler) Renew(ctx context.Context, taskID string, token uint64) error {',
      '    nextExpiry := s.clock.Now().Add(s.leaseTTL)',
      '    updated, err := s.store.CompareAndExtend(ctx, taskID, token, nextExpiry)',
      '    if err != nil {',
      '        return fmt.Errorf("extend lease %s: %w", taskID, err)',
      '    }',
      '    if !updated {',
      '        return ErrLeasePreempted',
      '    }',
      '    s.metrics.LeaseRenewed.Inc()',
      '    return nil',
      '}',
      '```',
      '',
      '### 压测基准对比（3 节点 · 10,000 并发任务）',
      '',
      '| 关键指标 | 重构前（轮询锁） | 重构后（时间轮 + 租约） | 提升幅度 |',
      '| --- | --- | --- | --- |',
      '| 故障接管延迟 P99 | `18.4 s` | `3.1 s` | **-83.1%** |',
      '| 调度吞吐峰值 | `1,850 tasks/s` | `6,420 tasks/s` | **+3.47×** |',
      '| 重复投递率 | `0.14%` | `0.00%`（Fencing 保障） | **零重复** |',
      '| 数据库写 QPS | `2,940 qps` | `480 qps` | **-83.7%** |',
      '',
      '两个子代理正在并行跑 `go test -race` 与边界审计，完成后我会把完整压测报告写入 `SCHEDULER_RFC.md`。',
    ].join('\n'),
    attachments: [],
    created_at: NOW,
    command_id: null,
    tool: null,
  },
]

const MONITOR_MESSAGES = {
  'sess-scheduler': SCHEDULER_MESSAGES,
  'sess-lease-test': [
    {
      id: 'mc-1',
      agent_id: 'local-codex',
      session_id: 'sess-lease-test',
      role: 'user',
      kind: 'message',
      text: '对 `CompareAndExtend` 编写 64 协程并发抢占测试并启用 `-race` 检测。',
      attachments: [],
      created_at: EARLIER,
      command_id: null,
      tool: null,
    },
    {
      id: 'mc-2',
      agent_id: 'local-codex',
      session_id: 'sess-lease-test',
      role: 'assistant',
      kind: 'message',
      text: '已补充 `TestLeaseCompareAndExtendConcurrentPreemption`，64 协程 500 轮随机时钟漂移全部通过，`0 data races`，Fencing Token 严格单调递增。',
      attachments: [],
      created_at: NOW,
      command_id: null,
      tool: null,
    },
  ],
  'sess-ui-tokens': [
    {
      id: 'mh-1',
      agent_id: 'local-hermes',
      session_id: 'sess-ui-tokens',
      role: 'user',
      kind: 'message',
      text: '检查皮肤插件与图标包插件独立切换时的 CSS 变量覆盖顺序。',
      attachments: [],
      created_at: EARLIER,
      command_id: null,
      tool: null,
    },
    {
      id: 'mh-2',
      agent_id: 'local-hermes',
      session_id: 'sess-ui-tokens',
      role: 'assistant',
      kind: 'message',
      text: '已核对 `builtinSkins.css` 与 `themeAccent.css`：`--astr-skin-*` 基础锚点保证四层级自定义配色在博朗工业、瑞士清雅、星曜毛玻璃三套皮肤下均保持高对比度。',
      attachments: [],
      created_at: NOW,
      command_id: null,
      tool: null,
    },
  ],
  'sess-perf-bench': [
    {
      id: 'mg-1',
      agent_id: 'local-grok',
      session_id: 'sess-perf-bench',
      role: 'user',
      kind: 'message',
      text: '对比 SSE 增量帧聚合在 200 并发连接下的内存驻留情况。',
      attachments: [],
      created_at: YESTERDAY,
      command_id: null,
      tool: null,
    },
    {
      id: 'mg-2',
      agent_id: 'local-grok',
      session_id: 'sess-perf-bench',
      role: 'assistant',
      kind: 'message',
      text: '开启 16ms 帧合批后，常驻堆内存从 `214 MB` 降至 `89 MB`，首字延迟 P95 保持在 `42 ms` 以内，无背压堆积。',
      attachments: [],
      created_at: YESTERDAY,
      command_id: null,
      tool: null,
    },
  ],
}

const MOCK_BOT_GROUPS = [
  {
    id: 'grp-nebula-arch',
    name: 'Nebula 架构评审组',
    description: '多 Agent 联合评审异步任务调度器设计与压测验收',
    max_hops: 10,
    active_hop: 3,
    active_speaker_agent_id: 'local-codex',
    active_speakers: ['local-codex'],
    coordination: { status: 'complete' },
    created_at: YESTERDAY,
    updated_at: NOW,
    members: [
      {
        id: 'mem-arch',
        machine_id: 'local',
        agent_id: 'local-codex',
        name: 'Codex 架构师',
        alias: '架构师',
        model_provider: 'openai',
        model_name: 'gpt-5.4',
        workspace: '/workspace/nebula-api',
      },
      {
        id: 'mem-review',
        machine_id: 'local',
        agent_id: 'local-hermes',
        name: 'Hermes 代码审查',
        alias: '审查员',
        model_provider: 'anthropic',
        model_name: 'claude-sonnet-4.5',
        workspace: '/workspace/nebula-api',
      },
      {
        id: 'mem-perf',
        machine_id: 'local',
        agent_id: 'local-grok',
        name: 'Grok 性能压测',
        alias: '压测官',
        model_provider: 'xai',
        model_name: 'grok-4',
        workspace: '/workspace/pulse-engine',
      },
    ],
    member_states: {
      'mem-arch': { status: 'success', updated_at: NOW },
      'mem-review': { status: 'success', updated_at: NOW },
      'mem-perf': { status: 'idle', updated_at: NOW },
    },
  },
  {
    id: 'grp-q4-office',
    name: 'Q4 方案联审协作群',
    description: '产品经理 Bot + 法务审阅 Bot + 财务核算 Bot 协同审稿',
    max_hops: 8,
    active_hop: 2,
    coordination: { status: 'idle' },
    created_at: YESTERDAY,
    updated_at: EARLIER,
    members: [
      {
        id: 'mem-pm',
        machine_id: 'local',
        agent_id: 'local-agy',
        name: '产品策略助理',
        alias: '产品',
        workspace: '/workspace/Q4产品规划',
      },
      {
        id: 'mem-legal',
        machine_id: 'local',
        agent_id: 'local-hermes',
        name: '合规审阅顾问',
        alias: '合规',
        workspace: '/workspace/Q4产品规划',
      },
    ],
    member_states: {
      'mem-pm': { status: 'idle', updated_at: EARLIER },
      'mem-legal': { status: 'idle', updated_at: EARLIER },
    },
  },
]

const MOCK_GROUP_MESSAGES = [
  {
    id: 'gm-1',
    group_id: 'grp-nebula-arch',
    sender_type: 'user',
    sender_id: 'user',
    sender_name: '我',
    text: '@Codex 架构师 @Hermes 代码审查 请联合评审 `LeaseScheduler` 的故障接管方案，确认无脑裂风险后移交 @Grok 性能压测 评估吞吐上限。',
    mentions: ['Codex 架构师', 'Hermes 代码审查', 'Grok 性能压测'],
    hop_count: 0,
    created_at: EARLIER,
  },
  {
    id: 'gm-2',
    group_id: 'grp-nebula-arch',
    sender_type: 'agent',
    sender_id: 'local-codex',
    sender_member_id: 'mem-arch',
    sender_name: 'Codex 架构师',
    text: [
      '已审阅 `scheduler/lease.go` 与黑板架构契约 `scheduler.review.arch`：',
      '',
      '1. **围栏令牌单调递增**：每次抢占通过数据库 `UPDATE ... WHERE fencing_token = $1` 原子递增，旧主节点续期立即返回 `ErrLeasePreempted`。',
      '2. **时间轮分片隔离**：按 `tenant_id` 哈希到 16 个无锁槽位，消除全局锁竞争。',
      '',
      '架构层无阻塞项，请 @Hermes 代码审查 复核边界异常处理。',
    ].join('\n'),
    mentions: ['Hermes 代码审查'],
    hop_count: 1,
    created_at: '2026-12-02T09:34:00+08:00',
  },
  {
    id: 'gm-3',
    group_id: 'grp-nebula-arch',
    sender_type: 'agent',
    sender_id: 'local-hermes',
    sender_member_id: 'mem-review',
    sender_name: 'Hermes 代码审查',
    text: [
      '代码审查通过，补充两项关键核验结果：',
      '- `Renew()` 在上下文取消时优先释放本地心跳协程，避免 goroutine 泄漏；',
      '- 建议把 `leaseTTL` 下限保护在 `3s` 以上，防止网络瞬时抖动触发误抢占。',
      '',
      '已同步写入共享黑板 `scheduler.review.arch`，移交 @Grok 性能压测 验收。',
    ].join('\n'),
    mentions: ['Grok 性能压测'],
    hop_count: 2,
    created_at: '2026-12-02T09:36:00+08:00',
  },
  {
    id: 'gm-4',
    group_id: 'grp-nebula-arch',
    sender_type: 'agent',
    sender_id: 'local-grok',
    sender_member_id: 'mem-perf',
    sender_name: 'Grok 性能压测',
    text: '10,000 并发任务压测验收完成：峰值吞吐达到 **6,420 tasks/s**，P99 故障接管 **3.1s**，零重复执行，已满足上线门禁。',
    mentions: [],
    hop_count: 3,
    created_at: NOW,
  },
]

const MOCK_OFFICE_DOCS = [
  {
    path: '/workspace/Q4产品规划/Q4产品增长路线图_v3.docx',
    name: 'Q4产品增长路线图_v3.docx',
    ext: '.docx',
    size: 482400,
    mod_time: NOW,
    workspace: '/workspace/Q4产品规划',
    project_key: 'q4-planning',
    project_name: 'Q4产品规划',
  },
  {
    path: '/workspace/Q4产品规划/年度预算与ROI测算表.xlsx',
    name: '年度预算与ROI测算表.xlsx',
    ext: '.xlsx',
    size: 215800,
    mod_time: EARLIER,
    workspace: '/workspace/Q4产品规划',
    project_key: 'q4-planning',
    project_name: 'Q4产品规划',
  },
  {
    path: '/workspace/Q4产品规划/管理层季度评审汇报.pptx',
    name: '管理层季度评审汇报.pptx',
    ext: '.pptx',
    size: 1843200,
    mod_time: YESTERDAY,
    workspace: '/workspace/Q4产品规划',
    project_key: 'q4-planning',
    project_name: 'Q4产品规划',
  },
  {
    path: '/workspace/Q4产品规划/客户案例脱敏合集.pdf',
    name: '客户案例脱敏合集.pdf',
    ext: '.pdf',
    size: 924100,
    mod_time: YESTERDAY,
    workspace: '/workspace/Q4产品规划',
    project_key: 'q4-planning',
    project_name: 'Q4产品规划',
  },
]

const MOCK_TODOS = [
  {
    id: 'todo-1',
    text: '汇总 Q4 渠道增长测算表并生成管理层一页纸摘要',
    status: 'open',
    priority: 'high',
    due_date: '2026-12-02',
    owner: '林晨',
    project_key: 'q4-planning',
    created_at: EARLIER,
  },
  {
    id: 'todo-2',
    text: '联合法务 Bot 复核年度企业服务框架合同附件 B',
    status: 'open',
    priority: 'medium',
    due_date: '2026-12-03',
    owner: '林晨',
    project_key: 'q4-planning',
    created_at: YESTERDAY,
  },
  {
    id: 'todo-3',
    text: '设置周五 17:30 自动汇总本周会议纪要并发送微信通道',
    status: 'open',
    priority: 'low',
    due_date: '2026-12-05',
    owner: '林晨',
    project_key: 'q4-planning',
    created_at: YESTERDAY,
  },
]

const MOCK_MEETING_ACTIONS = [
  {
    id: 'ma-1',
    meeting_id: 'mtg-1',
    meeting_title: 'Q4 产品增长与预算对齐周会',
    text: '更新客户续费率对比图表并同步至汇报 PPT 第 6 页',
    owner: '林晨',
    due_date: '2026-12-03',
    priority: 'high',
    status: 'open',
    created_at: EARLIER,
  },
  {
    id: 'ma-2',
    meeting_id: 'mtg-1',
    meeting_title: 'Q4 产品增长与预算对齐周会',
    text: '开启 Q4 产品文档目录每日自动快照备份',
    owner: '林晨',
    due_date: '2026-12-04',
    priority: 'medium',
    status: 'open',
    created_at: EARLIER,
  },
]

const MOCK_MEETINGS = [
  {
    id: 'mtg-1',
    title: 'Q4 产品增长与预算对齐周会',
    meeting_date: '2026-12-02',
    duration_seconds: 2640,
    participants: ['林晨', '周明', '苏婉'],
    summary: '对齐 Q4 重点行业增长目标、预算投放比例及两周内评审里程碑。',
    minutes_markdown: '### 核心结论\n- 优先推进企业办公套件与插件市场生态建设。',
    action_items: MOCK_MEETING_ACTIONS,
    created_at: EARLIER,
    updated_at: NOW,
  },
  {
    id: 'mtg-2',
    title: '客户成功案例复盘与汇报大纲评审',
    meeting_date: '2026-12-01',
    duration_seconds: 1820,
    participants: ['林晨', '陈思'],
    summary: '确定 3 个标杆客户脱敏数据展示口径与高层汇报节奏。',
    minutes_markdown: '### 核心结论\n- 形成统一 ROI 指标对比卡片。',
    action_items: [],
    created_at: YESTERDAY,
    updated_at: YESTERDAY,
  },
]

const MOCK_BOTS = [
  {
    id: 'bot-weekly',
    slug: 'weekly-digest',
    name: '周报复盘助理',
    description: '自动汇总多份文档与会议纪要生成管理层周报',
    workspace: '/workspace/Q4产品规划',
    agent_id: 'local-agy',
    office_mode: true,
    created_at: YESTERDAY,
    updated_at: NOW,
  },
  {
    id: 'bot-contract',
    slug: 'contract-reviewer',
    name: '合同风险审查员',
    description: '逐条核对 SLA、违约责任与合规条款并输出批注',
    workspace: '/workspace/Q4产品规划',
    agent_id: 'local-hermes',
    office_mode: true,
    created_at: YESTERDAY,
    updated_at: EARLIER,
  },
]

async function startFixtureServer(sdkShims) {
  const server = createServer(async (req, res) => {
    try {
      const url = new URL(req.url || '/', 'http://127.0.0.1')
      const pathname = decodeURIComponent(url.pathname)

      // 1. Host SDK ESM shims (/api/v1/ext/_sdk/*.js)
      if (pathname.startsWith('/api/v1/ext/_sdk/')) {
        const name = pathname.slice('/api/v1/ext/_sdk/'.length)
        const body = sdkShims.get(name)
        if (!body) {
          res.writeHead(404).end('Unknown SDK module')
          return
        }
        res
          .writeHead(200, {
            'Content-Type': 'text/javascript; charset=utf-8',
            'X-Content-Type-Options': 'nosniff',
            'Cache-Control': 'no-store',
          })
          .end(body)
        return
      }

      // 2. Official ESM plugin assets (/api/v1/ext/<id>/_esm/<file...>)
      const esmMatch = pathname.match(/^\/api\/v1\/ext\/([^/]+)\/_esm\/(.+)$/)
      if (esmMatch) {
        const pluginId = esmMatch[1]
        const relFile = esmMatch[2]
        const base = path.resolve(officialPluginsDistDir, pluginId)
        const target = path.resolve(base, relFile)
        if (!target.startsWith(base + path.sep) || !existsSync(target)) {
          res.writeHead(404).end('Plugin asset not found')
          return
        }
        const content = await readFile(target)
        res
          .writeHead(200, {
            'Content-Type': MIME_TYPES[path.extname(target).toLowerCase()] || 'application/octet-stream',
            'Cache-Control': 'no-store',
          })
          .end(content)
        return
      }

      if (pathname.startsWith('/api/') || pathname.startsWith('/ws/')) {
        res.writeHead(404).end('Handled by Playwright route mock')
        return
      }

      // 3. Frontend SPA static files from frontend/dist
      const requested = path.resolve(distDir, '.' + pathname)
      if (requested !== distDir && !requested.startsWith(distDir + path.sep)) {
        res.writeHead(403).end()
        return
      }
      let target = requested
      let content
      try {
        content = await readFile(target)
      } catch {
        target = path.join(distDir, 'index.html')
        content = await readFile(target)
      }
      res
        .writeHead(200, {
          'Content-Type': MIME_TYPES[path.extname(target).toLowerCase()] || 'application/octet-stream',
          'Cache-Control': 'no-store',
        })
        .end(content)
    } catch (err) {
      res.writeHead(500).end(String(err))
    }
  })

  await new Promise((resolve, reject) => {
    server.once('error', reject)
    server.listen(0, '127.0.0.1', resolve)
  })
  const addr = server.address()
  return { server, origin: `http://127.0.0.1:${addr.port}` }
}

async function createMockContext(browser, origin, extensionViews, options) {
  const {
    viewport,
    isMobile = false,
    profile = 'developer',
    colorScheme = 'light',
    skinId = 'braun-et66',
    iconPackId = 'braun-et66',
    seedMonitorPanes = false,
    runningSessionIds = ['sess-scheduler', 'sess-lease-test'],
    activeTaskIds = ['task-sub-audit'],
  } = options

  const sessionsForShot = MOCK_SESSIONS.map((s) => ({
    ...s,
    status: runningSessionIds.includes(s.id) ? 'running' : 'idle',
  }))
  const tasksForShot = MOCK_TASKS.filter((t) => activeTaskIds.includes(t.id))

  const context = await browser.newContext({
    viewport,
    deviceScaleFactor: 2,
    isMobile,
    hasTouch: isMobile,
    colorScheme,
    serviceWorkers: 'block',
  })

  await context.addInitScript(
    ({ token, originUrl, profileMode, scheme, skin, iconPack, monitorPanes }) => {
      if (location.origin !== originUrl) return
      localStorage.setItem('astrorder:token', token)
      localStorage.setItem('astrorder:app-profile', profileMode)
      localStorage.setItem('astrorder:onboarding:dismissed', '1')
      localStorage.setItem('astrorder:notification-prompted', '1')
      localStorage.setItem('astrorder:skin-pack', skin)
      localStorage.setItem('astrorder:icon-pack', iconPack)
      localStorage.setItem('mantine-color-scheme-value', scheme)
      localStorage.setItem('astrorder:collab_stage_collapsed', '0')
      localStorage.setItem('astrorder:collab_stage_paused', '0')
      localStorage.setItem('astrorder:settings-mode', profileMode === 'office' ? 'basic' : 'advanced')
      if (monitorPanes) {
        localStorage.setItem(
          'astrorder:monitor:state:v1',
          JSON.stringify({
            layout: 'grid',
            cols: 2,
            panes: [
              'local-agy::sess-scheduler',
              'local-codex::sess-lease-test',
              'local-hermes::sess-ui-tokens',
              'local-grok::sess-perf-bench',
            ],
          }),
        )
      }
    },
    {
      token: TOKEN,
      originUrl: origin,
      profileMode: profile,
      scheme: colorScheme,
      skin: skinId,
      iconPack: iconPackId,
      monitorPanes: seedMonitorPanes,
    },
  )

  await context.routeWebSocket('**/ws/**', (ws) => {
    ws.onMessage(() => {})
  })

  await context.route(`${origin}/api/**`, async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    // Let local static server serve _sdk shims and _esm plugin assets directly!
    if (url.pathname.startsWith('/api/v1/ext/_sdk/') || /\/api\/v1\/ext\/[^/]+\/_esm\//.test(url.pathname)) {
      return route.continue()
    }

    const p = url.pathname.replace(/^\/api\/v1/, '')
    const json = (data, status = 200) =>
      route.fulfill({
        status,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify(data),
      })

    if (p === '/auth/session') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        headers: { 'Set-Cookie': `astrorder_session=${TOKEN}; Path=/; HttpOnly; SameSite=Lax` },
        body: JSON.stringify({ authenticated: true }),
      })
    }
    if (p === '/bootstrap') {
      return json({
        protocol_version: 1,
        cursor: 42,
        agents: MOCK_AGENTS,
        sessions: sessionsForShot,
        tasks: tasksForShot,
        projects: MOCK_PROJECTS,
      })
    }
    if (p === '/draft-shelf') {
      return json({ revision: 1, count: 0, entries: [] })
    }
    if (p === '/git/status') {
      return json({
        is_git_repo: true,
        dirty: true,
        branch: 'feat/lease-scheduler',
        branches: ['feat/lease-scheduler', 'main', 'release/v0.2'],
        changed_files: 6,
        insertions: 312,
        deletions: 84,
        ahead: 2,
        behind: 0,
      })
    }
    if (p === '/extensions') return json({ items: extensionViews })
    if (p.match(/^\/extensions\/[^/]+\/config$/)) {
      return json({ values: {}, secrets: {}, masked_secrets: {}, secrets_set: {} })
    }
    if (p === '/plugins/settings') {
      return json({
        enabled: {},
        configs: {
          'app-profile': { mode: profile },
          'theme-appearance': { skinId, iconPackId },
          'office-workspace-mode': { projects: { keys: ['q4-planning'], workspaces: ['/workspace/Q4产品规划'] } },
        },
      })
    }
    if (p === '/preferences' || p.startsWith('/preferences')) {
      return json({
        appearance: {},
        session_pins: { 'local-agy::sess-scheduler': true },
        pinned_projects: ['nebula-api'],
        project_order: ['nebula-api', 'orbital-web', 'pulse-engine'],
      })
    }
    if (p === '/open-sessions') {
      return json({
        known_agent_ids: MOCK_AGENTS.map((a) => a.id),
        items: sessionsForShot.map(({ id, agent_id }) => ({ id, agent_id })),
        live: sessionsForShot
          .filter((s) => s.status === 'running')
          .map(({ id, agent_id }) => ({ id, agent_id })),
      })
    }
    if (p === '/presence') {
      return json({
        items: [],
        open: sessionsForShot.map(({ id, agent_id }) => ({ id, agent_id })),
        live: sessionsForShot
          .filter((s) => s.status === 'running')
          .map(({ id, agent_id }) => ({ id, agent_id })),
      })
    }
    if (p === '/connections') {
      return json({
        local: {
          kind: 'antigravity',
          state: 'connected',
          available: true,
          version: '0.1.5',
          agent_id: 'local-agy',
          profile_name: 'WSL',
          detail: '',
        },
        ssh: { items: [], state: 'unconfigured', settings: null, detail: '' },
      })
    }
    if (p === '/bots') return json({ items: MOCK_BOTS })
    if (p === '/bot-groups') return json({ items: MOCK_BOT_GROUPS })
    const grpMsgMatch = p.match(/^\/bot-groups\/([^/]+)\/messages$/)
    if (grpMsgMatch) {
      return json({ items: MOCK_GROUP_MESSAGES.filter((m) => m.group_id === grpMsgMatch[1]) })
    }
    const grpFilesMatch = p.match(/^\/bot-groups\/([^/]+)\/files$/)
    if (grpFilesMatch) return json({ items: [], references: [], checking: false })
    const grpMatch = p.match(/^\/bot-groups\/([^/]+)$/)
    if (grpMatch) {
      return json(MOCK_BOT_GROUPS.find((g) => g.id === grpMatch[1]) || MOCK_BOT_GROUPS[0])
    }
    if (p === '/office/profile') {
      return json({
        display_name: '林晨',
        role: '产品负责人',
        department: '产品战略部',
        default_audience: '公司管理层与业务负责人',
        writing_style: 'executive',
        tone_rules: '结论先行、数据支撑、条理清晰',
        glossary: '',
        avoid_words: '',
        auto_inject_chat: true,
      })
    }
    if (p === '/office/recent-docs') return json({ items: MOCK_OFFICE_DOCS })
    if (p === '/todos') return json({ items: MOCK_TODOS, open_count: MOCK_TODOS.length })
    if (p === '/meetings') return json({ items: MOCK_MEETINGS })
    if (p === '/meetings/action-items') {
      return json({ items: MOCK_MEETING_ACTIONS, open_count: MOCK_MEETING_ACTIONS.length })
    }
    if (p === '/schedules' || p === '/session-schedules') return json({ items: [] })
    if (p === '/background-tasks' || p === '/approvals') return json({ items: [] })
    if (p === '/system/version' || p === '/updates/check') {
      return json({ version: '0.1.5', current_version: '0.1.5', has_update: false })
    }
    if (p === '/analytics/usage') {
      return json({
        range: '7d',
        surface: 'all',
        since: 0,
        generatedAt: NOW,
        summary: { requests: 148, total_tokens: 1284000 },
        days: [],
        models: [],
        providers: [],
        accounts: [],
      })
    }
    if (p === '/analytics/model-quota') {
      return json({ model: 'gemini-4-neon', providers: [], reports: [], accounts: [] })
    }
    if (p === '/plugins/local-voice') {
      return json({ installed: false, enabled: false, running: false })
    }
    if (p === '/browser/engine') return json({ engine: 'browser_use' })
    if (p === '/toolchain/status') return json({ items: [] })

    const sessMatch = p.match(/^\/sessions\/([^/]+)\/(.+)$/)
    if (sessMatch) {
      const [, sid, op] = sessMatch
      const sess = sessionsForShot.find((s) => s.id === sid) || sessionsForShot[0]
      if (op === 'messages') {
        return json({ items: MONITOR_MESSAGES[sid] || SCHEDULER_MESSAGES, next_cursor: null })
      }
      if (op === 'commands' || op === 'tasks' || op === 'background-processes' || op === 'checkpoints') {
        return json({ items: op === 'tasks' ? tasksForShot.filter((t) => t.session_id === sid) : [] })
      }
      if (op === 'schedules') {
        return json({
          items: [
            {
              id: 'sched-1',
              name: '每日晨会要点汇总',
              enabled: true,
              kind: 'daily',
              next_run_at: '2026-12-03T09:00:00+08:00',
              prompt: '整理昨日会议待办并输出今日进展要点',
            },
          ],
        })
      }
      if (op === 'model') {
        const modelBySession = {
          'sess-scheduler': { provider: 'antigravity', model: 'gemini-4-neon', effort: 'high', branch: 'feat/lease-scheduler' },
          'sess-lease-test': { provider: 'openai', model: 'gpt-5.4', effort: 'medium', branch: 'feat/lease-scheduler' },
          'sess-ui-tokens': { provider: 'anthropic', model: 'claude-sonnet-4.5', effort: 'medium', branch: 'feat/skin-plugins' },
          'sess-perf-bench': { provider: 'xai', model: 'grok-4', effort: 'high', branch: 'main' },
        }
        return json(modelBySession[sid] || { provider: 'antigravity', model: 'gemini-4-neon', effort: 'high', branch: 'main' })
      }
      if (op === 'models') {
        return json({
          items: [
            { provider: 'antigravity', model: 'gemini-4-neon', label: 'gemini-4-neon' },
            { provider: 'openai', model: 'gpt-5.4', label: 'gpt-5.4' },
          ],
        })
      }
      if (op === 'usage') {
        return json({
          last_input_tokens: 184200,
          context_window: 1049000,
          context_available: true,
          speed: 96.4,
          source: 'native_last_request',
        })
      }
      if (op === 'git-status' || op === 'git/status') {
        return json({
          is_git_repo: true,
          branch: 'feat/lease-scheduler',
          changed_files: 6,
          insertions: 312,
          deletions: 84,
        })
      }
      if (op === 'swarm') {
        return json({
          supported: true,
          available: false,
          active: false,
          kind: 'subagents',
          title: '',
          coordinator_session_id: sid,
          current_session_id: sid,
          is_coordinator: true,
          summary: { total: 1, working: 1, waiting: 0, stopped: 0, killed: 0 },
          members: [],
          board: [],
        })
      }
      if (op === 'approval-mode') return json({ mode: 'auto' })
      if (op === 'sync') return json(sess)
      return json({ items: [] })
    }

    if (p.startsWith('/blackboard')) {
      return json({
        items: [
          {
            key: 'scheduler.review.arch',
            summary: '租约续期 Fencing Token 架构契约已评审通过',
            updated_at: NOW,
          },
        ],
      })
    }

    // Fallback empty JSON so no unexpected 404 console noise mars screenshots
    return json({ items: [], ok: true })
  })

  return context
}

async function waitForImagesAndFonts(page) {
  await page.evaluate(async () => {
    await document.fonts?.ready
    const imgs = Array.from(document.querySelectorAll('img'))
    await Promise.all(
      imgs.map((img) =>
        img.complete
          ? Promise.resolve()
          : new Promise((resolve) => {
              img.addEventListener('load', resolve, { once: true })
              img.addEventListener('error', resolve, { once: true })
              setTimeout(resolve, 2500)
            }),
      ),
    )
  })
  await page.waitForTimeout(550)
}

function resolveChromiumExecutable() {
  const candidates = [
    process.env.ASTRORDER_PLAYWRIGHT_EXECUTABLE,
    '/usr/bin/google-chrome',
    '/usr/bin/google-chrome-stable',
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
  ].filter(Boolean)
  for (const candidate of candidates) {
    if (existsSync(candidate)) return candidate
  }
  return undefined
}

async function main() {
  await mkdir(outputDir, { recursive: true })
  const sdkShims = buildSdkEsmShims()
  const extensionViews = loadOfficialExtensionViews()
  const { server, origin } = await startFixtureServer(sdkShims)
  const executablePath = resolveChromiumExecutable()
  const browser = await chromium.launch({
    headless: true,
    ...(executablePath ? { executablePath } : {}),
    env: {
      ...process.env,
      XDG_CONFIG_HOME: '/tmp/astrorder-docshot-config',
      XDG_CACHE_HOME: '/tmp/astrorder-docshot-cache',
    },
  })

  const captured = []
  try {
    // 1. Desktop Dev Workspace (wide Braun ET66 skin + colorful 3D icons + roaming 3D Studio Robots in open right whitespace)
    {
      const ctx = await createMockContext(browser, origin, extensionViews, {
        viewport: { width: 2120, height: 1120 },
        profile: 'developer',
        colorScheme: 'light',
        runningSessionIds: ['sess-scheduler'],
        activeTaskIds: ['task-sub-audit'],
      })
      const page = await ctx.newPage()
      await page.goto(`${origin}/chat/sess-scheduler?agent_id=local-agy`, { waitUntil: 'networkidle' })
      await page.waitForSelector('.transcript-inner', { timeout: 15000 })
      await page.waitForSelector('.agent-collab-stage .acs-actor', { timeout: 15000 })
      await page.evaluate(() => {
        const scroller = document.querySelector('.transcript')
        if (scroller) scroller.scrollTop = 260
      })
      await waitForImagesAndFonts(page)
      const dest = path.join(outputDir, 'workspace-desktop.png')
      await page.screenshot({ path: dest })
      captured.push('docs/assets/workspace-desktop.png')
      await ctx.close()
    }

    // 2. Office Mode Workstation (OfficeHomeDashboard + newly expanded Office sidebar modules)
    {
      const ctx = await createMockContext(browser, origin, extensionViews, {
        viewport: { width: 1560, height: 920 },
        profile: 'office',
        colorScheme: 'light',
        runningSessionIds: [],
        activeTaskIds: [],
      })
      const page = await ctx.newPage()
      await page.goto(`${origin}/chat`, { waitUntil: 'networkidle' })
      await page.waitForSelector('[aria-label="今日办公工作台"], .office-home', { timeout: 15000 })
      await waitForImagesAndFonts(page)
      const dest = path.join(outputDir, 'office-workspace.png')
      await page.screenshot({ path: dest })
      captured.push('docs/assets/office-workspace.png')
      await ctx.close()
    }

    // 3. Pluggable Skin & Icon-Pack Settings (Settings -> 常规与外观)
    {
      const ctx = await createMockContext(browser, origin, extensionViews, {
        viewport: { width: 1560, height: 920 },
        profile: 'developer',
        colorScheme: 'light',
        runningSessionIds: [],
        activeTaskIds: [],
      })
      const page = await ctx.newPage()
      await page.goto(`${origin}/settings?tab=general`, { waitUntil: 'networkidle' })
      await page.waitForSelector('.appearance-skin-grid', { timeout: 15000 })
      await page.evaluate(() => {
        const anchor = document.querySelector('.appearance-settings')
        anchor?.scrollIntoView({ block: 'start' })
      })
      await waitForImagesAndFonts(page)
      const dest = path.join(outputDir, 'appearance-plugins.png')
      await page.screenshot({ path: dest })
      captured.push('docs/assets/appearance-plugins.png')
      await ctx.close()
    }

    // 4. Panorama Monitor Matrix (/monitor via real official ESM plugin — symmetric 2x2 grid of 4 active sessions)
    {
      const ctx = await createMockContext(browser, origin, extensionViews, {
        viewport: { width: 1440, height: 900 },
        profile: 'developer',
        colorScheme: 'light',
        seedMonitorPanes: true,
        runningSessionIds: ['sess-scheduler', 'sess-lease-test', 'sess-ui-tokens', 'sess-perf-bench'],
        activeTaskIds: [],
      })
      const page = await ctx.newPage()
      await page.goto(`${origin}/monitor`, { waitUntil: 'networkidle' })
      await page.waitForSelector('.monitor-grid, .monitor-pane, .monitor-page', { timeout: 15000 })
      await waitForImagesAndFonts(page)
      const dest = path.join(outputDir, 'monitor.png')
      await page.screenshot({ path: dest })
      captured.push('docs/assets/monitor.png')
      await ctx.close()
    }

    // 5. Multi-Agent Group Chat (/groups via real official ESM plugin)
    {
      const ctx = await createMockContext(browser, origin, extensionViews, {
        viewport: { width: 1440, height: 900 },
        profile: 'developer',
        colorScheme: 'light',
        runningSessionIds: [],
        activeTaskIds: [],
      })
      const page = await ctx.newPage()
      await page.goto(`${origin}/groups/grp-nebula-arch`, { waitUntil: 'networkidle' })
      await page.waitForSelector('.group-chat-page, .bot-group-chat, .group-chat-header', { timeout: 15000 })
      await waitForImagesAndFonts(page)
      const dest = path.join(outputDir, 'groups.png')
      await page.screenshot({ path: dest })
      captured.push('docs/assets/groups.png')
      await ctx.close()
    }

    // 6. Mobile PWA Workspace (/mobile)
    {
      const ctx = await createMockContext(browser, origin, extensionViews, {
        viewport: { width: 390, height: 844 },
        isMobile: true,
        profile: 'developer',
        colorScheme: 'light',
        runningSessionIds: ['sess-scheduler'],
        activeTaskIds: ['task-sub-audit', 'task-sub-bench'],
      })
      const page = await ctx.newPage()
      await page.goto(`${origin}/mobile/chat/sess-scheduler?agent_id=local-agy`, { waitUntil: 'networkidle' })
      await page.waitForSelector('.m-transcript', { timeout: 15000 })
      await page.evaluate(() => {
        const el = document.querySelector('.m-transcript')
        if (el) el.scrollTop = 0
      })
      await waitForImagesAndFonts(page)
      const dest = path.join(outputDir, 'workspace-mobile.png')
      await page.screenshot({ path: dest })
      captured.push('docs/assets/workspace-mobile.png')
      await ctx.close()
    }

    console.log(JSON.stringify({ ok: true, captured }, null, 2))
  } finally {
    await browser.close()
    server.close()
  }
}

main().catch((err) => {
  console.error('[capture-doc-screenshots] FAILED:', err)
  process.exit(1)
})
