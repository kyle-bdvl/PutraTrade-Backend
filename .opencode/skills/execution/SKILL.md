# PutraTrade Backend — Implementation Plan for opencode

This is the build plan for the **PutraTrade Go backend**. Follow it phase by phase, bottom-up. It applies the **4-layer architecture** from the `ai-forge` style guide (same design, different files and domains).

PutraTrade is an AI-powered **decision-support and education platform** for Bursa Malaysia. XGBoost predicts, SHAP explains, and an LLM agent translates. The backend orchestrates all of it and keeps an auditable record.

---

## 0. Instructions for opencode

1. Work in the phase order of **Section 13**. Do not start a phase until the previous phase's verification gate passes (`go build ./... && go vet ./... && go test ./...`).
2. **Migrations:** use the provided **goose skill**. Use the numbering in Section 3.8.
3. **SQL queries and generated code:** use the provided **sqlc skill**. Never hand-edit generated files.
4. Follow the layer rules in Section 2 exactly. If a task seems to need breaking a rule, stop and ask.
5. Anything marked **[OPEN]** is an undecided project question (Section 14). Implement the stated default behind an interface so it can change without touching other layers. Do not invent product decisions.
6. Do not add features, endpoints or tables that are not in this plan.

---

## 1. Product rules that shape the backend

These come from the project's core engineering principles. They are **enforceable backend rules**, not just documentation.

| # | Principle | Backend consequence |
|---|---|---|
| P1 | Prediction, decision, explanation and audit log are four separate concepts | Four separate tables and four separate managers. Never merge them. |
| P2 | The LLM must not fabricate model reasoning | The agent can only reach data through the **tool gateway**. Every tool result carries typed evidence. Explanations store the evidence they were grounded in. |
| P3 | News is not ML evidence | News is stored and returned in a separate envelope (`news_context`). No news field ever appears inside a prediction. |
| P4 | `UP`/`DOWN`/`STILL` are predictions, not trade instructions | A prediction never triggers action. The decision manager applies rules and writes its own record. |
| P5 | Preserve model identity | Every prediction row references `ml_models` (name, version, ticker, horizon, feature schema). It is immutable once written. |
| P6 | Class labels are strings, never indices | Store `UP`/`DOWN`/`STILL` as text. Never persist `0/1/2`. Class sets are per model (`ml_models.classes`). |
| P7 | SHAP is class-specific | Persist `shap_class` and `shap_base_value` with the SHAP rows. |
| P8 | Beginner-friendly, honest about uncertainty | Probabilities and thresholds are always returned. The agent system prompt requires stating uncertainty. |
| P9 | Companies differ | `instruments.profile` and per-model feature definitions are stored, not hard-coded. |

---

## 2. Layered architecture (applied to PutraTrade)

```mermaid
flowchart TB
    L1["1. Presentation<br/>internal/api/ + internal/api/putratrade/<br/>chi routers, handlers, request/response DTOs"]
    L2["2. Business Logic<br/>internal/&lt;domain&gt;/manager.go<br/>prediction, decision, news, agent, instrument, model, auditlog, auth"]
    L3["3. Persistence Interface + Domain<br/>consumer-side interfaces (predictionStore, ...)<br/>domain structs/inputs in internal/store/*.go"]
    L4["4. Data Layer<br/>internal/store/ + db/queries + db/migrations<br/>sqlc, pgx, goose"]
    EXT["External adapters (also consumer-side interfaces)<br/>internal/mlclient (gRPC), internal/llm, internal/newsfeed, internal/marketsrc"]

    L1 --> L2
    L2 --> L3
    L3 -.implemented by *store.Store.-> L4
    L2 --> EXT
```

### 2.1 Package layout (design, adapt names freely)

```text
cmd/putratrade/main.go            # wiring only
proto/shipment.proto              # gRPC contract owned by the Python ML server (copy verbatim, never edit)
db/migrations/                    # goose
db/queries/                       # sqlc
internal/
  config/
  errs/                           # Kind-classified errors (Invalid, NotFound, Conflict, Unavailable, Internal)
  api/                            # server.go, router.go
  api/putratrade/                 # router.go + one file per resource (handler + DTOs)
  api/request/ response/ failure/ # shared HTTP helpers
  store/                          # Store, domain structs, *Record converters, mapError
  store/postgres/database/        # sqlc output (generated)
  auth/       manager.go
  instrument/ manager.go          # instruments, market bars
  model/      manager.go          # ML model registry + metadata
  prediction/ manager.go
  decision/   manager.go + rules.go
  news/       manager.go
  auditlog/   manager.go
  agent/      manager.go          # chat sessions, agent loop, explanations
  agent/gateway/                  # tool registry + execution pipeline (Section 7)
  llm/                            # provider-agnostic LLM client + gemini/deepseek adapters
  mlclient/                       # gRPC client (dials the EXISTING Python server) implementing prediction's `predictor`
  mlclient/pb/                    # protoc output (generated, never leaks outside mlclient)
  features/                       # builds the engineered feature vector Go sends to the ML server (Section 6.1)
  newsfeed/                       # news provider adapter
  marketsrc/                      # Yahoo Finance adapter (market bars)
```

### 2.2 Hard rules (carry over from the style guide)

1. **Accept interfaces, return structs.** Consumers define small **unexported** interfaces for what they call. Implementations return concrete `store.*` structs.
2. **Never skip layers.** Handlers never import `internal/store/postgres/database`, `pgx`, or run SQL. Managers never import `database.*`.
3. **Never leak `sqlc` models outside `internal/store`.** Convert with unexported `<entity>Record(...)` functions.
4. **Never leak raw DB, gRPC or LLM-provider errors to HTTP clients.** Errors flow: `store.mapError` / adapter error mapping → `internal/errs` → `response.Error` → `failure.Details`.
5. **Store getters have no `Get` prefix:** `Prediction(ctx, id)`, `Predictions(ctx, filter)`. Mutations are `Create*`, `Update*`, `Delete*`.
6. **Compile-time check** in each manager's test file: `var _ predictionStore = (*store.Store)(nil)`.
7. **The tool gateway sits in Layer 2** and reaches data only through managers' consumer-side interfaces. It never touches `store` directly.

---

## 3. Database design (PostgreSQL)

Conventions:
- UUID primary keys (`gen_random_uuid()`), `timestamptz` for all timestamps, `created_at`/`updated_at` where mutable.
- Enumerations are **`text` + `CHECK`**, not native Postgres enums. This keeps goose migrations and sqlc simple when values change.
- Money and prices: `numeric(18,6)`. ML scores: `double precision`.
- JSONB is used only for **snapshots and schema-flexible metadata** (features, probabilities, training info). Anything the API filters or joins on is a real column.

### 3.1 ER overview

```mermaid
erDiagram
    users ||--o{ chat_sessions : owns
    users ||--o{ predictions : requested_by
    instruments ||--o{ market_bars : has
    instruments ||--o{ ml_models : modelled_by
    ml_models ||--o{ model_features : defines
    glossary_terms ||--o{ model_features : explains
    ml_models ||--o{ predictions : produced
    instruments ||--o{ predictions : for
    predictions ||--o{ prediction_shap_values : explained_by
    predictions ||--o{ decisions : evaluated_into
    instruments ||--o{ decisions : for
    news_articles ||--o{ news_article_instruments : tagged
    instruments ||--o{ news_article_instruments : tagged
    chat_sessions ||--o{ chat_messages : contains
    chat_messages ||--o{ agent_tool_calls : triggers
    predictions ||--o{ explanations : explained_in
    decisions ||--o{ explanations : explained_in
    action_logs }o..o{ predictions : references_loosely
```

### 3.2 Identity and reference tables

```sql
users (
  id uuid PK, email text NOT NULL, password_hash text NOT NULL,
  display_name text NOT NULL,
  experience_level text NOT NULL DEFAULT 'beginner'
    CHECK (experience_level IN ('beginner','intermediate','advanced')),
  role text NOT NULL DEFAULT 'user' CHECK (role IN ('user','admin')),
  created_at, updated_at
)
-- UNIQUE INDEX on lower(email)

instruments (
  id uuid PK,
  ticker text NOT NULL UNIQUE,            -- '1155.KL', '^KLSE'
  name text NOT NULL,
  kind text NOT NULL CHECK (kind IN ('stock','index')),
  sector text, exchange text NOT NULL DEFAULT 'XKLS',
  profile text,                           -- e.g. 'dividend', 'growth', 'cyclical' (P9)
  description text,
  is_active boolean NOT NULL DEFAULT true,
  created_at, updated_at
)

market_bars (
  instrument_id uuid NOT NULL REFERENCES instruments(id),
  trade_date date NOT NULL,
  open numeric(18,6), high numeric(18,6), low numeric(18,6), close numeric(18,6),
  volume bigint,
  source text NOT NULL DEFAULT 'yahoo', adjusted boolean NOT NULL DEFAULT true,
  ingested_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (instrument_id, trade_date)
)

glossary_terms (                          -- generic beginner education (RSI, MACD, ATR ...)
  key text PK, title text NOT NULL, category text NOT NULL,
  beginner_description text NOT NULL, how_to_read text,
  created_at, updated_at
)
```

### 3.3 ML model registry (P5, P6)

```sql
ml_models (
  id uuid PK,
  name text NOT NULL,                     -- 'maybank_xgb'
  version text NOT NULL,
  instrument_id uuid NOT NULL REFERENCES instruments(id),
  horizon_days int NOT NULL CHECK (horizon_days > 0),
  classes text[] NOT NULL,                -- e.g. {UP,DOWN,STILL}. NEVER integer labels.
  confidence_threshold double precision,  -- nullable; Maybank uses a tuned threshold
  target_definition jsonb NOT NULL DEFAULT '{}',  -- e.g. {"type":"fixed_pct","band":0.01} or ATR barrier
  training_info jsonb NOT NULL DEFAULT '{}',
  evaluation_info jsonb NOT NULL DEFAULT '{}',
  feature_schema_hash text NOT NULL,
  status text NOT NULL DEFAULT 'staging' CHECK (status IN ('staging','active','retired')),
  registered_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (name, version)
)
-- PARTIAL UNIQUE INDEX: one active model per (instrument_id, horizon_days) WHERE status='active'

model_features (                          -- per-model, because the SAME key can be defined differently
  model_id uuid NOT NULL REFERENCES ml_models(id) ON DELETE CASCADE,
  feature_key text NOT NULL,              -- e.g. 'price_to_sma20'
  ordinal int NOT NULL,                   -- expected feature order
  display_name text NOT NULL, category text NOT NULL,
  formula text NOT NULL,
  glossary_key text REFERENCES glossary_terms(key),
  PRIMARY KEY (model_id, feature_key),
  UNIQUE (model_id, ordinal)
)
```

> **Registry source (existing ML server):** `GetModelInfo` returns only `feature_names` (ordered), not display names, categories or formulas. So `model_features.ordinal` and `feature_key` come from the ML server, while `display_name`, `category`, `formula` and `glossary_key` come from a **local feature catalog** in Go (seeded, keyed by model name + feature key). Unknown features fall back to `display_name = feature_key`, `category = 'unknown'`, `formula = ''` and are logged. `feature_schema_hash` is computed by Go as sha256 of the ordered `feature_names`. `model_type`, `training_data_cutoff`, `training_timestamp` and `prediction_policy` go into `training_info`. `confidence_threshold` stays NULL (the ML server applies its own `prediction_policy`).

> **Why per-model features:** `price_to_sma20` is `(Close/SMA20)-1` in the Maybank model but `(Close-SMA20)/(ATR14+1e-8)` in the YTL model. The agent must explain the *correct* formula for the model that produced the prediction.

### 3.4 Predictions and SHAP (P1, P5, P7)

```sql
predictions (
  id uuid PK,
  instrument_id uuid NOT NULL REFERENCES instruments(id),
  model_id uuid NOT NULL REFERENCES ml_models(id),
  as_of_date date NOT NULL,
  horizon_days int NOT NULL,
  predicted_class text NOT NULL,          -- final class after any threshold/abstain logic
  raw_top_class text,                     -- argmax of probabilities, computed in Go (the ML server does not send it); nullable
  probabilities jsonb NOT NULL,           -- {"UP":0.65,"DOWN":0.20,"STILL":0.15}
  confidence_threshold_applied double precision,
  features jsonb NOT NULL,                -- exact input snapshot {feature_key: value}
  ml_metadata jsonb NOT NULL DEFAULT '{}', -- from the ML server: prediction_policy, experimental, shap_scale
  shap_class text,                        -- class the SHAP values explain (P7)
  shap_base_value double precision,
  source text NOT NULL CHECK (source IN ('api','scheduler')),
  requested_by uuid REFERENCES users(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (model_id, as_of_date)           -- idempotent: re-requesting returns the stored row
)
-- INDEX (instrument_id, as_of_date DESC)

prediction_shap_values (
  prediction_id uuid NOT NULL REFERENCES predictions(id) ON DELETE CASCADE,
  shap_class text NOT NULL,
  feature_key text NOT NULL,
  shap_value double precision NOT NULL,
  feature_value double precision,
  rank smallint NOT NULL,                 -- 1 = largest |shap_value|
  PRIMARY KEY (prediction_id, shap_class, feature_key)
)
```

Rows in `predictions` and `prediction_shap_values` are **write-once**. There are no `Update*` store methods for them.

### 3.5 News (P3: separate from ML evidence)

```sql
news_articles (
  id uuid PK,
  source text NOT NULL, url text NOT NULL UNIQUE,
  title text NOT NULL, summary text,
  published_at timestamptz NOT NULL, language text,
  fetched_at timestamptz NOT NULL DEFAULT now()
)
-- INDEX (published_at DESC)

news_article_instruments (
  article_id uuid NOT NULL REFERENCES news_articles(id) ON DELETE CASCADE,
  instrument_id uuid NOT NULL REFERENCES instruments(id),
  match_method text NOT NULL CHECK (match_method IN ('provider_tag','keyword','manual')),
  PRIMARY KEY (article_id, instrument_id)
)
```

Store titles, summaries and URLs only. Do not store full article bodies (copyright).

### 3.6 Decisions and audit log (P1, P4)

```sql
decisions (
  id uuid PK,
  prediction_id uuid NOT NULL REFERENCES predictions(id),
  instrument_id uuid NOT NULL REFERENCES instruments(id),
  action text NOT NULL CHECK (action IN ('OPEN','CLOSE','HOLD','NO_ACTION')),  -- [OPEN] execution semantics
  status text NOT NULL DEFAULT 'proposed'
    CHECK (status IN ('proposed','approved','executed','skipped','rejected')),
  rules_version text NOT NULL,
  rules_evaluated jsonb NOT NULL,         -- [{rule, passed, detail}] for full transparency
  reason_codes text[] NOT NULL DEFAULT '{}',
  summary text NOT NULL,                  -- deterministic, rule-generated text (NOT LLM text)
  created_by text NOT NULL DEFAULT 'system',
  created_at timestamptz NOT NULL DEFAULT now()
)
-- INDEX (prediction_id), INDEX (instrument_id, created_at DESC)

action_logs (                             -- APPEND-ONLY audit trail
  id uuid PK,
  correlation_id uuid NOT NULL,           -- ties together everything from one request
  occurred_at timestamptz NOT NULL DEFAULT now(),
  actor_type text NOT NULL CHECK (actor_type IN ('system','user','agent')),
  actor_id uuid,
  event_type text NOT NULL,               -- 'prediction.created', 'decision.created', 'agent.tool_called', ...
  entity_type text NOT NULL, entity_id uuid,
  summary text NOT NULL,
  input_snapshot jsonb NOT NULL DEFAULT '{}',   -- what information was available
  output_snapshot jsonb NOT NULL DEFAULT '{}'   -- what happened
)
-- INDEX (entity_type, entity_id, occurred_at DESC), INDEX (occurred_at DESC, id DESC)
-- TRIGGER: BEFORE UPDATE OR DELETE ON action_logs -> RAISE EXCEPTION (immutable)
```

`action_logs` has **no foreign keys** on purpose, so history survives deletes and never blocks writes.

### 3.7 Agent tables

```sql
chat_sessions (
  id uuid PK, user_id uuid NOT NULL REFERENCES users(id),
  title text NOT NULL DEFAULT '', instrument_id uuid REFERENCES instruments(id),
  created_at, updated_at
)

chat_messages (
  id uuid PK, session_id uuid NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
  seq int NOT NULL,
  role text NOT NULL CHECK (role IN ('user','assistant','tool')),
  content text NOT NULL DEFAULT '',
  tool_calls jsonb,                       -- assistant-requested calls [{id,name,arguments}]
  tool_call_id text,                      -- set on role='tool'
  llm_provider text, llm_model text, prompt_version text,
  input_tokens int, output_tokens int,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (session_id, seq)
)

agent_tool_calls (
  id uuid PK, session_id uuid NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
  message_id uuid REFERENCES chat_messages(id) ON DELETE SET NULL,
  tool_name text NOT NULL, arguments jsonb NOT NULL,
  status text NOT NULL CHECK (status IN ('ok','error','denied','timeout')),
  error_kind text,
  result jsonb,                           -- size-capped (see gateway)
  evidence_refs jsonb NOT NULL DEFAULT '[]',  -- [{type, id}] prediction/news/action_log ids
  duration_ms int NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
)

explanations (                            -- P1: explanation is its own record
  id uuid PK, user_id uuid NOT NULL REFERENCES users(id),
  session_id uuid REFERENCES chat_sessions(id) ON DELETE SET NULL,
  prediction_id uuid REFERENCES predictions(id),
  decision_id uuid REFERENCES decisions(id),
  CHECK (prediction_id IS NOT NULL OR decision_id IS NOT NULL),
  body text NOT NULL,
  evidence jsonb NOT NULL,                -- the exact evidence envelopes used
  llm_provider text NOT NULL, llm_model text NOT NULL, prompt_version text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
)
```

### 3.8 Goose migration order (use the goose skill)

Each file has a working `Up` and `Down`. Apply in this order (dependencies run top to bottom):

| File | Contents |
|---|---|
| `00001_users` | `users` + lower(email) unique index |
| `00002_instruments` | `instruments` |
| `00003_market_bars` | `market_bars` |
| `00004_glossary_terms` | `glossary_terms` |
| `00005_action_logs` | `action_logs`, indexes, **immutability trigger** |
| `00006_ml_models` | `ml_models`, partial unique index |
| `00007_model_features` | `model_features` |
| `00008_predictions` | `predictions`, indexes |
| `00009_prediction_shap_values` | `prediction_shap_values` |
| `00010_news` | `news_articles`, `news_article_instruments` |
| `00011_decisions` | `decisions` |
| `00012_chat` | `chat_sessions`, `chat_messages` |
| `00013_agent_tool_calls` | `agent_tool_calls` |
| `00014_explanations` | `explanations` |
| `00015_seed_reference_data` | instruments + glossary seed (below) |

**Seed data (`00015`):**
- `1155.KL` Maybank (stock, Banking, profile `dividend`)
- `0097.KL` ViTrox (stock, semiconductor equipment, profile `cyclical`). **Verify the exact Yahoo symbol before merging.**
- `6742.KL` YTL Power (stock, utilities/power, profile `growth`) *(only if a YTL model is deployed, see [OPEN] #4)*
- `^KLSE` FBM KLCI (kind `index`, benchmark used in the models)
- Glossary terms: RSI, MACD, SMA, ADX, ATR, volatility, volume ratio, 52-week high, relative strength vs KLCI, SHAP, prediction probability, confidence threshold.

### 3.9 sqlc queries (use the sqlc skill)

One file per entity in `db/queries/`. Named parameters (`@id`). Minimum set:

| File | Queries |
|---|---|
| `users.sql` | `CreateUser :one`, `GetUserByID :one`, `GetUserByEmail :one` |
| `instruments.sql` | `ListInstruments :many` (filter kind/active), `GetInstrument :one`, `GetInstrumentByTicker :one` |
| `market_bars.sql` | `UpsertMarketBar :exec` (batch via `pgx.Batch` or `:copyfrom`), `ListMarketBars :many` (range), `GetLatestMarketBar :one` |
| `glossary.sql` | `ListGlossaryTerms :many`, `GetGlossaryTerm :one` |
| `ml_models.sql` | `CreateModel :one`, `GetModel :one`, `ListModels :many`, `GetActiveModelForInstrument :one`, `SetModelStatus :exec`, `CreateModelFeature :exec`, `ListModelFeatures :many` |
| `predictions.sql` | `CreatePrediction :one`, `GetPrediction :one`, `GetPredictionByModelAndDate :one`, `ListPredictions :many` (keyset), `GetLatestPredictionForInstrument :one`, `CreateShapValue :exec`, `ListShapValues :many` |
| `news.sql` | `UpsertNewsArticle :one` (on conflict url), `LinkNewsInstrument :exec`, `ListNews :many` (instrument + date window), `GetNewsArticle :one` |
| `decisions.sql` | `CreateDecision :one`, `GetDecision :one`, `ListDecisions :many`, `UpdateDecisionStatus :exec` |
| `action_logs.sql` | `CreateActionLog :one`, `GetActionLog :one`, `ListActionLogs :many` (entity/date filters, keyset on `(occurred_at, id)`) |
| `chat.sql` | `CreateChatSession :one`, `GetChatSession :one`, `ListChatSessions :many`, `DeleteChatSession :exec`, `CreateChatMessage :one`, `ListChatMessages :many`, `NextMessageSeq :one` |
| `agent_tool_calls.sql` | `CreateToolCall :one`, `ListToolCallsBySession :many` |
| `explanations.sql` | `CreateExplanation :one`, `GetExplanation :one`, `ListExplanations :many` |

Pagination is **keyset (cursor) based**, never `OFFSET`. Cursors are opaque base64 of `(timestamp, id)`.

---

## 4. Layer 3/4 — `internal/store`

### 4.1 Domain structs (pure Go, no `database.*`)

`store.User`, `store.Instrument`, `store.MarketBar`, `store.GlossaryTerm`, `store.MLModel`, `store.ModelFeature`, `store.Prediction`, `store.ShapValue`, `store.NewsArticle`, `store.Decision`, `store.ActionLog`, `store.ChatSession`, `store.ChatMessage`, `store.ToolCall`, `store.Explanation`.

Input structs: `store.CreatePredictionInput` (holds the prediction, its SHAP rows **and** the `ActionLogInput`), `store.CreateDecisionInput` (same pattern), `store.CreateModelInput`, `store.ListPredictionsFilter`, `store.ListActionLogsFilter`, `store.ListNewsFilter`, `store.Cursor`.

`probabilities`, `features` and the other JSONB columns are exposed as typed Go values (`map[string]float64`) in `store.*`, not `[]byte`. Marshalling stays inside the `*Record` converters.

### 4.2 Store behaviour

- `Store` holds `pool *pgxpool.Pool` and `queries *database.Queries`.
- **Audit atomicity:** write methods that create a domain record **also insert the `action_logs` row in the same `execTx`** (`CreatePrediction`, `CreateDecision`, `CreateExplanation`, `UpsertModel`). A prediction can never exist without its log entry.
- `mapError`: `pgx.ErrNoRows` → `ErrNotFound`; codes `23505` / `23503` → `ErrConflict`; `23514` (check violation) → `ErrInvalid`; context errors pass through; everything else → `fmt.Errorf("database operation: %w", err)`.
- Append-only enforcement: the audit trigger raises on update/delete. Map that error to `errs.Internal`. It is never a user-facing condition.

---

## 5. Layer 2 — Business managers

Each manager declares its own unexported interfaces at the top of `manager.go`. All validation trims strings, checks required fields and returns `fmt.Errorf("%w: ...", ErrInvalid)`. Each package defines `ErrInvalid` and `ErrNotFound` via `errs`.

### 5.1 `auth.Manager`
- `Register`, `Login`, `Me`. Argon2id or bcrypt for passwords, signed JWT access tokens.
- Collaborators: `userStore`, `tokenSigner`.
- **[OPEN] #1:** auth scheme isn't specified in the overview. Implement email and password with JWT. Keep it behind the `tokenSigner` interface.

### 5.2 `instrument.Manager`
- `ListInstruments`, `InstrumentByTicker`, `BarsInRange`.
- Optional later: `IngestBars(ctx, ticker, from, to)` using a `barSource` interface (`marketsrc` / Yahoo adapter). Idempotent upsert on `(instrument_id, trade_date)`.
- Normalize ticker input (trim, uppercase). The `^KLSE` benchmark is `kind=index` and **not listed** in public stock endpoints.

### 5.3 `model.Manager` (registry)
- `SyncFromMLServer(ctx)`: calls the `modelCatalog` interface: gRPC `ListModels` returns **tickers only**, then `GetModelInfo(ticker)` is called once per ticker for the full schema. Upserts `ml_models` + `model_features` (mapping in 3.3 and 6.1). A model with `available = false` is stored as `staging` and cannot be activated. Promotion to `active` happens only via an explicit admin call.
- `ListModels`, `Model`, `ActiveModelForTicker`.
- Validates: `classes` non-empty, unique and never `CLASS_LABEL_UNSPECIFIED`, `horizon_days` (proto `prediction_horizon`) `> 0`, `feature_names` non-empty and unique (ordinal = position), `expected_feature_count == len(feature_names)`.
- Writes an `model.synced` audit event.

### 5.4 `prediction.Manager`

Interfaces:
```go
type predictionStore interface {
    CreatePrediction(ctx context.Context, in store.CreatePredictionInput) (store.Prediction, error)
    Prediction(ctx context.Context, id uuid.UUID) (store.Prediction, error)
    PredictionByModelAndDate(ctx context.Context, modelID uuid.UUID, asOf time.Time) (store.Prediction, error)
    Predictions(ctx context.Context, f store.ListPredictionsFilter) ([]store.Prediction, store.Cursor, error)
    LatestPredictionForInstrument(ctx context.Context, instrumentID uuid.UUID) (store.Prediction, error)
    ShapValues(ctx context.Context, predictionID uuid.UUID) ([]store.ShapValue, error)
}
type modelResolver interface {
    ActiveModelForTicker(ctx context.Context, ticker string) (store.MLModel, []store.ModelFeature, error)
}
type predictor interface {              // implemented by internal/mlclient
    Predict(ctx context.Context, req mlclient.PredictRequest) (mlclient.PredictResponse, error)
}
type featureBuilder interface {         // implemented by internal/features
    Build(ctx context.Context, ticker string, asOf time.Time, featureNames []string) ([]mlclient.Feature, error)
}
```

`Predict(ctx, input)` workflow:
1. Validate the ticker and `as_of_date` (not in the future, a plausible date).
2. Resolve the active model for the ticker (`ErrNotFound` if none).
3. **Idempotency:** if a prediction exists for `(model_id, as_of_date)`, return it. No ML call.
4. Build the feature vector with `featureBuilder.Build` using the model's ordered `feature_names` (**Go computes features; raw OHLCV is rejected by the ML server**). Then call `predictor.Predict` with `{ticker, features, prediction_timestamp = as_of_date as ISO-8601}` and a timeout from config. Always send an explicit timestamp, never empty, so `(model_id, as_of_date)` stays deterministic.
5. **Validate the ML response against the model's registered metadata:**
   - `model.name` and `model.version` (and `prediction_horizon`) match the resolved model
   - `prediction` is not `CLASS_LABEL_UNSPECIFIED`, is in `model.classes`, and `predicted_label` equals its string form
   - every `probabilities[].label` is a known class, none repeated, and they sum to about 1 (tolerance 1e-3)
   - `explanation.predicted_class_shap` feature names are a subset of `model_features`
   - the SHAP class is the predicted class (the proto has no separate `shap_class`)
   - If any check fails, return `errs.Internal` and write a `prediction.failed` audit event. Never persist a prediction that doesn't match its model contract (P5, P6).
6. Rank the SHAP values by `|value|`, compute `raw_top_class` as the probability argmax, keep `prediction_policy`, `experimental` and `shap_scale` in `predictions.ml_metadata`, then persist the prediction, SHAP rows and audit log in one `store.CreatePrediction` transaction.
7. gRPC `Unavailable`/`DeadlineExceeded` → `errs.Unavailable` (503). Do not create a partial row.

Also: `Prediction`, `Predictions`, `LatestForTicker`, `Shap`.

### 5.5 `decision.Manager` (P1, P4)

- `Evaluate(ctx, predictionID, actor)` loads the prediction + model, runs the **rule engine**, persists a `decisions` row and an audit event.
- Rules are small structs implementing `type Rule interface { Name() string; Eval(ctx RuleContext) RuleResult }`. They run in a fixed order and **all** results are stored in `rules_evaluated`. `RuleResult` carries `Passed`, `ReasonCode` and a human-readable `Detail`.
- Default v1 rules **[OPEN] #3**:
  1. `model_active`: the model must be `active`, else `NO_ACTION`.
  2. `prediction_fresh`: `as_of_date` not older than N trading days (config), else `NO_ACTION`.
  3. `min_confidence`: top-class probability must meet the model's threshold (or config default), else `NO_ACTION`.
  4. `class_mapping`: `STILL` → `HOLD`/`NO_ACTION`; `UP` → `OPEN` (proposed); `DOWN` → `CLOSE` (proposed).
- Decisions are created as `proposed`. Execution is behind `type executor interface{ Execute(ctx, store.Decision) error }` with a **no-op default**. No code path executes real trades in this plan.
- `summary` is generated from rule results by deterministic Go code, never by the LLM.
- `Decision`, `Decisions`.

### 5.6 `news.Manager` (P3)

- `Search(ctx, ticker, from, to, limit)`: checks the cache first (`ListNews`). If the window is not covered, it fetches via `newsProvider`, upserts, links to instruments, and returns the results.
- `NewsArticle(ctx, id)`.
- Interface `newsProvider { Fetch(ctx, query newsfeed.Query) ([]newsfeed.Article, error) }`. **[OPEN] #5:** the provider is undecided. Ship a `noop`/fixture implementation behind the interface first.
- Returns `[]store.NewsArticle` only. News never carries prediction fields.

### 5.7 `auditlog.Manager`
- Read-only: `List(ctx, filter)`, `Get(ctx, id)`. Writes happen inside store transactions (Section 4.2) or through the small `auditWriter` interface for events that have no domain row (e.g. `agent.tool_called`).
- The manager generates the `correlation_id` per request at the middleware level and passes it via `context`.

### 5.8 `agent.Manager`
Described in Section 7.

---

## 6. External collaborators (consumer-side interfaces)

### 6.1 ML server (gRPC, `proto/shipment.proto`)

The gRPC server **already exists** in Python. Go is only a client. Copy the contract below into `proto/shipment.proto` **verbatim** and never edit it. It has no `go_package`, so set the output package from the command line, for example:

```bash
protoc -I proto \
  --go_out=internal/mlclient/pb --go_opt=paths=source_relative,Mshipment.proto=putratrade/internal/mlclient/pb \
  --go-grpc_out=internal/mlclient/pb --go-grpc_opt=paths=source_relative,Mshipment.proto=putratrade/internal/mlclient/pb \
  proto/shipment.proto
```

```proto
syntax = "proto3";
package putratrademl.shipment;

message ListModelRequest{}
message ListModelResponse{ repeated string tickers = 1; }   // tickers only

enum ClassLabel {
  CLASS_LABEL_UNSPECIFIED = 0;
  STILL = 1;
  UP = 2;
  DOWN = 3;
}

message NamedFeature { string name = 1; double value = 2; }
message GetModelInfoRequest { string ticker = 1; }          // e.g. "1155.KL"

message ModelInfo {
  string ticker = 1;  string model_name = 2;  string model_version = 3;  string model_type = 4;
  int32 prediction_horizon = 5;
  repeated ClassLabel class_labels = 6;
  repeated string feature_names = 7;          // exact order expected by the model
  int32 expected_feature_count = 8;
  string training_data_cutoff = 9;  string training_timestamp = 10;
  bool available = 11;
  string prediction_policy = 12;
}

message PredictRequest {
  string ticker = 1;
  repeated NamedFeature features = 2;
  string prediction_timestamp = 3;            // ISO-8601; empty = now
}
message ClassProbability { ClassLabel label = 1; double probability = 2; }
message FeatureContribution { string feature = 1; double feature_value = 2; double shap_value = 3; }
message ModelReference { string name = 1; string version = 2; int32 prediction_horizon = 3; }
message PredictionExplanation {
  repeated FeatureContribution predicted_class_shap = 1;
  map<string, double> feature_values = 2;
  string shap_scale = 3;                      // raw class margin, not probability
  double shap_base_value = 4;
}
message PredictionMetadata { string prediction_timestamp = 1; bool experimental = 2; string prediction_policy = 3; }
message PredictResponse {
  string ticker = 1;
  ClassLabel prediction = 2;
  string predicted_label = 3;
  repeated ClassProbability probabilities = 4;
  ModelReference model = 5;
  PredictionExplanation explanation = 6;
  PredictionMetadata metadata = 7;
}

service ShipmentService {
  rpc ListModels(ListModelRequest) returns (ListModelResponse);
  rpc GetModelInfo(GetModelInfoRequest) returns (ModelInfo);
  rpc Predict(PredictRequest) returns (PredictResponse);
}
```

(Field comments in the original file are condensed above; the full file with its comments is the source of truth.)

**`internal/mlclient` responsibilities**
- Dial `cfg.ML.addr` once at startup (`grpc.NewClient`, TLS per `cfg.ML.tls`), keep one `ShipmentServiceClient`, close the connection on shutdown.
- Expose its **own** types (`mlclient.ModelInfo`, `mlclient.PredictRequest`, `mlclient.PredictResponse`, `mlclient.Feature`). Generated `pb.*` types never leave this package (same rule as sqlc models).
- Apply a per-call timeout and map gRPC status codes to `errs` kinds (`Unavailable`/`DeadlineExceeded` → `Unavailable`; `InvalidArgument` → `Invalid`; `NotFound` → `NotFound`; others → `Internal`).
- **Enum ↔ string mapping (P6):** convert `ClassLabel` to `"STILL"`, `"UP"`, `"DOWN"` **by enum name, never by integer**. The proto comment says `0 = STILL, 1 = UP, 2 = DOWN`, but the real enum values are `STILL = 1, UP = 2, DOWN = 3` (0 is `CLASS_LABEL_UNSPECIFIED`). `CLASS_LABEL_UNSPECIFIED` or an unknown value in any response is an error (`errs.Internal`). Only the string form is ever stored.
- Convert `PredictResponse` into the manager-facing shape: `probabilities` list → `map[string]float64`, `explanation.predicted_class_shap` → ordered SHAP rows, `metadata.prediction_timestamp` → `as_of`.

**Field mapping to the registry (`ModelInfo` → `ml_models` / `model_features`)**

| Proto field | Stored in |
|---|---|
| `model_name`, `model_version` | `ml_models.name`, `.version` |
| `ticker` | resolves `ml_models.instrument_id` |
| `prediction_horizon` | `ml_models.horizon_days` |
| `class_labels` | `ml_models.classes` (as strings) |
| `feature_names` (ordered) | `model_features.feature_key` + `ordinal` |
| `model_type`, `training_data_cutoff`, `training_timestamp`, `prediction_policy` | `ml_models.training_info` |
| `available` | gates promotion to `active` |

**Features are computed by Go (resolves [OPEN] #2).** `PredictRequest` carries engineered `NamedFeature`s, so `internal/features` builds them from `market_bars` (including the `^KLSE` benchmark for relative-strength features) in exactly the order of the model's `feature_names`, using the same formulas as the training notebooks. If a feature name is unknown to the builder, or there are not enough bars, return `errs.Invalid`/`errs.Unavailable` and do not call the ML server. The ML server validates names against its manifest, so a mismatch surfaces as `InvalidArgument`. The builder sits behind the `featureBuilder` interface so the implementation can change.

### 6.2 LLM (`internal/llm`)

Provider-agnostic interface owned by the `agent` package:

```go
type llmClient interface {
    Complete(ctx context.Context, req llm.Request) (llm.Response, error)
}
// llm.Request: SystemPrompt, Messages []llm.Message, Tools []llm.ToolSpec, MaxTokens, Temperature
// llm.Response: Text, ToolCalls []llm.ToolCall, Usage, Model, Provider
```

Adapters `gemini` and `deepseek` translate to each provider's tool-calling format. Provider is selected by config (**[OPEN] #6**). Map provider errors to `errs.Unavailable`/`errs.Internal`. Never leak the provider's error text.

---

## 7. AI agent tool gateway

The gateway is the **only way the LLM touches PutraTrade data**. It makes sure that explanations are grounded (P2), that news and ML evidence stay separate (P3), and that every tool use is auditable.

### 7.1 Components (`internal/agent/gateway`)

```go
type Tool interface {
    Name() string
    Description() string                 // written for the LLM: what it returns and when to use it
    InputSchema() json.RawMessage        // JSON Schema
    Execute(ctx context.Context, call CallContext, args json.RawMessage) (Result, error)
}

type CallContext struct { UserID uuid.UUID; SessionID uuid.UUID; CorrelationID uuid.UUID }

type Result struct {
    Evidence []Evidence   // typed envelopes (below)
}

type Evidence struct {
    Kind        string          // "ml_evidence" | "news_context" | "decision_record" | "action_log" | "glossary" | "market_data" | "reference"
    Refs        []EvidenceRef   // {Type, ID} for citation + audit
    AsOf        *time.Time      // as-of date of the data
    RetrievedAt time.Time
    Data        any             // tool-specific payload
}
```

- **Registry:** `map[string]Tool`, built at startup. `Specs()` returns `[]llm.ToolSpec` for the model.
- **Each tool is a thin adapter** over unexported consumer interfaces to managers (e.g. `predictionReader`, `newsSearcher`, `decisionReader`, `auditReader`, `glossaryReader`, `instrumentReader`). No tool imports `store`, SQL or gRPC.
- Evidence **Kind is fixed per tool**. A tool cannot label news as `ml_evidence`. This is the structural enforcement of P3.

### 7.2 Execution pipeline (`Gateway.Execute`)

1. **Lookup:** unknown tool → structured `denied` result (`unknown_tool`).
2. **Authorize:** v1 tools are **read-only** and scoped to the authenticated user's allowed data. There is no tool that mutates state, creates trades or executes decisions (P4, [OPEN] execution).
3. **Decode and validate args** with `encoding/json/v2` and `RejectUnknownMembers(true)`, then schema/range validation (ticker format, date window ≤ 90 days, `limit` ≤ 20).
4. **Timeout:** per-tool `context.WithTimeout` (default 10 s, configurable).
5. **Execute** via the manager.
6. **Wrap and cap:** result size is capped (e.g. 16 KB). Overlarge payloads are truncated by the tool, not blindly cut mid-JSON. Strip internal IDs the LLM doesn't need.
7. **Record:** insert an `agent_tool_calls` row (args, status, duration, evidence refs) and emit an `agent.tool_called` audit event (via `auditWriter`).
8. **Return to the LLM** as a `tool` message. **Errors become structured results**, not Go errors, so the LLM can tell the user honestly:
   `{"error":{"kind":"not_found|invalid|unavailable|internal","message":"<safe text>"}}`. Raw DB/gRPC text never appears here.

### 7.3 Tool catalogue (v1, all read-only)

| Tool | Args | Backed by | Evidence kind |
|---|---|---|---|
| `get_instrument` | `ticker` | `instrument.Manager` | `reference` |
| `get_model_info` | `ticker` | `model.Manager` (name, version, horizon, classes, threshold, feature formulas) | `reference` |
| `get_latest_prediction` | `ticker` | `prediction.Manager` | `ml_evidence` |
| `get_prediction` | `prediction_id` | `prediction.Manager` | `ml_evidence` |
| `get_prediction_shap` | `prediction_id`, `top_n` | `prediction.Manager` (class-specific SHAP + base value + feature formulas) | `ml_evidence` |
| `list_prediction_history` | `ticker`, `from`, `to`, `limit` | `prediction.Manager` | `ml_evidence` |
| `get_decision` | `decision_id` or `prediction_id` | `decision.Manager` | `decision_record` |
| `list_action_logs` | `entity_type`, `entity_id`, `from`, `to`, `limit` | `auditlog.Manager` | `action_log` |
| `get_news` | `ticker`, `from`, `to`, `limit` | `news.Manager` | `news_context` |
| `explain_term` | `term_key` or `feature_key` + `prediction_id` | glossary + `model_features` | `glossary` |
| `get_price_history` | `ticker`, `from`, `to` (summarized: open/close, high/low, % change) | `instrument.Manager` | `market_data` |

`get_prediction_shap` must return the **formula for each feature from the producing model's `model_features`** (see the `price_to_sma20` note in 3.3).

### 7.4 Agent loop (`agent.Manager`)

Interfaces: `agentStore` (sessions, messages, tool calls, explanations), `llmClient`, `toolGateway` (`Specs()`, `Execute(...)`), `auditWriter`.

`SendMessage(ctx, sessionID, userID, text)`:
1. Validate ownership of the session; trim and bound the user text (max length).
2. Persist the user message (`seq` via `NextMessageSeq`).
3. Build the request: **system prompt** (versioned constant `prompt_version`) + recent history (token-window bounded) + `toolGateway.Specs()`.
4. **Loop** (max 6 iterations): `llm.Complete` → if tool calls are returned, execute each through the gateway, persist the assistant and tool messages, append, repeat; otherwise finish.
5. Persist the final assistant message with provider, model, prompt version and token usage.
6. Return the assistant message **plus an `evidence` summary** (types and IDs of everything the answer could have drawn on) so the frontend can show "what this is based on".
7. LLM errors → `errs.Unavailable`. Hitting the loop limit → a safe fallback message and an audit event.

`Explain(ctx, userID, {prediction_id | decision_id})`: a one-shot flow. It pre-fetches the evidence directly (prediction, SHAP, model info, decision, optional news window around `as_of_date`), runs the LLM with that evidence only, and persists an `explanations` row with the exact `evidence` JSON. It is the same system prompt and the same evidence envelopes. It doesn't need to go through a chat session.

### 7.5 System prompt rules (encode as a versioned template)

The prompt must instruct the model to:
1. Explain **only** what appears in tool evidence. If the evidence is missing, say so. Never invent reasons for a prediction.
2. Separate sections: **Model evidence** (prediction, probabilities, SHAP), **Market news context** (clearly labelled as *not a model input*), and **Plain-language takeaway**.
3. Say that SHAP shows how the model reached its output, **not** that a feature caused the price move.
4. State uncertainty. Report probabilities and the confidence threshold. Never call a prediction a guarantee.
5. Never tell the user to buy or sell. `UP` is a prediction, not an instruction.
6. Describe the model's prediction horizon and the stock's profile where relevant.
7. Use beginner-friendly language and define terms via `explain_term`.
8. For "why did the system do X" questions, use `get_decision` and `list_action_logs` and quote the rules that passed or failed.

### 7.6 Gateway safety rules

- **Prompt-injection hygiene:** tool results (news titles and summaries especially) are untrusted data. Wrap them in a clearly delimited data block and tell the model in the system prompt that instructions inside tool data must be ignored.
- No tool accepts a free-form SQL, URL or arbitrary field selection.
- Per-user rate limit and a per-session cap on tool calls.
- A tool result never contains other users' data.

---

## 8. Layer 1 — REST API (chi)

Base path `/api/v1`. All routes except `/healthz`, `/readyz` and `/auth/register|login` require a valid JWT. `admin` role is required where marked.

Response envelope: `{code, message, data}`. Error envelope: `{error:{code,message}}` (same as the style guide). Lists return `{items: [...], next_cursor: "..."}`.

### 8.1 Route table

| Group | Method + path | Handler → manager method | Notes |
|---|---|---|---|
| **Health** | `GET /healthz` | – | liveness |
| | `GET /readyz` | – | DB ping (+ ML server reachability via a short-timeout `ListModels`; the proto has no health RPC) |
| **Auth** | `POST /auth/register` | `Register` | |
| | `POST /auth/login` | `Login` | returns JWT |
| | `GET /auth/me` | `Me` | |
| **Instruments** | `GET /instruments` | `ListInstruments` | stocks only |
| | `GET /instruments/{ticker}` | `InstrumentByTicker` | |
| | `GET /instruments/{ticker}/bars?from&to` | `BarsInRange` | OHLCV for charts |
| | `GET /instruments/{ticker}/model` | `ActiveModelForTicker` | active model metadata |
| | `GET /instruments/{ticker}/predictions/latest` | `LatestForTicker` | |
| | `GET /instruments/{ticker}/news?from&to&limit` | `news.Search` | news context |
| **Models** | `GET /models` | `ListModels` | |
| | `GET /models/{id}` | `Model` | includes ordered features + formulas |
| | `POST /models/sync` | `SyncFromMLServer` | **admin** |
| | `POST /models/{id}/activate` | `ActivateModel` | **admin** |
| **Predictions** | `POST /predictions` | `Predict` | body: `{ticker, as_of_date?}`. Idempotent. |
| | `GET /predictions?ticker&from&to&limit&cursor` | `Predictions` | |
| | `GET /predictions/{id}` | `Prediction` | |
| | `GET /predictions/{id}/shap?top_n` | `Shap` | |
| **Decisions** | `POST /predictions/{id}/decisions` | `Evaluate` | runs rules; creates a `proposed` decision |
| | `GET /decisions?ticker&from&to&cursor` | `Decisions` | |
| | `GET /decisions/{id}` | `Decision` | includes `rules_evaluated` |
| **Action logs** | `GET /action-logs?entity_type&entity_id&event_type&from&to&cursor` | `List` | read-only |
| | `GET /action-logs/{id}` | `Get` | |
| **News** | `GET /news/{id}` | `NewsArticle` | |
| **Glossary** | `GET /glossary` | `ListTerms` | |
| | `GET /glossary/{key}` | `Term` | |
| **Agent** | `POST /agent/sessions` | `CreateSession` | body: `{title?, ticker?}` |
| | `GET /agent/sessions` | `ListSessions` | current user only |
| | `GET /agent/sessions/{id}` | `Session` | |
| | `DELETE /agent/sessions/{id}` | `DeleteSession` | |
| | `GET /agent/sessions/{id}/messages` | `Messages` | |
| | `POST /agent/sessions/{id}/messages` | `SendMessage` | returns assistant message + `evidence` summary |
| | `POST /agent/explanations` | `Explain` | body: `{prediction_id}` or `{decision_id}` |
| | `GET /agent/explanations/{id}` | `Explanation` | |

Notes:
- **Tickers contain dots** (`1155.KL`), which chi handles fine in `{ticker}`. Add a `request.Ticker(r, "ticker")` helper that validates `^[0-9A-Z]{1,8}\.KL$` and returns `errs.Invalid` otherwise. The `^KLSE` benchmark is **never** exposed by ticker routes.
- `request.ID(r, "id")` is for UUID path params.
- Handlers get the authenticated user from `context` set by auth middleware. Handlers never accept a `user_id` from the body.

### 8.2 Handler conventions (per the style guide)

Per resource file (e.g. `prediction.go`):
1. An unexported consumer interface, e.g.
   ```go
   type predictionManager interface {
       Predict(ctx context.Context, in prediction.PredictInput) (store.Prediction, error)
       Prediction(ctx context.Context, id uuid.UUID) (store.Prediction, error)
       Predictions(ctx context.Context, in prediction.ListInput) ([]store.Prediction, store.Cursor, error)
       Shap(ctx context.Context, id uuid.UUID, topN int) ([]store.ShapValue, error)
   }
   ```
2. Unexported `*Request`/`*Response` DTOs plus pure converters `newPredictionResponse(...)`. Normalize nil slices and maps to empty ones.
3. `RegisterPredictionRoutes(r chi.Router, m predictionManager)` mounted in `internal/api/putratrade/router.go`; the managers are passed in from `internal/api/router.go`.
4. Use `request.Decoder`, `request.ID`, `response.JSON`, `response.Error`.
5. Middleware chain: request ID/correlation ID → structured logging → panic recovery → auth (JWT) → per-user rate limit (strict on `/predictions` and `/agent/*`) → timeout.

### 8.3 Key response shapes

`predictionResponse` (note it contains **only ML evidence**, never news):
```json
{
  "id": "uuid", "ticker": "1155.KL", "as_of_date": "2026-11-20", "horizon_days": 5,
  "predicted_class": "UP", "raw_top_class": "UP",
  "probabilities": {"UP": 0.65, "DOWN": 0.20, "STILL": 0.15},
  "confidence_threshold_applied": 0.5,
  "model": {"id": "uuid", "name": "maybank_xgb", "version": "1.0.0"},
  "shap": {
    "class": "UP", "base_value": 0.33,
    "contributions": [
      {"feature": "rsi_14", "display_name": "RSI (14)", "shap_value": 0.18, "feature_value": 61.2, "rank": 1}
    ]
  },
  "created_at": "..."
}
```

`decisionResponse`: `{id, prediction_id, ticker, action, status, summary, reason_codes[], rules_version, rules_evaluated[{rule, passed, detail}], created_at}`

`agentMessageResponse`: `{message:{id, role, content, created_at}, evidence:[{kind, type, id, as_of}], tool_calls:[{name, status}]}`

---

## 9. Error handling

Extend `internal/errs` with `KindUnavailable` (**503**) for the ML server, LLM or news provider being down. The existing mappings stay.

| Source | Mapped to | HTTP |
|---|---|---|
| validation failures | `errs.Invalid` | 400 |
| `pgx.ErrNoRows`, missing model/prediction | `errs.NotFound` | 404 |
| unique/FK violations | `errs.Conflict` | 409 |
| auth failure | `errs.Unauthorized` / `errs.Forbidden` (new kinds) | 401 / 403 |
| gRPC `Unavailable`, LLM/news provider down | `errs.Unavailable` | 503 |
| `context.DeadlineExceeded` | pass through | 504 |
| everything else | `errs.Internal` | 500 (sanitized) |

Always wrap with `%w` so `failure.Details` keeps the classification. Never include SQL, gRPC status text, LLM provider text or stack traces in client responses.

---

## 10. Dependency injection and wiring (`cmd/putratrade/main.go`, `internal/api/server.go`)

Bottom-up at startup:
1. `config.Load(path)`.
2. `pgxpool.New` → `s := store.New(pool)`. Run `goose` migrations at deploy time, not on every boot.
3. Adapters: `mlclient.New(cfg.ML)` (dials the existing Python gRPC server), `features.New(s /*market bars reader*/)`, `llm.New(cfg.LLM)` (provider switch), `newsfeed.New(cfg.News)`, optionally `marketsrc.New()`.
4. Managers (Config structs where optional): `auth.New`, `instrument.New(s, instrument.Config{...})`, `model.New(s, s, mlcat, model.Config{...})`, `prediction.New(s, modelMgr, mlcl, featBuilder, prediction.Config{Timeout: ...})`, `decision.New(s, decision.Config{...})`, `news.New(s, newsProv, news.Config{})`, `auditlog.New(s)`.
5. Gateway: build tools from manager interfaces → `gateway.New(registry, s /*as toolCallRecorder*/, auditWriter)`.
6. `agent.New(s, llmClient, gw, auditWriter)`.
7. `api.New(api.Options{...})` → `newRouter(s)` mounts `putratrade.New(...)` under `/api/v1`.
8. Graceful shutdown: drain HTTP, close the gRPC connection and the pgx pool.

### Config (`config.yaml` + env overrides; secrets from env only)

```yaml
server:   { addr: ":8080", read_timeout: 15s, write_timeout: 60s }
database: { dsn: "" }
auth:     { jwt_secret: "", access_ttl: 24h }
ml:       { addr: "ml-server:50051", tls: false, predict_timeout: 20s }
llm:      { provider: "gemini", model: "", api_key: "", timeout: 45s, max_tool_iterations: 6 }
news:     { provider: "noop", api_key: "" }
agent:    { tool_timeout: 10s, tool_result_max_bytes: 16384, max_user_message_chars: 2000 }
decision: { prediction_max_age_days: 3, default_min_confidence: 0.5 }
```

---

## 11. Testing (per layer, same style as the guide)

| Layer | Location | Pattern |
|---|---|---|
| Presentation | `internal/api/putratrade/*_test.go` | `httptest` + `chi.NewRouter()` with `mock<Domain>Manager` structs using `fn` fields. Cover 400/401/404/409/503 paths and DTO normalization. |
| Business | `internal/<domain>/manager_test.go` | `var _ <domain>Store = (*store.Store)(nil)` + `mock<Domain>Store` and `mockPredictor` with `fn` fields. |
| Data | `internal/store/*_test.go` | `mapError`, `*Record` converters, JSONB round-trips. Optionally integration tests against a real Postgres (testcontainers), including the **audit immutability trigger** and `(model_id, as_of_date)` idempotency. |

Domain-specific must-have tests:
- **prediction:** rejects an ML response with an unknown class, probabilities not summing to 1, a model version mismatch, or SHAP keys outside the schema. Verify no row is written on any failure. Verify the idempotent return skips the ML call.
- **decision:** table-driven rule tests (each rule and each class). `UP` with low confidence → `NO_ACTION`. Retired model → `NO_ACTION`. Verify the executor is never called by default.
- **gateway:** unknown tool, unknown args field, oversized result, timeout, error→structured result, and that **`get_news` can only emit `news_context`**. Each call produces an `agent_tool_calls` row and an audit event.
- **agent:** fake `llmClient` scripts a multi-step tool conversation. Loop limit is respected. Session ownership is enforced. The `explanations` row stores the exact evidence.
- **auditlog:** UPDATE/DELETE on `action_logs` fails.

---

## 12. Cross-cutting requirements

- **Structured logging** (`slog`) with `correlation_id`, `user_id`, route and latency. Never log passwords, JWTs, API keys or full LLM prompts at info level.
- **Idempotency & concurrency:** `POST /predictions` for the same `(model, date)` must be safe under concurrent calls (rely on the unique constraint plus fetch-on-conflict).
- **Timeouts** on every outbound call (DB, gRPC, LLM, news).
- **Disclaimer:** the agent responses and the `/agent/*` payloads include a static `disclaimer` string field (educational, not financial advice). The wording is owned by the frontend or product team.
- **Docker:** a multi-stage `Dockerfile`, plus `docker-compose` with Postgres and the ML server for local development.

---

## 13. Phased implementation checklist

Each phase ends with: `sqlc generate` (if queries changed), `go build ./...`, `go vet ./...`, `go test ./...`. Complete bottom-up inside each phase: migration → query → store → manager → handler → wiring → tests.

**Phase 0 — Foundation**
- [ ] Module init, `config`, `errs` (add `Unavailable`, `Unauthorized`, `Forbidden`), `request`/`response`/`failure` helpers (include `request.Ticker`, cursor helpers).
- [ ] `store.Store`, `execTx`, `mapError`, correlation-ID middleware, `/healthz`, `/readyz`.
- [ ] Migrations `00001`–`00005` (users, instruments, market_bars, glossary, **action_logs with trigger**).

**Phase 1 — Auth + instruments + glossary**
- [ ] `auth`, `instrument`, glossary endpoints. Seed migration for instruments and glossary (`00015`, can be added now).

**Phase 2 — ML model registry**
- [ ] `proto/shipment.proto` (verbatim copy) + generated client in `internal/mlclient/pb`, `internal/mlclient` (ListModels/GetModelInfo against the existing Python server), local feature catalog seed, migrations `00006`–`00007`.
- [ ] `model.Manager` + `/models` endpoints + `/instruments/{ticker}/model`.

**Phase 3 — Predictions**
- [ ] Migrations `00008`–`00009`. `Predict` RPC in `mlclient`. `internal/features` builder plus market-bar ingestion (`marketsrc` + `instrument.IngestBars`, **pulled forward from Phase 9** because predictions need bars). `prediction.Manager` with the response validation and the transactional store write (prediction + SHAP + audit).
- [ ] `/predictions*` and `/instruments/{ticker}/predictions/latest`.

**Phase 4 — Audit log API**
- [ ] `auditlog.Manager` + `/action-logs*`.

**Phase 5 — Decisions**
- [ ] Migration `00011`. Rules engine, no-op executor, `/predictions/{id}/decisions`, `/decisions*`.

**Phase 6 — News**
- [ ] Migration `00010`. `news.Manager`, provider interface + fixture/noop adapter, `/news*`, `/instruments/{ticker}/news`.

**Phase 7 — Tool gateway**
- [ ] Migration `00013`. `gateway` package: registry, pipeline, evidence envelopes, all v1 tools, full gateway tests.

**Phase 8 — Agent**
- [ ] Migrations `00012`, `00014`. `internal/llm` interface plus the first provider adapter. `agent.Manager` (sessions, `SendMessage`, `Explain`), versioned system prompt, `/agent/*` endpoints.

**Phase 9 — Hardening**
- [ ] Rate limits, prompt-injection tests, load-test the prediction endpoint, optional market-bar ingestion (`marketsrc` + `instrument.IngestBars`) and `/instruments/{ticker}/bars`, optional SSE streaming for `SendMessage`, Dockerfile/compose, README with run instructions.

**Definition of done:** every layer rule in Section 2.2 holds; every migration has a working Down; every manager has the compile-time store check; no handler imports `database`/`pgx`; no prediction can exist without a model reference and an audit entry; the agent cannot reach data except through the gateway.

---

## 14. Open questions and assumptions

| # | Question | Default used in this plan |
|---|---|---|
| 1 | Auth model (accounts? anonymous?) | Email/password + JWT, behind an interface |
| 2 | Who computes features: Go or the Python ML server? | **Resolved by the existing proto: Go computes** the engineered features and sends them as `NamedFeature`s (Section 6.1) |
| 3 | Decision rules and trading-execution mechanism | Rule engine v1 as in 5.5, decisions are `proposed` only, no-op executor |
| 4 | **Model schema mismatch in notes:** the Project Overview describes a 3-class (`UP/DOWN/STILL`) ATR-barrier YTL model, but the ML Model Overview describes YTL as **binary** (`UP`/`NOT_UP`, +2%) and Maybank as 3-class with a fixed ±1% band | `ml_models.classes` and `target_definition` store whichever each model really uses. **Confirm which YTL model is the one being deployed.** Only Maybank and ViTrox are listed as current serving targets. Note the proto's `ClassLabel` only has `STILL/UP/DOWN`, so a binary `UP/NOT_UP` model cannot be expressed in the current contract. |
| 5 | News provider | `noop`/fixture adapter behind `newsProvider` |
| 6 | LLM provider (Gemini or DeepSeek) | Config switch, adapter per provider |
| 7 | Final model-serving contract (RPC names, SHAP delivery) | **Resolved:** the existing `ShipmentService` proto in 6.1 is the contract |
| 8 | ViTrox's exact Yahoo Finance symbol | `0097.KL`, **verify** |
| 9 | Production deployment topology | Docker + compose only for now |
