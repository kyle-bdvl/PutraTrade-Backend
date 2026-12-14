# PutraTrade API — Success Responses

What every endpoint returns on success. Shapes are taken from the handler DTOs in
`internal/api/putratrade/` and verified live against a running server on 2026-12-14
(re-verified the same day with an admin token: models sync/activate and the active-model
endpoint were captured for real, and the Maybank model was activated in the process).
Endpoints still marked ⚠️ *shape only* could not be captured live — prediction success
chain (no market bars in DB), agent message-send/explanations (LLM provider unavailable),
and news-by-id (empty news table) — so their examples are built from the DTO definitions
and handler tests, with the live error noted.

## Envelope conventions

Every success response uses the same envelope. `code` is the HTTP status code as a
string (`"200"` for reads, `"201"` for creates), `message` is always `"ok"`:

```json
{
  "code": "200",
  "message": "ok",
  "data": { }
}
```

Every error response uses `{ "error": { "code": "...", "message": "..." } }` with no
`data`. Error codes: `INVALID_REQUEST` (400), `UNAUTHORIZED` (401), `FORBIDDEN` (403),
`NOT_FOUND` (404), `CONFLICT` (409), `RATE_LIMITED` (429), `UPSTREAM_ERROR` (502),
`UNAVAILABLE` (503), `TIMEOUT` (504), `INTERNAL_ERROR` (500).

All `/api/v1` routes except `POST /auth/register` and `POST /auth/login` require
`Authorization: Bearer <token>`. Every response carries an `X-Correlation-ID` header;
failed requests are logged once with that ID plus `route`, `error_code`, `error_source`.

List endpoints return `data.items` (array, possibly empty) and `data.next_cursor`
(string or `null` when there is no next page).

---

## Health

### `GET /healthz` — 200, no auth

```json
{ "code": "200", "message": "ok", "data": { "status": "ok" } }
```

### `GET /readyz` — 200, no auth

Same body as `/healthz`. Returns 503 `UNAVAILABLE` if the database ping fails
(`"database unavailable"`) or the ML server list call fails (`"ml server unavailable"`).

---

## Auth

### `POST /api/v1/auth/register` — 200, no auth

Request: `{"email": "...", "password": "...", "display_name": "..."}`

```json
{
  "code": "200",
  "message": "ok",
  "data": {
    "user": {
      "id": "11111111-1111-1111-1111-111111111111",
      "email": "you@example.com",
      "display_name": "Your Name",
      "experience_level": "beginner",
      "role": "user"
    },
    "token": "<JWT access token>"
  }
}
```

### `POST /api/v1/auth/login` — 200, no auth

Request: `{"email": "...", "password": "..."}` — response is identical in shape to
register (`data.user` + `data.token`).

### `GET /api/v1/auth/me` — 200, auth required

```json
{
  "code": "200",
  "message": "ok",
  "data": {
    "id": "807e2432-fa47-422b-a1fa-56f998b092f9",
    "email": "dev@dev.com",
    "display_name": "Admin",
    "experience_level": "beginner",
    "role": "admin"
  }
}
```

---

## Instruments

### `GET /api/v1/instruments` — 200, auth required

```json
{
  "code": "200",
  "message": "ok",
  "data": {
    "items": [
      {
        "id": "bd2fce5b-90b7-465d-bab3-428b01636139",
        "ticker": "0097.KL",
        "name": "ViTrox Semiconductor Berhad",
        "kind": "stock",
        "sector": "Semiconductor Equipment",
        "exchange": "XKLS",
        "profile": "cyclical",
        "description": "ViTrox Semiconductor Berhad - semiconductor equipment maker known for cyclical demand.",
        "is_active": true,
        "created_at": "2026-12-10T14:23:45.467307+08:00",
        "updated_at": "2026-12-10T14:23:45.467307+08:00"
      },
      {
        "id": "da3e2897-fabd-4b41-8bff-ba00968aee7b",
        "ticker": "1155.KL",
        "name": "Maybank Investment Bank Berhad",
        "kind": "stock",
        "sector": "Banking",
        "exchange": "XKLS",
        "profile": "dividend",
        "description": "Maybank Investment Bank Berhad - banking sector blue chip known for dividend yield.",
        "is_active": true,
        "created_at": "2026-12-10T14:23:45.467307+08:00",
        "updated_at": "2026-12-10T14:23:45.467307+08:00"
      }
    ],
    "next_cursor": null
  }
}
```

Lists active stocks only (`kind=stock`, `is_active=true`).

### `GET /api/v1/instruments/{ticker}` — 200, auth required

Same object as one list item (the instrument object above, without the list wrapper).

Ticker must match `^[0-9A-Z]{1,8}\.KL$` (e.g. `1155.KL`, `0097.KL`); `^KLSE` and
non-`.KL` suffixes like `.KS` return 400.

### `GET /api/v1/instruments/{ticker}/bars?from=YYYY-MM-DD&to=YYYY-MM-DD` — 200, auth required

```json
{
  "code": "200",
  "message": "ok",
  "data": {
    "items": [
      {
        "instrument_id": "da3e2897-0000-0000-0000-000000000000",
        "trade_date": "2026-12-12T00:00:00Z",
        "open": 9.85,
        "high": 9.92,
        "low": 9.81,
        "close": 9.9,
        "volume": 1234567,
        "source": "yahoo",
        "adjusted": false,
        "ingested_at": "2026-12-13T15:35:10Z"
      }
    ],
    "next_cursor": null
  }
}
```

(`volume` may be `null`. Empty array when no bars exist in the range — live capture
returned `[]` for both seeded tickers over 2020-01-01 → 2026-12-14; the example above
is illustrative.)

---

## Models

Model object fields: `id`, `name`, `version`, `instrument_id`, `horizon_days`,
`classes` (string array), `confidence_threshold` (number|null),
`target_definition` (object), `training_info` (object of strings),
`evaluation_info` (object), `feature_schema_hash`, `status`
(`staging`/`active`/…), `registered_at`, `features` (array; empty in list
responses, populated in detail responses).

Each feature: `feature_key`, `ordinal`, `display_name`, `category`, `formula`,
`glossary_key` (string|null).

### `GET /api/v1/models` — 200, auth required

```json
{
  "code": "200",
  "message": "ok",
  "data": {
    "items": [
      {
        "id": "73967fcb-2412-4c00-b0a8-7bd4041b4247",
        "name": "XGBoost",
        "version": "maybank_xgboost_multiclassifier_baseline12_v1",
        "instrument_id": "da3e2897-fabd-4b41-8bff-ba00968aee7b",
        "horizon_days": 5,
        "classes": ["STILL", "UP", "DOWN"],
        "confidence_threshold": null,
        "target_definition": {},
        "training_info": {
          "available": "true",
          "model_type": "xgboost.XGBClassifier",
          "prediction_policy": "directional_confidence_threshold",
          "training_data_cutoff": "2026-11-20",
          "training_timestamp": "2026-11-30T09:09:17.769909+00:00"
        },
        "evaluation_info": {},
        "feature_schema_hash": "744a39632ebf5f900018b85935b21a98a1eed964df2738145dec06837d6c8e2a",
        "status": "active",
        "registered_at": "2026-12-13T15:39:21.809976+08:00",
        "features": []
      },
      {
        "id": "c9d3ebd5-5067-4ba8-b3e4-59784ae131d9",
        "name": "XGBoost",
        "version": "vitrox_xgboost_multiclassifier_baseline12_v1",
        "instrument_id": "bd2fce5b-90b7-465d-bab3-428b01636139",
        "horizon_days": 5,
        "classes": ["STILL", "UP", "DOWN"],
        "confidence_threshold": null,
        "target_definition": {},
        "training_info": {
          "available": "true",
          "model_type": "xgboost.XGBClassifier",
          "prediction_policy": "argmax",
          "training_data_cutoff": "2026-11-20",
          "training_timestamp": "2026-11-30T09:09:18.493789+00:00"
        },
        "evaluation_info": {},
        "feature_schema_hash": "db98315141c812bfb929a86737276d7a95929c4e3c81209ecf009bf752f993ad",
        "status": "staging",
        "registered_at": "2026-12-13T15:39:21.710985+08:00",
        "features": []
      }
    ],
    "next_cursor": null
  }
}
```

### `GET /api/v1/models/{id}` — 200, auth required

Single model object, with `features` populated (one entry per model feature,
in ordinal order, including `formula` and `glossary_key`). Real capture
(12 features; first two shown, remaining keys:
`price_to_sma20, sma20_to_sma50, adx_14, ret_std_10, volume_sma_ratio,
klci_price_to_sma20, klci_macd_diff, klci_ret_std_10, maybank_vs_klci_ret_5d,
maybank_vs_klci_rsi_diff`):

```json
{
  "code": "200",
  "message": "ok",
  "data": {
    "id": "73967fcb-2412-4c00-b0a8-7bd4041b4247",
    "name": "XGBoost",
    "version": "maybank_xgboost_multiclassifier_baseline12_v1",
    "instrument_id": "da3e2897-fabd-4b41-8bff-ba00968aee7b",
    "horizon_days": 5,
    "classes": ["STILL", "UP", "DOWN"],
    "confidence_threshold": null,
    "target_definition": {},
    "training_info": {
      "available": "true",
      "model_type": "xgboost.XGBClassifier",
      "prediction_policy": "directional_confidence_threshold",
      "training_data_cutoff": "2026-11-20",
      "training_timestamp": "2026-11-30T09:09:17.769909+00:00"
    },
    "evaluation_info": {},
    "feature_schema_hash": "744a39632ebf5f900018b85935b21a98a1eed964df2738145dec06837d6c8e2a",
    "status": "active",
    "registered_at": "2026-12-13T15:39:21.809976+08:00",
    "features": [
      { "feature_key": "rsi_14", "ordinal": 1, "display_name": "RSI (14)", "category": "momentum", "formula": "Wilder's Relative Strength Index over 14 periods", "glossary_key": "rsi" },
      { "feature_key": "macd_diff", "ordinal": 2, "display_name": "macd_diff", "category": "unknown", "formula": "", "glossary_key": null }
    ]
  }
}
```

### `GET /api/v1/instruments/{ticker}/model` — 200, auth required

The **active** model for that ticker — same detail shape as `GET /models/{id}`
(including all 12 `features`). Verified live for `1155.KL` after activation
(`status: "active"`); `0097.KL` still returns 404 `NOT_FOUND` / `model not found`
because its model is `staging`.

### `POST /api/v1/models/sync` — 200, **admin only**

Returns the model list envelope (`data.items` = models synced from the ML server,
each with `"features": []`). Verified live with an admin token: both seeded models
returned (`vitrox_…` and `maybank_…`, `staging` at capture, before activation).
Non-admin users get 403 `FORBIDDEN`.

### `POST /api/v1/models/{id}/activate` — 200, **admin only**

Returns the single activated model object (`status` becomes `active`,
`"features": []`). Verified live: activating the Maybank model returned it with
`"status": "active"`. Non-admin users get 403 `FORBIDDEN`.

---

## Predictions

Prediction object fields: `id`, `ticker`, `as_of_date` (`YYYY-MM-DD`),
`horizon_days`, `predicted_class`, `raw_top_class` (string|null),
`probabilities` (map class → number), `confidence_threshold_applied`
(number|null), `model` (`{id, name, version}`), `shap`
(`{class, base_value, contributions[]}` where each contribution is
`{feature, display_name, shap_value, feature_value, rank}`), `created_at`.

### `POST /api/v1/predictions` — 200, auth required ⚠️

Request: `{"ticker": "1155.KL", "as_of_date": "2026-12-12"}` (`as_of_date` optional).
Returns the prediction object above. Idempotent per (model, as_of_date) — repeating
a request returns the existing prediction with 200. ⚠️ *Shape only:* after activating
the Maybank model, the live attempt advanced past the model check but returned
503 `UNAVAILABLE` / `"no market bars are available for 1155.KL"` — the bars tables are
empty for both tickers (2020–2026) and there is no ingest HTTP endpoint, so a success
capture needs bars seeded/ingested first. (Before activation it returned 404
`model not found`.)

### `GET /api/v1/predictions?ticker&from&to&limit&cursor` — 200, auth required

```json
{ "code": "200", "message": "ok", "data": { "items": [ /* prediction objects */ ], "next_cursor": null } }
```

### `GET /api/v1/predictions/{id}` — 200, auth required ⚠️

Single prediction object (same shape as POST response).

### `GET /api/v1/predictions/{id}/shap?top_n=5` — 200, auth required ⚠️

```json
{
  "code": "200",
  "message": "ok",
  "data": {
    "prediction_id": "22222222-2222-2222-2222-222222222222",
    "class": "UP",
    "base_value": 0.31,
    "contributions": [
      { "feature": "rsi_14", "display_name": "RSI (14)", "shap_value": 0.08, "feature_value": 62.4, "rank": 1 }
    ]
  }
}
```

### `GET /api/v1/instruments/{ticker}/predictions/latest` — 200, auth required ⚠️

Single (most recent) prediction object for the ticker.

---

## Decisions

Decision object fields: `id`, `prediction_id`, `ticker`, `action`, `status`
(`proposed` for newly evaluated decisions), `summary`, `reason_codes` (string
array), `rules_version`, `rules_evaluated` (array of
`{rule, passed, reason_code?, detail}`), `created_at`.

### `POST /api/v1/predictions/{id}/decisions` — **201**, auth required ⚠️

No request body. Evaluates the rule engine against that prediction and returns
the created decision object. ⚠️ *Shape only:* blocked live because no prediction
could be created (market bars empty — see POST /predictions).

```json
{
  "code": "201",
  "message": "ok",
  "data": {
    "id": "33333333-3333-3333-3333-333333333333",
    "prediction_id": "22222222-2222-2222-2222-222222222222",
    "ticker": "1155.KL",
    "action": "hold",
    "status": "proposed",
    "summary": "Confidence below threshold; no action proposed.",
    "reason_codes": ["LOW_CONFIDENCE"],
    "rules_version": "v1",
    "rules_evaluated": [
      { "rule": "prediction_age", "passed": true, "detail": "prediction is within max age" },
      { "rule": "confidence", "passed": false, "reason_code": "LOW_CONFIDENCE", "detail": "top probability below threshold" }
    ],
    "created_at": "2026-12-14T08:00:00Z"
  }
}
```

### `GET /api/v1/decisions?ticker&from&to&limit&cursor` — 200, auth required

```json
{ "code": "200", "message": "ok", "data": { "items": [ /* decision objects */ ], "next_cursor": null } }
```

### `GET /api/v1/decisions/{id}` — 200, auth required ⚠️

Single decision object (same shape as the POST response).

---

## News

News article object fields: `id`, `source`, `url`, `title`, `summary`
(string|null), `published_at`, `language` (string|null), `instrument_ids`
(array of UUIDs). News objects never contain prediction/SHAP fields.

### `GET /api/v1/instruments/{ticker}/news?from&to&limit` — 200, auth required

```json
{
  "code": "200",
  "message": "ok",
  "data": {
    "items": [
      {
        "id": "44444444-4444-4444-4444-444444444444",
        "source": "The Edge Malaysia",
        "url": "https://theedgemalaysia.com/node/794135",
        "title": "Maybank (1155.KL) grows 4Q net profit by 5.7%, declares 33 sen dividend",
        "summary": "Malayan Banking Bhd (1155.KL) reported a 5.7% increase…",
        "published_at": "2026-12-11T12:00:00Z",
        "language": "en",
        "instrument_ids": ["da3e2897-0000-0000-0000-000000000000"]
      }
    ],
    "next_cursor": null
  }
}
```

Live capture (admin token, 2026-12-14) returned exactly
`{"code":"200","message":"ok","data":{"items":[],"next_cursor":null}}` for
`1155.KL` — no cached articles and the default provider is noop, so the article
above is an illustrative shape. `next_cursor` is always `null` for news.

### `GET /api/v1/news/{id}` — 200, auth required ⚠️

Single news article object (same shape as above). ⚠️ *Shape only:* no articles
existed live to fetch by id.

---

## Action logs

Action-log object fields: `id`, `correlation_id`, `occurred_at`, `actor_type`
(`system`/`user`/`agent`), `actor_id` (UUID|null), `event_type`, `entity_type`,
`entity_id` (UUID|null), `summary`, `input_snapshot` (object), `output_snapshot` (object).

### `GET /api/v1/action-logs?entity_type&entity_id&event_type&from&to&limit&cursor` — 200, auth required

```json
{
  "code": "200",
  "message": "ok",
  "data": {
    "items": [
      {
        "id": "4da754da-03ea-44bb-bdc3-356c3e56e25c",
        "correlation_id": "c9fc3faa-044c-4da7-b8f6-6939743ae367",
        "occurred_at": "2026-12-14T16:01:50.07602+08:00",
        "actor_type": "system",
        "actor_id": null,
        "event_type": "model.activated",
        "entity_type": "ml_model",
        "entity_id": "73967fcb-2412-4c00-b0a8-7bd4041b4247",
        "summary": "activated model XGBoost version maybank_xgboost_multiclassifier_baseline12_v1",
        "input_snapshot": { "model_id": "73967fcb-2412-4c00-b0a8-7bd4041b4247", "previous_status": "staging" },
        "output_snapshot": { "status": "active" }
      }
    ],
    "next_cursor": null
  }
}
```

### `GET /api/v1/action-logs/{id}` — 200, auth required

Single action-log object (same shape as one list item).

---

## Agent (chat + explanations)

All agent payloads include this disclaimer string:
`"Educational information only — not financial advice. PutraTrade predictions are model outputs, not guarantees, and nothing here is a recommendation to buy or sell."`

Chat session object fields: `id`, `user_id`, `title`, `instrument_id`
(UUID|null), `created_at`, `updated_at`.

Chat message object fields: `id`, `role` (`user`/`assistant`/`tool`),
`content`, `created_at`.

### `POST /api/v1/agent/sessions` — **201**, auth required

Request: `{"title": "My session", "ticker": "1155.KL"}` (`ticker` optional).

```json
{
  "code": "201",
  "message": "ok",
  "data": {
    "id": "f0b8db66-439c-4264-a1ec-49c34b26dbaa",
    "user_id": "807e2432-fa47-422b-a1fa-56f998b092f9",
    "title": "Docs capture",
    "instrument_id": "da3e2897-fabd-4b41-8bff-ba00968aee7b",
    "created_at": "2026-12-14T16:01:50.819072+08:00",
    "updated_at": "2026-12-14T16:01:50.819072+08:00"
  }
}
```

### `GET /api/v1/agent/sessions` — 200, auth required

```json
{
  "code": "200",
  "message": "ok",
  "data": {
    "items": [ /* chat session objects */ ],
    "disclaimer": "Educational information only — not financial advice. ..."
  }
}
```

### `GET /api/v1/agent/sessions/{id}` — 200, auth required

Single chat session object.

### `DELETE /api/v1/agent/sessions/{id}` — 200, auth required

```json
{
  "code": "200",
  "message": "ok",
  "data": {
    "id": "9ba6aecc-6738-4beb-8252-98a2432efee7",
    "deleted": true,
    "disclaimer": "Educational information only — not financial advice. ..."
  }
}
```

### `GET /api/v1/agent/sessions/{id}/messages` — 200, auth required

```json
{
  "code": "200",
  "message": "ok",
  "data": {
    "items": [
      { "id": "ccee7f3c-e8e7-4d66-a212-2c0391897c1d", "role": "user", "content": "Briefly explain the latest prediction for 1155.KL.", "created_at": "2026-12-14T16:01:50.979511+08:00" }
    ],
    "disclaimer": "Educational information only — not financial advice. ..."
  }
}
```

### `POST /api/v1/agent/sessions/{id}/messages` — **201**, auth required ⚠️

Request: `{"content": "your message"}`. Response is the assistant's reply plus
provenance. ⚠️ *Shape only:* live test returned 503 (`llm provider unavailable`)
because the configured LLM provider was unreachable.

```json
{
  "code": "201",
  "message": "ok",
  "data": {
    "message": { "id": "66666666-6666-6666-6666-666666666666", "role": "assistant", "content": "…", "created_at": "2026-12-14T07:54:00Z" },
    "evidence": [
      { "kind": "prediction", "type": "prediction", "id": "22222222-2222-2222-2222-222222222222", "as_of": "2026-12-12T00:00:00Z" }
    ],
    "tool_calls": [
      { "name": "get_prediction", "status": "ok" }
    ],
    "disclaimer": "Educational information only — not financial advice. ..."
  }
}
```

### `POST /api/v1/agent/explanations` — **201**, auth required ⚠️

Request: `{"prediction_id": "<uuid>"}` **or** `{"decision_id": "<uuid>"}` (exactly one).
⚠️ *Shape only:* live test could not create one (no prediction existed).

```json
{
  "code": "201",
  "message": "ok",
  "data": {
    "id": "77777777-7777-7777-7777-777777777777",
    "prediction_id": "22222222-2222-2222-2222-222222222222",
    "decision_id": null,
    "body": "The model favours UP mainly because RSI has risen above 60…",
    "evidence": { },
    "llm_provider": "…",
    "llm_model": "…",
    "prompt_version": "…",
    "created_at": "2026-12-14T07:54:00Z",
    "disclaimer": "Educational information only — not financial advice. ..."
  }
}
```

`evidence` is the raw evidence JSON object used for the explanation.

### `GET /api/v1/agent/explanations/{id}` — 200, auth required ⚠️

Single explanation object (same shape as the POST response).

---

## Glossary

Glossary term object fields: `key`, `title`, `category`, `beginner_description`,
`how_to_read` (string|null), `created_at`, `updated_at`.

### `GET /api/v1/glossary` — 200, auth required

```json
{
  "code": "200",
  "message": "ok",
  "data": {
    "items": [
      {
        "key": "adx",
        "title": "Average Directional Index (ADX)",
        "category": "trend",
        "beginner_description": "The Average Directional Index (ADX) measures the strength of a trend, not its direction.",
        "how_to_read": null,
        "created_at": "2026-12-10T14:23:45.467307+08:00",
        "updated_at": "2026-12-10T14:23:45.467307+08:00"
      }
    ],
    "next_cursor": null
  }
}
```

### `GET /api/v1/glossary/{key}` — 200, auth required

Single glossary term object (same shape as one list item).

---

## Notes

- **Status codes:** creates return `201` (agent sessions/messages/explanations,
  decision evaluation); everything else success is `200` — including
  `POST /auth/register`, `POST /auth/login`, and `POST /predictions`
  (prediction creation is idempotent and returns 200).
- **Pagination:** list endpoints accept `limit` and `cursor` query params and
  return `next_cursor` (opaque string, or `null` at the end). Instruments,
  models, news, and glossary always return `next_cursor: null`.
- **Nullable fields** serialize as JSON `null` (e.g. `sector`, `volume`,
  `summary`, `confidence_threshold`, `actor_id`).
- **Rate limiting:** `POST /predictions` and all `/agent/*` routes are
  per-user rate-limited; exceeding the limit returns 429 `RATE_LIMITED`
  with a `Retry-After` header.
