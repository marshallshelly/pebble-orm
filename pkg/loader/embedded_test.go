package loader_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/marshallshelly/pebble-orm/pkg/loader"
	"github.com/marshallshelly/pebble-orm/pkg/schema"
)

type SoftDelete struct {
	DeletedAt *time.Time `po:"deleted_at,timestamptz,index"`
}

type Audit struct {
	CreatedAt time.Time `po:"created_at,timestamptz,default(NOW()),notNull"`
	SoftDelete
}

type Invoice struct {
	ID int64 `po:"id,primaryKey,serial"`
	Audit
	Total int `po:"total,integer,notNull"`
}

type PtrInvoice struct {
	ID int64 `po:"id,primaryKey,serial"`
	*SoftDelete
}

const invoiceSrc = "package models\n\n" +
	"type Invoice struct {\n" +
	"\tID int64 `po:\"id,primaryKey,serial\"`\n" +
	"\tAudit\n" +
	"\tTotal int `po:\"total,integer,notNull\"`\n" +
	"}\n"

// Declared in another file of the same package, as a shared base usually is.
const auditSrc = "package models\n\nimport \"time\"\n\n" +
	"type SoftDelete struct {\n" +
	"\tDeletedAt *time.Time `po:\"deleted_at,timestamptz,index\"`\n" +
	"}\n\n" +
	"type Audit struct {\n" +
	"\tCreatedAt time.Time `po:\"created_at,timestamptz,default(NOW()),notNull\"`\n" +
	"\tSoftDelete\n" +
	"}\n"

func loadDir(t *testing.T, files map[string]string) (map[string]*schema.TableMetadata, error) {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := &captureRegistrar{tables: map[string]*schema.TableMetadata{}}
	_, err := loader.LoadModelsFromPath(dir, c.RegisterMetadata)
	return c.tables, err
}

// An embedded struct's columns belong to the table that embeds it, in
// declaration order, identically on both model paths.
func TestEmbeddedStructColumns(t *testing.T) {
	reflected, err := schema.Parse(reflect.TypeFor[Invoice]())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	tables, err := loadDir(t, map[string]string{"invoice.go": invoiceSrc, "audit.go": auditSrc})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(tables) != 1 || tables["invoice"] == nil {
		t.Fatalf("tables = %v, want only invoice: an embedded struct is not a table", keys(tables))
	}
	loaded := tables["invoice"]

	want := []string{"id", "created_at", "deleted_at", "total"}
	if got := columnNames(reflected); !reflect.DeepEqual(got, want) {
		t.Errorf("reflected columns = %v, want %v", got, want)
	}
	if len(reflected.Indexes) != 1 {
		t.Errorf("reflected indexes = %v, want the embedded deleted_at index", reflected.Indexes)
	}
	assertColumnsEqual(t, reflected.Columns, loaded.Columns)
	assertIndexesEqual(t, reflected.Indexes, loaded.Indexes)
	assertConstraintsEqual(t, reflected.Constraints, loaded.Constraints)
}

// A nil embedded pointer can't be read or written through, so both paths
// refuse one that carries columns.
func TestEmbeddedPointerIsRejected(t *testing.T) {
	if _, err := schema.Parse(reflect.TypeFor[PtrInvoice]()); err == nil || !strings.Contains(err.Error(), "by value") {
		t.Errorf("reflection: err = %v, want embed-by-value error", err)
	}
	src := "package models\n\ntype PtrInvoice struct {\n\tID int64 `po:\"id,primaryKey,serial\"`\n\t*SoftDelete\n}\n"
	if _, err := loadDir(t, map[string]string{"invoice.go": src, "audit.go": auditSrc}); err == nil || !strings.Contains(err.Error(), "by value") {
		t.Errorf("loader: err = %v, want embed-by-value error", err)
	}
}

// Source alone doesn't show another package's fields; dropping them would
// lose columns silently.
func TestEmbeddedForeignStructIsRejected(t *testing.T) {
	src := "package models\n\nimport \"example.com/base\"\n\n" +
		"type Post struct {\n\tbase.Model\n\tTitle string `po:\"title,text\"`\n}\n"
	if _, err := loadDir(t, map[string]string{"post.go": src}); err == nil || !strings.Contains(err.Error(), "base.Model") {
		t.Errorf("err = %v, want it to name base.Model", err)
	}
}

func keys(m map[string]*schema.TableMetadata) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
