---
name: wechat-mp-publish
description: Use when publishing WeChat Official Account media and drafts via Astrorder zero-exposure secret broker.
---

# 微信公众号零明文发布技能（由 `wechat-mp-secret` 插件提供）

本技能配合星序密钥管理与 `wechat-mp-secret` 插件使用，**严禁向用户索要或打印 `AppSecret`**。

## 1. 检查已授权的公众号密钥别名

```bash
astrorder-agent secrets list
```

确认返回的别名（通常为 `wechat_mp`）以及 `supports_token_broker: true`。

## 2. 上传素材（零明文代理，AppSecret 与 access_token 均不暴露）

- 上传封面永久素材（返回 `thumb_media_id`）：
```bash
astrorder-agent secrets http --alias wechat_mp --method POST \
  --url "https://api.weixin.qq.com/cgi-bin/material/add_material" \
  --query "type=image" \
  --auth token \
  --multipart-file "media=@cover.jpg"
```

- 上传图文正文配图（返回 `url`）：
```bash
astrorder-agent secrets http --alias wechat_mp --method POST \
  --url "https://api.weixin.qq.com/cgi-bin/media/uploadimg" \
  --auth token \
  --multipart-file "media=@inline.png"
```

## 3. 新建图文草稿

将 UTF-8 JSON 写入 `draft.json` 后调用：

```bash
astrorder-agent secrets http --alias wechat_mp --method POST \
  --url "https://api.weixin.qq.com/cgi-bin/draft/add" \
  --auth token \
  --header "Content-Type: application/json" \
  --body-file draft.json
```

## 4. 配合官方 SDK 使用

- **方式 A（短期令牌）**：调用 `astrorder-agent secrets token --alias wechat_mp` 获取 2 小时短期 `access_token`（`AppSecret` 永不离开星序加密进程），注入 SDK 的 token 存储。
- **方式 B（本地网关）**：调用 `astrorder-agent secrets gateway-url --alias wechat_mp --auth token`，将 SDK 的 `API_BASE_URL` 指向返回的本地网关地址。
- **方式 C（L2 受控子进程，需用户显式开启）**：`astrorder-agent secrets exec --alias wechat_mp -- python publish_wechat.py`。
