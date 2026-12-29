---
name: astrorder-web-sentinel
description: 管理、查询并遥控 Chrome/Edge 星序网页哨兵扩展：读取 OA 待审批 Diff、列出已打开标签页、远程嗅探页面结构、执行多页采集与详情钻取以及查询商品历史价格趋势。
---

# Astrorder Web Sentinel (网页哨兵 & 智能采集器)

通过用户已登录的 Chrome / Edge 浏览器插件执行网页局部监控、多页自动化数据采集（含电商商品卡片、OA 表格、二级详情钻取与 API 协议直采）以及历史价格/指标趋势追踪。

## 可用 Agent 能力

- `aoa ext call web-sentinel status`：查看网页哨兵状态、浏览器扩展在线态与统计。
- `aoa ext call web-sentinel recent_events --json '{"limit":20}'`：查看近期网页变更、OA 审批 Diff、登录过期告警与采集记录。
- `aoa ext call web-sentinel list_tabs`：列出用户当前浏览器打开的标签页，便于确认目标页面。
- `aoa ext call web-sentinel list_tasks`：列出浏览器扩展已保存的参数化采集方案（含 `task_id`、名称、目标 `target_url` 与运行入参 `input_params` 定义）。
- `aoa ext call web-sentinel sniff_tab --json '{"tab_id":123}'`：远程嗅探用户当前网页中的表格、电商商品网格、翻页按钮与已录制 JSON API（省略 `tab_id` 默认当前活动页）。
- `aoa ext call web-sentinel remote_scrape --json '{"task_id":"scrape_xxx","open_new_tab":true,"output_dir":"./exports/2026-12-29","timeout_sec":600,"params":{"shop":"Lakora Garden","region":"欧区","spu_id":"9957673282"}}'`：按已保存方案与指定入参执行采集（自动新建标签页打开目标 URL，执行前置筛选与抽屉明细表抓取，并将本次入参的完整结果**单独导出为一份 UTF-8 BOM CSV 文件**返回 `csv_path`；默认等待超时 600 秒、最高可传 `timeout_sec: 1800`，适合多页/多抽屉明细的大数据量 SPU；也可省略 `task_id` 改传 `goal` 走 AI 即席采集）。
- `aoa ext call web-sentinel price_history --json '{"query":"关键词"}'`：查询历史价格/指标时序追踪数据与跌破史低记录。

## 使用规范

1. **优先复用真实登录态与已保存方案**：若用户已配好参数化采集方案（可先 `list_tasks` 查看），直接按 `task_id` + `params` + `open_new_tab: true` 执行；不要绕过任何验证码、登录墙或访问控制。
2. **多组入参串行逐份落盘（一参一文件）**：当需要采集多店铺 / 多区域 / 多 SPU 时，**逐组串行调用 `remote_scrape`**，每组入参对应产出一份独立的 CSV（如一个 SPU 一个 CSV，从返回字段 `csv_path` 获取完整文件路径），全部完成后再统一读取这些 CSV 文件做数据分析，避免多组混杂或截断。
3. **遇风控/验证码立即停并回报**：若浏览器扩展返回登录过期或反爬验证中断，明确告知用户到对应标签页完成验证后继续（已保留对应标签页与断点）。
4. **结构化交付**：读取完整 `csv_path` / JSON 附件给出清晰 Markdown 汇总表、统计结论与所有落地文件路径。
