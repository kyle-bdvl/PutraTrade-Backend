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
- All `/api/v1/agent/*` endpoints

All other endpoints are not wrapped by these limiters.

---

## Response & Error Envelopes

### Success Envelope

All successful JSON responses wrap the payload in:

```json
{
  "code": "ok",
  "message": "ok",
  "data": {}
}
```

### Error Envelope

All errors return:

```json
{
  "error": {
    "code": "not_found",
    "message": "not_found"
  }
}
```

---

## Common Parameter Rules

- **Ticker (`{ticker}`):** Normalized to uppercase and validated against `^[0-9A-Z]{1,8}\.KL$` (e.g., `0097.KL`, `1155.KL`).
- **ID (`{id}`):** Valid UUID.
- **Dates (`from`, `to`, `as_of_date`):** Formatted as `YYYY-MM-DD`.
- **Pagination:** List endpoints that support cursor pagination accept `limit` (default `20`) and `cursor`, and return `next_cursor` (`string | null`).

---

## Endpoints Summary

| Group | Method | Path | Auth | Rate-Limited |
|---|---|---|---|---|
| Health | `GET` | `/healthz` | Public | No |
| Health | `GET` | `/readyz` | Public | No |
| Auth | `POST` | `/api/v1/auth/register` | Public | No |
| Auth | `POST` | `/api/v1/auth/login` | Public | No |
| Auth | `GET` | `/api/v1/auth/me` | Bearer | No |
| Instruments | `GET` | `/api/v1/instruments` | Bearer | No |
| Instruments | `GET` | `/api/v1/instruments/{ticker}` | Bearer | No |
| Instruments | `GET` | `/api/v1/instruments/{ticker}/bars` | Bearer | No |
| Instruments | `GET` | `/api/v1/instruments/{ticker}/model` | Bearer | No |
| Instruments | `GET` | `/api/v1/instruments/{ticker}/predictions/latest` | Bearer | No |
| Instruments | `GET` | `/api/v1/instruments/{ticker}/news` | Bearer | No |
| Models | `GET` | `/api/v1/models` | Bearer | No |
| Models | `GET` | `/api/v1/models/{id}` | Bearer | No |
| Models | `POST` | `/api/v1/models/sync` | Bearer + Admin | No |
| Models | `POST` | `/api/v1/models/{id}/activate` | Bearer + Admin | No |
| Predictions | `POST` | `/api/v1/predictions` | Bearer | Yes |
| Predictions | `GET` | `/api/v1/predictions` | Bearer | No |
| Predictions | `GET` | `/api/v1/predictions/{id}` | Bearer | No |
| Predictions | `GET` | `/api/v1/predictions/{id}/shap` | Bearer | No |
| Decisions | `POST` | `/api/v1/predictions/{id}/decisions` | Bearer | No |
| Decisions | `GET` | `/api/v1/decisions` | Bearer | No |
| Decisions | `GET` | `/api/v1/decisions/{id}` | Bearer | No |
| News | `GET` | `/api/v1/news/{id}` | Bearer | No |
| Action Logs | `GET` | `/api/v1/action-logs` | Bearer | No |
| Action Logs | `GET` | `/api/v1/action-logs/{id}` | Bearer | No |
| Glossary | `GET` | `/api/v1/glossary` | Bearer | No |
| Glossary | `GET` | `/api/v1/glossary/{key}` | Bearer | No |
| Agent | `POST` | `/api/v1/agent/sessions` | Bearer | Yes |
| Agent | `GET` | `/api/v1/agent/sessions` | Bearer | Yes |
| Agent | `GET` | `/api/v1/agent/sessions/{id}` | Bearer | Yes |
| Agent | `DELETE` | `/api/v1/agent/sessions/{id}` | Bearer | Yes |
| Agent | `GET` | `/api/v1/agent/sessions/{id}/messages` | Bearer | Yes |
| Agent | `POST` | `/api/v1/agent/sessions/{id}/messages` | Bearer | Yes |
| Agent | `POST` | `/api/v1/agent/explanations` | Bearer | Yes |
| Agent | `GET` | `/api/v1/agent/explanations/{id}` | Bearer | Yes |

---

## 1. Health

### `GET /healthz`
Public liveness check.

### `GET /readyz`
Public readiness check.

---

## 2. Auth

### `POST /api/v1/auth/register`
Public. Creates a new user account with `role: "user"` and returns the user and JWT token (`200 OK`).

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
Bearer required. Returns the authenticated user DTO (`200 OK`).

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
Bearer required. Returns OHLCV market bars for a date range.

**Query Params:**
- `from` (required, `YYYY-MM-DD`)
- `to` (required, `YYYY-MM-DD`)

**Response `data`:** `{ "items": [MarketBar], "next_cursor": null }`

`MarketBar` fields:
`instrument_id`, `trade_date`, `open`, `high`, `low`, `close`, `volume`, `source`, `adjusted`, `ingested_at`.

### `GET /api/v1/instruments/{ticker}/model`
Bearer required. Returns the newest `active` ML model for the ticker along with its ordered `features`.

> **Note:** Returns `404 not_found` if either the instrument does not exist or no model with `status: "active"` has been synced and activated for that ticker yet.

### `GET /api/v1/instruments/{ticker}/predictions/latest`
Bearer required. Returns the latest prediction for the ticker.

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

### `GET /api/v1/models/{id}`
Bearer required. Returns a single ML model and its ordered `features` (`feature_key`, `ordinal`, `display_name`, `category`, `formula`, `glossary_key`).

### `POST /api/v1/models/sync`
**Bearer + Admin required.** Takes **no request body**. Syncs available models from the ML gRPC server (`APP_ML_ADDR`, default `ml-server:50051`) into PostgreSQL. Newly synced models are always saved with `status: "staging"`.

**Response `data`:** `{ "items": [MLModel], "next_cursor": null }`

### `POST /api/v1/models/{id}/activate`
**Bearer + Admin required.** Takes **no request body**. Promotes a `staging` or `retired` model to `status: "active"`. Refused if `training_info.available` is not `"true"`.

**Response `data`:** `MLModel`

---

## 5. Predictions

### `POST /api/v1/predictions`
**Bearer required. Rate-limited.** Generates (or returns existing, idempotent per `(model, as_of_date)`) prediction for a ticker (`200 OK`).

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

## 10. Agent

All `/api/v1/agent/*` endpoints require a Bearer token and are **rate-limited**.
All `POST` endpoints under `/api/v1/agent/*` use strict JSON decoding (`DisallowUnknownFields`) — extra/unknown fields are rejected. Responses include an educational `disclaimer` string.

### `POST /api/v1/agent/sessions`
Creates a chat session (`201 Created`).

**Request Body:**
```json
{
  "title": "0097.KL Analysis",
  "ticker": "0097.KL"
}
```
- `ticker` is optional (`null` or omitted).

**Response `data`:** `ChatSession` (`id`, `user_id`, `title`, `instrument_id`, `created_at`, `updated_at`).

### `GET /api/v1/agent/sessions`
Lists the current user's chat sessions (`200 OK`).

**Query Params:**
- `limit` (optional integer, default `20`)

**Response `data`:** `{ "items": [ChatSession], "disclaimer": "..." }`

### `GET /api/v1/agent/sessions/{id}`
Returns a single chat session (`200 OK`).

### `DELETE /api/v1/agent/sessions/{id}`
Deletes a chat session (`200 OK`).

**Response `data`:** `{ "id": "uuid", "deleted": true, "disclaimer": "..." }`

### `GET /api/v1/agent/sessions/{id}/messages`
Lists messages in a chat session (`200 OK`).

**Response `data`:** `{ "items": [{ "id", "role", "content", "created_at" }], "disclaimer": "..." }`

### `POST /api/v1/agent/sessions/{id}/messages`
Sends a user message to the agent and returns the assistant reply with evidence and tool call metadata (`201 Created`).

**Request Body:**
```json
{
  "content": "Explain the latest prediction for 0097.KL"
}
```

**Response `data`:**
```json
{
  "message": {
    "id": "uuid",
    "role": "assistant",
    "content": "...",
    "created_at": "2026-12-10T00:00:00Z"
  },
  "evidence": [
    {
      "kind": "...",
      "type": "...",
      "id": "...",
      "as_of": "2026-12-10T00:00:00Z"
    }
  ],
  "tool_calls": [
    {
      "name": "...",
      "status": "..."
    }
  ],
  "disclaimer": "..."
}
```

### `POST /api/v1/agent/explanations`
Generates and stores an explanation for a prediction and/or decision (`201 Created`).

**Request Body:**
```json
{
  "prediction_id": "uuid",
  "decision_id": null
}
```

**Response `data`:** `Explanation` (`id`, `prediction_id`, `decision_id`, `body`, `evidence`, `llm_provider`, `llm_model`, `prompt_version`, `created_at`, `disclaimer`).

### `GET /api/v1/agent/explanations/{id}`
Returns a stored explanation (`200 OK`).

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
   *(Note: Check whether your response nests `token` at `res.data.token` — standard envelope wraps payloads in `data`.)*
4. Recommended first-time flow:
   1. `GET {{address}}/healthz` and `GET {{address}}/readyz`
   2. `POST {{address}}/api/v1/auth/register` → promote user to `'admin'` in Postgres if you need model sync/activation
   3. `POST {{address}}/api/v1/models/sync` (admin, empty body)
   4. `POST {{address}}/api/v1/models/{id}/activate` (admin, empty body)
   5. `GET {{address}}/api/v1/instruments/{ticker}/model`
   6. `POST {{address}}/api/v1/predictions` → `POST {{address}}/api/v1/predictions/{id}/decisions`
