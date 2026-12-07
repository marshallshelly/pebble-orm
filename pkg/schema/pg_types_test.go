package schema

import "testing"

// Every type in chapter 8 of the PostgreSQL manual is a type option. One that
// wasn't silently became text (or whatever the Go type inferred).
func TestGetSQLTypeKnowsEveryBuiltinType(t *testing.T) {
	for _, typ := range []string{
		"money", "smallserial", "serial2", "serial4", "serial8", "int2", "int4", "int8", "float4", "float8",
		"character varying(20)", "character(5)", "bpchar", "bit(8)", "bit varying(16)", "varbit(16)",
		"timetz", "time with time zone", "timestamp with time zone", "time without time zone",
		"macaddr8", "xml", "jsonpath", "oid", "regclass", "regtype", "pg_lsn", "pg_snapshot",
		"int4multirange", "int8multirange", "nummultirange", "tsmultirange", "tstzmultirange", "datemultirange",
	} {
		opts, err := ParseTag("v," + typ)
		if err != nil {
			t.Fatal(err)
		}
		if got := opts.GetSQLType(); got != typ {
			t.Errorf("GetSQLType(%q) = %q", typ, got)
		}
	}
}

// PostgreSQL makes every serial column NOT NULL, so the model must say so or
// every diff wants DROP NOT NULL.
func TestSerialColumnsAreNotNull(t *testing.T) {
	for _, typ := range []string{"serial", "bigserial", "smallserial", "serial2", "serial4", "serial8"} {
		opts, err := ParseTag("seq," + typ)
		if err != nil {
			t.Fatal(err)
		}
		col := BuildColumn(opts, FieldMeta{GoField: "Seq"})
		if col.Nullable || !col.AutoIncrement {
			t.Errorf("%s: Nullable=%v AutoIncrement=%v", typ, col.Nullable, col.AutoIncrement)
		}
	}
}
