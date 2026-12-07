package builder

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/marshallshelly/pebble-orm/pkg/registry"
	"github.com/marshallshelly/pebble-orm/pkg/schema"
)

// DB is what a query runs on: a *pgxpool.Pool, a *pgx.Conn or a pgx.Tx, so the
// same builders work inside and outside a transaction.
type DB interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
}

// tableOf returns T's metadata, registering T on first use. A model that fails
// to register leaves it nil, and building the query reports that.
func tableOf[T any]() *schema.TableMetadata {
	// A nil *T: boxing a T value would copy the whole struct on every query.
	table, _ := registry.GetOrRegister((*T)(nil))
	return table
}

// Select starts a SELECT: builder.Select[User](db).Where(...).All(ctx).
func Select[T any](db DB) *SelectQuery[T] {
	return &SelectQuery[T]{db: db, table: tableOf[T]()}
}

// Insert starts an INSERT: builder.Insert[User](db).Values(user).Exec(ctx).
func Insert[T any](db DB) *InsertQuery[T] {
	return &InsertQuery[T]{db: db, table: tableOf[T]()}
}

// Update starts an UPDATE: builder.Update[User](db).Set("name", "Ada").Where(...).Exec(ctx).
func Update[T any](db DB) *UpdateQuery[T] {
	return &UpdateQuery[T]{db: db, table: tableOf[T]()}
}

// Delete starts a DELETE: builder.Delete[User](db).Where(...).Exec(ctx).
func Delete[T any](db DB) *DeleteQuery[T] {
	return &DeleteQuery[T]{db: db, table: tableOf[T]()}
}
