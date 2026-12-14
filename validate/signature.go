package validate

import (
	"fmt"
	"sort"
	"strings"

	"github.com/heyllave/query/ast"
	"github.com/heyllave/query/parser"
	"github.com/heyllave/query/token"
)

// Kind is what a function parameter accepts or what a function's result is,
// as far as a validator can know it without a record. Kinds combine with |,
// so a parameter that takes either text or a list is KindText|KindList. The
// zero Kind means the slot is unsaid and nothing is checked against it.
type Kind uint8

// The kinds a [Signature] can name.
const (
	KindNumber   Kind = 1 << iota // an integer or a float
	KindText                      // a string
	KindBool                      // true or false
	KindDate                      // a date or an instant
	KindDuration                  // a length of time
	KindList                      // a list of values
)

// KindAny is every kind at once: the slot is declared, and anything fits it.
// It differs from the zero Kind only in intent — both check nothing.
const KindAny = KindNumber | KindText | KindBool | KindDate | KindDuration | KindList

// String names the kind: "number", "text", or for a combination the parts
// joined with " or ". The zero Kind is "unknown" and [KindAny] is "any".
func (k Kind) String() string {
	if k == 0 {
		return "unknown"
	}
	if k == KindAny {
		return "any"
	}
	var parts []string
	for _, one := range []struct {
		k    Kind
		name string
	}{
		{KindNumber, "number"}, {KindText, "text"}, {KindBool, "boolean"},
		{KindDate, "date"}, {KindDuration, "duration"}, {KindList, "list"},
	} {
		if k&one.k != 0 {
			parts = append(parts, one.name)
		}
	}
	return strings.Join(parts, " or ")
}

// describe is the kind as prose for an error message: "a number", "text",
// "text or a list". The zero Kind and [KindAny] describe as "any value".
func (k Kind) describe() string {
	if k == 0 || k == KindAny {
		return "any value"
	}
	var parts []string
	for _, one := range []struct {
		k    Kind
		name string
	}{
		{KindNumber, "a number"}, {KindText, "text"}, {KindBool, "a boolean"},
		{KindDate, "a date"}, {KindDuration, "a duration"}, {KindList, "a list"},
	} {
		if k&one.k != 0 {
			parts = append(parts, one.name)
		}
	}
	return strings.Join(parts, " or ")
}

// single reports whether k names exactly one kind, which is when the
// validator can act on it: a combination proves nothing about a mismatch.
func (k Kind) single() bool {
	return k != 0 && k&(k-1) == 0
}

// accepts reports whether a slot of kind k takes a value of kind arg. An
// unsaid slot or an unsaid value fits everything, and a combination fits
// when any of its kinds does: the validator refuses only what it can prove.
func (k Kind) accepts(arg Kind) bool {
	return k == 0 || arg == 0 || k&arg != 0
}

// Signature declares what a function takes and gives, for
// [WithFunctionSignatures] to check calls against.
type Signature struct {
	// Params are the kinds of the declared parameters, in order. The
	// validator checks the arguments that are written against them; how many
	// may be written is the arity, which stays with whoever evaluates the
	// call. An optional trailing parameter is simply listed: a call that
	// omits it has nothing there to check.
	Params []Kind
	// Variadic is the kind of every argument after the declared parameters.
	// Zero means the tail is unsaid and such arguments are not checked.
	Variadic Kind
	// Result is the kind of value the function gives. Zero means unsaid: the
	// result is resolved at match time, as for a function with no signature.
	Result Kind
}

// param is the kind argument i is checked against: the declared parameter,
// or the variadic tail past the end of Params.
func (s Signature) param(i int) Kind {
	if i < len(s.Params) {
		return s.Params[i]
	}
	return s.Variadic
}

// WithFunctionSignatures declares the parameter and result kinds of the named
// functions. A call to one of them is then checked: an argument whose kind is
// known (a literal, a field with a declared type, arithmetic over literals, a
// nested call with a declared result) must fit its parameter, and where the
// call stands as a value its result kind must fit the comparison, feeding the
// same rules that type arithmetic over literals. A function not named here
// keeps today's behavior: its calls are checked for nothing but what
// [WithAllowedFunctions] and the field rules already say.
func WithFunctionSignatures(sigs map[string]Signature) Option {
	return func(v *Validator) {
		v.sigs = make(map[string]Signature, len(sigs))
		for name, s := range sigs {
			v.sigs[name] = s
		}
	}
}

// signature is the declared signature of a function, when there is one.
func (v *Validator) signature(name string) (Signature, bool) {
	s, ok := v.sigs[name]
	return s, ok
}

// resultKind is the declared result kind of a function, zero when unsaid.
func (v *Validator) resultKind(fc *ast.FuncCallExpr) Kind {
	if fc == nil {
		return 0
	}
	s, ok := v.sigs[fc.Name]
	if !ok {
		return 0
	}
	return s.Result
}

// fieldKind is the kind a field of type t holds.
func fieldKind(t FieldValueType) Kind {
	switch t {
	case TypeText:
		return KindText
	case TypeInteger, TypeDecimal:
		return KindNumber
	case TypeBoolean:
		return KindBool
	case TypeDate, TypeDatetime:
		return KindDate
	case TypeDuration:
		return KindDuration
	case TypeList:
		return KindList
	default:
		return 0
	}
}

// fieldType is the field type a single result kind behaves as when a literal
// is checked against it, mirroring how a declared field of that type reads
// the literal. A number result is TypeDecimal: integers and floats both fit.
func (k Kind) fieldType() FieldValueType {
	switch k {
	case KindNumber:
		return TypeDecimal
	case KindBool:
		return TypeBoolean
	case KindDate:
		return TypeDatetime
	case KindDuration:
		return TypeDuration
	case KindList:
		return TypeList
	default:
		return TypeText
	}
}

// arithOperand is the kind a function result has as an arithmetic operand,
// by the evaluator's rules: numbers, dates and durations combine; text, a
// boolean or a list never has a result there. A result that is unsaid or
// could be more than one kind is unknown, left to the evaluator.
func (k Kind) arithOperand() kind {
	switch k {
	case KindNumber:
		return kindNumber
	case KindDate:
		return kindDate
	case KindDuration:
		return kindDuration
	case KindText, KindBool, KindList:
		return kindUndefined
	default:
		return kindUnknown
	}
}

// arithResult is the kind that fits a comparison whose other side gives the
// internal arithmetic kind k, for matching a declared result kind against
// what arithmetic gives.
func arithResult(k kind) Kind {
	switch k {
	case kindNumber:
		return KindNumber
	case kindDate:
		return KindDate
	case kindDuration:
		return KindDuration
	default:
		return 0
	}
}

// literalKind is the kind of a literal value as a function argument. A string
// is text, and also every kind the evaluator would read its content as: a
// quoted date is a date, "90m" is a duration, "true" is a boolean. A pattern
// is only text. Dynamic values (a function, arithmetic, a field reference)
// are not literals; see argValueKind.
func literalKind(val *ast.Value) Kind {
	switch val.Type {
	case ast.ValueString:
		k := KindText
		if val.Wildcard {
			return k
		}
		if _, err := parser.ParseDateLiteral(val.Str); err == nil {
			k |= KindDate
		}
		if _, err := parser.ParseDuration(val.Str); err == nil {
			k |= KindDuration
		}
		if s := strings.ToLower(val.Str); s == "true" || s == "false" {
			k |= KindBool
		}
		return k
	case ast.ValueInteger, ast.ValueFloat:
		return KindNumber
	case ast.ValueBoolean:
		return KindBool
	case ast.ValueDate:
		return KindDate
	case ast.ValueDuration:
		return KindDuration
	case ast.ValueList:
		return KindList
	case ast.ValueFunc, ast.ValueArith, ast.ValueFieldRef:
		return 0
	default:
		return 0
	}
}

// argValueKind is the kind of a value-shaped function argument, and whether
// it is arithmetic that is already known to have no result. A kind of zero
// means nothing is known and nothing is checked.
func (v *Validator) argValueKind(val *ast.Value) (k Kind, undefined bool) {
	switch val.Type {
	case ast.ValueFunc:
		return v.resultKind(val.Func), false
	case ast.ValueFieldRef:
		if cfg, ok := v.resolveField(val.Field.String()); ok {
			return fieldKind(cfg.Type), false
		}
		return 0, false
	case ast.ValueArith:
		ak := v.kindOf(val)
		if ak == kindUndefined {
			return 0, true
		}
		return arithResult(ak), false
	default:
		return literalKind(val), false
	}
}

// checkArg checks one function argument against the kind pk its parameter
// declares; a zero pk is unsaid and checks nothing.
func (v *Validator) checkArg(fc *ast.FuncCallExpr, pk Kind, arg ast.FuncArg) {
	if pk == 0 {
		return
	}
	switch {
	case arg.Field != nil:
		cfg, ok := v.resolveField(arg.Field.String())
		if !ok || pk.accepts(fieldKind(cfg.Type)) {
			return
		}
		name := arg.Field.String()
		v.addHinted(func() string { return v.fittingFieldsHint(pk) }, ErrTypeMismatch, fc.Position, name, "",
			"field %q (type %s) does not fit %s(), which takes %s",
			name, cfg.Type, fc.Name, pk.describe())
	case arg.Call != nil:
		rk := v.resultKind(arg.Call)
		if pk.accepts(rk) {
			return
		}
		v.addHinted(func() string { return v.fittingFieldsHint(pk) }, ErrTypeMismatch, fc.Position, "", "",
			"%s() gives %s, which does not fit %s(), which takes %s",
			arg.Call.Name, rk.describe(), fc.Name, pk.describe())
	case arg.Value != nil:
		v.checkArgValue(fc, pk, arg.Value)
	}
}

// checkArgValue checks a value-shaped argument (a literal, arithmetic, a
// nested call or a field reference in value position) against its parameter.
func (v *Validator) checkArgValue(fc *ast.FuncCallExpr, pk Kind, val *ast.Value) {
	if val.ShortDate {
		return // already refused by refuseShortDate
	}
	ak, undefined := v.argValueKind(val)
	if undefined {
		v.addHinted(func() string { return undefinedHint(val) }, ErrTypeMismatch, fc.Position, "", "",
			"argument of %s() is arithmetic (%s) that has no result", fc.Name, val.Raw)
		return
	}
	if pk.accepts(ak) {
		return
	}
	switch val.Type {
	case ast.ValueFunc:
		v.addHinted(func() string { return v.fittingFieldsHint(pk) }, ErrTypeMismatch, fc.Position, "", "",
			"%s() gives %s, which does not fit %s(), which takes %s",
			val.Func.Name, ak.describe(), fc.Name, pk.describe())
	case ast.ValueFieldRef:
		name := val.Field.String()
		v.addHinted(func() string { return v.fittingFieldsHint(pk) }, ErrTypeMismatch, fc.Position, name, "",
			"field %q does not fit %s(), which takes %s", name, fc.Name, pk.describe())
	case ast.ValueArith:
		v.addHinted(func() string { return v.fittingFieldsHint(pk) }, ErrTypeMismatch, fc.Position, "", "",
			"argument of %s() is arithmetic (%s), which gives %s and does not fit %s it takes",
			fc.Name, val.Raw, ak.describe(), pk.describe())
	default:
		v.addHinted(func() string { return v.fittingFieldsHint(pk) }, ErrTypeMismatch, fc.Position, "", "",
			"argument %q (%s) does not fit %s(), which takes %s",
			val.Raw, val.Type, fc.Name, pk.describe())
	}
}

// fittingFieldsHint names the declared fields a parameter of kind pk takes,
// when there are few enough to read.
func (v *Validator) fittingFieldsHint(pk Kind) string {
	var names []string
	for _, name := range v.usableFields() {
		if cfg, ok := v.resolveField(name); ok && pk.accepts(fieldKind(cfg.Type)) {
			names = append(names, name)
		}
	}
	if len(names) == 0 || len(names) > maxListedFields {
		return ""
	}
	sort.Strings(names)
	label := "a field that fits"
	if len(names) > 1 {
		label = "fields that fit"
	}
	return label + ": " + strings.Join(names, ", ")
}

// checkFuncResult checks a function standing as the compared value against
// the field: createdAt=month(12) compares a number with a date field and can
// never be true. op is the comparison as written, for the hint.
func (v *Validator) checkFuncResult(cfg FieldConfig, fc *ast.FuncCallExpr, op Op, pos token.Position, fieldName, what string) {
	rk := v.resultKind(fc)
	if !rk.single() || rk.accepts(fieldKind(cfg.Type)) {
		return
	}
	hint := func() string { return v.swappedCallHint(cfg, fc, op, fieldName) }
	v.addHinted(hint, ErrTypeMismatch, pos, fieldName, "",
		"%s is %s(), which gives %s and does not fit field %q (type %s)",
		what, fc.Name, rk.describe(), fieldName, cfg.Type)
}

// swappedCallHint is the advice when the writer most likely swapped the
// field and the literal: createdAt=month(12) means month(createdAt)=12. It
// applies when the call has one literal argument, the field would fit that
// parameter, and the literal would fit the result the call gives.
func (v *Validator) swappedCallHint(cfg FieldConfig, fc *ast.FuncCallExpr, op Op, fieldName string) string {
	s, ok := v.sigs[fc.Name]
	if !ok || op == OpRange || len(fc.Args) != 1 || fc.Args[0].Value == nil {
		return ""
	}
	arg := fc.Args[0].Value
	if !s.param(0).accepts(fieldKind(cfg.Type)) || !s.Result.accepts(literalKind(arg)) {
		return ""
	}
	return fmt.Sprintf("%s() takes %s: did you mean %s(%s)%s%s?",
		fc.Name, s.param(0).describe(), fc.Name, fieldName, string(op), arg.Raw)
}

// checkFieldFuncValue checks the compared value of a function-wrapped
// qualifier (lower(name)=x) against the function's declared result kind,
// which stands where a declared field type otherwise would. A pattern is
// matched on the result's string form whatever its kind, so it is not
// checked, and a date written short is already refused.
func (v *Validator) checkFieldFuncValue(fc *ast.FuncCallExpr, val *ast.Value, pos token.Position, what string) {
	rk := v.resultKind(fc)
	if val == nil || !rk.single() || val.Wildcard || val.ShortDate {
		return
	}
	t := rk.fieldType()
	coerceLiteral(t, val)
	switch val.Type {
	case ast.ValueFunc:
		rk2 := v.resultKind(val.Func)
		if rk2.single() && !rk.accepts(rk2) {
			v.addError(ErrTypeMismatch, pos, "", "",
				"%s is %s(), which gives %s and does not fit %s(), which gives %s",
				what, val.Func.Name, rk2.describe(), fc.Name, rk.describe())
		}
	case ast.ValueFieldRef:
		name := val.Field.String()
		if cfg, ok := v.resolveField(name); ok && !rk.accepts(fieldKind(cfg.Type)) {
			v.addError(ErrTypeMismatch, pos, name, "",
				"%s reads field %q (type %s), which does not fit %s(), which gives %s",
				what, name, cfg.Type, fc.Name, rk.describe())
		}
	case ast.ValueArith:
		v.checkFieldFuncArith(fc, rk, val, pos, what)
	default:
		if !typeCompatible(t, *val) {
			v.addError(ErrTypeMismatch, pos, "", "",
				"%s %q (%s) does not fit %s(), which gives %s",
				what, val.Raw, val.Type, fc.Name, rk.describe())
		}
	}
}

// checkFieldFuncArith checks arithmetic compared with a function's result:
// len(name)>now()-7d compares a number with a date and can never be true.
func (v *Validator) checkFieldFuncArith(fc *ast.FuncCallExpr, rk Kind, val *ast.Value, pos token.Position, what string) {
	switch k := v.kindOf(val); {
	case k == kindUnknown:
	case k == kindUndefined:
		v.addHinted(func() string { return undefinedHint(val) }, ErrTypeMismatch, pos, "", "",
			"%s is arithmetic (%s) that has no result", what, val.Raw)
	case !rk.accepts(arithResult(k)):
		v.addError(ErrTypeMismatch, pos, "", "",
			"%s is arithmetic (%s), which gives a %s and does not fit %s(), which gives %s",
			what, val.Raw, k, fc.Name, rk.describe())
	}
}
