---
name: astrorder-web-sentinel
description: 管理、查询并遥控 Chrome/Edge 星序网页哨兵扩展：读取 OA 待审批 Diff、列出已打开标签页、远程嗅探页面结构、执行多页采集与详情钻取以及查询商品历史价格趋势。
---

# Astrorder Web Sentinel (网页哨兵 & 智能采集器)

通过用户已登录的 Chrome / Edge 浏览器插件执行网页局部监控、多页自动化数据采集（含电商商品卡片、OA 表格、二级详情钻取与 API 协议直采）以及历史价格/指标趋势追踪。

## 可用 Agent 能力

- `astrorder-agent ext call web-sentinel status`：查看网页哨兵状态、浏览器扩展在线态与统计。
- `astrorder-agent ext call web-sentinel recent_events --json '{"limit":20}'`：查看近期网页变更、OA 审批 Diff、登录过期告警与采集记录。
- `astrorder-agent ext call web-sentinel list_tabs`：列出用户当前浏览器打开的标签页，便于确认目标页面。
- `astrorder-agent ext call web-sentinel sniff_tab --json '{"tab_id":123}'`：远程嗅探用户当前网页中的表格、电商商品网格、翻页按钮与已录制 JSON API（省略 `tab_id` 默认当前活动页）。
- `astrorder-agent ext call web-sentinel remote_scrape --json '{"goal":"抓取前5页商品标题、价格、销量和店铺","max_pages":5,"auto_clean":true,"track_price":true}'`：直接遥控用户的浏览器插件执行 AI 自动配置并翻页采集，拿回结构化数据行！
- `astrorder-agent ext call web-sentinel price_history --json '{"query":"关键词"}'`：查询历史价格/指标时序追踪数据与跌破史低记录。

## 使用规范

1. **优先复用真实登录态**：当用户希望抓取需要登录/内网态的 OA、工单、ERP 或电商页面时，优先调用 `list_tabs` → `sniff_tab` → `remote_scrape`（通过用户真实浏览器执行，不绕过任何验证码、登录墙或访问控制）。
2. **遇风控/验证码立即停并回报**：若浏览器扩展返回登录过期或反爬验证中断，明确告知用户到对应标签页完成验证后继续（已自动保存断点）。
3. **结构化交付**：收到网页哨兵投递或远程抓取的大批量采集结果时，结合完整 JSON/CSV 附件给出清晰 Markdown 表格、统计结论及落地文件路径。
