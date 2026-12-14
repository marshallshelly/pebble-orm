package builder

import (
	"encoding/json"
	"encoding/json/jsontext"
	"reflect"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/marshallshelly/pebble-orm/pkg/registry"
)

type counterRow struct {
	ID  int64 `po:"id,primaryKey,bigserial"`
	Seq int32 `po:"seq,serial"`
}

type taggedDoc struct {
	ID   int64           `po:"id,primaryKey,bigserial"`
	Meta struct{ A int } `po:"meta,jsonb"`
	Refs []uuid.UUID     `po:"refs,uuid[]"`
}

// A row that sets no column is "(id) VALUES (DEFAULT)", not the "() VALUES
// ()" syntax error; a zero serial that isn't the key is left to its sequence.
func TestBuildInsertSQL_AllDefaults(t *testing.T) {
	table, err := registry.GetOrRegister(counterRow{})
	if err != nil {
		t.Fatal(err)
	}
	sql, args, err := buildInsertSQL(insertSpec{table: table, rows: []any{counterRow{}, counterRow{}}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "INSERT INTO counter_row (id) VALUES (DEFAULT), (DEFAULT)"; sql != want || len(args) != 0 {
		t.Errorf("got %q %v, want %q", sql, args, want)
	}
}

// exec and simple_protocol modes send no parameter types, so pgx encodes by Go
// type alone: Set must prepare values the way Insert does, and a UUID slice
// must be one pgx registers, also in WHERE.
func TestValuesEncodeWithoutColumnTypes(t *testing.T) {
	table, err := registry.GetOrRegister(taggedDoc{})
	if err != nil {
		t.Fatal(err)
	}
	ids := []uuid.UUID{uuid.Max()}
	_, args, err := buildUpdateSQL(updateSpec{
		table: table,
		sets:  []setClause{{"meta", struct{ A int }{A: 1}}, {"refs", ids}},
		where: []Condition{Eq("refs", ids)},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []pgtype.UUID{{Bytes: uuid.Max(), Valid: true}}
	if args[0] != `{"A":1}` {
		t.Errorf("jsonb set arg = %#v, want marshalled JSON", args[0])
	}
	if !reflect.DeepEqual(args[1], wantIDs) || !reflect.DeepEqual(args[2], wantIDs) {
		t.Errorf("uuid slice args = %#v, %#v, want []pgtype.UUID", args[1], args[2])
	}
}

type jsonName string

type jsonMarshalName string

func (jsonMarshalName) MarshalJSON() ([]byte, error) { return []byte(`"custom"`), nil }

// marshalJSONB follows pgx's JSONCodec: text that is already JSON goes as is,
// everything else is marshalled.
func TestMarshalJSONBMatchesPgx(t *testing.T) {
	text := `{"a": 1}`
	var nilPtr *struct{ A int }
	cases := []struct {
		name string
		in   any
		want any
	}{
		{"string", text, text},
		{"*string", &text, text},
		{"named string", jsonName(text), text},
		{"[]byte", []byte(text), text},
		{"json.RawMessage", json.RawMessage(text), text},
		{"jsontext.Value", jsontext.Value(text), text},
		{"MarshalJSON wins over the string kind", jsonMarshalName("x"), `"custom"`},
		{"struct", struct{ A int }{1}, `{"A":1}`},
		{"map", map[string]int{"a": 1}, `{"a":1}`},
		{"nil", nil, nil},
		{"nil pointer", nilPtr, nil},
		{"nil []byte", []byte(nil), nil},
		{"nil map", map[string]int(nil), nil},
	}
	for _, c := range cases {
		got, err := marshalJSONB(c.in)
		if err != nil || got != c.want {
			t.Errorf("%s: got %#v, %v; want %#v", c.name, got, err, c.want)
		}
	}
}
