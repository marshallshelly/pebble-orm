# PostgreSQL Features

<em>The types that make PostgreSQL worth it — JSONB, arrays, tsvector, point — as plain struct fields.</em>

Four models exercising PostgreSQL-native column types. Everything round-trips through the ordinary `Insert`/`Select` builders; no special-case APIs to learn.

## Run

```bash
createdb pebble_postgresql
export DATABASE_URL="postgres://localhost:5432/pebble_postgresql?sslmode=disable"

cd examples/postgresql
pebble generate --name initial_schema --models ./internal/models
pebble migrate up --all --db "$DATABASE_URL"
go run cmd/postgresql/main.go
```

## What it shows

| Type | Struct field | Tag |
|------|-------------|-----|
| JSONB | `Metadata map[string]any` | `po:"metadata,jsonb"` |
| Text array | `Tags []string` | `po:"tags,text[]"` |
| Integer array | `Prices []int` | `po:"prices,integer[]"` |
| Full-text search | `SearchVec pgtype.TSVector` | `po:"search_vec,tsvector"` |
| Geometric point | `Coords pgtype.Point` | `po:"coords,point"` |

## JSONB in, JSONB out

A `map[string]any` marshals on insert and scans back on select:

```go
doc := models.Document{
    Title:   "PostgreSQL Guide",
    Content: "Complete guide to PostgreSQL features",
    Metadata: map[string]any{
        "author": "John Doe",
        "tags":   []string{"database", "postgresql"},
        "views":  1000,
    },
}

result, err := builder.Insert[models.Document](qb).
    Values(doc).
    Returning("*").
    ExecReturning(ctx)
// result[0].Metadata is the map, round-tripped
```

For a typed alternative, point a struct at the column instead — see the root README's JSONB section. For filtering on JSONB contents (`metadata->>'author' = ...`), drop to raw SQL.

## Arrays

Plain slices work in every pgx exec mode, including `simple_protocol` behind PgBouncer, where pgx decodes the text form (`{Monday,Tuesday}`) itself:

```go
schedule := models.Schedule{
    Name: "Work Week",
    Days: []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday"},
}
```

## Full-text search and geometry

The example stores a `tsvector` column and a `point` column, using pgx's own types: pgx reads both in binary format, which a `string` field can't hold (`pgtype.Point{P: pgtype.Vec2{X: 37.7749, Y: -122.4194}, Valid: true}`). Populating the search vector and querying with `@@`, `<->`, `&&` etc. is raw-SQL territory — the column types are the ORM's job, the operators are PostgreSQL's.

<details>
<summary><strong>Expected output</strong></summary>

```
=== PostgreSQL Features Example ===
✅ Connected to database

--- Example 1: JSONB (JSON Binary) ---
✅ Created document with JSONB metadata
  Title: PostgreSQL Guide
  Metadata: map[author:John Doe tags:[database postgresql] views:1000]

--- Example 2: PostgreSQL Arrays ---
✅ Created document with tags array
✅ Created product with prices array

--- Example 2b: PgBouncer-Compatible Arrays ---
✅ Created schedule with PgBouncer-compatible array
  Days: [Monday Tuesday Wednesday Thursday Friday]

--- Example 3: Full-Text Search ---
✅ Full-text search uses tsvector and tsquery

--- Example 4: Geometric Types ---
✅ Created location with geometric point
  Coords: (37.7749,-122.4194)

✅ All PostgreSQL feature examples completed!
```

</details>
