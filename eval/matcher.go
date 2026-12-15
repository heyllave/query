package eval

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"time"

	"github.com/heyllave/query/ast"
	"github.com/heyllave/query/parser"
	"github.com/heyllave/query/token"
)

// matcher is a compiled function that evaluates a query against a data accessor.
type matcher func(get func(field string) (any, bool)) bool

// compileMatcher walks the AST and produces a closure tree for fast evaluation.
//
// days says which fields the schema declares hold a calendar day, in the
// scope this expression is read in; see [dayFields]. It travels with the
// registry because, like the registry, a comparison deep in the tree needs it
// and nothing on the way does.
func compileMatcher(expr ast.Expression, funcs FuncRegistry, days *dayFields) matcher {
	switch e := expr.(type) {
	case *ast.BinaryExpr:
		left := compileMatcher(e.Left, funcs, days)
		right := compileMatcher(e.Right, funcs, days)
		if e.Op == token.And {
			return func(get func(string) (any, bool)) bool {
				return left(get) && right(get)
			}
		}
		return func(get func(string) (any, bool)) bool {
			return left(get) || right(get)
		}

	case *ast.UnaryExpr:
		inner := compileMatcher(e.Expr, funcs, days)
		return func(get func(string) (any, bool)) bool {
			return !inner(get)
		}

	case *ast.GroupExpr:
		return compileMatcher(e.Expr, funcs, days)

	case *ast.QualifierExpr:
		return compileQualifier(e, funcs, days)

	case *ast.PresenceExpr:
		// Presence means the field exists and is non-empty: nil, an empty
		// string, and an empty list or map all count as absent.
		field := e.Field.String()
		return func(get func(string) (any, bool)) bool {
			v, ok := get(field)
			return ok && !isEmpty(v)
		}

	case *ast.FuncCallExpr:
		return compileFuncCallBool(e, funcs)

	case *ast.SelectorExpr:
		return compileSelector(e, funcs, days)

	default:
		return func(func(string) (any, bool)) bool { return false }
	}
}

func compileQualifier(e *ast.QualifierExpr, funcs FuncRegistry, days *dayFields) matcher {
	field := e.Field.String()

	// If there's a field transform function (e.g., lower(name)=john*),
	// resolve the field value through the function first.
	var fieldResolver func(get func(string) (any, bool)) (any, bool)
	if e.HasFieldFunc() {
		call := compileCall(e.FieldFunc, funcs)
		fieldResolver = func(get func(string) (any, bool)) (any, bool) {
			result, err := call(get)
			if err != nil || result == nil {
				return nil, false
			}
			return result, true
		}
	} else {
		fieldResolver = func(get func(string) (any, bool)) (any, bool) {
			return get(field)
		}
	}

	// Whether what the left side yields names a calendar day. The schema
	// answers for a plain field; it does not answer for `lower(due)` or
	// `addDays(due, 1)`, where the value is whatever the function returned and
	// the declared type no longer describes it.
	fieldIsDay := !e.HasFieldFunc() && days.has(field)

	// Resolve the RHS value at match time. Static literals close over their
	// own pointer; functions in value position (e.g. created_at>=now()) are
	// evaluated against the function registry each call.
	valueResolver := compileValueResolver(&e.Value, funcs)
	endResolver := compileValueResolver(e.EndValue, funcs)

	// Range: field BETWEEN start AND end
	if e.IsRange() {
		return compileRangeWithResolver(fieldResolver, valueResolver, endResolver, fieldIsDay)
	}

	// Wildcard: pattern matching; `field!=pat*` is its negation on a present
	// field (a missing field is false either way, as for every comparison).
	if e.IsWildcard() {
		return compileWildcardWithResolver(fieldResolver, e.Value.Str, e.Operator == token.Neq)
	}

	// Standard comparison
	return compileComparisonWithResolver(fieldResolver, e.Operator, valueResolver, fieldIsDay)
}

// valueResolver produces a *ast.Value at match time. For static literals it
// returns the same pointer every call; for ValueFunc it evaluates the function
// against the registry and synthesizes a transient Value carrying the result.
type valueResolver func(get func(string) (any, bool)) *ast.Value

// namesWholeDay reports whether a date this expression gives names the whole
// day it falls in rather than the instant, so that `createdAt = today()` means
// what `createdAt = 2026-09-28` means on the day it is written.
//
// It reads the expression, not the value: a function says what it gives with
// [Func.Day], and nothing has to travel back out of a call to a host. A
// function that says nothing gives an instant, so an unknown one, or one from
// a host written before this existed, reads exactly as it used to.
//
// Arithmetic never gives a day. A duration is a fixed span, so subtracting
// `1d` from a day is not the day before it: across a daylight-saving change
// `today()-1d` is an hour either side of midnight and lands on the wrong
// calendar day entirely. `addDays(today(), -1)` is the day before, and it
// counts in days rather than hours.
func namesWholeDay(v *ast.Value, funcs FuncRegistry) bool {
	if v == nil {
		return false
	}
	switch v.Type {
	case ast.ValueDate:
		return v.DayOnly
	case ast.ValueString:
		// A day in quotes is still a day. The parser types "2026-09-28" as
		// text and the functions that take a date parse it at match time, so
		// without this `addDays("2026-09-28", 1)` and `addDays(2026-09-28, 1)`
		// — the same date, spelled two ways — answer differently.
		return parser.IsDayLiteral(v.Str)
	case ast.ValueFunc:
		return callNamesWholeDay(v.Func, funcs)
	default:
		return false
	}
}

// callNamesWholeDay reports whether what a call gives is a whole day, by what
// the function says of itself in [Func.Day].
func callNamesWholeDay(fc *ast.FuncCallExpr, funcs FuncRegistry) bool {
	if fc == nil {
		return false
	}
	fn, ok := funcs.Get(fc.Name)
	if !ok {
		return false
	}
	switch fn.Day {
	case DayWhole:
		return true
	case DayOfFirstArg:
		if len(fc.Args) == 0 {
			return false
		}
		return argNamesWholeDay(fc.Args[0], funcs)
	case DayInstant, DayUnspecified:
		return false
	}
	return false
}

// argNamesWholeDay reports whether an argument is a whole day. A nested call
// arrives as [ast.FuncArg.Call] rather than a value, so `addDays(today(), 1)`
// has to be followed through that branch to see the day it is shifting. A
// field reference is not a day: what a record holds is an instant, and
// nothing in the query says otherwise.
func argNamesWholeDay(arg ast.FuncArg, funcs FuncRegistry) bool {
	switch {
	case arg.Call != nil:
		return callNamesWholeDay(arg.Call, funcs)
	case arg.Value != nil:
		return namesWholeDay(arg.Value, funcs)
	default:
		return false
	}
}

// startOfDay is the first instant of t's own calendar day, in t's own
// location.
//
// Midnight is not a safe way to ask for it, and it fails in both directions.
// A day can have no 00:00 at all — Chile, Cuba, Paraguay, Lebanon and Iran
// move the clock forward at midnight, and [time.Date] answers a request for
// one that never happened with an instant in the *previous* day. A day can
// also have two: where the clock falls back to midnight, as Amman did on
// 2021-10-29, the first hour runs twice and [time.Date] may answer with
// either, which put the day's own first hour in the day before it.
//
// So the question asked here is not "what is midnight" but "where does this
// date begin": the first instant whose calendar date is this one.
func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	loc := t.Location()
	onDay := func(x time.Time) bool {
		xy, xm, xd := x.Date()
		return xy == y && xm == m && xd == d
	}

	// The ordinary day, and the common case: midnight exists, and the
	// instant before it belongs to the day before.
	if s := time.Date(y, m, d, 0, 0, 0, 0, loc); onDay(s) && !onDay(s.Add(-time.Nanosecond)) {
		return s
	}

	// Otherwise the day has no midnight or has two. The instants that fall
	// on a date are contiguous, so the boundary can be found between a time
	// that certainly belongs to the day and one that certainly precedes it.
	// Noon is the former; a day is never 26 hours longer than noon, so noon
	// less 26 hours is the latter.
	//
	// The search costs about 1.9µs against 69ns for the branch above, and
	// this is a comparison path, so it matters that it runs on the day a
	// zone moves its clock and not otherwise.
	hi := time.Date(y, m, d, 12, 0, 0, 0, loc)
	lo := hi.Add(-26 * time.Hour)
	for {
		mid := lo.Add(hi.Sub(lo) / 2)
		if mid.Equal(lo) || mid.Equal(hi) {
			return hi
		}
		if onDay(mid) {
			hi = mid
		} else {
			lo = mid
		}
	}
}

// endOfDay is the first instant of the day after t's, which is where a day
// stops. It is not start + 24h: a day that gains or loses an hour is 23 or 25
// hours long, and a day comparison has to cover exactly it.
//
// The next day is reached by its date rather than by adding to the start,
// because adding a day to a midnight can land on an hour that does not exist
// and normalise back into the day it came from.
func endOfDay(t time.Time) time.Time {
	y, m, d := startOfDay(t).Date()
	return startOfDay(time.Date(y, m, d+1, 12, 0, 0, 0, t.Location()))
}

// markDay marks a resolved date as naming the whole day it falls in.
//
// It marks and does not move. The same resolver feeds the value domain and
// function arguments, where the value is the answer rather than one side of
// a comparison: moving it there would make `hour(d())` report the hour of
// the day's start instead of the hour it was given, and leave Raw describing
// an instant the Date no longer held. Where the day actually matters —
// building the window — [compareDate] snaps for itself.
//
// Anything that is not a date is left alone: a function declared to give a day
// that gives a number instead is wrong about itself, and the number is still
// just a number.
//
// It writes in place, which is safe because the only caller is the call branch
// of [compileValueResolver], which hands it a value just built by
// [valueFromAny] that nothing else holds. The branch that returns the static
// literal pointer never reaches here.
func markDay(v *ast.Value, day bool) *ast.Value {
	if day && v != nil && v.Type == ast.ValueDate {
		v.DayOnly = true
	}
	return v
}

func compileValueResolver(v *ast.Value, funcs FuncRegistry) valueResolver {
	if v == nil {
		return nil
	}
	switch v.Type {
	case ast.ValueFunc:
		if v.Func == nil {
			return func(func(string) (any, bool)) *ast.Value { return nil }
		}
		call := compileCall(v.Func, funcs)
		day := namesWholeDay(v, funcs)
		return func(get func(string) (any, bool)) *ast.Value {
			result, err := call(get)
			if err != nil {
				return nil
			}
			return markDay(valueFromAny(result), day)
		}
	case ast.ValueArith:
		if v.Arith == nil {
			return func(func(string) (any, bool)) *ast.Value { return nil }
		}
		left := compileValueResolver(v.Arith.Left, funcs)
		right := compileValueResolver(v.Arith.Right, funcs)
		op := v.Arith.Op
		return func(get func(string) (any, bool)) *ast.Value {
			l := left(get)
			r := right(get)
			if l == nil || r == nil {
				return nil
			}
			return applyArith(l, r, op)
		}
	case ast.ValueFieldRef:
		// Resolve the referenced field from the record at match time. A missing
		// or nil field yields a nil value, which folds the comparison to false
		// (predicate) or ErrNoValue (value domain), like any unresolved operand.
		field := v.Field.String()
		return func(get func(string) (any, bool)) *ast.Value {
			raw, ok := get(field)
			if !ok {
				return nil
			}
			return valueFromAny(raw)
		}
	default:
		// Capture the pointer — for static literals nothing depends on `get`.
		return func(func(string) (any, bool)) *ast.Value { return v }
	}
}

// applyArith evaluates `left op right` and returns a transient Value carrying
// the result. Type promotion mirrors Go's: int op int → int (except `/` which
// always produces float), int op float → float, time op duration → time,
// duration op int|float → duration. Anything else returns nil so the
// comparison falls back to the default-false missing-operand path.
func applyArith(left, right *ast.Value, op ast.ArithOp) *ast.Value {
	// time ± duration → time. Other ops on (date, duration) are undefined
	// and fall through to the final `return nil` below.
	if left.Type == ast.ValueDate && right.Type == ast.ValueDuration {
		switch op {
		case ast.ArithAdd:
			return valueFromAny(left.Date.Add(right.Duration))
		case ast.ArithSub:
			return valueFromAny(left.Date.Add(-right.Duration))
		default:
		}
	}
	// time - time → duration
	if left.Type == ast.ValueDate && right.Type == ast.ValueDate && op == ast.ArithSub {
		return valueFromAny(left.Date.Sub(right.Date))
	}
	// duration ± duration → duration. Multiplicative ops on two durations are
	// undefined and fall through.
	if left.Type == ast.ValueDuration && right.Type == ast.ValueDuration {
		switch op {
		case ast.ArithAdd:
			return valueFromAny(left.Duration + right.Duration)
		case ast.ArithSub:
			return valueFromAny(left.Duration - right.Duration)
		default:
		}
	}
	// duration * number → duration; duration / number → duration. Additive ops
	// between a duration and a unitless number are undefined and fall through.
	if left.Type == ast.ValueDuration && isNumericValue(right) {
		rf := numericFloat(right)
		switch op {
		case ast.ArithMul:
			return valueFromAny(time.Duration(float64(left.Duration) * rf))
		case ast.ArithDiv:
			if rf == 0 {
				return nil
			}
			return valueFromAny(time.Duration(float64(left.Duration) / rf))
		default:
		}
	}
	if isNumericValue(left) && right.Type == ast.ValueDuration && op == ast.ArithMul {
		lf := numericFloat(left)
		return valueFromAny(time.Duration(lf * float64(right.Duration)))
	}
	// pure numeric arithmetic
	if isNumericValue(left) && isNumericValue(right) {
		// Stay in int if both sides are integers and the op preserves it.
		// ArithDiv is excluded by the guard above (int/int always promotes to
		// float, matching Go's float division semantics for queries).
		if left.Type == ast.ValueInteger && right.Type == ast.ValueInteger && op != ast.ArithDiv {
			a, b := left.Int, right.Int
			switch op {
			case ast.ArithAdd:
				if r, ok := addInt64(a, b); ok {
					return valueFromAny(r)
				}
				return valueFromAny(float64(a) + float64(b)) // overflow promotes to float
			case ast.ArithSub:
				if r, ok := addInt64(a, -b); ok && b != math.MinInt64 {
					return valueFromAny(r)
				}
				return valueFromAny(float64(a) - float64(b))
			case ast.ArithMul:
				if r, ok := mulInt64(a, b); ok {
					return valueFromAny(r)
				}
				return valueFromAny(float64(a) * float64(b))
			case ast.ArithMod:
				if b == 0 {
					return nil
				}
				return valueFromAny(a % b)
			case ast.ArithDiv:
				// unreachable — guarded above
			}
		}
		a := numericFloat(left)
		b := numericFloat(right)
		switch op {
		case ast.ArithAdd:
			return valueFromAny(a + b)
		case ast.ArithSub:
			return valueFromAny(a - b)
		case ast.ArithMul:
			return valueFromAny(a * b)
		case ast.ArithDiv:
			if b == 0 {
				return nil
			}
			return valueFromAny(a / b)
		case ast.ArithMod:
			if b == 0 {
				return nil
			}
			// Modulo on floats — use math.Mod semantics via int conversion to
			// keep the closure-eval deps to zero. For real-world fractional
			// modulo, fall through to nil.
			if a == float64(int64(a)) && b == float64(int64(b)) {
				return valueFromAny(int64(a) % int64(b))
			}
			return nil
		}
	}
	return nil
}

func isNumericValue(v *ast.Value) bool {
	return v != nil && (v.Type == ast.ValueInteger || v.Type == ast.ValueFloat)
}

// addInt64 adds with overflow detection; ok is false when the sum wraps.
func addInt64(a, b int64) (int64, bool) {
	r := a + b
	// Overflow iff both operands share a sign that the result does not.
	if (a >= 0) == (b >= 0) && (r >= 0) != (a >= 0) {
		return 0, false
	}
	return r, true
}

// mulInt64 multiplies with overflow detection; ok is false when the product
// wraps.
func mulInt64(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, true
	}
	r := a * b
	if r/b != a || (a == -1 && b == math.MinInt64) || (b == -1 && a == math.MinInt64) {
		return 0, false
	}
	return r, true
}

func numericFloat(v *ast.Value) float64 {
	if v.Type == ast.ValueInteger {
		return float64(v.Int)
	}
	return v.Float
}

// valueFromAny coerces a Go value (typically the return of a registered
// function) into an *ast.Value suitable for comparison. The mapping mirrors
// the literal types the lexer can produce. Unknown shapes fall back to
// stringification.
func valueFromAny(v any) *ast.Value {
	switch x := v.(type) {
	case string:
		return &ast.Value{Type: ast.ValueString, Raw: x, Str: x}
	case bool:
		return &ast.Value{Type: ast.ValueBoolean, Raw: fmt.Sprint(x), Bool: x}
	case time.Time:
		return &ast.Value{Type: ast.ValueDate, Raw: x.Format(time.RFC3339), Date: x}
	case time.Duration:
		return &ast.Value{Type: ast.ValueDuration, Raw: x.String(), Duration: x}
	case []any:
		return &ast.Value{Type: ast.ValueList, Raw: sprint(x), List: x}
	case nil:
		return nil
	default:
		if i, f, isInt, ok := numberOf(x); ok {
			if isInt {
				return &ast.Value{Type: ast.ValueInteger, Raw: fmt.Sprint(i), Int: i}
			}
			if math.IsNaN(f) || math.IsInf(f, 0) {
				// A computed result that is not a finite number has no place in a
				// comparison and cannot be marshalled; resolve to no value, the
				// same contract division by zero and sqrt of a negative follow.
				// Every arithmetic and function result funnels through here, so
				// this is the one guard that keeps NaN and ±Inf out of a result.
				return nil
			}
			return &ast.Value{Type: ast.ValueFloat, Raw: fmt.Sprint(f), Float: f}
		}
		// Typed slices ([]string, []int, …) are preserved as lists so value
		// expressions can return collections; everything else stringifies.
		if elems, ok := toSlice(x); ok {
			return &ast.Value{Type: ast.ValueList, Raw: sprint(x), List: elems}
		}
		s := sprint(x)
		return &ast.Value{Type: ast.ValueString, Raw: s, Str: s}
	}
}

// compileFuncCallBool compiles a standalone function call as a boolean predicate.
// e.g., contains(tags, "urgent")
func compileFuncCallBool(e *ast.FuncCallExpr, funcs FuncRegistry) matcher {
	call := compileCall(e, funcs)
	return func(get func(string) (any, bool)) bool {
		result, err := call(get)
		if err != nil {
			return false
		}
		return toBool(result)
	}
}

// errUnknownFunc is the runtime error for a call to a function the registry
// does not hold. Compile reports it earlier (see checkCalls); this guards
// registries assembled without going through Compile.
var errUnknownFunc = errors.New("unknown function")

// call evaluates a compiled function call against a record. An error means
// the call did not resolve: the function is unknown, an argument's nested
// call failed, or the function itself returned an error.
type call func(get func(string) (any, bool)) (any, error)

// compileCall compiles a function call, including its arguments, into a
// closure. Errors from nested calls propagate instead of being replaced by a
// nil argument, so len(lower()) is unresolved rather than len("<nil>").
func compileCall(fc *ast.FuncCallExpr, funcs FuncRegistry) call {
	fn, hasFn := funcs.Get(fc.Name)
	if !hasFn {
		return func(func(string) (any, bool)) (any, error) {
			return nil, fmt.Errorf("%w %q", errUnknownFunc, fc.Name)
		}
	}
	argResolvers := compileArgResolvers(fc.Args, funcs)
	return func(get func(string) (any, bool)) (any, error) {
		args, err := resolveArgs(argResolvers, get)
		if err != nil {
			return nil, err
		}
		return fn.Call(args...)
	}
}

type argResolver func(get func(string) (any, bool)) (any, error)

func compileArgResolvers(args []ast.FuncArg, funcs FuncRegistry) []argResolver {
	resolvers := make([]argResolver, len(args))
	for i, arg := range args {
		switch {
		case arg.Field != nil:
			field := arg.Field.String()
			resolvers[i] = func(get func(string) (any, bool)) (any, error) {
				v, _ := get(field)
				return v, nil
			}
		case arg.Value != nil:
			resolver := compileValueResolver(arg.Value, funcs)
			resolvers[i] = func(get func(string) (any, bool)) (any, error) {
				v := resolver(get)
				if v == nil {
					return nil, nil
				}
				return v.Any(), nil
			}
		case arg.Call != nil:
			resolvers[i] = argResolver(compileCall(arg.Call, funcs))
		default:
			resolvers[i] = func(func(string) (any, bool)) (any, error) { return nil, nil }
		}
	}
	return resolvers
}

func resolveArgs(resolvers []argResolver, get func(string) (any, bool)) ([]any, error) {
	args := make([]any, len(resolvers))
	for i, r := range resolvers {
		v, err := r(get)
		if err != nil {
			return nil, err
		}
		args[i] = v
	}
	return args, nil
}

func compileRangeWithResolver(resolve func(func(string) (any, bool)) (any, bool), start, end valueResolver, fieldIsDay bool) matcher {
	return func(get func(string) (any, bool)) bool {
		raw, ok := resolve(get)
		if !ok {
			return false
		}
		s := start(get)
		if s == nil {
			return false
		}
		e := end(get)
		if e == nil {
			return false
		}
		// Lte on a day literal already reads as "before the end of that
		// day", so created:2026-01-01..2026-01-31 covers all of the 31st.
		return compareValues(raw, s, token.Gte, fieldIsDay) && compareValues(raw, e, token.Lte, fieldIsDay)
	}
}

func compileWildcardWithResolver(resolve func(func(string) (any, bool)) (any, bool), pattern string, negate bool) matcher {
	// The pattern is in pattern form (`\*` literal star, `\\` backslash,
	// see ast.DecodePattern); the wildcard stars are the bare ones at either
	// end.
	prefix := strings.HasPrefix(pattern, "*")
	suffix := len(pattern) > 1 && endsWithWildcardStar(pattern)
	inner := pattern
	if prefix {
		inner = inner[1:]
	}
	if suffix {
		inner = inner[:len(inner)-1]
	}
	if pattern == "*" {
		suffix = true // a lone star matches any present value
	}
	lowerInner := strings.ToLower(ast.DecodePattern(inner))

	return func(get func(string) (any, bool)) bool {
		raw, ok := resolve(get)
		if !ok {
			return false
		}
		s := strings.ToLower(stringifyActual(raw))
		var matched bool
		switch {
		case prefix && suffix:
			matched = strings.Contains(s, lowerInner)
		case prefix:
			matched = strings.HasSuffix(s, lowerInner)
		case suffix:
			matched = strings.HasPrefix(s, lowerInner)
		default:
			matched = s == lowerInner
		}
		return matched != negate
	}
}

// endsWithWildcardStar reports whether a pattern in pattern form ends with a
// wildcard star: a final `*` preceded by an even number of backslashes (an
// odd number would make it the literal `\*`).
func endsWithWildcardStar(p string) bool {
	if !strings.HasSuffix(p, "*") {
		return false
	}
	n := 0
	for i := len(p) - 2; i >= 0 && p[i] == '\\'; i-- {
		n++
	}
	return n%2 == 0
}

func compileComparisonWithResolver(resolve func(func(string) (any, bool)) (any, bool), op token.Type, expected valueResolver, fieldIsDay bool) matcher {
	return func(get func(string) (any, bool)) bool {
		raw, ok := resolve(get)
		if !ok {
			return false
		}
		ev := expected(get)
		if ev == nil {
			return false
		}
		switch op { //nolint:exhaustive // only comparison operators
		case token.Eq:
			return equalValues(raw, ev, fieldIsDay)
		case token.Neq:
			// A record value that cannot be read as the literal's type is
			// unequal in the sense of "not comparable", and the comparison is
			// false like every other operator, so `n!=0` does not match a
			// record whose n is "abc" any more than `n=0` does.
			return readableAs(raw, ev) && !equalValues(raw, ev, fieldIsDay)
		default:
			return compareValues(raw, ev, op, fieldIsDay)
		}
	}
}

// stringifyActual renders a record value to its canonical string form for
// comparison against a string-typed expected value. time.Time and
// time.Duration use the same RFC3339 / String() forms as valueFromAny, so a
// time-typed field compares equal to string(timeExpr); everything else uses its
// default representation.
func stringifyActual(v any) string {
	switch x := v.(type) {
	case time.Time:
		return x.Format(time.RFC3339)
	case time.Duration:
		return x.String()
	case []byte:
		// A byte slice is text: "café", not "[99 97 102 195 169]".
		return string(x)
	default:
		return sprint(v)
	}
}

// equalValues reports whether a record value equals an expected literal. A
// record value that cannot be read as the literal's type (a string where a
// number is expected, an unparseable date) is unequal: it never compares as
// zero, so `n=0` does not match a record whose n is "abc", and `n!=0` does.
// fieldIsDay says the schema declared this field a date, so an instant read
// from it names the calendar day it falls in; see [declaredDayFields].
func equalValues(actual any, expected *ast.Value, fieldIsDay bool) bool {
	switch expected.Type {
	case ast.ValueString:
		if actual == nil {
			return false
		}
		return strings.EqualFold(stringifyActual(actual), expected.Str)
	case ast.ValueInteger, ast.ValueFloat:
		return compareNumbers(actual, expected, token.Eq)
	case ast.ValueBoolean:
		b, ok := actual.(bool)
		if !ok {
			s, isStr := actual.(string)
			if !isStr {
				return false
			}
			b, ok = parseBool(s)
			if !ok {
				return false
			}
		}
		return b == expected.Bool
	case ast.ValueDate:
		t, isDay, ok := toDay(actual, fieldIsDay)
		return ok && compareDate(t, isDay, expected, token.Eq)
	case ast.ValueDuration:
		d, ok := toDuration(actual)
		return ok && d == expected.Duration
	case ast.ValueList:
		// A list-valued operand that reaches a scalar comparison is matched on
		// its string form, case-insensitively — the same semantics every other
		// comparable type uses.
		return strings.EqualFold(stringifyActual(actual), expected.Raw)
	default:
		return stringifyActual(actual) == expected.Raw
	}
}

// compareValues applies a relational operator between a record value and an
// expected literal. A record value that cannot be read as the literal's type
// makes the comparison false, whatever the operator.
func compareValues(actual any, expected *ast.Value, op token.Type, fieldIsDay bool) bool {
	switch expected.Type {
	case ast.ValueInteger, ast.ValueFloat:
		return compareNumbers(actual, expected, op)
	case ast.ValueDate:
		a, aIsDay, ok := toDay(actual, fieldIsDay)
		if !ok {
			return false
		}
		return compareDate(a, aIsDay, expected, op)
	case ast.ValueDuration:
		a, ok := toDuration(actual)
		if !ok {
			return false
		}
		return compareOrdered(int64(a), int64(expected.Duration), op)
	default:
		if actual == nil {
			return false
		}
		a := stringifyActual(actual)
		b := expected.Raw
		return compareOrdered(a, b, op)
	}
}

// readableAs reports whether a record value can be read as the literal's
// type at all: a number for a numeric literal, a date for a date literal, and
// so on. Strings and lists accept any non-nil value.
func readableAs(actual any, expected *ast.Value) bool {
	if actual == nil {
		return false
	}
	switch expected.Type { //nolint:exhaustive // other literal types read as text
	case ast.ValueInteger, ast.ValueFloat:
		_, _, _, ok := numberOf(actual)
		return ok
	case ast.ValueBoolean:
		if _, ok := actual.(bool); ok {
			return true
		}
		s, ok := actual.(string)
		if !ok {
			return false
		}
		_, ok = parseBool(s)
		return ok
	case ast.ValueDate:
		_, ok := toTime(actual)
		return ok
	case ast.ValueDuration:
		_, ok := toDuration(actual)
		return ok
	default:
		return true
	}
}

// compareDate compares an instant with a date literal. A literal with a time
// is an instant and compares exactly. A day literal (2026-09-28) is the whole
// day [start, end) in the literal's own location — UTC for one written out,
// since a written date names no zone: `=` is any instant in it (so createdAt=2026-09-28 finds
// everything created that day, issue #24), `!=` its complement, `<` before
// the day, `<=` before its end, `>` at or after its end, `>=` at or after its
// start. A value at midnight behaves the same under both readings, so date
// fields are unaffected.
func compareDate(a time.Time, aIsDay bool, expected *ast.Value, op token.Type) bool {
	// Two days compare as days. A record holding "2026-12-09" is that date,
	// not an instant that happens to be its UTC midnight, so testing it
	// against a window anchored in another zone is off by a day in each
	// direction — which is what `due = today()` was, everywhere but UTC.
	if aIsDay && expected.DayOnly {
		return compareCalendarDays(a, expected.Date, op)
	}
	if aIsDay {
		return compareDayWithInstant(a, expected.Date, op)
	}
	start := expected.Date
	end := start
	if expected.DayOnly {
		// Snapped here rather than on the value, so the value domain keeps
		// what the function actually returned. A function that walks a
		// calendar can land an hour off midnight when a step passes through a
		// clock change, and a window read off that instant would straddle two
		// days.
		start = startOfDay(start)
		end = endOfDay(start)
	}
	inDay := !a.Before(start) && (a.Before(end) || (!expected.DayOnly && a.Equal(start)))
	switch op { //nolint:exhaustive // only comparison operators
	case token.Eq:
		return inDay
	case token.Neq:
		return !inDay
	case token.Lt:
		return a.Before(start)
	case token.Lte:
		if expected.DayOnly {
			return a.Before(end)
		}
		return !a.After(start)
	case token.Gt:
		if expected.DayOnly {
			return !a.Before(end)
		}
		return a.After(start)
	case token.Gte:
		return !a.Before(start)
	default:
		return false
	}
}

// compareDayWithInstant compares a calendar day a record holds with an
// instant the query named — `due < now()`, the "overdue" question.
//
// The day is read in the instant's own zone, because that is the zone the
// question is being asked from. Testing the stored UTC midnight against the
// instant instead put the answer a day out for the hours each evening when
// UTC has already turned over: west of UTC, a `due` of tomorrow read as
// overdue. It is the same off-by-a-day this change fixes for `due =
// today()`, in the relational operators.
//
// A day is the half-open span [start, end), so a comparison with an instant
// is a comparison with that span: `<` is the whole day before it, `<=` is
// any of the day at or before it, and the other two are their mirrors.
func compareDayWithInstant(day, t time.Time, op token.Type) bool {
	y, m, d := day.Date()
	start := startOfDay(time.Date(y, m, d, 12, 0, 0, 0, t.Location()))
	end := endOfDay(start)
	switch op { //nolint:exhaustive // only comparison operators
	case token.Eq:
		return !t.Before(start) && t.Before(end)
	case token.Neq:
		return t.Before(start) || !t.Before(end)
	case token.Lt:
		return !end.After(t)
	case token.Lte:
		return !start.After(t)
	case token.Gt:
		return start.After(t)
	case token.Gte:
		return end.After(t)
	default:
		return false
	}
}

// compareCalendarDays compares two dates by the day each names, ignoring the
// zone that each was read in. Only reached when both sides name a day.
func compareCalendarDays(a, b time.Time, op token.Type) bool {
	ord := func(t time.Time) int {
		y, m, d := t.Date()
		return y*10000 + int(m)*100 + d
	}
	x, y := ord(a), ord(b)
	switch op { //nolint:exhaustive // only comparison operators
	case token.Eq:
		return x == y
	case token.Neq:
		return x != y
	case token.Lt:
		return x < y
	case token.Lte:
		return x <= y
	case token.Gt:
		return x > y
	case token.Gte:
		return x >= y
	default:
		return false
	}
}

// compareNumbers compares a record value with a numeric literal. The
// comparison is exact in int64 when both sides are integers and in float64
// otherwise, so `price>3` against 3.5 is true (nothing is truncated) and
// `price=3` against 3.9 is false.
func compareNumbers(actual any, expected *ast.Value, op token.Type) bool {
	ai, af, aIsInt, ok := numberOf(actual)
	if !ok {
		return false
	}
	if aIsInt && expected.Type == ast.ValueInteger {
		return compareOrdered(ai, expected.Int, op)
	}
	ef := expected.Float
	if expected.Type == ast.ValueInteger {
		ef = float64(expected.Int)
	}
	return compareOrdered(af, ef, op)
}

type ordered interface {
	~int64 | ~float64 | ~string
}

func compareOrdered[T ordered](a, b T, op token.Type) bool {
	switch op { //nolint:exhaustive // only relational operators
	case token.Gt:
		return a > b
	case token.Gte:
		return a >= b
	case token.Lt:
		return a < b
	case token.Lte:
		return a <= b
	case token.Eq:
		return a == b
	case token.Neq:
		return a != b
	default:
		return false
	}
}

// Type coercion helpers

// numberOf reads v as a number. Every Go integer kind (signed and unsigned,
// any width) reports isInt with its int64 value (and the same value as a
// float); float32 and float64 report their float64 value. Named numeric
// types (type Cents int64) are read through reflection. Anything else is not
// a number. A uint64 above math.MaxInt64 is read as a float, since it has no
// exact int64 form.
func numberOf(v any) (i int64, f float64, isInt, ok bool) {
	switch n := v.(type) {
	case int:
		return int64(n), float64(n), true, true
	case int64:
		return n, float64(n), true, true
	case int32:
		return int64(n), float64(n), true, true
	case int16:
		return int64(n), float64(n), true, true
	case int8:
		return int64(n), float64(n), true, true
	case uint:
		return uintNumber(uint64(n))
	case uint64:
		return uintNumber(n)
	case uint32:
		return int64(n), float64(n), true, true
	case uint16:
		return int64(n), float64(n), true, true
	case uint8:
		return int64(n), float64(n), true, true
	case float64:
		return int64(n), n, false, true
	case float32:
		return int64(n), float64(n), false, true
	case time.Duration:
		// A Duration is an int64 of nanoseconds; comparing it with a number
		// literal is not meaningful, so it is not a number here. Duration
		// literals compare through toDuration.
		return 0, 0, false, false
	case nil:
		return 0, 0, false, false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() { //nolint:exhaustive // only numeric kinds
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n := rv.Int()
		return n, float64(n), true, true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return uintNumber(rv.Uint())
	case reflect.Float32, reflect.Float64:
		n := rv.Float()
		return int64(n), n, false, true
	default:
		return 0, 0, false, false
	}
}

func uintNumber(n uint64) (int64, float64, bool, bool) {
	if n > math.MaxInt64 {
		return 0, float64(n), false, true
	}
	return int64(n), float64(n), true, true
}

// toInt64 reads v as an int64, truncating floats toward zero; a non-number is
// 0. Comparisons do not use it (they use numberOf, which distinguishes a
// non-number from zero); it serves the builtins that take a count argument.
func toInt64(v any) int64 {
	i, _, _, _ := numberOf(v)
	return i
}

// toFloat64 reads v as a float64; a non-number is 0. See toInt64.
func toFloat64(v any) float64 {
	_, f, _, _ := numberOf(v)
	return f
}

func toBool(v any) bool {
	switch b := v.(type) {
	case bool:
		return b
	case string:
		r, _ := parseBool(b)
		return r
	default:
		return false
	}
}

// parseBool reads the strings true/false (any case) as booleans.
func parseBool(s string) (bool, bool) {
	switch strings.ToLower(s) {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

// toTime reads v as a time: a time.Time, or a string in one of the date
// literal layouts (2026-01-01, RFC 3339, 2026-01-01T10:00:00,
// 2026-01-01 10:00:00). ok is false for anything else, including an
// unparseable string, so a comparison never silently uses the zero time.
// toDay is [toTime] plus one question: did the value name a calendar day
// rather than an instant?
//
// Two things can say so, and either is enough.
//
// The value itself, when it is text: a record holding "2026-09-28" means that
// day. A [time.Time] cannot — it is an instant even when it happens to sit on
// a midnight, and nothing in it distinguishes "the 28th" from "00:00:00 on
// the 28th".
//
// Failing that, the schema, through fieldIsDay: a field declared
// [validate.TypeDate] holds days, which is how a DATE column that decoded to
// a UTC midnight is still read as the day it names rather than as an instant
// that lands in the previous day west of UTC.
func toDay(v any, fieldIsDay bool) (t time.Time, isDay, ok bool) {
	t, ok = toTime(v)
	if !ok {
		return t, false, false
	}
	if fieldIsDay {
		return t, true, true
	}
	s, text := v.(string)
	return t, text && parser.IsDayLiteral(s), true
}

// toTime reads v as a time: a time.Time, or a string in one of the date
// literal layouts (2026-01-01, RFC 3339, 2026-01-01T10:00:00,
// 2026-01-01 10:00:00). ok is false for anything else, including an
// unparseable string, so a comparison never silently uses the zero time.
func toTime(v any) (time.Time, bool) {
	switch t := v.(type) {
	case time.Time:
		return t, true
	case *time.Time:
		if t == nil {
			return time.Time{}, false
		}
		return *t, true
	case string:
		parsed, err := parser.ParseDateLiteral(t)
		if err != nil {
			return time.Time{}, false
		}
		return parsed, true
	}
	return time.Time{}, false
}

// toDuration reads v as a duration: a time.Duration, or a string in Go's
// duration syntax (1h30m) or the query literal syntax (2d, 1w).
func toDuration(v any) (time.Duration, bool) {
	switch d := v.(type) {
	case time.Duration:
		return d, true
	case string:
		if parsed, err := time.ParseDuration(d); err == nil {
			return parsed, true
		}
		if parsed, err := parser.ParseDuration(d); err == nil {
			return parsed, true
		}
	}
	return 0, false
}

// isEmpty reports whether a present value should count as absent for a
// presence check: nil, an empty string, or an empty slice, array or map.
func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() { //nolint:exhaustive // only container and pointer kinds
	case reflect.Slice, reflect.Array, reflect.Map:
		return rv.Len() == 0
	case reflect.Pointer, reflect.Interface:
		return rv.IsNil()
	default:
		return false
	}
}
