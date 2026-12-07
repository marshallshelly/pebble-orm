//go:build integration
// +build integration

package pebbleorm_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/marshallshelly/pebble-orm/pkg/builder"
	"github.com/marshallshelly/pebble-orm/pkg/migration"
	"github.com/marshallshelly/pebble-orm/pkg/registry"
	"github.com/marshallshelly/pebble-orm/pkg/schema"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// Test models
type User struct {
	ID        int       `po:"id,primaryKey,serial"`
	Name      string    `po:"name,varchar(100),notNull"`
	Email     string    `po:"email,varchar(255),unique,notNull"`
	Age       int       `po:"age,integer"`
	Active    bool      `po:"active,boolean,default(true)"`
	CreatedAt time.Time `po:"created_at,timestamp,default(NOW())"`
}

type Post struct {
	ID      int      `po:"id,primaryKey,serial"`
	Title   string   `po:"title,varchar(255),notNull"`
	Content string   `po:"content,text"`
	UserID  int      `po:"user_id,integer,notNull"`
	Tags    []string `po:"tags,text[]"`
}

type UserProfile struct {
	ID       int            `po:"id,primaryKey,serial"`
	UserID   int            `po:"user_id,integer,notNull,unique"`
	Bio      string         `po:"bio,text"`
	Metadata map[string]any `po:"metadata,jsonb"`
}

// setupTestDB creates a PostgreSQL container and returns connection details
func setupTestDB(t *testing.T) (*postgres.PostgresContainer, string, func()) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(ctx,
		"postgres:alpine",
		postgres.WithDatabase("testdb"),
		postgres.WithUsername("testuser"),
		postgres.WithPassword("testpass"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(60*time.Second)),
	)
	if err != nil {
		t.Fatalf("Failed to start PostgreSQL container: %v", err)
	}

	connStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("Failed to get connection string: %v", err)
	}

	cleanup := func() {
		if err := pgContainer.Terminate(ctx); err != nil {
			t.Logf("Failed to terminate container: %v", err)
		}
	}

	return pgContainer, connStr, cleanup
}

// createTestSchema creates the test schema using Pebble ORM's migration system
func createTestSchema(t *testing.T, pool *pgxpool.Pool) {
	ctx := context.Background()

	// Register all test models
	if err := registry.Register(User{}); err != nil {
		t.Fatalf("Failed to register User: %v", err)
	}
	if err := registry.Register(Post{}); err != nil {
		t.Fatalf("Failed to register Post: %v", err)
	}
	if err := registry.Register(UserProfile{}); err != nil {
		t.Fatalf("Failed to register UserProfile: %v", err)
	}

	// Get code schema from registered models
	codeSchema := registry.AllTables()

	// Create migration executor
	executor := migration.NewExecutor(pool, "./test_migrations")

	// Initialize schema_migrations table
	if err := executor.Initialize(ctx); err != nil {
		t.Fatalf("Failed to initialize migrations: %v", err)
	}

	// Introspect current database (should be empty)
	introspector := migration.NewIntrospector(pool)
	dbSchema, err := introspector.IntrospectSchema(ctx)
	if err != nil {
		t.Fatalf("Failed to introspect schema: %v", err)
	}

	// Compare schemas to get diff
	differ := migration.NewDiffer()
	diff := differ.Compare(codeSchema, dbSchema)

	if diff.HasChanges() {
		// Generate migration SQL
		planner := migration.NewPlanner()
		upSQL, _ := planner.GenerateMigration(diff)

		// Execute the up migration directly (no need for file generation in tests)
		if _, err := pool.Exec(ctx, upSQL); err != nil {
			t.Fatalf("Failed to execute migration: %v\n%s", err, upSQL)
		}

		t.Logf("Created test schema using Pebble ORM migrations ✅")
	}
}

func TestIntegration_BasicCRUD(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()

	// Connect to database
	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("Failed to connect: %v", err)
	}
	defer runtimeDB.Close()

	// Create schema (this also registers models)
	createTestSchema(t, runtimeDB)

	// Create DB instance
	qb := runtimeDB

	// Test INSERT
	t.Run("INSERT", func(t *testing.T) {
		newUser := User{
			Name:  "John Doe",
			Email: "john@example.com",
			Age:   30,
		}

		insertedUsers, err := builder.Insert[User](qb).
			Values(newUser).
			Returning("*").
			ExecReturning(ctx)

		if err != nil {
			t.Fatalf("Failed to insert user: %v", err)
		}

		if len(insertedUsers) != 1 {
			t.Fatalf("Expected 1 user, got %d", len(insertedUsers))
		}

		if insertedUsers[0].Name != "John Doe" {
			t.Errorf("Expected name 'John Doe', got '%s'", insertedUsers[0].Name)
		}
	})

	// Test SELECT
	t.Run("SELECT", func(t *testing.T) {
		users, err := builder.Select[User](qb).
			Where(builder.Eq("email", "john@example.com")).
			All(ctx)

		if err != nil {
			t.Fatalf("Failed to select user: %v", err)
		}

		if len(users) != 1 {
			t.Fatalf("Expected 1 user, got %d", len(users))
		}

		if users[0].Email != "john@example.com" {
			t.Errorf("Expected email 'john@example.com', got '%s'", users[0].Email)
		}
	})

	// Test UPDATE
	t.Run("UPDATE", func(t *testing.T) {
		count, err := builder.Update[User](qb).
			Set("age", 31).
			Where(builder.Eq("email", "john@example.com")).
			Exec(ctx)

		if err != nil {
			t.Fatalf("Failed to update user: %v", err)
		}

		if count != 1 {
			t.Errorf("Expected 1 row updated, got %d", count)
		}

		// Verify update
		updatedUsers, err := builder.Select[User](qb).
			Where(builder.Eq("email", "john@example.com")).
			All(ctx)

		if err != nil {
			t.Fatalf("Failed to select user after update: %v", err)
		}

		if len(updatedUsers) != 1 {
			t.Fatalf("Expected 1 user after update, got %d", len(updatedUsers))
		}

		if updatedUsers[0].Age != 31 {
			t.Errorf("Expected age 31, got %d", updatedUsers[0].Age)
		}
	})

	// Test DELETE
	t.Run("DELETE", func(t *testing.T) {
		count, err := builder.Delete[User](qb).
			Where(builder.Eq("email", "john@example.com")).
			Exec(ctx)

		if err != nil {
			t.Fatalf("Failed to delete user: %v", err)
		}

		if count != 1 {
			t.Errorf("Expected 1 row deleted, got %d", count)
		}

		// Verify deletion
		users, err := builder.Select[User](qb).
			Where(builder.Eq("email", "john@example.com")).
			All(ctx)

		if err != nil {
			t.Fatalf("Failed to select user after delete: %v", err)
		}

		if len(users) != 0 {
			t.Errorf("Expected 0 users, got %d", len(users))
		}
	})
}

func TestIntegration_PostgreSQLFeatures(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()

	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("Failed to connect: %v", err)
	}
	defer runtimeDB.Close()

	createTestSchema(t, runtimeDB)
	registry.Register(Post{})
	registry.Register(UserProfile{})

	qb := runtimeDB

	t.Run("Array operations", func(t *testing.T) {
		// Insert post with tags
		post := Post{
			Title:   "Getting Started with Go",
			Content: "This is a tutorial...",
			UserID:  1,
			Tags:    []string{"golang", "tutorial", "programming"},
		}

		posts, err := builder.Insert[Post](qb).
			Values(post).
			Returning("*").
			ExecReturning(ctx)

		if err != nil {
			t.Fatalf("Failed to insert post: %v", err)
		}

		// Query with array contains
		foundPosts, err := builder.Select[Post](qb).
			Where(builder.ArrayContains("tags", []string{"golang"})).
			All(ctx)

		if err != nil {
			t.Fatalf("Failed to query posts: %v", err)
		}

		if len(foundPosts) != 1 {
			t.Errorf("Expected 1 post, got %d", len(foundPosts))
		}

		if len(posts[0].Tags) != 3 {
			t.Errorf("Expected 3 tags, got %d", len(posts[0].Tags))
		}
	})

	t.Run("JSONB operations", func(t *testing.T) {
		// Insert user profile with metadata
		profile := UserProfile{
			UserID: 1,
			Bio:    "Software developer",
			Metadata: map[string]any{
				"premium":  true,
				"location": "New York",
				"skills":   []interface{}{"Go", "PostgreSQL", "Docker"},
			},
		}

		profiles, err := builder.Insert[UserProfile](qb).
			Values(profile).
			Returning("*").
			ExecReturning(ctx)

		if err != nil {
			t.Fatalf("Failed to insert profile: %v", err)
		}

		// Query with JSONB contains
		foundProfiles, err := builder.Select[UserProfile](qb).
			Where(builder.JSONBContains("metadata", `{"premium": true}`)).
			All(ctx)

		if err != nil {
			t.Fatalf("Failed to query profiles: %v", err)
		}

		if len(foundProfiles) != 1 {
			t.Errorf("Expected 1 profile, got %d", len(foundProfiles))
		}

		if profiles[0].Metadata["premium"] != true {
			t.Errorf("Expected premium to be true")
		}
	})
}

func TestIntegration_Transactions(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()

	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("Failed to connect: %v", err)
	}
	defer runtimeDB.Close()

	createTestSchema(t, runtimeDB)
	registry.Register(User{})

	qb := runtimeDB

	t.Run("Commit transaction", func(t *testing.T) {
		tx, err := qb.Begin(ctx)
		if err != nil {
			t.Fatalf("Failed to begin transaction: %v", err)
		}

		// Insert user in transaction
		user := User{
			Name:  "Jane Doe",
			Email: "jane@example.com",
			Age:   25,
		}

		_, err = builder.Insert[User](tx).
			Values(user).
			Exec(ctx)

		if err != nil {
			t.Fatalf("Failed to insert in transaction: %v", err)
		}

		// Commit
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("Failed to commit: %v", err)
		}

		// Verify user exists
		users, _ := builder.Select[User](qb).
			Where(builder.Eq("email", "jane@example.com")).
			All(ctx)

		if len(users) != 1 {
			t.Errorf("Expected 1 user after commit, got %d", len(users))
		}
	})

	t.Run("Rollback transaction", func(t *testing.T) {
		tx, err := qb.Begin(ctx)
		if err != nil {
			t.Fatalf("Failed to begin transaction: %v", err)
		}
		defer tx.Rollback(ctx)

		// Insert user in transaction
		user := User{
			Name:  "Bob Smith",
			Email: "bob@example.com",
			Age:   35,
		}

		_, err = builder.Insert[User](tx).
			Values(user).
			Exec(ctx)

		if err != nil {
			t.Fatalf("Failed to insert in transaction: %v", err)
		}

		// Rollback (via defer)

		// Verify user doesn't exist
		users, _ := builder.Select[User](qb).
			Where(builder.Eq("email", "bob@example.com")).
			All(ctx)

		if len(users) != 0 {
			t.Errorf("Expected 0 users after rollback, got %d", len(users))
		}
	})
}

func TestIntegration_ComplexQueries(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()

	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("Failed to connect: %v", err)
	}
	defer runtimeDB.Close()

	createTestSchema(t, runtimeDB)
	registry.Register(User{})

	qb := runtimeDB

	// Insert test data
	users := []User{
		{Name: "Alice", Email: "alice@example.com", Age: 25, Active: true},
		{Name: "Bob", Email: "bob@example.com", Age: 30, Active: true},
		{Name: "Charlie", Email: "charlie@example.com", Age: 35, Active: false},
		{Name: "Diana", Email: "diana@example.com", Age: 28, Active: true},
	}

	for _, user := range users {
		_, _ = builder.Insert[User](qb).Values(user).Exec(ctx)
	}
	// Charlie's Active:false is omitted from INSERT (zero value on a defaulted
	// column, by design), so persist the inactive state explicitly via UPDATE,
	// which does not skip zero values.
	if _, err := builder.Update[User](qb).Set("active", false).Where(builder.Eq("name", "Charlie")).Exec(ctx); err != nil {
		t.Fatalf("failed to deactivate Charlie: %v", err)
	}

	t.Run("Complex WHERE conditions", func(t *testing.T) {
		results, err := builder.Select[User](qb).
			Where(builder.Gt("age", 25)).
			Where(builder.Eq("active", true)).
			OrderByAsc("age").
			All(ctx)

		if err != nil {
			t.Fatalf("Failed to query: %v", err)
		}

		if len(results) != 2 { // Bob and Diana
			t.Errorf("Expected 2 users, got %d", len(results))
		}
	})

	t.Run("Aggregation with GROUP BY", func(t *testing.T) {
		type AgeStats struct {
			Active bool `po:"active"`
			Count  int  `po:"count"`
		}

		// Get count by active status
		_, err := builder.Select[User](qb).
			Columns("active", "COUNT(*) as count").
			GroupBy("active").
			OrderByAsc("active").
			All(ctx)

		if err != nil {
			t.Fatalf("Failed to aggregate: %v", err)
		}
	})

	t.Run("Pagination", func(t *testing.T) {
		results, err := builder.Select[User](qb).
			OrderByAsc("age").
			Limit(2).
			Offset(1).
			All(ctx)

		if err != nil {
			t.Fatalf("Failed to paginate: %v", err)
		}

		if len(results) != 2 {
			t.Errorf("Expected 2 users, got %d", len(results))
		}
	})
}

// TestIntegration_ArrayColumns checks that plain Go slices round-trip through
// array columns, including an element with a comma.
func TestIntegration_ArrayColumns(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()

	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("Failed to connect: %v", err)
	}
	defer runtimeDB.Close()

	type ScheduleItem struct {
		ID     int       `po:"id,primaryKey,serial"`
		Days   []string  `po:"days,text[]"`
		Counts []int32   `po:"counts,integer[]"`
		Rates  []float64 `po:"rates,double precision[]"`
		Flags  []bool    `po:"flags,boolean[]"`
	}

	if err := registry.Register(ScheduleItem{}); err != nil {
		t.Fatalf("Failed to register ScheduleItem: %v", err)
	}

	_, err = runtimeDB.Exec(ctx, `
		CREATE TABLE schedule_item (
			id serial PRIMARY KEY, days text[], counts integer[],
			rates double precision[], flags boolean[]
		)`)
	if err != nil {
		t.Fatalf("Failed to create table: %v", err)
	}

	qb := runtimeDB

	item := ScheduleItem{
		Days:   []string{"monday", "friday, with a comma"},
		Counts: []int32{1, 2, 3},
		Rates:  []float64{1.5, 2.25},
		Flags:  []bool{true, false},
	}

	returned, err := builder.Insert[ScheduleItem](qb).Values(item).Returning("*").ExecReturning(ctx)
	if err != nil {
		t.Fatalf("ExecReturning failed: %v", err)
	}
	if len(returned) != 1 || len(returned[0].Days) != 2 || returned[0].Days[1] != "friday, with a comma" {
		t.Errorf("ExecReturning: unexpected Days: %v", returned[0].Days)
	}

	fetched, err := builder.Select[ScheduleItem](qb).All(ctx)
	if err != nil {
		t.Fatalf("Select failed: %v", err)
	}
	if len(fetched) != 1 {
		t.Fatalf("Expected 1 row, got %d", len(fetched))
	}
	got := fetched[0]
	if len(got.Days) != 2 || got.Days[0] != "monday" || got.Days[1] != "friday, with a comma" {
		t.Errorf("Days: got %v", got.Days)
	}
	if len(got.Counts) != 3 || got.Counts[2] != 3 {
		t.Errorf("Counts: got %v", got.Counts)
	}
	if len(got.Rates) != 2 || got.Rates[1] != 2.25 {
		t.Errorf("Rates: got %v", got.Rates)
	}
	if len(got.Flags) != 2 || !got.Flags[0] || got.Flags[1] {
		t.Errorf("Flags: got %v", got.Flags)
	}
}

// TestIntegration_BulkInsertColumnAlignment is a regression test for the
// multi-row INSERT bug where per-row default-skipping could misalign values
// against the column list derived from row 0. Row 1 leaves a defaulted column
// zero while row 0 sets it; both must still land in the correct columns.
func TestIntegration_BulkInsertColumnAlignment(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer runtimeDB.Close()

	type Item struct {
		ID   int    `po:"id,primaryKey,serial"`
		Name string `po:"name,text,notNull"`
		Note string `po:"note,text,default('none')"`
	}
	if err := registry.Register(Item{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := runtimeDB.Exec(ctx,
		`CREATE TABLE item (id serial PRIMARY KEY, name text NOT NULL, note text DEFAULT 'none')`); err != nil {
		t.Fatalf("create: %v", err)
	}

	qb := runtimeDB
	// Row 0 sets Note (so "note" is in the column list); row 1 leaves it zero.
	got, err := builder.Insert[Item](qb).Values(
		Item{Name: "a", Note: "row0-note"},
		Item{Name: "b"},
	).Returning("*").ExecReturning(ctx)
	if err != nil {
		t.Fatalf("bulk insert: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(got))
	}
	byName := map[string]Item{got[0].Name: got[0], got[1].Name: got[1]}
	if byName["a"].Note != "row0-note" {
		t.Errorf("row a Note: got %q, want row0-note", byName["a"].Note)
	}
	// Row b leaves note zero, so it gets the column default, exactly as it
	// would inserted on its own, and nothing shifts into another column.
	if byName["b"].Name != "b" {
		t.Errorf("row b Name misaligned: got %q, want b", byName["b"].Name)
	}
	if byName["b"].Note != "none" {
		t.Errorf("row b Note: got %q, want the default none", byName["b"].Note)
	}
}

// TestIntegration_BatchInsertRowDefaults checks that a row stores the same
// values in a multi-row INSERT as alone, whichever row comes first. The column
// list used to come from row 0, so a zero there dropped the column for every
// later row: VAT, amounts and flags were stored as their defaults.
func TestIntegration_BatchInsertRowDefaults(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()
	ctx := context.Background()
	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer runtimeDB.Close()

	type Line struct {
		ID       int             `po:"id,primaryKey,serial"`
		Batch    string          `po:"batch,text,notNull"`
		Name     string          `po:"name,text,notNull"`
		VAT      float64         `po:"vat,numeric(5,2),notNull,default(0)"`
		SleepIn  bool            `po:"sleep_in,boolean,notNull,default(false)"`
		Decision string          `po:"decision,text,notNull,default('')"`
		Detail   json.RawMessage `po:"detail,jsonb"`
	}
	if err := registry.Register(Line{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := runtimeDB.Exec(ctx, `CREATE TABLE line (id serial PRIMARY KEY, batch text NOT NULL, name text NOT NULL,
		vat numeric(5,2) NOT NULL DEFAULT 0, sleep_in boolean NOT NULL DEFAULT false, decision text NOT NULL DEFAULT '', detail jsonb,
		UNIQUE (batch, name))`); err != nil {
		t.Fatalf("create: %v", err)
	}
	qb := runtimeDB

	type stored struct {
		vat      float64
		sleepIn  bool
		decision string
		nullDet  bool
	}
	read := func(batch string) map[string]stored {
		rows, err := runtimeDB.Query(ctx, `SELECT name, vat::float8, sleep_in, decision, detail IS NULL FROM line WHERE batch = $1`, batch)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		out := map[string]stored{}
		for rows.Next() {
			var name string
			var s stored
			if err := rows.Scan(&name, &s.vat, &s.sleepIn, &s.decision, &s.nullDet); err != nil {
				t.Fatalf("scan: %v", err)
			}
			out[name] = s
		}
		return out
	}
	want := map[string]stored{
		"plain": {vat: 0, sleepIn: false, decision: "", nullDet: true},
		"set":   {vat: 20, sleepIn: true, decision: "include", nullDet: false},
	}
	lines := func(batch string, setFirst bool) []Line {
		plain := Line{Batch: batch, Name: "plain"}
		set := Line{Batch: batch, Name: "set", VAT: 20, SleepIn: true, Decision: "include", Detail: json.RawMessage(`{"k":1}`)}
		if setFirst {
			return []Line{set, plain}
		}
		return []Line{plain, set}
	}

	for _, setFirst := range []bool{false, true} {
		batch := fmt.Sprintf("pool-%v", setFirst)
		got, err := builder.Insert[Line](qb).Values(lines(batch, setFirst)...).OnConflictDoNothing("batch", "name").Returning("*").ExecReturning(ctx)
		if err != nil {
			t.Fatalf("%s: %v", batch, err)
		}
		if len(got) != 2 {
			t.Fatalf("%s: returned %d rows", batch, len(got))
		}
		if s := read(batch); !reflect.DeepEqual(s, want) {
			t.Errorf("%s stored %+v, want %+v", batch, s, want)
		}

		batch = fmt.Sprintf("tx-%v", setFirst)
		tx, err := qb.Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		if _, err := builder.Insert[Line](tx).Values(lines(batch, setFirst)...).Exec(ctx); err != nil {
			t.Fatalf("%s: %v", batch, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit: %v", err)
		}
		if s := read(batch); !reflect.DeepEqual(s, want) {
			t.Errorf("%s stored %+v, want %+v", batch, s, want)
		}
	}
}

// TestIntegration_EnumIntrospection verifies existing database enum types are
// visible to the introspector (regression for the bad pg_class join that made
// getEnumTypes always return zero rows).
func TestIntegration_EnumIntrospection(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer runtimeDB.Close()

	if _, err := runtimeDB.Exec(ctx, `
		CREATE TYPE order_status AS ENUM ('pending', 'active', 'completed');
		CREATE TABLE orders (id serial PRIMARY KEY, status order_status NOT NULL)`); err != nil {
		t.Fatalf("create: %v", err)
	}

	introspector := migration.NewIntrospector(runtimeDB)
	table, err := introspector.IntrospectTable(ctx, "orders")
	if err != nil {
		t.Fatalf("introspect: %v", err)
	}
	if len(table.EnumTypes) != 1 {
		t.Fatalf("expected 1 enum type, got %d: %+v", len(table.EnumTypes), table.EnumTypes)
	}
	et := table.EnumTypes[0]
	if et.Name != "order_status" || len(et.Values) != 3 || et.Values[0] != "pending" || et.Values[2] != "completed" {
		t.Errorf("enum mismatch: %+v", et)
	}
}

// TestIntegration_ManyToManyPreload is a regression test for junction PKs being
// scanned into bare interface{} (pgx int32) that never matched the struct's int
// keys, so manyToMany Preload silently returned empty slices.
func TestIntegration_ManyToManyPreload(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer runtimeDB.Close()

	type Role struct {
		ID   int    `po:"id,primaryKey,serial"`
		Name string `po:"name,text,notNull"`
	}
	type Account struct {
		ID    int    `po:"id,primaryKey,serial"`
		Name  string `po:"name,text,notNull"`
		Roles []Role `po:"-,manyToMany,joinTable(account_roles),foreignKey(account_id)"`
	}
	if err := registry.Register(Role{}); err != nil {
		t.Fatalf("register Role: %v", err)
	}
	if err := registry.Register(Account{}); err != nil {
		t.Fatalf("register Account: %v", err)
	}
	if _, err := runtimeDB.Exec(ctx, `
		CREATE TABLE account (id serial PRIMARY KEY, name text NOT NULL);
		CREATE TABLE role (id serial PRIMARY KEY, name text NOT NULL);
		CREATE TABLE account_roles (account_id integer NOT NULL, role_id integer NOT NULL);
		INSERT INTO account (id, name) VALUES (1, 'alice'), (2, 'bob');
		INSERT INTO role (id, name) VALUES (1, 'admin'), (2, 'editor'), (3, 'viewer');
		INSERT INTO account_roles (account_id, role_id) VALUES (1,1), (1,2), (2,3);`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	qb := runtimeDB
	accounts, err := builder.Select[Account](qb).OrderByAsc("id").Preload("Roles").All(ctx)
	if err != nil {
		t.Fatalf("preload: %v", err)
	}
	if len(accounts) != 2 {
		t.Fatalf("expected 2 accounts, got %d", len(accounts))
	}
	if len(accounts[0].Roles) != 2 {
		t.Errorf("alice: expected 2 roles, got %d (%+v)", len(accounts[0].Roles), accounts[0].Roles)
	}
	if len(accounts[1].Roles) != 1 || accounts[1].Roles[0].Name != "viewer" {
		t.Errorf("bob: expected [viewer], got %+v", accounts[1].Roles)
	}
}

// TestIntegration_NestedPreloadValueSlice is a regression test for nested
// preloads panicking when the intermediate hasMany field is a value slice
// ([]Post rather than []*Post).
func TestIntegration_NestedPreloadValueSlice(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer runtimeDB.Close()

	type Comment struct {
		ID     int    `po:"id,primaryKey,serial"`
		PostID int    `po:"post_id,integer,notNull"`
		Body   string `po:"body,text,notNull"`
	}
	type BlogPost struct {
		ID       int       `po:"id,primaryKey,serial"`
		AuthorID int       `po:"author_id,integer,notNull"`
		Title    string    `po:"title,text,notNull"`
		Comments []Comment `po:"-,hasMany,foreignKey(post_id),references(id)"`
	}
	type Writer struct {
		ID    int        `po:"id,primaryKey,serial"`
		Name  string     `po:"name,text,notNull"`
		Posts []BlogPost `po:"-,hasMany,foreignKey(author_id),references(id)"` // value slice
	}
	for _, m := range []interface{}{Comment{}, BlogPost{}, Writer{}} {
		if err := registry.Register(m); err != nil {
			t.Fatalf("register: %v", err)
		}
	}
	if _, err := runtimeDB.Exec(ctx, `
		CREATE TABLE writer (id serial PRIMARY KEY, name text NOT NULL);
		CREATE TABLE blog_post (id serial PRIMARY KEY, author_id integer NOT NULL, title text NOT NULL);
		CREATE TABLE comment (id serial PRIMARY KEY, post_id integer NOT NULL, body text NOT NULL);
		INSERT INTO writer (id, name) VALUES (1, 'ann');
		INSERT INTO blog_post (id, author_id, title) VALUES (1, 1, 'hello'), (2, 1, 'world');
		INSERT INTO comment (id, post_id, body) VALUES (1, 1, 'nice'), (2, 1, 'agree'), (3, 2, 'ok');`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	qb := runtimeDB
	// Must not panic; must load Comments onto each value-slice Post.
	writers, err := builder.Select[Writer](qb).Preload("Posts.Comments").All(ctx)
	if err != nil {
		t.Fatalf("nested preload: %v", err)
	}
	if len(writers) != 1 || len(writers[0].Posts) != 2 {
		t.Fatalf("expected 1 writer with 2 posts, got %d writers", len(writers))
	}
	byTitle := map[string]BlogPost{}
	for _, p := range writers[0].Posts {
		byTitle[p.Title] = p
	}
	if len(byTitle["hello"].Comments) != 2 {
		t.Errorf("post 'hello': expected 2 comments, got %d", len(byTitle["hello"].Comments))
	}
	if len(byTitle["world"].Comments) != 1 {
		t.Errorf("post 'world': expected 1 comment, got %d", len(byTitle["world"].Comments))
	}
}

// TestIntegration_MigrationDollarQuotedBody verifies a migration containing a
// dollar-quoted function body (with interior semicolons) applies as a single
// statement instead of being shattered by the SQL splitter.
func TestIntegration_MigrationDollarQuotedBody(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	defer pool.Close()

	dir := t.TempDir()
	up := `CREATE TABLE widget (id serial PRIMARY KEY, updated_at timestamptz);

CREATE FUNCTION touch_widget() RETURNS trigger AS $$
BEGIN
  NEW.updated_at := now();
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER widget_touch BEFORE UPDATE ON widget
FOR EACH ROW EXECUTE FUNCTION touch_widget();
`
	if err := os.WriteFile(filepath.Join(dir, "20260101000000_fn.up.sql"), []byte(up), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "20260101000000_fn.down.sql"),
		[]byte("DROP TABLE IF EXISTS widget; DROP FUNCTION IF EXISTS touch_widget();"), 0644); err != nil {
		t.Fatal(err)
	}

	executor := migration.NewExecutor(pool, dir)
	if err := executor.Initialize(ctx); err != nil {
		t.Fatalf("init: %v", err)
	}
	gen := migration.NewGenerator(dir)
	files, err := gen.ListMigrations()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	mig, err := gen.ReadMigration(files[0])
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := executor.Apply(ctx, *mig, false); err != nil {
		t.Fatalf("apply dollar-quoted migration: %v", err)
	}

	// The trigger works → the function body was applied intact.
	if _, err := pool.Exec(ctx, "INSERT INTO widget (id) VALUES (1)"); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE widget SET id = 1 WHERE id = 1"); err != nil {
		t.Fatalf("update: %v", err)
	}
	var updatedAt *string
	if err := pool.QueryRow(ctx, "SELECT updated_at::text FROM widget WHERE id = 1").Scan(&updatedAt); err != nil {
		t.Fatalf("select: %v", err)
	}
	if updatedAt == nil {
		t.Error("trigger did not fire; function body was not applied intact")
	}
}

// TestIntegration_AdvisoryLockLifecycle verifies the advisory lock is held on a
// dedicated connection so Unlock succeeds on the same session, and a second
// executor cannot acquire it while held.
func TestIntegration_AdvisoryLockLifecycle(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	defer pool.Close()

	e1 := migration.NewExecutor(pool, t.TempDir())
	if err := e1.Lock(ctx); err != nil {
		t.Fatalf("e1 lock: %v", err)
	}

	// A second executor must not be able to grab the same lock while held.
	e2 := migration.NewExecutor(pool, t.TempDir())
	got, err := e2.TryLock(ctx)
	if err != nil {
		t.Fatalf("e2 trylock: %v", err)
	}
	if got {
		t.Error("e2 acquired the lock while e1 holds it")
		_ = e2.Unlock(ctx)
	}

	// Unlock must succeed on the same session (previously failed on the pool).
	if err := e1.Unlock(ctx); err != nil {
		t.Fatalf("e1 unlock: %v", err)
	}

	// Now e2 can acquire it.
	got, err = e2.TryLock(ctx)
	if err != nil {
		t.Fatalf("e2 trylock after release: %v", err)
	}
	if !got {
		t.Error("e2 could not acquire lock after e1 released it")
	} else if err := e2.Unlock(ctx); err != nil {
		t.Fatalf("e2 unlock: %v", err)
	}
}

// TestIntegration_WindowFunctions verifies window-function expressions build
// and execute, scanning the aliased results into struct fields.
func TestIntegration_WindowFunctions(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer runtimeDB.Close()

	type Sale struct {
		ID           int    `po:"id,primaryKey,serial"`
		ProductID    int    `po:"product_id,integer,notNull"`
		Amount       int64  `po:"amount,bigint,notNull"`
		RunningTotal int64  `po:"running_total"`
		Rank         int    `po:"rnk"`
		PrevAmount   *int64 `po:"prev_amount"`
	}
	if err := registry.Register(Sale{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := runtimeDB.Exec(ctx, `
		CREATE TABLE sale (id serial PRIMARY KEY, product_id integer NOT NULL, amount bigint NOT NULL);
		INSERT INTO sale (id, product_id, amount) VALUES
		  (1, 100, 10), (2, 100, 30), (3, 100, 20),
		  (4, 200, 50), (5, 200, 40);`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	qb := runtimeDB
	rows, err := builder.Select[Sale](qb).
		Columns("id", "product_id", "amount",
			builder.SumOver("amount").PartitionBy("product_id").OrderByAsc("id").As("running_total"),
			builder.DenseRank().PartitionBy("product_id").OrderByDesc("amount").As("rnk"),
			builder.Lag("amount", 1).PartitionBy("product_id").OrderByAsc("id").As("prev_amount")).
		OrderByAsc("id").
		All(ctx)
	if err != nil {
		t.Fatalf("window query: %v", err)
	}
	if len(rows) != 5 {
		t.Fatalf("expected 5 rows, got %d", len(rows))
	}

	byID := map[int]Sale{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	// Running total within product 100: 10, 40, 60 for ids 1,2,3.
	if byID[1].RunningTotal != 10 || byID[2].RunningTotal != 40 || byID[3].RunningTotal != 60 {
		t.Errorf("running totals wrong: %d %d %d", byID[1].RunningTotal, byID[2].RunningTotal, byID[3].RunningTotal)
	}
	// Dense rank by amount desc within product 100: amount 30 -> 1, 20 -> 2, 10 -> 3.
	if byID[2].Rank != 1 || byID[3].Rank != 2 || byID[1].Rank != 3 {
		t.Errorf("ranks wrong: id1=%d id2=%d id3=%d", byID[1].Rank, byID[2].Rank, byID[3].Rank)
	}
	// Lag: first row of each partition has NULL prev_amount.
	if byID[1].PrevAmount != nil {
		t.Errorf("id1 prev_amount should be NULL, got %v", *byID[1].PrevAmount)
	}
	if byID[2].PrevAmount == nil || *byID[2].PrevAmount != 10 {
		t.Errorf("id2 prev_amount should be 10, got %v", byID[2].PrevAmount)
	}
}

func TestIntegration_RangeAndExclusion(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer runtimeDB.Close()

	pool := runtimeDB
	if _, err := pool.Exec(ctx, `
		CREATE EXTENSION IF NOT EXISTS btree_gist;
		CREATE TABLE reservation (
			id serial PRIMARY KEY,
			room_id integer NOT NULL,
			period tstzrange NOT NULL,
			CONSTRAINT no_overlap EXCLUDE USING gist (room_id WITH =, period WITH &&)
		)`); err != nil {
		t.Fatalf("create: %v", err)
	}

	type Reservation struct {
		ID     int                              `po:"id,primaryKey,serial"`
		RoomID int                              `po:"room_id,integer,notNull"`
		Period pgtype.Range[pgtype.Timestamptz] `po:"period,tstzrange,notNull"`
	}
	if err := registry.Register(Reservation{}); err != nil {
		t.Fatalf("register: %v", err)
	}

	rng := func(lo, hi string) pgtype.Range[pgtype.Timestamptz] {
		pt := func(s string) pgtype.Timestamptz {
			ts, _ := time.Parse("2006-01-02", s)
			return pgtype.Timestamptz{Time: ts, Valid: true}
		}
		return pgtype.Range[pgtype.Timestamptz]{Lower: pt(lo), Upper: pt(hi), LowerType: pgtype.Inclusive, UpperType: pgtype.Exclusive, Valid: true}
	}

	qb := runtimeDB
	if _, err := builder.Insert[Reservation](qb).Values(Reservation{RoomID: 1, Period: rng("2024-07-20", "2024-07-25")}).Exec(ctx); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	// Overlapping reservation for the same room must be rejected by the exclusion constraint.
	if _, err := builder.Insert[Reservation](qb).Values(Reservation{RoomID: 1, Period: rng("2024-07-23", "2024-07-28")}).Exec(ctx); err == nil {
		t.Error("expected exclusion violation for overlapping reservation, got nil")
	}
	// Non-overlapping reservation for the same room is allowed.
	if _, err := builder.Insert[Reservation](qb).Values(Reservation{RoomID: 1, Period: rng("2024-07-25", "2024-07-30")}).Exec(ctx); err != nil {
		t.Errorf("non-overlapping insert should succeed: %v", err)
	}
	// Same period, different room is allowed.
	if _, err := builder.Insert[Reservation](qb).Values(Reservation{RoomID: 2, Period: rng("2024-07-20", "2024-07-25")}).Exec(ctx); err != nil {
		t.Errorf("different-room insert should succeed: %v", err)
	}

	// Introspection sees the exclusion constraint, and the differ reports no
	// phantom changes against the code schema.
	introspector := migration.NewIntrospector(pool)
	table, err := introspector.IntrospectTable(ctx, "reservation")
	if err != nil {
		t.Fatalf("introspect: %v", err)
	}
	var foundExcl bool
	for _, c := range table.Constraints {
		if c.Type == schema.ExclusionConstraint && c.Name == "no_overlap" {
			foundExcl = true
		}
	}
	if !foundExcl {
		t.Errorf("introspection did not find the exclusion constraint: %+v", table.Constraints)
	}

	codeTable := &schema.TableMetadata{
		Name:    "reservation",
		Columns: table.Columns,
		Constraints: []schema.ConstraintMetadata{{
			Name:       "no_overlap",
			Type:       schema.ExclusionConstraint,
			Expression: "USING gist (room_id WITH =, period WITH &&)",
		}},
	}
	dbSchema := map[string]*schema.TableMetadata{"reservation": table}
	diff := migration.NewDiffer().Compare(map[string]*schema.TableMetadata{"reservation": codeTable}, dbSchema)
	for _, td := range diff.TablesModified {
		if len(td.ConstraintsAdded) > 0 || len(td.ConstraintsDropped) > 0 {
			t.Errorf("phantom constraint diff: added=%+v dropped=%+v", td.ConstraintsAdded, td.ConstraintsDropped)
		}
	}
}

func TestIntegration_CheckConstraints(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer runtimeDB.Close()

	type Account struct {
		ID     int    `po:"id,primaryKey,serial"`
		Age    int    `po:"age,integer,notNull,check(age >= 0 AND age < 150)"`
		Status string `po:"status,text,notNull,check(status IN ('active', 'closed'))"`
	}
	if err := registry.Register(Account{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := runtimeDB.Exec(ctx, `
		CREATE TABLE account (
			id serial PRIMARY KEY,
			age integer NOT NULL,
			status text NOT NULL,
			CONSTRAINT account_age_check CHECK (age >= 0 AND age < 150),
			CONSTRAINT account_status_check CHECK (status IN ('active', 'closed'))
		)`); err != nil {
		t.Fatalf("create: %v", err)
	}

	qb := runtimeDB
	if _, err := builder.Insert[Account](qb).Values(Account{Age: 30, Status: "active"}).Exec(ctx); err != nil {
		t.Fatalf("valid insert: %v", err)
	}
	if _, err := builder.Insert[Account](qb).Values(Account{Age: -1, Status: "active"}).Exec(ctx); err == nil {
		t.Error("expected age check violation for age=-1, got nil")
	}
	if _, err := builder.Insert[Account](qb).Values(Account{Age: 30, Status: "pending"}).Exec(ctx); err == nil {
		t.Error("expected status check violation for status='pending', got nil")
	}

	introspector := migration.NewIntrospector(runtimeDB)
	table, err := introspector.IntrospectTable(ctx, "account")
	if err != nil {
		t.Fatalf("introspect: %v", err)
	}
	names := map[string]bool{}
	for _, c := range table.Constraints {
		if c.Type == schema.CheckConstraint {
			names[c.Name] = true
		}
	}
	if !names["account_age_check"] || !names["account_status_check"] {
		t.Errorf("introspection missing check constraints: %+v", table.Constraints)
	}

	code := registry.AllTables()["account"]
	diff := migration.NewDiffer().Compare(
		map[string]*schema.TableMetadata{"account": code},
		map[string]*schema.TableMetadata{"account": table})
	for _, td := range diff.TablesModified {
		if len(td.ConstraintsAdded) > 0 || len(td.ConstraintsDropped) > 0 {
			t.Errorf("phantom check diff: added=%+v dropped=%+v", td.ConstraintsAdded, td.ConstraintsDropped)
		}
	}
}

func TestIntegration_Extensions(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer runtimeDB.Close()

	if _, err := runtimeDB.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS btree_gist`); err != nil {
		t.Fatalf("create extension: %v", err)
	}
	if _, err := runtimeDB.Exec(ctx, `CREATE TABLE widget (id serial PRIMARY KEY)`); err != nil {
		t.Fatalf("create table: %v", err)
	}

	dbSchema, err := migration.NewIntrospector(runtimeDB).IntrospectSchema(ctx)
	if err != nil {
		t.Fatalf("introspect: %v", err)
	}
	installed := map[string]bool{}
	for _, tbl := range dbSchema {
		for _, ext := range tbl.Extensions {
			installed[ext] = true
		}
	}
	if !installed["btree_gist"] {
		t.Fatalf("introspection missing btree_gist: %+v", installed)
	}

	code := map[string]*schema.TableMetadata{
		"widget": {Name: "widget", Extensions: []string{"btree_gist", "pg_trgm"}},
	}
	diff := migration.NewDiffer().Compare(code, dbSchema)
	if len(diff.ExtensionsAdded) != 1 || diff.ExtensionsAdded[0] != "pg_trgm" {
		t.Fatalf("expected only pg_trgm added, got %v", diff.ExtensionsAdded)
	}

	upSQL, _ := migration.NewPlanner().GenerateMigration(diff)
	if !strings.Contains(upSQL, `CREATE EXTENSION IF NOT EXISTS "pg_trgm";`) {
		t.Errorf("planner missing CREATE EXTENSION statement:\n%s", upSQL)
	}
	if strings.Contains(upSQL, "btree_gist") {
		t.Errorf("already-installed extension should not be re-created:\n%s", upSQL)
	}
}

func TestIntegration_Domains(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer runtimeDB.Close()

	if _, err := runtimeDB.Exec(ctx,
		`CREATE DOMAIN email_address AS text CHECK (VALUE ~* '^[^@]+@[^@]+$')`); err != nil {
		t.Fatalf("create domain: %v", err)
	}
	if _, err := runtimeDB.Exec(ctx,
		`CREATE TABLE contact (id serial PRIMARY KEY, email email_address NOT NULL)`); err != nil {
		t.Fatalf("create table: %v", err)
	}

	if _, err := runtimeDB.Exec(ctx,
		`INSERT INTO contact (email) VALUES ('a@b.com')`); err != nil {
		t.Fatalf("valid insert: %v", err)
	}
	if _, err := runtimeDB.Exec(ctx,
		`INSERT INTO contact (email) VALUES ('not-an-email')`); err == nil {
		t.Error("expected domain CHECK violation for 'not-an-email', got nil")
	}

	dbSchema, err := migration.NewIntrospector(runtimeDB).IntrospectSchema(ctx)
	if err != nil {
		t.Fatalf("introspect: %v", err)
	}
	var introspected *schema.DomainType
	for _, tbl := range dbSchema {
		for i := range tbl.Domains {
			if tbl.Domains[i].Name == "email_address" {
				introspected = &tbl.Domains[i]
			}
		}
	}
	if introspected == nil {
		t.Fatalf("introspection missing email_address domain")
	}
	if introspected.BaseType != "text" || !strings.Contains(introspected.Check, "CHECK") {
		t.Errorf("unexpected introspected domain: %+v", *introspected)
	}

	// The contact column type resolves to the domain name, and the code schema
	// declaring the same domain produces no phantom add/drop or type change.
	code := map[string]*schema.TableMetadata{
		"contact": {
			Name: "contact",
			Columns: []schema.ColumnMetadata{
				{Name: "id", SQLType: "integer", AutoIncrement: true},
				{Name: "email", SQLType: "email_address", Nullable: false},
			},
			PrimaryKey: &schema.PrimaryKeyMetadata{Columns: []string{"id"}, Name: "contact_pkey"},
			Domains:    []schema.DomainType{{Name: "email_address", BaseType: "text", Check: introspected.Check}},
		},
	}
	diff := migration.NewDiffer().Compare(code, dbSchema)
	if len(diff.DomainsAdded) != 0 || len(diff.DomainsDropped) != 0 {
		t.Errorf("phantom domain diff: added=%+v dropped=%+v", diff.DomainsAdded, diff.DomainsDropped)
	}
	for _, td := range diff.TablesModified {
		for _, cd := range td.ColumnsModified {
			if cd.TypeChanged {
				t.Errorf("phantom domain-column type change: %+v", cd)
			}
		}
	}

	// A domain declared in code but absent from the database is planned for creation.
	fresh := map[string]*schema.TableMetadata{
		"contact": {Name: "contact", Domains: []schema.DomainType{
			{Name: "us_zip", BaseType: "text", Check: "CHECK (VALUE ~ '^[0-9]{5}$')"},
		}},
	}
	planDiff := migration.NewDiffer().Compare(fresh, map[string]*schema.TableMetadata{
		"contact": {Name: "contact"},
	})
	upSQL, _ := migration.NewPlanner().GenerateMigration(planDiff)
	if !strings.Contains(upSQL, `CREATE DOMAIN us_zip AS text CHECK (VALUE ~ '^[0-9]{5}$');`) {
		t.Errorf("planner missing CREATE DOMAIN statement:\n%s", upSQL)
	}
}

// TestIntegration_GeometricTypes proves geometric columns work end to end through
// the existing type, index, value, and operator machinery — a point column, a
// GiST index, pgx-native pgtype values through the builders, a spatial filter,
// and a clean introspection round-trip. No geometry-specific code exists; this
// guards that the generic path keeps supporting it.
func TestIntegration_GeometricTypes(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer runtimeDB.Close()

	type Location struct {
		ID          int          `po:"id,primaryKey,serial"`
		Name        string       `po:"name,text,notNull"`
		Coordinates pgtype.Point `po:"coordinates,point,notNull,index(idx_location_coords,gist)"`
	}
	if err := registry.Register(Location{}); err != nil {
		t.Fatalf("register: %v", err)
	}

	// The struct tags generate the geometric DDL: a point column and a GiST index.
	code := registry.AllTables()["location"]
	up, _ := migration.NewPlanner().GenerateMigration(
		migration.NewDiffer().Compare(
			map[string]*schema.TableMetadata{"location": code},
			map[string]*schema.TableMetadata{}))
	if !strings.Contains(up, "coordinates point") {
		t.Errorf("generated DDL missing point column:\n%s", up)
	}
	if !strings.Contains(strings.ToLower(up), "using gist") {
		t.Errorf("generated DDL missing GiST index:\n%s", up)
	}

	// Apply the generated DDL and exercise the column through the builders.
	if _, err := runtimeDB.Exec(ctx, up); err != nil {
		t.Fatalf("apply generated DDL: %v\n%s", err, up)
	}

	qb := runtimeDB
	pt := func(x, y float64) pgtype.Point {
		return pgtype.Point{P: pgtype.Vec2{X: x, Y: y}, Valid: true}
	}
	for _, l := range []Location{
		{Name: "origin", Coordinates: pt(0, 0)},
		{Name: "near", Coordinates: pt(1, 1)},
		{Name: "far", Coordinates: pt(50, 50)},
	} {
		if _, err := builder.Insert[Location](qb).Values(l).Exec(ctx); err != nil {
			t.Fatalf("insert %s: %v", l.Name, err)
		}
	}

	// Spatial filter: points contained in the box (0,0)-(10,10) via the <@ operator.
	box := pgtype.Box{P: [2]pgtype.Vec2{{X: 10, Y: 10}, {X: 0, Y: 0}}, Valid: true}
	inBox, err := builder.Select[Location](qb).
		Where(builder.Condition{Column: "coordinates", Operator: "<@", Value: box, ValueSQL: "%s::box"}).
		OrderByAsc("name").All(ctx)
	if err != nil {
		t.Fatalf("spatial query: %v", err)
	}
	if len(inBox) != 2 {
		t.Fatalf("expected 2 points in the box, got %d: %+v", len(inBox), inBox)
	}
	if inBox[0].Name != "near" || inBox[1].Name != "origin" {
		t.Errorf("unexpected spatial result order: %+v", inBox)
	}
	if inBox[1].Coordinates.P.X != 0 || inBox[1].Coordinates.P.Y != 0 {
		t.Errorf("point value did not round-trip: %+v", inBox[1].Coordinates)
	}

	// The point column and GiST index round-trip through introspection with no
	// phantom diff against the code schema.
	dbSchema, err := migration.NewIntrospector(runtimeDB).IntrospectSchema(ctx)
	if err != nil {
		t.Fatalf("introspect: %v", err)
	}
	diff := migration.NewDiffer().Compare(map[string]*schema.TableMetadata{"location": code}, dbSchema)
	for _, td := range diff.TablesModified {
		for _, cd := range td.ColumnsModified {
			if cd.TypeChanged {
				t.Errorf("phantom point-column type change: %+v", cd)
			}
		}
	}
}

// roundTrips counts statements and batches, each of which is one round trip.
type roundTrips struct{ n atomic.Int32 }

func (r *roundTrips) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	r.n.Add(1)
	return ctx
}
func (r *roundTrips) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}
func (r *roundTrips) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	r.n.Add(1)
	return ctx
}
func (r *roundTrips) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {}
func (r *roundTrips) TraceBatchEnd(context.Context, *pgx.Conn, pgx.TraceBatchEndData)     {}

// TestIntegration_PreloadBatching checks that preloads at the same depth share
// one round trip, that a relationship named both directly and as a nested
// parent loads once, and that nested manyToMany works.
func TestIntegration_PreloadBatching(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()
	ctx := context.Background()

	type BComment struct {
		ID     int    `po:"id,primaryKey,serial"`
		PostID int    `po:"post_id,integer,notNull"`
		Body   string `po:"body,text,notNull"`
	}
	type BLabel struct {
		ID   int    `po:"id,primaryKey,serial"`
		Name string `po:"name,text,notNull"`
	}
	type BPost struct {
		ID       int        `po:"id,primaryKey,serial"`
		AuthorID int        `po:"author_id,integer,notNull"`
		Title    string     `po:"title,text,notNull"`
		Comments []BComment `po:"-,hasMany,foreignKey(post_id),references(id)"`
		Labels   []BLabel   `po:"-,manyToMany,joinTable(b_post_labels),foreignKey(b_post_id)"`
	}
	type BProfile struct {
		ID       int    `po:"id,primaryKey,serial"`
		AuthorID int    `po:"author_id,integer,notNull"`
		Bio      string `po:"bio,text,notNull"`
	}
	type BTag struct {
		ID   int    `po:"id,primaryKey,serial"`
		Name string `po:"name,text,notNull"`
	}
	type BAuthor struct {
		ID      int       `po:"id,primaryKey,serial"`
		Name    string    `po:"name,text,notNull"`
		Profile *BProfile `po:"-,hasOne,foreignKey(author_id),references(id)"`
		Posts   []BPost   `po:"-,hasMany,foreignKey(author_id),references(id)"`
		Tags    []BTag    `po:"-,manyToMany,joinTable(b_author_tags),foreignKey(b_author_id)"`
	}
	for _, m := range []interface{}{BComment{}, BLabel{}, BPost{}, BProfile{}, BTag{}, BAuthor{}} {
		if err := registry.Register(m); err != nil {
			t.Fatalf("register: %v", err)
		}
	}

	setupPool, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	defer setupPool.Close()
	if _, err := setupPool.Exec(ctx, `
		CREATE TABLE b_author (id serial PRIMARY KEY, name text NOT NULL);
		CREATE TABLE b_profile (id serial PRIMARY KEY, author_id integer NOT NULL, bio text NOT NULL);
		CREATE TABLE b_post (id serial PRIMARY KEY, author_id integer NOT NULL, title text NOT NULL);
		CREATE TABLE b_comment (id serial PRIMARY KEY, post_id integer NOT NULL, body text NOT NULL);
		CREATE TABLE b_tag (id serial PRIMARY KEY, name text NOT NULL);
		CREATE TABLE b_label (id serial PRIMARY KEY, name text NOT NULL);
		CREATE TABLE b_author_tags (b_author_id integer NOT NULL, b_tag_id integer NOT NULL);
		CREATE TABLE b_post_labels (b_post_id integer NOT NULL, b_label_id integer NOT NULL);
		INSERT INTO b_author VALUES (1, 'ann'), (2, 'bo');
		INSERT INTO b_profile VALUES (1, 1, 'ann bio');
		INSERT INTO b_post VALUES (1, 1, 'hello'), (2, 1, 'world'), (3, 2, 'solo');
		INSERT INTO b_comment VALUES (1, 1, 'nice'), (2, 1, 'agree'), (3, 3, 'ok');
		INSERT INTO b_tag VALUES (1, 'go'), (2, 'sql');
		INSERT INTO b_label VALUES (1, 'draft'), (2, 'featured');
		INSERT INTO b_author_tags VALUES (1, 1), (1, 2), (2, 2);
		INSERT INTO b_post_labels VALUES (1, 1), (1, 2), (3, 2);`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	check := func(t *testing.T, authors []BAuthor) {
		t.Helper()
		if len(authors) != 2 {
			t.Fatalf("expected 2 authors, got %d", len(authors))
		}
		ann, bo := authors[0], authors[1]
		if ann.Profile == nil || ann.Profile.Bio != "ann bio" || bo.Profile != nil {
			t.Errorf("profiles: ann=%+v bo=%+v", ann.Profile, bo.Profile)
		}
		if len(ann.Posts) != 2 || len(bo.Posts) != 1 {
			t.Fatalf("posts: ann=%d bo=%d, want 2 and 1", len(ann.Posts), len(bo.Posts))
		}
		if len(ann.Tags) != 2 || len(bo.Tags) != 1 || bo.Tags[0].Name != "sql" {
			t.Errorf("tags: ann=%+v bo=%+v", ann.Tags, bo.Tags)
		}
		counts := map[string][2]int{}
		for _, p := range append(ann.Posts, bo.Posts...) {
			counts[p.Title] = [2]int{len(p.Comments), len(p.Labels)}
		}
		want := map[string][2]int{"hello": {2, 2}, "world": {0, 0}, "solo": {1, 1}}
		for title, w := range want {
			if counts[title] != w {
				t.Errorf("post %q: comments, labels = %v, want %v", title, counts[title], w)
			}
		}
	}
	preloads := []string{"Profile", "Posts", "Tags", "Posts.Comments", "Posts.Labels"}

	for _, mode := range []pgx.QueryExecMode{pgx.QueryExecModeCacheStatement, pgx.QueryExecModeExec, pgx.QueryExecModeSimpleProtocol} {
		t.Run(mode.String(), func(t *testing.T) {
			cfg, err := pgxpool.ParseConfig(connStr)
			if err != nil {
				t.Fatalf("config: %v", err)
			}
			cfg.ConnConfig.DefaultQueryExecMode = mode
			trips := &roundTrips{}
			cfg.ConnConfig.Tracer = trips
			pool, err := pgxpool.NewWithConfig(ctx, cfg)
			if err != nil {
				t.Fatalf("pool: %v", err)
			}
			defer pool.Close()
			qb := pool

			trips.n.Store(0)
			authors, err := builder.Select[BAuthor](qb).OrderByAsc("id").Preload(preloads...).All(ctx)
			if err != nil {
				t.Fatalf("preload: %v", err)
			}
			check(t, authors)
			// authors, then {profile, posts, tags} together, then {comments, labels}.
			if got := trips.n.Load(); got != 3 {
				t.Errorf("round trips = %d, want 3", got)
			}

			authors, err = builder.Select[BAuthor](qb).OrderByAsc("id").Preload(preloads...).
				WithCTE("named", "SELECT id FROM b_author WHERE name <> ''").All(ctx)
			if err != nil {
				t.Fatalf("cte preload: %v", err)
			}
			check(t, authors)

			tx, err := qb.Begin(ctx)
			if err != nil {
				t.Fatalf("begin: %v", err)
			}
			defer tx.Rollback(ctx)
			authors, err = builder.Select[BAuthor](tx).OrderByAsc("id").Preload(preloads...).All(ctx)
			if err != nil {
				t.Fatalf("tx preload: %v", err)
			}
			check(t, authors)

			// The same builders count on a pool and inside a transaction.
			for name, db := range map[string]builder.DB{"pool": qb, "tx": tx} {
				n, err := builder.Select[BPost](db).Where(builder.Eq("author_id", 1)).Count(ctx)
				if err != nil || n != 2 {
					t.Errorf("%s Count = %d, %v; want 2", name, n, err)
				}
			}
		})
	}
}

// TestIntegration_PreloadSharedParent checks nested preloads below a belongsTo
// that several rows share: every value copy of the parent gets its relations,
// and a parent shared through a pointer gets them once.
// TestIntegration_JoinAndPreloadFields: a join without Columns keeps the
// model's own id, a preload target never queried directly loads, a foreign key
// on a field not named after its column loads, and manyToMany attaches every
// target.
func TestIntegration_JoinAndPreloadFields(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()
	ctx := context.Background()

	type JTag struct {
		ID   int    `po:"id,primaryKey,serial"`
		Name string `po:"name,text,notNull"`
	}
	type JComment struct {
		ID     int    `po:"id,primaryKey,serial"`
		Parent int    `po:"j_post_id,integer,notNull"`
		Body   string `po:"body,text,notNull"`
	}
	type JWriter struct {
		ID   int    `po:"id,primaryKey,serial"`
		Name string `po:"name,text,notNull"`
	}
	type JPost struct {
		ID       int        `po:"id,primaryKey,serial"`
		Writer   int        `po:"writer,integer,notNull"`
		Title    string     `po:"title,text,notNull"`
		By       *JWriter   `po:"-,belongsTo,foreignKey(writer),references(id)"`
		Comments []JComment `po:"-,hasMany,foreignKey(j_post_id),references(id)"`
		Tags     []JTag     `po:"-,manyToMany,joinTable(j_post_tags)"`
	}
	db, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(ctx, `
		CREATE TABLE j_writer (id serial PRIMARY KEY, name text NOT NULL);
		CREATE TABLE j_post (id serial PRIMARY KEY, writer integer NOT NULL, title text NOT NULL);
		CREATE TABLE j_comment (id serial PRIMARY KEY, j_post_id integer NOT NULL, body text NOT NULL);
		CREATE TABLE j_tag (id serial PRIMARY KEY, name text NOT NULL);
		CREATE TABLE j_post_tags (j_post_id integer NOT NULL, j_tag_id integer NOT NULL);
		INSERT INTO j_writer VALUES (7, 'ann'), (8, 'bob');
		INSERT INTO j_post VALUES (1, 7, 'one'), (2, 8, 'two');
		INSERT INTO j_comment VALUES (1, 1, 'a'), (2, 1, 'b'), (3, 2, 'c');
		INSERT INTO j_tag VALUES (1, 'go'), (2, 'sql');
		INSERT INTO j_post_tags VALUES (1, 1), (1, 2), (2, 1);`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	joined, err := builder.Select[JPost](db).InnerJoin("j_writer", "j_writer.id = j_post.writer").
		Where(builder.Eq("j_writer.name", "bob")).All(ctx)
	if err != nil {
		t.Fatalf("join: %v", err)
	}
	if len(joined) != 1 || joined[0].ID != 2 {
		t.Fatalf("join returned %+v, want post 2 (a bare * gave it the writer's id, 8)", joined)
	}

	posts, err := builder.Select[JPost](db).OrderByAsc("id").Preload("By", "Comments", "Tags").All(ctx)
	if err != nil {
		t.Fatalf("preload: %v", err)
	}
	got := fmt.Sprint(len(posts))
	for _, p := range posts {
		var tags []string
		for _, tag := range p.Tags {
			tags = append(tags, tag.Name)
		}
		slices.Sort(tags)
		got += fmt.Sprintf(" | %d by=%v comments=%d tags=%v", p.ID, p.By != nil && p.By.ID == p.Writer, len(p.Comments), tags)
	}
	if want := "2 | 1 by=true comments=2 tags=[go sql] | 2 by=true comments=1 tags=[go]"; got != want {
		t.Errorf("preload got  %s\nwant %s", got, want)
	}
}

func TestIntegration_PreloadSharedParent(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()
	ctx := context.Background()

	type SProfile struct {
		ID       int    `po:"id,primaryKey,serial"`
		AuthorID int    `po:"author_id,integer,notNull"`
		Bio      string `po:"bio,text,notNull"`
	}
	type SNote struct {
		ID       int    `po:"id,primaryKey,serial"`
		AuthorID int    `po:"author_id,integer,notNull"`
		Body     string `po:"body,text,notNull"`
	}
	type SAuthor struct {
		ID      int       `po:"id,primaryKey,serial"`
		Name    string    `po:"name,text,notNull"`
		Profile *SProfile `po:"-,hasOne,foreignKey(author_id),references(id)"`
		Notes   []SNote   `po:"-,hasMany,foreignKey(author_id),references(id)"`
	}
	type SPost struct {
		ID        int      `po:"id,primaryKey,serial"`
		AuthorID  int      `po:"author_id,integer,notNull"`
		Author    SAuthor  `po:"-,belongsTo,foreignKey(author_id),references(id)"`
		AuthorRef *SAuthor `po:"-,belongsTo,foreignKey(author_id),references(id)"`
	}
	for _, m := range []interface{}{SProfile{}, SNote{}, SAuthor{}, SPost{}} {
		if err := registry.Register(m); err != nil {
			t.Fatalf("register: %v", err)
		}
	}
	runtimeDB, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer runtimeDB.Close()
	if _, err := runtimeDB.Exec(ctx, `
		CREATE TABLE s_author (id serial PRIMARY KEY, name text NOT NULL);
		CREATE TABLE s_profile (id serial PRIMARY KEY, author_id integer NOT NULL, bio text NOT NULL);
		CREATE TABLE s_note (id serial PRIMARY KEY, author_id integer NOT NULL, body text NOT NULL);
		CREATE TABLE s_post (id serial PRIMARY KEY, author_id integer NOT NULL);
		INSERT INTO s_author VALUES (1, 'ann');
		INSERT INTO s_profile VALUES (1, 1, 'bio');
		INSERT INTO s_note VALUES (1, 1, 'a'), (2, 1, 'b');
		INSERT INTO s_post VALUES (1, 1), (2, 1);`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	posts, err := builder.Select[SPost](runtimeDB).OrderByAsc("id").
		Preload("Author.Profile", "Author.Notes", "AuthorRef.Profile", "AuthorRef.Notes").All(ctx)
	if err != nil {
		t.Fatalf("preload: %v", err)
	}
	if len(posts) != 2 {
		t.Fatalf("expected 2 posts, got %d", len(posts))
	}
	for _, p := range posts {
		if p.Author.Profile == nil || len(p.Author.Notes) != 2 {
			t.Errorf("post %d value author: profile=%v notes=%d, want profile and 2 notes", p.ID, p.Author.Profile, len(p.Author.Notes))
		}
		if p.AuthorRef == nil || p.AuthorRef.Profile == nil || len(p.AuthorRef.Notes) != 2 {
			t.Errorf("post %d pointer author: %+v, want profile and 2 notes", p.ID, p.AuthorRef)
		}
	}
}

type ledgerAudit struct {
	CreatedAt time.Time  `po:"created_at,timestamptz,default(NOW()),notNull"`
	CreatedBy string     `po:"created_by,text,notNull"`
	DeletedAt *time.Time `po:"deleted_at,timestamptz"`
}

type Ledger struct {
	ID int `po:"id,primaryKey,serial"`
	ledgerAudit
	Amount int `po:"amount,integer,notNull"`
}

// Columns from an embedded struct are created by the planner, written by
// Insert and Update, and scanned back, on a pool and in a transaction.
func TestIntegration_EmbeddedStruct(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()

	table, err := registry.GetOrRegister(Ledger{})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	up, _ := migration.NewPlanner().GenerateMigration(migration.NewDiffer().Compare(map[string]*schema.TableMetadata{table.Name: table}, nil))
	if _, err := pool.Exec(ctx, up); err != nil {
		t.Fatalf("create: %v\n%s", err, up)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for name, db := range map[string]builder.DB{"pool": pool, "tx": tx} {
		rows, err := builder.Insert[Ledger](db).
			Values(Ledger{CreatedBy: name, Amount: 5}).
			Returning("*").ExecReturning(ctx)
		if err != nil {
			t.Fatalf("%s insert: %v", name, err)
		}
		got := rows[0]
		if got.CreatedBy != name || got.CreatedAt.IsZero() || got.DeletedAt != nil || got.Amount != 5 {
			t.Errorf("%s inserted %+v", name, got)
		}
		if _, err := builder.Update[Ledger](db).Set("deleted_at", time.Now()).Where(builder.Eq("id", got.ID)).Exec(ctx); err != nil {
			t.Fatalf("%s update: %v", name, err)
		}
		deleted, err := builder.Select[Ledger](db).Where(builder.IsNotNull("deleted_at")).Where(builder.Eq("id", got.ID)).First(ctx)
		if err != nil || deleted.DeletedAt == nil || deleted.CreatedBy != name {
			t.Errorf("%s select = %+v, %v", name, deleted, err)
		}
	}
}

// table_name: uuid_owners
type UUIDOwner struct {
	ID   uuid.UUID `po:"id,primaryKey"`
	Name string    `po:"name,text,notNull"`
	Pets []UUIDPet `po:"-,hasMany,foreignKey(owner_id),references(id)"`
}

// table_name: uuid_pets
type UUIDPet struct {
	ID      uuid.UUID `po:"id,primaryKey"`
	OwnerID uuid.UUID `po:"owner_id,notNull"`
}

func TestIntegration_StdlibUUID(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()
	ctx := context.Background()

	owners, err := registry.GetOrRegister(UUIDOwner{})
	if err != nil {
		t.Fatal(err)
	}
	pets, err := registry.GetOrRegister(UUIDPet{})
	if err != nil {
		t.Fatal(err)
	}
	if got := owners.Columns[0].SQLType; got != "uuid" {
		t.Fatalf("uuid.UUID column type = %q, want uuid", got)
	}
	up, _ := migration.NewPlanner().GenerateMigration(migration.NewDiffer().Compare(map[string]*schema.TableMetadata{owners.Name: owners, pets.Name: pets}, nil))

	for _, mode := range []pgx.QueryExecMode{pgx.QueryExecModeCacheStatement, pgx.QueryExecModeExec, pgx.QueryExecModeSimpleProtocol} {
		t.Run(mode.String(), func(t *testing.T) {
			cfg, err := pgxpool.ParseConfig(connStr)
			if err != nil {
				t.Fatal(err)
			}
			cfg.ConnConfig.DefaultQueryExecMode = mode
			pool, err := pgxpool.NewWithConfig(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			if _, err := pool.Exec(ctx, "DROP TABLE IF EXISTS uuid_pets, uuid_owners"); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, up); err != nil {
				t.Fatalf("create: %v\n%s", err, up)
			}

			owner := UUIDOwner{ID: uuid.NewV7(), Name: "ann"}
			pet := UUIDPet{ID: uuid.NewV7(), OwnerID: owner.ID}
			if _, err := builder.Insert[UUIDOwner](pool).Values(owner).Exec(ctx); err != nil {
				t.Fatalf("insert owner: %v", err)
			}
			if _, err := builder.Insert[UUIDPet](pool).Values(pet).Exec(ctx); err != nil {
				t.Fatalf("insert pet: %v", err)
			}
			got, err := builder.Select[UUIDOwner](pool).Where(builder.In("id", []uuid.UUID{owner.ID})).Preload("Pets").First(ctx)
			if err != nil {
				t.Fatalf("select: %v", err)
			}
			if got.ID != owner.ID || len(got.Pets) != 1 || got.Pets[0] != pet {
				t.Errorf("got %+v, want %+v with pet %+v", got, owner, pet)
			}

			if _, err := builder.Select[UUIDOwner](pool).Where(builder.Eq("id", uuid.NewV7())).First(ctx); !errors.Is(err, pgx.ErrNoRows) {
				t.Errorf("First on no rows: err = %v, want pgx.ErrNoRows", err)
			}

			type ownerCard struct {
				ID   uuid.UUID
				Pets []UUIDPet
			}
			cards, err := builder.Select[UUIDOwner](pool).Into[ownerCard]().Preload("Pets").All(ctx)
			if err != nil || len(cards) != 1 || cards[0].ID != owner.ID || len(cards[0].Pets) != 1 || cards[0].Pets[0] != pet {
				t.Errorf("Into = %+v, %v", cards, err)
			}
		})
	}
}
