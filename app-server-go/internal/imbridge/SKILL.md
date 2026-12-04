---
name: astrorder-im-bridge
description: Use when the user asks to send an image, file, text notification, or QR code directly to their WeChat (official iLink Bot), DingTalk, or Telegram — or to inspect connected IM channels and recipients.
---

# Astrorder IM Bridge Plugin (`im-bridge`)

Connect Astrorder to **WeChat (official iLink Bot)**, **DingTalk (Stream Bot)**, and **Telegram Bot** for bidirectional chat, notifications, and pushing any **image, file, text, or generated QR code** directly to the user's phone.

Note: Users can also forward any image, file, video, or message directly from Astrorder PWA or Desktop UI (via long-press or the toolbar send menu). Use the CLI commands below whenever the user explicitly asks you to push an artifact or notification to their IM channel.

## Executable Location

Use this installed skill's verified sibling executable: `<skill_dir>/scripts/astrorder-agent.exe` on Windows or `<skill_dir>/scripts/astrorder-agent` on Unix. In commands below, `astrorder-agent` means that exact executable.

## Commands

### 1. Check Connected IM Channels & Default Recipients
```bash
astrorder-agent ext call im-bridge status
```

### 2. Push Any Image (Screenshot, Chart, Preview, QR Image)
```bash
astrorder-agent ext call im-bridge send_image \
  --param file_path="path/to/image.png" \
  --param caption="图片说明（可选）" \
  --param channel=wechat
```

### 3. Push Any Video (MP4 / MOV — Auto-Fallback to File Above 20 MiB)
```bash
astrorder-agent ext call im-bridge send_video \
  --param file_path="path/to/video.mp4" \
  --param caption="视频说明（可选）" \
  --param channel=wechat
```
> **Large Video Rule:** Compact MP4 videos (`<= 20 MiB`) are sent as native playable videos. Videos **larger than 20 MiB (up to 100 MiB)** are **automatically sent as file attachments** by `im-bridge` — **do NOT compress or re-encode videos just to squeeze them under 20 MiB**.

### 4. Push Any File (PDF, ZIP, Video, Report, Log, Build Artifact — up to 100 MiB)
```bash
astrorder-agent ext call im-bridge send_file \
  --param file_path="dist/report.pdf" \
  --param caption="附件说明（可选）"
```

### 5. Push Text / Markdown Notification
```bash
astrorder-agent ext call im-bridge send_text \
  --param text="任务已完成"
```

### 6. Render a URL/Text as a QR Code Image and Push (Optional)
```bash
astrorder-agent ext call im-bridge send_qr \
  --param content="https://example.com/..." \
  --param caption="扫码链接说明"
```

### 7. List Known IM Recipients & Bound Chats
```bash
astrorder-agent ext call im-bridge list_targets
```

## Channel ↔ Bot Binding & `/new` Slash Command
IM chats (WeChat / DingTalk / Telegram) bind directly to a **Specialist Bot (project workspace)**:
- `/bots` + `/bind <index|name>` binds the IM chat to a Bot.
- `/new` (or `/new <task>`) starts a brand-new clean session under the bound Bot instead of staying in one growing conversation.
- `/sessions` lists that Bot's recent sessions and `/use <index>` switches back to an earlier session if needed.

## WeChat `context_token` Note
WeChat iLink Bot requires a recent inbound message `context_token` from the user. If a push returns `queued: true` with `needs_wechat_ping: true`, let the user know they can send any short message to the bot in WeChat and Astrorder will automatically flush the queued image/file right away.
