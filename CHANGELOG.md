# Changelog

All notable changes to `tinysurge-discord` are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.0] - 2026-12-09

### Added

- Cron-scheduled polling of unread entries from the Miniflux v1 REST API (`X-Auth-Token` and Basic authentication, category/feed filtering, and automatic mark-as-read after successful delivery).
- Open Graph, Twitter Card, and HTML metadata scraper with SSRF private-network protection, bounded body reads, and CSS colour-hint extraction (`theme-color` dark/light media preference, `og:color`, `msapplication-TileColor`, Safari `mask-icon`, and deterministic domain fallback).
- Discord REST v10 bot client with rate-limit (`429 Retry-After`) handling and rich embed builder displaying Title, Source, Link, Author, description excerpt, hero image, favicon, reading time, and accent colour.
- Environment variable configuration including `*_FILE` secret-file support, `DRY_RUN`, and `RUN_ONCE` modes.
- Split `stdout` (`DEBUG`/`INFO`) and `stderr` (`WARN`/`ERROR`) structured `slog` logging (`text` and `json`) with automatic credential redaction.
- Prometheus `/metrics`, `/healthz`, and `/readyz` HTTP endpoints plus built-in `-healthcheck` CLI probe.
- Multi-architecture (`linux/amd64`, `linux/arm64`) distroless container image published to GitHub Container Registry (`ghcr.io/scetrov/tinysurge-discord`).
