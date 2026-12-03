package migration

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/marshallshelly/pebble-orm/pkg/schema"
)

func replayFiles(t *testing.T, files ...string) map[string]*schema.TableMetadata {
	t.Helper()
	dir := t.TempDir()
	for i, sql := range files {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%04d_m.up.sql", i)), []byte(sql), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tables, err := ReconstructSchemaFromMigrations(dir)
	if err != nil {
		t.Fatal(err)
	}
	return tables
}

const renameBase = `CREATE TABLE author (
    id serial NOT NULL PRIMARY KEY,
    name varchar(100) NOT NULL
);

CREATE TABLE book (
    id serial NOT NULL PRIMARY KEY,
    author_id integer NOT NULL,
    title varchar(200) NOT NULL UNIQUE,
    CONSTRAINT fk_book_author_id_author FOREIGN KEY (author_id) REFERENCES author (id) ON DELETE CASCADE,
    CONSTRAINT book_title_check CHECK (length(title) > 0 AND title <> 'title')
);

CREATE INDEX idx_book_title ON book (title);`

// A migration written by hand to rename must replay to the same schema as a
// history that used the new names from the start, or every offline generate
// plans a drop-and-add that would destroy the column's data.
func TestReplayRenames(t *testing.T) {
	tests := []struct {
		name   string
		rename string
		direct string
	}{
		{
			name:   "column",
			rename: `ALTER TABLE book RENAME COLUMN title TO heading;`,
			direct: `CREATE TABLE author (
    id serial NOT NULL PRIMARY KEY,
    name varchar(100) NOT NULL
);

CREATE TABLE book (
    id serial NOT NULL PRIMARY KEY,
    author_id integer NOT NULL,
    heading varchar(200) NOT NULL UNIQUE,
    CONSTRAINT fk_book_author_id_author FOREIGN KEY (author_id) REFERENCES author (id) ON DELETE CASCADE,
    CONSTRAINT book_title_check CHECK (length(heading) > 0 AND heading <> 'title')
);

CREATE INDEX idx_book_title ON book (heading);`,
		},
		{
			name:   "column without the COLUMN keyword",
			rename: `ALTER TABLE "book" RENAME "title" TO "heading";`,
			direct: `CREATE TABLE author (
    id serial NOT NULL PRIMARY KEY,
    name varchar(100) NOT NULL
);

CREATE TABLE book (
    id serial NOT NULL PRIMARY KEY,
    author_id integer NOT NULL,
    heading varchar(200) NOT NULL UNIQUE,
    CONSTRAINT fk_book_author_id_author FOREIGN KEY (author_id) REFERENCES author (id) ON DELETE CASCADE,
    CONSTRAINT book_title_check CHECK (length(heading) > 0 AND heading <> 'title')
);

CREATE INDEX idx_book_title ON book (heading);`,
		},
		{
			name:   "table",
			rename: `ALTER TABLE author RENAME TO writer;`,
			direct: `CREATE TABLE writer (
    id serial NOT NULL PRIMARY KEY,
    name varchar(100) NOT NULL
);

CREATE TABLE book (
    id serial NOT NULL PRIMARY KEY,
    author_id integer NOT NULL,
    title varchar(200) NOT NULL UNIQUE,
    CONSTRAINT fk_book_author_id_author FOREIGN KEY (author_id) REFERENCES writer (id) ON DELETE CASCADE,
    CONSTRAINT book_title_check CHECK (length(title) > 0 AND title <> 'title')
);

CREATE INDEX idx_book_title ON book (title);`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			replayed := replayFiles(t, renameBase, tt.rename)
			direct := replayFiles(t, tt.direct)
			if diff := NewDiffer().Compare(direct, replayed); diff.HasChanges() {
				up, _ := NewPlanner().GenerateMigration(diff)
				t.Errorf("rename replay differs from the direct history:\n%s", up)
			}
		})
	}
}

// Foreign keys elsewhere point at a renamed column or table, and the differ
// keys foreign keys by name only, so check the replayed model itself: a down
// migration recreates dropped tables from it.
func TestReplayRenameUpdatesReferences(t *testing.T) {
	tables := replayFiles(t, renameBase, `ALTER TABLE author RENAME COLUMN id TO author_key;
ALTER TABLE author RENAME TO writer;
ALTER TABLE book RENAME COLUMN author_id TO writer_id;`)

	writer, book := tables["writer"], tables["book"]
	if writer == nil || tables["author"] != nil {
		t.Fatalf("tables after rename: %v", slices.Collect(func(yield func(string) bool) {
			for name := range tables {
				if !yield(name) {
					return
				}
			}
		}))
	}
	if writer.Name != "writer" || !slices.Equal(writer.PrimaryKey.Columns, []string{"author_key"}) {
		t.Errorf("writer: name %q, primary key %v", writer.Name, writer.PrimaryKey.Columns)
	}
	fk := book.ForeignKeys[0]
	if fk.ReferencedTable != "writer" || !slices.Equal(fk.ReferencedColumns, []string{"author_key"}) || !slices.Equal(fk.Columns, []string{"writer_id"}) {
		t.Errorf("book foreign key: %+v", fk)
	}

	// The UNIQUE constraint keeps its old name, as PostgreSQL does, so the
	// column no longer carries the tag's default-named constraint.
	renamed := replayFiles(t, renameBase, `ALTER TABLE book RENAME COLUMN title TO heading;`)["book"]
	for _, c := range renamed.Columns {
		if c.Name == "heading" && c.Unique {
			t.Error("heading still flagged Unique; book_title_key is not its default-named constraint")
		}
	}
	for _, c := range renamed.Constraints {
		if c.Type == schema.UniqueConstraint && (c.Name != "book_title_key" || !slices.Equal(c.Columns, []string{"heading"})) {
			t.Errorf("unique constraint after rename: %+v", c)
		}
	}
}
