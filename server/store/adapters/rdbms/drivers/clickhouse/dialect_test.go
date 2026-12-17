package clickhouse

import (
	"testing"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/madnikulin50/lowcode/server/pkg/dal"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/ddl"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/ql"
)

func TestIntervalExpr(t *testing.T) {
	d := Dialect()
	x, err := d.ExprHandler(&ql.ASTNode{Ref: "interval"},
		exp.NewLiteralExpression("?", "HOUR"),
		exp.NewLiteralExpression("?", 1),
	)
	if err != nil {
		t.Fatal(err)
	}
	sql, args, err := goqu.Select(x).ToSQL()
	if err != nil {
		t.Fatal(err)
	}
	if sql != "SELECT toIntervalHour(?)" || len(args) != 1 || args[0] != int64(1) {
		t.Fatalf("got %s %v", sql, args)
	}
	if _, err = d.ExprHandler(&ql.ASTNode{Ref: "interval"},
		exp.NewLiteralExpression("?", "HOUR); DROP TABLE x; --"),
		exp.NewLiteralExpression("?", 1),
	); err == nil {
		t.Fatal("expected error for invalid interval unit")
	}
}

func TestTimestampEncode(t *testing.T) {
	tt := &TypeTimestamp{TypeTimestamp: &dal.TypeTimestamp{Precision: 3, Timezone: true}}
	for _, in := range []string{
		"2026-12-16T15:37:52.789Z",
		"2026-12-16T15:37:52Z",
		"2026-12-16 15:37:52.789",
	} {
		v, err := tt.Encode(in)
		if err != nil {
			t.Fatalf("Encode(%q): %v", in, err)
		}
		ts, ok := v.(time.Time)
		if !ok {
			t.Fatalf("Encode(%q) returned %T, want time.Time", in, v)
		}
		if ts.UTC().Format("2006-01-02 15:04:05") != "2026-12-16 15:37:52" {
			t.Fatalf("unexpected time %v", ts)
		}
	}
}

func TestAddColumnSQL(t *testing.T) {
	d := Dialect()
	q, _, err := (&addColumn{
		Dialect: d,
		Table:   "syslog_events",
		Column:  &ddl.Column{Ident: "namespaceID", Type: &ddl.ColumnType{Name: "UInt64", Null: true}},
	}).ToSQL()
	if err != nil {
		t.Fatal(err)
	}
	want := "ALTER TABLE `syslog_events` ADD COLUMN `namespaceID` Nullable(UInt64)"
	if q != want {
		t.Fatalf("got %q, want %q", q, want)
	}

	q2, _, err := (&addColumn{
		Dialect: d,
		Table:   "syslog_events",
		Column:  &ddl.Column{Ident: "severity", Type: &ddl.ColumnType{Name: "UInt8", Null: false}},
	}).ToSQL()
	if err != nil {
		t.Fatal(err)
	}
	want2 := "ALTER TABLE `syslog_events` ADD COLUMN `severity` UInt8"
	if q2 != want2 {
		t.Fatalf("got %q, want %q", q2, want2)
	}
}

func TestColumnFitsSyslogSchema(t *testing.T) {
	d := Dialect()

	cases := []struct {
		name   string
		attr   dal.Type
		chType string
	}{
		{"id UInt64", &dal.TypeID{}, "UInt64"},
		{"timestamp DateTime64(3)", &dal.TypeTimestamp{Precision: 3, Timezone: true}, "DateTime64(3)"},
		{"text String", &dal.TypeText{}, "String"},
		{"number Float64 into UInt8", &dal.TypeNumber{}, "UInt8"},
		{"number Float64 into UInt32", &dal.TypeNumber{}, "UInt32"},
		{"bool UInt8", &dal.TypeBoolean{}, "UInt8"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want, err := d.AttributeToColumn(&dal.Attribute{Ident: "f", Type: tc.attr})
			if err != nil {
				t.Fatal(err)
			}
			got := &ddl.Column{Ident: "f", Type: &ddl.ColumnType{Name: tc.chType}}
			if !d.ColumnFits(got, want) {
				t.Fatalf("ColumnFits(%s, %s) = false, want true", tc.chType, want.Type.Name)
			}
			if !d.ColumnFits(want, got) {
				t.Fatalf("ColumnFits(%s, %s) = false (reverse), want true", want.Type.Name, tc.chType)
			}
		})
	}
}
