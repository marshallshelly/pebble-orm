// Package loader provides utilities to load and register models from Go source files.
package loader

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/marshallshelly/pebble-orm/pkg/schema"
)

// LoadModelsFromPath scans a file or directory for Go structs with pebble tags
// and passes each table to register.
// Supports:
// - Single .go file
// - Directory (scans all .go files recursively)
// - Custom table names from // table_name: comments
func LoadModelsFromPath(path string, register func(*schema.TableMetadata) error) (int, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, fmt.Errorf("failed to stat path: %w", err)
	}

	var filesToParse []string

	if info.IsDir() {
		// Walk directory and find all .go files
		err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && strings.HasSuffix(d.Name(), ".go") && !strings.HasSuffix(d.Name(), "_test.go") {
				filesToParse = append(filesToParse, p)
			}
			return nil
		})
		if err != nil {
			return 0, fmt.Errorf("failed to walk directory: %w", err)
		}
	} else {
		// Single file
		if !strings.HasSuffix(path, ".go") {
			return 0, fmt.Errorf("file must have .go extension")
		}
		filesToParse = append(filesToParse, path)
	}

	if len(filesToParse) == 0 {
		return 0, fmt.Errorf("no .go files found in %s", path)
	}

	// Parse every file first: an embedded struct may be declared in another
	// file of the same package (directory).
	fset := token.NewFileSet()
	nodes := make([]*ast.File, len(filesToParse))
	pkgs := map[string]map[string]*structDecl{}
	for i, file := range filesToParse {
		node, err := parser.ParseFile(fset, file, nil, parser.ParseComments)
		if err != nil {
			return 0, fmt.Errorf("failed to load models from %s: failed to parse file: %w", file, err)
		}
		nodes[i] = node
		dir := filepath.Dir(file)
		if pkgs[dir] == nil {
			pkgs[dir] = map[string]*structDecl{}
		}
		imports := sqlPkgImports(node)
		for name, st := range structTypes(node) {
			pkgs[dir][name] = &structDecl{st: st, imports: imports}
		}
	}
	for _, pkg := range pkgs {
		for _, decl := range pkg {
			for _, f := range decl.st.Fields.List {
				if inner := embeddedDecl(f, pkg); inner != nil {
					inner.embedded = true
				}
			}
		}
	}

	modelsRegistered := 0
	for i, file := range filesToParse {
		count, err := loadModelsFromFile(nodes[i], pkgs[filepath.Dir(file)], register)
		if err != nil {
			return modelsRegistered, fmt.Errorf("failed to load models from %s: %w", file, err)
		}
		modelsRegistered += count
	}

	return modelsRegistered, nil
}

// structDecl is a struct type declared in a package being loaded.
type structDecl struct {
	st       *ast.StructType
	imports  sqlImports // of the file that declares it
	embedded bool       // embedded in another struct, so not a table itself
}

// astField is a struct field with the database/sql imports of its own file.
type astField struct {
	*ast.Field
	imports sqlImports
}

// structTypes returns the struct types a file declares, by name.
func structTypes(node *ast.File) map[string]*ast.StructType {
	out := map[string]*ast.StructType{}
	for _, decl := range node.Decls {
		if genDecl, ok := decl.(*ast.GenDecl); ok && genDecl.Tok == token.TYPE {
			for _, spec := range genDecl.Specs {
				if ts, ok := spec.(*ast.TypeSpec); ok {
					if st, ok := ts.Type.(*ast.StructType); ok && st.Fields != nil {
						out[ts.Name.Name] = st
					}
				}
			}
		}
	}
	return out
}

// embeddedDecl returns the same-package struct an untagged embedded field
// names, or nil.
func embeddedDecl(f *ast.Field, pkg map[string]*structDecl) *structDecl {
	if len(f.Names) > 0 || poTag(f) != "" {
		return nil
	}
	typ := f.Type
	if star, ok := typ.(*ast.StarExpr); ok {
		typ = star.X
	}
	if id, ok := typ.(*ast.Ident); ok {
		return pkg[id.Name]
	}
	return nil
}

// poTag returns a field's po tag, or "".
func poTag(f *ast.Field) string {
	if f.Tag == nil {
		return ""
	}
	return parseStructTag(unquoteTag(f.Tag.Value)).Get(schema.StructTagKey)
}

// flattenFields returns st's fields in declaration order, with each untagged
// struct embedded by value replaced by its own fields, as reflection sees
// them. It also returns embedded structs from other packages, whose fields
// the source in hand does not show.
func flattenFields(st *ast.StructType, imports sqlImports, pkg map[string]*structDecl) (fields []astField, foreign []string, err error) {
	for _, f := range st.Fields.List {
		if len(f.Names) > 0 || poTag(f) != "" {
			fields = append(fields, astField{f, imports})
			continue
		}
		if sel, ok := f.Type.(*ast.SelectorExpr); ok {
			foreign = append(foreign, fmt.Sprintf("%s.%s", sel.X, sel.Sel.Name))
			continue
		}
		decl := embeddedDecl(f, pkg)
		if decl == nil {
			continue
		}
		inner, innerForeign, err := flattenFields(decl.st, decl.imports, pkg)
		if err != nil {
			return nil, nil, err
		}
		if _, ptr := f.Type.(*ast.StarExpr); ptr {
			if hasPebbleTags(inner) {
				return nil, nil, fmt.Errorf("embed %s by value, not as a pointer: its columns are read and written through it", astTypeName(f.Type))
			}
			continue
		}
		fields = append(fields, inner...)
		foreign = append(foreign, innerForeign...)
	}
	return fields, foreign, nil
}

// loadModelsFromFile registers the structs with pebble tags that one parsed
// file declares. pkg holds every struct of the file's package.
func loadModelsFromFile(node *ast.File, pkg map[string]*structDecl, register func(*schema.TableMetadata) error) (int, error) {
	modelsRegistered := 0

	// Iterate through declarations
	for _, decl := range node.Decls {
		genDecl, ok := decl.(*ast.GenDecl)
		if !ok || genDecl.Tok != token.TYPE {
			continue
		}

		for _, spec := range genDecl.Specs {
			typeSpec, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}

			structName := typeSpec.Name.Name
			decl := pkg[structName]
			if decl == nil || decl.embedded {
				continue
			}
			fields, foreign, err := flattenFields(decl.st, decl.imports, pkg)
			if err != nil {
				return modelsRegistered, fmt.Errorf("struct %s: %w", structName, err)
			}
			if !hasPebbleTags(fields) {
				continue
			}
			if len(foreign) > 0 {
				return modelsRegistered, fmt.Errorf("struct %s embeds %s from another package; pebble generate reads source and cannot see its columns, so declare it in this package", structName, strings.Join(foreign, ", "))
			}

			// Extract custom table name from comment if present
			tableName := toSnakeCase(structName) // Default
			if genDecl.Doc != nil {
				for _, comment := range genDecl.Doc.List {
					if customName := schema.ParseTableNameFromComment(comment.Text); customName != "" {
						tableName = customName
						break
					}
				}
			}

			// Build TableMetadata directly from AST
			table, err := buildTableMetadataFromAST(tableName, fields)
			if err != nil {
				return modelsRegistered, fmt.Errorf("struct %s: %w", structName, err)
			}
			if len(table.Columns) == 0 {
				continue // Only excluded fields or relationships: not a table
			}

			// Table-level index directives from the struct's comments.
			for _, cg := range []*ast.CommentGroup{genDecl.Doc, typeSpec.Comment} {
				if cg == nil {
					continue
				}
				for _, comment := range cg.List {
					if idx := schema.ParseIndexFromComment(comment.Text); idx != nil {
						table.Indexes = append(table.Indexes, *idx)
					}
					if ex := schema.ParseExclusionFromComment(comment.Text); ex != nil {
						table.Constraints = append(table.Constraints, *ex)
					}
					if chk := schema.ParseCheckFromComment(comment.Text); chk != nil {
						table.Constraints = append(table.Constraints, *chk)
					}
					if uq := schema.ParseUniqueFromComment(comment.Text); uq != nil {
						table.Constraints = append(table.Constraints, *uq)
					}
					if ext := schema.ParseExtensionFromComment(comment.Text); ext != "" {
						table.Extensions = append(table.Extensions, ext)
					}
					if dom := schema.ParseDomainFromComment(comment.Text); dom != nil {
						table.Domains = append(table.Domains, *dom)
					}
				}
			}

			if err := register(table); err != nil {
				return modelsRegistered, fmt.Errorf("failed to register %s: %w", structName, err)
			}

			modelsRegistered++
		}
	}

	return modelsRegistered, nil
}

// buildTableMetadataFromAST creates TableMetadata by parsing the AST struct
// definition. Go-type facts are extracted from the AST expressions and the tag
// is interpreted through the shared schema helpers, so the AST loader produces
// the same metadata as the reflection parser (index/enum/generated/identity/FK
// included).
func buildTableMetadataFromAST(tableName string, fields []astField) (*schema.TableMetadata, error) {
	table := &schema.TableMetadata{
		Name:        tableName,
		GoType:      nil, // No actual Go type available from AST
		Columns:     make([]schema.ColumnMetadata, 0),
		ForeignKeys: make([]schema.ForeignKeyMetadata, 0),
		Indexes:     make([]schema.IndexMetadata, 0),
		Constraints: make([]schema.ConstraintMetadata, 0),
	}

	position := 0
	for _, field := range fields {
		tag := poTag(field.Field)
		if tag == "" {
			continue
		}
		names := field.Names
		if len(names) == 0 { // a tagged embedded field is named after its type
			names = []*ast.Ident{ast.NewIdent(astTypeName(field.Type))}
		}
		opts, err := schema.ParseTag(tag)
		if err != nil {
			return nil, fmt.Errorf("invalid tag for field %s: %w", names[0].Name, err)
		}
		isColumn, err := schema.IsColumnTag(opts)
		if err != nil {
			return nil, fmt.Errorf("invalid tag for field %s: %w", names[0].Name, err)
		}
		if !isColumn {
			continue
		}

		for _, fieldName := range names {
			fm := schema.FieldMeta{
				GoField:      fieldName.Name,
				TypeName:     astTypeName(field.Type),
				Nullable:     astNullable(field.Type, field.imports),
				InferredType: astInferPGType(field.Type),
				Position:     position,
			}
			column := schema.BuildColumn(opts, fm)

			if opts.Has("primaryKey") {
				if table.PrimaryKey == nil {
					table.PrimaryKey = &schema.PrimaryKeyMetadata{
						Columns: []string{column.Name},
						Name:    tableName + "_pkey",
					}
				} else {
					table.PrimaryKey.Columns = append(table.PrimaryKey.Columns, column.Name)
				}
			}

			table.Columns = append(table.Columns, column)

			if idx, ok := schema.ColumnIndex(opts, tableName); ok {
				table.Indexes = append(table.Indexes, idx)
			}
			if fk, ok := schema.ColumnForeignKey(opts, tableName); ok {
				table.ForeignKeys = append(table.ForeignKeys, fk)
			}
			position++
		}
	}

	table.Constraints = append(table.Constraints, schema.UniqueConstraintsFor(tableName, table.Columns)...)
	table.Constraints = append(table.Constraints, schema.CheckConstraintsFor(tableName, table.Columns)...)
	table.EnumTypes = schema.CollectEnumTypes(table.Columns)

	return table, nil
}

// astTypeName returns the base named type of an AST type expression, unwrapping
// pointers and slices (e.g. *OrderStatus -> "OrderStatus", []string -> "string",
// time.Time -> "Time"). Used for enum type naming.
func astTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return astTypeName(t.X)
	case *ast.ArrayType:
		return astTypeName(t.Elt)
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return t.Sel.Name
	default:
		return ""
	}
}

// unquoteTag returns the contents of a struct tag's source literal. field.Tag.Value
// carries its delimiters, and a tag may legally be any string literal — a
// double-quoted one as well as the usual backtick form — so stripping backticks
// alone makes a double-quoted tag invisible and drops the column. If the literal
// will not unquote the compiler will report it far better than we can, so fall
// back to the old behaviour rather than dropping the field silently.
func unquoteTag(lit string) string {
	if unquoted, err := strconv.Unquote(lit); err == nil {
		return unquoted
	}
	return strings.Trim(lit, "`")
}

// sqlNullTypes is the closed set of database/sql Null* wrapper types. The
// qualified path below matches on the "Null" prefix instead, because the
// qualifier already proves the package and a prefix keeps working if a future Go
// adds another one. A dot-imported type arrives as a bare identifier where a
// user's own "Nullish" would collide with that prefix, so that path needs names.
var sqlNullTypes = map[string]bool{
	"NullBool":    true,
	"NullByte":    true,
	"NullFloat64": true,
	"NullInt16":   true,
	"NullInt32":   true,
	"NullInt64":   true,
	"NullString":  true,
	"NullTime":    true,
}

// sqlImports records how database/sql is imported by one file, so a Null* field
// is recognised whether the import is plain, aliased or dotted.
type sqlImports struct {
	qualifiers map[string]bool // local names database/sql is reachable under
	dot        bool            // database/sql was dot-imported
}

func sqlPkgImports(f *ast.File) sqlImports {
	out := sqlImports{qualifiers: make(map[string]bool, 1)}
	for _, imp := range f.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil || path != "database/sql" {
			continue
		}
		switch {
		case imp.Name == nil:
			out.qualifiers["sql"] = true
		case imp.Name.Name == ".":
			out.dot = true
		case imp.Name.Name == "_":
			// imported for side effects only; its types are not in scope
		default:
			out.qualifiers[imp.Name.Name] = true
		}
	}
	return out
}

// astNullable reports whether an AST type expression is nullable (a pointer or
// a database/sql Null* type).
func astNullable(expr ast.Expr, imports sqlImports) bool {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return true
	case *ast.Ident:
		return imports.dot && sqlNullTypes[t.Name]
	case *ast.SelectorExpr:
		x, ok := t.X.(*ast.Ident)
		if !ok || !strings.HasPrefix(t.Sel.Name, "Null") {
			return false
		}
		if len(imports.qualifiers) == 0 {
			return x.Name == "sql"
		}
		return imports.qualifiers[x.Name]
	}
	return false
}

// astInferPGType infers the PostgreSQL type for an AST type expression, matching
// schema.GoTypeToPostgreSQL for the common Go built-in and standard-library
// types. Returns "" for named or unknown types (the shared BuildColumn then
// falls back to the explicit tag type or text).
func astInferPGType(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return astInferPGType(t.X)
	case *ast.ArrayType:
		if id, ok := t.Elt.(*ast.Ident); ok && (id.Name == "byte" || id.Name == "uint8") {
			return "bytea"
		}
		if elem := astInferPGType(t.Elt); elem != "" {
			return elem + "[]"
		}
		return ""
	case *ast.MapType:
		if k, ok := t.Key.(*ast.Ident); ok && k.Name == "string" {
			if _, ok := t.Value.(*ast.InterfaceType); ok {
				return "jsonb"
			}
		}
		return ""
	case *ast.SelectorExpr:
		x, ok := t.X.(*ast.Ident)
		if !ok {
			return ""
		}
		if t.Sel.Name == "UUID" {
			return "uuid"
		}
		if x.Name == "time" && t.Sel.Name == "Time" {
			return "timestamp with time zone"
		}
		if x.Name == "sql" {
			switch t.Sel.Name {
			case "NullString":
				return "text"
			case "NullInt64":
				return "bigint"
			case "NullInt32":
				return "integer"
			case "NullFloat64":
				return "double precision"
			case "NullBool":
				return "boolean"
			case "NullTime":
				return "timestamp with time zone"
			}
		}
		return ""
	case *ast.Ident:
		switch t.Name {
		case "string":
			return "text"
		case "bool":
			return "boolean"
		case "int8", "int16", "uint8":
			return "smallint"
		case "int32", "int", "uint16":
			return "integer"
		case "int64", "uint32", "uint64":
			return "bigint"
		case "float32":
			return "real"
		case "float64":
			return "double precision"
		}
		return ""
	default:
		return ""
	}
}

// parseStructTag parses a complete struct tag
func parseStructTag(tag string) *structTag {
	return &structTag{value: tag}
}

type structTag struct {
	value string
}

func (t *structTag) Get(key string) string {
	// Simple tag parsing - look for `po:"..."`
	prefix := key + `:"`
	start := strings.Index(t.value, prefix)
	if start == -1 {
		return ""
	}

	start += len(prefix)
	end := strings.Index(t.value[start:], `"`)
	if end == -1 {
		return ""
	}

	return t.value[start : start+end]
}

// toSnakeCase converts PascalCase to snake_case
func toSnakeCase(s string) string {
	var result strings.Builder
	for i, ch := range s {
		if i > 0 && ch >= 'A' && ch <= 'Z' {
			result.WriteRune('_')
		}
		result.WriteRune(ch)
	}
	return strings.ToLower(result.String())
}

// hasPebbleTags checks if any of the fields has a pebble tag
func hasPebbleTags(fields []astField) bool {
	for _, field := range fields {
		if field.Tag != nil {
			tagValue := unquoteTag(field.Tag.Value)
			if strings.Contains(tagValue, schema.StructTagKey+":") {
				return true
			}
		}
	}

	return false
}
