package eval

import (
	"testing"
	"time"

	"github.com/heyllave/query/validate"
)

var benchFields = []validate.FieldConfig{
	{Name: "state", Type: validate.TypeText, AllowedOps: validate.TextOps},
	{Name: "name", Type: validate.TypeText, AllowedOps: validate.TextOps},
	{Name: "total", Type: validate.TypeDecimal, AllowedOps: validate.NumericOps},
	{Name: "created_at", Type: validate.TypeDatetime, AllowedOps: validate.DateOps},
	{Name: "labels", Type: validate.TypeText, AllowedOps: validate.TextOps, Nested: true},
	{Name: "orders", Type: validate.TypeList, Elements: []validate.FieldConfig{
		{Name: "status", Type: validate.TypeText, AllowedOps: validate.TextOps},
		{Name: "qty", Type: validate.TypeInteger, AllowedOps: validate.NumericOps},
	}},
}

func benchRecord() map[string]any {
	return map[string]any{
		"state":      "draft",
		"name":       "Joan Miró",
		"total":      60000.0,
		"created_at": time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC),
		"labels":     map[string]any{"dev": "jane", "env": "prod"},
		"orders": []any{
			map[string]any{"status": "shipped", "qty": int64(2)},
			map[string]any{"status": "pending", "qty": int64(1)},
		},
	}
}

// BenchmarkCompile measures the whole pipeline — parse, validate, call
// checks, matcher compilation — for representative query shapes.
func BenchmarkCompile(b *testing.B) {
	for _, bb := range []struct{ name, query string }{
		{"simple", "state=draft"},
		{"and3", "state=draft AND total>50000 AND name=Jo*"},
		{"function", "lower(name)=joan* AND created_at>=now()-7d"},
		{"selector", "orders@(status=shipped AND qty>1)"},
	} {
		b.Run(bb.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := Compile(bb.query, benchFields); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkMatch measures the per-record cost of a compiled program over a
// map record, one sub-benchmark per lookup shape.
func BenchmarkMatch(b *testing.B) {
	rec := benchRecord()
	for _, bb := range []struct{ name, query string }{
		{"flat", "state=draft AND total>50000"},
		{"nested", "labels.dev=jane"},
		{"wildcard", "name=Jo*"},
		{"selector", "orders@(status=shipped AND qty>1)"},
		{"selectorAll", "orders@all(qty>0)"},
		{"function", "lower(name)=joan*"},
	} {
		prog, err := Compile(bb.query, benchFields)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(bb.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				prog.Match(rec)
			}
		})
	}
}

// BenchmarkValue measures value expressions: compiling, and evaluating a
// compiled program against a record.
func BenchmarkValue(b *testing.B) {
	rec := benchRecord()
	const query = "round([total]*1.19, 2)"
	b.Run("CompileValue", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := CompileValue(query, benchFields); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Eval", func(b *testing.B) {
		prog, err := CompileValue(query, benchFields)
		if err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := prog.Eval(rec); err != nil {
				b.Fatal(err)
			}
		}
	})
}
