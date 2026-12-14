# PutraTrade

AI-powered decision-support and education backend for Bursa Malaysia. XGBoost
models (served by an external Python gRPC ML server) predict, SHAP explains,
and an LLM agent translates — through a read-only tool gateway, with every
step auditable. Educational information only, not financial advice.

## What it is, phase by phase

| Phase | What landed |
|---|---|
| 0 | Foundation: config, classified `errs`, HTTP helpers, store, health checks, migrations 00001–00005 |
| 1 | Auth (email/password + JWT), instruments, glossary |
| 2 | ML model registry: proto client, model sync, `/models*` |
| 3 | Predictions: Go-computed features, full ML-response validation, SHAP persistence, `/predictions*` |
| 4 | Append-only audit log API (`/action-logs*`) |
| 5 | Decisions: v1 rule engine, `proposed` decisions, no-op executor |
| 6 | News context (`news_context` only — never ML evidence), noop/fixture provider |
| 7 | Agent tool gateway: 11 read-only tools, evidence envelopes, size cap, per-session cap |
| 8 | Agent: chat sessions, bounded tool loop, one-shot explanations with stored evidence |
| 9 | Hardening: per-user rate limits, prompt-injection tests, Dockerfile/compose, this README |

Product rules P1–P9 (predictions/decisions/explanations/audit are separate
concepts; the LLM may only reach data through the tool gateway; news is never
ML evidence; `UP`/`DOWN`/`STILL` are predictions, not trade instructions; …)
are documented in `.opencode/skills/execution/SKILL.md`.

## Architecture

```
Layer 1  internal/api/            chi router, middleware (correlation ID,
         internal/api/putratrade/  logging, recovery, JWT auth, rate limit),
                                 handlers + DTOs under /api/v1
Layer 2  internal/<domain>/       managers: auth, instrument, model,
                                 prediction, decision, news, auditlog,
                                 agent (+ agent/gateway), glossary
         internal/mlclient|llm|   external adapters behind consumer-side
         newsfeed|marketsrc|      interfaces (gRPC ML, LLM HTTP, news, Yahoo)
         features/
Layer 3  internal/store/          domain structs + consumer interfaces
Layer 4  internal/store/ (sqlc)   pgx/sqlc over PostgreSQL; goose migrations
                                 in db/migrations/, queries in db/queries/
```

Errors flow store/adapter → `internal/errs` (classified Kind) →
`internal/api/failure` → the `{error:{code,message}}` envelope. Raw SQL,
gRPC, or LLM-provider text never reaches clients.

## Prerequisites

- Go 1.27 (`go version` → `go1.27.0`)
- PostgreSQL 15/16 (local installer or `docker compose` below); dev default
  host port **5433**
- The Python ML gRPC server on `:50051` (`proto/shipment.proto` — the Go
  client only; the server is a separate repo)
- Optional: an LLM API key for `POST /agent/stock-news` (any
  OpenAI-compatible Chat Completions endpoint — `pkg/inference`)
- Optional: `goose` for migrations (see below)

## Configuration

Configuration is **environment-only** (`internal/config`, via `caarlos0/env`).
`config.Load` reads the repo-root `.env` (git-ignored) and exports its
`KEY=value` lines into the process environment, then parses them; a `-config`
flag overrides the file to load, but it must be a **dotenv file** (`KEY=value`
per line) — a YAML file is silently ignored. Secrets come from env only and
must never be committed.

Development defaults live in one place: `.env`. `development/compose.yaml`
(postgres on host `5433`), goose and the Go server all read that file, so
`POSTGRES_PASSWORD`/`GOOSE_DBSTRING`/`APP_DATABASE_DSN` never drift apart.
Do not hand the server a YAML config — it will not be read.

| Variable | Default | Notes |
|---|---|---|
| `ENVIRONMENT` | `development` | must be `development` or `production` |
| `APP_SERVER_ADDRESS` | `:8080` | HTTP listen address |
| `APP_SERVER_SHUTDOWN_TIMEOUT` | `10s` | graceful shutdown drain |
| `APP_SERVER_READ_TIMEOUT` / `APP_SERVER_WRITE_TIMEOUT` | `15s` / `60s` | |
| `APP_DATABASE_DSN` | *(required)* | e.g. `postgres://postgres:<password>@localhost:5433/putratrade?sslmode=disable` |
| `APP_AUTH_JWT_SECRET` | | HS256 signing secret |
| `APP_AUTH_ACCESS_TTL` | `24h` | access-token lifetime (dev `.env` sets `168h`) |
| `APP_AUTH_ACCESS_TTL` | `24h` | |
| `APP_ML_ADDR` | `ml-server:50051` | external Python ML server |
| `APP_ML_TLS` | `false` | |
| `APP_ML_PREDICT_TIMEOUT` | `20s` | |
| `APP_INFERENCE_BASE_URL` | | Chat Completions API base, e.g. `https://generativelanguage.googleapis.com/v1beta/openai` or `https://api.deepseek.com/v1` (legacy `APP_LLM_PROVIDER=gemini\|deepseek` still maps to these) |
| `APP_INFERENCE_MODEL` / `APP_INFERENCE_API_KEY` | | empty base URL ⇒ `POST /agent/stock-news` returns 503 on a cache miss (legacy `APP_LLM_MODEL`/`APP_LLM_API_KEY` honoured) |
| `APP_INFERENCE_TIMEOUT` / `APP_INFERENCE_MAX_TOOL_ITERATIONS` | `45s` / `6` | stock-news tool loop bounds |
| `APP_NEWS_PROVIDER` | `noop` | `[OPEN] #5`, see Limitations |
| `APP_NEWS_API_KEY` | | |
| `APP_DECISION_PREDICTION_MAX_AGE_DAYS` | `3` | freshness rule |
| `APP_DECISION_DEFAULT_MIN_CONFIDENCE` | `0.5` | fallback threshold |
| `APP_RATE_LIMIT_PREDICTION_PER_MIN` / `..._BURST` | `10` / `5` | strict limit on `POST /predictions` |
| `APP_RATE_LIMIT_STOCK_NEWS_PER_MIN` / `..._BURST` | `30` / `10` | strict limit on `POST /agent/stock-news` (legacy `APP_RATE_LIMIT_AGENT_*` honoured) |

Example (PowerShell) — everything is in `.env`, just run it:

```powershell
.\development\dev.sh up       # start Postgres on :5433
.\development\dev.sh migrate  # apply goose migrations
.\development\dev.sh run      # go run ./cmd (reads .env)
curl http://localhost:8080/healthz
```

## Database setup (migrations)

The app does **not** auto-migrate (SKILL 10). Apply goose migrations yourself:

```bash
./development/dev.sh migrate   # = goose postgres "$GOOSE_DBSTRING" -dir db/migrations up
```

or explicitly:

```powershell
%USERPROFILE%\go\bin\goose.exe postgres "host=localhost port=5433 user=postgres password=<password> dbname=putratrade sslmode=disable" -dir db\migrations up
```

(Note the goose argument order: `goose DRIVER DBSTRING [OPTIONS] COMMAND`.)

(Or install goose via `go install github.com/pressly/goose/v3/cmd/goose@latest`
first. The repo `.env` carries the `GOOSE_DBSTRING` for the same purpose —
fill in your password there locally; never commit secrets.)

## Build & run

The binary entrypoint is the `main` package directly in `cmd/` (`cmd/main.go`):

```bash
./development/dev.sh up        # start Postgres (:5433) and wait until healthy
./development/dev.sh migrate   # goose up against that Postgres
./development/dev.sh run       # go run ./cmd — loads the repo-root .env
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
```

`go run ./cmd` on its own works too (it auto-loads the repo-root `.env`), as
long as Postgres is already up.

## Verify gates

```bash
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1
```

## Testing

- **Unit tests need no database**: `go test ./...` runs manager, handler,
  gateway, and agent tests against in-memory fakes (`mock<Domain>Store` /
  `fn`-field mocks, `httptest` + chi). Integration tests against a real
  Postgres are optional and not wired into the default gate; run the API
  against a migrated local Postgres for manual verification.

## Curl smoke flow

Base URL `http://localhost:8080/api/v1`. All routes except
`/auth/register|login` (and root `/healthz`, `/readyz`) require
`Authorization: Bearer <token>`. Success envelope: `{code,message,data}`;
lists: `{items, next_cursor}` (`next_cursor` is `null` when no more pages).

```bash
# 1. Register -> data.token, then login for a fresh token
curl -s -X POST localhost:8080/api/v1/auth/register -d '{"email":"you@example.com","password":"<...>","display_name":"You"}'
TOKEN=<paste data.token>
curl -s localhost:8080/api/v1/auth/me -H "Authorization: Bearer $TOKEN"
curl -s localhost:8080/api/v1/instruments -H "Authorization: Bearer $TOKEN"
curl -s localhost:8080/api/v1/glossary   -H "Authorization: Bearer $TOKEN"

# 2. Models: sync is ADMIN-only (promote a user with:
#    UPDATE users SET role='admin' WHERE email='you@example.com';)
curl -s -X POST localhost:8080/api/v1/models/sync -H "Authorization: Bearer $TOKEN"
curl -s localhost:8080/api/v1/models -H "Authorization: Bearer $TOKEN"

# 3. Prediction (idempotent per model+date; strict 10/min, burst 5 -> 429)
curl -s -X POST localhost:8080/api/v1/predictions -H "Authorization: Bearer $TOKEN" \
  -d '{"ticker":"1155.KL"}'

# 4. Decision: POST an evaluation for a prediction id (returns 201, status proposed)
curl -s -X POST localhost:8080/api/v1/predictions/<prediction-id>/decisions -H "Authorization: Bearer $TOKEN"

# 5. Stock-news sentiment for one company+day (the only LLM flow; the
#    get_stock_news tool fetches that day's headlines. A cached (company,
#    date) result is returned with "cached":true and no LLM call is made.
#    Predictions are a separate API above — the frontend combines them.)
curl -s -X POST localhost:8080/api/v1/agent/stock-news -H "Authorization: Bearer $TOKEN" \
  -d '{"company":"Maybank","date":"2026-12-14"}'
```

## Docker / compose

```bash
./development/dev.sh up      # postgres:16-alpine on host :5433, waits for health
./development/dev.sh down
docker build -t putratrade . # multi-stage image, if you want to run the API in it
```

`development/compose.yaml` runs **only** Postgres 16 (`postgres:16-alpine`,
host port 5433 by default, `pg_isready` healthcheck); the API runs on the host
via `./development/dev.sh run`. The script passes the repo-root `.env` to
compose with `--env-file`, so `POSTGRES_PASSWORD`/`POSTGRES_PORT` are the same
values goose and the Go server use — there is one config file, not two.

Postgres only applies `POSTGRES_PASSWORD` the **first** time it initialises an
empty data volume. After that the volume keeps whatever password it was
created with, so changing `.env` alone will not change it: either keep the
value in sync, or wipe the volume once with
`docker compose -f development/compose.yaml down -v` (destroys local data).

The old root `docker-compose.yml` (postgres + api + ML placeholder) has been
deleted; run compose only through `development/dev.sh`.

## Limits, load notes, and known `[OPEN]` defaults

| # | Item | Default in this codebase |
|---|---|---|
| 1 | Auth identity | Email/password + JWT HS256 behind the `tokenSigner` interface |
| 3 | Decisions | Rule engine v1; decisions are `proposed` only, no-op executor — nothing executes trades |
| 4 | YTL model | Not seeded (only Maybank/ViTrox serving targets); confirm deployed model before enabling |
| 5 | News provider | `noop` default (fixture available) behind `newsProvider`; news returns empty until a real provider is wired |
| 6 | LLM provider | One OpenAI-compatible Chat Completions endpoint (`pkg/inference`); verified with `httptest` only — **not live-API tested**; `json_schema` strict-mode support varies by provider |
| — | Rate limiting | In-memory per-user token buckets (10/min burst 5 on `POST /predictions`; 30/min burst 10 on `POST /agent/stock-news`); single-instance only, resets on restart |
| — | Concurrency | `POST /predictions` concurrency is guarded by the `(model_id, as_of_date)` unique constraint + fetch-on-conflict; a formal load test is out of scope without infra |

## Layout

```
cmd/                 main package (wiring only)
proto/               shipment.proto (ML gRPC contract, verbatim)
db/migrations/       goose migrations   db/queries/  sqlc queries
internal/config/     env configuration
internal/errs/       classified errors (Kind -> HTTP status, incl. 429)
internal/api/        server, router, middleware, rate limiter, health
internal/api/putratrade/  versioned handlers + DTOs
internal/api/{request,response,failure}/  shared HTTP helpers
internal/store/      sqlc/pgx persistence (Layer 3/4 boundary)
internal/<domain>/   managers (auth, instrument, model, prediction,
                     decision, news, auditlog, stocknews, glossary)
internal/mlclient/   gRPC client to the Python ML server
pkg/inference/       Chat Completions client + tool-calling loop (all LLM
                     code except the get_stock_news tool, in stocknews)
internal/features/   Go-side feature builder for the ML server
```
