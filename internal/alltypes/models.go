// Package alltypes has one model per PostgreSQL data type in chapter 8 of the
// manual, for TestIntegration_AllTypes.
package alltypes

import (
	"encoding/json"
	"encoding/json/jsontext"
	"net"
	"net/netip"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgtype"
)

type Mood string

type Doc struct {
	Name string   `json:"name"`
	Tags []string `json:"tags"`
}

// table_name: t_smallint
type TSmallint struct {
	ID int64  `po:"id,primaryKey,bigserial"`
	V  int16  `po:"v,smallint,notNull"`
	N  *int16 `po:"n,smallint"`
}

// table_name: t_integer
type TInteger struct {
	ID int64  `po:"id,primaryKey,bigserial"`
	V  int32  `po:"v,integer,notNull"`
	N  *int32 `po:"n,integer"`
}

// table_name: t_bigint
type TBigint struct {
	ID int64  `po:"id,primaryKey,bigserial"`
	V  int64  `po:"v,bigint,notNull"`
	N  *int64 `po:"n,bigint"`
}

// table_name: t_numeric
type TNumeric struct {
	ID int64           `po:"id,primaryKey,bigserial"`
	V  pgtype.Numeric  `po:"v,numeric(12,4),notNull"`
	N  *pgtype.Numeric `po:"n,numeric(12,4)"`
}

// table_name: t_decimal
type TDecimal struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,decimal(10,2),notNull"`
	N  *string `po:"n,decimal(10,2)"`
}

// table_name: t_real
type TReal struct {
	ID int64    `po:"id,primaryKey,bigserial"`
	V  float32  `po:"v,real,notNull"`
	N  *float32 `po:"n,real"`
}

// table_name: t_double
type TDouble struct {
	ID int64    `po:"id,primaryKey,bigserial"`
	V  float64  `po:"v,double precision,notNull"`
	N  *float64 `po:"n,double precision"`
}

// table_name: t_smallserial
type TSmallserial struct {
	ID int64 `po:"id,primaryKey,bigserial"`
	V  int16 `po:"v,smallserial"`
}

// table_name: t_serial
type TSerial struct {
	ID int64 `po:"id,primaryKey,bigserial"`
	V  int32 `po:"v,serial"`
}

// table_name: t_bigserial
type TBigserial struct {
	ID int64 `po:"id,primaryKey,bigserial"`
	V  int64 `po:"v,bigserial"`
}

// table_name: t_money
type TMoney struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,money,notNull"`
	N  *string `po:"n,money"`
}

// table_name: t_varchar
type TVarchar struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,varchar(20),notNull"`
	N  *string `po:"n,varchar(20)"`
}

// table_name: t_char
type TChar struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,char(5),notNull"`
	N  *string `po:"n,char(5)"`
}

// table_name: t_text
type TText struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,text,notNull"`
	N  *string `po:"n,text"`
}

// table_name: t_bytea
type TBytea struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  []byte  `po:"v,bytea,notNull"`
	N  *[]byte `po:"n,bytea"`
}

// table_name: t_timestamp
type TTimestamp struct {
	ID int64      `po:"id,primaryKey,bigserial"`
	V  time.Time  `po:"v,timestamp,notNull"`
	N  *time.Time `po:"n,timestamp"`
}

// table_name: t_timestamptz
type TTimestamptz struct {
	ID int64      `po:"id,primaryKey,bigserial"`
	V  time.Time  `po:"v,timestamptz,notNull"`
	N  *time.Time `po:"n,timestamptz"`
}

// table_name: t_date
type TDate struct {
	ID int64      `po:"id,primaryKey,bigserial"`
	V  time.Time  `po:"v,date,notNull"`
	N  *time.Time `po:"n,date"`
}

// table_name: t_time
type TTime struct {
	ID int64        `po:"id,primaryKey,bigserial"`
	V  pgtype.Time  `po:"v,time,notNull"`
	N  *pgtype.Time `po:"n,time"`
}

// table_name: t_timetz
type TTimetz struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,timetz,notNull"`
	N  *string `po:"n,timetz"`
}

// table_name: t_interval
type TInterval struct {
	ID int64            `po:"id,primaryKey,bigserial"`
	V  pgtype.Interval  `po:"v,interval,notNull"`
	N  *pgtype.Interval `po:"n,interval"`
}

// table_name: t_interval_dur
type TIntervalDur struct {
	ID int64          `po:"id,primaryKey,bigserial"`
	V  time.Duration  `po:"v,interval,notNull"`
	N  *time.Duration `po:"n,interval"`
}

// table_name: t_boolean
type TBoolean struct {
	ID int64 `po:"id,primaryKey,bigserial"`
	V  bool  `po:"v,boolean,notNull"`
	N  *bool `po:"n,boolean"`
}

// table_name: t_enum
type TEnum struct {
	ID int64 `po:"id,primaryKey,bigserial"`
	V  Mood  `po:"v,enum(happy,sad,ok),notNull"`
	N  *Mood `po:"n,enum(happy,sad,ok)"`
}

// table_name: t_point
type TPoint struct {
	ID int64         `po:"id,primaryKey,bigserial"`
	V  pgtype.Point  `po:"v,point,notNull"`
	N  *pgtype.Point `po:"n,point"`
}

// table_name: t_line
type TLine struct {
	ID int64        `po:"id,primaryKey,bigserial"`
	V  pgtype.Line  `po:"v,line,notNull"`
	N  *pgtype.Line `po:"n,line"`
}

// table_name: t_lseg
type TLseg struct {
	ID int64        `po:"id,primaryKey,bigserial"`
	V  pgtype.Lseg  `po:"v,lseg,notNull"`
	N  *pgtype.Lseg `po:"n,lseg"`
}

// table_name: t_box
type TBox struct {
	ID int64       `po:"id,primaryKey,bigserial"`
	V  pgtype.Box  `po:"v,box,notNull"`
	N  *pgtype.Box `po:"n,box"`
}

// table_name: t_path
type TPath struct {
	ID int64        `po:"id,primaryKey,bigserial"`
	V  pgtype.Path  `po:"v,path,notNull"`
	N  *pgtype.Path `po:"n,path"`
}

// table_name: t_polygon
type TPolygon struct {
	ID int64           `po:"id,primaryKey,bigserial"`
	V  pgtype.Polygon  `po:"v,polygon,notNull"`
	N  *pgtype.Polygon `po:"n,polygon"`
}

// table_name: t_circle
type TCircle struct {
	ID int64          `po:"id,primaryKey,bigserial"`
	V  pgtype.Circle  `po:"v,circle,notNull"`
	N  *pgtype.Circle `po:"n,circle"`
}

// table_name: t_cidr
type TCidr struct {
	ID int64         `po:"id,primaryKey,bigserial"`
	V  netip.Prefix  `po:"v,cidr,notNull"`
	N  *netip.Prefix `po:"n,cidr"`
}

// table_name: t_inet
type TInet struct {
	ID int64       `po:"id,primaryKey,bigserial"`
	V  netip.Addr  `po:"v,inet,notNull"`
	N  *netip.Addr `po:"n,inet"`
}

// table_name: t_macaddr
type TMacaddr struct {
	ID int64             `po:"id,primaryKey,bigserial"`
	V  net.HardwareAddr  `po:"v,macaddr,notNull"`
	N  *net.HardwareAddr `po:"n,macaddr"`
}

// table_name: t_macaddr8
type TMacaddr8 struct {
	ID int64             `po:"id,primaryKey,bigserial"`
	V  net.HardwareAddr  `po:"v,macaddr8,notNull"`
	N  *net.HardwareAddr `po:"n,macaddr8"`
}

// table_name: t_bit
type TBit struct {
	ID int64        `po:"id,primaryKey,bigserial"`
	V  pgtype.Bits  `po:"v,bit(8),notNull"`
	N  *pgtype.Bits `po:"n,bit(8)"`
}

// table_name: t_varbit
type TVarbit struct {
	ID int64        `po:"id,primaryKey,bigserial"`
	V  pgtype.Bits  `po:"v,varbit(16),notNull"`
	N  *pgtype.Bits `po:"n,varbit(16)"`
}

// table_name: t_tsvector
type TTsvector struct {
	ID int64            `po:"id,primaryKey,bigserial"`
	V  pgtype.TSVector  `po:"v,tsvector,notNull"`
	N  *pgtype.TSVector `po:"n,tsvector"`
}

// table_name: t_tsquery
type TTsquery struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,tsquery,notNull"`
	N  *string `po:"n,tsquery"`
}

// table_name: t_uuid
type TUUID struct {
	ID int64      `po:"id,primaryKey,bigserial"`
	V  uuid.UUID  `po:"v,notNull"`
	N  *uuid.UUID `po:"n"`
}

// table_name: t_xml
type TXML struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,xml,notNull"`
	N  *string `po:"n,xml"`
}

// table_name: t_json
type TJSON struct {
	ID int64 `po:"id,primaryKey,bigserial"`
	V  Doc   `po:"v,json,notNull"`
	N  *Doc  `po:"n,json"`
}

// table_name: t_jsonb
type TJSONB struct {
	ID int64 `po:"id,primaryKey,bigserial"`
	V  Doc   `po:"v,jsonb,notNull"`
	N  *Doc  `po:"n,jsonb"`
}

// table_name: t_jsonb_map
type TJSONBMap struct {
	ID int64           `po:"id,primaryKey,bigserial"`
	V  map[string]any  `po:"v,jsonb,notNull"`
	N  *map[string]any `po:"n,jsonb"`
}

// The four Go types pgx treats as JSON text that is already encoded.

// table_name: t_jsonb_string
type TJSONBString struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,jsonb,notNull"`
	N  *string `po:"n,jsonb"`
}

// table_name: t_jsonb_bytes
type TJSONBBytes struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  []byte  `po:"v,jsonb,notNull"`
	N  *[]byte `po:"n,jsonb"`
}

// table_name: t_jsonb_raw
type TJSONBRaw struct {
	ID int64            `po:"id,primaryKey,bigserial"`
	V  json.RawMessage  `po:"v,jsonb,notNull"`
	N  *json.RawMessage `po:"n,jsonb"`
}

// table_name: t_jsonb_jsontext
type TJSONBJSONText struct {
	ID int64           `po:"id,primaryKey,bigserial"`
	V  jsontext.Value  `po:"v,jsonb,notNull"`
	N  *jsontext.Value `po:"n,jsonb"`
}

// table_name: t_jsonpath
type TJsonpath struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,jsonpath,notNull"`
	N  *string `po:"n,jsonpath"`
}

// table_name: t_text_arr
type TTextArr struct {
	ID int64     `po:"id,primaryKey,bigserial"`
	V  []string  `po:"v,text[],notNull"`
	N  *[]string `po:"n,text[]"`
}

// table_name: t_int_arr
type TIntArr struct {
	ID int64    `po:"id,primaryKey,bigserial"`
	V  []int32  `po:"v,integer[],notNull"`
	N  *[]int32 `po:"n,integer[]"`
}

// table_name: t_bigint_arr
type TBigintArr struct {
	ID int64    `po:"id,primaryKey,bigserial"`
	V  []int64  `po:"v,bigint[],notNull"`
	N  *[]int64 `po:"n,bigint[]"`
}

// table_name: t_bool_arr
type TBoolArr struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  []bool  `po:"v,boolean[],notNull"`
	N  *[]bool `po:"n,boolean[]"`
}

// table_name: t_float_arr
type TFloatArr struct {
	ID int64      `po:"id,primaryKey,bigserial"`
	V  []float64  `po:"v,double precision[],notNull"`
	N  *[]float64 `po:"n,double precision[]"`
}

// table_name: t_uuid_arr
type TUUIDArr struct {
	ID int64        `po:"id,primaryKey,bigserial"`
	V  []uuid.UUID  `po:"v,uuid[],notNull"`
	N  *[]uuid.UUID `po:"n,uuid[]"`
}

// table_name: t_tstz_arr
type TTstzArr struct {
	ID int64        `po:"id,primaryKey,bigserial"`
	V  []time.Time  `po:"v,timestamptz[],notNull"`
	N  *[]time.Time `po:"n,timestamptz[]"`
}

// table_name: t_int4range
type TInt4range struct {
	ID int64                `po:"id,primaryKey,bigserial"`
	V  pgtype.Range[int32]  `po:"v,int4range,notNull"`
	N  *pgtype.Range[int32] `po:"n,int4range"`
}

// table_name: t_int8range
type TInt8range struct {
	ID int64                `po:"id,primaryKey,bigserial"`
	V  pgtype.Range[int64]  `po:"v,int8range,notNull"`
	N  *pgtype.Range[int64] `po:"n,int8range"`
}

// table_name: t_numrange
type TNumrange struct {
	ID int64                         `po:"id,primaryKey,bigserial"`
	V  pgtype.Range[pgtype.Numeric]  `po:"v,numrange,notNull"`
	N  *pgtype.Range[pgtype.Numeric] `po:"n,numrange"`
}

// table_name: t_tsrange
type TTsrange struct {
	ID int64                           `po:"id,primaryKey,bigserial"`
	V  pgtype.Range[pgtype.Timestamp]  `po:"v,tsrange,notNull"`
	N  *pgtype.Range[pgtype.Timestamp] `po:"n,tsrange"`
}

// table_name: t_tstzrange
type TTstzrange struct {
	ID int64                    `po:"id,primaryKey,bigserial"`
	V  pgtype.Range[time.Time]  `po:"v,tstzrange,notNull"`
	N  *pgtype.Range[time.Time] `po:"n,tstzrange"`
}

// table_name: t_daterange
type TDaterange struct {
	ID int64                      `po:"id,primaryKey,bigserial"`
	V  pgtype.Range[pgtype.Date]  `po:"v,daterange,notNull"`
	N  *pgtype.Range[pgtype.Date] `po:"n,daterange"`
}

// table_name: t_int4multirange
type TInt4multirange struct {
	ID int64                                  `po:"id,primaryKey,bigserial"`
	V  pgtype.Multirange[pgtype.Range[int32]] `po:"v,int4multirange,notNull"`
}

// domain: email_address AS text CHECK (VALUE ~ '@')
// table_name: t_domain
type TDomain struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,domain(email_address),notNull"`
	N  *string `po:"n,domain(email_address)"`
}

// table_name: t_oid
type TOid struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  uint32  `po:"v,oid,notNull"`
	N  *uint32 `po:"n,oid"`
}

// table_name: t_regclass
type TRegclass struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,regclass,notNull"`
	N  *string `po:"n,regclass"`
}

// table_name: t_pg_lsn
type TPgLsn struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,pg_lsn,notNull"`
	N  *string `po:"n,pg_lsn"`
}

// table_name: t_pg_snapshot
type TPgSnapshot struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,pg_snapshot,notNull"`
	N  *string `po:"n,pg_snapshot"`
}

// table_name: t_alias_int2
type TAliasInt2 struct {
	ID int64  `po:"id,primaryKey,bigserial"`
	V  int16  `po:"v,int2,notNull"`
	N  *int16 `po:"n,int2"`
}

// table_name: t_alias_int4
type TAliasInt4 struct {
	ID int64  `po:"id,primaryKey,bigserial"`
	V  int32  `po:"v,int4,notNull"`
	N  *int32 `po:"n,int4"`
}

// table_name: t_alias_int8
type TAliasInt8 struct {
	ID int64  `po:"id,primaryKey,bigserial"`
	V  int64  `po:"v,int8,notNull"`
	N  *int64 `po:"n,int8"`
}

// table_name: t_alias_float4
type TAliasFloat4 struct {
	ID int64    `po:"id,primaryKey,bigserial"`
	V  float32  `po:"v,float4,notNull"`
	N  *float32 `po:"n,float4"`
}

// table_name: t_alias_float8
type TAliasFloat8 struct {
	ID int64    `po:"id,primaryKey,bigserial"`
	V  float64  `po:"v,float8,notNull"`
	N  *float64 `po:"n,float8"`
}

// table_name: t_alias_bool
type TAliasBool struct {
	ID int64 `po:"id,primaryKey,bigserial"`
	V  bool  `po:"v,bool,notNull"`
	N  *bool `po:"n,bool"`
}

// table_name: t_alias_char_varying
type TAliasCharVarying struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,character varying(20),notNull"`
	N  *string `po:"n,character varying(20)"`
}

// table_name: t_alias_character
type TAliasCharacter struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,character(5),notNull"`
	N  *string `po:"n,character(5)"`
}

// table_name: t_alias_timestamptz_long
type TAliasTimestamptzLong struct {
	ID int64      `po:"id,primaryKey,bigserial"`
	V  time.Time  `po:"v,timestamp with time zone,notNull"`
	N  *time.Time `po:"n,timestamp with time zone"`
}

// table_name: t_alias_timetz_long
type TAliasTimetzLong struct {
	ID int64   `po:"id,primaryKey,bigserial"`
	V  string  `po:"v,time with time zone,notNull"`
	N  *string `po:"n,time with time zone"`
}

// table_name: t_alias_bit_varying
type TAliasBitVarying struct {
	ID int64        `po:"id,primaryKey,bigserial"`
	V  pgtype.Bits  `po:"v,bit varying(16),notNull"`
	N  *pgtype.Bits `po:"n,bit varying(16)"`
}

// table_name: t_alias_serial4
type TAliasSerial4 struct {
	ID int64 `po:"id,primaryKey,bigserial"`
	V  int32 `po:"v,serial4"`
}
