# sqlc `gen.go` Configuration Options

Full reference for the `gen.go` section in `sqlc.yaml`. Only options relevant to Go + PostgreSQL + pgx/v5 are listed.

## Core Options

| Option        | Type   | Default           | Description                                                   |
|---------------|--------|-------------------|---------------------------------------------------------------|
| `package`     | string | basename of `out` | Go package name for generated code                            |
| `out`         | string | required          | Output directory for generated files                          |
| `sql_package` | string | `database/sql`    | Driver package: `pgx/v4`, `pgx/v5`, or `database/sql`         |
| `sql_driver`  | string | none              | Required only for `:copyfrom`. E.g. `github.com/jackc/pgx/v5` |

## Struct & Tag Options

| Option                   | Type     | Default  | Description                                                      |
|--------------------------|----------|----------|------------------------------------------------------------------|
| `emit_json_tags`         | bool     | false    | Add `json:"column_name"` tags to struct fields                   |
| `emit_db_tags`           | bool     | false    | Add `db:"column_name"` tags to struct fields                     |
| `json_tags_case_style`   | string   | `none`   | `camel`, `pascal`, `snake`, or `none` (uses DB column name)      |
| `json_tags_id_uppercase` | bool     | false    | If true, `id` in JSON tags becomes `ID` instead of `id`          |
| `emit_exact_table_names` | bool     | false    | If true, struct names mirror table names without singularization |
| `initialisms`            | []string | `["id"]` | Initialisms to uppercase (e.g., `app_id` → `AppID`)              |

## Code Generation Options

| Option                          | Type | Default | Description                                            |
|---------------------------------|------|---------|--------------------------------------------------------|
| `emit_interface`                | bool | false   | Generate a `Querier` interface for the query methods   |
| `emit_empty_slices`             | bool | false   | `:many` returns `[]T{}` instead of `nil` when no rows  |
| `emit_prepared_queries`         | bool | false   | Include support for prepared statements                |
| `emit_exported_queries`         | bool | false   | Export raw SQL strings for use in other packages       |
| `emit_sql_as_comment`           | bool | false   | Add SQL as code comments above generated functions     |
| `emit_methods_with_db_argument` | bool | false   | Methods accept `DBTX` arg instead of storing on struct |

## Pointer & Null Options

| Option                         | Type | Default | Description                                                 |
|--------------------------------|------|---------|-------------------------------------------------------------|
| `emit_result_struct_pointers`  | bool | false   | Return query results as `*Struct` instead of `Struct`       |
| `emit_params_struct_pointers`  | bool | false   | Accept params as `*Params` instead of `Params`              |
| `emit_pointers_for_null_types` | bool | false   | Use `*string` instead of `pgtype.Text` for nullable columns |

## File Naming Options

| Option                      | Type   | Default       | Description                                  |
|-----------------------------|--------|---------------|----------------------------------------------|
| `output_batch_file_name`    | string | `batch.go`    | Name of the generated batch file             |
| `output_db_file_name`       | string | `db.go`       | Name of the generated DB file                |
| `output_models_file_name`   | string | `models.go`   | Name of the generated models file            |
| `output_querier_file_name`  | string | `querier.go`  | Name of the generated querier interface file |
| `output_copyfrom_file_name` | string | `copyfrom.go` | Name of the generated copyfrom file          |
| `output_files_suffix`       | string | `.sql.go`     | Suffix for generated query files             |

## Miscellaneous

| Option                   | Type   | Default | Description                                          |
|--------------------------|--------|---------|------------------------------------------------------|
| `build_tags`             | string | none    | Add `//go:build <tags>` directive to generated files |
| `omit_unused_structs`    | bool   | false   | Skip generating structs not referenced by any query  |
| `emit_enum_valid_method` | bool   | false   | Generate `Valid()` method on enum types              |
| `emit_all_enum_values`   | bool   | false   | Generate function returning all valid enum values    |

## Type Overrides

Use `overrides` to keep generated code close to application types and avoid routine conversion from pgx wrapper types.

Common overrides for this project:

```yaml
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
  - db_type: "jsonb"
    go_type:
      import: "encoding/json"
      type: "RawMessage"
  - db_type: "timestamptz"
    go_type:
      import: "time"
      type: "Time"
```

Use a `column` override when a db-type override does not apply cleanly to one column:

```yaml
overrides:
  - column: "providers.discovery_interval_seconds"
    go_type:
      type: "int32"
      pointer: true
```

## Recommended Config for This Project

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
        omit_unused_structs: true
```
