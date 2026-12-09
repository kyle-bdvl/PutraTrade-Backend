---
name: sqlc
description: Guide for writing SQL queries and generating type-safe Go code using sqlc (local mode, no cloud). Use when creating or modifying SQL query files in db/queries/, configuring sqlc.yaml, running sqlc generate, working with generated dialect-specific database code under internal/store/<dialect>/database, writing repository methods in internal/store or internal/store/postgres, writing queries with annotations (:one, :many, :exec, etc.), using transactions with generated code, or troubleshooting sqlc compilation errors.
---

# sqlc — Type-Safe Go from SQL

## Project Conventions

| Item           | Path                                     |
|----------------|------------------------------------------|
| Config         | `sqlc.yaml` (project root)               |
| Schema source  | `db/migrations/` (goose migration files) |
| Query files    | `db/queries/*.sql` (one file per domain) |
| Generated code | `internal/store/postgres/database/` (never edit manually) |
| Repository API | `internal/store/`                         |
| Postgres impl  | `internal/store/postgres/`                |

## sqlc.yaml Configuration

```yaml
version: "2"
sql:
  - engine: "postgresql"
    queries: "db/queries"
    schema: "db/migrations"
    gen:
      go:
        package: "database"
        out: "internal/store/postgres/database"
        sql_package: "pgx/v5"
        emit_json_tags: true
        emit_interface: true
        emit_empty_slices: true
        json_tags_case_style: "snake"
        overrides:
          - db_type: "uuid"
            go_type:
              import: "github.com/google/uuid"
              type: "UUID"
          - db_type: "text"
            nullable: true
            go_type:
              type: "string"
              pointer: true
          - db_type: "integer"
            nullable: true
            go_type:
              type: "int32"
              pointer: true
          - db_type: "jsonb"
            go_type:
              import: "encoding/json"
              type: "RawMessage"
          - db_type: "timestamptz"
            go_type:
              import: "time"
              type: "Time"
```

Key config options:

- `schema: "db/migrations"` — point to goose migrations directory, sqlc parses `-- +goose Up` blocks and ignores `-- +goose Down`
- `sql_package: "pgx/v5"` — generates code compatible with `jackc/pgx/v5`. **Note:** `pgx/v5` has implicit support for prepared statements, so `emit_prepared_queries: true` is not required.
- `emit_interface: true` — generates a `Querier` interface for mocking in tests
- `emit_json_tags: true` — adds `json:"column_name"` tags to generated structs
- `emit_empty_slices: true` — `:many` queries return `[]T{}` instead of `nil`
- `overrides` — prefer standard Go/application types (`uuid.UUID`, `time.Time`, `json.RawMessage`, nullable pointers) so repository code does not need a pgtype conversion layer

For the full list of `gen.go` configuration options, see [references/config-options.md](references/config-options.md).

## Repository and Type Boundaries

- Keep generated sqlc code dialect-specific, e.g. `internal/store/postgres/database`.
- Keep the app-facing repository contract in `internal/store`.
- Keep the Postgres implementation in `internal/store/postgres`.
- Do not leak `pgtype.*` or generated query params into app-facing repository interfaces unless there is a clear reason.
- Configure type overrides before writing conversion helpers. A small override block is usually cheaper and cleaner than maintaining field-by-field conversions.
- Still keep a repository layer even when generated types are clean. Transactions, error mapping, and multi-query methods belong above raw generated queries.
- For deletes or updates that must distinguish "not found", use `:execrows` and map `0` affected rows to the repository error.
- Route database errors through one mapper such as `mapError`, even before all mappings exist. Later, unique violations can map to an app error such as `ErrConflict`.

## Writing Queries

Each query requires an annotation comment: `-- name: <FunctionName> <command>`

### Query File Example (`db/queries/users.sql`)

```sql
-- name: GetUser :one
SELECT * FROM users
WHERE id = $1
LIMIT 1;

-- name: ListUsers :many
SELECT * FROM users
ORDER BY created_at DESC;

-- name: CreateUser :one
INSERT INTO users (email, name)
VALUES ($1, $2)
RETURNING *;

-- name: UpdateUser :execrows
UPDATE users
SET name = $2, email = $3, updated_at = now()
WHERE id = $1;

-- name: DeleteUser :execrows
DELETE FROM users
WHERE id = $1;

-- name: CountUsers :one
SELECT count(*) FROM users;
```

### Query Annotations

| Annotation    | Returns                 | Use Case                              |
|---------------|-------------------------|---------------------------------------|
| `:one`        | Single struct           | SELECT single row, INSERT...RETURNING |
| `:many`       | Slice of structs        | SELECT multiple rows                  |
| `:exec`       | `error` only            | UPDATE, DELETE with no return         |
| `:execrows`   | `int64` (affected rows) | UPDATE/DELETE needing row count       |
| `:execresult` | `pgconn.CommandTag`     | Need full result metadata             |
| `:batchexec`  | Batch object            | Batch execute (pgx only)              |
| `:batchone`   | Batch object            | Batch single-row queries (pgx only)   |
| `:batchmany`  | Batch object            | Batch multi-row queries (pgx only)    |
| `:copyfrom`   | `int64` (rows copied)   | Bulk insert via COPY (pgx only)       |

### Named and Nullable Parameters

sqlc infers parameter names, but sometimes you need explicit control, especially for `UPDATE` or `INSERT` statements with many fields.

- **`sqlc.arg('name')` or `@name`**: Forces the generated parameter struct field to be named `Name`.
- **`sqlc.narg('name')`**: Forces the parameter to be nullable (e.g., `pgtype.Text`), overriding sqlc's inference. There is no `@` shorthand for `narg`.

```sql
-- name: UpdateAuthor :one
UPDATE author
SET 
  name = coalesce(sqlc.narg('name'), name),
  bio = coalesce(sqlc.narg('bio'), bio)
WHERE id = @id
RETURNING *;
```

## Generating Code

```bash
# Generate Go code from SQL
sqlc generate

# Check for SQL errors without generating
sqlc compile

# Preview what would change
sqlc diff
```

After `sqlc generate`, the following files appear in `internal/store/postgres/database/`:

| File         | Contents                                                |
|--------------|---------------------------------------------------------|
| `db.go`      | `DBTX` interface, `Queries` struct, `New()`, `WithTx()` |
| `models.go`  | Go structs from schema (singularized table names)       |
| `*.sql.go`   | One file per query file with generated methods          |
| `querier.go` | `Querier` interface (when `emit_interface: true`)       |

**Never edit generated files.** Change the SQL or config, then re-run `sqlc generate`.

## Using Generated Code

### Basic Usage

```go
import "yourmodule/internal/store/postgres/database"

// With a *pgxpool.Pool
queries := database.New(pool)

// Single row
user, err := queries.GetUser(ctx, userID)

// Multiple rows
users, err := queries.ListUsers(ctx)

// Insert returning
newUser, err := queries.CreateUser(ctx, database.CreateUserParams{
    Email: "user@example.com",
    Name:  "Jane Doe",
})
```

### Transactions

Use `WithTx` to associate queries with a transaction:

```go
func transferCredits(ctx context.Context, pool *pgxpool.Pool, fromID, toID int64, amount int32) error {
    tx, err := pool.Begin(ctx)
    if err != nil {
        return err
    }
    defer tx.Rollback(ctx)

    qtx := database.New(pool).WithTx(tx)

    // All queries here run within the same transaction
    if _, err := qtx.DeductCredits(ctx, database.DeductCreditsParams{
        ID: fromID, Amount: amount,
    }); err != nil {
        return err
    }
    if _, err := qtx.AddCredits(ctx, database.AddCreditsParams{
        ID: toID, Amount: amount,
    }); err != nil {
        return err
    }

    return tx.Commit(ctx)
}
```

### Testing with the Querier Interface

When `emit_interface: true`, a `Querier` interface is generated. Use it for dependency injection:

```go
type Service struct {
    q database.Querier
}

func NewService(q database.Querier) *Service {
    return &Service{q: q}
}
```

## Struct Generation Behavior

- Table `users` → struct `User` (singularized)
- Without overrides, column `created_at TIMESTAMPTZ` can generate pgx wrapper types such as `pgtype.Timestamptz`
- With overrides, prefer `time.Time`, `uuid.UUID`, `json.RawMessage`, and pointers for nullable scalar fields
- Query-specific params generate a `<QueryName>Params` struct when >1 parameter

## Workflow Summary

1. Write schema migration in `db/migrations/` (see goose-migrations skill)
2. Write query in `db/queries/<domain>.sql` with annotation comments
3. Run `sqlc compile` to check for errors
4. Run `sqlc generate` to produce Go code in `internal/store/postgres/database/`
5. Use generated code inside the dialect implementation; expose app-facing methods through `internal/store`
