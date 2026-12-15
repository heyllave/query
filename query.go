package query

import (
	"github.com/heyllave/query/ast"
	"github.com/heyllave/query/complete"
	"github.com/heyllave/query/eval"
	"github.com/heyllave/query/parser"
	"github.com/heyllave/query/validate"
)

// DefaultMaxLength is the default maximum query string length in characters.
const DefaultMaxLength = 256

// options holds configuration for parsing.
type options struct {
	parse parser.Config
}

// Option configures parsing behavior.
type Option func(*options)

// WithMaxLength sets the maximum allowed query string length in characters.
// A value of 0 disables length checking; nesting stays bounded by
// [parser.MaxNesting] either way.
func WithMaxLength(n int) Option {
	return func(o *options) {
		o.parse.MaxLength = n
	}
}

// WithExplicitAnd requires AND or OR between conditions, refusing the
// implicit AND a space otherwise stands for. `state=draft total>5` and
// `labels[team]=x` become errors with the code missingAnd. See
// [parser.Config].
func WithExplicitAnd() Option {
	return func(o *options) {
		o.parse.ExplicitAnd = true
	}
}

// WithStrictValues refuses `=`, `<` and `>` inside an unquoted value, so
// `a=1+b=2` is an error instead of a comparison with the text "1+b=2". A
// value that holds one of those characters is written in quotes. See
// [parser.Config].
func WithStrictValues() Option {
	return func(o *options) {
		o.parse.StrictValues = true
	}
}

// WithStrict turns on every strict option: [WithExplicitAnd] and
// [WithStrictValues]. Strict options only refuse queries, so a query accepted
// under WithStrict means the same under the default grammar. It suits a host
// whose queries come from scripts, saved links and other programs, such as
// an API's filter parameter.
func WithStrict() Option {
	return func(o *options) {
		o.parse = o.parse.Strict()
	}
}

// WithParseConfig sets the whole grammar — the length limit and the strict
// options together — from a [parser.Config] a caller already holds. It is the
// counterpart of [github.com/heyllave/query/eval.WithParseConfig], so a host
// that threads one config through both parsing and evaluation does not restate
// it as separate options.
func WithParseConfig(cfg parser.Config) Option {
	return func(o *options) {
		o.parse = cfg
	}
}

func defaultOptions() options {
	return options{parse: parser.Config{MaxLength: DefaultMaxLength}}
}

// Parse parses a query string into an AST expression.
func Parse(q string, opts ...Option) (ast.Expression, error) {
	o := defaultOptions()
	for _, opt := range opts {
		opt(&o)
	}
	return parser.ParseWith(q, o.parse)
}

// Validate validates an AST against field configurations.
func Validate(expr ast.Expression, fields []validate.FieldConfig) error {
	v := validate.New(fields)
	return v.Validate(expr)
}

// ParseAndValidate parses a query string and validates it against field configs.
func ParseAndValidate(q string, fields []validate.FieldConfig, opts ...Option) (ast.Expression, error) {
	expr, err := Parse(q, opts...)
	if err != nil {
		return nil, err
	}
	if err := Validate(expr, fields); err != nil {
		return nil, err
	}
	return expr, nil
}

// Compile parses, validates, and compiles a boolean predicate query in one
// call, returning the evaluator's [eval.Program] ready to match records. It
// is [eval.Compile] under this package's parsing options; a caller that wants
// the evaluator's own options (custom functions, allowed-field restrictions)
// uses eval.Compile directly.
func Compile(q string, fields []validate.FieldConfig, opts ...Option) (*eval.Program, error) {
	o := defaultOptions()
	for _, opt := range opts {
		opt(&o)
	}
	return eval.Compile(q, fields, eval.WithParseConfig(o.parse))
}

// CompileValue parses, validates, and compiles a value expression in one
// call, returning the evaluator's [eval.ValueProgram] ready to compute
// against records. Condition grammar switches do not affect value
// expressions, just as in [eval.CompileValue]; only the length limit applies.
func CompileValue(q string, fields []validate.FieldConfig, opts ...Option) (*eval.ValueProgram, error) {
	o := defaultOptions()
	for _, opt := range opts {
		opt(&o)
	}
	return eval.CompileValue(q, fields, eval.WithMaxLength(o.parse.MaxLength))
}

// Match compiles a boolean predicate query and evaluates it against a single
// record in one call. It is a convenience for one-off checks; to evaluate the
// same query against many records, compile once with [github.com/heyllave/query/eval.Compile]
// and reuse the resulting program.
func Match(q string, fields []validate.FieldConfig, record map[string]any) (bool, error) {
	return MatchWith(q, fields, record)
}

// MatchWith is Match with parsing options. Strict options only affect this call;
// Match retains its original function type and default grammar.
func MatchWith(q string, fields []validate.FieldConfig, record map[string]any, opts ...Option) (bool, error) {
	prog, err := Compile(q, fields, opts...)
	if err != nil {
		return false, err
	}
	return prog.Match(record), nil
}

// Eval compiles a value expression and evaluates it against a single record in
// one call, returning the computed value (see
// [github.com/heyllave/query/eval.CompileValue]). For repeated evaluation,
// compile once with eval.CompileValue and reuse the program. It returns
// [github.com/heyllave/query/eval.ErrNoValue] when the expression cannot
// resolve (e.g. a missing field or division by zero).
func Eval(q string, fields []validate.FieldConfig, record map[string]any) (any, error) {
	return EvalWith(q, fields, record)
}

// EvalWith is Eval with the optional query length limit. Condition grammar
// switches do not affect value expressions, just as in eval.CompileValue.
func EvalWith(q string, fields []validate.FieldConfig, record map[string]any, opts ...Option) (any, error) {
	prog, err := CompileValue(q, fields, opts...)
	if err != nil {
		return nil, err
	}
	return prog.Eval(record)
}

// Complete reports what can be written at byte offset cursor of a query
// that is still being typed: field names, the operators a field allows, the
// selectors of a list, connectives, and the values a field is known to
// take. Pass the options the query will be parsed with, so that what is
// suggested is what will be accepted. It never fails; a position nothing can
// be said about has the slot [github.com/heyllave/query/parser.SlotNone].
//
// See [github.com/heyllave/query/complete] for how a host adds candidates
// of its own, such as values it fetches.
func Complete(q string, cursor int, fields []validate.FieldConfig, opts ...Option) complete.Completion {
	o := defaultOptions()
	for _, opt := range opts {
		opt(&o)
	}
	return complete.At(q, cursor, fields, o.parse)
}
