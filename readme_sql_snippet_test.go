package query_test

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	query "github.com/heyllave/query"
	"github.com/heyllave/query/ast"
	"github.com/heyllave/query/output"
	"github.com/heyllave/query/token"
	"github.com/heyllave/query/validate"
)

// The README's SQL visitor, compiled. A reader copies that snippet, so it is
// held here between the two markers and TestReadmeSQLSnippet_IsTheOneTested
// keeps the README to the same text; the test after it attacks what compiles.

// snippet:start
// columns is the allowlist: the only text a query can put into the SQL.
var columns = map[string]string{
	"state": "invoices.state",
	"total": "invoices.total",
}

type sqlVisitor struct {
	params []any
	err    error
}

func (v *sqlVisitor) VisitBinary(e *ast.BinaryExpr) string {
	left := ast.Visit[string](v, e.Left)
	right := ast.Visit[string](v, e.Right)
	if e.Op == token.And {
		return left + " AND " + right
	}
	return left + " OR " + right
}

func (v *sqlVisitor) VisitQualifier(e *ast.QualifierExpr) string {
	col, ok := columns[e.Field.String()]
	if !ok {
		v.err = fmt.Errorf("field %q cannot be queried", e.Field.String())
		return ""
	}
	v.params = append(v.params, e.Value.Any())
	return fmt.Sprintf("%s %s $%d", col, output.SQLOperator(e.Operator, false), len(v.params))
}

// snippet:end

// The README leaves these five to the reader. They follow the same rule: a
// name the tables do not hold is an error.

func (v *sqlVisitor) VisitUnary(e *ast.UnaryExpr) string {
	return "NOT (" + ast.Visit[string](v, e.Expr) + ")"
}

func (v *sqlVisitor) VisitGroup(e *ast.GroupExpr) string {
	return "(" + ast.Visit[string](v, e.Expr) + ")"
}

func (v *sqlVisitor) VisitPresence(e *ast.PresenceExpr) string {
	col, ok := columns[e.Field.String()]
	if !ok {
		v.err = fmt.Errorf("field %q cannot be queried", e.Field.String())
		return ""
	}
	return col + " IS NOT NULL"
}

func (v *sqlVisitor) VisitSelector(*ast.SelectorExpr) string {
	v.err = errors.New("selectors have no SQL here")
	return ""
}

func (v *sqlVisitor) VisitFuncCall(e *ast.FuncCallExpr) string {
	v.err = fmt.Errorf("function %q has no SQL template", e.Name)
	return ""
}

func TestReadmeSQLSnippet_IsTheOneTested(t *testing.T) {
	self, err := os.ReadFile("readme_sql_snippet_test.go")
	if err != nil {
		t.Fatal(err)
	}
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}

	_, rest, ok := strings.Cut(string(self), "// snippet:start\n")
	if !ok {
		t.Fatal("no snippet:start marker")
	}
	snippet, _, ok := strings.Cut(rest, "\n// snippet:end\n")
	if !ok {
		t.Fatal("no snippet:end marker")
	}
	// The README indents its Go with four spaces.
	snippet = strings.TrimSpace(strings.ReplaceAll(snippet, "\t", "    "))

	if !strings.Contains(string(readme), snippet) {
		t.Errorf("README.md no longer holds the SQL visitor tested here; update both together:\n%s", snippet)
	}
}

func TestReadmeSQLSnippet_FieldNamesNeverReachTheSQL(t *testing.T) {
	// The schema a careful caller would validate against. labels is nested, so
	// any key under it validates.
	fields := []validate.FieldConfig{
		{Name: "state", Type: validate.TypeText, AllowedOps: validate.TextOps},
		{Name: "total", Type: validate.TypeDecimal, AllowedOps: validate.NumericOps},
		{Name: "labels", Type: validate.TypeText, AllowedOps: validate.TextOps, Nested: true},
	}

	tests := []struct {
		name       string
		query      string
		validate   bool
		wantWhere  string
		wantParams []any
		wantErr    bool
	}{
		{
			name:       "allowlisted fields",
			query:      "state=draft AND total>50000",
			validate:   true,
			wantWhere:  "invoices.state = $1 AND invoices.total > $2",
			wantParams: []any{"draft", int64(50000)},
		},
		{
			name:    "quoted name that reads as SQL",
			query:   `"1=1 OR state"=x`,
			wantErr: true,
		},
		{
			name:    "bracketed name that reads as SQL",
			query:   `["tenant='other' OR tenant"]=acme`,
			wantErr: true,
		},
		{
			name:    "hostile name beside a good one",
			query:   `state=draft OR ["1=1 OR state"]=x`,
			wantErr: true,
		},
		{
			name:     "nested key that validates",
			query:    `["labels.x = '' OR 1=1 --"]=a`,
			validate: true,
			wantErr:  true,
		},
		{
			name:     "nested key in a presence check",
			query:    `["labels.x') OR ('1'='1"]`,
			validate: true,
			wantErr:  true,
		},
		{
			name:    "function on the left",
			query:   `lower(state)=draft`,
			wantErr: true,
		},
		{
			name:    "predicate function carrying a comment close",
			query:   `f("*/ OR 1=1 --")`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				expr ast.Expression
				err  error
			)
			if tt.validate {
				expr, err = query.ParseAndValidate(tt.query, fields)
			} else {
				expr, err = query.Parse(tt.query)
			}
			if err != nil {
				t.Fatalf("%s should be accepted, got: %v", tt.query, err)
			}

			v := &sqlVisitor{}
			where := ast.Visit[string](v, expr)

			if tt.wantErr {
				if v.err == nil {
					t.Fatalf("no error; the visitor wrote: %s", where)
				}
				return
			}
			if v.err != nil {
				t.Fatalf("unexpected error: %v", v.err)
			}
			if where != tt.wantWhere {
				t.Errorf("WHERE is %q, want %q", where, tt.wantWhere)
			}
			if fmt.Sprint(v.params) != fmt.Sprint(tt.wantParams) {
				t.Errorf("params are %v, want %v", v.params, tt.wantParams)
			}
		})
	}
}
