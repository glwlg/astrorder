# 星序网页哨兵 · Astrorder Web Sentinel (Chrome / Edge Manifest V3)

通用网页局部元素监控与 Agent 触发浏览器扩展：专为需要真实内网/SSO 登录态的网页（如公司 OA 审批列表、监控告警页、工单系统、价格/公告监控）设计。

## 核心能力

1. **可视化元素圈选器（Shadow DOM 隔离，支持同源 `iframe` & Shadow DOM）**
   - 单元素模式：监控审批角标数字、状态文本、关键词出现/消失。
   - 列表多行模式（按 `L` 切换）：自动泛化同类行选择器，精确计算集合 Diff（新增/移除条目），并支持配置结构化子字段（如申请人、金额、单号）。
2. **SPA 接口 XHR / Fetch JSON 旁路监听**
   - 页面 `MAIN` 世界只读监听 JSON 响应，支持 JSON 路径提取（如 `data.list`、`data.todoCount`）与 `401/403` 登录过期捕获。
3. **后台定时巡检（关掉 OA 网页照样运行）**
   - 基于 `chrome.alarms` 按分钟巡检，支持活页优先、免标签页带 Cookie `fetch`（Offscreen `DOMParser`）与后台静默标签页 SPA 巡检。
   - 自动检测 SSO/CAS/OAuth 登录重定向，发送登录态过期提醒。
   - 支持夜间/周末免打扰时段、防抖、冷却期、指纹去重与敏感字段正则脱敏。
4. **多通道并行联动**
   - 触发星序 Agent 会话（发到已有会话 / 新建会话 / 派单给专才 Bot，支持 `{{...}}` Prompt 模板与自动附带网页截图）。
   - 写入星序「待我决策」个人待办 + 推送星序灵动岛通知。
   - 转发摘要与截图到已连接的微信（官方 iLink Bot）/ 钉钉 / Telegram。
   - 浏览器原生系统通知（点击直达目标标签页）、扩展徽章计数、通用自定义 HTTP Webhook。
5. **右键菜单 & 侧边栏快捷投喂**
   - 任意网页选中文本或整页+截图一键发送给星序 Agent、个人待办或 IM 通道。

## 构建与安装

```bash
node scripts/build-web-sentinel-ext.mjs
```

打开 `chrome://extensions`（或 `edge://extensions`）→ 开启「开发者模式」→ 点击「加载已解压的扩展程序」→ 选择 `extensions/web-sentinel/dist/` 目录即可。
