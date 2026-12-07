package builder

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/marshallshelly/pebble-orm/pkg/schema"
)

// ---- Shared SQL builders -------------------------------------------------

type selectSpec struct {
	table     *schema.TableMetadata
	distinct  bool
	columns   []string
	joins     []Join
	where     []Condition
	groupBy   []string
	having    []Condition
	orderBy   []OrderBy
	limit     *int
	offset    *int
	forUpdate bool
}

// buildSelectSQL assembles a SELECT statement with sequential placeholder
// numbering across JOIN, WHERE and HAVING clauses.
func buildSelectSQL(s selectSpec) (string, []interface{}, error) {
	if s.table == nil {
		return "", nil, fmt.Errorf("table metadata not available")
	}

	var sql strings.Builder
	var args []interface{}
	paramNum := 1

	sql.WriteString("SELECT ")
	if s.distinct {
		sql.WriteString("DISTINCT ")
	}
	if len(s.columns) == 0 || (len(s.columns) == 1 && s.columns[0] == "*") {
		// A bare * would also return the joined tables' columns, and a shared
		// name such as id would overwrite the model's own value when scanned.
		if len(s.joins) > 0 {
			sql.WriteString(schema.QuoteReservedIdent(s.table.Name))
			sql.WriteString(".")
		}
		sql.WriteString("*")
	} else {
		sql.WriteString(strings.Join(s.columns, ", "))
	}

	sql.WriteString(" FROM ")
	sql.WriteString(schema.QuoteReservedIdent(s.table.Name))

	// JOINs: each join condition's own $1.. are renumbered to the running
	// parameter position so args never collide across clauses.
	for _, join := range s.joins {
		sql.WriteString(" ")
		sql.WriteString(string(join.Type))
		sql.WriteString(" ")
		if join.Lateral {
			sql.WriteString("LATERAL ")
		}
		sql.WriteString(join.Table)
		sql.WriteString(" ON ")
		sql.WriteString(shiftPlaceholders(join.Condition, paramNum-1))
		for _, arg := range join.Args {
			args = append(args, arg)
			paramNum++
		}
	}

	// WHERE and HAVING continue the numbering from the join args.
	if len(s.where) > 0 {
		sql.WriteString(" WHERE ")
		var err error
		if args, err = writeConditions(&sql, args, 0, s.where); err != nil {
			return "", nil, fmt.Errorf("failed to build WHERE clause: %w", err)
		}
	}

	if len(s.groupBy) > 0 {
		sql.WriteString(" GROUP BY ")
		sql.WriteString(strings.Join(s.groupBy, ", "))
	}

	if len(s.having) > 0 {
		sql.WriteString(" HAVING ")
		var err error
		if args, err = writeConditions(&sql, args, 0, s.having); err != nil {
			return "", nil, fmt.Errorf("failed to build HAVING clause: %w", err)
		}
	}

	for i, order := range s.orderBy {
		if i == 0 {
			sql.WriteString(" ORDER BY ")
		} else {
			sql.WriteString(", ")
		}
		sql.WriteString(order.Column)
		sql.WriteByte(' ')
		sql.WriteString(string(order.Direction))
		if order.NullsPos != NullsDefault {
			sql.WriteByte(' ')
			sql.WriteString(string(order.NullsPos))
		}
	}

	var buf [20]byte
	if s.limit != nil {
		sql.WriteString(" LIMIT ")
		sql.Write(strconv.AppendInt(buf[:0], int64(*s.limit), 10))
	}
	if s.offset != nil {
		sql.WriteString(" OFFSET ")
		sql.Write(strconv.AppendInt(buf[:0], int64(*s.offset), 10))
	}
	if s.forUpdate {
		sql.WriteString(" FOR UPDATE")
	}

	return sql.String(), args, nil
}

// buildCountSQL assembles a SELECT COUNT(*) statement with an optional WHERE.
func buildCountSQL(table *schema.TableMetadata, where []Condition) (string, []interface{}, error) {
	if table == nil {
		return "", nil, fmt.Errorf("table metadata not available")
	}
	var sql strings.Builder
	sql.WriteString("SELECT COUNT(*) FROM ")
	sql.WriteString(schema.QuoteReservedIdent(table.Name))

	var args []interface{}
	if len(where) > 0 {
		sql.WriteString(" WHERE ")
		var err error
		if args, err = writeConditions(&sql, nil, 0, where); err != nil {
			return "", nil, err
		}
	}
	return sql.String(), args, nil
}

type insertSpec struct {
	table      *schema.TableMetadata
	rows       []interface{}
	returning  []string
	onConflict *OnConflict
}

// buildInsertSQL assembles a multi-row INSERT. Each row is reduced to the
// columns it would insert on its own (zero values on defaulted columns are
// left out); the column list is every column some row sets, in table order,
// and a row that leaves one out gets DEFAULT there. A row therefore stores the
// same values in a batch as it would alone, whatever order the rows come in.
func buildInsertSQL(s insertSpec) (string, []interface{}, error) {
	if s.table == nil {
		return "", nil, fmt.Errorf("table metadata not available")
	}
	if len(s.rows) == 0 {
		return "", nil, fmt.Errorf("no values to insert")
	}

	var sql strings.Builder
	var args []interface{}
	paramNum := 1

	sql.WriteString("INSERT INTO ")
	sql.WriteString(schema.QuoteReservedIdent(s.table.Name))

	// rowValues[i][c] is row i's value for table column c, or unset.
	ncols := len(s.table.Columns)
	info := fieldPlan(s.table, s.table.GoType)
	insertable := insertColumns(s.table, info, true)
	flat := make([]interface{}, len(s.rows)*ncols)
	rowValues := make([][]interface{}, len(s.rows))
	used := make([]bool, ncols)
	for i, row := range s.rows {
		v := reflect.ValueOf(row)
		if v.Kind() == reflect.Pointer && v.Type().Elem() == s.table.GoType && !v.IsNil() {
			v = v.Elem()
		}
		if !v.IsValid() || v.Type() != s.table.GoType {
			return "", nil, fmt.Errorf("row %d is %T, not %s", i, row, s.table.GoType)
		}
		values := flat[i*ncols : (i+1)*ncols : (i+1)*ncols]
		if err := insertValues(v, s.table, info, insertable, values); err != nil {
			return "", nil, fmt.Errorf("failed to extract values from row %d: %w", i, err)
		}
		for c, value := range values {
			if value != unset {
				used[c] = true
			}
		}
		rowValues[i] = values
	}
	var columns []int
	for c := range s.table.Columns {
		if used[c] {
			columns = append(columns, c)
		}
	}
	// Every column left to its default: "() VALUES ()" is a syntax error, and
	// DEFAULT VALUES takes one row only, so name a column and default it.
	if len(columns) == 0 && len(s.table.Columns) > 0 {
		columns = []int{0}
	}

	sql.WriteString(" (")
	for j, c := range columns {
		if j > 0 {
			sql.WriteString(", ")
		}
		sql.WriteString(schema.QuoteReservedIdent(s.table.Columns[c].Name))
	}
	sql.WriteString(") VALUES ")

	args = make([]interface{}, 0, len(s.rows)*len(columns))
	var num []byte
	for i, values := range rowValues {
		if i > 0 {
			sql.WriteString(", ")
		}
		sql.WriteByte('(')
		for j, c := range columns {
			if j > 0 {
				sql.WriteString(", ")
			}
			if values[c] == unset {
				sql.WriteString("DEFAULT")
				continue
			}
			num = strconv.AppendInt(append(num[:0], '$'), int64(paramNum), 10)
			sql.Write(num)
			paramNum++
			args = append(args, values[c])
		}
		sql.WriteByte(')')
	}

	if s.onConflict != nil {
		sql.WriteString(" ON CONFLICT")
		if len(s.onConflict.Columns) > 0 {
			sql.WriteString(" (")
			sql.WriteString(strings.Join(s.onConflict.Columns, ", "))
			sql.WriteString(")")
		}
		if s.onConflict.Action == DoNothing {
			sql.WriteString(" DO NOTHING")
		} else if s.onConflict.Action == DoUpdate {
			sql.WriteString(" ")
			sql.WriteString(string(DoUpdate))
			if len(s.onConflict.Updates) > 0 {
				updates := make([]string, 0, len(s.onConflict.Updates))
				for _, col := range slices.Sorted(maps.Keys(s.onConflict.Updates)) {
					value, err := setValue(s.table, col, s.onConflict.Updates[col])
					if err != nil {
						return "", nil, err
					}
					updates = append(updates, fmt.Sprintf("%s = $%d", schema.QuoteReservedIdent(col), paramNum))
					paramNum++
					args = append(args, value)
				}
				sql.WriteString(" ")
				sql.WriteString(strings.Join(updates, ", "))
			}
		}
	}

	if len(s.returning) > 0 {
		sql.WriteString(" RETURNING ")
		sql.WriteString(strings.Join(s.returning, ", "))
	}

	return sql.String(), args, nil
}

// setValue prepares a value assigned to a column by name the way an inserted
// field is prepared, so JSONB and UUID slices encode in every exec mode.
func setValue(table *schema.TableMetadata, column string, value interface{}) (interface{}, error) {
	col := table.GetColumnByName(column)
	if col == nil || value == nil {
		return value, nil
	}
	return columnValue(*col, value)
}

// unset marks a column a row leaves to its default; nil would be SQL NULL.
var unset interface{} = new(struct{ unset bool })

type updateSpec struct {
	table     *schema.TableMetadata
	sets      []setClause
	where     []Condition
	returning []string
}

// buildUpdateSQL assembles an UPDATE with SET assignments numbered before WHERE.
func buildUpdateSQL(s updateSpec) (string, []interface{}, error) {
	if s.table == nil {
		return "", nil, fmt.Errorf("table metadata not available")
	}
	if len(s.sets) == 0 {
		return "", nil, fmt.Errorf("no columns to update")
	}

	var sql strings.Builder
	args := make([]interface{}, 0, len(s.sets)+len(s.where))

	sql.WriteString("UPDATE ")
	sql.WriteString(schema.QuoteReservedIdent(s.table.Name))
	sql.WriteString(" SET ")

	for i, set := range s.sets {
		value, err := setValue(s.table, set.column, set.value)
		if err != nil {
			return "", nil, err
		}
		if i > 0 {
			sql.WriteString(", ")
		}
		sql.WriteString(schema.QuoteReservedIdent(set.column))
		sql.WriteString(" = ")
		args = bind(&sql, args, 0, value)
	}

	if len(s.where) > 0 {
		sql.WriteString(" WHERE ")
		var err error
		if args, err = writeConditions(&sql, args, 0, s.where); err != nil {
			return "", nil, fmt.Errorf("failed to build WHERE clause: %w", err)
		}
	}

	if len(s.returning) > 0 {
		sql.WriteString(" RETURNING ")
		sql.WriteString(strings.Join(s.returning, ", "))
	}

	return sql.String(), args, nil
}

type deleteSpec struct {
	table     *schema.TableMetadata
	where     []Condition
	returning []string
}

// buildDeleteSQL assembles a DELETE statement.
func buildDeleteSQL(s deleteSpec) (string, []interface{}, error) {
	if s.table == nil {
		return "", nil, fmt.Errorf("table metadata not available")
	}

	var sql strings.Builder
	var args []interface{}

	sql.WriteString("DELETE FROM ")
	sql.WriteString(schema.QuoteReservedIdent(s.table.Name))

	if len(s.where) > 0 {
		sql.WriteString(" WHERE ")
		var err error
		if args, err = writeConditions(&sql, nil, 0, s.where); err != nil {
			return "", nil, fmt.Errorf("failed to build WHERE clause: %w", err)
		}
	}

	if len(s.returning) > 0 {
		sql.WriteString(" RETURNING ")
		sql.WriteString(strings.Join(s.returning, ", "))
	}

	return sql.String(), args, nil
}

// ---- Shared execution ----------------------------------------------------

// toAnySlice converts a typed slice to []interface{} for the shared builders.
func toAnySlice[T any](values []T) []interface{} {
	out := make([]interface{}, len(values))
	for i := range values {
		out[i] = values[i]
	}
	return out
}

// queryRows scans every row of the query into a []T, then loads any preloads
// through the same executor (so it works inside a transaction). Result rows are
// closed before preload queries, which a single-connection transaction requires.
func queryRows[T any](ctx context.Context, db DB, table *schema.TableMetadata, sqlStr string, args []interface{}, preloads []string) ([]T, error) {
	rows, err := db.Query(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []T
	var zero T
	scanner := newRowScanner(table)
	for rows.Next() {
		// Scanned in place: a separate item would be copied, and escape.
		results = append(results, zero)
		if err := scanner.scan(rows, &results[len(results)-1]); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(preloads) > 0 && len(results) > 0 {
		rows.Close()
		loader := &relationshipLoader{exec: db, table: table, preloads: preloads}
		if err := loader.loadRelationships(ctx, &results); err != nil {
			return nil, err
		}
	}
	return results, nil
}

// execWrite runs a write statement, returning the affected/returned row count.
func execWrite(ctx context.Context, db DB, sqlStr string, args []interface{}, hasReturning bool) (int64, error) {
	if !hasReturning {
		tag, err := db.Exec(ctx, sqlStr, args...)
		return tag.RowsAffected(), err
	}
	rows, err := db.Query(ctx, sqlStr, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var count int64
	for rows.Next() {
		count++
	}
	return count, rows.Err()
}

// queryCount runs a COUNT(*) statement.
func queryCount(ctx context.Context, db DB, sqlStr string, args []interface{}) (int64, error) {
	var count int64
	if err := db.QueryRow(ctx, sqlStr, args...).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}
