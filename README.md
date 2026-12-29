# pixiv-tagbot

[中文](README.md) | [English](README_EN.md)

Telegram Pixiv 标签发图机器人：管理员在私聊中按标签或作者获取过滤去重后的作品，可一键发布到频道，并将原图发送到频道帖关联讨论群的评论区。仅配置的管理员可用，界面支持中文、日语、英语。

## 功能

- 按标签或作者查询，支持多标签 AND / OR、排除标签和附加标签；中文标签可通过可选词典映射为日文标签。
- 按分级、AI、最低收藏、单作品页数、作品类型、排除标签等条件过滤，跳过动图，并按 30 天历史去重；候选不足时回退重发并标注“（重发）”。
- 抽图结果连同反馈卡片发送到管理员私聊，可“再来一张”“查看原帖”或“发到频道”。
- `/settings` 统一调整发送格式、每次数量、分级、AI、作品类型、最低收藏、最多张数、权重和默认排除标签，对全部查询和定时推送生效。
- `/save` 保存当前查询为预设，`/schedule` 定时推送；预设文件修改后自动热重载。
- 发布带 caption 的相册到频道；配置关联讨论群后，自动在频道帖评论区补发同一作品的原图文档。
- 支持中文、日语、英语界面，`/lang` 切换。

## 快速开始

准备：

- Telegram Bot token（通过 BotFather 创建 Bot 获取）
- 管理员的 Telegram 数值 user id（`ADMIN_ID`）
- Pixiv OAuth refresh token（`PIXIV_REFRESH_TOKEN`）
- 或从 [GitHub Releases](https://github.com/llxo/pixiv-tagbot/releases) 下载 `linux-amd64` / `linux-arm64` / `linux-armv7` 二进制压缩包

```bash
mkdir -p pixiv-tagbot && cd pixiv-tagbot
curl -fsSL -o compose.yml https://raw.githubusercontent.com/llxo/pixiv-tagbot/main/compose.yml
curl -fsSL -o .env https://raw.githubusercontent.com/llxo/pixiv-tagbot/main/.env.example
# 编辑 .env，至少填写 TAGBOT_TOKEN、ADMIN_ID、PIXIV_REFRESH_TOKEN

docker pull ghcr.io/llxo/pixiv-tagbot:latest
docker compose up -d
docker compose logs -f
```

Docker 镜像发布在 GHCR：`ghcr.io/llxo/pixiv-tagbot:latest`（版本标签如 `ghcr.io/llxo/pixiv-tagbot:0.1.0`）；如需本地构建，可执行 `docker build -t ghcr.io/llxo/pixiv-tagbot:latest .`。

首次启动会自动生成 `data/tagbot_presets.json`。启动后在 Telegram 私聊向机器人发送 `/start` 验证。

可选配置：

- 中文标签词典：在 `/tagdict` 面板点击“下载词表”获取最新词典，词典仅在中文界面加载。
- 频道发布：在 `.env` 配置 `TAGBOT_CHANNEL_ID` 和 `TAGBOT_COMMENT_GROUP_ID`。
- 其他环境变量及说明见 `.env.example`。

## 使用

### 命令

| 命令 | 说明 |
| --- | --- |
| `/pick 标签...` | 按标签、作者或查询参数查询；不带参数时重抽上一次查询 |
| `/pick @预设名` | 按预设查询 |
| `/settings` | 打开全局设置面板 |
| `/schedule 预设名 间隔` | 设置定时推送，如 `1h`、`30m`、`1d`、`1h30m`；`off` 取消 |
| `/schedule` | 查看下次定时执行时间 |
| `/save 名称` | 把上次查询保存为预设 |
| `/presets` | 打开预设管理面板，可改名、删除、设置定时 |
| `/refresh` | 清空候选缓存 |
| `/tagdict` | 打开标签词典面板，可下载、重建或恢复词典 |
| `/lang [zh\|ja\|en]` | 切换界面语言，不带参数时打开语言选择面板 |
| `/id` | 显示当前 chat id |
| `/help` | 查看帮助（`/start` 等同） |
| `/cancel` | 取消当前等待输入的操作 |

### 查询语法

- `百合 校园`：多个标签 AND。
- `百合|校园`：多个标签 OR。
- `百合 -漫画`：排除标签。
- `+标签`：附加包含标签。
- `author=123` 或 `author=123,456`：按作者 id 查询。
- 普通文字直接当作标签查询；上一次查询之后，仅发送 `+标签` / `-标签` 会在原条件上追加或排除。

分级、数量、最低收藏等阈值在 `/settings` 中调整。

### 设置与预设

`/settings` 的修改立即生效，并覆盖预设中对应的发送和过滤字段。

预设文件默认为 `data/tagbot_presets.json`，修改后自动热重载；示例见 `tagbot.example.json`。

## 频道发布与讨论群

配置 `TAGBOT_CHANNEL_ID` 后，手动抽图和定时任务会先发到管理员私聊并附反馈卡片；点击 `发到频道` 后发布带 caption 的相册到频道。

再配置 `TAGBOT_COMMENT_GROUP_ID` 后，频道帖转发到关联讨论群时，机器人会自动在该帖评论区回复同一作品的原图文档。评论区缺少原图时，管理员发送频道帖链接（可附 Pixiv 作品链接或作品 id）即可补发。

未配置频道时，手动查询发到管理员私聊，定时任务发到预设的 `target_chat_id`（未配置则默认 `ADMIN_ID`）。机器人需要有向频道和讨论群发送消息的权限。
