//go:build integration

package pebbleorm_test

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	m "github.com/marshallshelly/pebble-orm/internal/alltypes"
	"github.com/marshallshelly/pebble-orm/pkg/builder"
	"github.com/marshallshelly/pebble-orm/pkg/loader"
	"github.com/marshallshelly/pebble-orm/pkg/migration"
	"github.com/marshallshelly/pebble-orm/pkg/registry"
	"github.com/marshallshelly/pebble-orm/pkg/schema"
)

// TestIntegration_AllTypes covers every data type in chapter 8 of the
// PostgreSQL manual: the generated migration applies, neither the live nor the
// offline diff finds a change, and each type survives insert, select, a WHERE
// on its value, update and delete in all three exec modes, checked against
// what the database holds.
func TestIntegration_AllTypes(t *testing.T) {
	_, connStr, cleanup := setupTestDB(t)
	defer cleanup()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	// pgx reads timestamptz into time.Local and the expectations are in UTC,
	// as is the database's text output once its time zone is UTC.
	// Its 76 tables must not reach the next test's registry.AllTables().
	defer registry.Clear()
	defer func(local *time.Location) { time.Local = local }(time.Local)
	time.Local = time.UTC
	if _, err := pool.Exec(ctx, "ALTER DATABASE testdb SET timezone TO 'UTC'"); err != nil {
		t.Fatal(err)
	}

	code := map[string]*schema.TableMetadata{}
	if _, err := loader.LoadModelsFromPath("internal/alltypes", func(tm *schema.TableMetadata) error { code[tm.Name] = tm; return nil }); err != nil {
		t.Fatal(err)
	}
	up, _ := migration.NewPlanner().GenerateMigration(migration.NewDiffer().Compare(code, nil))
	if _, err := pool.Exec(ctx, up); err != nil {
		t.Fatalf("apply generated migration: %v", err)
	}
	db, err := migration.NewIntrospector(pool).IntrospectSchema(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if d := migration.NewDiffer().Compare(code, db); d.HasChanges() {
		sql, _ := migration.NewPlanner().GenerateMigration(d)
		t.Errorf("live diff not empty:\n%s", sql)
	}
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/20260101000000_init.up.sql", []byte(up), 0o644); err != nil {
		t.Fatal(err)
	}
	rec, err := migration.ReconstructSchemaFromMigrations(dir)
	if err != nil {
		t.Fatal(err)
	}
	if d := migration.NewDiffer().Compare(code, rec); d.HasChanges() {
		sql, _ := migration.NewPlanner().GenerateMigration(d)
		t.Errorf("offline diff not empty:\n%s", sql)
	}

	for _, mode := range []pgx.QueryExecMode{pgx.QueryExecModeCacheStatement, pgx.QueryExecModeExec, pgx.QueryExecModeSimpleProtocol} {
		cfg, err := pgxpool.ParseConfig(connStr)
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConnConfig.DefaultQueryExecMode = mode
		mp, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Run(mode.String(), func(t *testing.T) {
			for _, x := range typeCases() {
				x.mode = mode
				t.Run(strings.ReplaceAll(x.name, " ", "_"), func(t *testing.T) { x.run(t, mp, x) })
			}
		})
		mp.Close()
	}
}

// tc is one type: a and b are the Go values written, ta and tb what
// PostgreSQL must hold (v::text, "" = not checked), wa and wb what pebble must
// read back (nil = the value written). noEq marks types without an = operator.
type tc struct {
	name   string
	run    func(*testing.T, *pgxpool.Pool, tc)
	a, b   any
	ta, tb string
	wa, wb any
	noEq   bool
	serial bool
	// pgxText is why plain pgx can't send this Go value without the column's
	// type (exec and simple_protocol modes); "" if it can.
	pgxText  string
	textNoEq bool // a WHERE argument has no column type to borrow in those modes
	mode     pgx.QueryExecMode
}

func tcase[M any](name string, a, b any, ta, tb string) tc {
	return tc{name: name, run: typesCRUD[M], a: a, b: b, ta: ta, tb: tb}
}

func (x tc) want(wa, wb any) tc    { x.wa, x.wb = wa, wb; return x }
func (x tc) noeq() tc              { x.noEq = true; return x }
func (x tc) ser() tc               { x.serial = true; return x }
func (x tc) pgxOnly(why string) tc { x.pgxText = why; return x }
func (x tc) textEq() tc            { x.textNoEq = true; return x }

func sameValue(x, y any) bool {
	return reflect.DeepEqual(x, y) || fmt.Sprintf("%#v", x) == fmt.Sprintf("%#v", y) || fmt.Sprint(x) == fmt.Sprint(y)
}

func typesTable[M any](t *testing.T) string {
	tbl, err := registry.GetOrRegister(*new(M))
	if err != nil {
		t.Fatal(err)
	}
	return tbl.Name
}

func typesDBText(t *testing.T, pool *pgxpool.Pool, table string, id int64) (v, n *string) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), fmt.Sprintf("SELECT v::text, n::text FROM %s WHERE id = $1", table), id).Scan(&v, &n); err != nil {
		// some tables have no n column
		if err := pool.QueryRow(context.Background(), fmt.Sprintf("SELECT v::text FROM %s WHERE id = $1", table), id).Scan(&v); err != nil {
			t.Fatalf("raw read: %v", err)
		}
	}
	return v, n
}

func nullText(p *string) string {
	if p == nil {
		return "<NULL>"
	}
	return *p
}

func typesCRUD[M any](t *testing.T, pool *pgxpool.Pool, x tc) {
	ctx := context.Background()
	text := x.mode != pgx.QueryExecModeCacheStatement
	if text && x.pgxText != "" {
		t.Skip("pgx limitation in " + x.mode.String() + ": " + x.pgxText)
	}
	table := typesTable[M](t)
	wa, wb := x.wa, x.wb
	if wa == nil {
		wa = x.a
	}
	if wb == nil {
		wb = x.b
	}

	// INSERT ... RETURNING
	var row M
	rv := reflect.ValueOf(&row).Elem()
	hasN := rv.FieldByName("N").IsValid()
	if !x.serial {
		rv.FieldByName("V").Set(reflect.ValueOf(x.a))
	}
	got, err := builder.Insert[M](pool).Values(row).Returning("*").ExecReturning(ctx)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	g := reflect.ValueOf(got[0])
	id := g.FieldByName("ID").Int()
	if x.serial {
		if g.FieldByName("V").IsZero() {
			t.Errorf("serial: insert returned zero v")
		}
	} else if !sameValue(g.FieldByName("V").Interface(), wa) {
		t.Errorf("insert returned v = %#v, want %#v", g.FieldByName("V").Interface(), wa)
	}

	// The database holds what was written.
	v, n := typesDBText(t, pool, table, id)
	if x.ta != "" && nullText(v) != x.ta {
		t.Errorf("db after insert: v = %q, want %q", nullText(v), x.ta)
	}
	if hasN && n != nil {
		t.Errorf("db after insert: n = %q, want NULL", *n)
	}

	// SELECT by id.
	sel, err := builder.Select[M](pool).Where(builder.Eq("id", id)).First(ctx)
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	s := reflect.ValueOf(sel).Elem()
	if !x.serial {
		if !sameValue(s.FieldByName("V").Interface(), wa) {
			t.Errorf("select v = %#v, want %#v", s.FieldByName("V").Interface(), wa)
		}
		if hasN && !s.FieldByName("N").IsNil() {
			t.Errorf("select n = %v, want nil", s.FieldByName("N").Elem().Interface())
		}
	}

	// SELECT ... WHERE v = $1 binds the value as a parameter.
	if !x.noEq && !x.serial && !(text && x.textNoEq) {
		cnt, err := builder.Select[M](pool).Where(builder.Eq("v", x.a)).Where(builder.Eq("id", id)).Count(ctx)
		if err != nil || cnt != 1 {
			t.Errorf("where v = a: count %d, %v", cnt, err)
		}
		// In/NotIn bind one array where the values allow it (= ANY / <> ALL). Two
		// values each, because one slice argument is spread into its elements.
		cnt, err = builder.Select[M](pool).Where(builder.In("v", x.a, x.b)).Where(builder.Eq("id", id)).Count(ctx)
		if err != nil || cnt != 1 {
			t.Errorf("where v in (a, b): count %d, %v", cnt, err)
		}
		cnt, err = builder.Select[M](pool).Where(builder.NotIn("v", x.b, x.b)).Where(builder.Eq("id", id)).Count(ctx)
		if err != nil || cnt != 1 {
			t.Errorf("where v not in (b): count %d, %v", cnt, err)
		}
	}

	// UPDATE both columns.
	upd := builder.Update[M](pool).Set("v", x.b)
	if hasN {
		upd = upd.Set("n", x.b)
	}
	if aff, err := upd.Where(builder.Eq("id", id)).Exec(ctx); err != nil || aff != 1 {
		t.Fatalf("update: %d, %v", aff, err)
	}
	v, n = typesDBText(t, pool, table, id)
	if x.tb != "" && nullText(v) != x.tb {
		t.Errorf("db after update: v = %q, want %q", nullText(v), x.tb)
	}
	if hasN && x.tb != "" && nullText(n) != x.tb {
		t.Errorf("db after update: n = %q, want %q", nullText(n), x.tb)
	}
	sel, err = builder.Select[M](pool).Where(builder.Eq("id", id)).First(ctx)
	if err != nil {
		t.Fatalf("select after update: %v", err)
	}
	s = reflect.ValueOf(sel).Elem()
	if !sameValue(s.FieldByName("V").Interface(), wb) {
		t.Errorf("select after update v = %#v, want %#v", s.FieldByName("V").Interface(), wb)
	}
	if hasN && (s.FieldByName("N").IsNil() || !sameValue(s.FieldByName("N").Elem().Interface(), wb)) {
		t.Errorf("select after update n wrong: %v", s.FieldByName("N"))
	}

	// DELETE
	if aff, err := builder.Delete[M](pool).Where(builder.Eq("id", id)).Exec(ctx); err != nil || aff != 1 {
		t.Fatalf("delete: %d, %v", aff, err)
	}
	var left int
	pool.QueryRow(ctx, fmt.Sprintf("SELECT count(*) FROM %s WHERE id = $1", table), id).Scan(&left)
	if left != 0 {
		t.Errorf("delete left %d rows", left)
	}
}

func typesNum(i int64, exp int32) pgtype.Numeric {
	return pgtype.Numeric{Int: big.NewInt(i), Exp: exp, Valid: true}
}

func typeCases() []tc {
	t1 := time.Date(2024, 2, 29, 13, 45, 6, 123456000, time.UTC)
	t2 := time.Date(1999, 12, 31, 23, 59, 59, 0, time.UTC)
	tz1 := time.Date(2024, 2, 29, 13, 45, 6, 123456000, time.FixedZone("IST", 5*3600+1800))
	d1 := time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)
	d2 := time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	u1 := uuid.MustParse("01890a5d-ac96-774b-bcce-b302099a8057")
	vec := func(x, y float64) pgtype.Vec2 { return pgtype.Vec2{X: x, Y: y} }
	r32 := func(lo, hi int32) pgtype.Range[int32] {
		return pgtype.Range[int32]{Lower: lo, Upper: hi, LowerType: pgtype.Inclusive, UpperType: pgtype.Exclusive, Valid: true}
	}
	return []tc{
		tcase[m.TSmallint]("smallint", int16(-12), int16(32767), "-12", "32767"),
		tcase[m.TInteger]("integer", int32(-7), int32(2147483647), "-7", "2147483647"),
		tcase[m.TBigint]("bigint", int64(-9), int64(9223372036854775807), "-9", "9223372036854775807"),
		tcase[m.TNumeric]("numeric", typesNum(123456, -2), typesNum(-5, 0), "1234.5600", "-5.0000").want(typesNum(12345600, -4), typesNum(-50000, -4)),
		tcase[m.TDecimal]("decimal", "12.50", "-0.01", "12.50", "-0.01"),
		tcase[m.TReal]("real", float32(1.5), float32(-2.25), "1.5", "-2.25"),
		tcase[m.TDouble]("double precision", 3.141592653589793, -1e300, "3.141592653589793", "-1e+300"),
		tcase[m.TSmallserial]("smallserial", nil, int16(42), "", "42").ser(),
		tcase[m.TSerial]("serial", nil, int32(42), "", "42").ser(),
		tcase[m.TBigserial]("bigserial", nil, int64(42), "", "42").ser(),
		tcase[m.TMoney]("money", "$12.34", "-$5.00", "$12.34", "-$5.00"),
		tcase[m.TVarchar]("varchar", "héllo, 'quote'", "x", "héllo, 'quote'", "x"),
		tcase[m.TChar]("char", "ab", "abcde", "ab", "abcde").want("ab   ", "abcde"),
		tcase[m.TText]("text", "line1\nline2 \\ 😀", "", "line1\nline2 \\ 😀", ""),
		tcase[m.TBytea]("bytea", []byte{0, 1, 255}, []byte{}, `\x0001ff`, `\x`),
		tcase[m.TTimestamp]("timestamp", t1, t2, "2024-02-29 13:45:06.123456", "1999-12-31 23:59:59"),
		tcase[m.TTimestamptz]("timestamptz", tz1, t2, "2024-02-29 08:15:06.123456+00", "1999-12-31 23:59:59+00").want(tz1.UTC(), t2),
		tcase[m.TDate]("date", d1, d2, "2024-02-29", "1970-01-01"),
		tcase[m.TTime]("time", pgtype.Time{Microseconds: (13*3600+45*60+6)*1e6 + 123456, Valid: true}, pgtype.Time{Valid: true}, "13:45:06.123456", "00:00:00"),
		tcase[m.TTimetz]("timetz", "13:45:06+05:30", "00:00:00-08", "13:45:06+05:30", "00:00:00-08"),
		tcase[m.TInterval]("interval", pgtype.Interval{Months: 14, Days: 3, Microseconds: 4*3600e6 + 5e6, Valid: true}, pgtype.Interval{Microseconds: -1e6, Valid: true}, "1 year 2 mons 3 days 04:00:05", "-00:00:01"),
		tcase[m.TIntervalDur]("interval (time.Duration)", 90*time.Minute+500*time.Millisecond, -time.Second, "01:30:00.5", "-00:00:01"),
		tcase[m.TBoolean]("boolean", true, false, "true", "false"),
		tcase[m.TEnum]("enum", m.Mood("sad"), m.Mood("ok"), "sad", "ok"),
		tcase[m.TPoint]("point", pgtype.Point{P: vec(1.5, -2), Valid: true}, pgtype.Point{Valid: true}, "(1.5,-2)", "(0,0)").noeq(),
		tcase[m.TLine]("line", pgtype.Line{A: 1, B: -1, C: 0, Valid: true}, pgtype.Line{A: 0, B: 1, C: -3, Valid: true}, "{1,-1,0}", "{0,1,-3}").noeq(),
		tcase[m.TLseg]("lseg", pgtype.Lseg{P: [2]pgtype.Vec2{vec(0, 0), vec(1, 1)}, Valid: true}, pgtype.Lseg{P: [2]pgtype.Vec2{vec(1, 2), vec(3, 4)}, Valid: true}, "[(0,0),(1,1)]", "[(1,2),(3,4)]").noeq(),
		tcase[m.TBox]("box", pgtype.Box{P: [2]pgtype.Vec2{vec(1, 1), vec(0, 0)}, Valid: true}, pgtype.Box{P: [2]pgtype.Vec2{vec(3, 4), vec(1, 2)}, Valid: true}, "(1,1),(0,0)", "(3,4),(1,2)").noeq(),
		tcase[m.TPath]("path", pgtype.Path{P: []pgtype.Vec2{vec(0, 0), vec(1, 1), vec(2, 0)}, Valid: true}, pgtype.Path{P: []pgtype.Vec2{vec(0, 0), vec(1, 0)}, Closed: true, Valid: true}, "[(0,0),(1,1),(2,0)]", "((0,0),(1,0))").noeq(),
		tcase[m.TPolygon]("polygon", pgtype.Polygon{P: []pgtype.Vec2{vec(0, 0), vec(0, 1), vec(1, 0)}, Valid: true}, pgtype.Polygon{P: []pgtype.Vec2{vec(1, 1), vec(2, 2), vec(3, 1)}, Valid: true}, "((0,0),(0,1),(1,0))", "((1,1),(2,2),(3,1))").noeq(),
		tcase[m.TCircle]("circle", pgtype.Circle{P: vec(1, 2), R: 3, Valid: true}, pgtype.Circle{R: 0.5, Valid: true}, "<(1,2),3>", "<(0,0),0.5>").noeq(),
		tcase[m.TCidr]("cidr", netip.MustParsePrefix("10.1.0.0/16"), netip.MustParsePrefix("2001:db8::/32"), "10.1.0.0/16", "2001:db8::/32"),
		tcase[m.TInet]("inet", netip.MustParseAddr("192.168.1.5"), netip.MustParseAddr("::1"), "192.168.1.5/32", "::1/128"),
		tcase[m.TMacaddr]("macaddr", net.HardwareAddr{8, 0, 0x2b, 1, 2, 3}, net.HardwareAddr{255, 255, 255, 255, 255, 255}, "08:00:2b:01:02:03", "ff:ff:ff:ff:ff:ff").pgxOnly("net.HardwareAddr is encoded as bytea; pass a string"),
		tcase[m.TMacaddr8]("macaddr8", net.HardwareAddr{8, 0, 0x2b, 1, 2, 3, 4, 5}, net.HardwareAddr{0, 0, 0, 0, 0, 0, 0, 1}, "08:00:2b:01:02:03:04:05", "00:00:00:00:00:00:00:01").pgxOnly("net.HardwareAddr is encoded as bytea; pass a string"),
		tcase[m.TBit]("bit", pgtype.Bits{Bytes: []byte{0b10100000}, Len: 8, Valid: true}, pgtype.Bits{Bytes: []byte{0xff}, Len: 8, Valid: true}, "10100000", "11111111"),
		tcase[m.TVarbit]("varbit", pgtype.Bits{Bytes: []byte{0b10100000}, Len: 3, Valid: true}, pgtype.Bits{Bytes: []byte{0xff, 0x80}, Len: 9, Valid: true}, "101", "111111111"),
		tcase[m.TTsvector]("tsvector", pgtype.TSVector{Lexemes: []pgtype.TSVectorLexeme{{Word: "cat", Positions: []pgtype.TSVectorPosition{{Position: 1}}}, {Word: "fat", Positions: []pgtype.TSVectorPosition{{Position: 2, Weight: pgtype.TSVectorWeightA}}}}, Valid: true}, pgtype.TSVector{Lexemes: []pgtype.TSVectorLexeme{{Word: "dog"}}, Valid: true}, "'cat':1 'fat':2A", "'dog'"),
		tcase[m.TTsquery]("tsquery", "fat & (rat | cat)", "!x", "'fat' & ( 'rat' | 'cat' )", "!'x'").want("'fat' & ( 'rat' | 'cat' )", "!'x'"),
		tcase[m.TUUID]("uuid (Go 1.27 uuid.UUID, no tag type)", u1, uuid.Max(), u1.String(), "ffffffff-ffff-ffff-ffff-ffffffffffff"),
		tcase[m.TXML]("xml", `<a x="1">hi</a>`, "<b/>", `<a x="1">hi</a>`, "<b/>").noeq(),
		tcase[m.TJSON]("json", m.Doc{Name: "n", Tags: []string{"a", "b"}}, m.Doc{}, `{"name":"n","tags":["a","b"]}`, `{"name":"","tags":null}`).noeq(),
		tcase[m.TJSONB]("jsonb (struct)", m.Doc{Name: "n", Tags: []string{"a", "b"}}, m.Doc{}, `{"name": "n", "tags": ["a", "b"]}`, `{"name": "", "tags": null}`).textEq(),
		tcase[m.TJSONBMap]("jsonb (map)", map[string]any{"k": float64(1), "nested": map[string]any{"x": true}}, map[string]any{}, `{"k": 1, "nested": {"x": true}}`, "{}").textEq(),
		tcase[m.TJSONBString]("jsonb (string)", `{"a": 1}`, `[1, "x"]`, `{"a": 1}`, `[1, "x"]`),
		tcase[m.TJSONBBytes]("jsonb ([]byte)", []byte(`{"a": 1}`), []byte(`[1, "x"]`), `{"a": 1}`, `[1, "x"]`).textEq(),
		tcase[m.TJSONBRaw]("jsonb (json.RawMessage)", json.RawMessage(`{"a": 1}`), json.RawMessage(`[1, "x"]`), `{"a": 1}`, `[1, "x"]`).textEq(),
		tcase[m.TJSONBJSONText]("jsonb (jsontext.Value)", jsontext.Value(`{"a": 1}`), jsontext.Value(`[1, "x"]`), `{"a": 1}`, `[1, "x"]`).textEq(),
		tcase[m.TJsonpath]("jsonpath", "$.a[*] ? (@ > 1)", "$", `$."a"[*]?(@ > 1)`, "$").want(`$."a"[*]?(@ > 1)`, "$").noeq(),
		tcase[m.TTextArr]("text[]", []string{"a,b", `q"uote`, "NULL", ""}, []string{}, `{"a,b","q\"uote","NULL",""}`, "{}"),
		tcase[m.TIntArr]("integer[]", []int32{1, -2}, []int32{}, "{1,-2}", "{}"),
		tcase[m.TBigintArr]("bigint[]", []int64{1 << 40}, []int64{0}, "{1099511627776}", "{0}"),
		tcase[m.TBoolArr]("boolean[]", []bool{true, false}, []bool{}, "{t,f}", "{}"),
		tcase[m.TFloatArr]("double precision[]", []float64{1.5, -0.25}, []float64{}, "{1.5,-0.25}", "{}"),
		tcase[m.TUUIDArr]("uuid[]", []uuid.UUID{u1}, []uuid.UUID{uuid.Max(), u1}, "{"+u1.String()+"}", "{ffffffff-ffff-ffff-ffff-ffffffffffff,"+u1.String()+"}"),
		tcase[m.TTstzArr]("timestamptz[]", []time.Time{tz1}, []time.Time{}, `{"2024-02-29 08:15:06.123456+00"}`, "{}").want([]time.Time{tz1.UTC()}, []time.Time{}),
		tcase[m.TInt4range]("int4range", r32(1, 10), pgtype.Range[int32]{LowerType: pgtype.Empty, UpperType: pgtype.Empty, Valid: true}, "[1,10)", "empty").pgxOnly("Range[int32] is not registered; use Range[pgtype.Int4]"),
		tcase[m.TInt8range]("int8range", pgtype.Range[int64]{Lower: 1, Upper: 1 << 40, LowerType: pgtype.Inclusive, UpperType: pgtype.Exclusive, Valid: true}, pgtype.Range[int64]{LowerType: pgtype.Unbounded, UpperType: pgtype.Exclusive, Valid: true}, "[1,1099511627776)", "(,0)").pgxOnly("Range[int64] is not registered; use Range[pgtype.Int8]"),
		tcase[m.TNumrange]("numrange", pgtype.Range[pgtype.Numeric]{Lower: typesNum(15, -1), Upper: typesNum(225, -2), LowerType: pgtype.Inclusive, UpperType: pgtype.Inclusive, Valid: true}, pgtype.Range[pgtype.Numeric]{Lower: typesNum(-1, 0), Upper: typesNum(1, 0), LowerType: pgtype.Exclusive, UpperType: pgtype.Exclusive, Valid: true}, "[1.5,2.25]", "(-1,1)"),
		tcase[m.TTsrange]("tsrange", pgtype.Range[pgtype.Timestamp]{Lower: pgtype.Timestamp{Time: t1, Valid: true}, Upper: pgtype.Timestamp{Time: t1.Add(time.Hour), Valid: true}, LowerType: pgtype.Inclusive, UpperType: pgtype.Exclusive, Valid: true}, pgtype.Range[pgtype.Timestamp]{LowerType: pgtype.Empty, UpperType: pgtype.Empty, Valid: true}, `["2024-02-29 13:45:06.123456","2024-02-29 14:45:06.123456")`, "empty"),
		tcase[m.TTstzrange]("tstzrange", pgtype.Range[time.Time]{Lower: t1, Upper: t1.Add(time.Hour), LowerType: pgtype.Inclusive, UpperType: pgtype.Exclusive, Valid: true}, pgtype.Range[time.Time]{Lower: t2, LowerType: pgtype.Inclusive, UpperType: pgtype.Unbounded, Valid: true}, `["2024-02-29 13:45:06.123456+00","2024-02-29 14:45:06.123456+00")`, `["1999-12-31 23:59:59+00",)`).pgxOnly("Range[time.Time] is not registered; use Range[pgtype.Timestamptz]"),
		tcase[m.TDaterange]("daterange", pgtype.Range[pgtype.Date]{Lower: pgtype.Date{Time: d1, Valid: true}, Upper: pgtype.Date{Time: d1.AddDate(0, 0, 2), Valid: true}, LowerType: pgtype.Inclusive, UpperType: pgtype.Exclusive, Valid: true}, pgtype.Range[pgtype.Date]{LowerType: pgtype.Empty, UpperType: pgtype.Empty, Valid: true}, "[2024-02-29,2024-03-02)", "empty"),
		tcase[m.TInt4multirange]("int4multirange", pgtype.Multirange[pgtype.Range[int32]]{r32(1, 3), r32(5, 7)}, pgtype.Multirange[pgtype.Range[int32]]{}, "{[1,3),[5,7)}", "{}").pgxOnly("Multirange[Range[int32]] is not registered; use Range[pgtype.Int4]"),
		tcase[m.TDomain]("domain", "a@b.c", "x@y", "a@b.c", "x@y"),
		tcase[m.TOid]("oid", uint32(12345), uint32(4294967295), "12345", "4294967295"),
		tcase[m.TRegclass]("regclass", "pg_class", "pg_type", "pg_class", "pg_type").noeq(),
		tcase[m.TPgLsn]("pg_lsn", "16/B374D848", "FF/12345678", "16/B374D848", "FF/12345678"),
		tcase[m.TPgSnapshot]("pg_snapshot", "10:20:10,14,15", "1:1:", "10:20:10,14,15", "1:1:").noeq(),
		tcase[m.TAliasInt2]("int2", int16(3), int16(-3), "3", "-3"),
		tcase[m.TAliasInt4]("int4", int32(3), int32(-3), "3", "-3"),
		tcase[m.TAliasInt8]("int8", int64(3), int64(-3), "3", "-3"),
		tcase[m.TAliasFloat4]("float4", float32(0.5), float32(-0.5), "0.5", "-0.5"),
		tcase[m.TAliasFloat8]("float8", 0.5, -0.5, "0.5", "-0.5"),
		tcase[m.TAliasBool]("bool", true, false, "true", "false"),
		tcase[m.TAliasCharVarying]("character varying(20)", "abc", "", "abc", ""),
		tcase[m.TAliasCharacter]("character(5)", "ab", "abcde", "ab", "abcde").want("ab   ", "abcde"),
		tcase[m.TAliasTimestamptzLong]("timestamp with time zone", t1, t2, "2024-02-29 13:45:06.123456+00", "1999-12-31 23:59:59+00"),
		tcase[m.TAliasTimetzLong]("time with time zone", "01:02:03+00", "23:59:59-01", "01:02:03+00", "23:59:59-01"),
		tcase[m.TAliasBitVarying]("bit varying(16)", pgtype.Bits{Bytes: []byte{0x80}, Len: 1, Valid: true}, pgtype.Bits{Bytes: []byte{}, Len: 0, Valid: true}, "1", ""),
		tcase[m.TAliasSerial4]("serial4", nil, int32(7), "", "7").ser(),
	}
}
