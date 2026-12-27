# tinysurge-discord

`tinysurge-discord` is a lightweight Go Discord bot that polls a [Miniflux](https://miniflux.app/) RSS reader on a cron schedule, scrapes Open Graph metadata and theme/brand colour hints from each linked article page, and posts rich embeds to a Discord channel.

Report bugs or feature requests in [GitHub Issues](https://github.com/Scetrov/tinysurge-discord/issues), read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request, review our [Code of Conduct](CODE_OF_CONDUCT.md), and report suspected vulnerabilities privately via [SECURITY.md](SECURITY.md).

## Features

- **Cron-scheduled Miniflux polling**: Standard 5-field cron expressions (`*/5 * * * *`) or descriptors (`@every 10m`, `@hourly`) with configurable IANA timezone, startup execution, and non-overlapping run protection.
- **Unread item ingestion & delivery tracking**: Reads unread items via the Miniflux v1 API (`X-Auth-Token` or HTTP Basic authentication, optional category/feed filters) and marks each item as `read` immediately after posting to Discord so partial batch failures never duplicate already-posted items.
- **Open Graph & colour-hint scraping**: Extracts `og:title`, `og:description`, `og:image`, `og:site_name`, `author`, favicon, and page colour hints (`theme-color` with dark-mode preference, `og:color`, `msapplication-TileColor`, and Safari `mask-icon` brand colours), parsing `#hex`, `rgb()`, `hsl()`, and CSS named colours. Includes SSRF protection blocking private/loopback networks by default and graceful fallback to RSS metadata when a publisher blocks scraping.
- **Polished Discord Rich Embeds**: Combines Open Graph and RSS metadata into a clean Discord v10 embed displaying **Title**, **Source**, **Link**, **Author**, description excerpt, hero image, site icon, reading time, publication timestamp, and brand accent colour, with automatic `429 Retry-After` rate-limit handling.
- **12-factor observability**: Environment-variable configuration (including `*_FILE` secret paths), Prometheus `/metrics`, `/healthz`, and `/readyz` endpoints, and structured `slog` output routing `DEBUG`/`INFO` to `stdout` and `WARN`/`ERROR` to `stderr` with automatic secret redaction.
- **Hardened container image**: Multi-architecture (`linux/amd64`, `linux/arm64`) rootless distroless container image published to GitHub Container Registry (`ghcr.io/scetrov/tinysurge-discord`).

## Quick start (Container)

Pull and run the image from GitHub Container Registry:

```sh
docker run --rm \
  -e MINIFLUX_BASE_URL="https://miniflux.example.com" \
  -e MINIFLUX_API_TOKEN="your-miniflux-api-token" \
  -e DISCORD_BOT_TOKEN="your-discord-bot-token" \
  -e DISCORD_CHANNEL_ID="123456789012345678" \
  -e CRON_SCHEDULE="*/5 * * * *" \
  -p 127.0.0.1:9102:9102 \
  ghcr.io/scetrov/tinysurge-discord:main
```

To mount secrets as files instead of passing plaintext environment variables, set `MINIFLUX_API_TOKEN_FILE` and `DISCORD_BOT_TOKEN_FILE`.

## Discord bot setup

1. Create an application in the [Discord Developer Portal](https://discord.com/developers/applications) and add a **Bot** user.
2. Copy the Bot Token (`DISCORD_BOT_TOKEN`). No Privileged Gateway Intents (`MESSAGE CONTENT`, `PRESENCE`, or `SERVER MEMBERS`) are required because `tinysurge-discord` posts outbound messages over the stateless Discord REST v10 API.
3. Invite the bot to your server with OAuth2 scope `bot` and channel permissions:
   - **View Channel** (`1024`)
   - **Send Messages** (`2048`)
   - **Embed Links** (`16384`)
4. Copy the target text channel's numeric snowflake ID (`DISCORD_CHANNEL_ID`).

## Configuration reference

All configuration is supplied through environment variables (see [`.env.example`](.env.example)):

| Variable | Required | Default | Description |
| --- | --- | --- | --- |
| `MINIFLUX_BASE_URL` | Yes | — | Base HTTP(S) URL of the Miniflux instance (e.g. `https://miniflux.example.com`). |
| `MINIFLUX_API_TOKEN` | Yes* | — | Miniflux personal API key (`X-Auth-Token`). Mutually exclusive with `MINIFLUX_API_TOKEN_FILE`. |
| `MINIFLUX_API_TOKEN_FILE` | Yes* | — | Path to a file containing the Miniflux personal API key. |
| `MINIFLUX_USERNAME` | No* | — | Miniflux username if using HTTP Basic authentication instead of an API token. |
| `MINIFLUX_PASSWORD` | No* | — | Miniflux password for Basic authentication (or use `MINIFLUX_PASSWORD_FILE`). |
| `MINIFLUX_PASSWORD_FILE` | No* | — | Path to a file containing `MINIFLUX_PASSWORD`. |
| `MINIFLUX_CATEGORY_ID` | No | — | Only fetch unread entries belonging to this positive numeric category ID. |
| `MINIFLUX_FEED_ID` | No | — | Only fetch unread entries belonging to this positive numeric feed ID. |
| `MINIFLUX_BATCH_LIMIT` | No | `50` | Maximum unread entries fetched per poll cycle (`1`–`500`). |
| `MINIFLUX_MARK_AS_READ` | No | `true` | Mark each entry as `read` in Miniflux after posting its embed to Discord. |
| `DISCORD_BOT_TOKEN` | Yes** | — | Discord Bot token. Mutually exclusive with `DISCORD_BOT_TOKEN_FILE`. |
| `DISCORD_BOT_TOKEN_FILE` | Yes** | — | Path to a file containing the Discord Bot token. |
| `DISCORD_CHANNEL_ID` | Yes** | — | Numeric Discord channel snowflake ID to post embeds into. |
| `DISCORD_API_BASE_URL` | No | `https://discord.com/api/v10` | Discord REST API base URL (override for local testing). |
| `DISCORD_POST_DELAY` | No | `250ms` | Delay between consecutive messages within a batch (`0s` to disable). |
| `CRON_SCHEDULE` | No | `*/5 * * * *` | 5-field cron schedule or `@every <duration>` / `@hourly` descriptor. |
| `CRON_TIMEZONE` | No | `UTC` | IANA timezone name for evaluating `CRON_SCHEDULE` (e.g. `Europe/London`). |
| `RUN_ON_STARTUP` | No | `true` | Execute an immediate poll cycle on startup before waiting for the next cron tick. |
| `RUN_ONCE` | No | `false` | Execute a single poll cycle and exit immediately. |
| `DRY_RUN` | No | `false` | Fetch unread items and scrape Open Graph data without posting to Discord or marking items read. |
| `METRICS_LISTEN_ADDR` | No | `:9102` | TCP listen address for `/metrics`, `/healthz`, and `/readyz` (set empty to disable). |
| `HTTP_TIMEOUT` | No | `15s` | Per-request HTTP timeout for Miniflux, article scraping, and Discord requests. |
| `OG_MAX_BODY_BYTES` | No | `2097152` | Maximum HTML response bytes read per scraped article (`1024`–`33554432`). |
| `OG_ALLOW_PRIVATE_NETWORKS` | No | `false` | Allow scraping loopback/RFC1918/link-local article URLs (keep `false` for untrusted feeds). |
| `USER_AGENT` | No | `tinysurge-discord (+https://github.com/Scetrov/tinysurge-discord)` | HTTP `User-Agent` sent to Miniflux and scraped article servers. |
| `LOG_LEVEL` | No | `info` | Minimum log level: `debug`, `info`, `warn`, or `error`. |
| `LOG_FORMAT` | No | `text` | Structured log encoding: `text` or `json`. |

*\*Provide either `MINIFLUX_API_TOKEN` / `MINIFLUX_API_TOKEN_FILE` or both `MINIFLUX_USERNAME` and `MINIFLUX_PASSWORD` / `MINIFLUX_PASSWORD_FILE`.*
*\*\*Required unless `DRY_RUN=true`.*

## Observability

### Logging (`stdout` and `stderr`)

`tinysurge-discord` splits log streams by severity to aid debugging and log shipping:

- **`stdout`**: `DEBUG` and `INFO` operational events (startup configuration summary, poll runs, Open Graph extraction details, posted embeds).
- **`stderr`**: `WARN` and `ERROR` diagnostic events (Open Graph scrape fallbacks, rate limits, API or configuration errors).

Any log attribute whose key contains `token`, `password`, `secret`, or `authorization` is automatically redacted to `[REDACTED]`.

### Prometheus metrics & health probes

When `METRICS_LISTEN_ADDR` is enabled (default `:9102`), the HTTP server exposes:

- `GET /metrics` — Prometheus / OpenMetrics exposition endpoint:
  - `tinysurge_build_info{version, go_version}`
  - `tinysurge_runs_total{status="success"|"partial_error"|"error"|"skipped_overlap"}`
  - `tinysurge_run_duration_seconds`
  - `tinysurge_last_run_timestamp_seconds`
  - `tinysurge_last_success_timestamp_seconds`
  - `tinysurge_miniflux_entries_fetched_total`
  - `tinysurge_miniflux_requests_total{operation="me"|"get_unread"|"mark_read", status="success"|"error"}`
  - `tinysurge_opengraph_requests_total{status="success"|"fallback"|"error", color_source="meta"|"fallback"}`
  - `tinysurge_opengraph_duration_seconds`
  - `tinysurge_discord_messages_total{status="success"|"rate_limited"|"error"}`
  - `tinysurge_discord_request_duration_seconds`
  - Standard Go runtime (`go_*`) and process (`process_*`) collectors.
- `GET /healthz` — Liveness probe (`200 OK`).
- `GET /readyz` — Readiness probe (`200 OK` after initial Miniflux authentication succeeds; `503 Service Unavailable` otherwise).

The binary also provides `-healthcheck` (`tinysurge-discord -healthcheck`), used by the distroless container `HEALTHCHECK`.

## Build and verify locally

Requires Go 1.27.5 or newer:

```sh
CGO_ENABLED=0 go build -trimpath -o tinysurge-discord ./cmd/tinysurge-discord
go vet -mod=readonly ./...
go test -mod=readonly -race -cover ./...
```

## License

`tinysurge-discord` is licensed under the [Apache License 2.0](LICENSE).
