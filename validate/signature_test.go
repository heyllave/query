package validate

import (
	"errors"
	"strings"
	"testing"

	"github.com/heyllave/query/ast"
	"github.com/heyllave/query/parser"
)

// sigFields is a schema with one field of every kind, plus a list with
// declared elements for the selector cases.
var sigFields = []FieldConfig{
	{Name: "name", Type: TypeText, AllowedOps: TextOps},
	{Name: "n", Type: TypeInteger, AllowedOps: NumericOps},
	{Name: "price", Type: TypeDecimal, AllowedOps: NumericOps},
	{Name: "paid", Type: TypeBoolean, AllowedOps: BoolOps},
	{Name: "createdAt", Type: TypeDatetime, AllowedOps: DateOps},
	{Name: "ttl", Type: TypeDuration, AllowedOps: DurationOps},
	// The list's operators govern reads through a function (min(orders)>0),
	// not the list itself, which is asked about with a selector.
	{Name: "orders", Type: TypeList, AllowedOps: NumericOps, Elements: []FieldConfig{
		{Name: "status", Type: TypeText, AllowedOps: TextOps},
		{Name: "placedAt", Type: TypeDatetime, AllowedOps: DateOps},
	}},
}

// sigTable declares a few functions in the shape the built-ins use, so these
// tests need no evaluator.
var sigTable = map[string]Signature{
	"month":   {Params: []Kind{KindDate}, Result: KindNumber},
	"len":     {Params: []Kind{KindText | KindList}, Result: KindNumber},
	"lower":   {Params: []Kind{KindAny}, Result: KindText},
	"now":     {Result: KindDate},
	"addDays": {Params: []Kind{KindDate, KindNumber}, Result: KindDate},
	"min":     {Variadic: KindNumber | KindList, Result: KindNumber},
	"mystery": {}, // declared with nothing said: checks nothing
}

func sigValidator(t *testing.T) *Validator {
	t.Helper()
	return New(sigFields, WithFunctionSignatures(sigTable))
}

func sigParse(t *testing.T, q string) error {
	t.Helper()
	expr, err := parser.Parse(q, 0)
	if err != nil {
		t.Fatalf("parse %q: %v", q, err)
	}
	return sigValidator(t).Validate(expr)
}

func TestWithFunctionSignatures_ChecksCalls(t *testing.T) {
	cases := []struct {
		name  string
		query string
		// wantErr is a substring of the expected message; empty means the
		// query must validate.
		wantErr string
	}{
		// Arguments: literals, fields, nested calls and field references.
		{"number literal where a date belongs", `month(12)=1`,
			`argument "12" (integer) does not fit month(), which takes a date`},
		{"text field where a date belongs", `month(name)=1`,
			`field "name" (type text) does not fit month()`},
		{"date field fits", `month(createdAt)=1`, ""},
		{"quoted date literal fits a date parameter", `month("2026-01-01")=1`, ""},
		{"duration literal where a number belongs", `addDays(createdAt, 7d)>now()`,
			`argument "7d" (duration) does not fit addDays(), which takes a number`},
		{"nested call result where a date belongs", `month(len(name))=1`,
			`len() gives a number, which does not fit month(), which takes a date`},
		{"nested call result that fits", `addDays(now(), len(name))>now()`, ""},
		{"field reference argument that fits", `min([n], [price])>0`, ""},
		{"field reference argument that does not fit", `min([name], 2)>0`,
			`field "name" (type text) does not fit min(), which takes a number or a list`},
		{"list field fits a variadic list slot", `min(orders)>0`, ""},
		{"arithmetic argument that fits", `month(now()-7d)=1`, ""},
		{"arithmetic argument of the wrong kind", `month(1+2)=1`,
			`argument of month() is arithmetic (1+2), which gives a number and does not fit a date it takes`},
		{"arithmetic argument with no result", `len(1/0)=1`,
			`argument of len() is arithmetic (1/0) that has no result`},
		{"boolean literal where text or a list belongs", `len(true)=1`,
			`argument "true" (boolean) does not fit len(), which takes text or a list`},

		// A function as the compared value.
		{"number result against a date field", `createdAt=month(12)`,
			`value is month(), which gives a number and does not fit field "createdAt" (type datetime)`},
		{"date result against a date field", `createdAt>now()`, ""},
		{"number result against a number field", `n=len(name)`, ""},
		{"number result against a date range end", `createdAt:2026-01-01..len(name)`,
			`range end value is len(), which gives a number and does not fit field "createdAt" (type datetime)`},
		{"text result against a number field", `n=lower(name)`,
			`value is lower(), which gives text and does not fit field "n" (type integer)`},
		{"undeclared result is left to the evaluator", `n=mystery(name)`, ""},
		{"unknown function is left alone", `n=notDeclared(2)`, ""},

		// A function result inside arithmetic.
		{"function result feeds arithmetic", `n=len(name)+1`, ""},
		{"date minus date through a call", `ttl=now()-now()`, ""},
		{"arithmetic over a call of the wrong kind", `createdAt>len(name)-3`,
			`which gives a number and does not fit field "createdAt" (type datetime)`},
		{"text result has no arithmetic", `n=lower(name)+1`,
			`arithmetic (lower(name)+1) that has no result`},

		// A function on the field side of the comparison.
		{"literal fits the declared result", `len(name)>3`, ""},
		{"text literal against a number result", `len(name)=abc`,
			`value "abc" (string) does not fit len(), which gives a number`},
		{"number literal coerces to a text result", `lower(n)=42`, ""},
		{"pattern is matched on the string form", `len(name)=4*`, ""},
		{"arithmetic against the result kind", `len(name)>now()-7d`,
			`value is arithmetic (now()-7d), which gives a date and does not fit len(), which gives a number`},
		{"call against the result kind", `len(name)=now()`,
			`value is now(), which gives a date and does not fit len(), which gives a number`},
		{"field reference against the result kind", `len(name)>[createdAt]`,
			`value reads field "createdAt" (type datetime), which does not fit len(), which gives a number`},
		{"field reference that fits the result", `len(name)>[n]`, ""},

		// Inside a selector, the signatures still apply to element fields.
		{"selector condition checks arguments", `orders@(month(status)=1)`,
			`field "status" (type text) does not fit month()`},
		{"selector condition accepts a fitting argument", `orders@(month(placedAt)=1)`, ""},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			err := sigParse(t, tt.query)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate(%q) = %v, want it to pass", tt.query, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate(%q) passed, want an error naming %q", tt.query, tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Validate(%q) = %v, want it to name %q", tt.query, err, tt.wantErr)
			}
			var list ErrorList
			if !errors.As(err, &list) {
				t.Fatalf("Validate(%q) = %T, want an ErrorList", tt.query, err)
			}
			for _, e := range list {
				if e.Kind != ErrTypeMismatch {
					t.Errorf("Validate(%q) error kind = %v (%s), want ErrTypeMismatch", tt.query, e.Kind, e.Message)
				}
			}
		})
	}
}

// TestWithFunctionSignatures_ErrorsCarryPositions holds every signature error
// to the position of the call or comparison it is about.
func TestWithFunctionSignatures_ErrorsCarryPositions(t *testing.T) {
	expr, err := parser.Parse(`name=x AND month(12)=1`, 0)
	if err != nil {
		t.Fatal(err)
	}
	verr := sigValidator(t).Validate(expr)
	var list ErrorList
	if !errors.As(verr, &list) || len(list) == 0 {
		t.Fatalf("Validate = %v, want errors", verr)
	}
	for _, e := range list {
		if e.Position.Offset != len("name=x AND ") {
			t.Errorf("error %q at offset %d, want %d", e.Message, e.Position.Offset, len("name=x AND "))
		}
	}
}

func TestWithFunctionSignatures_SwapHint(t *testing.T) {
	expr, err := parser.Parse(`createdAt>month(12)`, 0)
	if err != nil {
		t.Fatal(err)
	}
	verr := sigValidator(t).Validate(expr)
	var list ErrorList
	if !errors.As(verr, &list) || len(list) == 0 {
		t.Fatalf("Validate = %v, want errors", verr)
	}
	found := false
	for _, e := range list {
		if strings.Contains(e.Hint, "did you mean month(createdAt)>12?") {
			found = true
		}
	}
	if !found {
		t.Errorf("no error hints the swap; got %v", verr)
	}
}

// TestWithFunctionSignatures_HintNamesFittingFields pins the argument hint:
// it lists the declared fields the parameter takes.
func TestWithFunctionSignatures_HintNamesFittingFields(t *testing.T) {
	expr, err := parser.Parse(`month(name)=1`, 0)
	if err != nil {
		t.Fatal(err)
	}
	verr := sigValidator(t).Validate(expr)
	if verr == nil || !strings.Contains(verr.Error(), "a field that fits: createdAt") {
		t.Errorf("Validate = %v, want a hint naming createdAt", verr)
	}
}

// TestWithFunctionSignatures_CopiesTheMap keeps a validator safe from later
// changes to the map it was configured with.
func TestWithFunctionSignatures_CopiesTheMap(t *testing.T) {
	sigs := map[string]Signature{"month": {Params: []Kind{KindDate}, Result: KindNumber}}
	v := New(sigFields, WithFunctionSignatures(sigs))
	delete(sigs, "month")
	expr, err := parser.Parse(`month(12)=1`, 0)
	if err != nil {
		t.Fatal(err)
	}
	if v.Validate(expr) == nil {
		t.Error("deleting from the caller's map must not unregister the signature")
	}
}

func TestKind_StringAndDescribe(t *testing.T) {
	cases := []struct {
		k        Kind
		str      string
		describe string
	}{
		{0, "unknown", "any value"},
		{KindAny, "any", "any value"},
		{KindNumber, "number", "a number"},
		{KindText, "text", "text"},
		{KindBool, "boolean", "a boolean"},
		{KindDate, "date", "a date"},
		{KindDuration, "duration", "a duration"},
		{KindList, "list", "a list"},
		{KindText | KindList, "text or list", "text or a list"},
		{KindNumber | KindList, "number or list", "a number or a list"},
	}
	for _, tt := range cases {
		if got := tt.k.String(); got != tt.str {
			t.Errorf("Kind(%d).String() = %q, want %q", tt.k, got, tt.str)
		}
		if got := tt.k.describe(); got != tt.describe {
			t.Errorf("Kind(%d).describe() = %q, want %q", tt.k, got, tt.describe)
		}
	}
}

func TestKind_Accepts(t *testing.T) {
	cases := []struct {
		slot, arg Kind
		want      bool
	}{
		{0, KindNumber, true},          // an unsaid slot checks nothing
		{KindNumber, 0, true},          // an unknown argument proves nothing
		{KindNumber, KindNumber, true}, // exact
		{KindNumber, KindText, false},  // mismatch
		{KindText | KindList, KindList, true},
		{KindText | KindList, KindDate, false},
		{KindAny, KindDuration, true},
		{KindText, KindText | KindDate, true}, // a quoted date fits a text slot
	}
	for _, tt := range cases {
		if got := tt.slot.accepts(tt.arg); got != tt.want {
			t.Errorf("Kind(%v).accepts(%v) = %v, want %v", tt.slot, tt.arg, got, tt.want)
		}
	}
}

// TestKindOf_FunctionResults pins how a declared result feeds the arithmetic
// kinds: a date-giving call is a date operand, and a text-giving call has no
// arithmetic at all.
func TestKindOf_FunctionResults(t *testing.T) {
	v := sigValidator(t)
	cases := []struct {
		expr string
		want kind
	}{
		{"n=now()-7d", kindDate},
		{"n=now()-now()", kindDuration},
		{"n=len(name)+1", kindNumber},
		{"n=lower(name)+1", kindUndefined},
		{"n=mystery(name)+1", kindUnknown},
		{"n=len(name)/0", kindUndefined},
	}
	for _, tt := range cases {
		if got := v.kindOf(qualifierValue(t, tt.expr)); got != tt.want {
			t.Errorf("kindOf(%s) = %d, want %d", tt.expr, got, tt.want)
		}
	}
}

// qualifierValue parses a qualifier and returns its compared value.
func qualifierValue(t *testing.T, q string) *ast.Value {
	t.Helper()
	expr, err := parser.Parse(q, 0)
	if err != nil {
		t.Fatalf("parse %q: %v", q, err)
	}
	qual, ok := expr.(*ast.QualifierExpr)
	if !ok {
		t.Fatalf("parse %q: %T is not a qualifier", q, expr)
	}
	return &qual.Value
}
