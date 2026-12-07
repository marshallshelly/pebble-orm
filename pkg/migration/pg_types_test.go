package migration

import (
	"testing"
)

// Offline reconstruct read a multi-word type up to its first space, so every
// double precision column came back as "double" and was re-altered on every
// generate.
func TestParseColDefMultiWordTypes(t *testing.T) {
	for def, want := range map[string]string{
		"score double precision NOT NULL":                       "double precision",
		"at timestamp with time zone DEFAULT now()":             "timestamp with time zone",
		"at time with time zone":                                "time with time zone",
		"name character varying(20) NOT NULL UNIQUE":            "character varying(20)",
		"flags bit varying(16)":                                 "bit varying(16)",
		"vals double precision[] CHECK (cardinality(vals) > 0)": "double precision[]",
		"id bigserial PRIMARY KEY":                              "bigserial",
		"t text COLLATE \"C\"":                                  "text",
	} {
		if got := parseColDef(def, 0).SQLType; got != want {
			t.Errorf("parseColDef(%q).SQLType = %q, want %q", def, got, want)
		}
	}
	if col := parseColDef("n smallserial", 0); col.Nullable || !col.AutoIncrement {
		t.Errorf("smallserial: Nullable=%v AutoIncrement=%v", col.Nullable, col.AutoIncrement)
	}
}

// An authored alias and the name the introspector reports are the same type.
func TestNormalizeTypeAliases(t *testing.T) {
	d := NewDiffer()
	for _, pair := range [][2]string{
		{"character varying(20)", "varchar(20)"},
		{"character(5)", "char(5)"},
		{"bpchar(5)", "char(5)"},
		{"bit varying(16)", "varbit(16)"},
		{"time with time zone", "timetz"},
		{"character varying(20)[]", "varchar(20)[]"},
	} {
		if a, b := d.normalizeType(pair[0]), d.normalizeType(pair[1]); a != b {
			t.Errorf("normalizeType(%q) = %q, normalizeType(%q) = %q", pair[0], a, pair[1], b)
		}
	}
	if d.normalizeType("character varying(20)") == d.normalizeType("char(20)") {
		t.Error("varchar and char must stay different types")
	}
}

// information_schema reports bit lengths in character_maximum_length.
func TestBuildSQLTypeBitLength(t *testing.T) {
	eight, sixteen := 8, 16
	if got := buildSQLType("bit", "bit", &eight, nil, nil); got != "bit(8)" {
		t.Errorf("bit = %q", got)
	}
	if got := buildSQLType("bit varying", "varbit", &sixteen, nil, nil); got != "varbit(16)" {
		t.Errorf("bit varying = %q", got)
	}
}
