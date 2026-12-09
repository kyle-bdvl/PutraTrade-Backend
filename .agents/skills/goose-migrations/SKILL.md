---
name: goose-migrations
description: Guide for creating and managing PostgreSQL database migrations using pressly/goose. Use when creating new migration files, writing schema changes (CREATE TABLE, ALTER TABLE, indexes, functions, triggers), running migrations up/down, checking migration status, or troubleshooting migration issues. Also use when asked about database schema evolution, rollback strategies, or migration best practices.
---

# Goose Migrations

## Project Conventions

- Migration files live in `db/migrations/`
- Use **zero-padded sequential numbering**: `00001_create_users.sql`, `00002_add_email_index.sql`
- Zero-padding is **critical** — sqlc parses migrations in lexicographic order, so `10_foo.sql` would sort before `9_bar.sql` without padding

## Creating a Migration

```bash
goose -dir db/migrations create <descriptive_name> sql
```

This creates a timestamped file. Rename to sequential format if the team uses sequential numbering:

```plaintext
db/migrations/00001_create_users.sql
```

## Migration File Template

```sql
-- +goose Up
CREATE TABLE users (
    id         BIGSERIAL    PRIMARY KEY,
    email      TEXT         NOT NULL UNIQUE,
    name       TEXT         NOT NULL,
    created_at TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ  NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE IF EXISTS users;
```

## Annotations Reference

All annotations are case-insensitive, must start at column 0 (no leading whitespace), and are prefixed with `-- +goose`.

| Annotation                 | Required | Purpose                                                            |
|----------------------------|----------|--------------------------------------------------------------------|
| `-- +goose Up`             | **Yes**  | Marks the start of up migration statements                         |
| `-- +goose Down`           | No       | Marks the start of down migration statements (must come after Up)  |
| `-- +goose StatementBegin` | No       | Start of a multi-statement block (for functions, procedures, etc.) |
| `-- +goose StatementEnd`   | No       | End of a multi-statement block                                     |
| `-- +goose NO TRANSACTION` | No       | Run all statements outside a transaction                           |
| `-- +goose ENVSUB ON`      | No       | Enable environment variable substitution                           |
| `-- +goose ENVSUB OFF`     | No       | Disable environment variable substitution                          |

## Complex Statements (Functions, Triggers)

Wrap PL/pgSQL functions with `StatementBegin`/`StatementEnd` because they contain internal semicolons:

```sql
-- +goose Up
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION update_updated_at()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER set_updated_at
    BEFORE UPDATE ON users
    FOR EACH ROW
    EXECUTE FUNCTION update_updated_at();

-- +goose Down
DROP TRIGGER IF EXISTS set_updated_at ON users;
DROP FUNCTION IF EXISTS update_updated_at();
```

## No-Transaction Migrations

Some DDL statements cannot run inside a transaction block. Place `-- +goose NO TRANSACTION` at the top:

```sql
-- +goose NO TRANSACTION

-- +goose Up
CREATE INDEX CONCURRENTLY idx_users_email ON users (email);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS idx_users_email;
```

## Environment Variable Substitution

```sql
-- +goose ENVSUB ON
-- +goose Up
CREATE ROLE ${DB_APP_USER} WITH LOGIN PASSWORD '${DB_APP_PASSWORD}';
-- +goose ENVSUB OFF
```

Supported expansions: `${VAR}`, `$VAR`, `${VAR:-default}`, `${VAR-default}`.

## CLI Quick Reference

All commands follow the pattern:

```bash
goose -dir db/migrations postgres "$DATABASE_URL" <command>
```

Or set environment variables `GOOSE_DRIVER=postgres` and `GOOSE_DBSTRING="$DATABASE_URL"`.

| Command                 | Description                                 |
|-------------------------|---------------------------------------------|
| `goose up`              | Apply all pending migrations                |
| `goose up-by-one`       | Apply the next pending migration only       |
| `goose up-to VERSION`   | Migrate up to a specific version            |
| `goose down`            | Roll back the most recent migration         |
| `goose down-to VERSION` | Roll back to a specific version             |
| `goose redo`            | Roll back and re-apply the latest migration |
| `goose reset`           | Roll back all migrations                    |
| `goose status`          | Print migration status for the current DB   |
| `goose version`         | Print the current DB schema version         |
| `goose create NAME sql` | Create a new SQL migration file             |
| `goose fix`             | Convert timestamps to sequential ordering   |

## Common Gotchas

1. **No leading whitespace on annotations** — `-- +goose Up` is invalid, `-- +goose Up` is valid
2. **Down must come after Up** — placing `-- +goose Down` before `-- +goose Up` is invalid
3. **Semicolons split statements** — each SQL statement must end with `;`. Complex statements containing internal semicolons need `StatementBegin`/`StatementEnd`
4. **Zero-pad filenames** — `001_init.sql` not `1_init.sql`, otherwise sqlc will parse them in wrong order
5. **Always write a Down migration** — even if it's just a comment explaining why rollback isn't possible, for documentation purposes
