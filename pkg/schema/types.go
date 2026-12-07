package schema

import (
	"database/sql"
	"reflect"
	"time"
)

// GoTypeToPostgreSQL maps a Go type to its PostgreSQL equivalent, or returns
// "" when the tag must name the type.
func GoTypeToPostgreSQL(t reflect.Type) string {
	// Handle pointer types
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	// Standard type mappings
	switch t.Kind() {
	case reflect.Bool:
		return "boolean"
	case reflect.Int8:
		return "smallint"
	case reflect.Int16:
		return "smallint"
	case reflect.Int32, reflect.Int:
		return "integer"
	case reflect.Int64:
		return "bigint"
	case reflect.Uint8:
		return "smallint"
	case reflect.Uint16:
		return "integer"
	case reflect.Uint32:
		return "bigint"
	case reflect.Uint64:
		return "bigint"
	case reflect.Float32:
		return "real"
	case reflect.Float64:
		return "double precision"
	case reflect.String:
		return "text"
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			// []byte
			return "bytea"
		}
		// Array types
		elemType := GoTypeToPostgreSQL(t.Elem())
		if elemType != "" {
			return elemType + "[]"
		}
	case reflect.Map:
		// map[string]interface{} is commonly used for JSONB
		if t.Key().Kind() == reflect.String && t.Elem().Kind() == reflect.Interface {
			return "jsonb"
		}
	}

	// Handle special types
	switch t {
	case reflect.TypeFor[time.Time]():
		return "timestamp with time zone"
	case reflect.TypeFor[sql.NullString]():
		return "text"
	case reflect.TypeFor[sql.NullInt64]():
		return "bigint"
	case reflect.TypeFor[sql.NullInt32]():
		return "integer"
	case reflect.TypeFor[sql.NullFloat64]():
		return "double precision"
	case reflect.TypeFor[sql.NullBool]():
		return "boolean"
	case reflect.TypeFor[sql.NullTime]():
		return "timestamp with time zone"
	}

	// stdlib uuid, google/uuid, gofrs/uuid and pgtype all name it UUID; the
	// AST loader can only see the name, so matching on it keeps both paths equal.
	if t.Name() == "UUID" {
		return "uuid"
	}
	return ""
}

// IsNullable checks if a Go type is nullable.
func IsNullable(t reflect.Type) bool {
	// Pointer types are nullable
	if t.Kind() == reflect.Pointer {
		return true
	}

	// sql.Null* types are nullable
	switch t {
	case reflect.TypeFor[sql.NullString](),
		reflect.TypeFor[sql.NullInt64](),
		reflect.TypeFor[sql.NullInt32](),
		reflect.TypeFor[sql.NullFloat64](),
		reflect.TypeFor[sql.NullBool](),
		reflect.TypeFor[sql.NullTime]():
		return true
	}

	return false
}
