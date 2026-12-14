package builder

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/marshallshelly/pebble-orm/pkg/schema"
)

// rowScanner scans the rows of one result into structs of one table. Which
// field each column goes to is worked out on the first row and reused for the
// rest; the per-type part of that comes from fieldPlan's cache, so a result
// only matches column names to positions. Use a new rowScanner for each result.
type rowScanner struct {
	table      *schema.TableMetadata
	structType reflect.Type
	fields     []scanField
	targets    []any
	discard    any
	key        any // when set, receives result column 0
}

// scanField is where one result column goes in the struct.
type scanField struct {
	position int // the column's position in the result
	fieldInfo
}

func newRowScanner(table *schema.TableMetadata) *rowScanner {
	return &rowScanner{table: table}
}

// scan reads the current row into dest, a pointer to a struct.
func (s *rowScanner) scan(rows pgx.Rows, dest any) error {
	destValue := reflect.ValueOf(dest)
	if destValue.Kind() != reflect.Pointer {
		return fmt.Errorf("dest must be a pointer to struct")
	}

	destValue = destValue.Elem()
	if destValue.Kind() != reflect.Struct {
		return fmt.Errorf("dest must be a pointer to struct")
	}

	if s.structType != destValue.Type() {
		s.plan(rows, destValue.Type())
	}

	var jsonbTargets []*jsonbScanTarget
	var arrayTargets []*arrayScanTarget

	base := reflect.ValueOf(dest).UnsafePointer()
	for i := range s.fields {
		f := &s.fields[i]
		if f.ptrType != nil {
			s.targets[f.position] = fieldPointer(f.ptrType, base, f.offset)
			continue
		}
		field := destValue.FieldByIndex(f.index)
		switch {
		case f.jsonb:
			target := &jsonbScanTarget{field: field}
			s.targets[f.position] = target
			jsonbTargets = append(jsonbTargets, target)
		case f.array != nil:
			target := &arrayScanTarget{field: field, dest: reflect.New(f.array)}
			s.targets[f.position] = target.dest.Interface()
			arrayTargets = append(arrayTargets, target)
		default:
			s.targets[f.position] = field.Addr().Interface()
		}
	}

	if err := rows.Scan(s.targets...); err != nil {
		return fmt.Errorf("failed to scan row: %w", err)
	}

	// Post-process JSONB targets - unmarshal into actual field types
	for _, target := range jsonbTargets {
		if err := target.unmarshalIntoField(); err != nil {
			return fmt.Errorf("failed to unmarshal JSONB: %w", err)
		}
	}

	// Post-process array targets - convert underlying slices to the named types
	for _, target := range arrayTargets {
		target.field.Set(target.dest.Elem().Convert(target.field.Type()))
	}

	return nil
}

// plan maps the result's columns to fields of t. A column the table doesn't
// define, or whose field can't be set, is read and discarded; a column the
// result repeats takes its last value.
func (s *rowScanner) plan(rows pgx.Rows, t reflect.Type) {
	fieldDescriptions := rows.FieldDescriptions()
	info := fieldPlan(s.table, t)

	s.structType = t
	s.fields = make([]scanField, 0, len(s.table.Columns))
	for c, col := range s.table.Columns {
		if info[c].index == nil {
			continue
		}
		for i, fieldDescription := range slices.Backward(fieldDescriptions) {
			if fieldDescription.Name == col.Name {
				s.fields = append(s.fields, scanField{position: i, fieldInfo: info[c]})
				break
			}
		}
	}

	s.targets = make([]any, len(fieldDescriptions))
	for i := range s.targets {
		s.targets[i] = &s.discard
	}
	if s.key != nil && len(s.targets) > 0 {
		s.targets[0] = s.key
	}
}

// arrayScanTarget scans an array column into the field's underlying slice
// type (e.g. []string for a named []string with its own Scan) so pgx decodes it natively in
// both text and binary formats, then converts to the named field type.
type arrayScanTarget struct {
	field reflect.Value
	dest  reflect.Value // pointer to a value of the underlying slice type
}

// arrayScanType returns the underlying slice type to scan an array column into
// when its field is a named slice type implementing sql.Scanner (other than
// []byte), or nil if direct scanning should be used. pgx then decodes the array
// natively instead of handing sql.Scanner raw binary wire bytes under the
// default extended protocol.
func arrayScanType(col schema.ColumnMetadata, t reflect.Type) reflect.Type {
	if !strings.HasSuffix(col.SQLType, "[]") {
		return nil
	}
	if t.Kind() != reflect.Slice || t.Elem().Kind() == reflect.Uint8 {
		return nil
	}
	if t.Name() == "" || !implementsScanner(t) {
		return nil // plain slices ([]string etc.) already decode natively
	}
	return reflect.SliceOf(t.Elem())
}

// jsonbScanTarget is an intermediate scan target for JSONB columns
// that don't implement sql.Scanner.
type jsonbScanTarget struct {
	field reflect.Value
	data  []byte
}

// Scan implements sql.Scanner for intermediate JSONB scanning.
func (j *jsonbScanTarget) Scan(value any) error {
	if value == nil {
		return nil
	}

	switch v := value.(type) {
	case []byte:
		j.data = v
	case string:
		j.data = []byte(v)
	default:
		// If pgx already decoded it, marshal back to JSON for re-decoding
		var err error
		j.data, err = json.Marshal(v)
		if err != nil {
			return fmt.Errorf("failed to marshal decoded JSONB: %w", err)
		}
	}
	return nil
}

var (
	stringType = reflect.TypeFor[string]()
	bytesType  = reflect.TypeFor[[]byte]()
)

// unmarshalIntoField unmarshals the scanned JSON data into the target field.
func (j *jsonbScanTarget) unmarshalIntoField() error {
	if j.data == nil {
		return nil
	}

	// As pgx's JSONCodec: a string or []byte gets the JSON text itself.
	switch j.field.Type() {
	case stringType:
		j.field.SetString(string(j.data))
		return nil
	case bytesType:
		j.field.SetBytes(bytes.Clone(j.data))
		return nil
	}
	return json.Unmarshal(j.data, j.field.Addr().Interface())
}

// implementsScanner checks if a type implements sql.Scanner.
func implementsScanner(t reflect.Type) bool {
	scannerType := reflect.TypeOf((*interface{ Scan(any) error })(nil)).Elem()

	// Check the type itself
	if t.Implements(scannerType) {
		return true
	}

	// Check pointer to the type
	if reflect.PointerTo(t).Implements(scannerType) {
		return true
	}

	return false
}

// implementsValuer checks if a type implements driver.Valuer.
func implementsValuer(t reflect.Type) bool {
	valuerType := reflect.TypeFor[driver.Valuer]()

	// Check the type itself
	if t.Implements(valuerType) {
		return true
	}

	// Check pointer to the type
	if reflect.PointerTo(t).Implements(valuerType) {
		return true
	}

	return false
}

// fieldInfo is where one table column lives in a Go type and how it scans.
type fieldInfo struct {
	index []int // reflect index path; nil when the type has no settable field
	// jsonb: a nullable JSONB column into a field that can't be nil. pgx's JSON
	// codec decodes every other JSONB field itself, but refuses NULL into a
	// struct or scalar; these are scanned as bytes and unmarshalled, so NULL
	// leaves the zero value.
	jsonb bool
	array reflect.Type

	// For a field scanned directly and reached without a pointer: its byte
	// offset in the struct, and the type word of a *F interface, so a row's
	// scan target is built like &u.Name rather than by Addr().Interface(),
	// whose pointer-type lookup was half of a row's cost.
	offset  uintptr
	ptrType unsafe.Pointer
}

// nilable reports whether pgx can scan SQL NULL into a value of kind k.
func nilable(k reflect.Kind) bool {
	return k == reflect.Pointer || k == reflect.Slice || k == reflect.Map || k == reflect.Interface
}

// eface is the layout of an interface{} value.
type eface struct{ typ, data unsafe.Pointer }

// fieldPointer returns the field at base+offset as an interface{} holding a
// pointer whose type word is ptrType.
func fieldPointer(ptrType, base unsafe.Pointer, offset uintptr) any {
	var p any
	e := (*eface)(unsafe.Pointer(&p))
	e.typ, e.data = ptrType, unsafe.Add(base, offset)
	return p
}

// directField returns the offset of the field at index in t and the type word
// of a pointer to it, or ok false when the path goes through a pointer.
func directField(t reflect.Type, index []int) (offset uintptr, ptrType unsafe.Pointer, ok bool) {
	for i, n := range index {
		if t.Kind() != reflect.Struct {
			return 0, nil, false
		}
		f := t.Field(n)
		offset += f.Offset
		t = f.Type
		if i < len(index)-1 && t.Kind() == reflect.Pointer {
			return 0, nil, false
		}
	}
	sample := reflect.New(t).Interface()
	return offset, (*eface)(unsafe.Pointer(&sample)).typ, true
}

// fieldPlans caches fieldPlan per table and Go type: FieldByName on every
// column of every row was a third of an insert's cost, and redoing it for
// every result was half a single-row select's allocations.
var fieldPlans sync.Map

type fieldPlanKey struct {
	table *schema.TableMetadata
	typ   reflect.Type
}

// fieldPlan describes, for each column of table, its field in t.
func fieldPlan(table *schema.TableMetadata, t reflect.Type) []fieldInfo {
	key := fieldPlanKey{table, t}
	if v, ok := fieldPlans.Load(key); ok {
		return v.([]fieldInfo)
	}
	zero := reflect.New(t).Elem()
	plan := make([]fieldInfo, len(table.Columns))
	for i, col := range table.Columns {
		f, ok := t.FieldByName(col.GoField)
		if !ok {
			continue
		}
		if v, err := zero.FieldByIndexErr(f.Index); err != nil || !v.CanSet() {
			continue
		}
		info := fieldInfo{
			index: f.Index,
			jsonb: col.IsJSONB && col.Nullable && !implementsScanner(f.Type) && !nilable(f.Type.Kind()),
			array: arrayScanType(col, f.Type),
		}
		if !info.jsonb && info.array == nil {
			info.offset, info.ptrType, _ = directField(t, f.Index)
		}
		plan[i] = info
	}
	fieldPlans.Store(key, plan)
	return plan
}

// structToValues converts a struct to the column names and values an INSERT
// of it sets; see insertColumns and insertValues.
func structToValues(model any, table *schema.TableMetadata, skipPrimaryKey bool) ([]string, []any, error) {
	modelValue := reflect.Indirect(reflect.ValueOf(model))
	if modelValue.Kind() != reflect.Struct {
		return nil, nil, fmt.Errorf("model must be a struct")
	}
	info := fieldPlan(table, modelValue.Type())
	values := make([]any, len(table.Columns))
	if err := insertValues(modelValue, table, info, insertColumns(table, info, skipPrimaryKey), values); err != nil {
		return nil, nil, err
	}
	var columns []string
	var set []any
	for c, v := range values {
		if v != unset {
			columns = append(columns, table.Columns[c].Name)
			set = append(set, v)
		}
	}
	return columns, set, nil
}

// insertColumns reports, per table column, whether an INSERT can ever set it:
// not an auto-increment primary key when skipPrimaryKey, not generated (the
// database computes those, and PostgreSQL rejects a value with 428C9), and
// with a field in the model.
func insertColumns(table *schema.TableMetadata, info []fieldInfo, skipPrimaryKey bool) []bool {
	insertable := make([]bool, len(table.Columns))
	for c, col := range table.Columns {
		insertable[c] = info[c].index != nil && col.Generated == nil &&
			!(skipPrimaryKey && col.AutoIncrement && table.IsPrimaryKey(col.Name))
	}
	return insertable
}

// insertValues fills values, one per table column, with what an INSERT of
// model sets, and unset for a column it leaves to the database. A zero field
// is left out when its column has a default, an identity or a sequence: that
// lets a plain `ID string` with default(gen_random_uuid()) work without a
// pointer. JSONB values are marshalled.
func insertValues(model reflect.Value, table *schema.TableMetadata, info []fieldInfo, insertable []bool, values []any) error {
	for c, col := range table.Columns {
		values[c] = unset
		if !insertable[c] {
			continue
		}
		field := model.FieldByIndex(info[c].index)
		if (col.Default != nil || col.Identity != nil || col.AutoIncrement) && field.IsZero() {
			continue
		}
		value, err := columnValue(col, field.Interface())
		if err != nil {
			return err
		}
		values[c] = value
	}
	return nil
}

// columnValue returns the value to bind for a single column, marshaling JSONB
// columns whose type does not implement driver.Valuer.
func columnValue(col schema.ColumnMetadata, value any) (any, error) {
	if col.IsJSONB && !implementsValuer(reflect.TypeOf(value)) {
		jsonBytes, err := marshalJSONB(value)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal JSONB field %s: %w", col.GoField, err)
		}
		return jsonBytes, nil
	}
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer && !v.IsNil() {
		v = v.Elem()
	}
	if ids, ok := uuidSlice(v); ok {
		return ids, nil
	}
	return value, nil
}

var uuidBytes = reflect.TypeFor[[16]byte]()

// uuidSlice converts a non-nil slice of a [16]byte type (uuid.UUID from the
// stdlib or google/uuid) to []pgtype.UUID. pgx registers that slice type but no
// []T for the others, so without the column's type, as in exec and
// simple_protocol modes, it cannot encode them.
func uuidSlice(v reflect.Value) ([]pgtype.UUID, bool) {
	if v.Kind() != reflect.Slice || v.IsNil() || v.Type().Elem().Kind() != reflect.Array || !v.Type().Elem().ConvertibleTo(uuidBytes) {
		return nil, false
	}
	ids := make([]pgtype.UUID, v.Len())
	for i := range ids {
		ids[i] = pgtype.UUID{Bytes: v.Index(i).Convert(uuidBytes).Interface().([16]byte), Valid: true}
	}
	return ids, true
}

// marshalJSONB prepares a value for a JSONB column the way pgx's JSONCodec
// does, so it also works in exec and simple_protocol modes, where pgx doesn't
// know the column is JSON. A string or []byte (named or not, unless it has its
// own MarshalJSON) is JSON text already and goes as is; anything else is
// marshalled. The result is a string: a []byte would be sent as bytea. A nil
// pointer, interface, slice or map is SQL NULL, not JSON null.
func marshalJSONB(value any) (any, error) {
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Invalid:
		return nil, nil
	case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map:
		if v.IsNil() {
			return nil, nil
		}
	}
	switch x := value.(type) {
	case string:
		return x, nil
	case []byte:
		return string(x), nil
	case json.RawMessage:
		return string(x), nil
	case json.Marshaler:
	default:
		switch {
		case v.Kind() == reflect.Pointer:
			return marshalJSONB(v.Elem().Interface())
		case v.Kind() == reflect.String:
			return v.String(), nil
		case v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8:
			return string(v.Bytes()), nil
		}
	}

	jsonBytes, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return string(jsonBytes), nil
}
