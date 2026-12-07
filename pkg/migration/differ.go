package migration

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/marshallshelly/pebble-orm/pkg/schema"
)

// Differ compares schemas and generates diffs.
type Differ struct{}

// NewDiffer creates a new schema differ.
func NewDiffer() *Differ {
	return &Differ{}
}

// Compare compares code schema (from structs) with database schema.
// codeSchema: TableMetadata from parsing Go structs
// dbSchema: TableMetadata from introspecting database
func (d *Differ) Compare(codeSchema, dbSchema map[string]*schema.TableMetadata) *SchemaDiff {
	diff := &SchemaDiff{
		TablesAdded:       make([]schema.TableMetadata, 0),
		TablesDropped:     make([]schema.TableMetadata, 0),
		TablesModified:    make([]TableDiff, 0),
		EnumTypesAdded:    make([]schema.EnumType, 0),
		EnumTypesDropped:  make([]schema.EnumType, 0),
		EnumTypesModified: make([]EnumTypeDiff, 0),
	}

	// Find tables that exist in code but not in DB (need to create)
	for tableName, codeTable := range codeSchema {
		if _, exists := dbSchema[tableName]; !exists {
			diff.TablesAdded = append(diff.TablesAdded, *codeTable)
		}
	}

	// Find tables that exist in DB but not in code (need to drop)
	for tableName, dbTable := range dbSchema {
		if _, exists := codeSchema[tableName]; !exists {
			diff.TablesDropped = append(diff.TablesDropped, *dbTable)
		}
	}

	// Find tables that exist in both (check for modifications)
	for tableName, codeTable := range codeSchema {
		if dbTable, exists := dbSchema[tableName]; exists {
			tableDiff := d.compareTable(codeTable, dbTable)
			if tableDiff.HasChanges() {
				diff.TablesModified = append(diff.TablesModified, tableDiff)
			}
		}
	}

	// Compare enum types across all tables
	d.compareEnumTypes(codeSchema, dbSchema, diff)

	// Compare domain types across all tables (add/drop by name)
	codeDomains := collectDomains(codeSchema)
	dbDomains := collectDomains(dbSchema)
	for name, dom := range codeDomains {
		if _, exists := dbDomains[name]; !exists {
			diff.DomainsAdded = append(diff.DomainsAdded, dom)
		}
	}
	for name, dom := range dbDomains {
		if _, exists := codeDomains[name]; !exists {
			diff.DomainsDropped = append(diff.DomainsDropped, dom)
		}
	}

	// Extensions are add-only: never drop a database extension, since a database
	// carries system extensions (plpgsql, ...) that pebble does not manage.
	dbExtensions := collectExtensions(dbSchema)
	for ext := range collectExtensions(codeSchema) {
		if !dbExtensions[ext] {
			diff.ExtensionsAdded = append(diff.ExtensionsAdded, ext)
		}
	}
	sort.Strings(diff.ExtensionsAdded)

	sortDiff(diff)
	return diff
}

// sortDiff puts a diff in a fixed order, so the same schemas always generate the
// same migration: the comparisons above walk maps. Columns keep the order they
// are declared in; everything else sorts by name.
func sortDiff(diff *SchemaDiff) {
	byTable := func(a, b schema.TableMetadata) int { return cmp.Compare(a.Name, b.Name) }
	byEnum := func(a, b schema.EnumType) int { return cmp.Compare(a.Name, b.Name) }
	byDomain := func(a, b schema.DomainType) int { return cmp.Compare(a.Name, b.Name) }
	byColumn := func(a, b schema.ColumnMetadata) int {
		return cmp.Or(cmp.Compare(a.Position, b.Position), cmp.Compare(a.Name, b.Name))
	}
	byIndex := func(a, b schema.IndexMetadata) int { return cmp.Compare(a.Name, b.Name) }
	byForeignKey := func(a, b schema.ForeignKeyMetadata) int { return cmp.Compare(a.Name, b.Name) }
	byConstraint := func(a, b schema.ConstraintMetadata) int { return cmp.Compare(a.Name, b.Name) }

	slices.SortFunc(diff.TablesAdded, byTable)
	slices.SortFunc(diff.TablesDropped, byTable)
	slices.SortFunc(diff.TablesModified, func(a, b TableDiff) int { return cmp.Compare(a.TableName, b.TableName) })
	slices.SortFunc(diff.EnumTypesAdded, byEnum)
	slices.SortFunc(diff.EnumTypesDropped, byEnum)
	slices.SortFunc(diff.EnumTypesModified, func(a, b EnumTypeDiff) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortFunc(diff.DomainsAdded, byDomain)
	slices.SortFunc(diff.DomainsDropped, byDomain)

	for i := range diff.TablesModified {
		t := &diff.TablesModified[i]
		slices.SortFunc(t.ColumnsAdded, byColumn)
		slices.SortFunc(t.ColumnsDropped, byColumn)
		slices.SortFunc(t.ColumnsModified, func(a, b ColumnDiff) int {
			return byColumn(a.NewColumn, b.NewColumn)
		})
		slices.SortFunc(t.IndexesAdded, byIndex)
		slices.SortFunc(t.IndexesDropped, byIndex)
		slices.SortFunc(t.ForeignKeysAdded, byForeignKey)
		slices.SortFunc(t.ForeignKeysDropped, byForeignKey)
		slices.SortFunc(t.ConstraintsAdded, byConstraint)
		slices.SortFunc(t.ConstraintsDropped, byConstraint)
	}
}

// tablesByName returns the tables in name order, so that when two define the
// same enum or domain the same definition always wins.
func tablesByName(tables map[string]*schema.TableMetadata) []*schema.TableMetadata {
	names := slices.Sorted(maps.Keys(tables))
	out := make([]*schema.TableMetadata, len(names))
	for i, name := range names {
		out[i] = tables[name]
	}
	return out
}

func collectDomains(tables map[string]*schema.TableMetadata) map[string]schema.DomainType {
	out := make(map[string]schema.DomainType)
	for _, table := range tablesByName(tables) {
		for _, dom := range table.Domains {
			if _, exists := out[dom.Name]; !exists {
				out[dom.Name] = dom
			}
		}
	}
	return out
}

func collectExtensions(tables map[string]*schema.TableMetadata) map[string]bool {
	out := make(map[string]bool)
	for _, table := range tables {
		for _, ext := range table.Extensions {
			out[ext] = true
		}
	}
	return out
}

// compareTable compares two versions of the same table.
func (d *Differ) compareTable(codeTable, dbTable *schema.TableMetadata) TableDiff {
	diff := TableDiff{
		TableName:          codeTable.Name,
		ColumnsAdded:       make([]schema.ColumnMetadata, 0),
		ColumnsDropped:     make([]schema.ColumnMetadata, 0),
		ColumnsModified:    make([]ColumnDiff, 0),
		IndexesAdded:       make([]schema.IndexMetadata, 0),
		IndexesDropped:     make([]schema.IndexMetadata, 0),
		ForeignKeysAdded:   make([]schema.ForeignKeyMetadata, 0),
		ForeignKeysDropped: make([]schema.ForeignKeyMetadata, 0),
		ConstraintsAdded:   make([]schema.ConstraintMetadata, 0),
		ConstraintsDropped: make([]schema.ConstraintMetadata, 0),
	}

	// Compare columns
	d.compareColumns(codeTable, dbTable, &diff)

	// Compare primary key
	d.comparePrimaryKey(codeTable, dbTable, &diff)

	// Compare indexes
	d.compareIndexes(codeTable, dbTable, &diff)

	// Compare foreign keys
	d.compareForeignKeys(codeTable, dbTable, &diff)

	// Compare constraints
	d.compareConstraints(codeTable, dbTable, &diff)

	return diff
}

// compareColumns compares columns between code and database.
func (d *Differ) compareColumns(codeTable, dbTable *schema.TableMetadata, diff *TableDiff) {
	// Build maps for easier lookup
	codeColumns := make(map[string]schema.ColumnMetadata)
	for _, col := range codeTable.Columns {
		codeColumns[col.Name] = col
	}

	dbColumns := make(map[string]schema.ColumnMetadata)
	for _, col := range dbTable.Columns {
		dbColumns[col.Name] = col
	}

	// Find columns to add (in code but not in DB)
	for colName, codeCol := range codeColumns {
		if _, exists := dbColumns[colName]; !exists {
			diff.ColumnsAdded = append(diff.ColumnsAdded, codeCol)
		}
	}

	// Find columns to drop (in DB but not in code)
	for colName, dbCol := range dbColumns {
		if _, exists := codeColumns[colName]; !exists {
			diff.ColumnsDropped = append(diff.ColumnsDropped, dbCol)
		}
	}

	// Find modified columns (exist in both but differ)
	for colName, codeCol := range codeColumns {
		if dbCol, exists := dbColumns[colName]; exists {
			colDiff := d.compareColumn(codeCol, dbCol)
			if colDiff.hasChanges() {
				diff.ColumnsModified = append(diff.ColumnsModified, colDiff)
			}
		}
	}
}

// compareColumn compares two versions of the same column.
func (d *Differ) compareColumn(codeCol, dbCol schema.ColumnMetadata) ColumnDiff {
	return ColumnDiff{
		ColumnName: codeCol.Name,
		OldColumn:  dbCol,
		NewColumn:  codeCol,

		// Compare SQL type (normalize for comparison)
		TypeChanged: !d.isSameType(codeCol.SQLType, dbCol.SQLType),

		// Compare nullability
		NullChanged: (codeCol.Nullable != dbCol.Nullable),

		// Compare default value with special handling for serial/autoincrement columns
		DefaultChanged: !d.isSameDefaultWithSerial(codeCol, dbCol),
	}
}

// hasChanges returns true if the column has any changes.
func (c *ColumnDiff) hasChanges() bool {
	return c.TypeChanged || c.NullChanged || c.DefaultChanged
}

// comparePrimaryKey compares primary keys.
func (d *Differ) comparePrimaryKey(codeTable, dbTable *schema.TableMetadata, diff *TableDiff) {
	codePK := codeTable.PrimaryKey
	dbPK := dbTable.PrimaryKey

	// Both nil - no change
	if codePK == nil && dbPK == nil {
		return
	}

	// One is nil - change
	if (codePK == nil) != (dbPK == nil) {
		diff.PrimaryKeyChanged = &PrimaryKeyChange{
			Old: dbPK,
			New: codePK,
		}
		return
	}

	// Both exist - compare columns
	if !d.isSameStringSlice(codePK.Columns, dbPK.Columns) {
		diff.PrimaryKeyChanged = &PrimaryKeyChange{
			Old: dbPK,
			New: codePK,
		}
	}
}

// compareIndexes compares indexes.
func (d *Differ) compareIndexes(codeTable, dbTable *schema.TableMetadata, diff *TableDiff) {
	// Build maps for easier lookup
	// Names are keyed as PostgreSQL stores them (see identKey).
	codeIndexes := make(map[string]schema.IndexMetadata)
	for _, idx := range codeTable.Indexes {
		codeIndexes[identKey(idx.Name)] = idx
	}

	dbIndexes := make(map[string]schema.IndexMetadata)
	for _, idx := range dbTable.Indexes {
		dbIndexes[identKey(idx.Name)] = idx
	}

	// Find indexes to add or replace (modified)
	for idxName, codeIdx := range codeIndexes {
		if dbIdx, exists := dbIndexes[idxName]; !exists {
			// Index doesn't exist - add it
			diff.IndexesAdded = append(diff.IndexesAdded, codeIdx)
		} else {
			// Index exists - check if it's different
			if !d.isSameIndex(codeIdx, dbIdx) {
				// Index is different - drop old and recreate with new definition
				diff.IndexesDropped = append(diff.IndexesDropped, dbIdx)
				diff.IndexesAdded = append(diff.IndexesAdded, codeIdx)
			}
		}
	}

	// Find indexes to drop (only those that don't exist in code and weren't already marked for drop)
	for idxName, dbIdx := range dbIndexes {
		if _, exists := codeIndexes[idxName]; !exists {
			// Check if not already in IndexesDropped (from modification case)
			alreadyDropped := slices.ContainsFunc(diff.IndexesDropped, func(idx schema.IndexMetadata) bool {
				return identKey(idx.Name) == idxName
			})
			if !alreadyDropped {
				diff.IndexesDropped = append(diff.IndexesDropped, dbIdx)
			}
		}
	}
}

// reIndexCast matches a PostgreSQL type cast (::text, ::character varying,
// ::numeric(10,2), ::regconfig, ::"char", ::integer[]) so it can be stripped.
// Multi-word type names are listed first so alternation prefers them.
var reIndexCast = regexp.MustCompile(`(?i)::\s*(?:character varying|bit varying|double precision|timestamp with time zone|timestamp without time zone|time with time zone|time without time zone|"[^"]+"|[a-z_][a-z0-9_]*)(?:\s*\([0-9,\s]*\))?(?:\[\])?`)

// normalizeIndexSQL canonicalizes an index expression or partial-index predicate
// so an authored form and PostgreSQL's stored form compare equal. PostgreSQL
// rewrites these when it stores them — adding type casts (lower(email) becomes
// lower((email)::text)) and parentheses (read = false becomes (read = false)).
// It strips casts, removes all parentheses, collapses whitespace, and lowercases
// so the two forms match. Parentheses are dropped for comparison only; a
// predicate whose meaning depends solely on added grouping is a rare enough case
// to accept over phantom-diffing every expression and partial index.
func normalizeIndexSQL(s string) string {
	s = reIndexCast.ReplaceAllString(s, "")
	s = strings.NewReplacer("(", " ", ")", " ").Replace(s)
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// isSameIndex compares two indexes to determine if they are equivalent.
// Indexes are considered different if any of their properties differ.
func (d *Differ) isSameIndex(idx1, idx2 schema.IndexMetadata) bool {
	// Compare basic properties
	if idx1.Unique != idx2.Unique {
		return false
	}

	// Normalize index type (btree is default)
	type1 := strings.ToLower(strings.TrimSpace(idx1.Type))
	type2 := strings.ToLower(strings.TrimSpace(idx2.Type))
	if type1 == "" {
		type1 = "btree"
	}
	if type2 == "" {
		type2 = "btree"
	}
	if type1 != type2 {
		return false
	}

	// Compare expression indexes (functional indexes). PostgreSQL rewrites the
	// expression it stores (adding casts and parentheses), so normalize both.
	if normalizeIndexSQL(idx1.Expression) != normalizeIndexSQL(idx2.Expression) {
		return false
	}

	// Compare WHERE clause (partial indexes) through the same normalization —
	// PostgreSQL stores "read = false" as "(read = false)" and adds ::text casts.
	if normalizeIndexSQL(idx1.Where) != normalizeIndexSQL(idx2.Where) {
		return false
	}

	// Compare columns (if not expression index)
	if idx1.Expression == "" {
		if !d.isSameStringSlice(idx1.Columns, idx2.Columns) {
			return false
		}
	}

	// Compare INCLUDE columns
	if !d.isSameStringSlice(idx1.Include, idx2.Include) {
		return false
	}

	// Compare column ordering (direction, nulls, operator classes, collations)
	if !d.isSameColumnOrdering(idx1.ColumnOrdering, idx2.ColumnOrdering) {
		return false
	}

	// Note: We don't compare Concurrent flag because it's a creation-time option,
	// not a property of the resulting index

	return true
}

// isSameColumnOrdering compares column ordering specifications.
// Handles the case where empty/missing orderings are equivalent to explicit default ASC orderings.
func (d *Differ) isSameColumnOrdering(ord1, ord2 []schema.ColumnOrder) bool {
	// Filter out default orderings (ASC with no other modifiers) from both lists
	// This allows empty lists to match lists with only default orderings
	nonDefault1 := d.filterNonDefaultOrderings(ord1)
	nonDefault2 := d.filterNonDefaultOrderings(ord2)

	// Build maps for easier comparison (keyed by column name)
	ord1Map := make(map[string]schema.ColumnOrder)
	for _, o := range nonDefault1 {
		ord1Map[o.Column] = o
	}

	ord2Map := make(map[string]schema.ColumnOrder)
	for _, o := range nonDefault2 {
		ord2Map[o.Column] = o
	}

	// Check if same columns have orderings
	if len(ord1Map) != len(ord2Map) {
		return false
	}

	// Compare each column's ordering
	for colName, o1 := range ord1Map {
		o2, exists := ord2Map[colName]
		if !exists {
			return false
		}

		// Compare direction (default ASC if not specified)
		dir1 := o1.Direction
		dir2 := o2.Direction
		if dir1 == "" {
			dir1 = schema.Ascending
		}
		if dir2 == "" {
			dir2 = schema.Ascending
		}
		if dir1 != dir2 {
			return false
		}

		// Compare nulls ordering
		if o1.Nulls != o2.Nulls {
			return false
		}

		// Compare operator class
		opClass1 := strings.TrimSpace(o1.OpClass)
		opClass2 := strings.TrimSpace(o2.OpClass)
		if opClass1 != opClass2 {
			return false
		}

		// Compare collation
		collation1 := strings.TrimSpace(o1.Collation)
		collation2 := strings.TrimSpace(o2.Collation)
		if collation1 != collation2 {
			return false
		}
	}

	return true
}

// filterNonDefaultOrderings filters out column orderings that are effectively defaults.
// A default ordering is ASC with no nulls, opclass, or collation modifiers.
// This allows empty orderings to be treated as equivalent to explicit ASC orderings.
func (d *Differ) filterNonDefaultOrderings(orderings []schema.ColumnOrder) []schema.ColumnOrder {
	var nonDefault []schema.ColumnOrder
	for _, o := range orderings {
		// Normalize direction
		dir := o.Direction
		if dir == "" {
			dir = schema.Ascending
		}

		// Check if this is a non-default ordering
		// (DESC, or has nulls/opclass/collation modifiers)
		isNonDefault := dir == schema.Descending ||
			o.Nulls != "" ||
			strings.TrimSpace(o.OpClass) != "" ||
			strings.TrimSpace(o.Collation) != ""

		if isNonDefault {
			nonDefault = append(nonDefault, o)
		}
	}
	return nonDefault
}

// compareForeignKeys compares foreign keys.
func (d *Differ) compareForeignKeys(codeTable, dbTable *schema.TableMetadata, diff *TableDiff) {
	// Build maps for easier lookup
	codeFKs := make(map[string]schema.ForeignKeyMetadata)
	for _, fk := range codeTable.ForeignKeys {
		codeFKs[identKey(fk.Name)] = fk
	}

	dbFKs := make(map[string]schema.ForeignKeyMetadata)
	for _, fk := range dbTable.ForeignKeys {
		dbFKs[identKey(fk.Name)] = fk
	}

	// Find foreign keys to add
	for fkName, codeFk := range codeFKs {
		if _, exists := dbFKs[fkName]; !exists {
			diff.ForeignKeysAdded = append(diff.ForeignKeysAdded, codeFk)
		}
	}

	// Find foreign keys to drop
	for fkName, dbFk := range dbFKs {
		if _, exists := codeFKs[fkName]; !exists {
			diff.ForeignKeysDropped = append(diff.ForeignKeysDropped, dbFk)
		}
	}
}

// compareConstraints compares check and unique constraints.
func (d *Differ) compareConstraints(codeTable, dbTable *schema.TableMetadata, diff *TableDiff) {
	// Build maps for easier lookup
	// For UNIQUE constraints, use column-based key; for CHECK constraints, use name
	codeConstraints := make(map[string]schema.ConstraintMetadata)
	for _, c := range codeTable.Constraints {
		key := d.getConstraintKey(c)
		codeConstraints[key] = c
	}

	dbConstraints := make(map[string]schema.ConstraintMetadata)
	for _, c := range dbTable.Constraints {
		key := d.getConstraintKey(c)
		dbConstraints[key] = c
	}

	// Find constraints to add (in code but not in DB), and CHECKs whose
	// expression changed under the same name, which are dropped and re-added.
	for key, codeC := range codeConstraints {
		dbC, exists := dbConstraints[key]
		if !exists {
			diff.ConstraintsAdded = append(diff.ConstraintsAdded, codeC)
		} else if codeC.Type == schema.CheckConstraint &&
			normalizeCheckSQL(codeC.Expression) != normalizeCheckSQL(dbC.Expression) {
			diff.ConstraintsDropped = append(diff.ConstraintsDropped, dbC)
			diff.ConstraintsAdded = append(diff.ConstraintsAdded, codeC)
		}
	}

	// Find constraints to drop (in DB but not in code)
	for key, dbC := range dbConstraints {
		if _, exists := codeConstraints[key]; !exists {
			diff.ConstraintsDropped = append(diff.ConstraintsDropped, dbC)
		}
	}
}

// getConstraintKey returns a unique key for constraint comparison.
// For UNIQUE constraints, key by columns (order matters).
// For CHECK constraints, key by name.
func (d *Differ) getConstraintKey(c schema.ConstraintMetadata) string {
	if c.Type == schema.UniqueConstraint {
		// For UNIQUE: key by columns (order matters)
		return fmt.Sprintf("unique:%s", strings.Join(c.Columns, ","))
	}
	// For CHECK and others: key by name
	return identKey(c.Name)
}

// identKey is a constraint or index name as PostgreSQL stores it: lowercased and
// truncated to 63 bytes. Migrations written before pebble truncated generated
// names spell them in full, and the server stored them cut, so both spellings
// must key the same.
func identKey(name string) string {
	return schema.TruncateIdent(strings.ToLower(name))
}

var (
	reCheckLiteral    = regexp.MustCompile(`'(?:[^']|'')*'`)
	reCheckQuotedNum  = regexp.MustCompile(`'(-?[0-9]+(?:\.[0-9]+)?)'(\s*::)`)
	reCheckAnyArray   = regexp.MustCompile(`=\s*any\s*array\b`)
	reCheckAllArray   = regexp.MustCompile(`<>\s*all\s*array\b`)
	reCheckInList     = regexp.MustCompile(`\b(not )?in (\S+)`)
	reCheckBetween    = regexp.MustCompile(`(\S+) between (\S+) and (\S+)`)
	reCheckCommaSpace = regexp.MustCompile(`\s*,\s*`)
)

// normalizeCheckSQL canonicalizes a CHECK expression so the authored form and
// the one PostgreSQL stores compare equal. On top of normalizeIndexSQL's casts
// and parentheses, the server rewrites operators when it stores a CHECK:
//
//	kind IN ('a','b')        ->  (kind)::text = ANY (ARRAY['a'::character varying, ...])
//	kind NOT IN ('a','b')    ->  (kind)::text <> ALL (ARRAY[...])
//	kind IN ('a')            ->  (kind)::text = 'a'::text
//	x BETWEEN 1 AND 5        ->  (x >= 1) AND (x <= 5)
//	a LIKE 'x%' / ILIKE      ->  a ~~ 'x%' / a ~~* 'x%'
//	a != b                   ->  a <> b
//	x > -1                   ->  x > '-1'::integer
//
// String literals are set aside first, so case-folding and paren removal never
// touch their contents: changing 'Active' to 'active' is still a change.
// BETWEEN is only rewritten when its operands are single tokens; a CHECK outside
// these forms that PostgreSQL rewrites differently will show as a DROP/ADD on
// every generate against a live database.
func normalizeCheckSQL(s string) string {
	s = reCheckQuotedNum.ReplaceAllString(s, "$1$2")
	var lits []string
	s = reCheckLiteral.ReplaceAllStringFunc(s, func(l string) string {
		lits = append(lits, l)
		return " \x00 "
	})
	s = reIndexCast.ReplaceAllString(s, "")
	s = strings.ToLower(s)
	s = strings.NewReplacer("(", " ", ")", " ", "[", " ", "]", " ",
		"!~~*", " not ilike ", "~~*", " ilike ", "!~~", " not like ", "~~", " like ",
		"!=", "<>").Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	s = reCheckCommaSpace.ReplaceAllString(s, ",")
	s = reCheckAnyArray.ReplaceAllString(s, "in")
	s = reCheckAllArray.ReplaceAllString(s, "not in")
	s = reCheckInList.ReplaceAllStringFunc(s, func(m string) string {
		sub := reCheckInList.FindStringSubmatch(m)
		if strings.Contains(sub[2], ",") {
			return m
		}
		if sub[1] != "" {
			return "<> " + sub[2]
		}
		return "= " + sub[2]
	})
	s = reCheckBetween.ReplaceAllString(s, "$1 >= $2 and $1 <= $3")
	return s + "\x00" + strings.Join(lits, "\x00")
}

// Helper functions

// isSameType compares SQL types, normalizing for common variations.
func (d *Differ) isSameType(type1, type2 string) bool {
	// Normalize types
	t1 := d.normalizeType(type1)
	t2 := d.normalizeType(type2)

	return t1 == t2
}

// normalizeType normalizes SQL type strings for comparison.
// Maps PostgreSQL pseudotypes (serial) to their actual underlying types.
func (d *Differ) normalizeType(sqlType string) string {
	// Convert to lowercase
	normalized := strings.ToLower(strings.TrimSpace(sqlType))

	// Array types: normalize the element type and re-attach the suffix, so an
	// authored "integer[]" matches an introspected "int4[]" (udt_name _int4).
	if elem, ok := strings.CutSuffix(normalized, "[]"); ok {
		return d.normalizeType(elem) + "[]"
	}

	// Handle common aliases. "character varying" must come before "character".
	for _, alias := range [][2]string{{"character varying", "varchar"}, {"bit varying", "varbit"}, {"character", "char"}, {"bpchar", "char"}} {
		if rest, ok := strings.CutPrefix(normalized, alias[0]); ok && (rest == "" || rest[0] == '(') {
			normalized = alias[1] + rest
			break
		}
	}
	if strings.HasPrefix(normalized, "decimal") {
		normalized = strings.Replace(normalized, "decimal", "numeric", 1)
	}

	switch normalized {
	case "int", "int4":
		return "integer"
	case "int2":
		return "smallint"
	case "int8":
		return "bigint"
	case "float4":
		return "real"
	case "float8":
		return "double precision"
	case "bool":
		return "boolean"

	// Timestamp variants - normalize to base type
	case "timestamp without time zone":
		return "timestamp"
	case "timestamp with time zone":
		return "timestamptz"
	case "time without time zone":
		return "time"
	case "time with time zone":
		return "timetz"

	// Decimal synonyms
	case "decimal":
		return "numeric"

	// Serial types are PostgreSQL pseudotypes that expand to integer + sequence + default
	// They ONLY work in CREATE TABLE, NOT in ALTER TABLE statements
	// Map them to their underlying base types for comparison and ALTER statements
	case "serial", "serial4":
		return "integer" // serial = integer NOT NULL DEFAULT nextval('seq')
	case "bigserial", "serial8":
		return "bigint" // bigserial = bigint NOT NULL DEFAULT nextval('seq')
	case "smallserial", "serial2":
		return "smallint" // smallserial = smallint NOT NULL DEFAULT nextval('seq')
	}

	// Remove extra whitespace
	normalized = strings.Join(strings.Fields(normalized), " ")

	return normalized
}

// isSameDefaultWithSerial compares default values with special handling for serial/autoincrement columns.
// This fixes the bug where serial columns incorrectly trigger DROP DEFAULT migrations.
func (d *Differ) isSameDefaultWithSerial(codeCol, dbCol schema.ColumnMetadata) bool {
	// Special case: serial/autoincrement columns in code are equivalent to sequence defaults in database
	// serial in code = DEFAULT nextval('table_name_id_seq'::regclass) in database
	if d.isAutoIncrementColumn(codeCol) && d.isSequenceDefault(dbCol.Default) {
		return true // These are equivalent - no migration needed
	}

	// Regular default comparison
	return d.isSameDefault(codeCol.Default, dbCol.Default)
}

// isAutoIncrementColumn checks if a column is defined as auto-increment/serial in code.
func (d *Differ) isAutoIncrementColumn(col schema.ColumnMetadata) bool {
	// Check if the SQL type is a serial type
	normalizedType := strings.ToLower(strings.TrimSpace(col.SQLType))
	if normalizedType == "serial" || normalizedType == "bigserial" || normalizedType == "smallserial" ||
		normalizedType == "serial4" || normalizedType == "serial8" || normalizedType == "serial2" {
		return true
	}

	// Check AutoIncrement flag (if set by parser)
	if col.AutoIncrement {
		return true
	}

	return false
}

// isSequenceDefault checks if a default value is a PostgreSQL sequence (nextval).
func (d *Differ) isSequenceDefault(defaultVal *string) bool {
	if defaultVal == nil || *defaultVal == "" {
		return false
	}

	// Normalize and check for nextval
	normalized := strings.ToLower(strings.TrimSpace(*defaultVal))

	// Match patterns like:
	// - nextval('table_name_id_seq'::regclass)
	// - nextval('table_name_id_seq')
	// - nextval('"table_name_id_seq"'::regclass)
	return strings.Contains(normalized, "nextval") && strings.Contains(normalized, "_seq")
}

// isSameDefault compares default values.
func (d *Differ) isSameDefault(default1, default2 *string) bool {
	// Both nil - same
	if default1 == nil && default2 == nil {
		return true
	}

	// One nil - different
	if (default1 == nil) != (default2 == nil) {
		return false
	}

	// Normalize and compare
	d1 := d.normalizeDefault(*default1)
	d2 := d.normalizeDefault(*default2)

	return d1 == d2
}

// normalizeDefault normalizes default value expressions.
func (d *Differ) normalizeDefault(defaultVal string) string {
	// Remove quotes and extra whitespace
	normalized := strings.TrimSpace(defaultVal)

	// Convert to lowercase for case-insensitive comparison
	normalized = strings.ToLower(normalized)

	// Remove surrounding parentheses if both are present
	if strings.HasPrefix(normalized, "(") && strings.HasSuffix(normalized, ")") {
		normalized = strings.TrimPrefix(normalized, "(")
		normalized = strings.TrimSuffix(normalized, ")")
	}

	// Handle type casts (::type)
	if idx := strings.Index(normalized, "::"); idx != -1 {
		normalized = normalized[:idx]
	}

	return strings.TrimSpace(normalized)
}

// isSameStringSlice compares two string slices (order matters).
func (d *Differ) isSameStringSlice(slice1, slice2 []string) bool {
	if len(slice1) != len(slice2) {
		return false
	}

	for i := range slice1 {
		if slice1[i] != slice2[i] {
			return false
		}
	}

	return true
}

// compareEnumTypes compares enum types across all tables.
// Enum types are database-level objects, so we collect them from all tables.
func (d *Differ) compareEnumTypes(codeSchema, dbSchema map[string]*schema.TableMetadata, diff *SchemaDiff) {
	// Collect all enum types from all tables (deduplicated)
	codeEnums := d.collectEnumTypes(codeSchema)
	dbEnums := d.collectEnumTypes(dbSchema)

	// Find enum types to add (in code but not in DB)
	for enumName, codeEnum := range codeEnums {
		if _, exists := dbEnums[enumName]; !exists {
			diff.EnumTypesAdded = append(diff.EnumTypesAdded, codeEnum)
		}
	}

	// Find enum types to drop (in DB but not in code)
	for enumName, dbEnum := range dbEnums {
		if _, exists := codeEnums[enumName]; !exists {
			diff.EnumTypesDropped = append(diff.EnumTypesDropped, dbEnum)
		}
	}

	// Find enum types with new values (exist in both but values differ)
	for enumName, codeEnum := range codeEnums {
		if dbEnum, exists := dbEnums[enumName]; exists {
			newValues := d.findNewEnumValues(codeEnum.Values, dbEnum.Values)
			if len(newValues) > 0 {
				diff.EnumTypesModified = append(diff.EnumTypesModified, EnumTypeDiff{
					Name:      enumName,
					OldValues: dbEnum.Values,
					NewValues: newValues,
				})
			}
		}
	}
}

// collectEnumTypes collects all unique enum types from all tables.
func (d *Differ) collectEnumTypes(tables map[string]*schema.TableMetadata) map[string]schema.EnumType {
	enumTypes := make(map[string]schema.EnumType)

	for _, table := range tablesByName(tables) {
		for _, enumType := range table.EnumTypes {
			if _, exists := enumTypes[enumType.Name]; !exists {
				enumTypes[enumType.Name] = enumType
			}
		}
	}

	return enumTypes
}

// findNewEnumValues finds values in codeValues that don't exist in dbValues.
// PostgreSQL only allows adding new values, not removing or reordering.
func (d *Differ) findNewEnumValues(codeValues, dbValues []string) []string {
	dbValueSet := make(map[string]bool)
	for _, val := range dbValues {
		dbValueSet[val] = true
	}

	newValues := make([]string, 0)
	for _, val := range codeValues {
		if !dbValueSet[val] {
			newValues = append(newValues, val)
		}
	}

	return newValues
}
