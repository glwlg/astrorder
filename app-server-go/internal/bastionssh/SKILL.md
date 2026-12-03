---
name: astrorder-bastion-ssh
description: 当用户已通过官方 Xshell / SecureCRT 桥接脚本（或 PuTTY 桥接）在星序中接入远程服务器 SSH 终端时，查询在线主机、读取终端输出，或在用户审批/只读白名单保护下直接执行运维排障命令。
---

# SSH 桥接终端排障技能

当用户需要排查远程 Linux / K8s 服务器告警（如磁盘爆满、服务异常、容器排查等，无论直连、跳板机还是单点登录堡垒机）时，使用星序内置的「SSH 桥接」（`bastion-ssh`）能力直接与用户已登录的远程终端协同，无需让用户手工来回复制命令和粘贴输出。

## 可用命令

1. **查看当前已接入的在线远程主机**：
   ```bash
   astrorder-agent invoke bastion-ssh.list_sessions
   ```
   （简写别名：`astrorder-agent bastion sessions`）

2. **在已连接的远程终端执行命令（受安全审批护栏保护，纯净原始命令直发）**：
   ```bash
   astrorder-agent invoke bastion-ssh.exec --json '{"session_id":"<id>","command":"df -h"}'
   ```
   - 省略 `session_id` 时默认使用最近活跃的在线终端会话。
   - **安全规则**：
     - 优先拆分成短小、清晰的**纯只读诊断命令**（如 `df -h`、`du -xh --max-depth=2 / | sort -hr | head -n 20`、`kubectl get pods -A`、`journalctl -n 100 --no-pager`）。
     - 涉及清理、删除、重启、配置修改等写/高危命令（`rm`、`kill`、`systemctl restart`、`kubectl delete/apply` 等）必须先说明原因与影响范围，再发起执行请求，由用户在星序界面人工批准后执行。
     - 切勿运行会永久阻塞的交互命令（如无 `-n` 参数的 `top`、`tail -f`、`vim`、`less`）；若需查看日志请加 `tail -n 100` 或 `journalctl --no-pager -n 100`。

3. **只读读取终端最近输出**（当用户已在官方 Xshell / 终端里手工执行了命令）：
   ```bash
   astrorder-agent invoke bastion-ssh.read_output --json '{"session_id":"<id>","lines":80}'
   ```

## 无在线会话时的提示

如果 `list_sessions` 返回 `connected_count: 0`，请提示用户：
1. 像平常一样使用**官方原版 Xshell**（或 SecureCRT）登录目标服务器；
2. 在官方 Xshell 中点「快速命令栏」绑定的 **连星序** 按钮（或 **工具 → 脚本 → 运行** `astrorder-xshell-bridge.js`），标签出现 `【星序】` 后即自动接管；
3. 同时把建议的排障命令以 `bash` 代码块给出，接入后用户可直接点代码块右上角的 **「执行」** 按钮一键运行并回传结果。
