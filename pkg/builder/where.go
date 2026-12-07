package builder

import (
	"database/sql/driver"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// placeholderRe matches PostgreSQL positional parameter placeholders ($1, $2, …).
var placeholderRe = regexp.MustCompile(`\$(\d+)`)

// shiftPlaceholders renumbers every $n placeholder in sql by offset, so a
// fragment written with $1.. can be embedded at a later parameter position.
// It operates on builder-generated or convention-numbered SQL, which contains
// no string literals with a literal "$n".
func shiftPlaceholders(sql string, offset int) string {
	if offset == 0 {
		return sql
	}
	return placeholderRe.ReplaceAllStringFunc(sql, func(m string) string {
		n, _ := strconv.Atoi(m[1:])
		return "$" + strconv.Itoa(n+offset)
	})
}

// WhereBuilder helps build WHERE clauses.
type WhereBuilder struct {
	conditions []Condition
	paramCount int
	paramStart int
}

// NewWhereBuilder creates a new WhereBuilder.
func NewWhereBuilder() *WhereBuilder {
	return &WhereBuilder{
		conditions: make([]Condition, 0),
		paramCount: 0,
		paramStart: 1,
	}
}

// NewWhereBuilderWithStart creates a new WhereBuilder with a starting parameter number.
func NewWhereBuilderWithStart(paramStart int) *WhereBuilder {
	return &WhereBuilder{
		conditions: make([]Condition, 0),
		paramCount: 0,
		paramStart: paramStart,
	}
}

// Add adds a condition to the WHERE clause.
func (w *WhereBuilder) Add(condition Condition) {
	w.conditions = append(w.conditions, condition)
}

// Build generates the WHERE clause SQL and arguments.
func (w *WhereBuilder) Build() (string, []interface{}, error) {
	if len(w.conditions) == 0 {
		return "", nil, nil
	}
	var sql strings.Builder
	sql.WriteString("WHERE ")
	args, err := writeConditions(&sql, nil, w.paramStart-1, w.conditions)
	if err != nil {
		return "", nil, err
	}
	return sql.String(), args, nil
}

// writeConditions writes conditions joined by their logic into sql and appends
// their values to args. A value appended as args[i] is placeholder
// $(offset+i+1), so a statement builder passes every earlier argument in args
// and an offset of 0.
func writeConditions(sql *strings.Builder, args []interface{}, offset int, conditions []Condition) ([]interface{}, error) {
	for i, cond := range conditions {
		if i > 0 {
			logic := cond.Logic
			if logic == "" {
				logic = LogicAnd
			}
			sql.WriteByte(' ')
			sql.WriteString(string(logic))
			sql.WriteByte(' ')
		}
		var err error
		if len(cond.Group) > 0 {
			sql.WriteByte('(')
			args, err = writeConditions(sql, args, offset, cond.Group)
			sql.WriteByte(')')
		} else {
			if cond.Not {
				sql.WriteString("NOT (")
			}
			first := len(args)
			args, err = writeCondition(sql, args, offset, cond)
			if cond.Not {
				sql.WriteByte(')')
			}
			for k := first; k < len(args); k++ {
				if ids, ok := uuidSlice(reflect.ValueOf(args[k])); ok {
					args[k] = ids
				}
			}
		}
		if err != nil {
			return nil, err
		}
	}
	return args, nil
}

// bind appends value to args and writes its placeholder.
func bind(sql *strings.Builder, args []interface{}, offset int, value interface{}) []interface{} {
	args = append(args, value)
	var buf [20]byte
	sql.WriteByte('$')
	sql.Write(strconv.AppendInt(buf[:0], int64(offset+len(args)), 10))
	return args
}

// writeCondition writes one condition.
func writeCondition(sql *strings.Builder, args []interface{}, offset int, cond Condition) ([]interface{}, error) {
	column := cond.Column
	operator := cond.Operator
	value := cond.Value

	// Raw conditions embed Value directly as SQL instead of parameterizing it.
	// Used by the subquery helpers (InSubquery, ExistsSubquery, ...). Any $n
	// placeholders inside the raw SQL are renumbered to follow args, and
	// cond.Args are appended after them.
	if cond.Raw {
		raw, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("raw condition requires string value, got %T", value)
		}
		if column != "" { // EXISTS (subquery) / NOT EXISTS (subquery) have none
			sql.WriteString(column)
			sql.WriteByte(' ')
		}
		sql.WriteString(string(operator))
		sql.WriteByte(' ')
		sql.WriteString(shiftPlaceholders(raw, offset+len(args)))
		return append(args, cond.Args...), nil
	}

	switch operator {
	case OpIn, OpNotIn:
		values, err := expandInValues(value)
		if err != nil {
			return nil, err
		}

		// An empty list has a definite answer, and `IN ()` is a syntax error.
		// Binding nothing leaves later numbering untouched.
		if len(values) == 0 {
			if operator == OpIn {
				sql.WriteString("FALSE")
			} else {
				sql.WriteString("TRUE")
			}
			return args, nil
		}

		sql.WriteString(column)
		// One array parameter, as pgx documents: one statement text whatever
		// the list length, and no 65535-parameter ceiling.
		if array, ok := arrayArg(values); ok {
			if operator == OpIn {
				sql.WriteString(" = ANY(")
			} else {
				sql.WriteString(" <> ALL(")
			}
			args = bind(sql, args, offset, array)
			sql.WriteByte(')')
			return args, nil
		}
		sql.WriteByte(' ')
		sql.WriteString(string(operator))
		sql.WriteString(" (")
		for i, v := range values {
			if i > 0 {
				sql.WriteString(", ")
			}
			args = bind(sql, args, offset, v)
		}
		sql.WriteByte(')')
		return args, nil

	case OpIsNull:
		sql.WriteString(column)
		sql.WriteString(" IS NULL")
		return args, nil

	case OpIsNotNull:
		sql.WriteString(column)
		sql.WriteString(" IS NOT NULL")
		return args, nil

	case OpBetween:
		// Expect value to be [min, max]
		values, ok := value.([]interface{})
		if !ok || len(values) != 2 {
			return nil, fmt.Errorf("BETWEEN operator requires [min, max] array")
		}
		sql.WriteString(column)
		sql.WriteString(" BETWEEN ")
		args = bind(sql, args, offset, values[0])
		sql.WriteString(" AND ")
		return bind(sql, args, offset, values[1]), nil

	case OpExists:
		// Expect value to be a subquery string
		subquery, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("EXISTS operator requires subquery string")
		}
		sql.WriteString("EXISTS (")
		sql.WriteString(subquery)
		sql.WriteByte(')')
		return args, nil

	default:
		// Comparisons, LIKE, and PostgreSQL-specific operators (@>, <@, ?, ?|,
		// ?&, &&, ~, ~*, !~, @@, ...) all parameterize the same way; PostgreSQL
		// infers the parameter type from the operator context.
		if operator == "" {
			return nil, fmt.Errorf("missing operator")
		}
		sql.WriteString(column)
		sql.WriteByte(' ')
		sql.WriteString(string(operator))
		sql.WriteByte(' ')
		if cond.ValueSQL == "" {
			return bind(sql, args, offset, value), nil
		}
		// Wrap the placeholder in a SQL expression (e.g. to_tsquery($n)).
		args = append(args, value)
		sql.WriteString(fmt.Sprintf(cond.ValueSQL, "$"+strconv.Itoa(offset+len(args))))
		return args, nil
	}
}

// Helper functions for building conditions

// Eq creates an equality condition.
func Eq(column string, value interface{}) Condition {
	return Condition{
		Column:   column,
		Operator: OpEqual,
		Value:    value,
		Logic:    LogicAnd,
	}
}

// NotEq creates a not-equal condition.
func NotEq(column string, value interface{}) Condition {
	return Condition{
		Column:   column,
		Operator: OpNotEqual,
		Value:    value,
		Logic:    LogicAnd,
	}
}

// Gt creates a greater-than condition.
func Gt(column string, value interface{}) Condition {
	return Condition{
		Column:   column,
		Operator: OpGreaterThan,
		Value:    value,
		Logic:    LogicAnd,
	}
}

// Gte creates a greater-than-or-equal condition.
func Gte(column string, value interface{}) Condition {
	return Condition{
		Column:   column,
		Operator: OpGreaterThanOrEqual,
		Value:    value,
		Logic:    LogicAnd,
	}
}

// Lt creates a less-than condition.
func Lt(column string, value interface{}) Condition {
	return Condition{
		Column:   column,
		Operator: OpLessThan,
		Value:    value,
		Logic:    LogicAnd,
	}
}

// Lte creates a less-than-or-equal condition.
func Lte(column string, value interface{}) Condition {
	return Condition{
		Column:   column,
		Operator: OpLessThanOrEqual,
		Value:    value,
		Logic:    LogicAnd,
	}
}

// In creates an IN condition.
func In(column string, values ...interface{}) Condition {
	return Condition{
		Column:   column,
		Operator: OpIn,
		Value:    values,
		Logic:    LogicAnd,
	}
}

// NotIn creates a NOT IN condition.
func NotIn(column string, values ...interface{}) Condition {
	return Condition{
		Column:   column,
		Operator: OpNotIn,
		Value:    values,
		Logic:    LogicAnd,
	}
}

// Like creates a LIKE condition.
func Like(column string, pattern string) Condition {
	return Condition{
		Column:   column,
		Operator: OpLike,
		Value:    pattern,
		Logic:    LogicAnd,
	}
}

// ILike creates an ILIKE condition (case-insensitive).
func ILike(column string, pattern string) Condition {
	return Condition{
		Column:   column,
		Operator: OpILike,
		Value:    pattern,
		Logic:    LogicAnd,
	}
}

// IsNull creates an IS NULL condition.
func IsNull(column string) Condition {
	return Condition{
		Column:   column,
		Operator: OpIsNull,
		Logic:    LogicAnd,
	}
}

// IsNotNull creates an IS NOT NULL condition.
func IsNotNull(column string) Condition {
	return Condition{
		Column:   column,
		Operator: OpIsNotNull,
		Logic:    LogicAnd,
	}
}

// Between creates a BETWEEN condition.
func Between(column string, min, max interface{}) Condition {
	return Condition{
		Column:   column,
		Operator: OpBetween,
		Value:    []interface{}{min, max},
		Logic:    LogicAnd,
	}
}

// Or sets the logic operator to OR for the next condition.
func Or(cond Condition) Condition {
	cond.Logic = LogicOr
	return cond
}

// Not negates a condition.
func Not(cond Condition) Condition {
	cond.Not = true
	return cond
}

// Group creates a grouped condition.
func Group(conditions ...Condition) Condition {
	return Condition{
		Group: conditions,
		Logic: LogicAnd,
	}
}

// expandInValues normalises an IN/NOT IN value into one bound parameter per
// list element. In and NotIn are variadic, so In("s", []string{"a","b"}) arrives
// as a single-element []interface{} holding the slice; without expansion that
// binds the whole slice to one placeholder and Postgres rejects it.
//
// A slice is NOT expanded when it represents one value: []byte (bytea), or a
// type implementing driver.Valuer, which has declared its own encoding.
func expandInValues(value interface{}) ([]interface{}, error) {
	if values, ok := value.([]interface{}); ok {
		if len(values) != 1 {
			return values, nil
		}
		if inner, ok := expandSlice(values[0]); ok {
			return inner, nil
		}
		return values, nil
	}
	if values, ok := expandSlice(value); ok {
		return values, nil
	}
	return nil, fmt.Errorf("IN/NOT IN operator requires a slice or []interface{} value, got %T", value)
}

func expandSlice(v interface{}) ([]interface{}, bool) {
	if v == nil {
		return nil, false
	}
	if _, ok := v.(driver.Valuer); ok {
		return nil, false
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, false
	}
	if rv.Type().Elem().Kind() == reflect.Uint8 {
		return nil, false
	}
	out := make([]interface{}, rv.Len())
	for i := range out {
		out[i] = rv.Index(i).Interface()
	}
	return out, true
}

// baseTypes maps each scalar kind that becomes an array to its predeclared type.
var baseTypes = map[reflect.Kind]reflect.Type{
	reflect.Bool: reflect.TypeFor[bool](), reflect.String: reflect.TypeFor[string](),
	reflect.Int: reflect.TypeFor[int](), reflect.Int8: reflect.TypeFor[int8](),
	reflect.Int16: reflect.TypeFor[int16](), reflect.Int32: reflect.TypeFor[int32](),
	reflect.Int64: reflect.TypeFor[int64](), reflect.Float32: reflect.TypeFor[float32](),
	reflect.Float64: reflect.TypeFor[float64](),
}

var (
	timeType     = reflect.TypeFor[time.Time]()
	durationType = reflect.TypeFor[time.Duration]()
)

// arrayArg returns values as one typed slice that pgx encodes as an array in
// every exec mode, or false. Kept as they are: predeclared scalars, time.Time,
// time.Duration and [16]byte UUID types (uuidSlice converts those). A named
// scalar with no methods becomes its base type, since pgx cannot encode []Mood
// in any mode; one with methods (String, say) is left alone, because pgx's text
// modes may encode it through them. Anything else, mixed types and nils keep
// one parameter each.
func arrayArg(values []interface{}) (interface{}, bool) {
	var elem reflect.Type
	for _, v := range values {
		if v == nil {
			return nil, false
		}
		t := reflect.TypeOf(v)
		switch base := baseTypes[t.Kind()]; {
		case t == timeType || t == durationType || t == base:
		case t.Kind() == reflect.Array && t.ConvertibleTo(uuidBytes):
		case base != nil && t.NumMethod() == 0:
			t = base
		default:
			return nil, false
		}
		if elem != nil && t != elem {
			return nil, false
		}
		elem = t
	}
	array := reflect.MakeSlice(reflect.SliceOf(elem), len(values), len(values))
	for i, v := range values {
		array.Index(i).Set(reflect.ValueOf(v).Convert(elem))
	}
	return array.Interface(), true
}
