package builder

import (
	"strings"
	"testing"

	"github.com/marshallshelly/pebble-orm/pkg/registry"
)

func TestSelectInto(t *testing.T) {
	if err := registry.Register(TestUser{}); err != nil {
		t.Fatal(err)
	}

	type card struct {
		Email string
		ID    string
	}
	sql, args, err := Select[TestUser](nil).Where(Eq("age", 3)).Into[card]().ToSQL()
	if err != nil {
		t.Fatal(err)
	}
	// Table column order, not U's field order, and qualified so joins can't make them ambiguous.
	if want := "SELECT test_user.id, test_user.email FROM test_user WHERE age = $1"; sql != want || len(args) != 1 {
		t.Errorf("got %q %v, want %q", sql, args, want)
	}

	if sql, _, _ := Select[TestUser](nil).Columns("name").Into[card]().ToSQL(); sql != "SELECT name FROM test_user" {
		t.Errorf("Columns should win over Into's list, got %q", sql)
	}

	type typo struct{ Emial string }
	if _, _, err := Select[TestUser](nil).Into[typo]().ToSQL(); err == nil || !strings.Contains(err.Error(), "Emial") {
		t.Errorf("unknown field: err = %v", err)
	}
}
