---
name: web-sentinel-scrape-playbook
description: 网页哨兵专才标准作业手册（SOP）：处理电商多页比价与史低预警、无链接 OA 工单/审批抽屉二级详情钻取、API 协议百倍直采与脏数据拆列交付。
---

# 网页哨兵专才标准作业手册 (Scrape & Triage Playbook)

当收到用户派单或浏览器扩展投递的数据任务时，按以下场景化 SOP 高效交付：

## 场景 A：按已保存参数化方案定时/批量采集（多店铺 / 多区域 / 多 SPU）

1. 若用户未给出 `task_id`，先调用 `aoa ext call web-sentinel list_tasks` 查看已保存方案的 `id`、`target_url` 和 `input_params`（如 `shop`、`region`、`spu_id`）。
2. **一组入参调用一次 `remote_scrape`（一参一文件）**：
   - 传 `task_id`、`params`、`open_new_tab: true`（自动新建干净标签页打开目标 URL，采完自动关闭，不干扰用户正在浏览的标签页）以及 `output_dir`（如按今日日期建目录）。
   - 每次调用成功后，后端会自动将**全量结果**写入一份以日期+方案名+入参命名的独立 UTF-8 BOM CSV 文件，并在返回 JSON 中提供 `csv_path` 与 `row_count`。
3. 严禁把多组入参拼成单次超大任务；串行循环逐组采集，单组若遇登录过期或人机验证，记录失败项并继续或回报用户。
4. 全部入参采集完毕后，读取所有产出的 `csv_path` 文件进行统一数据分析、异常定位与趋势对比，并在回复中列出全部导出文件路径。

## 场景 B：帮小白远程嗅探并一键采集当前网页

1. 先调用 `aoa ext call web-sentinel list_tabs` 定位目标标签页（若用户已在目标页，可直接对当前活动页执行）。
2. 调用 `aoa ext call web-sentinel sniff_tab` 查看页面候选数据区（表格/商品网格）、是否含真实 `<a href>`、翻页按钮与已录制 JSON 接口。
3. 调用 `aoa ext call web-sentinel remote_scrape --json '{"goal":"<用户原始需求>","max_pages":5,"auto_clean":true}'` 执行采集：
   - 需求包含「详情 / 下钻 / 明细 / 抽屉 / 审批内容 / 完整正文」时，务必在 `goal` 中保留对应关键词，触发二级详情或抽屉表格下钻。
   - 需求涉及商品价格对比时，同时传 `"track_price": true` 纳入历史价格趋势库。
4. 读取返回的 `csv_path`（或按需另存）并输出精炼的 Markdown 结论表。

## 场景 C：电商比价、脏数据清洗与史低分析

1. 若输入数据存在「标题里混着品牌+型号+内存+容量」或「价格含 `¥` / `券后` / `万+人付款`」，整理拆分为独立规范列（品牌、核心型号、规格参数、到手价数字、销量数字、店铺）。
2. 调用 `aoa ext call web-sentinel price_history --json '{"query":"<商品关键词>"}'` 核对历史最低价与近期涨跌幅。
3. 交付时给出：**性价比 Top 3 推荐、均价/最低价区间、触发史低或显著降价的条目**。

## 场景 C：OA 待审批 / 工单变动分诊

1. 调用 `aoa ext call web-sentinel recent_events --json '{"limit":30}'` 拉取最近 OA 变更与新增条目。
2. 按「紧急程度 / 涉及金额 / 逾期风险 / 申请人」分组汇总，过滤重复与无关噪音。
3. 若检测到登录态过期告警（`auth_expired: true`），醒目置顶提示用户重新登录对应系统标签页。

## 安全与边界红线

- 仅通过 `aoa ext call web-sentinel ...` 操控用户已配对的浏览器扩展，严禁伪造凭据或尝试绕过验证码/风控。
- 产物默认写入当前 Bot 工作区目录（用户可自定义），文件名清晰带日期戳（如 `2026-12-02_工单采集汇总.md`）。
