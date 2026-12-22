# Crowdsourced Live Bus Tracker API

A production-hardened Go backend for a crowdsourced live bus tracking mobile application built with **Gin**, **`github.com/coder/websocket`**, **PostgreSQL 16 + PostGIS**, and **`pgx/v5`** (PostgreSQL-only persistence with in-memory rate limiting, pub/sub, WS tickets, and live position cache).

## Features

- **Anonymous live reporting & voting:** Devices register via `POST /v1/devices/register` (no PII, no phone number, no ad IDs) with Play Integrity / App Attest hooks (`REQUIRE_ATTESTATION=true` in production).
- **Community-curated transit catalog:** Verified users (Google/Apple OAuth) create pending routes (GeoJSON `LineString`), ordered stops (destination = final active stop), and buses. Pending items activate on moderator approval or `N` distinct `trusted` device confirmations (default `5`).
- **Location trust & consensus engine:**
  - 5-stage validation: PostGIS `ST_DWithin` (50 m), GPS accuracy <= 50 m, implied speed <= 120 km/h, forward bus-consistent movement along route, authoritative server timestamp.
  - Multi-day consensus trust tiers (`new` -> `established` -> `trusted`) with daily reward caps to prevent volume farming.
  - Sybil IP quorum cap (max 2 devices per IP), cluster-based outlier rejection, and Weiszfeld trust-weighted spatial median.
- **Hardened WebSocket hub (`coder/websocket`):** Single-use ticket auth (`POST /v1/ws/ticket`), strict `OriginPatterns`, 4 KB read limit, ping/pong heartbeats, per-connection rate/subscription limits, bounded send channels that evict slow consumers immediately, and leak-free shutdown.
- **Privacy by design:** Broadcasts contain only bus position (never `device_id`/`user_id`), structured JSON logs redact coordinates and tokens, raw reports live in daily partitions purged after `LOCATION_RETENTION_DAYS` (default `7`), and `DELETE /v1/me` erases account/device and raw reports.

## Quick Start

### 1. Local single-instance mode (in-memory rate limiter & pub/sub)
```bash
make docker-up
curl http://localhost:8080/readyz