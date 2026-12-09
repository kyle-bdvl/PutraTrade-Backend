# PutraTrade — Handoff for the next opencode agent

Read this first, then follow `@.opencode/skills/execution/SKILL.md` exactly.

## Status

- **Phases 0–3 are COMPLETE and gate-verified in this session** (`go build/vet/test ./...` pass): Phase 2 (ML registry: proto+mlclient pb, migrations 00006–00007, model manager/catalog, `/models*`) was already done by the prior session; Phase 3 completed here — deleted duplicate `internal/features/features.go` (kept `builder.go` matching catalog; sorted bars + date-aligned relative strength), fixed Yahoo adjclose scaling, `instrument.IngestBars` via `WithBarSource(marketsrc.New())`, new `internal/prediction` manager (full ML-response validation, idempotency, SHAP ranking/raw_top, tx prediction+SHAP+audit, best-effort `prediction.failed` audit) + `/predictions*` & `/instruments/{ticker}/predictions/latest` handlers/wiring/tests.
- **Phases 4–5 COMPLETE and gate-verified in this session** (`build/vet/test -count=1` pass): Phase 4 auditlog manager+`/action-logs*` (keyset sqlc queries added to `action_logs.sql`, `Write` auditWriter helper); Phase 5 migration `00011_decisions`, `decisions.sql`+sqlc, store tx decision+audit, rule engine v1 (`model_active`/`prediction_fresh` calendar-age config 3d/`min_confidence` model-threshold-or-0.5/`class_mapping` UP→OPEN DOWN→CLOSE STILL→HOLD, any-fail→NO_ACTION, all rules stored, `proposed`, no-op executor never called) + `/decisions*` & `POST /predictions/{id}/decisions` (201).
- **Phase 6 COMPLETE and gate-verified in this session** (`build/vet/test -count=1` pass): migration `00010_news`, `news.sql`+sqlc (keyset ListNews, upsert-on-url), store/news.go, `internal/newsfeed` (Query/Article/Provider, `NoopProvider` default + `FixtureProvider`, switch on existing `config.NewsConfig.Provider`), `internal/news` manager (ticker regex, defaults To=now/From−30d/limit10 max20, window≤90d, cache-first Search: empty-cache→fetch+upsert+link `provider_tag`→relist; provider-down+empty→Unavailable), handlers `GET /news/{id}` + `GET /instruments/{ticker}/news` (DTO news-fields-only, P3 test). Extra query `ListNewsInstrumentIDs` beyond plan minimum.
- **Phase 7 COMPLETE and gate-verified in this session** (`build/vet/test -count=1` pass): pulled `00012_chat` forward (schema only, so 00013 FKs real), `00013_agent_tool_calls`, `agent_tool_calls.sql`+sqlc, `store/tool_call.go`, `internal/agent/gateway` (registry, pipeline, 11 read-only tools fixed kinds incl. `get_news`→`news_context` only with no-ML-fields test, `encoding/json/v2` RejectUnknownMembers verified on Go 1.27, 16KB cap→truncated marker, per-tool timeout, in-memory per-session cap 50, structured sanitized errors, recorder+audit every call, `MessageContent()` `<tool_data>` delimited). Added `decision.ForPrediction` (query+store+manager) for `get_decision` by prediction. Gateway wired in `api/router.go`, stored `Server.gateway`.
- **Phase 8 COMPLETE and gate-verified in this session** (`build/vet/test -count=1` pass, 15 pkgs): migration `00014_explanations`, `chat.sql`/`explanations.sql`+sqlc, store chat/explanation (CreateExplanation tx+audit), `internal/llm` stdlib-only (DeepSeek OpenAI-compatible + Gemini REST adapters, Noop default, sanitized errors, httptest-verified — **live APIs untested**), `agent.Manager` (prompt v1 per 7.5, SendMessage loop ≤6 cfg, loop-limit fallback+audit, ownership→404, Explain one-shot storing exact evidence envelopes, news best-effort), `/agent/*` handlers with disclaimer ("Educational information only — not financial advice…"). Session `updated_at` not bumped on message (list order ≈ creation).
- **Phase 9 COMPLETE and gate-verified in this session: ALL PHASES 0–9 DONE.** Final gate run directly by lead agent: `gofmt -l .` clean, `go build ./...` PASS, `go vet ./...` PASS, `go test ./... -count=1` PASS (all packages).
  Phase 9 details: per-user in-memory token-bucket rate limiter (`internal/api/ratelimit.go`, config `APP_RATE_LIMIT_*` defaults predictions 10/min burst 5 on POST only, agent 30/min burst 10 on all `/agent/*`, 429 `too_many_requests` + `Retry-After`, IP fallback), prompt-injection tests (gateway delimiters, agent prompt warning, Explain evidence JSON validity), Phase1/2 lists already had `next_cursor:null` (no change needed), `cmd/probe` REMOVED, multi-stage `Dockerfile` + `.dockerignore`, `docker-compose.yml` aligned (postgres:16-alpine on host 5433 + api; ML server = commented placeholder, external), `README.md` with run/smoke instructions.
- **FINAL known limitations / [OPEN] defaults (do not treat as unfinished phases):** LLM DeepSeek/Gemini adapters httptest-verified only, NOT live-API tested (provider shape best-effort, Noop default when unconfigured → agent calls return 503); news provider defaults Noop (fixture available via `news.provider=fixture`); decisions `proposed` only, no-op executor, STILL→HOLD, calendar-day freshness; rate limiter + gateway session cap are in-memory/single-instance; session `updated_at` not bumped on new messages; YTL model NOT seeded ([OPEN] #4 — binary vs 3-class unresolved, proto only expresses STILL/UP/DOWN); ViTrox symbol `0097.KL` unverified against Yahoo; Docker/compose not executed (Docker unavailable in dev env, validated by inspection+YAML parse); no live-DB integration test run (unit tests need no DB; Postgres not running — run goose migrations from README against a real Postgres to smoke-test end-to-end). Definition-of-done layer rules hold: no handler imports database/pgx, no manager imports database, predictions always carry model ref + audit tx row, agent reaches data only via gateway. Post-completion SQL fixes (verified on live PG16 + server smoke under Asia/Kuala_Lumpur): timestamptz zero-sentinel `'0001-01-01 00:00:00+00'` (was TZ-shifted, emptied action-logs/news/decisions lists), instruments `kind=''` filter, seed 00015 idempotent+scoped Down, CreateModel forced `staging`, news upsert refreshes fields, chat seq computed under advisory lock in tx, GetActiveModel optional horizon filter — `sqlc generate/diff`, goose up/down/redo, build/vet/test all pass.
- Known leftover deviations: Phase 1/2 list handlers still return `{items}` without `next_cursor` (predictions list has it); `POST /predictions` returns 200 (codebase convention); `cmd/probe` hardcodes `127.0.0.1:50051`.
- Verification gates from the previous agent: `gofmt -l .` clean, `go build ./...` pass, `go vet ./...` pass, `go test ./...` pass.
- The previous agent session (`ses_da49cc993ffexkPCdIVLBTdKAX`, "Execution skill instructions") reached ~139k tokens in its last request (well under a 200k context) but then stopped with an OpenCode **free usage limit** error. It was not at 100% context; it was blocked by the free-model quota. Do not resume that session. This is a fresh session.
- `PutraTrade` is **not a git repository**. Do not initialize one unless the plan asks for it.
- Postgres is **not currently running** and Docker Desktop is unavailable. A local PostgreSQL 15 installer exists at `%USERPROFILE%\postgresql-15.4-1-windows-x64.exe`; the `.env` points at `host=localhost port=5433 dbname=putratrade user=postgres`. Start/configure a local instance on 5433 if you need integration tests. Unit tests do not need a live DB.

## What is already implemented (do not redo)

- `db/migrations/00001`–`00005`, `00015` (schema + seed; YTL skipped per `[OPEN] #4`)
- `db/queries/users.sql`, `instruments.sql`, `market_bars.sql`, `glossary.sql`
- `internal/store/{user,instrument,market_bar,glossary}.go` + `store.go` (ExecTx, MapError, no-`Get` getters, `Create*` mutations, `*Record` converters)
- `internal/auth` (Register/Login/Me/ValidateToken, bcrypt, JWT HS256) + tests
- `internal/instrument` (List/ByTicker/BarsInRange/LatestMarketBar, `barSource` hook, `IngestBars` intentionally not implemented — optional Phase 9) + tests
- `internal/glossary` (List/Get) + tests
- `internal/api/putratrade/{router,auth,instruments,glossary}.go` (routes under `/api/v1`, JWT middleware, DTOs, converters)
- `internal/api/request` (Decode, QueryDate), `internal/api/response`, `internal/api/failure`, `internal/errs`, `internal/config`
- `sqlc.yaml` with the skill's type overrides; `cmd/main.go` wires store + auth + instrument + glossary

## Known deviations from the plan (fix or account for)

1. `internal/store/database/random_table.sql.go` is a stale generated file left by Phase 0; sqlc does not prune it. It still compiles. Remove it only if it is not referenced and is not regenerated by `sqlc generate`; never hand-edit generated code.
2. `instrument.Manager` declares `barSource`/`FetchBars` but `IngestBars` is unimplemented. The plan marks market-bar ingestion optional/Phase 9. Implement it in Phase 9 when predictions need bars, or leave it if explicitly out of scope.
3. Phase 1 list handlers return `{items: [...]}` without `next_cursor`. The plan's list envelope is `{items, next_cursor}` with keyset pagination. Fix these three Phase 1 list responses (or add the cursor field now) before/while starting Phase 2, and keep pagination keyset-based, never `OFFSET`.
4. Register/login return `200` with `{user, token}` instead of `201`. The plan does not mandate a status code; acceptable unless you decide otherwise.
5. `request.QueryDate` was added in Phase 1 for bars; keep it.

## Remaining work — Section 13, bottom-up, in order

Each phase ends with: `sqlc generate` (if queries changed), `go build ./...`, `go vet ./...`, `go test ./...`. Do not start a phase until the previous gate passes.

- **Phase 2 — ML model registry**: `proto/shipment.proto` (verbatim copy of Section 6.1), generated `internal/mlclient/pb` via protoc (the exact command is in the skill), `internal/mlclient` (gRPC client, enum-by-name mapping, error mapping), local feature catalog seed, migrations `00006`–`00007`, `model.Manager` + `/models` and `/instruments/{ticker}/model`.
- **Phase 3 — Predictions**: migrations `00008`–`00009`, `Predict` RPC, `internal/features` builder + market-bar ingestion (pulled forward from Phase 9 because predictions need bars), `prediction.Manager` with full ML response validation and transactional prediction+SHAP+audit write, `/predictions*` and `/instruments/{ticker}/predictions/latest`.
- **Phase 4 — Audit log API**: `auditlog.Manager` + `/action-logs*`.
- **Phase 5 — Decisions**: migration `00011`, rule engine, no-op executor, `/predictions/{id}/decisions`, `/decisions*`.
- **Phase 6 — News**: migration `00010`, `news.Manager`, provider interface + fixture/noop adapter, `/news*`, `/instruments/{ticker}/news`.
- **Phase 7 — Tool gateway**: migration `00013`, `internal/agent/gateway` (registry, pipeline, evidence envelopes, all 11 v1 tools, gateway tests including `get_news` only emitting `news_context`).
- **Phase 8 — Agent**: migrations `00012`, `00014`; `internal/llm` interface + first provider adapter; `agent.Manager` (sessions, SendMessage, Explain), versioned system prompt, `/agent/*`.
- **Phase 9 — Hardening**: rate limits, prompt-injection tests, load-test `/predictions`, optional `marketsrc` + `IngestBars`, optional SSE streaming, Dockerfile/compose, README run instructions.

Product rules P1–P9 and the layer rules in Section 2.2 are enforceable. Never let a handler import `database`/`pgx`; never let a manager import `database.*`; never leak sqlc/pb/LLM/DB errors to clients; convert at the store boundary; accept interfaces and return structs; tool gateway only through manager consumer interfaces.

## Working method

- Use the **goose** and **sqlc** skills in `.opencode/skills/`; never hand-edit generated files.
- Follow the phase order. Use subagents for well-scoped chunks if useful, but verify every gate yourself.
- Keep the build/test green continuously. Report the final gate results and any remaining `[OPEN]` decisions.
- If you need a product decision that the plan leaves `[OPEN]`, implement the stated default behind an interface and note it; do not invent product behavior.
