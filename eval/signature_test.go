package eval

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/heyllave/query/validate"
)

// The declared signature of every built-in. Registering a function without
// listing it here, or listing one that is not registered, fails
// TestBuiltinFunctions_EverySignatureDeclared, so the two tables cannot
// drift apart silently.
var builtinSignatures = map[string]validate.Signature{
	"lower": {Params: []validate.Kind{validate.KindAny}, Result: validate.KindText},
	"upper": {Params: []validate.Kind{validate.KindAny}, Result: validate.KindText},
	"trim":  {Params: []validate.Kind{validate.KindAny}, Result: validate.KindText},
	"len":   {Params: []validate.Kind{validate.KindText | validate.KindList}, Result: validate.KindNumber},
	"contains": {Params: []validate.Kind{validate.KindText | validate.KindList, validate.KindAny},
		Result: validate.KindBool},
	"startsWith": {Params: []validate.Kind{validate.KindAny, validate.KindAny}, Result: validate.KindBool},
	"endsWith":   {Params: []validate.Kind{validate.KindAny, validate.KindAny}, Result: validate.KindBool},

	"abs":   {Params: []validate.Kind{validate.KindNumber}, Result: validate.KindNumber},
	"ceil":  {Params: []validate.Kind{validate.KindNumber}, Result: validate.KindNumber},
	"floor": {Params: []validate.Kind{validate.KindNumber}, Result: validate.KindNumber},
	"round": {Params: []validate.Kind{validate.KindNumber, validate.KindNumber}, Result: validate.KindNumber},
	"sqrt":  {Params: []validate.Kind{validate.KindNumber}, Result: validate.KindNumber},
	"pow":   {Params: []validate.Kind{validate.KindNumber, validate.KindNumber}, Result: validate.KindNumber},
	"min":   {Variadic: validate.KindNumber | validate.KindList, Result: validate.KindNumber},
	"max":   {Variadic: validate.KindNumber | validate.KindList, Result: validate.KindNumber},

	"now":     {Result: validate.KindDate},
	"today":   {Result: validate.KindDate},
	"year":    {Params: []validate.Kind{validate.KindDate}, Result: validate.KindNumber},
	"month":   {Params: []validate.Kind{validate.KindDate}, Result: validate.KindNumber},
	"day":     {Params: []validate.Kind{validate.KindDate}, Result: validate.KindNumber},
	"hour":    {Params: []validate.Kind{validate.KindDate}, Result: validate.KindNumber},
	"minute":  {Params: []validate.Kind{validate.KindDate}, Result: validate.KindNumber},
	"second":  {Params: []validate.Kind{validate.KindDate}, Result: validate.KindNumber},
	"weekday": {Params: []validate.Kind{validate.KindDate}, Result: validate.KindNumber},
	"isBusinessDay": {Params: []validate.Kind{validate.KindDate, validate.KindList},
		Result: validate.KindBool},
	"daysAgo": {Params: []validate.Kind{validate.KindNumber}, Result: validate.KindDate},
	"addDays": {Params: []validate.Kind{validate.KindDate, validate.KindNumber}, Result: validate.KindDate},
	"addBusinessDays": {Params: []validate.Kind{validate.KindDate, validate.KindNumber, validate.KindList},
		Result: validate.KindDate},

	"count": {Params: []validate.Kind{validate.KindAny}, Result: validate.KindNumber},
	"sum":   {Params: []validate.Kind{validate.KindNumber | validate.KindList}, Result: validate.KindNumber},
	"avg":   {Params: []validate.Kind{validate.KindNumber | validate.KindList}, Result: validate.KindNumber},
	"first": {Params: []validate.Kind{validate.KindList}},
	"last":  {Params: []validate.Kind{validate.KindList}},

	"int":    {Params: []validate.Kind{validate.KindAny}, Result: validate.KindNumber},
	"float":  {Params: []validate.Kind{validate.KindAny}, Result: validate.KindNumber},
	"string": {Params: []validate.Kind{validate.KindAny}, Result: validate.KindText},

	"coalesce": {Variadic: validate.KindAny},
	"if": {Params: []validate.Kind{validate.KindBool | validate.KindText,
		validate.KindAny, validate.KindAny}},
}

// TestBuiltinFunctions_EverySignatureDeclared holds the registry and the
// table above to each other: every built-in carries exactly the signature the
// table says, and the table names only registered functions.
func TestBuiltinFunctions_EverySignatureDeclared(t *testing.T) {
	reg := BuiltinFunctions()
	for name, f := range reg {
		want, listed := builtinSignatures[name]
		if !listed {
			t.Errorf("built-in %s is not in the signature table; declare what it takes and gives", name)
			continue
		}
		if f.Signature == nil {
			t.Errorf("built-in %s has no signature", name)
			continue
		}
		got := *f.Signature
		if got.Result != want.Result || got.Variadic != want.Variadic || len(got.Params) != len(want.Params) {
			t.Errorf("built-in %s signature = %+v, want %+v", name, got, want)
			continue
		}
		for i := range got.Params {
			if got.Params[i] != want.Params[i] {
				t.Errorf("built-in %s parameter %d = %v, want %v", name, i, got.Params[i], want.Params[i])
			}
		}
	}
	for name := range builtinSignatures {
		if _, ok := reg.Get(name); !ok {
			t.Errorf("signature table names %s, which is not a registered built-in", name)
		}
	}
}

// agreementFields declares one field of every kind, and agreementRecord holds
// a representative value for each.
var agreementFields = []validate.FieldConfig{
	{Name: "txt", Type: validate.TypeText, AllowedOps: validate.TextOps},
	{Name: "n", Type: validate.TypeInteger, AllowedOps: validate.NumericOps},
	{Name: "dec", Type: validate.TypeDecimal, AllowedOps: validate.NumericOps},
	{Name: "flag", Type: validate.TypeBoolean, AllowedOps: validate.BoolOps},
	{Name: "at", Type: validate.TypeDatetime, AllowedOps: validate.DateOps},
	{Name: "ttl", Type: validate.TypeDuration, AllowedOps: validate.DurationOps},
	{Name: "tags", Type: validate.TypeList},
}

func agreementRecord() map[string]any {
	return map[string]any{
		"txt":  "john",
		"n":    int64(4),
		"dec":  2.5,
		"flag": true,
		"at":   time.Date(2026, 3, 15, 10, 30, 0, 0, time.UTC),
		"ttl":  90 * time.Minute,
		"tags": []any{int64(1), int64(2)},
	}
}

// withoutSignatures is the builtins re-registered with no signatures, which
// is exactly the pre-signature engine.
func withoutSignatures() []Option {
	var fns []Func
	for _, f := range BuiltinFunctions() {
		f.Signature = nil
		fns = append(fns, f)
	}
	return []Option{WithNoBuiltins(), WithFunctions(fns...)}
}

// filler is a literal argument that fits a parameter of kind pk, for the slots
// an agreement case is not probing.
func filler(pk validate.Kind) string {
	for _, one := range []struct {
		k    validate.Kind
		text string
	}{
		{validate.KindNumber, "2"},
		{validate.KindText, `"ab"`},
		{validate.KindBool, "true"},
		{validate.KindDate, "2026-01-01"},
		{validate.KindDuration, "1d"},
		{validate.KindList, "tags"},
	} {
		if pk&one.k != 0 {
			return one.text
		}
	}
	return "2"
}

// coercesMismatches names the builtins that fold a mismatched argument to a
// default instead of resolving to no value: len of a date is the length of
// its text form, abs of text is 0, an if over a number takes the else branch.
// Each returns a value with no meaning — the issue's len(createdAt)>3 row —
// which is why the validator refuses what the evaluator would still answer.
var coercesMismatches = map[string]bool{
	"len": true, "contains": true,
	"abs": true, "ceil": true, "floor": true, "round": true, "sqrt": true, "pow": true,
	"sum": true, "avg": true,
	"isBusinessDay": true, "addBusinessDays": true,
	"if": true,
}

// TestValidatorAgreesWithTheEvaluatorOnFunctionArguments builds, for every
// built-in, a call per parameter per field kind, and checks the validator's
// verdict against evaluation:
//
//   - a call the validator accepts must evaluate to a value of the declared
//     result kind, or to no value;
//   - a call it refuses must be one the pre-signature engine resolves to no
//     value, or one of the coercesMismatches calls that answer with a value
//     that has no meaning.
//
// Unlike the literal-arithmetic agreement test this is one-directional by
// design: the coercing builtins return something for a mismatched argument,
// and refusing that something is the point of the signatures.
func TestValidatorAgreesWithTheEvaluatorOnFunctionArguments(t *testing.T) {
	rec := agreementRecord()
	accepted, refused := 0, 0
	for name, want := range builtinSignatures {
		slots := len(want.Params)
		if want.Variadic != 0 && slots == 0 {
			slots = 1
		}
		paramAt := func(i int) validate.Kind {
			if i < len(want.Params) {
				return want.Params[i]
			}
			return want.Variadic
		}
		base := make([]string, slots)
		for i := range base {
			base[i] = filler(paramAt(i))
		}
		// The base call, every slot filled with a fitting literal, must
		// always validate: a passing case for every built-in.
		q := fmt.Sprintf("%s(%s)", name, strings.Join(base, ", "))
		if _, err := CompileValue(q, agreementFields, WithMaxLength(0)); err != nil {
			t.Errorf("%s does not validate: %v", q, err)
		}
		for i := 0; i < slots; i++ {
			for _, f := range agreementFields {
				args := append([]string(nil), base...)
				args[i] = f.Name
				call := fmt.Sprintf("%s(%s)", name, strings.Join(args, ", "))
				if checkAgreement(t, call, name, want.Result, rec) {
					accepted++
				} else {
					refused++
				}
			}
		}
	}
	if accepted < 60 || refused < 40 {
		t.Errorf("checked %d accepted and %d refused calls; the sweep lost its coverage", accepted, refused)
	}
}

// checkAgreement compiles one call with and without signatures and holds the
// verdicts to each other; it reports whether the call was accepted.
func checkAgreement(t *testing.T, call, name string, result validate.Kind, rec map[string]any) bool {
	t.Helper()
	prog, err := CompileValue(call, agreementFields, WithMaxLength(0))
	if err == nil {
		got, evalErr := prog.Eval(rec)
		switch {
		case errors.Is(evalErr, ErrNoValue): // no value is always sound
		case evalErr != nil:
			t.Errorf("%s: eval failed with %v", call, evalErr)
		case result != 0 && kindOfResult(got)&result == 0:
			t.Errorf("%s evaluated to %v (%T), not the declared %s", call, got, got, result)
		}
		return true
	}
	var vel validate.ErrorList
	if !errors.As(err, &vel) {
		t.Errorf("%s: refused with a non-validation error: %v", call, err)
		return false
	}
	// The refusal must be justified: without signatures the call resolves to
	// no value, or it is a documented coercion that answers meaninglessly.
	prog, err = CompileValue(call, agreementFields, append(withoutSignatures(), WithMaxLength(0))...)
	if err != nil {
		t.Errorf("%s: refused even without signatures: %v", call, err)
		return false
	}
	if _, evalErr := prog.Eval(rec); evalErr == nil && !coercesMismatches[name] {
		t.Errorf("%s: refused, but the evaluator resolves it to a value and %s() is not a known coercion",
			call, name)
	}
	return false
}

// kindOfResult is the kind of an evaluated value, for holding a result to its
// declared kind. A nil result never reaches this.
func kindOfResult(v any) validate.Kind {
	switch v.(type) {
	case int64, float64:
		return validate.KindNumber
	case string:
		return validate.KindText
	case bool:
		return validate.KindBool
	case time.Time:
		return validate.KindDate
	case time.Duration:
		return validate.KindDuration
	case []any:
		return validate.KindList
	default:
		return 0
	}
}

// TestSignatures_RefuseTheIssueExamples pins the seven queries from the issue
// that validated and silently went wrong. Each is refused now, and each still
// compiles under a registry without signatures, where it answers exactly as
// the issue observed: never matching, or matching on a meaningless value.
func TestSignatures_RefuseTheIssueExamples(t *testing.T) {
	fields := []validate.FieldConfig{
		{Name: "createdAt", Type: validate.TypeDatetime, AllowedOps: validate.DateOps},
		{Name: "name", Type: validate.TypeText, AllowedOps: validate.TextOps},
		{Name: "n", Type: validate.TypeInteger, AllowedOps: validate.NumericOps},
	}
	rec := map[string]any{
		"createdAt": time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
		"name":      "john",
		"n":         int64(4),
	}
	cases := []struct {
		query string
		// wantWithout is what the pre-signature engine answers: false for the
		// comparisons that never match, true for len(createdAt)>3, which
		// matches on a value with no meaning.
		wantWithout bool
	}{
		{"createdAt=month(12)", false},
		{"month(name)=12", false},
		{"createdAt>addDays(name, 1)", false},
		{"createdAt>addDays(createdAt, 7d)", false},
		{"createdAt=len(name)", false},
		{"n=upper(name)", false},
		{"len(createdAt)>3", true},
	}
	for _, tt := range cases {
		t.Run(tt.query, func(t *testing.T) {
			_, err := Compile(tt.query, fields)
			var vel validate.ErrorList
			if !errors.As(err, &vel) {
				t.Fatalf("Compile(%q) = %v, want a validation refusal", tt.query, err)
			}
			prog, err := Compile(tt.query, fields, withoutSignatures()...)
			if err != nil {
				t.Fatalf("without signatures, Compile(%q) must keep compiling: %v", tt.query, err)
			}
			if got := prog.Match(rec); got != tt.wantWithout {
				t.Errorf("without signatures, Match(%q) = %v, want %v", tt.query, got, tt.wantWithout)
			}
		})
	}
}

// TestSignatures_SwapHintNamesTheIntent pins the issue's hint: the error for
// createdAt=month(12) says what was most likely meant.
func TestSignatures_SwapHintNamesTheIntent(t *testing.T) {
	fields := []validate.FieldConfig{
		{Name: "createdAt", Type: validate.TypeDatetime, AllowedOps: validate.DateOps},
	}
	_, err := Compile("createdAt=month(12)", fields)
	if err == nil || !strings.Contains(err.Error(), "month(createdAt)=12") {
		t.Errorf("Compile error = %v, want a hint naming month(createdAt)=12", err)
	}
}

// TestHostFunctions_NilSignatureKeepsTodayBehavior holds the compatibility
// promise: a registered function without a signature is checked for arity and
// nothing else, exactly as before signatures existed.
func TestHostFunctions_NilSignatureKeepsTodayBehavior(t *testing.T) {
	fields := agreementFields
	rec := agreementRecord()
	host := Func{
		Name:  "wordCount",
		Arity: Exactly(1),
		Call: func(args ...any) (any, error) {
			if args[0] == nil {
				return nil, nil
			}
			return int64(len(strings.Fields(fmt.Sprint(args[0])))), nil
		},
	}

	t.Run("any argument kind compiles", func(t *testing.T) {
		for _, q := range []string{"wordCount(txt)>0", "wordCount(at)>0", "wordCount(2)>0"} {
			prog, err := Compile(q, fields, WithFunctions(host))
			if err != nil {
				t.Fatalf("Compile(%q): %v", q, err)
			}
			if !prog.Match(rec) {
				t.Errorf("Match(%q) = false, want true", q)
			}
		}
		// A list argument too: as a value expression, since the list field's
		// own operators (presence alone) govern a boolean comparison through
		// the function, which is operator policing rather than signatures.
		prog, err := CompileValue("wordCount(tags)", fields, WithFunctions(host))
		if err != nil {
			t.Fatalf("CompileValue(wordCount(tags)): %v", err)
		}
		if got, err := prog.Eval(rec); err != nil || got != int64(2) {
			t.Errorf("wordCount(tags) = %v, %v; want 2 words of the list's text form", got, err)
		}
	})

	t.Run("any comparison kind compiles", func(t *testing.T) {
		// The result is undeclared, so comparing it with any field stays a
		// match-time question.
		for _, q := range []string{"n=wordCount(txt)", "at>wordCount(txt)", "txt=wordCount(txt)"} {
			if _, err := Compile(q, fields, WithFunctions(host)); err != nil {
				t.Errorf("Compile(%q): %v", q, err)
			}
		}
	})

	t.Run("a declared signature opts in to checking", func(t *testing.T) {
		strict := host
		strict.Signature = &validate.Signature{
			Params: []validate.Kind{validate.KindText},
			Result: validate.KindNumber,
		}
		if _, err := Compile("wordCount(at)>0", fields, WithFunctions(strict)); err == nil {
			t.Error("a host signature declared text; a date argument must be refused")
		}
		if _, err := Compile("txt=wordCount(txt)", fields, WithFunctions(strict)); err == nil {
			t.Error("a host signature declared a number result; a text field comparison must be refused")
		}
	})
}
