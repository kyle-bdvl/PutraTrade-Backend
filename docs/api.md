# PutraTrade API Reference

## Base URL

Default server address: `http://localhost:8080` (configured via `ADDRESS` in `internal/config/config.go`).

- Health endpoints are mounted at the root (`/`).
- All versioned REST endpoints are mounted under `/api/v1`.

---

## Authentication & Authorization

Protected endpoints require a JWT bearer token in the `Authorization` header:

```http
Authorization: Bearer <token>
```

Tokens are returned by `POST /api/v1/auth/register` and `POST /api/v1/auth/login`.
A missing or invalid token returns `401` with `{"error":{"code":"UNAUTHORIZED",...}}`. Admin-only endpoints return `403` with `{"error":{"code":"FORBIDDEN",...}}` for non-admin users.

> The auth middleware accepts the standard `Authorization: Bearer <token>` header, a doubled `Bearer Bearer <token>`, or a raw token with no scheme. Use the standard header in clients.

### Roles & Admin Account

- `users.role` is either `'user'` (default) or `'admin'` (`db/migrations/00001_create_users.sql`).
- There is **no default or seeded admin account**. `POST /api/v1/auth/register` always creates a `'user'`.
- Admin-only endpoints check `user.Role == "admin"` against PostgreSQL on every request, so promoting a user takes effect immediately without re-logging in:

```sql
UPDATE users SET role = 'admin' WHERE lower(email) = lower('your-email@example.com');
```

---

## Rate Limits

Per-user rate limits are applied inside the JWT auth group:

- `POST /api/v1/predictions`
- `POST /api/v1/agent/stock-news`

All other endpoints are not wrapped by these limiters.

Limits are in-memory per-user token buckets (single instance, reset on restart). When a bucket is empty the API returns `429 Too Many Requests` with `{"error":{"code":"RATE_LIMITED","message":"rate limit exceeded"}}` and a `Retry-After` header (seconds).

---

## Response & Error Envelopes

### Success Envelope

All successful JSON responses wrap the payload in:

```json
{
  "code": "200",
  "message": "ok",
  "data": {}
}
```

- `code` is the HTTP status as a string (`"200"` for reads/updates, `"201"` for created decisions).
- `message` is always `"ok"`.

### Error Envelope

All errors return:

```json
{
  "error": {
    "code": "NOT_FOUND",
    "message": "decision not found"
  }
}
```

Error codes are uppercase stable identifiers:

| HTTP | `error.code` |
|---|---|
| 400 | `INVALID_REQUEST` |
| 401 | `UNAUTHORIZED` |
| 403 | `FORBIDDEN` |
| 404 | `NOT_FOUND` |
| 409 | `CONFLICT` |
| 429 | `RATE_LIMITED` |
| 500 | `INTERNAL_ERROR` |
| 502 | `UPSTREAM_ERROR` |
| 503 | `UNAVAILABLE` |
| 504 | `TIMEOUT` |

---

## Common Parameter Rules

- **Ticker (`{ticker}`):** Normalized to uppercase and validated against `^[0-9A-Z]{1,8}\.KL$` (e.g., `0097.KL`, `1155.KL`).
- **ID (`{id}`):** Valid UUID.
- **Dates (`from`, `to`, `as_of_date`):** Formatted as `YYYY-MM-DD`.
- **Pagination:** List endpoints that support cursor pagination accept `limit` (default `20`) and `cursor`, and return `next_cursor` (`string | null`).

---

## Endpoints Summary

| Group | Method | Path | Auth | Rate-Limited | Purpose |
|---|---|---|---|---|---|
| Health | `GET` | `/healthz` | Public | No | Liveness check; returns `data.status = "ok"`. |
| Health | `GET` | `/readyz` | Public | No | Readiness check; pings PostgreSQL and the ML gRPC server. |
| Auth | `POST` | `/api/v1/auth/register` | Public | No | Create a new `user` account and return a JWT. |
| Auth | `POST` | `/api/v1/auth/login` | Public | No | Authenticate with email/password and return a JWT. |
| Auth | `GET` | `/api/v1/auth/me` | Bearer | No | Return the authenticated user's profile. |
| Instruments | `GET` | `/api/v1/instruments` | Bearer | No | List active stock instruments. |
| Instruments | `GET` | `/api/v1/instruments/{ticker}` | Bearer | No | Return one instrument by ticker. |
| Instruments | `GET` | `/api/v1/instruments/{ticker}/bars` | Bearer | No | Return stored OHLCV bars for a date range. |
| Instruments | `GET` | `/api/v1/instruments/{ticker}/model` | Bearer | No | Return the active ML model and ordered features for a ticker. |
| Instruments | `GET` | `/api/v1/instruments/{ticker}/predictions/latest` | Bearer | No | Return the latest prediction for a ticker. |
| Instruments | `GET` | `/api/v1/instruments/{ticker}/news` | Bearer | No | Return news articles linked to a ticker. |
| Models | `GET` | `/api/v1/models` | Bearer | No | List all registered ML models. |
| Models | `GET` | `/api/v1/models/{id}` | Bearer | No | Return one model with its ordered feature definitions. |
| Models | `POST` | `/api/v1/models/sync` | Bearer + Admin | No | Import/refresh model metadata from the ML gRPC server. |
| Models | `POST` | `/api/v1/models/{id}/activate` | Bearer + Admin | No | Promote a model to `active` (retires other active models for the same instrument/horizon). |
| Predictions | `POST` | `/api/v1/predictions` | Bearer | Yes | Run the active model for a ticker (idempotent per model + date). |
| Predictions | `GET` | `/api/v1/predictions` | Bearer | No | List predictions with cursor pagination. |
| Predictions | `GET` | `/api/v1/predictions/{id}` | Bearer | No | Return one prediction with its SHAP block. |
| Predictions | `GET` | `/api/v1/predictions/{id}/shap` | Bearer | No | Return ranked SHAP contributions for a prediction. |
| Decisions | `POST` | `/api/v1/predictions/{id}/decisions` | Bearer | No | Evaluate v1 rules against a prediction and create a `proposed` decision. |
| Decisions | `GET` | `/api/v1/decisions` | Bearer | No | List decisions with cursor pagination. |
| Decisions | `GET` | `/api/v1/decisions/{id}` | Bearer | No | Return one decision. |
| News | `GET` | `/api/v1/news/{id}` | Bearer | No | Return one news article. |
| Action Logs | `GET` | `/api/v1/action-logs` | Bearer | No | List append-only audit log entries. |
| Action Logs | `GET` | `/api/v1/action-logs/{id}` | Bearer | No | Return one audit log entry. |
| Glossary | `GET` | `/api/v1/glossary` | Bearer | No | List all educational glossary terms. |
| Glossary | `GET` | `/api/v1/glossary/{key}` | Bearer | No | Return one glossary term by key. |
| Agent | `POST` | `/api/v1/agent/stock-news` | Bearer | Yes | Return cached or LLM-analyzed news sentiment for one company and day. |

---

## 1. Health

### `GET /healthz`
Public liveness check (process is running). Returns `200 OK`:

```json
{"code":"200","message":"ok","data":{"status":"ok"}}
```

### `GET /readyz`
Public readiness check. Pings PostgreSQL and calls the ML gRPC server (`ListModels` with a 2-second timeout). Returns the same `200 OK` body as `/healthz` when both succeed; otherwise `503 UNAVAILABLE` with `database unavailable` or `ml server unavailable`.

---

## 2. Auth

### `POST /api/v1/auth/register`
Public. Creates a new user account with `role: "user"` and returns the user and JWT token (`200 OK`). Duplicate email returns `409 CONFLICT`; password must be at least 8 characters.

**Request Body:**
```json
{
  "email": "dev@example.com",
  "password": "your-password",
  "display_name": "Dev User"
}
```

**Response `data`:**
```json
{
  "user": {
    "id": "uuid",
    "email": "dev@example.com",
    "display_name": "Dev User",
    "experience_level": "beginner",
    "role": "user"
  },
  "token": "jwt-access-token"
}
```

### `POST /api/v1/auth/login`
Public. Authenticates a user and returns `{ user, token }` (`200 OK`).

**Request Body:**
```json
{
  "email": "dev@example.com",
  "password": "your-password"
}
```

### `GET /api/v1/auth/me`
Bearer required. Returns the authenticated user DTO (`200 OK`), directly in `data`:

```json
{
  "id": "uuid",
  "email": "dev@example.com",
  "display_name": "Dev User",
  "experience_level": "beginner",
  "role": "admin"
}
```

---

## 3. Instruments

### `GET /api/v1/instruments`
Bearer required. Lists active stocks (`kind: "stock"`, `is_active: true`).

**Response `data`:** `{ "items": [Instrument], "next_cursor": null }`

`Instrument` fields:
`id`, `ticker`, `name`, `kind`, `sector`, `exchange`, `profile`, `description`, `is_active`, `created_at`, `updated_at`.

### `GET /api/v1/instruments/{ticker}`
Bearer required. Returns a single instrument by ticker.

### `GET /api/v1/instruments/{ticker}/bars`
Bearer required. Returns OHLCV market bars stored for a date range.

**Query Params:**
- `from` (required, `YYYY-MM-DD`)
- `to` (required, `YYYY-MM-DD`)

**Response `data`:** `{ "items": [MarketBar], "next_cursor": null }`

`MarketBar` fields:
`instrument_id`, `trade_date`, `open`, `high`, `low`, `close`, `volume`, `source`, `adjusted`, `ingested_at`.

Missing/invalid dates return `400 INVALID_REQUEST` (e.g. `from is required`), `to < from` returns `400 INVALID_REQUEST` (`to date must not be before from date`), and an index ticker such as `^KLSE` is rejected with `403 FORBIDDEN`. A valid range with no stored bars returns `200 OK` with `"items": []`.

### `GET /api/v1/instruments/{ticker}/model`
Bearer required. Returns the newest `active` ML model for the ticker along with its ordered `features`.

> **Note:** Returns `404` with `{"error":{"code":"NOT_FOUND","message":"model not found"}}` if either the instrument does not exist or no model with `status: "active"` has been synced and activated for that ticker yet.

### `GET /api/v1/instruments/{ticker}/predictions/latest`
Bearer required. Returns the latest prediction for the ticker.

> **Note:** Returns `404 NOT_FOUND` (`prediction not found`) when no prediction exists for that ticker.

### `GET /api/v1/instruments/{ticker}/news`
Bearer required. Searches news articles linked to the ticker.

**Query Params:**
- `from` (optional, `YYYY-MM-DD`)
- `to` (optional, `YYYY-MM-DD`)
- `limit` (optional integer, default `10`)

**Response `data`:** `{ "items": [NewsArticle], "next_cursor": null }`

---

## 4. Models

### `GET /api/v1/models`
Bearer required. Lists all registered ML models.

**Response `data`:** `{ "items": [MLModel], "next_cursor": null }`

`MLModel` fields:
`id`, `name`, `version`, `instrument_id`, `horizon_days`, `classes`, `confidence_threshold`, `target_definition`, `training_info`, `evaluation_info`, `feature_schema_hash`, `status`, `registered_at`, `features`.

> In list responses (`GET /models`, `POST /models/sync`, `POST /models/{id}/activate`) each model's `features` is always `[]`. Use `GET /models/{id}` or `GET /instruments/{ticker}/model` to get ordered feature definitions.

### `GET /api/v1/models/{id}`
Bearer required. Returns a single ML model and its ordered `features` (`feature_key`, `ordinal`, `display_name`, `category`, `formula`, `glossary_key`). Unknown IDs return `404 NOT_FOUND` (`model not found`).

### `POST /api/v1/models/sync`
**Bearer + Admin required.** Takes **no request body**. Syncs available models from the ML gRPC server (`APP_ML_ADDR`, default `ml-server:50051`) into PostgreSQL. Newly inserted models are saved with `status: "staging"`; existing models keep their stored status (an already `active` model stays `active`).

**Response `data`:** `{ "items": [MLModel], "next_cursor": null }`

### `POST /api/v1/models/{id}/activate`
**Bearer + Admin required.** Takes **no request body**. Promotes a `staging` or `retired` model to `status: "active"` and retires any other active model for the same instrument and horizon. Activating an already-active model is a no-op `200 OK`. Refused with `400 INVALID_REQUEST` (`model: not available for activation`) if `training_info.available` is not `"true"`.

**Response `data`:** `MLModel` (with `features: []`)

---

## 5. Predictions

### `POST /api/v1/predictions`
**Bearer required. Rate-limited.** Generates (or returns existing, idempotent per `(model, as_of_date)`) prediction for a ticker (`200 OK`).

Prerequisites:
- The ticker must have an `active` model; otherwise `404 NOT_FOUND` (`model not found`).
- Market bars must be stored for the ticker and the `^KLSE` benchmark covering the feature window; otherwise `503 UNAVAILABLE` with `no market bars are available for <ticker>` (or `benchmark market data is not available`).

**Request Body:**
```json
{
  "ticker": "0097.KL",
  "as_of_date": "2026-12-10"
}
```
- `as_of_date` is optional (`YYYY-MM-DD`).

**Response `data`:** `Prediction`
```json
{
  "id": "uuid",
  "ticker": "0097.KL",
  "as_of_date": "2026-12-10",
  "horizon_days": 5,
  "predicted_class": "up",
  "raw_top_class": "up",
  "probabilities": {},
  "confidence_threshold_applied": 0.55,
  "model": {
    "id": "uuid",
    "name": "model-name",
    "version": "1.0.0"
  },
  "shap": {
    "class": "up",
    "base_value": 0.0,
    "contributions": [
      {
        "feature": "rsi_14",
        "display_name": "RSI (14)",
        "shap_value": 0.12,
        "feature_value": 58.4,
        "rank": 1
      }
    ]
  },
  "created_at": "2026-12-10T00:00:00Z"
}
```

### `GET /api/v1/predictions`
Bearer required. Lists predictions with cursor pagination.

**Query Params:**
- `ticker` (optional)
- `from` (optional, `YYYY-MM-DD`)
- `to` (optional, `YYYY-MM-DD`)
- `limit` (optional integer, default `20`)
- `cursor` (optional string)

**Response `data`:** `{ "items": [Prediction], "next_cursor": "string | null" }`

### `GET /api/v1/predictions/{id}`
Bearer required. Returns a single prediction.

### `GET /api/v1/predictions/{id}/shap`
Bearer required. Returns SHAP contributions for a prediction.

**Query Params:**
- `top_n` (optional integer)

**Response `data`:**
```json
{
  "prediction_id": "uuid",
  "class": "up",
  "base_value": 0.0,
  "contributions": [
    {
      "feature": "rsi_14",
      "display_name": "RSI (14)",
      "shap_value": 0.12,
      "feature_value": 58.4,
      "rank": 1
    }
  ]
}
```

---

## 6. Decisions

### `POST /api/v1/predictions/{id}/decisions`
Bearer required. Evaluates rules against the prediction and creates a proposed decision (`201 Created`). Actor is derived from the JWT; no request body is required.

**Response `data`:** `Decision`
```json
{
  "id": "uuid",
  "prediction_id": "uuid",
  "ticker": "0097.KL",
  "action": "hold",
  "status": "proposed",
  "summary": "...",
  "reason_codes": [],
  "rules_version": "v1",
  "rules_evaluated": [
    {
      "rule": "min_confidence",
      "passed": true,
      "reason_code": null,
      "detail": "..."
    }
  ],
  "created_at": "2026-12-10T00:00:00Z"
}
```

### `GET /api/v1/decisions`
Bearer required. Lists decisions with cursor pagination.

**Query Params:**
- `ticker` (optional)
- `from` (optional, `YYYY-MM-DD`)
- `to` (optional, `YYYY-MM-DD`)
- `limit` (optional integer, default `20`)
- `cursor` (optional string)

**Response `data`:** `{ "items": [Decision], "next_cursor": "string | null" }`

### `GET /api/v1/decisions/{id}`
Bearer required. Returns a single decision.

---

## 7. News

### `GET /api/v1/news/{id}`
Bearer required. Returns a single news article.

**Response `data`:**
`id`, `source`, `url`, `title`, `summary`, `published_at`, `language`, `instrument_ids`.

---

## 8. Action Logs

### `GET /api/v1/action-logs`
Bearer required. Read-only audit log list with cursor pagination.

**Query Params:**
- `entity_type` (optional)
- `entity_id` (optional UUID)
- `event_type` (optional)
- `from` (optional, `YYYY-MM-DD`)
- `to` (optional, `YYYY-MM-DD`)
- `limit` (optional integer, default `20`)
- `cursor` (optional string)

**Response `data`:** `{ "items": [ActionLog], "next_cursor": "string | null" }`

`ActionLog` fields:
`id`, `correlation_id`, `occurred_at`, `actor_type`, `actor_id`, `event_type`, `entity_type`, `entity_id`, `summary`, `input_snapshot`, `output_snapshot`.

### `GET /api/v1/action-logs/{id}`
Bearer required. Returns a single audit log entry.

---

## 9. Glossary

### `GET /api/v1/glossary`
Bearer required. Lists all glossary terms.

**Response `data`:** `{ "items": [GlossaryTerm], "next_cursor": null }`

`GlossaryTerm` fields:
`key`, `title`, `category`, `beginner_description`, `how_to_read`, `created_at`, `updated_at`.

### `GET /api/v1/glossary/{key}`
Bearer required. Returns a single glossary term by key.

---

## 10. Agent (stock news)

The agent has exactly one job: given a company (name/ticker label as passed
by the frontend) and a calendar day in Malaysia time, return that day's news
headlines with sentiment. The LLM's only tool is `get_stock_news`; it does
not call predictions or any other API — the frontend calls those itself.

`POST /api/v1/agent/stock-news` requires a Bearer token and is
**rate-limited**. Strict JSON decoding (`DisallowUnknownFields`) rejects
unknown fields and trailing values with `400 INVALID_REQUEST`
(`request body must be valid JSON` / `request body must be a single JSON object`).

### `POST /api/v1/agent/stock-news`

Returns the sentiment analysis for one company+date (`200 OK`). Results are
cached per (company, date): a cache hit returns `"cached": true` and makes
**no LLM call**; only a cache miss runs the tool loop (then caches).

**Request Body:**

```json
{
  "company": "Maybank",
  "date": "2026-12-14"
}
```

- `company` (required, or send it as `ticker`): company name as commonly
  reported, e.g. `"Maybank"`, `"Tenaga Nasional"`, `"CIMB"`.
- `date` (required): calendar day `YYYY-MM-DD`, Malaysia time (UTC+8).

**Response `data`:**

```json
{
  "company": "Maybank",
  "date": "2026-12-14",
  "headlines": [
    {
      "title": "...",
      "source": "...",
      "url": "...",
      "sentiment": "positive"
    }
  ],
  "overall_sentiment": "positive",
  "summary": "...",
  "cached": false
}
```

- At most 15 headlines, only ones the `get_stock_news` tool returned.
- No headlines that day: `"headlines": []`, `"overall_sentiment": "neutral"`,
  and a summary saying none were found.
- `503 UNAVAILABLE` (`news analysis unavailable`) on a cache miss when no
  inference endpoint is configured or the provider call fails; cached results
  still return `200 OK`. A provider deadline returns `504 TIMEOUT`
  (`news analysis timed out`).
- Current response shape does **not** include a `disclaimer` field (the
  constant is commented out in `internal/api/putratrade/stock_news.go`).

---

## Quick Postman Setup

1. Create collection/environment variables:
   - `address`: `http://localhost:8080`
   - `token`: *(leave blank initially)*
2. Set Collection **Authorization** to **Bearer Token** with value `{{token}}`. Leave individual requests as **Inherit auth from parent**.
3. Call `POST {{address}}/api/v1/auth/register` (or `/login`) and add this Post-response script to auto-save the token:
   ```javascript
   const res = pm.response.json();
   if (res.data && res.data.token) {
     pm.collectionVariables.set("token", res.data.token);
   }
   ```
   *(Verified: the token is at `res.data.token`; the standard success envelope wraps payloads in `data`.)*
4. Recommended first-time flow:
   1. `GET {{address}}/healthz` and `GET {{address}}/readyz`
   2. `POST {{address}}/api/v1/auth/register` → promote user to `'admin'` in Postgres if you need model sync/activation
   3. `POST {{address}}/api/v1/models/sync` (admin, empty body)
   4. `POST {{address}}/api/v1/models/{id}/activate` (admin, empty body)
   5. `GET {{address}}/api/v1/instruments/{ticker}/model`
   6. `GET {{address}}/api/v1/instruments/{ticker}/bars?from=YYYY-MM-DD&to=YYYY-MM-DD` (requires stored bars)
   7. `POST {{address}}/api/v1/predictions` → `POST {{address}}/api/v1/predictions/{id}/decisions`

---

## Verification Run — 2026-12-15

Tested against the local server at `http://localhost:8080` using a Bearer JWT
for `dev@dev.com` (`role: admin`) and a throwaway non-admin test account
`api-docs-test-20261215@example.com`. JWTs are intentionally omitted from this
document.

State changes made during this run:
- Created non-admin test user `api-docs-test-20261215@example.com`.
- Ran `POST /api/v1/models/sync` (no model statuses changed).
- Ran `POST /api/v1/models/c9d3ebd5-5067-4ba8-b3e4-59784ae131d9/activate`,
  promoting the `0097.KL` ViTrox model from `staging` to `active`.

| Endpoint | Status | Observed response (abridged) |
|---|---|---|
| `GET /healthz` | 200 | `{"code":"200","message":"ok","data":{"status":"ok"}}` |
| `GET /readyz` | 200 | `{"code":"200","message":"ok","data":{"status":"ok"}}` |
| `POST /api/v1/auth/register` | 200 | User `f3dc5e7b-4c1a-476b-9877-dcdeef25a6c5`, `api-docs-test-20261215@example.com`, role `user`; JWT returned |
| `POST /api/v1/auth/login` | 200 | Same user and a JWT |
| `GET /api/v1/auth/me` | 200 | Admin: `807e2432-fa47-422b-a1fa-56f998b092f9`, `dev@dev.com`, `Admin`, role `admin`. Non-admin token returned its own `user` profile. |
| `GET /api/v1/instruments` | 200 | 2 items: `0097.KL` (ViTrox) and `1155.KL` (Maybank), `next_cursor: null` |
| `GET /api/v1/instruments/1155.KL` | 200 | Maybank instrument object |
| `GET /api/v1/instruments/1155.KL/bars?from=2026-01-01&to=2026-01-10` | 200 | `{"items":[],"next_cursor":null}` (no bars stored). Missing `from` returned `400 INVALID_REQUEST` `from is required`. |
| `GET /api/v1/instruments/1155.KL/model` | 200 | Active Maybank XGBoost `73967fcb-2412-4c00-b0a8-7bd4041b4247` with 12 ordered features |
| `GET /api/v1/instruments/0097.KL/model` | 404 then 200 | Before activation: `{"error":{"code":"NOT_FOUND","message":"model not found"}}`. After activation: active ViTrox model `c9d3ebd5-5067-4ba8-b3e4-59784ae131d9` with 12 features. |
| `GET /api/v1/instruments/1155.KL/predictions/latest` | 404 | `{"error":{"code":"NOT_FOUND","message":"prediction not found"}}` |
| `GET /api/v1/instruments/1155.KL/news` | 200 | 2 fixture articles (Maybank dividend, Bursa market update), `next_cursor: null` |
| `GET /api/v1/models` | 200 | 2 models (Maybank `active`, ViTrox then `staging`); `features: []` in list |
| `GET /api/v1/models/73967fcb-2412-4c00-b0a8-7bd4041b4247` | 200 | Model detail with 12 ordered features |
| `POST /api/v1/models/sync` | 200 | 2 models returned (`0097.KL` first, then `1155.KL`); existing active status preserved |
| `POST /api/v1/models/73967fcb-2412-4c00-b0a8-7bd4041b4247/activate` | 200 | Already-active model returned unchanged (idempotent) |
| `POST /api/v1/models/c9d3ebd5-5067-4ba8-b3e4-59784ae131d9/activate` | 200 | Model returned with `status: "active"` (promoted from `staging`) |
| `POST /api/v1/predictions` (`{"ticker":"1155.KL","as_of_date":"2026-12-10"}`) | 503 | `{"error":{"code":"UNAVAILABLE","message":"no market bars are available for 1155.KL"}}` |
| `POST /api/v1/predictions` (`{"ticker":"0097.KL"}`, tested before activation) | 404 | `{"error":{"code":"NOT_FOUND","message":"model not found"}}` |
| `POST /api/v1/predictions` (`{"ticker":"0097.KL","as_of_date":"2026-12-10"}`, after activation) | 503 | `{"error":{"code":"UNAVAILABLE","message":"no market bars are available for 0097.KL"}}` |
| `GET /api/v1/predictions` | 200 | `{"items":[],"next_cursor":null}` |
| `GET /api/v1/predictions/{nonexistent-id}` | 404 | `{"error":{"code":"NOT_FOUND","message":"prediction not found"}}` |
| `GET /api/v1/predictions/{nonexistent-id}/shap` | 404 | `{"error":{"code":"NOT_FOUND","message":"prediction not found"}}` |
| `POST /api/v1/predictions/{nonexistent-id}/decisions` | 404 | `{"error":{"code":"NOT_FOUND","message":"decision not found"}}` |
| `GET /api/v1/decisions` | 200 | `{"items":[],"next_cursor":null}` |
| `GET /api/v1/decisions/{nonexistent-id}` | 404 | `{"error":{"code":"NOT_FOUND","message":"decision not found"}}` |
| `GET /api/v1/news/8d54ee3a-5e4c-434a-b831-6ea375ec6b3f` | 200 | Bernama article “Banking Stocks Lift Bursa Malaysia Ahead Of BNM's Mar 2026 OPR Decision” with instrument IDs for `0097.KL` and `1155.KL` |
| `GET /api/v1/action-logs` | 200 | 20 items (default page size) and a non-null `next_cursor` |
| `GET /api/v1/action-logs/6f916686-ec57-4ca3-91aa-4878af63abdb` | 200 | `model.synced` audit entry for the Maybank model |
| `GET /api/v1/glossary` | 200 | 12 glossary terms, `next_cursor: null` |
| `GET /api/v1/glossary/rsi` | 200 | RSI glossary term |
| `POST /api/v1/agent/stock-news` (`{"company":"Maybank","date":"2026-12-14"}`) | 503 | `{"error":{"code":"UNAVAILABLE","message":"news analysis unavailable"}}` (no cached result; inference provider call failed) |

Additional negative checks:

| Request | Status | Observed response |
|---|---|---|
| `GET /api/v1/instruments` (no `Authorization` header) | 401 | `{"error":{"code":"UNAUTHORIZED","message":"missing bearer token"}}` |
| `POST /api/v1/models/sync` with non-admin JWT | 403 | `{"error":{"code":"FORBIDDEN","message":"admin role required"}}` |
| `GET /api/v1/instruments/INVALID` | 400 | `{"error":{"code":"INVALID_REQUEST","message":"ticker must match ^[0-9A-Z]{1,8}\\.KL$"}}` |
| `POST /api/v1/agent/stock-news` with unknown field `prompt` | 400 | `{"error":{"code":"INVALID_REQUEST","message":"request body must be valid JSON"}}` |

**Unreachable success paths in this run:** the local database has no rows in
`market_bars`, so `POST /api/v1/predictions` cannot reach the ML server and
prediction/decision success flows (`201 Created` decision) could not be
created. Ingest market bars for the ticker and the `^KLSE` benchmark, then
retry `POST /api/v1/predictions` and `POST /api/v1/predictions/{id}/decisions`.
Likewise `POST /api/v1/agent/stock-news` returned `503 UNAVAILABLE` because no
cached `(company, date)` result existed and the configured inference endpoint
call failed.
