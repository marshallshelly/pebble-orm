package builder

import (
	"fmt"
)

// PostgreSQL-specific functions and operators

// JSONBOperators provides JSONB-specific query building methods

// JSONBContains checks if left JSONB contains right JSONB
func JSONBContains(column string, value interface{}) Condition {
	return Condition{
		Column:   column,
		Operator: "@>",
		Value:    value,
	}
}

// JSONBContainedBy checks if left JSONB is contained by right JSONB
func JSONBContainedBy(column string, value interface{}) Condition {
	return Condition{
		Column:   column,
		Operator: "<@",
		Value:    value,
	}
}

// JSONBHasKey checks if JSONB contains a specific key
func JSONBHasKey(column string, key string) Condition {
	return Condition{
		Column:   column,
		Operator: "?",
		Value:    key,
	}
}

// JSONBHasAnyKey checks if JSONB contains any of the specified keys
func JSONBHasAnyKey(column string, keys []string) Condition {
	return Condition{
		Column:   column,
		Operator: "?|",
		Value:    keys,
	}
}

// JSONBHasAllKeys checks if JSONB contains all of the specified keys
func JSONBHasAllKeys(column string, keys []string) Condition {
	return Condition{
		Column:   column,
		Operator: "?&",
		Value:    keys,
	}
}

// Array Operators

// ArrayContains checks if array contains value
func ArrayContains(column string, value interface{}) Condition {
	return Condition{
		Column:   column,
		Operator: "@>",
		Value:    value,
	}
}

// ArrayContainedBy checks if array is contained by value
func ArrayContainedBy(column string, value interface{}) Condition {
	return Condition{
		Column:   column,
		Operator: "<@",
		Value:    value,
	}
}

// ArrayOverlap checks if arrays have common elements
func ArrayOverlap(column string, value interface{}) Condition {
	return Condition{
		Column:   column,
		Operator: "&&",
		Value:    value,
	}
}

// PostgreSQL String Functions

// ILike is case-insensitive LIKE (already defined in where.go, but documented here)
// Usage: ILike("name", "%john%")

// RegexpMatch checks if string matches regex pattern
func RegexpMatch(column string, pattern string) Condition {
	return Condition{
		Column:   column,
		Operator: "~",
		Value:    pattern,
	}
}

// RegexpMatchInsensitive checks if string matches regex pattern (case-insensitive)
func RegexpMatchInsensitive(column string, pattern string) Condition {
	return Condition{
		Column:   column,
		Operator: "~*",
		Value:    pattern,
	}
}

// RegexpNotMatch checks if string doesn't match regex pattern
func RegexpNotMatch(column string, pattern string) Condition {
	return Condition{
		Column:   column,
		Operator: "!~",
		Value:    pattern,
	}
}

// PostgreSQL Full-Text Search

// TSMatch performs a full-text search match. The query is bound as a
// parameter (to_tsquery($n)), so untrusted search input cannot be injected.
func TSMatch(column string, query string) Condition {
	return Condition{
		Column:   fmt.Sprintf("to_tsvector(%s)", column),
		Operator: "@@",
		Value:    query,
		ValueSQL: "to_tsquery(%s)",
	}
}
