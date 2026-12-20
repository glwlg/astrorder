# 项目操作约束

## 本机发布前置审批（强制红线）

- **严禁未经用户明确同意直接发布、同步或重启任何本机已安装组件**（包括 `node scripts/deploy-local.mjs`、`astrorderctl.exe service app stop|restart`、覆盖 `<InstallDir>` 或 `node scripts/register-share-target.mjs`）。
- 大内核重启或本机发布会中断进行中的会议录音与实时连接；即使此前已获准开发，也不可默认视为同意立即发布。
- **默认流程**：仅在工作区内完成代码改动、测试与构建校验，完成后汇报结果并主动询问是否发布（涉及 `--app`/`--desktop` 时提醒确认无会议录音），得到明确同意后再发布。

## 小内核与服务边界

- **小内核更新仅暂存不激活**：Agent 仅可构建、校验并暂存 `astrorder-sessiond.exe.new`，严禁自行停止、重启或更新小内核（须由用户通过托盘「小内核 → 更新小内核」手动激活）。
- **受控启停大内核**：启停大内核必须经已安装的 `astrorderctl.exe service app` 或 `scripts/deploy-local.mjs`，禁止直接裸杀/裸起 `astrorder-app.exe`。
