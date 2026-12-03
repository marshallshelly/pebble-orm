package database

import (
	"context"
	"fmt"
	"os"
	"reflect"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/marshallshelly/pebble-orm/examples/custom_table_names/internal/models"
	"github.com/marshallshelly/pebble-orm/pkg/registry"
)

// Connect opens a connection pool and registers the models.
func Connect(ctx context.Context) (*pgxpool.Pool, error) {
	connStr := os.Getenv("DATABASE_URL")
	if connStr == "" {
		connStr = "postgres://localhost:5432/pebble_custom_tables?sslmode=disable"
	}
	if err := models.RegisterAll(); err != nil {
		return nil, fmt.Errorf("failed to register models: %w", err)
	}
	pool, err := pgxpool.New(ctx, connStr)
	if err != nil {
		return nil, fmt.Errorf("connection failed: %w", err)
	}
	return pool, nil
}

// GetTableNames returns the actual table names used in the database
func GetTableNames() map[string]string {
	return map[string]string{
		"User":    getTableName(models.User{}),
		"Product": getTableName(models.Product{}),
		"Order":   getTableName(models.Order{}),
	}
}

func getTableName(model any) string {
	table, err := registry.Get(reflect.TypeOf(model))
	if err != nil {
		return "unknown"
	}
	return table.Name
}
