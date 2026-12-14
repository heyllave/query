package eval

import (
	"bufio"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/heyllave/query/parser"
	"github.com/heyllave/query/validate"
)

// exprFields is the schema the golden corpus queries are held to here. The
// corpus also probes unknown fields and refused shapes on purpose; those must
// fail the same way down both paths, so they stay in the sample.
var exprFields = []validate.FieldConfig{
	{Name: "state", Type: validate.TypeText, AllowedOps: validate.TextOps},
	{Name: "name", Type: validate.TypeText, AllowedOps: validate.TextOps},
	{Name: "cluster", Type: validate.TypeText, AllowedOps: validate.TextOps},
	{Name: "total", Type: validate.TypeDecimal, AllowedOps: validate.NumericOps},
	{Name: "qty", Type: validate.TypeInteger, AllowedOps: validate.NumericOps},
	{Name: "paid", Type: validate.TypeBoolean, AllowedOps: validate.BoolOps},
	{Name: "created_at", Type: validate.TypeDatetime, AllowedOps: validate.DateOps},
	{Name: "ttl", Type: validate.TypeDuration, AllowedOps: validate.DurationOps},
	{Name: "labels", Type: validate.TypeText, AllowedOps: validate.TextOps, Nested: true},
	{Name: "orders", Type: validate.TypeList, Elements: []validate.FieldConfig{
		{Name: "status", Type: validate.TypeText, AllowedOps: validate.TextOps},
		{Name: "qty", Type: validate.TypeInteger, AllowedOps: validate.NumericOps},
		{Name: "sku", Type: validate.TypeText, AllowedOps: validate.TextOps},
	}},
}

func exprRecords() []map[string]any {
	return []map[string]any{
		{"state": "draft", "name": "Joan", "total": 60000.0, "qty": int64(3), "paid": true,
			"created_at": time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC), "ttl": 4 * time.Hour,
			"labels": map[string]any{"dev": "jane", "env": "prod"},
			"orders": []any{map[string]any{"status": "shipped", "qty": int64(2), "sku": "abc"}}},
		{"state": "Issued", "name": "bob", "total": 100.0, "qty": int64(0), "paid": false,
			"created_at": time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC), "ttl": time.Minute,
			"labels": map[string]any{"env": "dev"}, "orders": []any{}},
		{"state": "void", "total": 0.0},
	}
}

// corpusQueries reads the golden corpus the bridges pin the language with,
// which is as representative a sample of query shapes as the module has.
func corpusQueries(t *testing.T) []string {
	t.Helper()
	f, err := os.Open("../internal/bridgejson/testdata/queries.txt")
	if err != nil {
		t.Fatalf("open the golden corpus: %v", err)
	}
	defer func() { _ = f.Close() }()
	var out []string
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := s.Text()
		if line != "" {
			out = append(out, line)
		}
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	if len(out) < 300 {
		t.Fatalf("the corpus has %d queries, expected at least 300", len(out))
	}
	return out
}

// TestCompileExpr_MatchesCompileAcrossTheCorpus compiles every corpus query
// down both paths — Compile(q) and CompileExpr(Parse(q)) — and holds them to
// the same verdicts: both refuse, or both accept and match the same records.
func TestCompileExpr_MatchesCompileAcrossTheCorpus(t *testing.T) {
	records := exprRecords()
	compiled := 0
	for _, q := range corpusQueries(t) {
		direct, directErr := Compile(q, exprFields, WithMaxLength(0))
		expr, parseErr := parser.Parse(q, 0)
		if parseErr != nil {
			// A query that does not parse never reaches CompileExpr; Compile
			// must have refused it at the same stage.
			if directErr == nil {
				t.Errorf("Compile(%q) succeeded where Parse failed with %v", q, parseErr)
			}
			continue
		}
		viaExpr, exprErr := CompileExpr(expr, exprFields)
		if (directErr == nil) != (exprErr == nil) {
			t.Errorf("Compile(%q) err = %v, CompileExpr err = %v; want the same verdict", q, directErr, exprErr)
			continue
		}
		if directErr != nil {
			// Both refusals come from the shared checks, so they read alike.
			if directErr.Error() != exprErr.Error() {
				t.Errorf("Compile(%q) = %v, CompileExpr = %v; want the same failure", q, directErr, exprErr)
			}
			continue
		}
		compiled++
		for i, rec := range records {
			if got, want := viaExpr.Match(rec), direct.Match(rec); got != want {
				t.Errorf("record %d: CompileExpr(Parse(%q)).Match = %v, Compile(%q).Match = %v", i, q, got, q, want)
			}
		}
	}
	if compiled < 50 {
		t.Errorf("only %d corpus queries compiled; the equivalence sweep lost its coverage", compiled)
	}
}

func TestCompileValueExpr_MatchesCompileValue(t *testing.T) {
	queries := []string{
		"6*7", "(50000+1000)*1.1", "now()-7d", "upper(name)", "len(name)+1",
		"coalesce(name, \"nobody\")", "sum(orders)", "min(2, qty)", "[total]*2",
	}
	rec := exprRecords()[0]
	for _, q := range queries {
		direct, directErr := CompileValue(q, exprFields, WithMaxLength(0))
		expr, parseErr := parser.ParseValue(q, 0)
		if parseErr != nil {
			t.Fatalf("ParseValue(%q): %v", q, parseErr)
		}
		viaExpr, exprErr := CompileValueExpr(expr, exprFields)
		if (directErr == nil) != (exprErr == nil) {
			t.Errorf("CompileValue(%q) err = %v, CompileValueExpr err = %v", q, directErr, exprErr)
			continue
		}
		if directErr != nil {
			continue
		}
		want, wantErr := direct.Eval(rec)
		got, gotErr := viaExpr.Eval(rec)
		if !errors.Is(gotErr, wantErr) && (gotErr == nil) != (wantErr == nil) {
			t.Errorf("Eval(%q) err = %v via expr, %v direct", q, gotErr, wantErr)
			continue
		}
		if eq := func(a, b any) bool {
			if ta, ok := a.(time.Time); ok {
				tb, ok := b.(time.Time)
				return ok && tb.Sub(ta) < time.Second && ta.Sub(tb) < time.Second
			}
			return a == b
		}; !eq(got, want) {
			t.Errorf("Eval(%q) = %v via expr, %v direct", q, got, want)
		}
	}
}

func TestCompileExpr_RefusesNilAndWrongRoots(t *testing.T) {
	if _, err := CompileExpr(nil, exprFields); err == nil {
		t.Error("CompileExpr(nil) must fail")
	}
	expr, err := parser.Parse("state=draft", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CompileValueExpr(expr, exprFields); err == nil {
		t.Error("CompileValueExpr on a boolean tree must fail")
	}
}

// TestCompileExpr_StringPrintsTheTree pins what a program compiled from a
// tree reports as its source: the printed form.
func TestCompileExpr_StringPrintsTheTree(t *testing.T) {
	expr, err := parser.Parse("state=draft AND total>5", 0)
	if err != nil {
		t.Fatal(err)
	}
	prog, err := CompileExpr(expr, exprFields)
	if err != nil {
		t.Fatal(err)
	}
	if prog.String() != "state=draft AND total>5" {
		t.Errorf("String() = %q", prog.String())
	}
}
