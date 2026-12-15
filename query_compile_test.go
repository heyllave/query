package query_test

import (
	"strings"
	"testing"

	query "github.com/heyllave/query"
	"github.com/heyllave/query/validate"
)

func TestCompile_ReturnsAReusableProgram(t *testing.T) {
	prog, err := query.Compile("state=draft AND total>500", testFields)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if !prog.Match(map[string]any{"state": "draft", "total": 600}) {
		t.Error("Match = false, want true")
	}
	if prog.Match(map[string]any{"state": "void", "total": 600}) {
		t.Error("Match = true, want false")
	}
}

func TestCompile_HonorsParsingOptions(t *testing.T) {
	if _, err := query.Compile("state=draft total>5", testFields, query.WithExplicitAnd()); err == nil {
		t.Error("WithExplicitAnd must refuse the implicit AND")
	}
	if _, err := query.Compile(strings.Repeat("a", 20)+"=1", testFields, query.WithMaxLength(5)); err == nil {
		t.Error("WithMaxLength must bound the query")
	}
}

func TestCompileValue_ReturnsAReusableProgram(t *testing.T) {
	prog, err := query.CompileValue("[total]*2", testFields)
	if err != nil {
		t.Fatalf("CompileValue: %v", err)
	}
	got, err := prog.Eval(map[string]any{"total": 21.0})
	if err != nil || got != 42.0 {
		t.Errorf("Eval = %v, %v; want 42", got, err)
	}
}

func TestCompileValue_ChecksSignatures(t *testing.T) {
	fields := []validate.FieldConfig{
		{Name: "createdAt", Type: validate.TypeDatetime, AllowedOps: validate.DateOps},
	}
	if _, err := query.CompileValue("month(12)", fields); err == nil {
		t.Error("month(12) must be refused: month takes a date")
	}
}
