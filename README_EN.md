# pixiv-tagbot

[English](README_EN.md) | [中文](README.md)

A Telegram bot for posting Pixiv artwork by tag: administrators can fetch filtered, deduplicated works by tag or artist in private chat, publish them to a channel with one click, and send the original images to the comment section of the linked discussion group. Only the configured administrator can use it, and the interface supports Chinese, Japanese, and English.

## Features

- Search by tag or artist, with multi-tag AND / OR, excluded tags, and additional tags; Chinese tags can be mapped to Japanese tags through an optional dictionary.
- Filter by rating, AI, minimum bookmarks, page count per work, work type, excluded tags, etc.; skip animated works and deduplicate against 30 days of history; when candidates are insufficient, fall back to reposting with a "(repost)" label.
- Send the sampled result with a feedback card to the administrator's private chat, where it can be rerolled, opened on Pixiv, or published to the channel.
- `/settings` centrally adjusts send format, count per batch, rating, AI, work type, minimum bookmarks, max images, weights, and default excluded tags, applying to all queries and scheduled pushes.
- `/save` saves the current query as a preset; `/schedule` sets up scheduled pushes; the preset file hot-reloads after modification.
- Publish captioned albums to the channel; when a linked discussion group is configured, automatically send the same work's original images as documents in the channel post's comment section.
- Supports Chinese, Japanese, and English interfaces, switchable with `/lang`.

## Quick Start

Prerequisites:

- A Telegram Bot token (created via BotFather)
- The administrator's Telegram numeric user id (`ADMIN_ID`)
- A Pixiv OAuth refresh token (`PIXIV_REFRESH_TOKEN`)
- Or download the `linux-amd64` / `linux-arm64` / `linux-armv7` binary archives from [GitHub Releases](https://github.com/llxo/pixiv-tagbot/releases)

```bash
mkdir -p pixiv-tagbot && cd pixiv-tagbot
curl -fsSL -o compose.yml https://raw.githubusercontent.com/llxo/pixiv-tagbot/main/compose.yml
curl -fsSL -o .env https://raw.githubusercontent.com/llxo/pixiv-tagbot/main/.env.example
# Edit .env and fill in at least TAGBOT_TOKEN, ADMIN_ID, PIXIV_REFRESH_TOKEN

docker pull ghcr.io/llxo/pixiv-tagbot:latest
docker compose up -d
docker compose logs -f
```

Docker images are published on GHCR: `ghcr.io/llxo/pixiv-tagbot:latest` (version tags such as `ghcr.io/llxo/pixiv-tagbot:0.1.0`); to build locally, run `docker build -t ghcr.io/llxo/pixiv-tagbot:latest .`.

On first start, `data/tagbot_presets.json` is generated automatically. After starting, send `/start` to the bot in private chat to verify.

Optional configuration:

- Chinese tag dictionary: click "Download Dictionary" in the `/tagdict` panel to get the latest dictionary; the dictionary is loaded only in the Chinese interface.
- Channel publishing: configure `TAGBOT_CHANNEL_ID` and `TAGBOT_COMMENT_GROUP_ID` in `.env`.
- See `.env.example` for other environment variables and explanations.

## Usage

### Commands

| Command | Description |
| --- | --- |
| `/pick tags...` | Query by tag, artist, or query parameters; without arguments, reroll from the last query |
| `/pick @preset` | Query by preset |
| `/settings` | Open the global settings panel |
| `/schedule preset interval` | Set up a scheduled push, e.g. `1h`, `30m`, `1d`, `1h30m`; `off` cancels it |
| `/schedule` | Show the next scheduled run time |
| `/save name` | Save the last query as a preset |
| `/presets` | Open the preset management panel to rename, delete, or schedule presets |
| `/refresh` | Clear the candidate cache |
| `/tagdict` | Open the tag dictionary panel to download, rebuild, or restore the dictionary |
| `/lang [zh\|ja\|en]` | Switch interface language; without arguments, open the language selection panel |
| `/id` | Show the current chat id |
| `/help` | View help (same as `/start`) |
| `/cancel` | Cancel the current operation waiting for input |

### Query Syntax

- `百合 校园`: multiple tags with AND.
- `百合|校园`: multiple tags with OR.
- `百合 -漫画`: exclude tags.
- `+tag`: additional required tag.
- `author=123` or `author=123,456`: query by artist id.
- Plain text is treated as a tag query; after a previous query, sending only `+tag` / `-tag` appends or excludes tags on top of the original conditions.

Rating, count, minimum bookmarks, and other thresholds are adjusted in `/settings`.

### Settings and Presets

Changes in `/settings` take effect immediately and override the corresponding send and filter fields in presets.

The preset file defaults to `data/tagbot_presets.json` and hot-reloads after modification; see `tagbot.example.json` for an example.

## Channel Publishing and Discussion Group

When `TAGBOT_CHANNEL_ID` is configured, manual queries and scheduled tasks are first sent to the administrator's private chat with a feedback card; clicking "Publish to Channel" publishes the captioned album to the channel.

When `TAGBOT_COMMENT_GROUP_ID` is also configured, after the channel post is forwarded to the linked discussion group, the bot automatically replies in that post's comment section with the same work's original images as documents. If the comment section is missing the original images, the administrator can send the channel post link (optionally with a Pixiv work link or work id) to backfill them.

When no channel is configured, manual queries go to the administrator's private chat, and scheduled tasks go to the preset's `target_chat_id` (or `ADMIN_ID` if unset). The bot needs permission to send messages in the channel and discussion group.
