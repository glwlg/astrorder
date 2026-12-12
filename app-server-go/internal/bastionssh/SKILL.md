---
name: astrorder-bastion-ssh
description: 当用户已通过官方 Xshell / SecureCRT 桥接脚本（或 PuTTY 桥接）在星序中接入远程服务器 SSH 终端时，查询在线主机、读取终端输出，或在决策模型只读校验与人工审批护栏保护下直接执行运维排障命令与多行只读脚本。
---

# SSH 桥接终端排障技能

当用户需要排查远程 Linux / K8s 服务器告警或验证上线结果（无论直连、跳板机还是单点登录堡垒机）时，优先检查是否已有在线的「SSH 桥接」（`bastion-ssh`）终端会话。**一旦有在线会话，直接调用 `ext call bastion-ssh exec` 主动执行排障与验证命令，无需让用户手工复制粘贴输出。**

## 可执行文件与沙箱要求

- 使用本技能的绝对路径可执行文件：Unix 为 `<skill_dir>/scripts/aoa`，Windows 为 `<skill_dir>/scripts/aoa.exe`（下文命令中的 `aoa` 均指该**完整绝对路径**，不要直接运行裸 `aoa`）。
- **沙箱环境必须直出沙箱执行（如 Antigravity 传入 `BypassSandbox: true`）**：`aoa` 需要读取项目目录外的凭据并访问星序本地/网关 HTTP API；在沙箱内执行会报 `Missing Astrorder agent token (ASTRORDER_AGENT_TOKEN or .token)`。每次调用 `aoa` 请直接绕过沙箱执行，避免反复失败重试。

## 可用命令

1. **查看当前会话已绑定的在线远程主机**（SSH 桥接按对话会话隔离，在哪个会话桥接即归属哪个会话）：
   ```bash
   aoa ext call bastion-ssh list_sessions
   ```

2. **直接执行远程排障命令或只读检查脚本（决策模型 + 人工审批双层护栏）**：
   ```bash
   # 推荐：用 --param 直接传参（免去 JSON 双引号转义问题）
   aoa ext call bastion-ssh exec --param session_id="<id>" --param command='df -h'

   # 多行或含单引号脚本可用 --json（注意 ext call 用 --json，不要用 invoke）
   aoa ext call bastion-ssh exec --json '{"session_id":"<id>","command":"kubectl -n default get pods -o wide"}'
   ```
   - 省略 `session_id` 时默认使用最近活跃的在线终端会话；超时可用 `--param timeout_sec=120`（默认 60，最大 300）。
   - **自动分级审批机制**：
     - 当用户开启 **「只读自动放行（决策模型）」**（`readonly_auto`）时：
       1. 静态白名单内的简单只读命令（如 `df -h`、`kubectl get pods -A`、`systemctl status`）立即直接执行；
       2. 多行只读排障脚本（如带 `for` 循环、`kubectl exec <pod> -- nginx -v 2>&1`、`curl -I`、`2>/dev/null` 的只读诊断脚本）会在执行前由星序**决策模型**自动判定：确认 100% 纯只读后直接执行；
       3. 凡涉及写文件、配置修改、服务重启、集群变更、非只读 HTTP 请求、提权或无法确认纯只读的命令，以及所有高危命令，都会自动在星序界面弹出**人工审批卡片**（展示决策模型判定原因），等待用户点击「批准执行」后再执行。
     - 当用户处于 **「手动审批」**（`manual`）模式时，所有 `exec` 请求都会自动在星序界面弹出审批卡片，由用户一键批准执行。
   - **编写建议**：
     - 只读排查尽量写成纯只读命令/脚本（避免临时文件重定向 `> /tmp/...`、避免 `sudo`、避免交互式或持续阻塞命令如无 `-n` 的 `top`、`tail -f`、`watch`、`vim`）。
     - 涉及变更/重启/清理操作时，先简要说明操作目的与影响范围，再调用 `aoa ext call bastion-ssh exec` 触发用户审批卡片。

3. **只读读取终端最近输出**（当用户已在官方 Xshell / 终端里手工执行了命令）：
   ```bash
   aoa ext call bastion-ssh read_output --param session_id="<id>" --param lines=80
   ```

## 无在线会话时的提示

如果 `list_sessions` 返回 `connected_count: 0`，请提示用户：
1. 像平常一样使用**官方原版 Xshell**（或 SecureCRT）登录目标服务器；
2. 在官方 Xshell 中点「快速命令栏」绑定的 **连星序** 按钮（或 **工具 → 脚本 → 运行** `astrorder-xshell-bridge.js`），标签出现 `【星序】` 后即自动接管；
3. 同时把建议的排障命令以 `bash` 代码块给出，接入后用户可直接点代码块右上角的 **「执行」** 按钮一键运行并回传结果。
