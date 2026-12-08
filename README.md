# reelzero

A short-video platform backend built on [go-zero](https://go-zero.dev): an HTTP gateway, four gRPC microservices and a Next.js web client. It covers five business domains: accounts, videos, interactions, social graph and messaging. The feed is driven by a rule-based recommender that learns from real playback behaviour.

> Inspired and built up from [CutebreadCat/go-zero-tiktok](https://github.com/CutebreadCat/go-zero-tiktok). Thanks for the solid foundation.

[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![go-zero](https://img.shields.io/badge/go--zero-1.10-blue)](https://go-zero.dev)
[![gRPC](https://img.shields.io/badge/gRPC-etcd-green)](https://grpc.io)
[![License](https://img.shields.io/badge/License-MIT-yellow)](LICENSE)

---

## Architecture

```mermaid
flowchart TB
    client(["Browser · Next.js client"]) --> gw

    gw["<b>gateway</b> :8888<br/>auth · rate limiting · orchestration"]

    subgraph services["gRPC services"]
        direction LR
        user["<b>user</b><br/>accounts · MFA"]
        video["<b>video</b><br/>feeds · ranking · QoS"]
        inter["<b>interaction</b><br/>likes · comments"]
        comm["<b>communication</b><br/>follows · messages"]
    end

    subgraph infra["infrastructure"]
        direction LR
        etcd[("etcd<br/>discovery")]
        mysql[("MySQL")]
        redis[("Redis")]
        kafka[("Kafka")]
        oss[("Object storage")]
    end

    gw --> services
    services --> infra
```

| Service | Responsibility | Port | Backing stores |
|---|---|---|---|
| frontend | Web client: feed, search, publish, profile, messages, plus a live X-ray mode that shows each request travelling through the system | 3000 (dev) / 80 | – |
| gateway | HTTP API: authentication, rate limiting, cross-service orchestration | 8888 | Redis (rate limits), Kafka (events) |
| user.rpc | Registration, login, token refresh, TOTP MFA, avatars | 8890 | MySQL, Redis, object storage |
| video.rpc | Publishing, search, trending, four feed scenes, recommendation, playback QoS, tracking consumer | 8891 | MySQL, Redis, Kafka, object storage |
| interaction.rpc | Likes, favorites, comments and replies | 8892 | MySQL, Redis, Kafka |
| communication.rpc | Follow graph, followers, friends; notification center | 8893 | MySQL |

Design rules:

- **The gateway orchestrates; RPC services never call each other.** Dependencies form a star, so there are no call cycles and a failing service only affects the endpoints that use it.
- **Layered services.** Each RPC service is split into `logic → domain → dal`. The domain layer declares the repository interfaces it needs and the data layer implements them, so business logic is tested without a real database.
- **Resilience on every hop.** go-zero puts timeouts, circuit breakers and adaptive load shedding on both sides of each RPC. Business error codes are carried across gRPC, so a wrong password stays a user error and a database outage trips the breaker.

---

## Core flows

### 1. Publishing a video: fan-out on write

Publishing writes the video once and pushes its ID into every follower's inbox, so reading the following feed is a single sorted-set range query.

```mermaid
sequenceDiagram
    autonumber
    participant C as Client
    participant GW as gateway
    participant VR as video.rpc
    participant CR as communication.rpc
    participant R as Redis

    C->>GW: POST /videos (multipart)
    GW->>VR: PublishVideo
    VR->>VR: upload to object storage, insert video + stats rows
    VR->>R: ZADD feed:global
    VR-->>GW: video_id, published_at
    GW->>CR: page through followers (capped at 10k, 10 s budget)
    CR-->>GW: follower IDs
    GW->>VR: FeedFanout(video_id, followers)
    VR->>R: pipelined ZADD feed:inbox:{uid}
    Note over GW,R: fan-out is best effort: failures are logged and never block publishing
```

### 2. Recommended feed: three-way recall and rule-based ranking

```mermaid
flowchart LR
    A["GET /feed-items<br/>scene=recommend"] --> V[video.rpc]
    subgraph recall["Recall"]
        direction LR
        r1[Following inbox]
        r2[Trending pool]
        r3[Global pool]
    end
    V --> recall
    recall --> H["Batch hydrate<br/>video · hot score · QoS"]
    H --> S["Score<br/>0.5 hot + 0.2 freshness<br/>+ 0.2 follow + 0.1 QoS"]
    S --> D["Re-rank<br/>drop seen videos<br/>cap videos per author"]
    D --> F["Timeline fallback<br/>if the page is short"]
    F --> O[Cursor page + mark as seen]
```

The gateway then hydrates authors from user.rpc and the viewer's like / favorite state from interaction.rpc.

### 3. Likes and favorites: Redis first, eventually consistent

```mermaid
sequenceDiagram
    autonumber
    participant C as Client
    participant GW as gateway
    participant IR as interaction.rpc
    participant R as Redis
    participant K as Kafka
    participant DB as MySQL

    C->>GW: PUT /videos/:id/like
    GW->>IR: LikeVideo
    IR->>R: Lua script: relation set + user timeline + counter + dirty flag (atomic, idempotent)
    IR-->>K: LikeEvent
    IR-->>GW: ok
    GW-->>K: hot-score recalculation event
    GW->>GW: notify the author (best effort)
    K->>IR: consumer marks the video dirty
    loop every 5 s
        IR->>R: LikeCountSyncer reads dirty videos
        IR->>DB: batch-flush relations and counters
    end
```

### 4. Behaviour tracking: closing the recommendation loop

```mermaid
sequenceDiagram
    autonumber
    participant C as Client
    participant GW as gateway
    participant K as Kafka
    participant VR as video.rpc
    participant R as Redis
    participant DB as MySQL

    C->>GW: POST /tracking-events (batched impressions, plays, progress, completions)
    GW-->>C: immediate ack (fire and forget)
    GW->>K: publish events
    K->>VR: tracking consumer
    VR->>R: impressions → per-user seen-set
    VR->>DB: view events
    Note over VR,DB: QoS worker periodically aggregates stalls, errors and completion rate, which feed the ranking score
```

---

## Features

**Feed and recommendation**
- Four feed scenes behind one endpoint, all with opaque cursor pagination: `timeline` (global, newest first), `following` (fan-out inbox), `hot` (trending ZSET) and `recommend`.
- Recommendation with three-way recall, weighted rule scoring (popularity, freshness, social signal, playback quality), seen-video de-duplication, per-author diversification and a timeline fallback.
- Hot scores recomputed asynchronously from interaction events; trending pool trimmed by a background cleaner.

**Video and playback**
- Multipart upload to object storage, keyword search, per-user video lists, trending list.
- Playback QoS reporting (stalls, errors, bitrate) aggregated by a background worker and fed into ranking.
- Batched behaviour tracking through Kafka, consumed asynchronously by video.rpc.

**Interaction and social**
- Likes and favorites answered from Redis via Lua scripts, persisted to MySQL by a batching syncer.
- Comments and threaded replies with idempotency keys and comment likes.
- Follow / unfollow, followers, following and mutual friends; follow counters kept in a separate stats table.
- Notification center for likes, comments and follows: unread counts and batch mark-as-read, idempotent on `(receiver_id, event_id)`.

**Accounts and security**
- Access + refresh JWTs, refresh tokens stored and rotated in Redis, tokens accepted from cookies or `Authorization: Bearer`.
- TOTP two-factor authentication (QR provisioning and binding).
- Per-client-IP rate limiting with Redis-backed shared counters, trusted-proxy aware, degrading to local counters if Redis is unavailable.
- Per-route request size and timeout limits for uploads.

**Reliability and scale-out**
- Unique snowflake node IDs per replica (`SNOWFLAKE_NODE_ID`), so IDs stay unique across horizontally scaled pods.
- Bounded, configurable database connection pools in every service.
- Uniqueness enforced by database constraints; concurrent duplicate writes are recognised and reported as user errors.

**Live X-ray mode** *(in progress)*
- Toggle it while using the app to watch each action travel through the system: gateway → RPC services → Redis / MySQL / Kafka, with per-hop latency.
- Protection mechanisms light up as they fire: rate limiting (429), open circuit breakers, load shedding.
- Asynchronous pipelines made visible: Kafka events, the like syncer flushing to MySQL, and feed fan-out reaching followers' inboxes.

**Observability and quality**
- Prometheus metrics on every process, OpenTelemetry tracing, structured zap logs with trace IDs, Loki / Alloy / Grafana log pipeline.
- Table-driven unit tests on a pure-Go SQLite database (no Docker, no cgo), including concurrency tests run with `-race`.
- Schema managed by versioned golang-migrate migrations; golangci-lint configuration included.

---

## API overview

| Area | Endpoints |
|---|---|
| Accounts | `POST /users` · `POST /sessions` · `POST /sessions/refresh` · `GET /users/me` · `PUT /users/me/photo` · `GET /users/me/mfa/qr` · `POST /users/me/mfa/bind` |
| Videos | `POST /videos` · `GET /videos/search` · `GET /videos/popular` · `GET /users/:id/videos` · `GET /feed-items?scene=` |
| Interaction | `PUT/DELETE /videos/:id/like` · `PUT/DELETE /videos/:id/favorite` · `GET/POST /videos/:id/comments` · `POST /comments/:id/replies` · `DELETE /comments/:id` · `PUT/DELETE /comments/:id/like` · `GET /users/me/likes` · `GET /users/me/favorites` |
| Social | `PUT/DELETE /users/me/following/:id` · `GET /users/me/following` · `GET /users/me/followers` · `GET /users/me/friends` |
| Messages | `GET /messages` · `PATCH /messages` · `GET /message-stats/unread` |
| Telemetry | `POST /tracking-events` · `POST /playback-qos-reports` |

---

## Tech stack

| Area | Choices |
|---|---|
| Language / framework | Go 1.26, go-zero 1.10 (goctl code generation), GORM |
| Frontend | Next.js (React, TypeScript), Tailwind CSS, Framer Motion; Nginx `/api` proxy |
| Communication | gRPC + protobuf, etcd service discovery |
| Storage | MySQL 8, Redis 7, Kafka, Aliyun OSS (MinIO planned) |
| Auth | JWT (access + refresh), TOTP MFA |
| Observability | Prometheus, OpenTelemetry, zap, Loki / Alloy / Grafana |
| Tooling | Docker Compose, golang-migrate, golangci-lint |

---

## Project layout

```
api/                    .api definitions for the gateway (goctl source)
app/
  gateway/api/          HTTP gateway: handlers, logic, middleware
  <service>/rpc/        user · video · interaction · communication
    <service>.proto     gRPC contract (goctl source)
    internal/
      logic/            one file per RPC method
      domain/           business rules, repository interfaces, workers
      dal/              GORM models (tables/) and repositories (reposity/)
      svc/              dependency wiring
pkg/                    shared code: errors, JWT, Kafka, logging, DB helpers, test utilities
migrations/             versioned SQL schema
deploy/                 Docker Compose, Nginx, monitoring, scripts
frontend/               web client (being rewritten in Next.js)
```

---

## Getting started (macOS)

Requirements: Go (the toolchain version in `go.mod` is fetched automatically), Docker Desktop, and Node 18+ for the frontend.

```bash
make infra-up                    # etcd, MySQL :3309, Redis :6888, Kafka
make migrate-up                  # create tables
make build-local                 # build 5 binaries into bin/
bash deploy/scripts/run-local.sh # run all services in one terminal; Ctrl-C stops them all
```

Smoke test:

```bash
curl -X POST localhost:8888/users    -d 'username=alice&password=123456'
curl -X POST localhost:8888/sessions -d 'username=alice&password=123456' -c /tmp/cj
curl -b /tmp/cj localhost:8888/users/me
```

Frontend: the client is being rewritten in Next.js; setup instructions will land with it.

Tests: `go test -race ./...`

Video upload uses Aliyun OSS. Without credentials the service still starts, but publishing fails until a storage backend is configured.

---

## Roadmap

- [ ] Next.js client with the live X-ray mode
- [ ] Load testing with k6, profiling hot paths with pprof
- [ ] Map errors to proper HTTP status codes; connection-pool and RPC dashboards in Grafana
- [ ] Kubernetes (kind): multiple replicas, HPA, MinIO, presigned direct-to-storage uploads
- [ ] Salted password hashing (bcrypt / argon2); credentials in the request body only

## License

MIT. See [LICENSE](LICENSE).
