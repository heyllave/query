package eval

import (
	"fmt"

	"github.com/heyllave/query/ast"
	"github.com/heyllave/query/parser"
	"github.com/heyllave/query/validate"
)

// Compile parses, validates, and compiles a query into an executable [Program].
//
// The fields parameter defines the allowed field names, types, and operators.
// Options can further restrict which fields and operators are permitted,
// register custom functions, and set depth limits.
func Compile(q string, fields []validate.FieldConfig, opts ...Option) (*Program, error) {
	o := defaultOpts()
	for _, opt := range opts {
		opt(&o)
	}

	funcs := o.registry()

	// Parse
	expr, err := parser.ParseWith(q, o.parse)
	if err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}

	v, err := o.check(expr, fields, funcs)
	if err != nil {
		return nil, err
	}

	// Compile the matcher
	used := ast.Fields(expr)
	m := compileMatcher(expr, funcs, declaredDayFields(v, expr))

	return &Program{
		source:  q,
		expr:    expr,
		fields:  used,
		funcs:   funcs,
		matcher: m,
	}, nil
}

// CompileExpr validates and compiles an already-parsed expression into a
// [Program]: everything [Compile] does after parsing, for a caller that
// already holds a tree — from [github.com/heyllave/query.Parse], a bridge, or
// one it built itself. The tree is validated the same way (and, like there,
// literals may be coerced in place to a field's declared type), so a tree
// that was validated before is simply validated again, to the same end.
// Options that configure the grammar ([WithMaxLength], [WithStrict], …) have
// nothing left to act on and are ignored.
//
// [Program.String] returns the expression printed back to a query string,
// since no source text was given.
func CompileExpr(expr ast.Expression, fields []validate.FieldConfig, opts ...Option) (*Program, error) {
	o := defaultOpts()
	for _, opt := range opts {
		opt(&o)
	}
	if expr == nil {
		return nil, fmt.Errorf("compile: nil expression")
	}
	funcs := o.registry()
	v, err := o.check(expr, fields, funcs)
	if err != nil {
		return nil, err
	}
	used := ast.Fields(expr)
	return &Program{
		source:  ast.String(expr),
		expr:    expr,
		fields:  used,
		funcs:   funcs,
		matcher: compileMatcher(expr, funcs, declaredDayFields(v, expr)),
	}, nil
}

// CompileValueExpr is [CompileExpr] for the value domain: everything
// [CompileValue] does after parsing. The expression must be the value-domain
// root [parser.ParseValue] produces, an [*ast.ValueExpr].
func CompileValueExpr(expr ast.Expression, fields []validate.FieldConfig, opts ...Option) (*ValueProgram, error) {
	o := defaultOpts()
	for _, opt := range opts {
		opt(&o)
	}
	ve, ok := expr.(*ast.ValueExpr)
	if !ok {
		return nil, fmt.Errorf("compile: expected a value expression (*ast.ValueExpr), got %T", expr)
	}
	funcs := o.registry()
	if _, err := o.check(expr, fields, funcs); err != nil {
		return nil, err
	}
	return &ValueProgram{
		source:  ast.String(expr),
		expr:    expr,
		funcs:   funcs,
		resolve: compileValueResolver(&ve.Value, funcs),
	}, nil
}

// signatures collects the declared signatures of the registry's functions,
// for the validator to check calls against. A function whose Signature is nil
// declares nothing and its calls stay unchecked.
func signatures(funcs FuncRegistry) map[string]validate.Signature {
	sigs := make(map[string]validate.Signature)
	for name, f := range funcs {
		if f.Signature != nil {
			sigs[name] = *f.Signature
		}
	}
	return sigs
}

// registry assembles the function registry: the builtins unless disabled,
// overlaid with the functions registered through WithFunctions.
func (o *options) registry() FuncRegistry {
	funcs := make(FuncRegistry)
	if !o.noBuiltins {
		for k, v := range BuiltinFunctions() {
			funcs[k] = v
		}
	}
	for k, v := range o.funcs {
		// A host replacing a builtin usually means "same function, my
		// implementation" — a fixed clock for `today`, most often. Day is
		// easy to not know about, and silence would otherwise revert the
		// override to comparing an instant, so a host that pinned the clock
		// would quietly keep the old behaviour while the docs described the
		// new one. Say nothing and inherit; say DayInstant and it is yours.
		if v.Day == DayUnspecified {
			if builtin, ok := funcs[k]; ok {
				v.Day = builtin.Day
			}
		}
		funcs[k] = v
	}
	return funcs
}

// check runs the compile-time checks shared by Compile and CompileValue: the
// depth limit, validation against the field configs (with the allowed-field
// and allowed-operator restrictions enforced inside the validator so they
// also bind a custom validator), and function existence and arity.
// It returns the validator it built, so a caller can ask it what it resolved
// a field to — the matcher needs the declared type of each date field.
func (o *options) check(expr ast.Expression, fields []validate.FieldConfig, funcs FuncRegistry) (*validate.Validator, error) {
	if o.maxDepth > 0 && ast.Depth(expr) > o.maxDepth {
		return nil, fmt.Errorf("query depth %d exceeds maximum of %d", ast.Depth(expr), o.maxDepth)
	}

	var vopts []validate.Option
	if o.customVal != nil {
		vopts = append(vopts, validate.WithCustomValidator(o.customVal))
	}
	if len(o.allowedFields) > 0 {
		vopts = append(vopts, validate.WithAllowedFields(o.allowedFields...))
	}
	if len(o.allowedOps) > 0 {
		vopts = append(vopts, validate.WithAllowedOps(o.allowedOps...))
	}
	if sigs := signatures(funcs); len(sigs) > 0 {
		vopts = append(vopts, validate.WithFunctionSignatures(sigs))
	}
	v := validate.New(fields, vopts...)
	if err := v.Validate(expr); err != nil {
		return nil, fmt.Errorf("validate: %w", err)
	}

	if err := checkCalls(expr, funcs); err != nil {
		return nil, fmt.Errorf("validate: %w", err)
	}
	return v, nil
}

// dayFields says which fields hold a calendar day rather than an instant, in
// one scope, and carries the scopes a selector descends into.
//
// The record side of a comparison cannot say this for itself. A DATE column
// usually decodes to a time.Time at UTC midnight, and an instant is an
// instant: there is nothing in one to read. So `due = today()` tested that
// midnight against a window anchored in the server's zone and answered a full
// day out in each direction, everywhere but UTC. The schema is what knows,
// and asking it is what makes a date field give the same answer however it
// was stored.
//
// It is per scope because a selector's condition names an element's fields,
// resolved from the list's Elements and not from the record — the same split
// the validator draws. One flat map keyed by name would answer out of the
// wrong namespace in both directions: an element's own date field would get
// no day reading, and a record field of the same name would lend its day
// reading to an element field the schema calls an instant.
//
// Only TypeDate. TypeDatetime is an instant and is meant to be one.
type dayFields struct {
	day   map[string]bool
	inner map[string]*dayFields
}

// has reports whether a field in this scope holds a calendar day.
func (d *dayFields) has(name string) bool {
	return d != nil && d.day[name]
}

// scope is the day set a selector's condition is read in: the element
// namespace when the schema described one, and otherwise this same scope.
//
// The fallback is not a convenience. [collectSelectorDayFields] reads the
// inner condition in this scope when the list declares no Elements, because
// that is what the validator does with it; handing the selector an empty
// scope instead would collect a name in one namespace and look it up in
// another, and the day reading would be lost exactly where the schema said
// least.
func (d *dayFields) scope(name string) *dayFields {
	if d == nil {
		return nil
	}
	if inner, ok := d.inner[name]; ok {
		return inner
	}
	return d
}

func (d *dayFields) markDay(name string) {
	if d.day == nil {
		d.day = make(map[string]bool)
	}
	d.day[name] = true
}

// addScope records the element namespace of a list field, merging into one
// already there rather than replacing it.
//
// A query may select on the same list twice — `orders@(due = today()) AND
// orders@(name = x)` — and the scope is keyed by the list's name, so the
// second selector's elements would otherwise overwrite the first's. The
// first condition then compiled against a scope that knew nothing, and the
// same two conditions answered differently depending on which came first.
func (d *dayFields) addScope(name string, inner *dayFields) {
	if d.inner == nil {
		d.inner = make(map[string]*dayFields)
	}
	if existing, ok := d.inner[name]; ok {
		existing.merge(inner)
		return
	}
	d.inner[name] = inner
}

// merge folds another scope into this one, days and nested scopes alike.
func (d *dayFields) merge(other *dayFields) {
	if other == nil {
		return
	}
	for name := range other.day {
		d.markDay(name)
	}
	for name, inner := range other.inner {
		d.addScope(name, inner)
	}
}

// declaredDayFields walks an expression alongside the validator that checked
// it, so each name is resolved in the namespace it was validated in.
func declaredDayFields(v *validate.Validator, expr ast.Expression) *dayFields {
	d := &dayFields{}
	collectDayFields(v, expr, d)
	return d
}

func collectDayFields(v *validate.Validator, expr ast.Expression, into *dayFields) {
	switch e := expr.(type) {
	case *ast.BinaryExpr:
		collectDayFields(v, e.Left, into)
		collectDayFields(v, e.Right, into)
	case *ast.UnaryExpr:
		collectDayFields(v, e.Expr, into)
	case *ast.GroupExpr:
		collectDayFields(v, e.Expr, into)
	case *ast.QualifierExpr:
		// A field function makes the value whatever it returned, so the
		// declared type no longer describes it; compileQualifier checks the
		// same thing before using this.
		if !e.HasFieldFunc() {
			markIfDay(v, e.Field.String(), into)
		}
	case *ast.PresenceExpr:
		markIfDay(v, e.Field.String(), into)
	case *ast.SelectorExpr:
		collectSelectorDayFields(v, e, into)
	}
}

// collectSelectorDayFields mirrors the validator's own scoping: a selector
// over a declared list reads its condition in the element namespace, and
// anything else is read where it stands.
func collectSelectorDayFields(v *validate.Validator, e *ast.SelectorExpr, into *dayFields) {
	base, ok := e.Base.(*ast.PresenceExpr)
	if !ok {
		collectDayFields(v, e.Base, into)
		if e.Inner != nil {
			collectDayFields(v, e.Inner, into)
		}
		return
	}
	name := base.Field.String()
	markIfDay(v, name, into)
	if e.Inner == nil {
		return
	}
	cfg, found := v.ResolveField(name)
	if !found || cfg.Type != validate.TypeList || len(cfg.Elements) == 0 {
		// Not a list the schema described, so the condition inside is read
		// in this same scope, as the validator reads it.
		collectDayFields(v, e.Inner, into)
		return
	}
	elements := &dayFields{}
	collectDayFields(validate.New(cfg.Elements), e.Inner, elements)
	into.addScope(name, elements)
}

func markIfDay(v *validate.Validator, name string, into *dayFields) {
	if cfg, ok := v.ResolveField(name); ok && cfg.Type == validate.TypeDate {
		into.markDay(name)
	}
}
